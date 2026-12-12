package prreviewguard

import (
	"regexp"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

const (
	// maxNameScripts and maxNameDepth bound the strings opensCounters parses: the string of each `-c`
	// and each `eval` is a program of its own.
	maxNameScripts = 256
	maxNameDepth   = 4
)

var (
	nameBuiltins = setOf("unset", "declare", "typeset", "local", "export", "readonly", "read", "mapfile", "readarray", "getopts")
	namerefOpt   = regexp.MustCompile(`^-[A-Za-z]*n`)
	compgenVOpt  = regexp.MustCompile(`^-[A-Za-z]*V`)
	commandCOpt  = regexp.MustCompile(`^-[A-Za-z]*c$`)
)

// opensCounters reports a call, in the program or in the string of a `-c` or an `eval` that is spelled out,
// that gives a builtin which takes the name of a variable a name built at run time or a glob (`unset
// ${n}ENO`, `read -r LINEN?`, `read -r LINE@(N|X)O`): the variable it sets may be a counter, which then
// holds any text. The words of a call are read as the parser splits them, so a redirection (`&>f`,
// `{fd}<<<x`, `< <(:)`), a quoted separator or an option value between the builtin and its name hides
// nothing. A NAME=value word counts by its name, and an `eval` given a word built at run time runs one.
func (a *analysis) opensCounters(file *syntax.File) bool {
	scripts := 0
	var scan func(file *syntax.File, depth int) bool
	scan = func(file *syntax.File, depth int) bool {
		open := false
		syntax.Walk(file, func(node syntax.Node) bool {
			if open {
				return false
			}
			if decl, ok := node.(*syntax.DeclClause); ok && declOpensCounters(decl) {
				open = true
				return false
			}
			call, ok := node.(*syntax.CallExpr)
			if !ok {
				return true
			}
			opens, strs := callOpensCounters(call)
			if opens {
				open = true
				return false
			}
			for _, text := range strs {
				if depth >= maxNameDepth || scripts >= maxNameScripts {
					continue
				}
				scripts++
				if inner, err := parseShell(text, a.deadline); err == nil && scan(inner, depth+1) {
					open = true
					return false
				}
			}
			return true
		})
		return open
	}
	return scan(file, 0)
}

// declOpensCounters reads `export`, `declare`, `typeset`, `local` and `readonly`, which the parser reads as
// a clause of assignments: a word that is not an assignment of a literal name is an option or a name.
func declOpensCounters(decl *syntax.DeclClause) bool {
	for _, arg := range decl.Args {
		if arg.Name != nil || arg.Value == nil {
			continue
		}
		if option, literal := literalWord(arg.Value); literal && namerefOpt.MatchString(option) && decl.Variant.Value != "export" && decl.Variant.Value != "readonly" {
			return true
		}
		if dynamicWord(arg.Value, true) {
			return true
		}
	}
	return false
}

// callOpensCounters reads one call: whether it opens the counters, and the strings it runs as programs.
func callOpensCounters(call *syntax.CallExpr) (bool, []string) {
	args := call.Args
	index := 0
	for index < len(args) {
		word, literal := literalWord(args[index])
		if !literal || (word != "builtin" && word != "command") {
			break
		}
		index++
		for index < len(args) {
			option, literal := literalWord(args[index])
			if !literal || (option != "--" && !commandOption.MatchString(option)) {
				break
			}
			if strings.ContainsAny(option, "vV") {
				return false, nil
			}
			index++
		}
	}
	if index >= len(args) {
		return false, nil
	}
	name, literal := literalWord(args[index])
	rest := args[index+1:]
	if !literal {
		return false, nil
	}
	switch {
	case nameBuiltins[name]:
		for _, word := range rest {
			if option, literal := literalWord(word); literal && namerefOpt.MatchString(option) && (name == "declare" || name == "typeset" || name == "local") {
				return true, nil
			}
		}
		for _, word := range rest {
			if dynamicWord(word, true) {
				return true, nil
			}
		}
		return false, nil
	case name == "compgen":
		named := false
		for _, word := range rest {
			if option, literal := literalWord(word); literal && compgenVOpt.MatchString(option) {
				named = true
			}
		}
		if named {
			for _, word := range rest {
				if dynamicWord(word, false) {
					return true, nil
				}
			}
		}
		return false, nil
	case name == "printf":
		for position, word := range rest {
			option, literal := literalWord(word)
			switch {
			case literal && option == "-v":
				return position+1 < len(rest) && dynamicWord(rest[position+1], true), nil
			case !literal && startsWithLit(word, "-v"):
				return dynamicWord(word, true), nil
			case literal && strings.HasPrefix(option, "-"):
			default:
				return false, nil
			}
		}
		return false, nil
	case name == "eval":
		var texts []string
		for _, word := range rest {
			if dynamicWord(word, false) {
				return true, nil
			}
			text, _ := literalWord(word)
			texts = append(texts, text)
		}
		return false, []string{strings.Join(texts, " ")}
	}
	var strs []string
	for position, word := range rest {
		if option, literal := literalWord(word); literal && commandCOpt.MatchString(option) && position+1 < len(rest) {
			if text, literal := literalWord(rest[position+1]); literal {
				strs = append(strs, text)
			}
		}
	}
	return false, strs
}

// literalWord is the text of a word made only of literal text and quoted literal text, with the
// backslashes of the unquoted parts removed.
func literalWord(word *syntax.Word) (string, bool) {
	var sb strings.Builder
	for _, part := range word.Parts {
		switch part := part.(type) {
		case *syntax.Lit:
			sb.WriteString(unescapeLit(part.Value))
		case *syntax.SglQuoted:
			if part.Dollar {
				return "", false
			}
			sb.WriteString(part.Value)
		case *syntax.DblQuoted:
			for _, inner := range part.Parts {
				lit, ok := inner.(*syntax.Lit)
				if !ok {
					return "", false
				}
				sb.WriteString(unescapeLit(lit.Value))
			}
		default:
			return "", false
		}
	}
	return sb.String(), true
}

func unescapeLit(text string) string {
	if !strings.Contains(text, `\`) {
		return text
	}
	var sb strings.Builder
	for index := 0; index < len(text); index++ {
		if text[index] == '\\' && index+1 < len(text) {
			index++
		}
		sb.WriteByte(text[index])
	}
	return sb.String()
}

func startsWithLit(word *syntax.Word, prefix string) bool {
	if len(word.Parts) == 0 {
		return false
	}
	lit, ok := word.Parts[0].(*syntax.Lit)
	return ok && strings.HasPrefix(lit.Value, prefix)
}

// dynamicWord reports a word that holds an expansion, a command or process substitution, arithmetic, an
// extended glob or an unquoted glob character. With name set, a NAME=value word counts by what is
// before the `=`, as the name it sets.
func dynamicWord(word *syntax.Word, name bool) bool {
	parts := word.Parts
	if len(parts) > 0 {
		if quoted, ok := parts[0].(*syntax.DblQuoted); ok && name {
			parts = append(append([]syntax.WordPart{}, quoted.Parts...), parts[1:]...)
		}
	}
	for index, part := range parts {
		switch part := part.(type) {
		case *syntax.Lit:
			text := part.Value
			if name && index == 0 {
				if equals := strings.Index(text, "="); equals > 0 {
					text = text[:equals]
					return strings.ContainsAny(text, "*?[")
				}
			}
			if text == "[" && len(parts) == 1 {
				continue
			}
			if strings.ContainsAny(text, "*?[") {
				return true
			}
		case *syntax.SglQuoted:
		case *syntax.DblQuoted:
			for _, inner := range part.Parts {
				if _, ok := inner.(*syntax.Lit); !ok {
					return true
				}
			}
		default:
			return true
		}
	}
	return false
}
