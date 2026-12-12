package prreviewguard

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"mvdan.cc/sh/v3/syntax"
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
	`|tar\..*\.command` +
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
	homeWord       = regexp.MustCompile(`(?:^|[^$\w{])(?:HOME|XDG_CONFIG_HOME)\b`)

	// appendedCommandVar is, in the text the first look reads, an append (`+=`) to a variable that holds a
	// command or to a half of a GIT_CONFIG_* pair.
	appendedCommandVar = func() *regexp.Regexp {
		names := []string{`GIT_CONFIG_PARAMETERS`, `GIT_CONFIG_KEY_\d+`, `GIT_CONFIG_VALUE_\d+`}
		for name := range commandVars {
			names = append(names, name)
		}
		sort.Strings(names)
		return regexp.MustCompile(`\b(?:` + strings.Join(names, "|") + `)\+=`)
	}()

	// assignedCommandVar and referencedCommandVar are the two halves of a variable that holds a command
	// being given a value that holds its own old one; the first look matches them apart, since the text
	// between them is anything (`GIT_EDITOR="true;$GIT_EDITOR"`).
	assignedCommandVar   = regexp.MustCompile(`\b(` + commandVarNames() + `)\+?=`)
	referencedCommandVar = referencePatterns()
)

func commandVarNames() string {
	names := make([]string, 0, len(commandVars))
	for name := range commandVars {
		names = append(names, name)
	}
	sort.Strings(names)
	return strings.Join(names, "|")
}

// referencePatterns are, for each command variable, the text of an expansion that reads it: `$NAME` or
// `${NAME...` not followed by another name character.
func referencePatterns() map[string]*regexp.Regexp {
	out := map[string]*regexp.Regexp{}
	for name := range commandVars {
		out[name] = regexp.MustCompile(`\$\{?` + name + `(?:[^A-Za-z0-9_]|$)`)
	}
	return out
}

// selfReferencing is true for a text in which a command variable is given a value and read somewhere
// (the value may hold the old one, `GIT_EDITOR="$GIT_EDITOR create"`).
func selfReferencing(flat string) bool {
	tried := map[string]bool{}
	for _, match := range assignedCommandVar.FindAllStringSubmatch(flat, -1) {
		if tried[match[1]] {
			continue
		}
		tried[match[1]] = true
		if referencedCommandVar[match[1]].MatchString(flat) {
			return true
		}
	}
	return false
}

// configHomeTouched is true for a text that names HOME or XDG_CONFIG_HOME and spells a push or the opening
// of a pull request: git reads the global configuration, and the hooks path it holds, from there.
func configHomeTouched(flat string) bool {
	return homeWord.MatchString(flat) && (wordPush.MatchString(flat) || wordSendPack.MatchString(flat) || mentionsOpening(flat))
}

// itself is true for a value of HOME or XDG_CONFIG_HOME, or of another variable, that leaves it as it is,
// decided from the parsed word: a lone `$NAME` or `${NAME}`, quoted or not (the parser writes each other
// form, a `${NAME:-x}` or a quoted literal `'$NAME'`, as other text), and an unquoted `~` for HOME.
func (k *walker) itself(name, value string, w *syntax.Word) bool {
	if w != nil && name == "HOME" && len(w.Parts) == 1 {
		if lit, ok := w.Parts[0].(*syntax.Lit); ok && lit.Value == "~" {
			return true
		}
	}
	runes := []rune(value)
	if len(runes) != 1 || !isDynRune(runes[0]) {
		return false
	}
	index := dynIndex(runes[0])
	if index >= len(k.a.dyn) {
		return false
	}
	text := k.a.dyn[index]
	return text == "$"+name || text == "${"+name+"}"
}

// holdsOwn is true for a value of a command variable with an expansion that reads that variable in it.
func (k *walker) holdsOwn(name, value string) bool {
	pattern := referencedCommandVar[name]
	if pattern == nil {
		return false
	}
	for _, r := range value {
		if isDynRune(r) {
			if index := dynIndex(r); index < len(k.a.dyn) && pattern.MatchString(k.a.dyn[index]) {
				return true
			}
		}
	}
	return false
}

// hide records that what git or gh runs is hidden from this hook; every command that runs afterwards, in the
// directory it runs in, is judged for it. A nil env is the shell's own (the state).
func (k *walker) hide(reason string, st *state, env *envFx) {
	k.a.hiddenReason = reason
	if env != nil {
		if env.hidden == "" {
			env.hidden = reason
		}
		return
	}
	if st.hidden == "" {
		st.hidden = reason
	}
}

// hiddenCall adds the bypass hit of a command that runs while what git or gh runs is hidden, in the
// directory it runs in; a git command adds it itself, with the directory its -C and --git-dir leave.
func (k *walker) hiddenCall(st *state, env *envFx) {
	reason := env.hidden
	if reason == "" {
		reason = st.hidden
	}
	if reason != "" {
		k.a.add(&hit{action: actionBypass, argv: []string{"hidden"}, ours: k.a.ourMentioned, reason: reason}, st.cwd, st.cwdKnown && !st.gitDir && !env.gitDir)
	}
}

// homeUnseen hides the hooks of a push when the name is HOME or XDG_CONFIG_HOME and the command spells a
// push or the opening of a pull request: the variable is removed or given a value the guard does not read
// (`unset`, `env -u`, `read`, `printf -v`, a `for` loop).
func (k *walker) homeUnseen(name string, st *state, env *envFx) {
	if index := strings.IndexByte(name, '['); index > 0 {
		name = name[:index]
	}
	if k.a.callMentioned && (homeVars[name] || hasDyn(name)) {
		k.hide(k.a.raw(name)+" is removed or given a value this hook does not read, which hides the global git configuration (and the hooks it sets) of the push", st, env)
	}
}

// hiddenAssign notes an assignment that leaves what git runs unread: an append (`+=`) to a variable that
// holds a command or to a half of a GIT_CONFIG_* pair, a command variable given a value that holds its own
// old one (the guard does not join the pieces), and, in a command that spells a push or the opening of a
// pull request, a variable that moves a configuration file to one the command may have written. Only
// /dev/null is known to be empty, and only for the variables that name a file (a HOME there leaves git
// without a global configuration, and so without its hooks path). The command that runs next is judged.
func (k *walker) hiddenAssign(name string, appended bool, value string, w *syntax.Word, st *state, env *envFx) {
	if name == "PROMPT_COMMAND" {
		k.a.trapMentioned = true
	}
	if namedHome(k.a.raw(value)) {
		if k.a.homeNamed == nil {
			k.a.homeNamed = map[string]bool{}
		}
		k.a.homeNamed[name] = true
	}
	if k.a.namerefs[name] && (hasDyn(value) || namedHome(k.a.raw(value))) {
		k.homeUnseen("HOME", st, env)
	}
	if k.a.integerMentioned && arithmeticWrite.MatchString(k.a.raw(value)) {
		k.homeUnseen("HOME", st, env)
	}
	switch {
	case (appended || (commandVars[name] && k.holdsOwn(name, value))) && (commandVars[name] || configPairVar.MatchString(name)):
		k.hide("an append to "+name+" (or a value that holds its old one), which git or gh runs as a command or reads a setting from, hides what it runs from this hook; assign it once, whole", st, env)
	case k.a.callMentioned && configFileVars[name] && !(!appended && k.itself(name, value, w)) && (homeVars[name] || k.a.raw(value) != "/dev/null"):
		k.hide(name+" moves the git configuration to a place the command may have written, or to none, which hides what git runs and the hooks it uses from this hook; do not set it in this command", st, env)
	}
}

// hiddenWord is hiddenAssign for a word the parser kept whole, `NAME=value` or `NAME+=value`.
func (k *walker) hiddenWord(word string, st *state, env *envFx) {
	if name, value, ok := splitAssignment(word); ok {
		k.hiddenAssign(name, appendWord.MatchString(word), value, nil, st, env)
	}
}

// configCommand reads the value of a configuration key that git runs as a command. A key that names a tool
// is read with the variables git sets for it as words, and a value that cannot be read is refused with the
// key and the length of the value in the reason (the value may hold a secret).
func (k *walker) configCommand(key, value string, st *state, env *envFx) {
	text := strings.TrimPrefix(value, "!")
	if toolKey.MatchString(key) {
		text = toolPlaceholder.ReplaceAllString(text, "$1")
	}
	defer func() {
		if recovered := recover(); recovered != nil {
			if give, ok := recovered.(unreadable); ok {
				give.reason = fmt.Sprintf("the value of %s (%d bytes) is run as a shell command: %s", key, len(value), give.reason)
				panic(give)
			}
			panic(recovered)
		}
	}()
	k.script(text, inherit(st, env, false))
}

// trapped adds, at the end of the command, the hit of a hidden state a trap or PROMPT_COMMAND may run
// under: the commands they hold run after the assignment, in a directory the hook does not follow.
func (k *walker) trapped() {
	if k.a.trapMentioned && k.a.hiddenReason != "" {
		k.a.add(&hit{action: actionBypass, argv: []string{"hidden", "trap"}, ours: k.a.ourMentioned, reason: k.a.hiddenReason}, "", false)
	}
}

// arithmeticHome hides the hooks of a push when an arithmetic expression names HOME or XDG_CONFIG_HOME
// (`((HOME=1))`, `let HOME=1`, `for ((HOME=0; ...))`, `$((HOME++))`): a bare name in one is a variable the
// expression may assign. A `$HOME` read inside it is not.
func (k *walker) arithmeticHome(node syntax.Node, st *state) {
	if node == nil {
		return
	}
	syntax.Walk(node, func(n syntax.Node) bool {
		switch x := n.(type) {
		case *syntax.ParamExp:
			return false
		case *syntax.Lit:
			k.namesInArithmetic(x.Value, st)
		case *syntax.SglQuoted:
			k.namesInArithmetic(x.Value, st)
		}
		return true
	})
}

// namesInArithmetic reads the names in a text an arithmetic evaluation reads (`let "HOME=1"`, `a[HOME=1]`).
func (k *walker) namesInArithmetic(text string, st *state) {
	for _, name := range arithmeticName.FindAllString(text, -1) {
		k.homeUnseen(name, st, nil)
	}
}

var (
	arithmeticName  = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]*`)
	integerDecl     = regexp.MustCompile(`\b(?:declare|typeset|local)\s+(?:-[A-Za-z]+\s+)*-[A-Za-z]*i|\binteger\b`)
	arithmeticWrite = regexp.MustCompile(`(?:(?:\+\+|--)\s*(?:HOME|XDG_CONFIG_HOME)\b|\b(?:HOME|XDG_CONFIG_HOME)(?:\[[^\]]*\])?\s*(?:\+\+|--|(?:[-+*/%&|^]|<<|>>)?=(?:[^=]|$)))`)
)

// firstOperand is the first word that is not an option.
func firstOperand(words []string) string {
	for _, w := range words {
		if !strings.HasPrefix(w, "-") {
			return w
		}
	}
	return ""
}

// namerefHome hides the hooks of a push when `declare -n r=HOME` makes a name of the variable that a later
// assignment may write.
func (k *walker) namerefHome(words []string, st *state, env *envFx) {
	flagged := false
	for _, w := range words {
		flagged = flagged || (len(w) > 1 && w[0] == '-' && w[1] != '-' && strings.Contains(w, "n"))
	}
	if !flagged {
		return
	}
	if k.a.namerefs == nil {
		k.a.namerefs = map[string]bool{}
	}
	for _, w := range words {
		if strings.HasPrefix(w, "-") {
			continue
		}
		name, value, bound := strings.Cut(w, "=")
		k.a.namerefs[name] = true
		if k.a.homeNamed[name] {
			k.homeUnseen("HOME", st, env)
		}
		if bound {
			k.homeUnseen(value, st, env)
		}
	}
}

// namedHome is true for a text that is the name HOME or XDG_CONFIG_HOME.
func namedHome(text string) bool {
	if index := strings.IndexByte(text, '['); index > 0 {
		text = text[:index]
	}
	return homeVars[strings.TrimSpace(text)]
}
