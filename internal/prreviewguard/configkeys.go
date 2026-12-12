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
func configHomeTouched(flat, command string) bool {
	return (homeWord.MatchString(flat) || homeWord.MatchString(command)) && (wordPush.MatchString(flat) || wordSendPack.MatchString(flat) || mentionsOpening(flat))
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

// hiddenAt is the reason the state is hidden for a command, or "".
func (k *walker) hiddenAt(st *state, env *envFx) string {
	reason := env.hidden
	if reason == "" {
		reason = st.hidden
	}
	if reason == "" {
		reason = k.a.textFallback()
	}
	return reason
}

// lostDirectory leaves the calls after a script the walk does not follow at a directory that is not
// known while the state is already hidden (before the script's own text hides it): the script may have
// changed the directory or the repository.
func (k *walker) lostDirectory(st *state, env *envFx) {
	if k.hiddenAt(st, env) != "" {
		st.cwdKnown = false
	}
}

// hiddenCall adds the bypass hit of a command that runs while what git or gh runs is hidden, in the
// directory it runs in; a git command adds it itself, with the directory its -C and --git-dir leave.
func (k *walker) hiddenCall(st *state, env *envFx) {
	if reason := k.hiddenAt(st, env); reason != "" {
		k.a.add(&hit{action: actionBypass, argv: []string{"hidden"}, ours: k.a.ourMentioned, reason: reason}, st.cwd, st.cwdKnown && !st.gitDir && !env.gitDir)
	}
}

// homeUnseen hides the hooks of a push when the name is HOME or XDG_CONFIG_HOME and the command spells a
// push or the opening of a pull request: the variable is removed or given a value the guard does not read
// (`unset`, `env -u`, `read`, `printf -v`, a `for` loop).
func (k *walker) homeUnseen(name string, st *state, env *envFx) {
	if index := strings.IndexByte(name, '['); index > 0 {
		k.subscriptHome(name[index:], st, env)
		name = name[:index]
	}
	if k.a.callMentioned && (homeVars[name] || hasDyn(name)) {
		k.hide(k.a.raw(name)+" is removed or given a value this hook does not read, which hides the global git configuration (and the hooks it sets) of the push", st, env)
	}
}

// subscriptHome reads the subscript of a name the shell evaluates as arithmetic (`read 'a[HOME=3]'`,
// `declare 'a[HOME=3]=1'`, `printf -v 'a[HOME=3]' 1`, `unset 'a[HOME=3]'`): a name in it may be assigned,
// and a run-time word with an assignment in it may name one.
func (k *walker) subscriptHome(text string, st *state, env *envFx) {
	depth := 0
scan:
	for position, r := range text {
		switch r {
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 {
				text = text[:position+1]
				break scan
			}
		}
	}
	for _, name := range arithmeticName.FindAllString(k.a.raw(text), -1) {
		if homeVars[name] {
			k.homeUnseen(name, st, env)
		}
	}
	if raw := k.a.raw(text); (hasDyn(text) || strings.Contains(raw, "$")) && strings.Contains(raw, "=") {
		k.homeUnseen("HOME", st, env)
	}
}

// testedSubscript reads the subscript of the name `[[ -v name[...] ]]` tests: the name itself is not
// written, its subscript is evaluated.
func (k *walker) testedSubscript(node syntax.Node, st *state) {
	start, end := int(node.Pos().Offset()), int(node.End().Offset())
	if start < 0 || start > end || end > len(k.src) {
		return
	}
	if text := k.src[start:end]; strings.IndexByte(text, '[') > 0 {
		k.subscriptHome(text[strings.IndexByte(text, '['):], st, nil)
	}
}

// hiddenAssign notes an assignment that leaves what git runs unread: an append (`+=`) to a variable that
// holds a command or to a half of a GIT_CONFIG_* pair, a command variable given a value that holds its own
// old one (the guard does not join the pieces), and, in a command that spells a push or the opening of a
// pull request, a variable that moves a configuration file to one the command may have written. Only
// /dev/null is known to be empty, and only for the variables that name a file (a HOME there leaves git
// without a global configuration, and so without its hooks path). The command that runs next is judged.
func (k *walker) hiddenAssign(name string, appended bool, value string, w *syntax.Word, st *state, env *envFx) {
	if strings.IndexByte(name, '[') > 0 {
		k.homeUnseen(name, st, env)
	}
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
	if (k.a.integerMentioned || k.a.arithmeticText) && writesHome(k.a.raw(value)) {
		if k.a.integerMentioned {
			k.homeUnseen("HOME", st, env)
		} else {
			k.textWritesHome(st, env)
		}
	}
	if k.a.integerMentioned {
		k.arithmeticWord(value, st, false)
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

// trapWord is the text of a trap or of the variable bash runs before each prompt; the walk reads one as a
// command, and falls back to the text only when it meets a script it cannot read (a file sourced or run
// by a shell, an eval of a run-time word), which may set the trap itself.
var trapWord = regexp.MustCompile(`\b(?:trap|PROMPT_COMMAND)\b`)

// runsTrap is true for a command that sets a trap, through any chain of `builtin` and `command` with their
// options.
func runsTrap(words []string) bool {
	for position := 0; position < len(words); position++ {
		switch baseName(words[position]) {
		case "trap":
			return true
		case "builtin", "command":
			for position+1 < len(words) && strings.HasPrefix(words[position+1], "-") {
				position++
				if words[position] == "-v" || words[position] == "-V" {
					return false
				}
			}
		default:
			return false
		}
	}
	return false
}

// unwrapBuiltins drops the `builtin` and `command` in front of a builtin that simple reads, with their
// literal options `-p` and `--`, so that it is read as the shell runs it. A run-time or glob word, any
// other option (`-v` and `-V` print), another command or nothing after them leaves the call as it is, on
// the wrapper path.
func unwrapBuiltins(words []string) []string {
	position := 0
	for position < len(words) && (words[position] == "builtin" || words[position] == "command") {
		position++
		position = skipWrapperOptions(words, position)
		if position >= len(words) || strings.HasPrefix(words[position], "-") || hasDyn(words[position]) || strings.ContainsAny(words[position], "*?[{~") {
			return words
		}
	}
	if !shellBuiltins[words[position]] {
		return words
	}
	return words[position:]
}

// wrapperP is the option `-p` of `command`, which bash accepts repeated (`-pp`).
// shellBuiltins are the builtins that simple reads for what they change in the shell (`builtin cd`, `command
// source`): a command behind `builtin` or `command` that is not one stays on the wrapper path.
var wrapperP = regexp.MustCompile(`^-p+$`)

var shellBuiltins = setOf("cd", "pushd", "popd", "unset", "read", "mapfile", "readarray", "getopts", "printf", "set", "shopt", "alias", "trap", "eval", "source", ".", "let")

// arithmeticContext is a command that holds an arithmetic evaluation or an indirection, where a text such
// as `HOME=1` in a value is evaluated as an assignment: `((`, `$((`, `$[`, `let`, a comparison operator, a
// subscript, an integer variable, `${!x}`.
var arithmeticContext = regexp.MustCompile(`\(\(|\(\s*\[|\$\[|\blet\b|\s-(?:eq|ne|lt|le|gt|ge)\s|[A-Za-z0-9_\]]\[|\$\{!|(?m:^|[;&|({])\s*integer\b|\b(?:declare|typeset|local)\s+(?:-[A-Za-z]+\s+)*-[A-Za-z]*i`)

// unreadScript notes a script the walk cannot read (a file sourced or run by a shell, an eval of a
// run-time word): it may set a trap, and, in a command that spells a push or a pull request open and a
// write of HOME in its text, it may be the file that writes it.
func (k *walker) unreadScript(st *state) {
	k.a.trapUnread = true
	if k.a.homeWriteText || k.a.homeBare {
		k.textWritesHome(st, nil)
	}
}

// textWritesHome hides the state of a command that spells a push or a pull request open and a text that
// something it runs may evaluate as an assignment of the home: its cause is the text, not a command.
func (k *walker) textWritesHome(st *state, env *envFx) {
	if k.a.callMentioned {
		k.hide(textReason, st, env)
	}
}

// textFallback is the reason the text of the command gives when nothing else hides the state: the body
// of a here-document is read for what it runs, and what it says is no reason of its own.
func (a *analysis) textFallback() string {
	if a.prose > 0 {
		return ""
	}
	return a.textRule
}

const textReason = "the text of the command spells HOME or XDG_CONFIG_HOME (an assignment such as `HOME=` beside an arithmetic token, or the bare name beside a script this hook cannot read), which something it runs may evaluate or write, and that hides the global git configuration (and the hooks it sets) of the push; do not spell it in this command"

// arithmeticWord reads a resolved word the shell evaluates as arithmetic (a word of `let`, the value of an
// integer variable): with names, a bare HOME or XDG_CONFIG_HOME in it may be assigned; always, an
// expansion that forms the name of what it assigns and a subscript that does.
func (k *walker) arithmeticWord(word string, st *state, names bool) {
	if names {
		for _, name := range arithmeticName.FindAllString(word, -1) {
			k.homeUnseen(name, st, nil)
		}
	}
	marked := strings.Map(func(r rune) rune {
		if isDynRune(r) {
			return 1
		}
		return r
	}, word)
	if runTimeName.MatchString(marked) {
		k.homeUnseen("HOME", st, nil)
	}
	if index := strings.IndexByte(word, '['); index >= 0 {
		k.subscriptHome(word[index:], st, nil)
	}
}

// testedOperands reads the operand of `-v` and `-R` in `[` and `test`: its subscript is evaluated.
func (k *walker) testedOperands(words []string, st *state) {
	for position := 1; position+1 < len(words); position++ {
		if words[position] == "-v" || words[position] == "-R" {
			if index := strings.IndexByte(words[position+1], '['); index > 0 {
				k.subscriptHome(words[position+1][index:], st, nil)
			}
		}
	}
}

// trapped adds, at the end of the command, the hit of a hidden state a trap or PROMPT_COMMAND may run
// under: the commands they hold run after the assignment, in a directory the hook does not follow.
func (k *walker) trapped() {
	reason := k.a.hiddenReason
	if reason == "" {
		reason = k.a.textFallback()
	}
	if (k.a.trapMentioned || (k.a.trapUnread && k.a.trapText)) && reason != "" {
		k.a.add(&hit{action: actionBypass, argv: []string{"hidden", "trap"}, ours: k.a.ourMentioned, reason: reason}, "", false)
	}
}

// arithmeticHome hides the hooks of a push when an arithmetic expression names HOME or XDG_CONFIG_HOME
// (`((HOME=1))`, `let HOME=1`, `for ((HOME=0; ...))`, `$((HOME++))`): a bare name in one is a variable the
// expression may assign. A `$HOME` read inside it is not.
func (k *walker) arithmeticHome(node syntax.Node, st *state) {
	if node == nil {
		return
	}
	k.runTimeWrite(node, st)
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

// runTimeWrite hides the hooks of a push when an expansion in an arithmetic expression forms the name of
// what the expression assigns (`x=HOME; let "$x=1"`, `((${x}ME=1))`): the expression is read with each
// expansion replaced by a mark, and a mark that begins or ends a name, or is the name, written to, counts.
func (k *walker) runTimeWrite(node syntax.Node, st *state) {
	start, end := int(node.Pos().Offset()), int(node.End().Offset())
	if start < 0 || start > end || end > len(k.src) {
		return
	}
	var spans [][2]int
	syntax.Walk(node, func(n syntax.Node) bool {
		switch n.(type) {
		case *syntax.ParamExp, *syntax.CmdSubst:
			spans = append(spans, [2]int{int(n.Pos().Offset()), int(n.End().Offset())})
			return false
		}
		return true
	})
	if len(spans) == 0 {
		return
	}
	var text strings.Builder
	at := start
	for _, span := range spans {
		if span[0] < at || span[1] > end {
			continue
		}
		text.WriteString(k.src[at:span[0]])
		text.WriteByte(1)
		at = span[1]
	}
	text.WriteString(k.src[at:end])
	if runTimeName.MatchString(text.String()) {
		k.homeUnseen("HOME", st, nil)
	}
}

// namesInArithmetic reads the names in a text an arithmetic evaluation reads (`let "HOME=1"`, `a[HOME=1]`).
func (k *walker) namesInArithmetic(text string, st *state) {
	for _, name := range arithmeticName.FindAllString(text, -1) {
		k.homeUnseen(name, st, nil)
	}
}

var (
	runTimeName    = regexp.MustCompile(`(?:\x01[A-Za-z0-9_]*|[A-Za-z0-9_]+\x01)\s*(?:\[[^\]]*\])?\s*(?:\+\+|--|(?:[-+*/%&|^]|<<|>>)?=(?:[^=]|$))|(?:\+\+|--)\s*\x01`)
	arithmeticName = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]*`)
	integerDecl    = regexp.MustCompile(`\b(?:declare|typeset|local)\s+(?:-\S+\s+)*-\S*i|\b(?:declare|typeset|local)\s+(?:-\S+\s+)*-\S*[$\x60]|\b(?:declare|typeset|local)\s+(?:-\S+\s+)*[\"\x27]?\$|(?m:^|[;&|({])\s*integer\b`)
	homeName       = regexp.MustCompile(`\b(?:HOME|XDG_CONFIG_HOME)\b`)
	homePreStep    = regexp.MustCompile(`(?:\+\+|--)\s*(?:HOME|XDG_CONFIG_HOME)\b`)
	assignmentOp   = regexp.MustCompile(`^\s*(?:\+\+|--|(?:[-+*/%&|^]|<<|>>)?=(?:[^=]|$))`)
)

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

// bindsUnknown notes a name that `read` or `printf -v` gives a value the guard does not read: a nameref
// bound to it may be bound to HOME (`declare -n r; read r <<< HOME; r=/x`), and one declared after it may
// be too.
func (k *walker) bindsUnknown(name string, st *state) {
	if strings.HasPrefix(name, "-") || strings.IndexByte(name, '[') > 0 {
		return
	}
	if k.a.namerefs[name] {
		k.homeUnseen("HOME", st, nil)
	}
	if k.a.homeNamed == nil {
		k.a.homeNamed = map[string]bool{}
	}
	k.a.homeNamed[name] = true
}

// namedHome is true for a text that is the name HOME or XDG_CONFIG_HOME.
func namedHome(text string) bool {
	if index := strings.IndexByte(text, '['); index > 0 {
		for _, name := range arithmeticName.FindAllString(text[index:], -1) {
			if homeVars[name] {
				return true
			}
		}
		text = text[:index]
	}
	return homeVars[strings.TrimSpace(text)]
}

// writesHome is true for a text that spells an assignment of HOME or XDG_CONFIG_HOME as an arithmetic
// expression or an integer variable would evaluate it: `HOME=1`, `HOME+=1`, `HOME++`, `++HOME`, and the
// name with a subscript, nested or spread over lines (`HOME[a[1]]=1`). A subscript left open counts.
func writesHome(text string) bool {
	if homePreStep.MatchString(text) {
		return true
	}
	names := homeName.FindAllStringIndex(text, -1)
	if len(names) == 0 {
		return false
	}
	var closes []int32
	for _, loc := range names {
		rest := text[loc[1]:]
		if strings.HasPrefix(rest, "[") {
			if closes == nil {
				closes = matchBrackets(text)
			}
			end := closes[loc[1]]
			if end < 0 {
				return true
			}
			rest = text[end+1:]
		}
		if assignmentOp.MatchString(rest) {
			return true
		}
	}
	return false
}

// matchBrackets gives, for each `[` of the text, the position of the `]` that closes it, or -1, in one
// pass; the other positions hold -1.
func matchBrackets(text string) []int32 {
	closes := make([]int32, len(text))
	for position := range closes {
		closes[position] = -1
	}
	var open []int32
	for position := 0; position < len(text); position++ {
		switch text[position] {
		case '[':
			open = append(open, int32(position))
		case ']':
			if len(open) > 0 {
				closes[open[len(open)-1]] = int32(position)
				open = open[:len(open)-1]
			}
		}
	}
	return closes
}

// skipWrapperOptions is the index after the options `--` and `-p` (repeated, `-pp`) that `builtin` and
// `command` accept from the literal words of a call, from position.
func skipWrapperOptions(words []string, position int) int {
	for position < len(words) && (words[position] == "--" || wrapperP.MatchString(words[position])) {
		position++
	}
	return position
}
