package prreviewguard

import (
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"mvdan.cc/sh/v3/syntax"
)

// simple reads one command whose words are resolved; it reports a command that cannot fail.
func (k *walker) simple(words []string, quoted []bool, env *envFx, st *state, s *syntax.Stmt) bool {
	if len(words) > 1 && assignment.MatchString(words[0]) {
		env.noteWord(words[0])
		return k.simple(words[1:], tailOf(quoted), env, st, s)
	}
	quotedFirst := k.a.quotedWord
	k.a.quotedWord = false
	k.configWrites(words, st, env)
	wrapped := words
	first := baseName(words[0])
	k.a.seq++
	k.noteCommandWrites(words, st, s)
	k.noteFilesystemChange(words, st)
	k.noteUse(words, env, st)
	if runsTrap(wrapped) {
		k.a.trapMentioned = true
	}
	if defs, ok := k.a.funcs[wrapped[0]]; ok {
		k.callFuncWith(defs, env, st)
	}
	if text, ok := k.a.aliases[wrapped[0]]; ok && !k.a.expanding[wrapped[0]] && !quotedFirst {
		k.expandAlias(wrapped[0], text, wrapped[1:], tailOf(quoted), env, st)
	}
	if first == "[" || first == "test" {
		k.testedOperands(words, st)
	}
	bwords := unwrapBuiltin(words)
	aliased := k.a.aliasDead || k.aliasedAmong(words[:len(words)-len(bwords)+1], quotedFirst)
	name := bwords[0]
	if native := baseName(name); native == "find" || native == "printf" {
		name = native
	}
	// a function or an alias of the name of a builtin, or a call that may not run the builtin, can fail
	shadowed := aliased || k.a.shadowNames[name]
	k.noteLeave(name, bwords[1:], st)
	k.builtinStrings(words, env, st)
	switch name {
	case "let":
		for _, w := range bwords[1:] {
			k.arithmeticWord(w, st, true)
		}
		return false
	case "cd":
		if aliased {
			st.cwd, st.cwdKnown = "", false
			return false
		}
		return k.changeDir(bwords[1:], st)
	case "pushd":
		if aliased {
			st.cwd, st.cwdKnown = "", false
			return false
		}
		return k.changeDir(pushdOperand(bwords[1:]), st)
	case "popd":
		st.cwd, st.cwdKnown = "", false
		return false
	case "unset":
		for _, w := range bwords[1:] {
			if w == claudeCode || hasDyn(w) {
				st.clear = true
			}
			if base, _, _ := strings.Cut(w, "["); (base == ghRepoName || hasDyn(w)) && (st.ghRepoSet || st.ghRepoAmbiguous) {
				st.ghRepoAmbiguous = true
			}
			k.homeUnseen(w, st, nil)
		}
		k.unsetFunctions(bwords[1:])
		return !shadowed && k.unsetCannotFail(bwords[1:])
	case "read", "mapfile", "readarray", "getopts", "printf":
		for _, written := range writtenNames(name, bwords[1:]) {
			if base, _, _ := strings.Cut(written, "["); base == claudeCode || hasDyn(written) {
				st.clear = true
			}
			writesCommandVar(written, st)
			ghRepoWritten(written, st)
			k.homeUnseen(written, st, nil)
			k.bindsUnknown(written, st)
		}
		return false
	case "set":
		k.setOptions(bwords[1:], st)
		return !shadowed && setCannotFail(bwords[1:])
	case "shopt":
		for _, w := range bwords[1:] {
			if strings.Contains(w, "lastpipe") {
				giveUp("shopt %s changes how the shell runs the next commands", w)
			}
			if w == "extdebug" || hasDyn(w) || strings.ContainsAny(w, "*?[") {
				k.a.cdLost = true
			}
		}
		if shoptUnsetsAliases(bwords[1:]) {
			k.a.aliasOff = true
		}
		return !shadowed && shoptCannotFail(bwords[1:])
	case "alias":
		k.defineAliases(bwords[1:], env, st, s)
		return !shadowed && aliasCannotFail(bwords[1:])
	case "unalias":
		for _, w := range bwords[1:] {
			if w == "-a" || hasDyn(w) {
				k.a.aliasOff = true
			}
			k.a.aliasAt[w] = deadAlias
		}
		return !shadowed && len(bwords) == 2 && bwords[1] == "-a"
	case "trap":
		k.trap(bwords[1:], env, st)
		return !shadowed && trapCannotFail(bwords[1:])
	case "eval":
		for _, w := range bwords[1:] {
			if hasDyn(w) {
				k.lostDirectory(st, env)
				k.unreadScript(st)
			}
		}
		k.hiddenCall(st, env)
		k.eval(bwords, env, st)
		if aliased {
			st.cwd, st.cwdKnown = "", false
		}
		return false
	case "enable":
		k.enable(bwords[1:])
		return false
	case "source", ".":
		k.lostDirectory(st, env)
		k.unreadScript(st)
		k.hiddenCall(st, env)
		if len(bwords) > 1 && (k.procSubstitution(bwords[1]) || (stdinLike(bwords[1]) && st.piped && !hasStdinRedirect(s))) {
			giveUp("source of a script it reads from a pipe or a process substitution")
		}
		if len(bwords) > 1 && stdinLike(bwords[1]) && !k.sourceStdin(s, env, st) {
			st.cwd, st.cwdKnown = "", false
		}
		if operands := withoutDashes(bwords[1:]); len(operands) > 0 {
			path := operands[0]
			if stdinLike(path) {
				path, _ = stdinFile(k, s)
			}
			k.noteRun(path, st, env, true)
		}
		return false
	case "find":
		k.hiddenCall(st, env)
		k.find(bwords, env, st)
		return false
	case ":", "true":
		return !shadowed && name == bwords[0]
	}
	if first != "git" {
		k.hiddenCall(st, env)
	}
	if first != "git" && first != "gh" && !hasDyn(words[0]) && k.runsFile(words[0]) {
		k.unreadScript(st)
		k.hiddenCall(st, env)
	}
	switch {
	case shells[first]:
		k.shell(words, env, st, s)
	case wrappers[first]:
		k.wrapper(words, env, st, s)
	case first == "gh" || first == "git":
		k.emit(words[1:], st, env, first)
	case first == "hub":
		k.emitHub(words[1:], st, env)
	case hasDyn(words[0]):
		k.dynamicWord(words)
	case !printers[first]:
		k.leader(words, st, env)
	}
	return false
}

// leader reads the words after a command that is not known to wrap another: a git or gh among them
// is run by it, with the arguments that follow.
func (k *walker) leader(words []string, st *state, env *envFx) {
	if k.a.prose > 0 {
		k.shellEscape(words, st, env)
		return
	}
	if strings.Contains(words[0], "/") || words[0] == "{}" || k.a.shadowed {
		k.noteRun(words[0], st, env, false)
	}
	k.noteProgramRuns(words, st, env)
	for position := 1; position < len(words); position++ {
		if tool := baseName(words[position]); tool == "gh" || tool == "git" {
			k.emit(words[position+1:], st, env, tool)
			return
		}
	}
	for position, w := range words[1:] {
		if hasDyn(w) && !k.globOnly(w, words[position+2:]) {
			k.dynamicCall(words[position+2:])
		}
	}
}

// ghSpellings are the words a call that opens a pull request or pushes is made of.
var ghSpellings = func() map[string]bool {
	out := maps.Clone(ghSubcommands)
	out["push"], out["send-pack"], out["pull-request"] = true, true, true
	return out
}()

// globOnly is true for a word that is only unquoted globs which cannot spell gh, git or hub, followed by
// no word that opens a pull request or pushes: the argument of a command such as `make *est *`.
func (k *walker) globOnly(w string, rest []string) bool {
	for _, r := range w {
		if isDynRune(r) && !k.a.globRunes[r] {
			return false
		}
	}
	pattern := k.a.raw(w)
	for _, name := range []string{"gh", "git", "hub"} {
		if globMatches(pattern, name) {
			return false
		}
	}
	return !slices.ContainsFunc(rest, func(word string) bool { return ghSpellings[word] })
}

// escapes are the words with which an interpreter that reads a here-document (psql, mysql, sqlite3,
// gdb, ftp, ed, vi, a script) runs the rest of the line as a shell command.
var escapes = setOf("!", ".shell", ".system", "shell", "system", "os.execute")

// shellEscape reads the rest of a line of a here-document body that starts with such a word, `\! cmd`,
// `!cmd`, `:!cmd`, `.shell cmd`, `system cmd` or `system "cmd"`, as the command the interpreter hands
// to a shell: what it changes reaches the statements after it, as the line is one shell command.
func (k *walker) shellEscape(words []string, st *state, env *envFx) {
	head := strings.TrimLeft(words[0], ":")
	rest := words[1:]
	switch {
	case strings.HasPrefix(head, "!") && len(head) > 1:
		rest = append([]string{head[1:]}, rest...)
	case !escapes[head]:
		return
	}
	if len(rest) == 0 {
		return
	}
	text := k.a.value(rest[0])
	if len(rest) != 1 || !hasSpace.MatchString(text) {
		var sb strings.Builder
		for index, w := range rest {
			if index > 0 {
				sb.WriteByte(' ')
			}
			if hasDyn(w) || plainWord.MatchString(w) {
				sb.WriteString(k.a.raw(w))
			} else {
				sb.WriteString(shellQuote(w))
			}
		}
		text = sb.String()
	}
	k.runInShell(text, env, st)
}

// find reads the commands that find runs through -exec, -execdir, -ok and -okdir.
func (k *walker) find(words []string, env *envFx, st *state) {
	for position := 1; position < len(words); position++ {
		switch words[position] {
		case "-exec", "-execdir", "-ok", "-okdir":
			end := position + 1
			for end < len(words) && words[end] != ";" && words[end] != "+" {
				end++
			}
			if end > position+1 {
				inner := inherit(st, env, false)
				k.simple(words[position+1:end], nil, &envFx{}, &inner, nil)
			}
			position = end
		}
	}
}

// aliasedAmong is true for a call whose words up to the builtin it runs, builtin and command included, may
// not be what they look like: one of them is an alias, or a write to the alias table was not read (a name
// built at run time, BASH_ALIASES, enable). Bash then runs something else, and the directory it would have
// changed stays.
func (k *walker) aliasedAmong(names []string, quoted bool) bool {
	if k.a.aliasUnread {
		return true
	}
	for index, name := range names {
		if _, ok := k.a.aliases[name]; ok && (index != 0 || !quoted) {
			return true
		}
	}
	return false
}

// enable gives up on a command that mentions a push or a pull request, here-documents included, and may
// stop the shell from running a builtin or replace it (-n or -f, spelled in any bundle of options or built
// at run time): cd, eval, builtin or command then run a program of that name or nothing, and the directory
// they would change stays.
func (k *walker) enable(args []string) {
	if (k.a.prose > 0 && k.a.dataBody) || !k.a.wholeMention {
		return
	}
	for _, w := range args {
		if w == "--" {
			return
		}
		if hasDyn(w) || (strings.HasPrefix(w, "-") && strings.ContainsAny(w, "nf")) {
			giveUp("enable may disable a builtin in a command that mentions a push or a pull request")
		}
	}
}

// unwrapBuiltin is the command that runs behind builtin and command, as behindWrapper reads their
// options: the builtins the shell handles in place are the same behind them. A lookup or an option the
// wrapper rejects stops the unwrapping, since nothing runs, and so does a word built at run time where an
// option or the command name may be: it may spell an option or a builtin that moves the directory, so the
// call stays the wrapper call it is.
func unwrapBuiltin(words []string) []string {
	for len(words) > 1 && !hasDyn(words[0]) && (words[0] == "builtin" || words[0] == "command") {
		start, ran, dyn := behindWrapper(words)
		if dyn || !ran {
			break
		}
		words = words[start:]
	}
	return words
}

// pushdOperand is the arguments of a `cd` that move the directory as the `pushd` with these arguments does:
// only a directory name does. Without an operand `pushd` swaps the two directories on top of the stack, and
// `+N` and `-N` rotate it; `-n` moves nothing, and any other option is an error that moves nothing. Each of
// them is returned as an argument `cd` cannot name (`-`), which leaves the directory unknown, as does a list of
// operands.
func pushdOperand(args []string) []string {
	rest := args
	if len(rest) > 0 && rest[0] == "--" {
		rest = rest[1:]
	}
	if len(rest) != 1 || strings.HasPrefix(rest[0], "-") || strings.HasPrefix(rest[0], "+") {
		return []string{"-"}
	}
	return []string{"--", rest[0]}
}

// setOptions notes the option that makes cd follow symbolic links physically: once it may be on, a
// directory reached with cd is not known. The same holds for `-r`, which makes cd fail.
func (k *walker) setOptions(args []string, st *state) {
	for index, w := range args {
		if physicalFlag.MatchString(w) || ((w == "-o" || w == "+o") && index+1 < len(args) && args[index+1] == "physical") {
			k.a.physical = true
			st.cwd, st.cwdKnown = "", false
		}
	}
	if k.setMayRestrict(args) {
		k.a.cdLost = true
	}
}

var restrictedFlag = regexp.MustCompile(`^-[A-Za-z]*r`)

// setMayRestrict is true for the options of `set` that may hold `-r` or `-P`: one given as a bundle with an
// `r` in it, or a word built at run time or with an unquoted glob in it before the first operand, which may
// split into several options or expand to a file named like one (`set -?`, `set *`).
func (k *walker) setMayRestrict(args []string) bool {
	for index := 0; index < len(args); index++ {
		w := args[index]
		switch {
		case k.runTime(w):
			return true
		case w == "--":
			return false
		case restrictedFlag.MatchString(w):
			return true
		case shortOptions.MatchString(w) && strings.Contains(w, "o"):
			if index+1 < len(args) && k.runTime(args[index+1]) {
				return true
			}
			index++
		case strings.HasPrefix(w, "-") || strings.HasPrefix(w, "+"):
		default:
			return false
		}
	}
	return false
}

var aliasPlain = regexp.MustCompile(`^[A-Za-z0-9_./ \t=-]+$`)

var aliasDeclarers = setOf("export", "declare", "typeset", "local", "readonly", "env", "eval", "read", "mapfile",
	"readarray", "printf", "getopts", "source", ".", "sudo", "xargs", "sh", "bash", "command", "builtin")

// aliasMayDeclare is true for an alias body that may assign a variable named by an argument: anything that is
// not plain words (a quote, a backslash, a $, a separator or an operator can spell or hide a declarer), or
// plain words with a declarer in them. A lone . counts only in command position.
func aliasMayDeclare(body string) bool {
	if !aliasPlain.MatchString(body) {
		return true
	}
	fields := strings.Fields(body)
	command := true
	for _, field := range fields {
		if aliasDeclarers[field] && (field != "." || command) {
			return true
		}
		command = command && strings.Contains(field, "=")
	}
	return false
}

var globSafe = regexp.MustCompile(`^[A-Za-z0-9_./:@%+,=*?\[\]-]+$`)

func shellQuote(word string) string {
	return "'" + strings.ReplaceAll(word, "'", `'\''`) + "'"
}

// deadAlias is the command line of an alias that bash may not expand where the guard reads it: defined in a
// subshell, a condition, a list or a text evaluated, or after expand_aliases was switched off.
const deadAlias = int(^uint(0) >> 1)

func (k *walker) defineAliases(args []string, env *envFx, st *state, s *syntax.Stmt) {
	unconditional := s != nil && s == k.a.topStmt && !s.Background && !s.Negated && !s.Coprocess && !k.a.mayHaveDiscarded()
	for _, w := range args {
		if hasDyn(w) {
			k.a.aliasUnread = true
		}
		name, value, ok := strings.Cut(w, "=")
		if !ok || name == "" {
			continue
		}
		text := k.a.value(value)
		k.a.aliases[name] = text
		k.a.aliasAt[name] = deadAlias
		if unconditional {
			k.a.aliasAt[name] = k.a.unit
		}
		k.script(text, inherit(st, env, false))
	}
}

// expandAlias runs an alias with its arguments as bash does. quoted says for each argument whether it has
// a quote or a backslash in it (nil when that is not known): the flag of an alias that ends in a blank
// survives such a word in bash. The guard looks it up as well, which bash does not.
func (k *walker) expandAlias(name, text string, args []string, quoted []bool, env *envFx, st *state) {
	expanded, next := k.aliasValue(text, map[string]bool{name: true})
	k.a.expanding[name] = true
	defer delete(k.a.expanding, name)
	dead := k.a.aliasDead
	defer func() { k.a.aliasDead = dead }()
	k.a.aliasDead = dead || k.a.inFunc > 0 || k.a.aliasOff || k.a.aliasAt[name] >= k.a.unit
	k.runWords(expanded, next, args, quoted, env, st)
	if strings.HasSuffix(text, " ") || strings.HasSuffix(text, "\t") {
		st.cwd, st.cwdKnown = "", false
	}
}

// runWords runs the text of an alias value followed by the words after it, in the state next that the value
// leaves, and so reads the words as bash does after an alias.
func (k *walker) runWords(expanded string, next aliasNext, args []string, quoted []bool, env *envFx, st *state) {
	var sb strings.Builder
	sb.WriteString(expanded)
	for i, w := range args {
		sb.WriteByte(' ')
		keep := i < len(quoted) && quoted[i]
		dyn := hasDyn(w)
		if next != nextNone && !dyn {
			if expansion, more, ok := k.aliasWord(w, nil); ok {
				sb.WriteString(expansion)
				if !keep {
					next = more
				}
				continue
			}
		}
		if next != nextNone && !keep {
			written := w
			if dyn {
				written = k.a.raw(w)
			}
			assign := assignPrefix.MatchString(written)
			if more, ok := next.after(written, assign); ok && (!assign || dyn || rawAssignment.MatchString(w)) {
				sb.WriteString(written)
				next = more
				continue
			}
		}
		if !keep {
			next = nextNone
		}
		if dyn {
			sb.WriteString(k.a.raw(w))
		} else if k.a.globText[w] && globSafe.MatchString(w) {
			sb.WriteString(w)
		} else if k.a.globText[w] && k.mentionsPushOrPR() && aliasMayDeclare(expanded) {
			giveUp("an alias is called with a glob word it cannot hand over unquoted")
		} else {
			sb.WriteString(shellQuote(w))
		}
	}
	k.runInShell(sb.String(), env, st)
}

// trapDef is a trap action; exit is set when only EXIT (or 0) installs it.
type trapDef struct {
	action string
	exit   bool
}

// aliasNext says how bash reads the word after an alias value. The word is looked up as an alias in every
// state but nextNone. In nextAssign an assignment word before it leaves it so, in nextCommand `time`, `!` and
// `coproc` do as well, and in nextTime and nextTimeOpt (after `time` and `time -p`) so do the options `-p` and `--`
// of `time`.
type aliasNext int

const (
	nextNone aliasNext = iota
	nextAlias
	nextAssign
	nextCommand
	nextTime
	nextTimeOpt
)

// after is the state after the word w, which is not an alias, and whether w leaves the lookup going;
// assign says the word is an assignment.
func (n aliasNext) after(w string, assign bool) (aliasNext, bool) {
	switch {
	case n == nextTime && w == "-p":
		return nextTimeOpt, true
	case (n == nextTime || n == nextTimeOpt) && w == "--":
		return nextCommand, true
	case n >= nextCommand && w == "time":
		return nextTime, true
	case n >= nextCommand && w == "!":
		return nextCommand, true
	case n >= nextCommand && w == "coproc":
		return nextCommand, true
	case n >= nextAssign && assign:
		return nextAssign, true
	}
	return nextNone, false
}

var (
	// assignPrefix is the start of a word that bash reads as an assignment.
	assignPrefix = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(?:\[[^\]]*\])?\+?=`)
	// rawAssignment is an assignment word that can be written back unquoted without changing how a shell
	// reads the text.
	rawAssignment = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(?:\[[^\]\s;&|()<>'"\\$` + "`" + `{}]+\])?\+?=[^\s;&|()<>'"\\$` + "`" + `{}]*$`)
)

// lastIsDash is true for the command of a `time` that is only `--`, which ends the options of `time`.
func lastIsDash(stmt *syntax.Stmt) bool {
	call, isCall := stmt.Cmd.(*syntax.CallExpr)
	return isCall && len(call.Assigns) == 0 && len(call.Args) == 1 && call.Args[0].Lit() == "--"
}

// timeDashCall is the command of a `time` whose first word is `--`, which the parser takes for the command
// and which is the end of the options of `time`.
func timeDashCall(clause *syntax.TimeClause) *syntax.CallExpr {
	if clause.Stmt == nil {
		return nil
	}
	cmd := clause.Stmt.Cmd
	for {
		pipe, isPipe := cmd.(*syntax.BinaryCmd)
		if !isPipe || (pipe.Op != syntax.Pipe && pipe.Op != syntax.PipeAll) {
			break
		}
		cmd = pipe.X.Cmd
	}
	call, isCall := cmd.(*syntax.CallExpr)
	if !isCall || len(call.Assigns) > 0 || len(call.Args) < 2 || call.Args[0].Lit() != "--" {
		return nil
	}
	return call
}

// endsInBlank is true for a value after which bash also expands the next word: it ends in a space or a
// tab, never a newline.
func endsInBlank(text string) bool {
	return strings.HasSuffix(text, " ") || strings.HasSuffix(text, "\t")
}

// aliasWord is what bash puts in place of the word w when it is looked up as an alias, and how the word
// after it is read. An alias being expanded in the same chain is left as it is.
func (k *walker) aliasWord(w string, active map[string]bool) (expansion string, next aliasNext, ok bool) {
	value, found := k.a.aliases[w]
	if !found || active[w] {
		return "", nextNone, false
	}
	k.tick()
	if active == nil {
		active = map[string]bool{}
	}
	active[w] = true
	defer delete(active, w)
	expansion, next = k.aliasValue(value, active)
	return expansion, next, true
}

// aliasValue is an alias value with the aliases that bash looks up in it written out, and how the word
// after it is read. The first word of every command of the value is looked up, and a word after an alias
// that asks for it, a quoted word between them not ending that; an alias being expanded is not looked up.
// After a value that is empty, ends in a blank, `;`, `&` or a newline, or whose last command
// ends on such an alias, a bare assignment, a redirection, `!` or `time`, bash looks up the next word as
// the start of a command, and so it does after a last word with a quote or a backslash in it.
func (k *walker) aliasValue(value string, active map[string]bool) (expansion string, next aliasNext) {
	if strings.TrimSpace(value) == "" {
		return value, nextCommand
	}
	if endsInBlank(value) {
		next = nextAlias
	}
	if last := strings.TrimRight(value, " \t"); strings.HasSuffix(last, ";") || strings.HasSuffix(last, "&") || strings.HasSuffix(last, "\n") {
		next = nextCommand
	}
	file, err := parseShell(value, k.a.deadline)
	if err != nil {
		return value, next
	}
	if len(file.Stmts) > 0 {
		leaf := file.Stmts[len(file.Stmts)-1]
		for {
			binary, isBinary := leaf.Cmd.(*syntax.BinaryCmd)
			if !isBinary {
				break
			}
			leaf = binary.Y
		}
		if clause, isTime := leaf.Cmd.(*syntax.TimeClause); isTime {
			switch {
			case clause.Stmt == nil && clause.PosixFormat:
				next = nextTimeOpt
			case clause.Stmt == nil:
				next = nextTime
			case lastIsDash(clause.Stmt):
				next = nextCommand
			}
		}
		if leaf.Cmd == nil {
			next = max(next, nextAssign)
			if leaf.Negated {
				next = nextCommand
			}
		}
	}
	type edit struct {
		from, to int
		text     string
	}
	var edits []edit
	dashCalls := map[*syntax.CallExpr]bool{}
	lastEnd := -1
	lastNext, lastQuoted := nextNone, false
	syntax.Walk(file, func(n syntax.Node) bool {
		if clause, isTime := n.(*syntax.TimeClause); isTime {
			if dash := timeDashCall(clause); dash != nil {
				dashCalls[dash] = true
			}
			return true
		}
		call, isCall := n.(*syntax.CallExpr)
		if !isCall {
			return true
		}
		pending := nextCommand
		if len(call.Assigns) > 0 {
			pending = nextAssign
		}
		start := 0
		if dashCalls[call] {
			start = 1
		}
		for position := start; position < len(call.Args); position++ {
			word := call.Args[position]
			from, to := int(word.Pos().Offset()), int(word.End().Offset())
			lit, plain := sourceLiteral(word, value)
			if pending != nextNone && plain {
				if replaced, more, ok := k.aliasWord(lit, active); ok {
					edits = append(edits, edit{from, to, replaced})
					pending = more
					continue
				}
			}
			if position > start && pending != nextNone && quotedNode(word) {
				continue
			}
			if !plain {
				lit = ""
			}
			pending, _ = pending.after(lit, assignPrefix.MatchString(value[from:to]))
		}
		if end := int(call.End().Offset()); end >= lastEnd {
			lastEnd = end
			closed := strings.TrimSpace(value[end:]) == ""
			lastNext = nextNone
			if closed {
				lastNext = pending
			}
			lastQuoted = closed && len(call.Args) > 0 && strings.ContainsAny(value[call.Args[len(call.Args)-1].Pos().Offset():end], "\\'\"")
		}
		return true
	})
	sort.Slice(edits, func(i, j int) bool { return edits[i].from < edits[j].from })
	var sb strings.Builder
	pos := 0
	for _, e := range edits {
		if e.from < pos {
			giveUp("an alias chain this hook cannot read")
		}
		sb.WriteString(value[pos:e.from])
		sb.WriteString(e.text)
		pos = e.to
	}
	sb.WriteString(value[pos:])
	next = max(next, lastNext)
	if lastQuoted {
		next = max(next, nextAlias)
	}
	return sb.String(), next
}

// quotedNode is true for a word with a quote or a backslash of its own: bash does not look it up as an
// alias, and it does not end the lookup of the words after an alias that ends in a blank.
func quotedNode(word *syntax.Word) bool {
	for _, part := range word.Parts {
		switch p := part.(type) {
		case *syntax.SglQuoted, *syntax.DblQuoted:
			return true
		case *syntax.Lit:
			if strings.Contains(p.Value, `\`) {
				return true
			}
		}
	}
	return false
}

// tailOf drops the first flag of a list that may be absent.
func tailOf(flags []bool) []bool {
	if len(flags) == 0 {
		return nil
	}
	return flags[1:]
}

// sourceLiteral is the text of a word made of one unquoted literal, the only kind bash looks up as an alias.
func sourceLiteral(word *syntax.Word, source string) (string, bool) {
	if len(word.Parts) != 1 {
		return "", false
	}
	lit, ok := word.Parts[0].(*syntax.Lit)
	from, to := int(word.Pos().Offset()), int(word.End().Offset())
	if !ok || from < 0 || to > len(source) || source[from:to] != lit.Value {
		return "", false
	}
	return lit.Value, true
}

// trap reads the action of `trap action signal...`, which the shell runs later.
// A `--` or `-p` anywhere is dropped, an action spelled that way included.
func (k *walker) trap(args []string, env *envFx, st *state) {
	var words []string
	for _, w := range args {
		if w != "--" && w != "-p" {
			words = append(words, w)
		}
	}
	if len(words) > 1 && words[0] != "" && words[0] != "-" {
		def := trapDef{action: words[0], exit: exitOnly(words[1:])}
		key := "run|" + def.action
		if def.exit {
			key = "exit|" + def.action
		}
		if k.a.trapSeen == nil {
			k.a.trapSeen = map[string]bool{}
		}
		if !k.a.trapSeen[key] {
			if len(k.a.traps) >= maxTraps {
				giveUp("too many traps to judge (more than %d)", maxTraps)
			}
			k.a.trapSeen[key] = true
			k.a.traps = append(k.a.traps, def)
		}
		k.runTrap(def, env, st)
	}
}

// runTrap reads a trap action that may have run, in a copy of the state: what it may have set stays set
// (an EXIT action sets nothing, it runs after every command), and a directory it changes makes the
// directory unknown, since the signal may or may not have come.
func (k *walker) runTrap(def trapDef, env *envFx, st *state) {
	was := k.a.inTrap
	k.a.inTrap = true
	defer func() { k.a.inTrap = was }()
	inner := inherit(st, env, false)
	before := inner
	k.runScript(def.action, &inner)
	if def.exit {
		return
	}
	st.clear = st.clear || inner.clear
	st.gitCfg = st.gitCfg || inner.gitCfg
	st.gitAlias = st.gitAlias || inner.gitAlias
	st.gitDir = st.gitDir || inner.gitDir
	st.cmdVar = st.cmdVar || inner.cmdVar
	if inner.cwd != before.cwd || inner.cwdKnown != before.cwdKnown {
		st.cwd, st.cwdKnown = "", false
	}
}

// rerunTraps reads again every trap that runs between commands, at each function definition and before
// each git or gh call: the function, alias or variable an action names may have changed since it was
// installed.
func (k *walker) rerunTraps(st *state) {
	k.rerun(st, false)
}

// rerunAllTraps reads every trap again, EXIT ones included, with the state the command ends in.
func (k *walker) rerunAllTraps(st *state) {
	k.rerun(st, true)
}

func (k *walker) rerun(st *state, exits bool) {
	if k.a.rerunning {
		return
	}
	k.a.rerunning = true
	defer func() { k.a.rerunning = false }()
	for index := 0; index < len(k.a.traps); index++ {
		if def := k.a.traps[index]; exits || !def.exit {
			k.runTrap(def, &envFx{}, st)
		}
	}
}

// exitOnly is true for signals that are all EXIT (or 0): its action runs when the shell ends, after every
// command. Any other signal can be sent to the shell with kill, so its action runs in the shell between
// commands.
func exitOnly(signals []string) bool {
	for _, signal := range signals {
		if hasDyn(signal) || (signal != "0" && strings.ToUpper(signal) != "EXIT") {
			return false
		}
	}
	return true
}

func (k *walker) eval(words []string, env *envFx, st *state) {
	for _, w := range words[1:] {
		if hasDyn(w) {
			k.noteDynRuns(k.a.raw(w), st, env, true)
		}
	}
	k.runInShell(strings.Join(words[1:], " "), env, st)
}

// runInShell reads text that the current shell runs (eval, an alias): what it changes in the working
// directory, the environment and the git and gh settings reaches the commands that follow.
func (k *walker) runInShell(text string, env *envFx, st *state) {
	inner := inherit(st, env, false)
	before := inner
	k.runScript(text, &inner)
	carryBack(before, inner, st)
}

// carryBack copies to st what a script run in place changed: before is its state at the start, after at
// the end.
func carryBack(before, inner state, st *state) {
	if inner.cwdKnown != before.cwdKnown || inner.cwd != before.cwd {
		st.cwd, st.cwdKnown = inner.cwd, inner.cwdKnown
	}
	if inner.clear != before.clear {
		st.clear = inner.clear
	}
	if inner.hidden != before.hidden {
		st.hidden = inner.hidden
	}
	if inner.gitCfg != before.gitCfg {
		st.gitCfg = inner.gitCfg
	}
	if inner.gitAlias != before.gitAlias {
		st.gitAlias = inner.gitAlias
	}
	if inner.gitDir != before.gitDir {
		st.gitDir = inner.gitDir
	}
	if inner.cmdVar != before.cmdVar {
		st.cmdVar = inner.cmdVar
	}
	if inner.ghRepo != before.ghRepo || inner.ghRepoSet != before.ghRepoSet || inner.ghRepoAmbiguous != before.ghRepoAmbiguous {
		st.ghRepo, st.ghRepoSet, st.ghRepoAmbiguous = inner.ghRepo, inner.ghRepoSet, inner.ghRepoAmbiguous
	}
	if inner.ghRepoReadonly != before.ghRepoReadonly {
		st.ghRepoReadonly = inner.ghRepoReadonly
	}
}

// stdinLike is true for a shell script argument that names the shell's own standard input.
func stdinLike(script string) bool {
	return script == "-" || script == "/dev/stdin" || strings.HasPrefix(script, "/dev/fd/") || (strings.HasPrefix(script, "/proc/") && !unknownDirectory.MatchString(filepath.Clean(script)))
}

// shellScript is the script file a shell is given after its options; found is false when it reads its
// standard input (no file, or -s).
func shellScript(words []string) (script string, found bool) {
	valueOptions := setOf("-o", "+o", "-O", "+O", "--rcfile", "--init-file")
	for position := 1; position < len(words); position++ {
		switch word := words[position]; {
		case word == "--":
			if position+1 < len(words) {
				return words[position+1], true
			}
			return "", false
		case shellStdinFlag.MatchString(word):
			return "", false
		case valueOptions[word]:
			position++
		case word == "-":
			return word, true
		case strings.HasPrefix(word, "-") || strings.HasPrefix(word, "+"):
		default:
			return word, true
		}
	}
	return "", false
}

// readsProcSubstitution is true when the standard input of s is a process substitution.
func readsProcSubstitution(s *syntax.Stmt) bool {
	if s == nil {
		return false
	}
	for _, r := range s.Redirs {
		if r.Op == syntax.RdrIn && r.Word != nil {
			for _, part := range r.Word.Parts {
				if _, ok := part.(*syntax.ProcSubst); ok {
					return true
				}
			}
		}
	}
	return false
}

func hasStdinRedirect(s *syntax.Stmt) bool {
	if s == nil {
		return false
	}
	for _, r := range s.Redirs {
		if (r.N == nil || r.N.Value == "0") && (r.Op == syntax.RdrIn || r.Op == syntax.Hdoc || r.Op == syntax.DashHdoc || r.Op == syntax.WordHdoc) {
			return true
		}
	}
	return false
}

// readsPipedScript is true for a shell, called with words, that takes its script from a pipe.
func readsPipedScript(words []string, st *state, s *syntax.Stmt) bool {
	if !st.piped || hasStdinRedirect(s) {
		return false
	}
	script, found := shellScript(words)
	return !found || stdinLike(script)
}

// shellCommand is the string a shell given -c runs: the first word after the -c that is not an option
// of the shell.
func shellCommand(words []string, flag int) (string, bool) {
	valueOptions := setOf("-o", "+o", "-O", "+O", "--rcfile", "--init-file")
	for position := flag + 1; position < len(words); position++ {
		switch word := words[position]; {
		case valueOptions[word]:
			position++
		case strings.HasPrefix(word, "-") || strings.HasPrefix(word, "+"):
		default:
			return word, true
		}
	}
	return "", false
}

// procSubstitution is true for a word that is a process substitution, `<(...)`.
func (k *walker) procSubstitution(word string) bool {
	return hasDyn(word) && strings.HasPrefix(k.a.raw(word), "<(")
}

// shellNoExec is true for a shell whose last setting of noexec among its options is on (-n, -o noexec): it
// reads its script and runs none of it. +n and +o noexec turn it off again, and an interactive shell (-i)
// ignores it.
func shellNoExec(words []string) bool {
	valueOptions := setOf("-O", "+O", "--rcfile", "--init-file")
	noexec, interactive := false, false
	for position := 1; position < len(words); position++ {
		word := words[position]
		switch {
		case word == "--" || !strings.HasPrefix(word, "-") && !strings.HasPrefix(word, "+"):
			return noexec && !interactive
		case word == "-o" || word == "+o":
			if position+1 < len(words) && words[position+1] == "noexec" {
				noexec = word == "-o"
			}
			position++
		case valueOptions[word]:
			position++
		case shortOptions.MatchString(word):
			if strings.Contains(word, "n") {
				noexec = word[0] == '-'
			}
			if strings.Contains(word, "i") {
				interactive = word[0] == '-'
			}
		}
	}
	return noexec && !interactive
}

var shortOptions = regexp.MustCompile(`^[-+][A-Za-z]+$`)

// shellLosesCd is true for a shell started restricted (`-r`, `--restricted`, `rbash`): cd fails in it, so the
// directory a cd names is not known.
func shellLosesCd(words []string) bool {
	if baseName(words[0]) == "busybox" && len(words) > 1 {
		words = words[1:]
	}
	if strings.TrimLeft(baseName(words[0]), "-") == "rbash" {
		return true
	}
	valueOptions := setOf("-o", "+o", "-O", "+O", "--rcfile", "--init-file")
	for position := 1; position < len(words); position++ {
		word := words[position]
		switch {
		case word == "--" || !strings.HasPrefix(word, "-") && !strings.HasPrefix(word, "+"):
			return false
		case word == "--restricted" || restrictedFlag.MatchString(word):
			return true
		case valueOptions[word]:
			position++
		}
	}
	return false
}

// wrappedShellRestricted is true for a wrapper line whose first shell is started restricted, as shellLosesCd
// reads it from the shell word on, or under the name rbash by a wrapper that sets the name a program is
// started under (`exec -a rbash bash -c ...`, `env --argv0=rbash bash`): cd fails in it, so the directory a cd
// names is not known. A word before the shell that is named rbash counts, whatever option takes it.
func wrappedShellRestricted(words []string) bool {
	for position := 1; position < len(words); position++ {
		tool := baseName(words[position])
		switch {
		case printers[tool] || tool == "gh" || tool == "git" || tool == "hub":
			return false
		case shells[tool]:
			if shellLosesCd(words[position:]) {
				return true
			}
			for _, before := range words[1:position] {
				if _, value, glued := strings.Cut(before, "="); glued {
					before = value
				}
				if strings.TrimLeft(baseName(before), "-") == "rbash" {
					return true
				}
			}
			return false
		}
	}
	return false
}

func (k *walker) shell(words []string, env *envFx, st *state, s *syntax.Stmt) {
	if shellNoExec(words) {
		return
	}
	if shellLosesCd(words) && !st.cdLost {
		st.cdLost = true
		defer func() { st.cdLost = false }()
	}
	k.rcFile(words)
	k.noteStartFiles(words, env, st)
	for position := 1; position < len(words); position++ {
		if shellCFlag.MatchString(words[position]) {
			if text, ok := shellCommand(words, position); ok {
				if hasDyn(text) {
					k.noteDynRuns(k.a.raw(text), st, env, false)
				}
				k.script(text, inherit(st, env, false))
				return
			}
		}
	}
	if _, found := shellScript(words); found || hasStdinRedirect(s) {
		k.unreadScript(st)
		k.hiddenCall(st, env)
	}
	if script, found := shellScript(words); found && k.procSubstitution(script) {
		giveUp("a shell that runs a script it reads from a process substitution")
	}
	if readsProcSubstitution(s) {
		giveUp("a shell that runs a script it reads from a process substitution")
	}
	if readsPipedScript(words, st, s) {
		k.notePipedText(s)
		giveUp("a shell that runs a script it reads from a pipe")
	}
	k.noteShellRun(words, env, st, s)
}

// noteShellRun notes the file a shell runs: the script it is given, or the file its standard input is
// redirected from when it reads its program from there.
func (k *walker) noteShellRun(words []string, env *envFx, st *state, s *syntax.Stmt) {
	if baseName(words[0]) == "busybox" && len(words) > 1 {
		words = words[1:]
	}
	script, found := shellScript(words)
	if found && !stdinLike(script) {
		k.noteRun(script, st, env, false)
		return
	}
	if path, redirected := stdinFile(k, s); redirected {
		k.noteRun(path, st, env, false)
	}
}

// stdinFile is the path a statement's standard input is redirected from.
func stdinFile(k *walker, s *syntax.Stmt) (string, bool) {
	if s == nil {
		return "", false
	}
	for _, r := range s.Redirs {
		if r.Op == syntax.RdrIn && (r.N == nil || r.N.Value == "0") && r.Word != nil {
			return k.staticWords([]*syntax.Word{r.Word})[0], true
		}
	}
	return "", false
}

// withoutDashes is the words that do not start with a dash.
func withoutDashes(words []string) []string {
	var out []string
	for _, w := range words {
		if !strings.HasPrefix(w, "-") {
			out = append(out, w)
		}
	}
	return out
}

// envText is a word of env without the -S or --split-string= it may start with: what is left is a
// command line that env splits and runs.
func envText(text string) string {
	if loc := envSplitFlag.FindStringIndex(text); loc != nil {
		return text[loc[1]:]
	}
	return text
}

func startsDyn(word string) bool {
	r, _ := utf8.DecodeRuneInString(word)
	return isDynRune(r)
}

func (k *walker) wrapper(words []string, env *envFx, st *state, s *syntax.Stmt) {
	first := baseName(words[0])
	inEnv, inExec, inSudo := first == "env", first == "exec", first == "sudo"
	resets, preserves, viaXargs := resetters[first], false, first == "xargs"
	replace := ""
	if viaXargs {
		replace = xargsReplacement(words)
	}
	chdir, skip := false, false
	shellAt := -1
	wrapsFile := false
	if wrappedShellRestricted(words) && !st.cdLost {
		st.cdLost = true
		defer func() { st.cdLost = false }()
	}
	reset := func() {
		if resets && !preserves {
			env.clear = true
		}
	}
	defer func() {
		reset()
		k.noteWrapped(words, env, st, s)
	}()
	for position := 1; position < len(words); position++ {
		word := words[position]
		if skip {
			skip = false
			continue
		}
		tool := baseName(word)
		if printers[tool] {
			break
		}
		if tool == "gh" || tool == "git" || tool == "hub" {
			from := st
			if chdir {
				moved := *st
				moved.cwd, moved.cwdKnown = "", false
				from = &moved
			}
			args := words[position+1:]
			if viaXargs {
				args = append(append([]string{}, args...), k.a.addDyn("$XARGS"))
			}
			reset()
			if tool == "hub" {
				k.emitHub(args, from, env)
			} else {
				k.emit(args, from, env, tool)
			}
			return
		}
		if shells[tool] && shellAt < 0 {
			shellAt = position
		}
		if !hasDyn(word) && k.runsFile(word) {
			wrapsFile = true
		}
		if resetters[tool] {
			resets = true
		}
		if resets && (word == "-E" || word == "-m" || strings.HasPrefix(word, "--preserve-env")) {
			preserves = true
		}
		switch {
		case tool == "xargs":
			viaXargs, replace = true, xargsReplacement(words[position:])
		case tool == "env":
			inEnv = true
		case tool == "sudo":
			inSudo = true
		case tool == "exec":
			inExec = true
		case inExec && word == "-a":
			skip = true
		case inExec && shellCFlag.MatchString(word):
			env.clear = true
		case inEnv && (word == "--chdir" || strings.HasPrefix(word, "--chdir=") || envChdirFlag.MatchString(word)):
			chdir = true
		case inSudo && (word == "--chdir" || strings.HasPrefix(word, "--chdir=") || sudoChdirFlag.MatchString(word)):
			chdir = true
		case inEnv:
			switch word {
			case "-i", "--ignore-environment", "-":
				env.clear = true
			case "-u", "--unset":
				if position+1 < len(words) && (words[position+1] == claudeCode || hasDyn(words[position+1])) {
					env.clear = true
				}
				if position+1 < len(words) {
					k.homeUnseen(words[position+1], st, env)
					env.noteUnset(words[position+1])
				}
				skip = true
			case "-u" + claudeCode, "--unset=" + claudeCode:
				env.clear = true
			default:
				if strings.HasPrefix(word, "-u") && !strings.HasPrefix(word, "--") {
					k.homeUnseen(word[2:], st, env)
					env.noteUnset(word[2:])
				}
				if strings.HasPrefix(word, "--unset=") {
					k.homeUnseen(word[8:], st, env)
					env.noteUnset(word[8:])
				}
				_, _, assigns := splitAssignment(word)
				dynName := startsDyn(word) || (hasDyn(word) && !assigns && strings.Contains(k.a.raw(word), "="))
				if dynName || ((strings.HasPrefix(word, "-u") || strings.HasPrefix(word, "--unset=")) && hasDyn(word)) {
					env.clear = true
				}
				if k.a.globText[word] && k.mentionsPushOrPR() {
					giveUp("a word with a glob among the assignments of env, which may expand to NAME=value")
				}
				env.cmdVar = env.cmdVar || dynName
				env.noteWord(k.a.unansi(word))
				if name, value, ok := splitAssignment(k.a.unansi(word)); ok {
					k.commandVar(name, value, st, env)
				}
				k.hiddenWord(word, st, env)
				k.xargsAssignment(word, replace, st, env)
			}
		}
		text := k.a.value(word)
		if inEnv {
			text = envText(text)
		}
		if hasSpace.MatchString(text) {
			reset()
			k.script(text, inherit(st, env, chdir))
		}
	}
	if shellAt >= 0 || wrapsFile {
		k.unreadScript(st)
		k.hiddenCall(st, env)
	}
	if shellAt >= 0 && st.piped && (viaXargs || readsPipedScript(words[shellAt:], st, nil)) {
		k.notePipedText(s)
		giveUp("a wrapped shell that runs a script it reads from a pipe")
	}
	for position, w := range words[1:] {
		if hasDyn(w) {
			k.dynamicWord(words[position+1:])
		}
	}
}

func (k *walker) dynamicWord(words []string) {
	if k.a.pushMentioned {
		giveUp("a command word built at run time in a command that mentions push")
	}
	if raw := k.a.raw(words[0]); (k.a.prCreateMentioned || (k.a.openingMentioned && !k.a.dataBody)) && (k.a.prose == 0 || (!strings.HasPrefix(raw, "$(") && !strings.HasPrefix(raw, "`"))) {
		giveUp("a command word built at run time in a command that mentions opening a pull request")
	}
	k.dynamicCall(words[1:])
}

// dynamicCall refuses the words that follow a word built at run time (which may be gh or git) when
// they spell a pull request, an API call that may open one, or a push around the hooks.
func (k *walker) dynamicCall(rest []string) {
	for index, w := range rest {
		if w != "push" && w != "send-pack" {
			continue
		}
		if reasons, _ := pushReasonsOf(w, rest[index+1:], &state{}, &envFx{}); len(reasons) > 0 {
			giveUp("a command word built at run time followed by a push around the hooks")
		}
	}
	literalAPI, runTimeWord, prSeen := false, false, false
	for _, w := range rest {
		if prSeen && (w == "create" || w == "new" || w == "ready" || hasDyn(w)) {
			giveUp("a command word built at run time followed by `pr create`")
		}
		prSeen = prSeen || w == "pr" || hasDyn(w)
		literalAPI = literalAPI || w == "api"
		runTimeWord = runTimeWord || hasDyn(w)
	}
	if literalAPI || runTimeWord {
		if h := k.ghHit(rest); h != nil {
			giveUp("a command word built at run time followed by a gh call that opens a pull request")
		}
	}
	if !literalAPI && !runTimeWord {
		return
	}
	for _, w := range rest {
		text := k.a.raw(w)
		pulls := apiGraphQL.MatchString(text) || apiPullsPath.MatchString(k.apiPath(w))
		if pulls || (literalAPI && sendingWord.MatchString(text)) {
			giveUp("a command word built at run time followed by an API call that may open a pull request")
		}
	}
}

// emitHub reads a hub call as git does and as gh does: `hub pull-request` opens a pull request as
// `gh pr create` does, with `-h` for `--head`, and hub's `api` and `pr` are gh's.
func (k *walker) emitHub(args []string, st *state, env *envFx) {
	k.emit(args, st, env, "git")
	ghArgs, from := args, st
	for index := 0; index < len(args); index++ {
		arg := args[index]
		switch {
		case hasDyn(cutAt(arg, "=")):
			giveUp("hub with a subcommand or an option built at run time")
		case arg == "-C" || arg == "-c" || arg == "--git-dir" || arg == "--work-tree" || arg == "--namespace":
			if arg == "-C" || arg == "--git-dir" || arg == "--work-tree" {
				moved := *st
				moved.cwd, moved.cwdKnown = "", false
				from = &moved
			}
			index++
			continue
		case strings.HasPrefix(arg, "-"):
			continue
		case arg == "pull-request":
			ghArgs = []string{"pr", "create"}
			for _, rest := range args[index+1:] {
				switch {
				case rest == "-h":
					rest = "--head"
				case strings.HasPrefix(rest, "-h") && !strings.HasPrefix(rest, "--") && len(rest) > 2:
					rest = "--head=" + rest[2:]
				}
				ghArgs = append(ghArgs, rest)
			}
		}
		break
	}
	k.emit(ghArgs, from, env, "gh")
}

const ghRepoUnreadable = "GH_REPO is set on some paths to this call and not on others, to different values, or to a value " +
	"or by a write this hook cannot read (built at run time, read from input, appended to or declared local)"

func (k *walker) emit(args []string, st *state, env *envFx, tool string) {
	k.rerunTraps(st)
	if (st.cmdVar || env.cmdVar) && k.mentionsPushOrPR() {
		giveUp("a variable that %s runs as a command or reads as configuration is set from a name or a value built at run time", tool)
	}
	if tool == "gh" {
		h := k.ghHit(args)
		if h == nil {
			return
		}
		if h.repo == "" {
			switch {
			case env.ghRepoSet && env.ghRepo != "":
				h.repo = env.ghRepo
			case st.ghRepoSet:
				h.repo = st.ghRepo
			}
			if h.repoUnreadable == "" && ((st.ghRepoAmbiguous && !env.ghRepoSet) ||
				((env.ghRepoAppend || (env.ghRepoUnset && !env.ghRepoSet)) && (st.ghRepoSet || st.ghRepoAmbiguous))) {
				h.repoUnreadable = ghRepoUnreadable
			}
		}
		if h.repoUnreadable == "" && hasDyn(h.repo) {
			h.repoUnreadable = "the repository it names is built at run time"
		}
		h.envRepo = k.a.ghRepoMentioned || env.ghRepoSet
		h.repo, h.head, h.target = k.a.raw(h.repo), k.a.raw(h.head), k.a.raw(h.target)
		k.a.add(h, st.cwd, st.cwdKnown && !env.gitDir && !st.gitDir)
		return
	}
	if h, cwd, known := k.gitHit(args, st, env); h != nil {
		k.a.add(h, cwd, known)
	}
}

// runsFile is true for a command word that names a script by a path or by a `.sh` name: a file the
// command may have written and runs. A path into a system directory is a program the command did not write.
// In the body of a here-document or here-string, which may be data (`read HOME <<< /x`), only a relative
// or home path and a `.sh` name count.
func (k *walker) runsFile(word string) bool {
	if assignment.MatchString(word) {
		return false
	}
	if strings.HasSuffix(word, ".sh") {
		return true
	}
	if k.a.prose > 0 {
		return strings.HasPrefix(word, "./") || strings.HasPrefix(word, "../") || strings.HasPrefix(word, "~/")
	}
	if !strings.Contains(word, "/") {
		return false
	}
	if strings.Contains(word, "//") || hasDotSegment(word) {
		return true
	}
	for _, dir := range []string{"/usr/bin/", "/usr/sbin/", "/bin/", "/sbin/"} {
		if strings.HasPrefix(word, dir) {
			return false
		}
	}
	return true
}

// hasDotSegment is true for a path with a `.` or `..` segment, which can leave the system directory it
// starts with.
func hasDotSegment(path string) bool {
	for _, segment := range strings.Split(path, "/") {
		if segment == "." || segment == ".." {
			return true
		}
	}
	return false
}

// sourceStdin reads the here-document or here-string that `source /dev/stdin` runs as code of the current
// shell, so a cd in it moves the directory of the commands after it. It reports whether the statement has
// one: a here-document on a function call or a group that encloses the statement, or a redirection of the
// standard input from elsewhere, is not followed, and what `source` runs may move the directory.
func (k *walker) sourceStdin(s *syntax.Stmt, env *envFx, st *state) bool {
	if s == nil {
		return false
	}
	for _, r := range s.Redirs {
		if r.N != nil && r.N.Value != "0" {
			continue
		}
		switch r.Op {
		case syntax.Hdoc, syntax.DashHdoc:
			k.runInShell(k.heredocText(r), env, st)
			return true
		case syntax.WordHdoc:
			k.runInShell(k.word(r.Word)+"\n", env, st)
			return true
		}
	}
	return false
}
