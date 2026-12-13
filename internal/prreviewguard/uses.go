package prreviewguard

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"mvdan.cc/sh/v3/syntax"
)

// A file that spells a pull request to open or a way around the hooks is a script the guard cannot read
// as one unless a shell runs it: any other command may run a file (an interpreter, make, npm, a tool
// that takes a program or a hook as an option), and the list of them is not one the guard can hold. So
// such a write is judged, as if what it spells were typed there, in the state of every other command of
// the command that may run it; the commands that are known not to (readers, the commands that only move
// or change a file, git and gh calls that are plain, which are judged on their own) and the shells (read
// as the script they run) are the ones that do not count.

const maxUses = 512

type useKind int

const (
	useOther useKind = iota
	useSlash
)

// cmdUse is a command that may run a file: its words, the state it runs in and the name of its command.
type cmdUse struct {
	words []string
	st    state
	env   envFx
	name  string
	kind  useKind
	id    int
	// opaque is true for an expression whose words are named by variables, so any file may be the one it runs.
	opaque bool
}

// inertCommands are the commands that cannot run a file given to them as an operand or as an option,
// as long as none of their words is evaluated (see evaluating).
var inertCommands = setOf("cat", "head", "tail", "more", "tac", "nl", "grep", "egrep", "fgrep", "ls", "stat",
	"file", "wc", "diff", "cmp", "sha1sum", "sha256sum", "sha512sum", "md5sum", "cksum", "chmod", "chown", "chgrp", "rm",
	"rmdir", "mkdir", "touch", "mktemp", "cp", "mv", "ln", "install", "tee", "dd", "curl", "echo", "printf", "true",
	"false", ":", "test", "[", "cd", "pushd", "popd", "pwd", "export", "unset", "set", "shopt", "read", "readonly",
	"local", "declare", "typeset", "let", "sleep", "date", "basename", "dirname", "realpath", "readlink", "which", "type",
	"cut", "tr", "uniq", "jq", "id", "whoami", "uname", "hostname", "exit", "return", "wait", "kill",
	"mkfifo", "sync", "umask", "ulimit", "hash", "trap", "alias", "unalias", "source", ".")

// evaluatingBuiltins are the builtins that evaluate a word they are given as an arithmetic expression or a
// subscript, which may run a command (`let 'a[$(cmd)]=1'`, `test -v 'a[`cmd`]'`, `printf -v`).
var evaluatingBuiltins = setOf("let", "test", "[", "declare", "typeset", "read", "unset", "local", "readonly", "printf")

// variableExpansion is a parameter expansion in a word.
var variableExpansion = regexp.MustCompile(`\$[A-Za-z_{]`)

// namerefOrInteger is a declare option that evaluates the value it is given as a name or an expression.
var namerefOrInteger = regexp.MustCompile(`(?:^|\s)-[a-zA-Z]*[ni]`)

// numericTest is a test operator that evaluates its operands as arithmetic, or as a variable name.
var numericTest = regexp.MustCompile(`(?:^|\s)(?:-v|-eq|-ne|-lt|-gt|-le|-ge)(?:\s|$)`)

// promptVariable is a variable whose value the shell expands, substitutions included, when it prints a prompt.
var promptVariable = regexp.MustCompile(`(?:^|[\s;&|(])(?:export\s+|declare\s+(?:-\w+\s+)?)?(?:PS0|PS1|PS2|PS4|PROMPT_COMMAND)=`)

// wellKnownRuns are the files that something runs on its own, or that a tool takes as its program.
var wellKnownRuns = setOf(".bashrc", ".bash_profile", ".bash_login", ".bash_logout", ".profile", ".zshenv", ".zshrc",
	".zprofile", ".zlogin", ".bash_aliases", ".envrc", ".gitconfig", ".gitattributes", ".pre-commit-config.yaml", "Makefile",
	"makefile", "GNUmakefile", "package.json", "conftest.py", "sitecustomize.py", "usercustomize.py", "setup.py", "Rakefile",
	"justfile", "Justfile", "build.rs", "pom.xml", "lefthook.yml", "lefthook.yaml", "Taskfile.yml", "Taskfile.yaml", "tox.ini",
	"git", "gh", "hub")

// gitHooks are the names of the files git runs from a hooks directory.
var gitHooks = setOf("applypatch-msg", "pre-applypatch", "post-applypatch", "pre-commit", "pre-merge-commit",
	"prepare-commit-msg", "commit-msg", "post-commit", "pre-rebase", "post-checkout", "post-merge", "pre-push", "pre-receive",
	"update", "proc-receive", "post-receive", "post-update", "reference-transaction", "push-to-checkout", "pre-auto-gc",
	"post-rewrite", "sendemail-validate", "fsmonitor-watchman", "p4-changelist", "p4-prepare-changelist", "p4-post-changelist",
	"p4-pre-submit", "post-index-change")

// wellKnownRun is true for a path that something runs on its own or reads as a program: a file of a
// hooks directory (by a git hook's name, or any name when part of the path is built at run time), a tool's
// own configuration, a startup file, a build file.
func wellKnownRun(path string) bool {
	slash := filepath.ToSlash(path)
	clean := filepath.ToSlash(filepath.Clean(path))
	if strings.HasSuffix(clean, ".sample") {
		return false
	}
	if wellKnownRuns[baseName(clean)] || strings.HasPrefix(baseName(clean), ".lintstagedrc") || strings.HasPrefix(baseName(clean), ".huskyrc") {
		return true
	}
	parts := strings.Split(clean, "/")
	for index, part := range parts {
		switch {
		case part == ".husky" && index+1 < len(parts):
			return true
		case index+2 == len(parts) && strings.Contains(strings.ToLower(part), "hook") && gitHooks[parts[index+1]]:
			return true
		case part == "hooks" && index+1 < len(parts) && (gitHooks[parts[index+1]] || index > 0 && hasDyn(parts[index-1])):
			return true
		}
	}
	if hasDyn(slash) && strings.Contains(slash, "/hooks/") {
		return true
	}
	for _, suffix := range []string{".git/hooks", ".git/config", ".git/config.worktree", ".git/info/attributes", ".config/git/config", ".config/git/attributes",
		".config/gh/config.yml", ".config/gh/hosts.yml", ".ssh/config", ".ssh/rc", ".claude/settings.json", ".claude/settings.local.json"} {
		if clean == suffix || strings.HasSuffix(clean, "/"+suffix) || strings.Contains(clean, "/"+suffix+"/") ||
			strings.HasPrefix(clean, suffix+"/") {
			return true
		}
	}
	return false
}

// plainSubcommand is true for a git, gh or hub call whose subcommand only reads, stores or sends what it
// is given, as the guard reads it; a call that sets configuration inline is not.
func plainSubcommand(tool string, args []string) bool {
	plain := gitPlain
	if tool != "git" {
		plain = ghPlain
	}
	for index := 0; index < len(args); index++ {
		word := args[index]
		switch {
		case tool == "git" && (word == "-c" || strings.HasPrefix(word, "-c") && len(word) > 2 && word[2] != '='):
			return false
		case word == "-C" || word == "--git-dir" || word == "--work-tree" || word == "--namespace" || word == "-R" || word == "--repo":
			index++
		case strings.HasPrefix(word, "-"):
		default:
			return plain[word] || tool == "hub" && word == "pull-request"
		}
	}
	return false
}

// evaluating is true for a builtin one of whose words is evaluated and may hold a command.
func evaluating(name string, args []string) bool {
	if !evaluatingBuiltins[name] {
		return false
	}
	if name == "printf" && (len(args) == 0 || !strings.HasPrefix(args[0], "-v")) {
		return false
	}
	test := name == "test" || name == "["
	if test && !numericTest.MatchString(strings.Join(args, " ")) {
		return false
	}
	for _, arg := range args {
		if hasDyn(arg) || strings.Contains(arg, "$(") || strings.ContainsAny(arg, "`[") {
			return true
		}
	}
	return false
}

// noteUse notes a command that may run a file.
func (k *walker) noteUse(words []string, env *envFx, st *state) {
	if k.a.dataBody {
		return
	}
	k.noteArgFile(words, env, st)
	index := wrappedAt(words)
	if index >= len(words) {
		return
	}
	word := words[index]
	name := baseName(word)
	use := cmdUse{words: slices.Clone(words[index:]), st: *st, name: name, kind: useOther, id: k.a.seq}
	if env != nil {
		use.env = *env
		use.words = append(use.words, env.pairs...)
	}
	switch {
	case hasDyn(word):
	case shells[name] || name == "source" || name == ".":
		return
	case strings.Contains(word, "/"):
		use.kind = useSlash
	case k.a.shadowed:
	case name == "git" || name == "gh" || name == "hub":
		if plainSubcommand(name, words[index+1:]) {
			return
		}
	case inertCommands[name] && !evaluating(name, words[index+1:]):
		return
	}
	if len(k.a.uses) >= maxUses {
		k.a.usesOverflow = true
		return
	}
	k.a.uses = append(k.a.uses, use)
}

// noteArgFile notes an xargs given -a or --arg-file as a use of its own: the file it names is read as
// the arguments of a command, a shell among them, which wrappedAt skips to.
func (k *walker) noteArgFile(words []string, env *envFx, st *state) {
	if len(words) == 0 || baseName(words[0]) != "xargs" {
		return
	}
	for _, w := range words[1:] {
		if strings.HasPrefix(w, "--arg-file") || (strings.HasPrefix(w, "-a") && !strings.HasPrefix(w, "--")) {
			if len(k.a.uses) >= maxUses {
				k.a.usesOverflow = true
				return
			}
			use := cmdUse{words: slices.Clone(words), st: *st, name: "xargs", kind: useOther, id: k.a.seq}
			if env != nil {
				use.env = *env
			}
			k.a.uses = append(k.a.uses, use)
			return
		}
	}
}

// noteEvaluation notes a let, arithmetic, test or declaration command that evaluates a word holding a
// substitution or a subscript, which may run a command (`let 'a[$(cmd)]=1'`).
func (k *walker) noteEvaluation(node syntax.Node, st *state) {
	start, end := int(node.Pos().Offset()), int(node.End().Offset())
	if k.a.dataBody || start < 0 || start > end || end > len(k.src) {
		return
	}
	if declaration, isDecl := node.(*syntax.DeclClause); isDecl && declaration.Variant.Value == "export" {
		return
	}
	text := k.src[start:end]
	body := strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(text), "[["), "]]")
	evaluated := strings.Contains(body, "$(") || strings.ContainsAny(body, "`[")
	if !evaluated && strings.Contains(body, "$") {
		switch node.(type) {
		case *syntax.LetClause, *syntax.ArithmCmd:
			evaluated = true
		case *syntax.TestClause:
			evaluated = numericTest.MatchString(body)
		case *syntax.DeclClause:
			evaluated = namerefOrInteger.MatchString(body)
		}
	}
	if _, plain := node.(*syntax.Assign); plain {
		evaluated = false
	}
	if (strings.Contains(text, "$(") || strings.Contains(text, "`")) && promptVariable.MatchString(" "+text) {
		evaluated = true
	}
	if !evaluated {
		return
	}
	if len(k.a.uses) >= maxUses {
		k.a.usesOverflow = true
		return
	}
	k.a.uses = append(k.a.uses, cmdUse{words: strings.Fields(text), st: *st, name: "an evaluated expression", kind: useOther, id: -1,
		opaque: variableExpansion.MatchString(text)})
}

// spelled is what a text spells that the guard refuses somewhere: a pull request to open, and a way
// around the hooks (which only a clone of ours refuses).
type spelled struct {
	opens, bypass bool
}

func (s spelled) any() bool { return s.opens || s.bypass }

// spellsIn is what a text spells: a plain push is not a bypass, which is judged where it is run.
func spellsIn(text string) spelled {
	flat := hintText(text)
	opens := mentionsPullRequest(flat)
	bypass := wordSendPack.MatchString(flat) || spellsBypass(flat) ||
		(wordGit.MatchString(flat) && configHint.MatchString(flat)) ||
		(wordAlias.MatchString(flat) && wordGH.MatchString(flat)) ||
		(mentionsProgram(text) && !opens && !plainPushOnly(text))
	return spelled{opens: opens, bypass: bypass}
}

// plainPushOnly is true for a text whose only mention is a push with no way around the hooks in it.
func plainPushOnly(text string) bool {
	flat := hintText(text)
	return wordPush.MatchString(flat) && !spellsBypass(flat) && !mentionsPullRequest(flat) && !globSpelled(flat)
}

// judgeSpelled judges what a file spells as if it were typed where a command that may run it runs: a
// pull request to open counts where the typed call is refused, a way around the hooks where the clone is
// one of ours. The calls are plain ones, so a cd or -C the text holds itself is not followed.
func (k *walker) judgeSpelled(what spelled, st *state, env *envFx, cause string) {
	if !what.any() {
		return
	}
	key := fmt.Sprintf("%v|%+v|%+v", what, *st, env)
	if k.a.judged[key] {
		return
	}
	if k.a.judged == nil {
		k.a.judged = map[string]bool{}
	}
	k.a.judged[key] = true
	run := &scriptRun{st: *st}
	if env != nil {
		run.env = *env
	}
	wasOrigin := k.a.origin
	k.a.origin = cause
	defer func() { k.a.origin = wasOrigin }()
	if what.opens {
		k.runContent("gh pr create --fill", run, nil)
	}
	if what.bypass {
		k.runContent("git push --no-verify origin feat", run, nil)
	}
}

// couldRun is true when the use may run the file the write puts there. A write whose text is known to
// spell what the guard refuses is run by any use but a shell and a command that cannot run a file; one
// whose text is not known only by a use with a word that could name it.
func couldRun(a *analysis, w *fileWrite, u *cmdUse, known bool) bool {
	if u.opaque && !documentFile(w.path) {
		return true
	}
	if w.by != 0 && w.by == u.id {
		return false
	}
	if documentFile(w.path) && !documentRunner(u) {
		return false
	}
	if u.kind == useSlash && couldBeSame(w, &scriptRun{path: u.words[0], st: u.st}) {
		return false
	}
	for _, word := range u.words {
		candidates := []string{word}
		if _, value, found := strings.Cut(word, "="); found {
			candidates = append(candidates, value)
		}
		for _, candidate := range slices.Clone(candidates) {
			if len(candidate) > 2 && candidate[0] == '-' && candidate[1] != '-' {
				candidates = append(candidates, candidate[2:])
			}
		}
		for _, candidate := range candidates {
			if candidate != "" && !strings.HasPrefix(candidate, "-") &&
				couldBeSame(w, &scriptRun{path: candidate, st: u.st}) {
				return true
			}
		}
	}
	if documentFile(w.path) {
		return (inlineProgramRunner(u) && namesInAWord(w.path, u.words)) || makeReadsFiles(a, u)
	}
	return known
}

// inlineProgramRunner is true for an interpreter that takes its program as an argument, which may open a
// file by a name spelled inside it (`perl -e 'do "./notes.md"'`).
func inlineProgramRunner(u *cmdUse) bool {
	return programRunners[u.name] || pythonName.MatchString(u.name)
}

// namesInAWord is true when the base name of path is part of a word.
func namesInAWord(path string, words []string) bool {
	name := baseName(path)
	return name != "" && slices.ContainsFunc(words, func(word string) bool { return strings.Contains(word, name) })
}

// makeReadsFiles is true for make when the command writes a makefile or sets MAKEFILES or MAKEFLAGS: any
// file may then be one it includes or reads.
func makeReadsFiles(a *analysis, u *cmdUse) bool {
	if u.name != "make" && u.name != "gmake" {
		return false
	}
	if slices.ContainsFunc(u.words, func(word string) bool {
		return strings.HasPrefix(word, "MAKEFILES=") || strings.HasPrefix(word, "MAKEFLAGS=")
	}) {
		return true
	}
	for index := range a.writes {
		switch name := baseName(a.writes[index].path); {
		case name == "Makefile", name == "makefile", name == "GNUmakefile", strings.HasSuffix(name, ".mk"):
			return true
		}
	}
	return false
}

// documentFile is true for a file that is read as text by the tools that open it and that nothing runs
// by its name: one that no word of a command names is not run.
func documentFile(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".md", ".txt", ".rst", ".log", ".csv", ".diff", ".patch", ".html", ".adoc":
		return !wellKnownRun(path)
	}
	return false
}

// documentRunners are the commands that run or evaluate a text file given to them.
var documentRunners = setOf("sed", "less", "xargs", "find", "env", "nohup", "watch", "parallel", "ssh", "vim", "vi", "ex", "nvim", "view")

// documentRunner is true for a use that may run a document: an interpreter or a build tool, sed, less, xargs.
func documentRunner(u *cmdUse) bool {
	return programRunners[u.name] || pythonName.MatchString(u.name) || documentRunners[u.name]
}

// checkScripts judges a file the command writes that spells a pull request to open or a way around the
// hooks, where another command may run it.
func (k *walker) checkScripts() {
	a := k.a
	for index := range a.writes {
		w := &a.writes[index]
		known := w.known && !hasDyn(w.text)
		what := spelled{opens: a.scriptsOpens, bypass: a.scriptsBypass}
		if known {
			what = spellsIn(a.value(w.text))
		}
		if !what.any() {
			continue
		}
		if wellKnownRun(w.path) {
			k.judgeSpelled(what, &state{cwd: w.cwd, cwdKnown: w.cwdKnown}, nil,
				fmt.Sprintf("%s is a file that something runs on its own or reads as a program, and this command writes it with a text that spells it", w.path))
		}
		if a.usesOverflow {
			giveUp("the command runs too many commands to tell whether one runs a file it writes (%s), and it spells a pull request to "+
				"open or a way around the hooks", w.path)
		}
		for position := range a.uses {
			if use := &a.uses[position]; couldRun(a, w, use, known) {
				k.judgeSpelled(what, &use.st, &use.env,
					fmt.Sprintf("%s is written by this command with a text that spells it, and %s may run it", w.path, use.name))
			}
		}
	}
}

type printMode int

const (
	echoEscapes printMode = iota
	formatEscapes
	operandEscapes
)

// digitValue is the value of a hexadecimal digit, in either case.
func digitValue(c byte) (uint64, bool) {
	switch {
	case c >= '0' && c <= '9':
		return uint64(c - '0'), true
	case c >= 'a' && c <= 'f':
		return uint64(c-'a') + 10, true
	case c >= 'A' && c <= 'F':
		return uint64(c-'A') + 10, true
	}
	return 0, false
}

// decodePrinted is the text echo -e, a printf format or a printf %b operand makes of its escapes, as
// bash prints them. It reports false when a `\c` ends the output there.
func decodePrinted(text string, mode printMode) (string, bool) {
	var sb strings.Builder
	digits := func(from, most int, base uint64) (value uint64, count int) {
		for count < most && from+count < len(text) {
			digit, ok := digitValue(text[from+count])
			if !ok || digit >= base {
				break
			}
			value = value*base + digit
			count++
		}
		return value, count
	}
	for index := 0; index < len(text); index++ {
		if text[index] != '\\' || index+1 >= len(text) {
			sb.WriteByte(text[index])
			continue
		}
		index++
		switch escape := text[index]; escape {
		case 'a':
			sb.WriteByte('\a')
		case 'b':
			sb.WriteByte('\b')
		case 'e', 'E':
			sb.WriteByte(0x1b)
		case 'f':
			sb.WriteByte('\f')
		case 'n':
			sb.WriteByte('\n')
		case 'r':
			sb.WriteByte('\r')
		case 't':
			sb.WriteByte('\t')
		case 'v':
			sb.WriteByte('\v')
		case '\\':
			sb.WriteByte('\\')
		case 'c':
			return sb.String(), false
		case 'x':
			value, count := digits(index+1, 2, 16)
			if count == 0 {
				sb.WriteString(`\x`)
				continue
			}
			sb.WriteByte(byte(value & 0xff))
			index += count
		case 'u', 'U':
			most := 4
			if escape == 'U' {
				most = 8
			}
			value, count := digits(index+1, most, 16)
			if count == 0 || value > utf8.MaxRune {
				sb.WriteByte('\\')
				sb.WriteByte(escape)
				continue
			}
			sb.WriteRune(rune(value))
			index += count
		case '0', '1', '2', '3', '4', '5', '6', '7':
			start := index
			switch {
			case mode == formatEscapes:
			case escape == '0':
				start = index + 1
			case mode == operandEscapes:
			default:
				sb.WriteByte('\\')
				sb.WriteByte(escape)
				continue
			}
			value, count := digits(start, 3, 8)
			sb.WriteByte(byte(value & 0xff))
			index = start + count - 1
		default:
			sb.WriteByte('\\')
			sb.WriteByte(escape)
		}
	}
	return sb.String(), true
}

// printedVariants are the texts a command makes when echo -e, a printf format and a printf %b operand
// decode the backslash escapes in it, for a command that has echo or printf in it and a backslash.
func printedVariants(command string) []string {
	if !strings.Contains(command, `\`) || !printsText.MatchString(command) {
		return nil
	}
	var out []string
	for _, mode := range []printMode{echoEscapes, formatEscapes, operandEscapes} {
		text, _ := decodePrinted(command, mode)
		if text != command && !slices.Contains(out, text) {
			out = append(out, text)
		}
	}
	if decoded := ansiFull(command); decoded != command && !slices.Contains(out, decoded) {
		out = append(out, decoded)
	}
	return out
}
