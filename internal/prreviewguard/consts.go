package prreviewguard

import (
	"regexp"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

var (
	identifier = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]*`)

	// commandVars are the variables whose value git or gh runs as a command.
	commandVars = setOf("GIT_SSH_COMMAND", "GIT_SSH", "GIT_EDITOR", "GIT_SEQUENCE_EDITOR", "GIT_PAGER", "PAGER", "EDITOR",
		"VISUAL", "GIT_EXTERNAL_DIFF", "GIT_ASKPASS", "SSH_ASKPASS", "GIT_PROXY_COMMAND", "GH_PAGER", "GH_EDITOR",
		"GH_BROWSER", "BROWSER")
)

// commandVar reads the value of a variable that git or gh runs as a command, as the shell string it is.
func (k *walker) commandVar(name, value string, st *state, env *envFx) {
	if commandVars[name] && value != "" {
		k.script(value, inherit(st, env, false))
	}
}

// pathOption is the option of command that looks the program up in the default path: -p, repeated as
// bash accepts it. builtin takes no such option (`builtin -p cd` is an error and runs nothing).
func pathOption(word string) bool {
	return len(word) > 1 && strings.Trim(word, "p") == "-"
}

// behindWrapper is where the command that builtin or command runs starts in words, whose first word is
// the wrapper. Only command takes -p, and the first -- ends the options: the word after it is the command
// name, whatever it looks like. ran is false when no command is known to run: a lookup (`command -v`), an
// option the wrapper rejects, or nothing. unknown is true when a word built at run time stood where an
// option or the command name may be, so what runs, and where, is not known.
func behindWrapper(words []string) (start int, ran, unknown bool) {
	start = 1
	for start < len(words) && (hasDyn(words[start]) || (words[0] == "command" && pathOption(words[start]))) {
		unknown = unknown || hasDyn(words[start])
		start++
	}
	if start < len(words) && words[start] == "--" {
		start++
		if start < len(words) && hasDyn(words[start]) {
			return start, false, true
		}
	}
	if start >= len(words) || strings.HasPrefix(words[start], "-") {
		return start, false, unknown
	}
	return start, true, unknown
}

// namerefFlag is a declaration option that makes the names after it references to other variables.
var namerefFlag = regexp.MustCompile(`^-[A-Za-z]*n[A-Za-z]*$`)

// assignsByDefault notes a `${NAME:=word}` or `${NAME=word}` that the shell expands here: it assigns
// NAME, a variable git or gh runs as a command, or one named at run time (`${!N:=word}`). A literal word
// is read as the program NAME then holds; one built at run time is not known.
func (k *walker) assignsByDefault(p *syntax.ParamExp, st *state) {
	if p.Param == nil || p.Exp == nil || (p.Exp.Op != syntax.AssignUnset && p.Exp.Op != syntax.AssignUnsetOrNull) {
		return
	}
	if p.Excl {
		st.cmdVar = true
		return
	}
	if !commandVars[p.Param.Value] {
		return
	}
	value := k.word(p.Exp.Word)
	if hasDyn(value) {
		st.cmdVar = true
		return
	}
	k.commandVar(p.Param.Value, value, st, &envFx{})
}

// writesCommandVar notes a variable written by name (read, printf -v): one that is a variable git or gh
// runs as a command, or one built at run time, which could spell one.
func writesCommandVar(name string, st *state) {
	base, _, _ := strings.Cut(name, "[")
	if commandVars[base] || hasDyn(name) {
		st.cmdVar = true
	}
}

// writtenNames are the words a builtin that writes variables by name writes, as bash parses its options:
// bundled flags (`-rp`), a value glued to its flag (`-pPROMPT`) or in the next word, which for read -a is
// an array name and otherwise no name. A word built at run time where an option may be is a name too,
// since it may spell an option that eats the next word; a printf format built at run time may spell -v, so
// it and the word after it are names.
func writtenNames(builtin string, args []string) []string {
	switch builtin {
	case "getopts":
		if len(args) > 0 && args[0] == "--" {
			args = args[1:]
		}
		if len(args) > 1 {
			return args[1:2]
		}
		return nil
	case "printf":
		switch {
		case len(args) == 0:
		case args[0] == "-v":
			if len(args) > 1 {
				return args[1:2]
			}
		case strings.HasPrefix(args[0], "-v"):
			return []string{args[0][2:]}
		case hasDyn(args[0]):
			return args[:min(2, len(args))]
		}
		return nil
	}
	valueFlags := "dnOsuCc"
	if builtin == "read" {
		valueFlags = "adinNptu"
	}
	var names []string
	index := 0
	for ; index < len(args); index++ {
		word := args[index]
		if word == "--" {
			index++
			break
		}
		if hasDyn(word) {
			names = append(names, word)
			continue
		}
		if len(word) < 2 || word[0] != '-' {
			break
		}
		for at := 1; at < len(word); at++ {
			if !strings.ContainsRune(valueFlags, rune(word[at])) {
				continue
			}
			value := word[at+1:]
			if value == "" && index+1 < len(args) {
				index++
				value = args[index]
			}
			if builtin == "read" && word[at] == 'a' {
				names = append(names, value)
			}
			break
		}
	}
	return append(names, args[min(index, len(args)):]...)
}

// shellVariables are the names that change how the shell splits a word or runs text between commands.
var (
	shellVariables = regexp.MustCompile(`\b(?:IFS|PROMPT_COMMAND)\b`)
	unsetVariables = regexp.MustCompile(`\bunset(?:[ \t]+-[A-Za-z]+)*[ \t]+(?:IFS|PROMPT_COMMAND)\b`)
)

// constants are the variables the program sets once, in the straight line of the program, to a plain
// word, and never changes any other way: what `"$B"` holds after `B=feat` is known, so a push of it is
// readable. A program with a function, an eval, a source, a trap, or the name IFS or PROMPT_COMMAND
// anywhere in its text (but `unset IFS`) gives up all of them: text that runs later or splits a value
// differently changes what a word holds. An assignment in a subshell, a substitution, a pipeline, a
// condition, a loop, a branch, the right side of `&&` or `||` or the background is not one.
func (k *walker) constants(file *syntax.File) map[string]string {
	counts := map[string]int{}
	values := map[string]string{}
	changed := map[string]bool{}
	disabled := shellVariables.MatchString(unsetVariables.ReplaceAllString(k.src, ""))
	var path []syntax.Node
	var arithmetic span
	syntax.Walk(file, func(n syntax.Node) bool {
		if n == nil {
			path = path[:len(path)-1]
			return true
		}
		defer func() { path = append(path, n) }()
		switch x := n.(type) {
		case *syntax.FuncDecl:
			disabled = true
		case *syntax.DeclClause:
			disabled = disabled || x.Variant.Value != "export"
		case *syntax.ForClause:
			if loop, ok := x.Loop.(*syntax.WordIter); ok && loop.Name != nil {
				changed[loop.Name.Value] = true
			}
		case *syntax.ArithmExp, *syntax.ArithmCmd, *syntax.LetClause:
			if arithmetic.opens(n) {
				for _, name := range identifier.FindAllString(k.slice(n), -1) {
					changed[name] = true
				}
			}
		case *syntax.Assign:
			if x.Name == nil {
				break
			}
			name := x.Name.Value
			counts[name]++
			if !straightLine(path) {
				changed[name] = true
			}
			value := ""
			if x.Value != nil {
				value = k.staticWords([]*syntax.Word{x.Value})[0]
			}
			if x.Append || x.Array != nil || x.Index != nil || x.Naked || x.Value == nil || hasDyn(value) {
				changed[name] = true
			}
			values[name] = value
		case *syntax.CallExpr:
			if len(x.Args) == 0 {
				break
			}
			words := k.staticWords(x.Args)
			switch baseName(words[0]) {
			case "eval", "source", ".", "declare", "typeset", "local", "readonly", "trap":
				disabled = true
			case "read", "mapfile", "readarray", "getopts", "printf", "unset", "let", "export":
				for _, w := range words[1:] {
					changed[strings.TrimLeft(w, "-")] = true
					disabled = disabled || (hasDyn(w) && baseName(words[0]) != "printf")
				}
				if baseName(words[0]) == "printf" && len(words) > 2 && words[1] == "-v" && hasDyn(words[2]) {
					disabled = true
				}
			}
			if hasDyn(words[0]) {
				disabled = true
			}
		}
		return !disabled
	})
	out := map[string]string{}
	if disabled {
		return out
	}
	for name, count := range counts {
		if count == 1 && !changed[name] && !hasDyn(values[name]) {
			out[name] = values[name]
		}
	}
	return out
}

// straightLine is true when the nodes above an assignment run it in the shell the program runs in, once
// and unconditionally: not in a subshell, a substitution, a pipeline, a condition, a loop, a branch, the
// right side of `&&` or `||`, a coprocess or the background.
func straightLine(path []syntax.Node) bool {
	for index, n := range path {
		switch x := n.(type) {
		case *syntax.Subshell, *syntax.CmdSubst, *syntax.ProcSubst, *syntax.IfClause, *syntax.WhileClause,
			*syntax.ForClause, *syntax.CaseClause, *syntax.CoprocClause, *syntax.TestClause:
			return false
		case *syntax.Stmt:
			if x.Background || x.Coprocess {
				return false
			}
		case *syntax.BinaryCmd:
			if x.Op != syntax.AndStmt && x.Op != syntax.OrStmt {
				return false
			}
			if index+1 < len(path) && path[index+1] == syntax.Node(x.Y) {
				return false
			}
		}
	}
	return true
}

// knownValue is what a plain `$name` or `${name}` holds when the program has set it once to a plain
// word that the command runs before this point.
func (k *walker) knownValue(p *syntax.ParamExp) (string, bool) {
	if !k.root || p.Param == nil || p.Excl || p.Length || p.Width || p.Index != nil || p.Slice != nil || p.Repl != nil ||
		p.Names != 0 || p.Exp != nil {
		return "", false
	}
	value, ok := k.a.known[p.Param.Value]
	if !ok || value == "" || strings.ContainsAny(value, " \t\n*?[{~\\'\"$`") {
		return "", false
	}
	return value, true
}

// setKnown notes the variables an assignment made now holds a known value.
func (k *walker) setKnown(name string) {
	if value, ok := k.a.constVars[name]; ok && k.root {
		k.a.known[name] = value
	}
}
