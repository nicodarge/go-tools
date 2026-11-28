package prreviewguard

import (
	"regexp"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// A here-document or here-string hands its text to the command's standard input, and the command may
// run it (a shell, source, make, eval, xargs, an editor, a script the text was written to). So every
// body is read as shell, whatever it is fed to, and the call is refused when the body holds a pull
// request or a push around the hooks, as the text-based hook does.
//
// What a command known to take its input as data (git commit, tag and notes with -F -, gh pr with
// --body-file - and gh api with --input -, curl with -d @-, a bare cat that writes a file nothing else
// in the command runs) gains is only that a body that does not parse as shell, an apostrophe in a
// commit message for one, is not refused: nothing there could be read, and nothing in the command makes
// it likely to run.

const heredocAdvice = "put the text in a file and pass it with --body-file or -F instead of a heredoc"

var (
	dataFlagsGit     = []string{"-F", "--file"}
	dataFlagsGh      = []string{"--body-file", "-F"}
	dataFlagsRelease = []string{"--notes-file", "-F"}
	dataFlagsAPI     = []string{"--input"}
	dataFlagsCurl    = []string{"-d", "--data", "--data-binary", "--data-ascii", "--json"}

	// readers are the commands that neither run a file nor copy what they read into one.
	readers = setOf("cd", "pushd", "popd", "echo", "printf", "test", "[", "true", "false", ":", "ls", "rm", "mkdir",
		"pwd", "cat", "head", "tail", "wc", "grep", "jq", "sleep", "date")

	// the subcommands of git and gh that only read, store or send what they are given.
	gitPlain      = setOf("status", "diff", "log", "show", "add", "commit", "tag", "notes", "ls-files", "rev-parse", "branch", "checkout", "switch", "push", "fetch", "pull", "remote", "rev-list", "describe", "shortlog")
	ghPlain       = setOf("pr", "issue", "api")
	gitRunsPrefix = []string{"--exec", "--receive-pack", "--upload-pack", "--ext-diff", "--extcmd"}
	editorFlag    = regexp.MustCompile(`^-[A-Za-z]*e[A-Za-z]*$`)
	dataEnvName   = regexp.MustCompile(`^(?:GIT_AUTHOR_[A-Z]+|GIT_COMMITTER_[A-Z]+|LC_[A-Z]+|LANG|TZ)$`)
	riskyEnvName  = regexp.MustCompile(`^(?:GIT_.*|GH_.*|LD_.*|XDG_.*|SSH_.*|BASH_.*|PAGER|EDITOR|VISUAL|BROWSER|PATH|ENV|SHELL|HOME|IFS|CDPATH|PROMPT_COMMAND|PS4|SHELLOPTS)$`)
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

// shadows is true for a program that may change what a command name runs: a function, an alias, a
// PATH, or text it evaluates.
func shadows(file *syntax.File) bool {
	found := false
	syntax.Walk(file, func(n syntax.Node) bool {
		switch x := n.(type) {
		case *syntax.FuncDecl:
			found = true
		case *syntax.Assign:
			found = found || (x.Name != nil && x.Name.Value == "PATH")
		case *syntax.CallExpr:
			if len(x.Args) > 0 {
				switch baseName((&walker{a: &analysis{}}).staticWords(x.Args[:1])[0]) {
				case "alias", "unalias", "shopt", "enable", "hash", "eval", "source", ".":
					found = true
				}
			}
		}
		return !found
	})
	return found
}

// readsAsData is true when the here-documents and here-strings of s are, as far as the command shows,
// data for its command.
func (k *walker) readsAsData(s *syntax.Stmt, st *state) bool {
	call, ok := s.Cmd.(*syntax.CallExpr)
	if !ok || len(call.Args) == 0 || k.a.shadowed || (st != nil && (st.gitAlias || st.gitCfg)) {
		return false
	}
	for _, assign := range call.Assigns {
		if assign.Name == nil || !dataEnvName.MatchString(assign.Name.Value) {
			return false
		}
	}
	words := k.staticWords(call.Args)
	return readsStdinAsData(words) || k.writesAFileNeverRun(s, words)
}

// writesAFileNeverRun is true for a bare `cat` of the here-document into a literal file that nothing
// else in the command runs, sources, copies or hands to git as configuration.
func (k *walker) writesAFileNeverRun(s *syntax.Stmt, words []string) bool {
	if !k.root || k.a.file == nil || len(words) != 1 || hasDyn(words[0]) || baseName(words[0]) != "cat" {
		return false
	}
	var target *syntax.Word
	for _, r := range s.Redirs {
		if (r.Op == syntax.RdrOut || r.Op == syntax.AppOut || r.Op == syntax.RdrClob) && (r.N == nil || r.N.Value == "1") {
			target = r.Word
		}
	}
	if target == nil {
		return false
	}
	path := k.staticWords([]*syntax.Word{target})[0]
	base := baseName(path)
	if path == "" || hasDyn(path) || strings.ContainsAny(path, "*?[{") || base == "" || base == "." || base == ".." ||
		strings.HasPrefix(base, ".") || pathHasComponent(path, ".git") || pathHasComponent(path, "hooks") {
		return false
	}
	return k.nothingRuns(s, target)
}

func pathHasComponent(path, name string) bool {
	for _, part := range strings.Split(path, "/") {
		if part == name {
			return true
		}
	}
	return false
}

// nothingRuns is true when every other command of the program is a reader or git or gh doing one of
// the plain things (status, log, add, commit, push, pr and issue and the like) with no option that
// runs a command and nothing but its own words, and no assignment changes what a program runs. The
// file is not named by anything that could run it, however the name is spelled.
func (k *walker) nothingRuns(declaring *syntax.Stmt, target *syntax.Word) bool {
	clean := true
	judged := map[*syntax.Word]bool{target: true}
	syntax.Walk(k.a.file, func(n syntax.Node) bool {
		if !clean {
			return false
		}
		switch x := n.(type) {
		case *syntax.Redirect:
			if x.Hdoc != nil {
				judged[x.Hdoc] = true
			}
		case *syntax.Assign:
			clean = x.Name == nil || !riskyEnvName.MatchString(x.Name.Value)
			if x.Value != nil {
				judged[x.Value] = true
			}
		case *syntax.CallExpr:
			for _, w := range x.Args {
				judged[w] = true
			}
			if declaring != nil && declaring.Cmd == x {
				return true
			}
			if len(x.Args) > 0 {
				clean = k.safeCommand(k.staticWords(x.Args), len(x.Assigns) == 0)
			}
		case *syntax.Word:
			if !judged[x] {
				clean = !globbed(x) && !k.expands(x)
			}
		}
		return true
	})
	return clean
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
	if readers[name] {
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
	data := k.readsAsData(s, st)
	for _, r := range bodies {
		k.readAsShell(r, st, data)
	}
}

// readAsShell reads the text of one here-document or here-string as the shell script it may be: any
// pull request or push around the hooks in it is refused, and so is a heredoc that does not parse
// unless its command takes it as data.
func (k *walker) readAsShell(r *syntax.Redirect, st *state, data bool) {
	heredoc := r.Op != syntax.WordHdoc
	var text string
	if heredoc {
		text = k.heredocText(r)
	} else {
		text = k.word(r.Word)
	}
	raw := k.a.raw(text)
	file, err := parseShell(raw)
	if err != nil {
		if !data && (heredoc || mentions(raw) || pushHint(hintText(raw))) {
			giveUp("a here-document or here-string that may be run as a script does not parse (%v); %s", err, heredocAdvice)
		}
		return
	}
	defer func() {
		if recovered := recover(); recovered != nil {
			if stuck, ok := recovered.(unreadable); ok && !strings.Contains(stuck.reason, heredocAdvice) {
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
	wasData, wasOpening := k.a.dataBody, k.a.prCreateMentioned
	k.a.dataBody, k.a.prCreateMentioned = data, mentionsOpening(hintText(raw))
	defer func() { k.a.dataBody, k.a.prCreateMentioned = wasData, wasOpening }()
	k.nested(raw).stmtList(file.Stmts, &inner)
	for _, e := range k.a.entries {
		if !keys[entryKey(e.hit, e.cwd, e.cwdKnown)] {
			giveUp("a here-document or here-string that may be run as a script holds a pull request or a push around the hooks; %s", heredocAdvice)
		}
	}
}
