package prreviewguard

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// A here-document or here-string hands its text to the command's standard input, and the command may
// run it (a shell, source, make, eval, xargs, an editor, a script the text was written to). So every
// body is read as shell, whatever it is fed to, and the call is refused when the body holds a pull
// request or a push around the hooks, as the text-based hook does.
//
// What a command known to take its input as data (git commit, tag and notes with -F -, gh pr with
// --body-file - and gh api with --input -, curl with -d @-, and the readers of text in textreaders.go:
// python3 -, jq, cat, tee) gains is only that a body that does not parse as shell, an apostrophe in a
// commit message for one, is not refused: nothing there could be read, and nothing in the command makes
// it likely to run.

const heredocAdvice = "put the text in a file and pass it with --body-file or -F instead of a heredoc"

// heredocElsewhere is the way out for a here-document that does not parse, handed to a command that is
// not git or gh: the guard cannot read it next to a pull request or a push, so the two are separated.
const heredocElsewhere = "send the here-document in a call of its own, or write its text to a file and pass the file"

var (
	dataFlagsGit     = []string{"-F", "--file"}
	dataFlagsGh      = []string{"--body-file", "-F"}
	dataFlagsRelease = []string{"--notes-file", "-F"}
	dataFlagsAPI     = []string{"--input"}
	dataFlagsCurl    = []string{"-d", "--data", "--data-binary", "--data-ascii", "--json"}

	// readers are the commands that neither run a file nor copy what they read into one.
	readers = setOf("cd", "pushd", "popd", "echo", "printf", "test", "[", "true", "false", ":", "ls", "rm", "mkdir",
		"pwd", "cat", "head", "tail", "wc", "grep", "jq", "sleep", "date", "read")

	// the subcommands of git and gh that only read, store or send what they are given.
	gitPlain       = setOf("status", "diff", "log", "show", "add", "commit", "tag", "notes", "ls-files", "rev-parse", "branch", "checkout", "switch", "push", "fetch", "pull", "remote", "rev-list", "describe", "shortlog")
	ghPlain        = setOf("pr", "issue", "api")
	gitRunsPrefix  = []string{"--exec", "--receive-pack", "--upload-pack", "--ext-diff", "--extcmd"}
	editorFlag     = regexp.MustCompile(`^-[A-Za-z]*e[A-Za-z]*$`)
	dataEnvName    = regexp.MustCompile(`^(?:GIT_AUTHOR_[A-Z]+|GIT_COMMITTER_[A-Z]+|LC_[A-Z]+|LANG|TZ)$`)
	preloadEnvName = regexp.MustCompile(`^(?:LD_.*|PYTHON.*|NODE_.*|RUBY.*|GCONV_PATH|LOCPATH|NLSPATH)$`)
	riskyEnvName   = regexp.MustCompile(`^(?:GIT_.*|GH_.*|LD_.*|XDG_.*|SSH_.*|BASH_.*|PAGER|EDITOR|VISUAL|BROWSER|PATH|ENV|SHELL|HOME|IFS|CDPATH|PROMPT_COMMAND|PS4|SHELLOPTS)$`)
)

// stdinTaken is true when value follows one of flags (or is glued to it, `-F-`, `--file=-`).
func stdinTaken(words []string, flags []string, value string) bool {
	for index, word := range words {
		for _, flag := range flags {
			switch {
			case word == flag && index+1 < len(words) && words[index+1] == value:
				return true
			case strings.HasPrefix(word, flag+"=") && word[len(flag)+1:] == value:
				return true
			case len(flag) == 2 && word == flag+value:
				return true
			}
		}
	}
	return false
}

// gitSubcommand is the subcommand of git's arguments and what follows it; it is empty when a
// configuration other than the user's name or e-mail is set on the command line (an alias, an editor, a
// ssh command), which may run anything on the text the command is fed.
func gitSubcommand(args []string) (string, []string) {
	userSetting := func(setting string) bool { return strings.HasPrefix(strings.ToLower(setting), "user.") }
	for index := 0; index < len(args); index++ {
		switch arg := args[index]; {
		case arg == "-c":
			if index+1 >= len(args) || !userSetting(args[index+1]) {
				return "", nil
			}
			index++
		case strings.HasPrefix(arg, "-c") && !strings.HasPrefix(arg, "--"):
			if !userSetting(arg[2:]) {
				return "", nil
			}
		case arg == "--config-env":
			return "", nil
		case arg == "-C" || arg == "--git-dir" || arg == "--work-tree" || arg == "--namespace" ||
			arg == "--super-prefix" || arg == "--attr-source":
			index++
		case strings.HasPrefix(arg, "-"):
		default:
			return arg, args[index+1:]
		}
	}
	return "", nil
}

func ghPositionals(args []string) []string {
	var out []string
	skip := false
	for _, arg := range args {
		switch {
		case skip:
			skip = false
		case ghValueFlags[arg]:
			skip = true
		case !strings.HasPrefix(arg, "-"):
			out = append(out, arg)
		}
	}
	return out
}

// opensAnEditor is true when a word asks git or gh to edit the text it was given, which runs the
// editor (a program the command may have chosen) on it.
func opensAnEditor(words []string) bool {
	for _, word := range words {
		if word == "--edit" || word == "--editor" || editorFlag.MatchString(word) {
			return true
		}
	}
	return false
}

// readsStdinAsData is true for a command that takes its standard input as text to store or send.
func readsStdinAsData(words []string) bool {
	if hasDyn(words[0]) {
		return false
	}
	switch baseName(words[0]) {
	case "git":
		sub, rest := gitSubcommand(words[1:])
		return (sub == "commit" || sub == "tag" || sub == "notes" || sub == "merge") && stdinTaken(rest, dataFlagsGit, "-") && !opensAnEditor(rest)
	case "gh":
		positionals := ghPositionals(words[1:])
		switch {
		case len(positionals) > 0 && (positionals[0] == "pr" || positionals[0] == "issue"):
			return stdinTaken(words[1:], dataFlagsGh, "-") && !opensAnEditor(words[1:])
		case len(positionals) > 0 && positionals[0] == "release":
			return stdinTaken(words[1:], dataFlagsRelease, "-") && !opensAnEditor(words[1:])
		case len(positionals) > 0 && positionals[0] == "api":
			return stdinTaken(words[1:], dataFlagsAPI, "-")
		}
	case "curl":
		return stdinTaken(words[1:], dataFlagsCurl, "@-")
	}
	return false
}

// staticWords are the words of a command resolved without side effects: a run-time word is a
// private-use rune that equals nothing.
func (k *walker) staticWords(args []*syntax.Word) []string {
	return (&walker{a: &analysis{}, src: k.src}).words(args)
}

// span is the text of the arithmetic node a walk read last. A node nested in it is part of that text and
// is not read again, which keeps the time of a deep nesting from growing with its square; a node that only
// ends before it does is not nested (the walk visits the command of a statement before its redirections,
// which are written first), so the test is containment, not the end.
type span struct{ start, end int }

// opens is true for a node that lies outside the span, which it then becomes.
func (s *span) opens(n syntax.Node) bool {
	start, end := int(n.Pos().Offset()), int(n.End().Offset())
	if start >= s.start && end <= s.end {
		return false
	}
	*s = span{start, end}
	return true
}

// appendsToPath is true for `PATH+=...` and `PATH=$PATH:...`, which keep the directories a name was found in
// ahead of the new ones.
func appendsToPath(a *syntax.Assign) bool {
	if a.Append {
		return true
	}
	if a.Value == nil || len(a.Value.Parts) < 2 {
		return false
	}
	param, ok := a.Value.Parts[0].(*syntax.ParamExp)
	if !ok || param.Param == nil || param.Param.Value != "PATH" || param.Exp != nil || param.Slice != nil || param.Repl != nil {
		return false
	}
	lit, ok := a.Value.Parts[1].(*syntax.Lit)
	return ok && strings.HasPrefix(lit.Value, ":")
}

// shadowNames are the names a function or an alias of the program defines anywhere in it, before or after the
// command that uses one: a loop or a later call reaches the definition. funcDecl adds the functions that text
// run by eval or source defines, as the walk reaches them.
func shadowNames(file *syntax.File, src string) map[string]bool {
	names := map[string]bool{}
	reader := &walker{a: &analysis{}, src: src}
	syntax.Walk(file, func(n syntax.Node) bool {
		switch x := n.(type) {
		case *syntax.FuncDecl:
			names[x.Name.Value] = true
		case *syntax.CallExpr:
			words := reader.staticWords(x.Args)
			for len(words) > 0 && (words[0] == "builtin" || words[0] == "command") {
				words = words[1:]
				for len(words) > 0 && commandOption(words[0]) {
					words = words[1:]
				}
			}
			if len(words) > 0 && baseName(words[0]) == "alias" {
				for _, word := range words[1:] {
					name, _, _ := strings.Cut(word, "=")
					names[name] = true
				}
			}
		}
		return true
	})
	return names
}

// shadows is true for a program that may change what a command name runs, or what a name stands for: a
// function, an alias, a PATH, text it evaluates, a command table or alias table of the shell (BASH_CMDS,
// BASH_ALIASES and the other BASH_ names, spelled however the program spells them), a nameref, and the
// builtins that write such a table (hash, enable, printf -v), also behind builtin and command. The narrow
// reading leaves out a function, a static alias, `unalias`, `shopt` and an append to PATH, which only
// the names that shadowNames lists can reach.
func shadows(file *syntax.File, src string, narrow bool) bool {
	found := false
	reader := &walker{a: &analysis{}, src: src}
	bodies := map[*syntax.Word]bool{}
	var arithmetic span
	syntax.Walk(file, func(n syntax.Node) bool {
		switch x := n.(type) {
		case *syntax.FuncDecl:
			found = found || !narrow
		case *syntax.Assign:
			found = found || (x.Name != nil && ((x.Name.Value == "PATH" && (!narrow || !appendsToPath(x))) || strings.HasPrefix(x.Name.Value, "BASH_"))) ||
				(x.Naked && x.Value != nil && strings.HasPrefix(reader.word(x.Value), "-") && strings.Contains(reader.word(x.Value), "n"))
		case *syntax.Redirect:
			if x.Hdoc != nil {
				bodies[x.Hdoc] = true
			}
		case *syntax.ParamExp:
			found = found || (x.Param != nil && strings.HasPrefix(x.Param.Value, "BASH_")) || assignsByExpansion(x)
		case *syntax.Word:
			found = found || (!bodies[x] && namesBash(x))
		case *syntax.CallExpr:
			found = found || namesBuiltinThatSwaps(reader.staticWords(x.Args), narrow)
		case *syntax.CoprocClause:
			found = found || (x.Name != nil && namesAVariableThatSwaps([]string{reader.word(x.Name)}))
		case *syntax.ForClause:
			if loop, ok := x.Loop.(*syntax.WordIter); ok && loop.Name != nil {
				found = found || namesAVariableThatSwaps([]string{loop.Name.Value})
			}
		case *syntax.ArithmCmd, *syntax.ArithmExp, *syntax.CStyleLoop, *syntax.LetClause:
			if start, end := int(x.Pos().Offset()), int(x.End().Offset()); start >= 0 && start <= end && end <= len(src) && arithmetic.opens(x) {
				found = found || arithmeticSwaps(src[start:end])
			}
		}
		return !found
	})
	return found
}

// namesBash is true for a word that spells BASH_ once its quotes are gone, or that builds text from
// escapes (an ANSI-C string with a backslash): its own parts only, a substitution in it is walked as the
// program it is.
func namesBash(word *syntax.Word) bool {
	var sb strings.Builder
	var escapes func(parts []syntax.WordPart) bool
	escapes = func(parts []syntax.WordPart) bool {
		for _, part := range parts {
			switch p := part.(type) {
			case *syntax.Lit:
				sb.WriteString(p.Value)
			case *syntax.SglQuoted:
				if p.Dollar && strings.Contains(p.Value, `\`) {
					return true
				}
				sb.WriteString(p.Value)
			case *syntax.DblQuoted:
				if escapes(p.Parts) {
					return true
				}
			}
		}
		return false
	}
	return escapes(word.Parts) || strings.Contains(hintText(sb.String()), "BASH_")
}

// namesBuiltinThatSwaps is true for a command that is, or runs behind builtin and command, a builtin
// that changes what a name runs or stands for. In the narrow reading an alias or a function changes only
// its own name (see shadowNames), so a static `alias`, `unalias` and `shopt` do not count.
func namesBuiltinThatSwaps(words []string, narrow bool) bool {
	for len(words) > 0 && (words[0] == "builtin" || words[0] == "command") {
		words = words[1:]
		for len(words) > 0 && commandOption(words[0]) {
			words = words[1:]
		}
	}
	if len(words) == 0 {
		return false
	}
	switch baseName(words[0]) {
	case "alias":
		return !narrow || slices.ContainsFunc(words[1:], hasDyn)
	case "unalias", "shopt":
		return !narrow
	case "enable", "hash", "eval", "source", ".":
		return true
	case "printf":
		for _, word := range words[1:] {
			if strings.HasPrefix(word, "-v") {
				return true
			}
			if !strings.HasPrefix(word, "-") || word == "--" {
				break
			}
		}
	case "read", "getopts", "let", "local", "readonly", "declare", "typeset":
		return namesAVariableThatSwaps(words[1:])
	case "wait":
		for index, word := range words[1:] {
			if strings.HasPrefix(word, "-") && strings.Contains(word, "p") {
				return namesAVariableThatSwaps(words[index+2:])
			}
		}
	}
	return false
}

// arithmeticAssignment is an assignment operator in an arithmetic text: =, +=, <<=, ++, -- and the like,
// not a comparison.
var arithmeticAssignment = regexp.MustCompile(`(?:^|[^=!<>])(?:[-+*/%&|^]|<<|>>)?=(?:[^=]|$)|\+\+|--`)

// arithmeticSwaps is true for the text of an arithmetic command, expansion or loop, or of let, that
// assigns a variable built at run time or one that swaps (see namesAVariableThatSwaps); the text that
// only reads or compares is not one.
func arithmeticSwaps(text string) bool {
	return arithmeticAssignment.MatchString(text) && (strings.ContainsAny(strings.TrimLeft(text, "$"), "$`") || namesAVariableThatSwaps([]string{text}))
}

// assignsByExpansion is true for a ${name=word} or ${name:=word} that assigns a variable that swaps.
func assignsByExpansion(x *syntax.ParamExp) bool {
	return x.Param != nil && x.Exp != nil && (x.Exp.Op == syntax.AssignUnset || x.Exp.Op == syntax.AssignUnsetOrNull) &&
		namesAVariableThatSwaps([]string{x.Param.Value})
}

// swappedNames are the variables that change what a command name runs, what a shell prints or reads, or
// which code a program loads: the assignments that make a program unreadable and the preload names.
var swappedNames = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]*`)

// namesAVariableThatSwaps is true for the operands of a builtin that assigns a variable by name (read,
// getopts, let, wait -p) when one is built at run time or spells one of the variables above, an element
// of an array included (PATH, BASH_CMDS[python3], IFS, PS4, LD_PRELOAD).
func namesAVariableThatSwaps(operands []string) bool {
	for _, operand := range operands {
		if hasDyn(operand) {
			return true
		}
		for _, name := range swappedNames.FindAllString(operand, -1) {
			if riskyEnvName.MatchString(name) || preloadEnvName.MatchString(name) {
				return true
			}
		}
	}
	return false
}

// receiver is the command of a statement whose here-documents are being judged, with its words, when it
// is a plain call the guard may read them for: a program that shadows names, an assignment that changes
// what a program runs and a git alias or configuration set earlier all make it a command that may be
// anything. interpreterEnv is true when an assignment in front is one only an interpreter may have.
func (k *walker) receiver(s *syntax.Stmt, st *state) (call *syntax.CallExpr, words []string, interpreterEnv bool, ok bool) {
	call, isCall := s.Cmd.(*syntax.CallExpr)
	if !isCall || len(call.Args) == 0 || k.a.shadowed || (st != nil && (st.gitAlias || st.gitCfg)) {
		return nil, nil, false, false
	}
	for _, assign := range call.Assigns {
		switch {
		case assign.Name != nil && dataEnvName.MatchString(assign.Name.Value):
		case assign.Name != nil && interpreterEnvName.MatchString(assign.Name.Value):
			interpreterEnv = true
		default:
			return nil, nil, false, false
		}
	}
	return call, k.staticWords(call.Args), interpreterEnv, true
}

// readsAsData is true when the here-documents and here-strings of s are, as far as the command shows,
// data for its command.
func (k *walker) readsAsData(s *syntax.Stmt, st *state) bool {
	call, words, interpreterEnv, ok := k.receiver(s, st)
	return ok && ((!interpreterEnv && readsStdinAsData(words)) || k.readsAsText(s, call, words, st, interpreterEnv))
}

// bashBuiltins are the commands bash runs itself, in the shell that reads them.
var bashBuiltins = setOf(".", ":", "[", "alias", "bg", "bind", "break", "builtin", "caller", "cd", "command", "compgen", "complete",
	"compopt", "continue", "declare", "dirs", "disown", "echo", "enable", "eval", "exec", "exit", "export", "false", "fc", "fg",
	"getopts", "hash", "help", "history", "jobs", "kill", "let", "local", "logout", "mapfile", "popd", "printf", "pushd", "pwd", "read",
	"readarray", "readonly", "return", "set", "shift", "shopt", "source", "suspend", "test", "times", "trap", "true", "type", "typeset",
	"ulimit", "umask", "unalias", "unset", "wait")

// plainBuiltins are the builtins that neither run a string nor take a redirection for the shell that
// runs them. Any other builtin (exec, trap, mapfile and readarray with -C, compgen and complete, bind,
// fc, jobs -x and the like) may.
var plainBuiltins = setOf(":", "[", "break", "cd", "continue", "dirs", "echo", "exit", "false", "help", "kill", "let",
	"logout", "popd", "printf", "pushd", "pwd", "read", "return", "set", "shift", "test", "times", "true", "type",
	"ulimit", "umask", "unset", "wait")

// mayRedirectShell is true for a command that may change where the commands after it print or read, or
// run a string in the shell that reads it: a builtin that is not one of plainBuiltins (exec, trap, mapfile
// -C, ...), also behind builtin and command and their options, and a command word built at run time,
// which may be any of them. Anything else is a program of its own, or a function, which shadows rules out.
func mayRedirectShell(words []string) bool {
	for len(words) > 0 && (words[0] == "builtin" || words[0] == "command") {
		words = words[1:]
		for len(words) > 0 && strings.HasPrefix(words[0], "-") && !hasDyn(words[0]) {
			words = words[1:]
		}
	}
	if len(words) == 0 {
		return false
	}
	if hasDyn(words[0]) {
		return true
	}
	name := words[0]
	return bashBuiltins[name] && !plainBuiltins[name]
}

// replacesTheShell is true for exec and for a command word built at run time, also behind builtin and command.
func replacesTheShell(words []string) bool {
	for len(words) > 0 && (words[0] == "builtin" || words[0] == "command") {
		words = words[1:]
		for len(words) > 0 && commandOption(words[0]) {
			words = words[1:]
		}
	}
	return len(words) > 0 && (hasDyn(words[0]) || words[0] == "exec")
}

// census is what the program holds that could run a file, read once for all its here-documents: a
// violation nothing excuses, the commands that are not safe (a here-document's own command is excused),
// and the words that glob or expand (the file a here-document writes is excused).
type census struct {
	hard   bool
	unsafe []syntax.Command
	loose  []*syntax.Word
	// rewired is true when a command could send what another prints, or reads, somewhere a shell is: a
	// descriptor above 2 or in a variable, a read-write redirect, a command that may redirect the shell.
	// swaps is true when a declaration may make a name stand for another (a nameref). Both are part of
	// hard, which also holds the assignments to the names that change what a program runs.
	rewired, swaps bool
	// streams is true when a descriptor above 2 is used or a program is replaced by exec or a command word
	// built at run time: what another command prints may reach a shell through it.
	streams bool
	// preloads is true when a name that makes an interpreter load code of its own is assigned: LD_*,
	// PYTHON* other than the ones an interpreter may be given, NODE_*, RUBY*, GCONV_PATH, LOCPATH, NLSPATH.
	preloads bool
}

func (k *walker) census() *census {
	if k.a.census != nil {
		return k.a.census
	}
	c := &census{}
	judged := map[*syntax.Word]bool{}
	syntax.Walk(k.a.file, func(n syntax.Node) bool {
		switch x := n.(type) {
		case *syntax.Redirect:
			if x.Hdoc != nil {
				judged[x.Hdoc] = true
			}
			if x.Op == syntax.WordHdoc && x.Word != nil {
				judged[x.Word] = true
			}
			c.rewired = c.rewired || !k.keepsToStdDescriptors(x)
			c.streams = c.streams || !k.keepsToStdDescriptors(x)
		case *syntax.DeclClause:
			if len(x.Assigns) > 0 {
				c.unsafe = append(c.unsafe, x)
				c.rewired = true
			}
			for _, arg := range x.Args {
				if arg.Naked && arg.Value != nil {
					option := k.staticWords([]*syntax.Word{arg.Value})[0]
					c.swaps = c.swaps || hasDyn(option) || !strings.HasPrefix(option, "-") || strings.ContainsAny(option, "nI")
				}
			}
		case *syntax.Assign:
			c.hard = c.hard || (x.Name != nil && riskyEnvName.MatchString(x.Name.Value))
			c.preloads = c.preloads || (x.Name != nil && preloadEnvName.MatchString(x.Name.Value) && !interpreterEnvName.MatchString(x.Name.Value))
			if x.Value != nil {
				judged[x.Value] = true
			}
		case *syntax.CallExpr:
			for _, w := range x.Args {
				judged[w] = true
			}
			if len(x.Args) > 0 && !k.safeCommand(k.staticWords(x.Args), len(x.Assigns) == 0) {
				c.unsafe = append(c.unsafe, x)
			}
			c.rewired = c.rewired || (len(x.Args) > 0 && mayRedirectShell(k.staticWords(x.Args)))
			c.streams = c.streams || (len(x.Args) > 0 && replacesTheShell(k.staticWords(x.Args)))
		case *syntax.Word:
			if !judged[x] && (globbed(x) || k.expands(x)) {
				c.loose = append(c.loose, x)
			}
		}
		return true
	})
	c.hard = c.hard || c.rewired || c.swaps
	k.a.census = c
	return c
}

// nothingRuns is true when every other command of the program is a reader or git or gh doing one of
// the plain things (status, log, add, commit, push, pr and issue and the like) or an interpreter or
// filter that cannot take a file for shell, with no option that runs a command and nothing but its own
// words, no assignment changes what a program runs and no descriptor above 2 is in use. The files the
// statement writes are not named by anything that could run them, however the name is spelled.
func (k *walker) nothingRuns(declaring *syntax.Stmt, targets ...*syntax.Word) bool {
	c := k.census()
	if c.hard {
		return false
	}
	for _, call := range c.unsafe {
		if declaring == nil || declaring.Cmd != call {
			return false
		}
	}
	for _, word := range c.loose {
		excused := false
		for _, target := range targets {
			excused = excused || target == word
		}
		if !excused {
			return false
		}
	}
	return true
}

// expands is true for a word with a parameter, command or arithmetic expansion or a brace expansion.
func (k *walker) expands(w *syntax.Word) bool {
	return hasDyn(k.staticWords([]*syntax.Word{w})[0])
}

func (k *walker) safeCommand(words []string, noAssignments bool) bool {
	if hasDyn(words[0]) {
		return false
	}
	name := baseName(words[0])
	if readers[name] && plainProgram(words[0]) {
		return true
	}
	if name == "command" && len(words) > 1 && !strings.HasPrefix(words[1], "-") {
		return k.safeCommand(words[1:], noAssignments)
	}
	if noAssignments && (runsNoShell(words) || (plainProgram(words[0]) && textProgram(words[min(wrapperLength(words), len(words)-1):]))) {
		return true
	}
	for _, w := range words {
		if strings.Contains(w, "::") {
			return false
		}
	}
	if !noAssignments || (name != "git" && name != "gh") {
		return false
	}
	var allowed bool
	if name == "git" {
		sub, _ := gitSubcommand(words[1:])
		allowed = gitPlain[sub]
	} else if positionals := ghPositionals(words[1:]); len(positionals) > 0 {
		allowed = ghPlain[positionals[0]]
	}
	if !allowed {
		return false
	}
	for index, word := range words[1:] {
		previous := words[index]
		if hasPrefixAny(word, gitRunsPrefix) || (hasDyn(word) && !ghValueFlags[previous] && previous != "-m" && previous != "--message") {
			return false
		}
	}
	return !opensAnEditor(words[1:])
}

func hasPrefixAny(word string, prefixes []string) bool {
	for _, prefix := range prefixes {
		if strings.HasPrefix(word, prefix) {
			return true
		}
	}
	return false
}

// takesMessages is true when the here-documents of s feed a text that a file could carry with -F or
// --body-file: the statement's command is git or gh, behind the wrappers that run it as it is, or the
// statement is substituted into the words of one (`git commit -m "$(cat <<'EOF' ...)"`).
func (k *walker) takesMessages(s *syntax.Stmt) bool {
	for node := syntax.Node(s.Cmd); node != nil; node = k.a.parentOf(node) {
		call, ok := node.(*syntax.CallExpr)
		if !ok || len(call.Args) == 0 {
			continue
		}
		words := k.staticWords(call.Args)
		words = words[wrapperLength(words):]
		if len(words) > 0 && !hasDyn(words[0]) && (baseName(words[0]) == "git" || baseName(words[0]) == "gh") {
			return true
		}
	}
	return false
}

// stdinBodies reads the text that the here-documents and here-strings of s hand to its command.
func (k *walker) stdinBodies(s *syntax.Stmt, st *state) {
	var bodies []*syntax.Redirect
	for _, r := range s.Redirs {
		if r.Op == syntax.Hdoc || r.Op == syntax.DashHdoc || r.Op == syntax.WordHdoc {
			bodies = append(bodies, r)
		}
	}
	if len(bodies) == 0 {
		return
	}
	reading := bodyReading{data: k.readsAsData(s, st), messages: k.takesMessages(s)}
	reading.program = !reading.data && k.readsAsProgram(s, st)
	reading.filter = !reading.data && k.bodyIsText(s, st)
	for _, r := range bodies {
		k.apart(func() { k.readAsShell(r, st, reading) })
	}
}

// bodyReading is what the command that gets a here-document makes of its text: data (the program around
// it is closed), the program of an interpreter of another language than shell, or what it may be, shell;
// and whether the command is one a message file can replace the here-document for.
type bodyReading struct{ data, program, messages, filter bool }

// cannotRead is the refusal for a text that does not parse: a command that takes messages is told to
// use a file for it, any other to keep the here-document out of a call that mentions a pull request or a
// push, since the call holds neither a message nor a pull request body.
func (b bodyReading) cannotRead(err error) {
	switch {
	case b.messages:
		giveUp("a here-document or here-string that may be run as a script does not parse (%v); %s", err, heredocAdvice)
	case b.program:
		panic(unreadable{reason: fmt.Sprintf("a here-document of this command does not parse as shell (%v), and mentions a pull request, a push, a hook bypass, an alias or a dynamic gh call; %s.", err, heredocElsewhere), heredoc: true})
	}
	panic(unreadable{reason: fmt.Sprintf("a here-document of this command that may be run as a script does not parse (%v); %s.", err, heredocElsewhere), heredoc: true})
}

// refusesUnparsed is true for a text that does not parse and must be refused: a here-document, unless
// its command runs it as a program, and any text that mentions what the guard looks for.
func (b bodyReading) refusesUnparsed(heredoc bool, raw string) bool {
	if b.program {
		return mentionsProgram(raw)
	}
	return heredoc || mentions(raw) || pushHint(hintText(raw))
}

// readAsShell reads the text of one here-document or here-string as the shell script it may be: any
// pull request or push around the hooks in it is refused, and so is a heredoc that does not parse
// unless its command takes it as data. A body that is the program of an interpreter is refused when it
// does not parse only if it mentions a pull request or a push, as a here-string is.
func (k *walker) readAsShell(r *syntax.Redirect, st *state, reading bodyReading) {
	heredoc := r.Op != syntax.WordHdoc
	var text string
	if heredoc {
		text = k.heredocText(r)
	} else {
		// bash ends a here-string with a newline, which a trailing backslash joins away (`'git push --no-verify\'`).
		text = k.word(r.Word) + "\n"
	}
	raw := k.a.value(text)
	file, err := parseShell(raw, k.a.deadline)
	if err != nil {
		if !reading.data && reading.refusesUnparsed(heredoc, raw) {
			reading.cannotRead(err)
		}
		if !reading.data && !reading.program {
			inner := *st
			k.skipped(&inner, false)
		}
		return
	}
	defer func() {
		if recovered := recover(); recovered != nil {
			if stuck, ok := recovered.(unreadable); ok && !stuck.heredoc && !strings.Contains(stuck.reason, heredocAdvice) {
				stuck.reason += " in a here-document or here-string; " + heredocAdvice
				panic(stuck)
			}
			panic(recovered)
		}
	}()
	k.a.depth++
	defer func() { k.a.depth-- }()
	if k.a.depth > maxDepth {
		giveUp("shell strings nested too deeply")
	}
	seen, keys := k.a.entries, k.a.keys
	k.a.entries, k.a.keys = nil, map[string]bool{}
	defer func() { k.a.entries, k.a.keys = seen, keys }()
	inner := inherit(st, &envFx{}, false)
	inner.piped = false
	k.a.prose++
	defer func() { k.a.prose-- }()
	wasData, wasStored, wasOpening := k.a.dataBody, k.a.storedBody, k.a.prCreateMentioned
	k.a.dataBody, k.a.storedBody, k.a.prCreateMentioned = reading.data || reading.filter, reading.data, mentionsOpening(hintText(raw))
	defer func() { k.a.dataBody, k.a.storedBody, k.a.prCreateMentioned = wasData, wasStored, wasOpening }()
	k.nested(raw).stmtList(file.Stmts, &inner)
	for _, e := range k.a.entries {
		if !keys[entryKey(e.hit, e.cwd, e.cwdKnown)] {
			giveUp("a here-document or here-string that may be run as a script holds a pull request or a push around the hooks; %s", heredocAdvice)
		}
	}
}
