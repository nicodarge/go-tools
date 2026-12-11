package prreviewguard

import (
	"regexp"
	"sort"
	"strings"
)

// commandKeyPattern are the configuration keys, named by a section, a name the user picks (which may be
// empty: `credential..helper`) and a variable, whose value git runs as a command, and the flat ones git
// documents beside commandKeys. A key is read in lower case, as git reads its section and variable.
var commandKeyPattern = regexp.MustCompile(`^(?:` +
	`credential\..*\.helper` +
	`|filter\..*\.(?:clean|smudge|process)` +
	`|diff\..*\.(?:command|textconv)` +
	`|(?:difftool|mergetool|browser|man)\..*\.(?:cmd|path)` +
	`|guitool\..*\.cmd` +
	`|gpg\.(?:.*\.)?program` +
	`|merge\..*\.driver` +
	`|trailer\..*\.(?:cmd|command)` +
	`|remote\..*\.(?:receivepack|uploadpack)` +
	`|submodule\..*\.update` +
	`|pager\..+` +
	`|gpg\.ssh\.defaultkeycommand|core\.alternaterefscommand|uploadpack\.packobjectshook|gc\.recentobjectshook` +
	`|interactive\.difffilter|imap\.tunnel` +
	`|sendemail\.(?:.*\.)?(?:smtpserver|tocmd|cccmd)` +
	`)$`)

func isCommandKey(lower string) bool {
	return commandKeys[lower] || commandKeyPattern.MatchString(lower)
}

var (
	// toolKey are the keys whose command git runs with $LOCAL, $REMOTE, $BASE and $MERGED set: they are
	// words of the command, not text built at run time.
	toolKey         = regexp.MustCompile(`^(?:difftool|mergetool)\..*\.cmd$`)
	toolPlaceholder = regexp.MustCompile(`\$\{?(LOCAL|REMOTE|BASE|MERGED)\}?`)

	// configFileVars are the variables that decide which file git reads its configuration from.
	configFileVars = setOf("GIT_CONFIG_GLOBAL", "GIT_CONFIG_SYSTEM", "HOME", "XDG_CONFIG_HOME")
	homeVars       = setOf("HOME", "XDG_CONFIG_HOME")
	configPairVar  = regexp.MustCompile(`^GIT_CONFIG_(?:PARAMETERS|KEY_\d+|VALUE_\d+)$`)
	appendWord     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*\+=`)
	homeAssignment = regexp.MustCompile(`\b(?:HOME|XDG_CONFIG_HOME)\+?=(\S*)`)

	// appendedCommandVar is, in the text the first look reads, an append (`+=`) to a variable that holds a
	// command or to a half of a GIT_CONFIG_* pair, or an assignment to a command variable that holds its
	// own old value.
	appendedCommandVar = func() *regexp.Regexp {
		names := []string{`GIT_CONFIG_PARAMETERS`, `GIT_CONFIG_KEY_\d+`, `GIT_CONFIG_VALUE_\d+`}
		var own []string
		for name := range commandVars {
			names = append(names, name)
			own = append(own, name+`=[^;&|\n]*\$\{?`+name)
		}
		sort.Strings(names)
		sort.Strings(own)
		return regexp.MustCompile(`\b(?:(?:` + strings.Join(names, "|") + `)\+=|` + strings.Join(own, "|") + `)`)
	}()
)

// itself is true for a value that names the variable it is given to, which leaves it as it is.
func itself(name, raw string) bool {
	switch raw {
	case "$" + name, "${" + name + "}":
		return true
	}
	return name == "HOME" && raw == "~"
}

// configHomeMoved is true for a text that sets HOME or XDG_CONFIG_HOME to anything but itself: git then reads
// the global configuration, and the hooks path it holds, from another place or not at all.
func configHomeMoved(flat string) bool {
	for _, match := range homeAssignment.FindAllStringSubmatch(flat, -1) {
		name, _, _ := strings.Cut(match[0], "=")
		if !itself(strings.TrimSuffix(name, "+"), match[1]) {
			return true
		}
	}
	return false
}

// ownValue is true for a value of a command variable that holds the old value of that variable.
func ownValue(name, raw string) bool {
	return ownReference[name].MatchString(raw)
}

var ownReference = func() map[string]*regexp.Regexp {
	out := map[string]*regexp.Regexp{}
	for name := range commandVars {
		out[name] = regexp.MustCompile(`\$\{?` + name)
	}
	return out
}()

// hiddenAssign adds a bypass hit for an assignment that leaves what git runs unread: an append (`+=`) to
// a variable that holds a command or to a half of a GIT_CONFIG_* pair, or an assignment that holds the old
// value of a command variable, whose pieces the guard does not join (so it is judged whatever else the
// command spells), and, in a command that spells a push or the opening of a pull request, a variable that
// moves a configuration file to one the command may have written. Only /dev/null is known to be empty,
// and only for the two variables that name a file (a HOME there leaves git without a global
// configuration, and so without its hooks path).
func (k *walker) hiddenAssign(name string, appended bool, value string, st *state) {
	reason := ""
	raw := k.a.raw(value)
	switch {
	case (appended || (commandVars[name] && ownValue(name, raw))) && (commandVars[name] || configPairVar.MatchString(name)):
		reason = "an append to " + name + " (or a value that holds its old one), which git or gh runs as a command or reads a setting from, hides what it runs from this hook; assign it once, whole"
	case k.a.callMentioned && configFileVars[name] && !itself(name, raw) && (homeVars[name] || raw != "/dev/null"):
		reason = name + " moves the git configuration to a place the command may have written, or to none, which hides what git runs and the hooks it uses from this hook; do not set it in this command"
	}
	if reason != "" {
		k.a.add(&hit{action: actionBypass, argv: []string{name}, ours: k.a.ourMentioned, reason: reason}, st.cwd, st.cwdKnown && !st.gitDir)
	}
}

// hiddenWord is hiddenAssign for a word the parser kept whole, `NAME=value` or `NAME+=value`.
func (k *walker) hiddenWord(word string, st *state) {
	if name, value, ok := splitAssignment(word); ok {
		k.hiddenAssign(name, appendWord.MatchString(word), value, st)
	}
}

// configCommand reads the value of a configuration key that git runs as a command. A key that names a tool
// is read with the variables git sets for it as words, and a value that cannot be read is refused with the
// key and the value in the reason.
func (k *walker) configCommand(key, value string, st *state, env *envFx) {
	text := strings.TrimPrefix(value, "!")
	if toolKey.MatchString(key) {
		text = toolPlaceholder.ReplaceAllString(text, "$1")
	}
	defer func() {
		if recovered := recover(); recovered != nil {
			if give, ok := recovered.(unreadable); ok {
				shown := k.a.raw(value)
				if len(shown) > 80 {
					shown = shown[:80] + "..."
				}
				give.reason = "the value of " + key + " (" + shown + ") is run as a shell command: " + give.reason
				panic(give)
			}
			panic(recovered)
		}
	}()
	k.script(text, inherit(st, env, false))
}
