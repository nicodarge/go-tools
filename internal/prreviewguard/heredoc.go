package prreviewguard

import (
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// A here-document or here-string hands its text to the command's standard input. The text is data
// only for a command that is known to take it as data: git commit, tag and notes with -F -, gh pr with
// --body-file - and gh api with --input -, curl with -d @-, and a bare cat that writes a file the
// command never runs. Whatever else it is fed to may run it (a shell, source, make, eval, xargs, a
// script the text was written to), so it is read as shell and refused when it holds a pull request or a
// push around the hooks, or does not parse.

const heredocAdvice = "put the text in a file and pass it with --body-file or -F instead of a heredoc"

var (
	dataFlagsGit  = []string{"-F", "--file"}
	dataFlagsGh   = []string{"--body-file", "-F"}
	dataFlagsAPI  = []string{"--input"}
	dataFlagsCurl = []string{"-d", "--data", "--data-binary", "--data-ascii", "--json"}

	// readers are the commands that neither run a file nor copy what they read into one.
	readers = setOf("cd", "pushd", "popd", "echo", "printf", "test", "[", "true", "false", ":", "ls", "rm", "mkdir",
		"pwd", "cat", "head", "tail", "wc", "grep", "jq", "sleep", "date")
	gitFileFlags  = setOf("-F", "--file", "--body-file", "--notes-file", "-T", "--template", "--input")
	gitRunsAFile  = setOf("-c", "--config-env", "config", "alias", "--exec-path", "extension")
	gitRunsPrefix = []string{"--exec=", "--receive-pack", "--upload-pack", "--ext-diff"}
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

// gitSubcommand is the subcommand of git's arguments and what follows it; it is empty when a git
// alias is set on the command line, which may run anything on the text the command is fed.
func gitSubcommand(args []string) (string, []string) {
	for index := 0; index < len(args); index++ {
		switch arg := args[index]; {
		case arg == "-c" || arg == "--config-env":
			if index+1 < len(args) && riskyConfigText(args[index+1]) {
				return "", nil
			}
			index++
		case strings.HasPrefix(arg, "-c") && riskyConfigText(arg[2:]):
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

// readsStdinAsData is true for a command that takes its standard input as text to store or send.
func readsStdinAsData(words []string) bool {
	if hasDyn(words[0]) {
		return false
	}
	switch baseName(words[0]) {
	case "git":
		sub, rest := gitSubcommand(words[1:])
		return (sub == "commit" || sub == "tag" || sub == "notes") && stdinTaken(rest, dataFlagsGit, "-")
	case "gh":
		positionals := ghPositionals(words[1:])
		switch {
		case len(positionals) > 0 && positionals[0] == "pr":
			return stdinTaken(words[1:], dataFlagsGh, "-")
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

// readsAsData is true when the here-documents and here-strings of s are data for its command.
func (k *walker) readsAsData(s *syntax.Stmt, st *state) bool {
	call, ok := s.Cmd.(*syntax.CallExpr)
	if !ok || len(call.Args) == 0 || (st != nil && (st.gitAlias || st.gitCfg)) {
		return false
	}
	for _, assign := range call.Assigns {
		if assign.Name != nil && strings.HasPrefix(assign.Name.Value, "GIT_CONFIG") {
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
		if (r.Op == syntax.RdrOut || r.Op == syntax.AppOut || r.Op == syntax.ClbOut) && (r.N == nil || r.N.Value == "1") {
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
	return k.fileUntouched(base, s, target)
}

func pathHasComponent(path, name string) bool {
	for _, part := range strings.Split(path, "/") {
		if part == name {
			return true
		}
	}
	return false
}

// fileUntouched is true when every other command of the program is a reader, or git or gh handed the
// file only as the text of a message, and no other word names or could expand to the file.
func (k *walker) fileUntouched(base string, declaring *syntax.Stmt, target *syntax.Word) bool {
	untouched := true
	judged := map[*syntax.Word]bool{target: true}
	syntax.Walk(k.a.file, func(n syntax.Node) bool {
		if !untouched {
			return false
		}
		switch x := n.(type) {
		case *syntax.Redirect:
			if x.Hdoc != nil {
				judged[x.Hdoc] = true
			}
		case *syntax.Assign:
			if x.Value != nil {
				judged[x.Value] = true
				untouched = !strings.Contains(k.slice(x.Value), base)
			}
		case *syntax.CallExpr:
			for _, w := range x.Args {
				judged[w] = true
			}
			if len(x.Args) == 0 || (declaring != nil && declaring.Cmd == x) {
				return true
			}
			untouched = k.safeCommand(k.staticWords(x.Args), base)
		case *syntax.Word:
			if !judged[x] {
				untouched = !strings.Contains(k.slice(x), base) && !globbed(x) && !k.expands(x)
			}
		}
		return true
	})
	return untouched
}

// expands is true for a word with a parameter, command or arithmetic expansion or a brace expansion.
func (k *walker) expands(w *syntax.Word) bool {
	return hasDyn(k.staticWords([]*syntax.Word{w})[0])
}

func (k *walker) safeCommand(words []string, base string) bool {
	if hasDyn(words[0]) {
		return false
	}
	switch name := baseName(words[0]); {
	case readers[name]:
		return true
	case name == "git" || name == "gh":
		for index, word := range words[1:] {
			previous := words[index]
			if gitRunsAFile[word] || hasPrefixAny(word, gitRunsPrefix) {
				return false
			}
			if strings.Contains(word, base) && !gitFileFlags[previous] && !hasPrefixAny(word, []string{"--body-file=", "--file="}) {
				return false
			}
			if hasDyn(word) && !ghValueFlags[previous] && previous != "-m" && previous != "--message" {
				return false
			}
		}
		return true
	}
	return false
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
	if len(bodies) == 0 || k.readsAsData(s, st) {
		return
	}
	for _, r := range bodies {
		k.readAsShell(r, st)
	}
}

// readAsShell reads the text of one here-document or here-string as the shell script it may be: any
// pull request or push around the hooks in it, or a heredoc that does not parse, is refused.
func (k *walker) readAsShell(r *syntax.Redirect, st *state) {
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
		if heredoc || mentions(raw) || pushHint(quoteChars.Replace(raw)) {
			giveUp("a here-document or here-string that may be run as a script does not parse (%v); %s", err, heredocAdvice)
		}
		return
	}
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
	k.nested(raw).stmtList(file.Stmts, &inner)
	for _, e := range k.a.entries {
		if !keys[entryKey(e.hit, e.cwd, e.cwdKnown)] {
			giveUp("a here-document or here-string that may be run as a script holds a pull request or a push around the hooks; %s", heredocAdvice)
		}
	}
}
