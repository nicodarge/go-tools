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

// constants are the variables the program sets once, to a plain word, and never changes any other way:
// what `"$B"` holds after `B=feat` is known, so a push of it is readable. A program with a function,
// an eval or a source gives up all of them.
func (k *walker) constants(file *syntax.File) map[string]string {
	counts := map[string]int{}
	values := map[string]string{}
	changed := map[string]bool{}
	disabled := false
	syntax.Walk(file, func(n syntax.Node) bool {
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
			for _, name := range identifier.FindAllString(k.slice(n), -1) {
				changed[name] = true
			}
		case *syntax.Assign:
			if x.Name == nil {
				break
			}
			name := x.Name.Value
			counts[name]++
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
			case "eval", "source", ".", "declare", "typeset", "local", "readonly":
				disabled = true
			case "read", "mapfile", "readarray", "getopts", "printf", "unset", "let", "export":
				for _, w := range words[1:] {
					changed[strings.TrimLeft(w, "-")] = true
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

// literalValues are the variables a program only ever sets to plain literal words (an assignment of
// one, or a `for` over literal words), with every value they take. A variable that anything else can
// set (a substitution or expansion, `read`, `printf -v`, arithmetic, `unset`, an array, `+=`, a
// `${v:=...}` default, a declaration, a redirection `{v}>`, an inherited value) is not in the map, and
// neither is anything when the program defines a function, evaluates text, runs a command word built
// at run time or sets IFS.
func (k *walker) literalValues(file *syntax.File) map[string][]string {
	values := map[string][]string{}
	invalid := map[string]bool{}
	disabled := false
	literal := func(w *syntax.Word) (string, bool) {
		if w == nil || globbed(w) {
			return "", false
		}
		value := k.staticWords([]*syntax.Word{w})[0]
		return value, !hasDyn(value) && !strings.ContainsAny(value, "*?[")
	}
	syntax.Walk(file, func(n syntax.Node) bool {
		switch x := n.(type) {
		case *syntax.FuncDecl:
			disabled = true
		case *syntax.DeclClause:
			disabled = disabled || x.Variant.Value != "export"
		case *syntax.Redirect:
			if x.N != nil && strings.HasPrefix(x.N.Value, "{") {
				invalid[strings.Trim(x.N.Value, "{}")] = true
			}
		case *syntax.ParamExp:
			if x.Param != nil && x.Exp != nil && (x.Exp.Op == syntax.AssignUnset || x.Exp.Op == syntax.AssignUnsetOrNull) {
				invalid[x.Param.Value] = true
			}
		case *syntax.ForClause:
			loop, ok := x.Loop.(*syntax.WordIter)
			if !ok || loop.Name == nil {
				break
			}
			name := loop.Name.Value
			if len(loop.Items) == 0 {
				invalid[name] = true
			}
			for _, item := range loop.Items {
				if value, ok := literal(item); ok {
					values[name] = append(values[name], value)
				} else {
					invalid[name] = true
				}
			}
		case *syntax.ArithmExp, *syntax.ArithmCmd, *syntax.LetClause:
			for _, name := range identifier.FindAllString(k.slice(n), -1) {
				invalid[name] = true
			}
		case *syntax.Assign:
			if x.Name == nil {
				break
			}
			name := x.Name.Value
			if name == "IFS" {
				disabled = true
			}
			value, ok := literal(x.Value)
			if x.Append || x.Array != nil || x.Index != nil || x.Naked || !ok {
				invalid[name] = true
				break
			}
			values[name] = append(values[name], value)
		case *syntax.CallExpr:
			if len(x.Args) == 0 {
				break
			}
			words := k.staticWords(x.Args)
			switch baseName(words[0]) {
			case "eval", "source", ".", "declare", "typeset", "local", "readonly":
				disabled = true
			case "read", "mapfile", "readarray", "getopts", "printf", "unset", "let", "export":
				for _, w := range words[1:] {
					invalid[strings.TrimLeft(w, "-")] = true
				}
			}
			disabled = disabled || hasDyn(words[0])
		}
		return !disabled
	})
	if disabled {
		return nil
	}
	for name := range invalid {
		delete(values, name)
	}
	return values
}

// setLive notes that the program has now set a variable of literalValues, so that a use after this
// point reads one of its values.
func (k *walker) setLive(name string) {
	if _, ok := k.a.literals[name]; ok && k.root {
		k.a.liveLiterals[name] = true
	}
}
