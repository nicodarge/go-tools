package prreviewguard

import (
	"regexp"
	"sort"
	"strings"
)

// commandKeyPattern are the configuration keys, named by a section, a name the user picks and a variable,
// whose value git runs as a command, and the flat ones git documents beside commandKeys. A key is
// read in lower case, as git reads its section and variable.
var commandKeyPattern = regexp.MustCompile(`^(?:` +
	`credential\..+\.helper` +
	`|filter\..+\.(?:clean|smudge|process)` +
	`|diff\..+\.(?:command|textconv)` +
	`|(?:difftool|mergetool|browser|man)\..+\.(?:cmd|path)` +
	`|guitool\..+\.cmd` +
	`|gpg\.(?:.+\.)?program` +
	`|merge\..+\.driver` +
	`|trailer\..+\.(?:cmd|command)` +
	`|remote\..+\.(?:receivepack|uploadpack)` +
	`|submodule\..+\.update` +
	`|pager\..+` +
	`|gpg\.ssh\.defaultkeycommand|core\.alternaterefscommand|uploadpack\.packobjectshook|gc\.recentobjectshook` +
	`|interactive\.difffilter|imap\.tunnel` +
	`|sendemail\.(?:smtpserver|tocmd|cccmd)` +
	`)$`)

func isCommandKey(lower string) bool {
	return commandKeys[lower] || commandKeyPattern.MatchString(lower)
}

var (
	// configFileVars are the variables that decide which file git reads its configuration from.
	configFileVars = setOf("GIT_CONFIG_GLOBAL", "GIT_CONFIG_SYSTEM", "HOME", "XDG_CONFIG_HOME")
	configPairVar  = regexp.MustCompile(`^GIT_CONFIG_(?:PARAMETERS|KEY_\d+|VALUE_\d+)$`)
	appendWord     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*\+=`)

	// appendedCommandVar is an append (`+=`) to a variable that holds a command, or to a half of a
	// GIT_CONFIG_* pair, in the text the first look reads.
	appendedCommandVar = func() *regexp.Regexp {
		names := []string{`GIT_CONFIG_PARAMETERS`, `GIT_CONFIG_KEY_\d+`, `GIT_CONFIG_VALUE_\d+`}
		for name := range commandVars {
			names = append(names, name)
		}
		sort.Strings(names)
		return regexp.MustCompile(`\b(?:` + strings.Join(names, "|") + `)\+=`)
	}()
)

// hiddenAssign adds a bypass hit for an assignment that leaves what git runs unread: an append (`+=`) to
// a variable that holds a command or to a half of a GIT_CONFIG_* pair, whose pieces the guard does not
// join (so it is judged whatever else the command spells), and, in a command that spells a push or the
// opening of a pull request, a variable that moves a configuration file to one the command may have
// written. Only /dev/null is known to be empty.
func (k *walker) hiddenAssign(name string, appended bool, value string, st *state) {
	reason := ""
	switch {
	case appended && (commandVars[name] || configPairVar.MatchString(name)):
		reason = "an append to " + name + ", which git or gh runs as a command or reads a setting from, hides what it runs from this hook; assign it once"
	case k.a.callMentioned && configFileVars[name] && value != "/dev/null":
		reason = name + " moves a git configuration file that the command may have written, which hides what git runs from this hook"
	}
	if reason != "" {
		k.a.add(&hit{action: actionBypass, argv: []string{name}, reason: reason + ". Push without skipping the hooks."}, st.cwd, st.cwdKnown && !st.gitDir)
	}
}

// hiddenWord is hiddenAssign for a word the parser kept whole, `NAME=value` or `NAME+=value`.
func (k *walker) hiddenWord(word string, st *state) {
	if name, value, ok := splitAssignment(word); ok {
		k.hiddenAssign(name, appendWord.MatchString(word), value, st)
	}
}
