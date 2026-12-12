package prreviewguard

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// A here-document is data, and a body that does not parse as shell is not refused, when two things hold.
// The receiver reads the text as something other than shell: an interpreter that takes its program from
// standard input (python3 -, node -, ruby), a filter whose program is an argument that cannot run a
// command (jq, a sed or awk script of the plain forms), cat or tee. And the whole program is closed:
// every other command of it is a reader, a plain git or gh, or such an interpreter or filter, nothing in
// it swaps a command name or opens a descriptor above 2, and what the receiver prints stays out of any
// shell (not substituted, piped only to readers, never written to a file a command could run).
//
// An interpreter that reads a program from standard input has a looser rule when the program is not
// closed (readsAsProgram): nothing but the interpreter gets hold of the text, so the other commands do not
// matter, and a body that does not parse is refused only when it spells something the guard looks for.
//
// A body that parses is read as shell either way, so a line `gh pr create` in it is a call. A program an
// interpreter is given that itself starts `gh pr create` or `git push --no-verify` is not read: the
// Python hook does not read it either.

var (
	pythonName         = regexp.MustCompile(`^python(?:3(?:\.[0-9]+)?)?$`)
	pythonFlags        = setOf("-I", "-u", "-B", "-S", "-s", "-E", "-O", "-OO", "-q")
	pythonModules      = setOf("unittest", "pytest", "json.tool", "py_compile", "compileall", "doctest")
	interpreterEnvName = regexp.MustCompile(`^PYTHON(?:PATH|DONTWRITEBYTECODE|UTF8|IOENCODING|HASHSEED)$`)
	sedFlags           = setOf("-n", "-E", "-r", "-s", "-u", "-z", "--quiet", "--silent", "--regexp-extended", "--posix")
	sedPlainScript     = regexp.MustCompile(`^(?:(?:[0-9]+|\$|/[^/\\]*/)(?:,(?:[0-9]+|\$|/[^/\\]*/))?)?[pdq=]$`)
	sedSubstFlags      = regexp.MustCompile(`^[gpiI0-9]*$`)
	awkNames           = setOf("awk", "gawk", "mawk", "nawk")
	awkRuns            = []string{"system", "|", "getline", ">", "@", "close", "popen", "/dev/"}
	durationWord       = regexp.MustCompile(`^[0-9]+[smhd]?$`)
	scopeProperty      = regexp.MustCompile(`^(?:Memory(?:Max|High|Swap(?:Max)?)|TasksMax|CPUQuota|CPUWeight|OOMPolicy|RuntimeMaxSec)=[0-9A-Za-z.%]+$`)
	scopeFlags         = setOf("--user", "--scope", "-q", "--quiet", "--collect", "--no-ask-password", "--pipe", "--wait")
	scopeSlice         = regexp.MustCompile(`^--slice=[A-Za-z0-9_.@-]+$`)
	trustedDirs        = setOf("/usr/bin", "/usr/local/bin", "/bin")
	noShellFilters     = setOf("cut", "tr", "nl")
	allowedStdFds      = setOf("0", "1", "2")

	// a file written under one of these names, or one of these directories, is read by git or a tool as
	// configuration or run as a hook.
	hookNames = setOf("applypatch-msg", "pre-applypatch", "post-applypatch", "pre-commit", "pre-merge-commit",
		"prepare-commit-msg", "commit-msg", "post-commit", "pre-rebase", "post-checkout", "post-merge", "pre-push",
		"pre-receive", "update", "proc-receive", "post-receive", "post-update", "reference-transaction",
		"push-to-checkout", "pre-auto-gc", "post-rewrite", "sendemail-validate", "fsmonitor-watchman",
		"p4-changelist", "p4-prepare-changelist", "p4-post-changelist", "p4-pre-submit", "post-index-change")
	configNames      = setOf("config", "attributes", "gitconfig", "gitattributes", "exclude", "alternates", "gitmodules", "package.json")
	configComponents = setOf("hooks", "githooks")

	// a file that ends in one of these is text or a program of another language, never a hook.
	documentExtensions = setOf(".md", ".txt", ".json", ".jsonl", ".yaml", ".yml", ".toml", ".csv", ".tsv", ".patch", ".diff",
		".py", ".rb", ".go", ".js", ".mjs", ".ts", ".tf", ".pp", ".epp", ".erb", ".html", ".css", ".sql", ".log")
)

// plainProgram is true for a command word that names the program, not a script of the same name: the
// bare name, or a path in one of the system's bin directories.
func plainProgram(word string) bool {
	slash := strings.LastIndex(word, "/")
	return slash < 0 || trustedDirs[word[:slash]]
}

// wrapperLength is how many leading words are a wrapper that runs the rest as it is: timeout with a
// plain duration, and systemd-run with the resource limits of a scope, the only options read.
func wrapperLength(words []string) int {
	length := 0
	for length < len(words) && plainProgram(words[length]) {
		next := length
		switch baseName(words[length]) {
		case "timeout":
			if length+1 < len(words) && durationWord.MatchString(words[length+1]) {
				next = length + 2
			}
		case "systemd-run":
			next = scopeEnd(words, length+1)
		}
		if next == length || next >= len(words) {
			return length
		}
		length = next
	}
	return length
}

// scopeEnd is the index after the options of the systemd-run whose options start at index start.
func scopeEnd(words []string, start int) int {
	next := start
	for next < len(words) {
		word := words[next]
		switch {
		case scopeFlags[word] || scopeSlice.MatchString(word):
			next++
		case word == "-p" && next+1 < len(words) && scopeProperty.MatchString(words[next+1]):
			next += 2
		case strings.HasPrefix(word, "--property=") && scopeProperty.MatchString(word[len("--property="):]):
			next++
		default:
			return next
		}
	}
	return next
}

// interpreterFlags are the flags that cannot supply a program of their own, per interpreter; the second
// result is false for a command word that is not one. Perl is not one: it runs the interpreter that a
// `#!` first line of its program names, whatever the program is fed through.
func interpreterFlags(word string) (map[string]bool, bool) {
	switch name := baseName(word); {
	case pythonName.MatchString(name):
		return pythonFlags, true
	case name == "node":
		return map[string]bool{}, true
	case name == "ruby":
		return map[string]bool{"-w": true}, true
	}
	return nil, false
}

// readsProgramFromStdin is true for an interpreter run with no program of its own: nothing but the
// flags that cannot supply one, then `-` and the arguments of the program, or the end of the line.
func readsProgramFromStdin(words []string) bool {
	flags, ok := interpreterFlags(words[0])
	if !ok {
		return false
	}
	for _, word := range words[1:] {
		switch {
		case word == "-":
			return true
		case !flags[word]:
			return false
		}
	}
	return true
}

// runsScript is true for an interpreter run on a program it is given as a file, or as one of a short list
// of modules, with no program in an option.
func runsScript(words []string) bool {
	flags, ok := interpreterFlags(words[0])
	if !ok {
		return false
	}
	python := pythonName.MatchString(baseName(words[0]))
	for index, word := range words[1:] {
		switch {
		case word == "-m" && python:
			return index+2 < len(words) && pythonModules[words[index+2]]
		case flags[word]:
		case strings.HasPrefix(word, "-") && word != "-":
			return false
		default:
			return true
		}
	}
	return true
}

// sedProgram is true for the scripts that cannot run a command or write a file: a line address and
// p, d, q or =, or one s command whose flags are g, p, i, I and a number.
func sedProgram(word string) bool {
	if hasDyn(word) || strings.ContainsAny(word, "\n;") {
		return false
	}
	if sedPlainScript.MatchString(word) {
		return true
	}
	if len(word) < 4 || word[0] != 's' || !strings.ContainsRune("/|#,:", rune(word[1])) {
		return false
	}
	parts := strings.Split(word[2:], word[1:2])
	return len(parts) == 3 && sedSubstFlags.MatchString(parts[2])
}

// sedOperands is how many files a sed command reads, when it is a plain use: flags that run nothing and
// one program of the forms above.
func sedOperands(args []string) (int, bool) {
	programs, operands := 0, 0
	for _, arg := range args {
		switch {
		case sedFlags[arg]:
		case programs == 0 && sedProgram(arg):
			programs++
		case programs == 1 && !strings.HasPrefix(arg, "-"):
			operands++
		default:
			return 0, false
		}
	}
	return operands, programs == 1
}

// filterReadsData is true for a filter that reads the here-document as its input and whose program, an
// argument, cannot run a command.
func filterReadsData(words []string) bool {
	args := words[1:]
	switch name := baseName(words[0]); {
	case name == "jq":
		return true
	case name == "sed":
		operands, ok := sedOperands(args)
		return ok && operands == 0
	case awkNames[name]:
		if len(args) > 1 && args[0] == "-F" {
			args = args[2:]
		} else if len(args) > 0 && strings.HasPrefix(args[0], "-F") {
			args = args[1:]
		}
		if len(args) != 1 || hasDyn(args[0]) || strings.HasPrefix(args[0], "-") {
			return false
		}
		for _, runs := range awkRuns {
			if strings.Contains(args[0], runs) {
				return false
			}
		}
		return true
	}
	return false
}

// runsNoShell is true for a command that cannot take a file it reads for a shell script: an interpreter
// run on a script (see runsScript), a filter, or sed with a plain program, under the wrappers that run
// the rest of the line as it is.
func runsNoShell(words []string) bool {
	words = words[wrapperLength(words):]
	if len(words) == 0 || hasDyn(words[0]) || !plainProgram(words[0]) {
		return false
	}
	switch name := baseName(words[0]); {
	case noShellFilters[name]:
		return true
	case name == "sed":
		_, ok := sedOperands(words[1:])
		return ok
	}
	return runsScript(words)
}

// teeFiles is the words that tee writes: its arguments, with -a. It reports false for any other option.
func teeFiles(words []string, args []*syntax.Word) ([]*syntax.Word, bool) {
	var files []*syntax.Word
	for index, word := range words {
		switch {
		case word == "-a" || word == "--append":
		case strings.HasPrefix(word, "-"), hasDyn(word):
			return nil, false
		default:
			files = append(files, args[index])
		}
	}
	return files, true
}

// safeTarget is true for a file that may be written without a shell, git or a tool ever taking it for a
// program or for configuration. The path is resolved against the directory the shell is in. A path with
// a part built at run time, or relative to a directory that is not known, must end in a literal name
// with the ending of a document. No path names a directory (a trailing slash, `.`, `..`), has a
// component that starts with a dot (.git, .ssh, .config, .claude, .vscode, .local and the like; the
// harness's scratch root, .cache/claude-tmp, is the one exception, and only without a `..`), holds
// a hook directory, lies under /etc, is a hook's or a configuration file's name (config, attributes,
// package.json), or holds a pattern, in whatever directory.
func (k *walker) safeTarget(word *syntax.Word, st *state) bool {
	path := k.expandUser(k.staticWords([]*syntax.Word{word})[0])
	if path == "" || strings.HasSuffix(path, "/") || baseName(path) == "." || baseName(path) == ".." {
		return false
	}
	dynamic := hasDyn(path)
	switch {
	case dynamic:
	case filepath.IsAbs(path):
		path = filepath.Clean(path)
	case st != nil && st.cwdKnown:
		path = joinPath(st.cwd, path)
	default:
		dynamic = true
	}
	base := baseName(path)
	if base == "" || strings.ContainsAny(base, "*?[{") || hasDyn(base) || hookNames[base] || configNames[base] ||
		path == "/etc" || strings.HasPrefix(path, "/etc/") {
		return false
	}
	parts := strings.Split(path, "/")
	for index, part := range parts {
		scratch := part == ".cache" && index+1 < len(parts) && parts[index+1] == "claude-tmp" && !slices.Contains(parts, "..")
		if configComponents[part] || (strings.HasPrefix(part, ".") && part != "." && part != ".." && !scratch) {
			return false
		}
	}
	if dynamic {
		return documentExtensions[strings.ToLower(filepath.Ext(base))]
	}
	return !strings.ContainsAny(path, "*?[{")
}

// writtenFiles is the words of the files the statement's redirections write, and false when one of
// them cannot be told: a here-document, a here-string, an input and a duplicated descriptor write
// nothing, /dev/null is no file.
func (k *walker) writtenFiles(s *syntax.Stmt) ([]*syntax.Word, bool) {
	var files []*syntax.Word
	for _, r := range s.Redirs {
		switch r.Op {
		case syntax.RdrIn, syntax.Hdoc, syntax.DashHdoc, syntax.WordHdoc, syntax.DplIn:
		case syntax.DplOut:
			if target := k.staticWords([]*syntax.Word{r.Word})[0]; target != "-" && strings.Trim(target, "0123456789") != "" {
				files = append(files, r.Word)
			}
		case syntax.RdrOut, syntax.AppOut, syntax.RdrClob, syntax.RdrAll, syntax.AppAll:
			if k.staticWords([]*syntax.Word{r.Word})[0] != "/dev/null" {
				files = append(files, r.Word)
			}
		default:
			return nil, false
		}
	}
	return files, true
}

// parentOf is the node a node of the program is a child of.
func (a *analysis) parentOf(node syntax.Node) syntax.Node {
	if a.parents == nil {
		a.parents = map[syntax.Node]syntax.Node{}
		var stack []syntax.Node
		syntax.Walk(a.file, func(n syntax.Node) bool {
			if n == nil {
				stack = stack[:len(stack)-1]
				return true
			}
			if len(stack) > 0 {
				a.parents[n] = stack[len(stack)-1]
			}
			stack = append(stack, n)
			return true
		})
	}
	return a.parents[node]
}

// writesAFile is true for redirections that write a file, or that cannot be told apart from one.
func (k *walker) writesAFile(redirs []*syntax.Redirect) bool {
	files, ok := k.writtenFiles(&syntax.Stmt{Redirs: redirs})
	return !ok || len(files) > 0
}

// onlyReaders is true for the right-hand side of a pipeline that does nothing with the text it reads but
// show, count or search it.
func (k *walker) onlyReaders(right *syntax.Stmt) bool {
	clean := true
	syntax.Walk(right, func(n syntax.Node) bool {
		if !clean {
			return false
		}
		switch x := n.(type) {
		case *syntax.Stmt:
			clean = !x.Background && !x.Coprocess && !k.writesAFile(x.Redirs)
		case *syntax.BinaryCmd:
			clean = x.Op == syntax.Pipe || x.Op == syntax.PipeAll
		case *syntax.CallExpr:
			clean = len(x.Assigns) == 0 && len(x.Args) > 0 && k.isReader(k.staticWords(x.Args[:1])[0])
		case *syntax.Subshell, *syntax.Block, *syntax.IfClause, *syntax.WhileClause, *syntax.ForClause, *syntax.CaseClause,
			*syntax.FuncDecl, *syntax.DeclClause, *syntax.TimeClause, *syntax.CoprocClause, *syntax.TestDecl,
			*syntax.ArithmCmd, *syntax.TestClause, *syntax.LetClause:
			clean = false
		}
		return clean
	})
	return clean
}

func (k *walker) isReader(word string) bool {
	return !hasDyn(word) && plainProgram(word) && readers[baseName(word)]
}

// outputStays is true when what the statement prints reaches no shell: it is not substituted into a word
// or a process, piped to anything but a reader, nor redirected, however many blocks enclose it, to a file.
func (k *walker) outputStays(s *syntax.Stmt) bool {
	var child syntax.Node = s
	for parent := k.a.parentOf(child); parent != nil; child, parent = parent, k.a.parentOf(parent) {
		switch p := parent.(type) {
		case *syntax.CmdSubst, *syntax.ProcSubst, *syntax.CoprocClause:
			return false
		case *syntax.BinaryCmd:
			if (p.Op == syntax.Pipe || p.Op == syntax.PipeAll) && child == syntax.Node(p.X) && !k.onlyReaders(p.Y) {
				return false
			}
		case *syntax.Stmt:
			if k.writesAFile(p.Redirs) {
				return false
			}
		}
	}
	return true
}

// plainBody is true for a here-document that no shell expands to anything: a quoted delimiter, or a body
// of literal text and plain parameters, with no command, process or arithmetic substitution and no
// expansion that could hold one.
func plainBody(r *syntax.Redirect) bool {
	if delimiterQuoted(r.Word) || r.Hdoc == nil {
		return true
	}
	plain := true
	syntax.Walk(r.Hdoc, func(n syntax.Node) bool {
		switch x := n.(type) {
		case nil, *syntax.Word, *syntax.Lit:
		case *syntax.ParamExp:
			plain = plain && x.Exp == nil && x.Slice == nil && x.Repl == nil && x.Index == nil && !x.Excl && !x.Length &&
				!x.Width && x.Names == 0
		default:
			plain = false
		}
		return plain
	})
	return plain
}

// textReceiver is the command a statement hands its here-documents to, behind the wrappers that run it as
// it is, and how many words of the statement are those wrappers. It reports false for a nested shell
// string, for a program or wrapper that is not a plain one and for a body that a shell expands.
func (k *walker) textReceiver(s *syntax.Stmt, words []string) ([]string, int, bool) {
	if !k.root || k.a.file == nil || len(words) == 0 || hasDyn(words[0]) || !plainProgram(words[0]) {
		return nil, 0, false
	}
	skip := wrapperLength(words)
	command := words[skip:]
	if len(command) == 0 || hasDyn(command[0]) || !plainProgram(command[0]) {
		return nil, 0, false
	}
	for _, r := range s.Redirs {
		if (r.Op == syntax.Hdoc || r.Op == syntax.DashHdoc) && !plainBody(r) {
			return nil, 0, false
		}
	}
	return command, skip, true
}

// readsAsProgram is true when the statement's command is an interpreter that runs its standard input as
// a program in a language other than shell, and nothing the statement prints can reach a shell: it is
// not substituted, piped to anything but a reader or redirected, no descriptor above 2 is in use, no
// builtin that may run a string (exec, trap, mapfile -C) or command word built at run time redirects
// the program's output, no name is made to stand for another and no assignment makes the interpreter
// load code of its own. The rest of the program does not matter, since nothing in it gets hold of the
// text: the interpreter keeps it, and what the interpreter prints goes to the terminal. A file the
// statement writes is another matter, a command may run it, so such a statement is judged by
// readsAsText instead.
func (k *walker) readsAsProgram(s *syntax.Stmt, st *state) bool {
	_, words, _, ok := k.receiver(s, st)
	if !ok {
		return false
	}
	command, _, ok := k.textReceiver(s, words)
	if !ok || !readsProgramFromStdin(command) {
		return false
	}
	files, ok := k.writtenFiles(s)
	c := k.census()
	return ok && len(files) == 0 && k.outputStays(s) && !c.rewired && !c.swaps && !c.preloads
}

// readsAsText is true when the statement's command takes the text of its here-documents as something
// other than shell and the program around it is closed (see the top of this file). interpreterEnv is true
// when an assignment in front is one only an interpreter may have.
func (k *walker) readsAsText(s *syntax.Stmt, call *syntax.CallExpr, words []string, st *state, interpreterEnv bool) bool {
	command, skip, ok := k.textReceiver(s, words)
	if !ok {
		return false
	}
	targets, ok := k.writtenFiles(s)
	if !ok {
		return false
	}
	switch name := baseName(command[0]); {
	case interpreterEnv && !readsProgramFromStdin(command):
		return false
	case name == "cat":
		if len(command) != 1 {
			return false
		}
	case name == "tee":
		files, plain := teeFiles(command[1:], call.Args[skip+1:])
		if !plain {
			return false
		}
		targets = append(targets, files...)
	case readsProgramFromStdin(command), filterReadsData(command):
	default:
		return false
	}
	for _, target := range targets {
		if !k.safeTarget(target, st) {
			return false
		}
	}
	return k.outputStays(s) && k.nothingRuns(s, targets...)
}

// keepsToStdDescriptors is false for a redirection that touches a descriptor above 2, or names one in a
// variable: such a descriptor may have been opened onto a shell by an exec or a block, and the command
// that writes to it would reach that shell.
func (k *walker) keepsToStdDescriptors(r *syntax.Redirect) bool {
	if r.N != nil && !allowedStdFds[r.N.Value] {
		return false
	}
	switch r.Op {
	case syntax.RdrInOut:
		return false
	case syntax.DplIn, syntax.DplOut:
		target := k.staticWords([]*syntax.Word{r.Word})[0]
		return target == "-" || allowedStdFds[target] || (!hasDyn(target) && strings.Trim(target, "0123456789") != "")
	}
	return true
}

// shellNames are the programs that run the text they read as shell script.
var shellNames = setOf("sh", "bash", "dash", "zsh", "ksh", "mksh", "ash", "csh", "tcsh", "fish", "rbash", "busybox")

// runnerWrappers are the programs that run the command they are given, whose arguments may name a shell.
var runnerWrappers = setOf("command", "builtin", "env", "sudo", "doas", "nohup", "time", "exec", "nice", "ionice", "xargs",
	"stdbuf", "setsid", "chroot", "flock", "watch", "script", "strace", "taskset", "unshare", "nsenter", "timeout",
	"systemd-run", "ssh")

// runsText is true for a command that may run the text it reads, or an argument of its own, as shell: a
// command word built at run time, source, `.`, eval, a shell anywhere in the words (`sudo bash`, `docker
// run -i x sh`, `sort --compress-program=sh`), a wrapper with a word built at run time or one of
// source, eval and `.`, and a callback of mapfile or readarray.
func runsText(words []string) bool {
	words = words[wrapperLength(words):]
	if len(words) == 0 {
		return false
	}
	if hasDyn(words[0]) {
		return true
	}
	first := baseName(words[0])
	switch first {
	case "source", ".", "eval", "exec":
		return true
	case "mapfile", "readarray":
		for _, w := range words[1:] {
			if w == "--callback" || (strings.HasPrefix(w, "-") && !strings.HasPrefix(w, "--") && strings.Contains(w, "C")) {
				return true
			}
		}
	}
	wrapper := runnerWrappers[first]
	for _, w := range words {
		_, tail, _ := strings.Cut(w, "=")
		if shellNames[baseName(w)] || shellNames[baseName(tail)] || (wrapper && (hasDyn(w) || w == "source" || w == "eval" || w == ".")) {
			return true
		}
	}
	return false
}

// shellMayRun is true when a shell may run the text of the here-documents and here-strings of s: its command
// is one that runs text (runsText), or a function or alias of the program, or the program may change what a
// command runs (not counting a function), or a command of a loop or block it feeds runs text, or what it
// prints reaches a shell: it is piped to a command that runs text, it is a command word or an operand of
// one that runs text through $(...) or <(...), or a file it writes may be run. A body no shell runs is
// text, whatever the command that reads it.
func (k *walker) shellMayRun(s *syntax.Stmt, st *state) bool {
	if k.a.shadowedNames || k.a.parentOf(s) == nil {
		return true
	}
	switch c := s.Cmd.(type) {
	case *syntax.CallExpr:
		if len(c.Args) == 0 {
			return false
		}
		words := k.staticWords(c.Args)
		if runsText(words) || k.namesShadowed(words, st) {
			return true
		}
	default:
		runs := false
		syntax.Walk(s.Cmd, func(n syntax.Node) bool {
			if call, ok := n.(*syntax.CallExpr); ok && len(call.Args) > 0 {
				words := k.staticWords(call.Args)
				runs = runs || runsText(words) || k.namesShadowed(words, st)
			}
			return !runs
		})
		if runs {
			return true
		}
	}
	return k.outputReachesShell(s, st)
}

// namesShadowed is true for a command that is a function or an alias of the program, or git and gh when a
// git alias or configuration may make them run a shell.
func (k *walker) namesShadowed(words []string, st *state) bool {
	words = words[wrapperLength(words):]
	if len(words) == 0 {
		return false
	}
	name := baseName(words[0])
	if _, ok := k.a.funcs[words[0]]; ok {
		return true
	}
	if _, ok := k.a.aliases[words[0]]; ok {
		return true
	}
	return (name == "git" || name == "gh") && st != nil && (st.gitAlias || st.gitCfg)
}

// outputReachesShell is true when what s prints, or the file it writes, may reach a shell.
func (k *walker) outputReachesShell(s *syntax.Stmt, st *state) bool {
	if k.writesToARunnableFile(s, st) {
		return true
	}
	var child syntax.Node = s
	for parent := k.a.parentOf(child); parent != nil; child, parent = parent, k.a.parentOf(parent) {
		switch p := parent.(type) {
		case *syntax.CoprocClause:
			return true
		case *syntax.CmdSubst, *syntax.ProcSubst:
			if k.substitutionRuns(p) {
				return true
			}
		case *syntax.BinaryCmd:
			if (p.Op == syntax.Pipe || p.Op == syntax.PipeAll) && child == syntax.Node(p.X) && k.anyRunsText(p.Y, st) {
				return true
			}
		case *syntax.Stmt:
			if p != s && k.writesToARunnableFile(p, st) {
				return true
			}
		}
	}
	return false
}

// writesToARunnableFile is true for a statement that writes a file the program may run, or that cannot be
// told apart from one.
func (k *walker) writesToARunnableFile(s *syntax.Stmt, st *state) bool {
	files, ok := k.writtenFiles(s)
	if !ok {
		return true
	}
	if len(files) == 0 {
		return false
	}
	for _, f := range files {
		if !k.safeTarget(f, st) {
			return true
		}
	}
	return !k.nothingRuns(s, files...)
}

// anyRunsText is true when a command of n runs text.
func (k *walker) anyRunsText(n syntax.Node, st *state) bool {
	runs := false
	syntax.Walk(n, func(x syntax.Node) bool {
		if call, ok := x.(*syntax.CallExpr); ok && len(call.Args) > 0 {
			words := k.staticWords(call.Args)
			runs = runs || runsText(words) || k.namesShadowed(words, st)
		}
		return !runs
	})
	return runs
}

// substitutionRuns is true for a $(...) or <(...) whose text is a command word, or an operand of a command that
// runs text (`eval "$(...)"`, `source <(...)`, `bash -c "$(...)"`).
func (k *walker) substitutionRuns(sub syntax.Node) bool {
	var child syntax.Node = sub
	for parent := k.a.parentOf(child); parent != nil; child, parent = parent, k.a.parentOf(parent) {
		switch p := parent.(type) {
		case *syntax.CallExpr:
			for index, w := range p.Args {
				if syntax.Node(w) != child {
					continue
				}
				return index == 0 || runsText(k.staticWords(p.Args)) || k.namesShadowed(k.staticWords(p.Args), nil)
			}
			return false
		case *syntax.Stmt, *syntax.Assign, *syntax.Redirect, *syntax.ForClause, *syntax.WordIter:
			return false
		}
	}
	return false
}
