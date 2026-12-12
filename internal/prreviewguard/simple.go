package prreviewguard

import (
	"strings"
	"unicode/utf8"

	"mvdan.cc/sh/v3/syntax"
)

// simple reads one command whose words are resolved; it reports a command that cannot fail.
func (k *walker) simple(words []string, env *envFx, st *state, s *syntax.Stmt) bool {
	if len(words) > 1 && assignment.MatchString(words[0]) {
		env.noteWord(words[0])
		return k.simple(words[1:], env, st, s)
	}
	quoted := k.a.quotedWord
	k.a.quotedWord = false
	first := baseName(words[0])
	if def, ok := k.a.funcs[words[0]]; ok {
		k.callFunc(def, st)
	}
	if text, ok := k.a.aliases[words[0]]; ok && !k.a.expanding[words[0]] && !quoted {
		k.expandAlias(words[0], text, words[1:], env, st)
	}
	bwords := unwrapBuiltin(words)
	aliased := k.a.aliasDead || k.aliasedAmong(words[:len(words)-len(bwords)+1], quoted)
	name := bwords[0]
	if native := baseName(name); native == "find" || native == "printf" || native == "true" || native == ":" {
		name = native
	}
	switch name {
	case "cd", "pushd":
		if aliased {
			st.cwd, st.cwdKnown = "", false
			return false
		}
		return k.changeDir(bwords[1:], st)
	case "popd":
		st.cwd, st.cwdKnown = "", false
		return false
	case "unset":
		for _, w := range bwords[1:] {
			if w == claudeCode || hasDyn(w) {
				st.clear = true
			}
		}
		return k.unsetCannotFail(bwords[1:])
	case "read", "mapfile", "readarray", "getopts", "printf":
		for _, written := range writtenNames(name, bwords[1:]) {
			if base, _, _ := strings.Cut(written, "["); base == claudeCode || hasDyn(written) {
				st.clear = true
			}
			writesCommandVar(written, st)
		}
		return false
	case "set":
		k.setOptions(bwords[1:], st)
		return setCannotFail(bwords[1:])
	case "shopt":
		for _, w := range bwords[1:] {
			if strings.Contains(w, "lastpipe") {
				giveUp("shopt %s changes how the shell runs the next commands", w)
			}
		}
		if shoptUnsetsAliases(bwords[1:]) {
			k.a.aliasOff = true
		}
		return shoptCannotFail(bwords[1:])
	case "alias":
		k.defineAliases(bwords[1:], env, st, s)
		return aliasCannotFail(bwords[1:])
	case "unalias":
		for _, w := range bwords[1:] {
			if w == "-a" || hasDyn(w) {
				k.a.aliasOff = true
			}
			k.a.aliasAt[w] = deadAlias
		}
		return len(bwords) == 2 && bwords[1] == "-a"
	case "trap":
		k.trap(bwords[1:], env, st)
		return trapCannotFail(bwords[1:])
	case "eval":
		k.eval(bwords, env, st)
		if aliased {
			st.cwd, st.cwdKnown = "", false
		}
		return false
	case "enable":
		k.enable(bwords[1:])
		return false
	case "source", ".":
		if len(bwords) > 1 && (k.procSubstitution(bwords[1]) || (stdinLike(bwords[1]) && st.piped && !hasStdinRedirect(s))) {
			giveUp("source of a script it reads from a pipe or a process substitution")
		}
		return false
	case "find":
		k.find(bwords, st)
		return false
	case ":", "true":
		return true
	}
	switch {
	case shells[first]:
		k.shell(words, env, st, s)
	case wrappers[first]:
		k.wrapper(words, env, st)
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
	for position := 1; position < len(words); position++ {
		if tool := baseName(words[position]); tool == "gh" || tool == "git" {
			k.emit(words[position+1:], st, env, tool)
			return
		}
	}
	for position, w := range words[1:] {
		if hasDyn(w) {
			k.dynamicCall(words[position+2:])
		}
	}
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
func (k *walker) find(words []string, st *state) {
	for position := 1; position < len(words); position++ {
		switch words[position] {
		case "-exec", "-execdir", "-ok", "-okdir":
			end := position + 1
			for end < len(words) && words[end] != ";" && words[end] != "+" {
				end++
			}
			if end > position+1 {
				inner := *st
				k.simple(words[position+1:end], &envFx{}, &inner, nil)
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
		if _, ok := k.a.aliases[name]; ok && !(index == 0 && quoted) {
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

// setOptions notes the option that makes cd follow symbolic links physically: once it may be on, a
// directory reached with cd is not known.
func (k *walker) setOptions(args []string, st *state) {
	for index, w := range args {
		if physicalFlag.MatchString(w) || ((w == "-o" || w == "+o") && index+1 < len(args) && args[index+1] == "physical") {
			k.a.physical = true
			st.cwd, st.cwdKnown = "", false
		}
	}
}

func shellQuote(word string) string {
	return "'" + strings.ReplaceAll(word, "'", `'\''`) + "'"
}

// deadAlias is the command line of an alias that bash may not expand where the guard reads it: defined in a
// subshell, a condition, a list or a text evaluated, or after expand_aliases was switched off.
const deadAlias = int(^uint(0) >> 1)

func (k *walker) defineAliases(args []string, env *envFx, st *state, s *syntax.Stmt) {
	unconditional := s != nil && s == k.a.topStmt && !s.Background && !s.Negated && !s.Coprocess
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

func (k *walker) expandAlias(name, text string, args []string, env *envFx, st *state) {
	var sb strings.Builder
	sb.WriteString(text)
	for _, w := range args {
		sb.WriteByte(' ')
		if hasDyn(w) {
			sb.WriteString(k.a.raw(w))
		} else {
			sb.WriteString(shellQuote(w))
		}
	}
	k.a.expanding[name] = true
	defer delete(k.a.expanding, name)
	dead := k.a.aliasDead
	defer func() { k.a.aliasDead = dead }()
	k.a.aliasDead = dead || k.a.inFunc > 0 || k.a.aliasOff || k.a.aliasAt[name] >= k.a.unit
	k.runInShell(sb.String(), env, st)
	if strings.HasSuffix(text, " ") || strings.HasSuffix(text, "\t") {
		st.cwd, st.cwdKnown = "", false
	}
}

// trapDef is a trap action; exit is set when only EXIT (or 0) installs it.
type trapDef struct {
	action string
	exit   bool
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
	if inner.ghRepo != before.ghRepo || inner.ghRepoSet != before.ghRepoSet {
		st.ghRepo, st.ghRepoSet = inner.ghRepo, inner.ghRepoSet
	}
}

// stdinLike is true for a shell script argument that names the shell's own standard input.
func stdinLike(script string) bool {
	return script == "-" || script == "/dev/stdin" || strings.HasPrefix(script, "/dev/fd/") || strings.HasPrefix(script, "/proc/")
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

func (k *walker) shell(words []string, env *envFx, st *state, s *syntax.Stmt) {
	for position := 1; position < len(words); position++ {
		if shellCFlag.MatchString(words[position]) {
			if text, ok := shellCommand(words, position); ok {
				k.script(text, inherit(st, env, false))
				return
			}
		}
	}
	if script, found := shellScript(words); found && k.procSubstitution(script) {
		giveUp("a shell that runs a script it reads from a process substitution")
	}
	if readsProcSubstitution(s) {
		giveUp("a shell that runs a script it reads from a process substitution")
	}
	if readsPipedScript(words, st, s) {
		giveUp("a shell that runs a script it reads from a pipe")
	}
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

func (k *walker) wrapper(words []string, env *envFx, st *state) {
	first := baseName(words[0])
	inEnv, inExec, inSudo := first == "env", first == "exec", first == "sudo"
	resets, preserves, viaXargs := resetters[first], false, first == "xargs"
	chdir, skip := false, false
	shellAt := -1
	reset := func() {
		if resets && !preserves {
			env.clear = true
		}
	}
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
		if resetters[tool] {
			resets = true
		}
		if resets && (word == "-E" || word == "-m" || strings.HasPrefix(word, "--preserve-env")) {
			preserves = true
		}
		switch {
		case tool == "xargs":
			viaXargs = true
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
				skip = true
			case "-u" + claudeCode, "--unset=" + claudeCode:
				env.clear = true
			default:
				_, _, assigns := splitAssignment(word)
				dynName := startsDyn(word) || (hasDyn(word) && !assigns && strings.Contains(k.a.raw(word), "="))
				if dynName || ((strings.HasPrefix(word, "-u") || strings.HasPrefix(word, "--unset=")) && hasDyn(word)) {
					env.clear = true
				}
				env.cmdVar = env.cmdVar || dynName
				env.noteWord(word)
				if name, value, ok := splitAssignment(word); ok {
					k.commandVar(name, value, st, env)
				}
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
	if shellAt >= 0 && st.piped && (viaXargs || readsPipedScript(words[shellAt:], st, nil)) {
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
	if raw := k.a.raw(words[0]); k.a.prCreateMentioned && (k.a.prose == 0 || (!strings.HasPrefix(raw, "$(") && !strings.HasPrefix(raw, "`"))) {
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

func (k *walker) emit(args []string, st *state, env *envFx, tool string) {
	k.rerunTraps(st)
	if (st.cmdVar || env.cmdVar) && (k.a.pushMentioned || k.a.prCreateMentioned) {
		giveUp("a variable that %s runs as a command is set from a name or a value built at run time", tool)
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
