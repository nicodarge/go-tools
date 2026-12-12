package prreviewguard

import (
	"regexp"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

const (
	// maxNameScripts and maxNameDepth bound the strings opensCounters parses: each literal string of the
	// program that holds the word of a builtin which takes names is a program of its own. A bound that is
	// reached opens the counters.
	maxNameScripts = 256
	maxNameDepth   = 4
)

var (
	nameBuiltins = setOf("unset", "declare", "typeset", "local", "export", "readonly", "read", "mapfile", "readarray", "getopts")
	namerefOpt   = regexp.MustCompile(`^-[A-Za-z]*n`)
	compgenVOpt  = regexp.MustCompile(`^-[A-Za-z]*V`)

	// nameWords are the words that make a string worth parsing; looseNames is what a string that does not
	// parse is searched for: a builtin that takes names, then anything up to the end of the line or a
	// `;`, then a `$`, a backquote or a glob.
	quoteRemover = strings.NewReplacer(`\`, "", `'`, "", `"`, "", "$", "")
	nameWords    = regexp.MustCompile(`\b(?:unset|declare|typeset|local|export|readonly|read|mapfile|readarray|getopts|compgen|printf|eval|alias|BASH_ALIASES)\b`)
	looseNames   = regexp.MustCompile(`\b(?:unset|declare|typeset|local|export|readonly|read|mapfile|readarray|getopts|compgen|printf|eval)\b[^\n;]*(?:[$\x60*?\[]|[@+!]\()|\b(?:alias|BASH_ALIASES)\b`)
)

// opensCounters reports a call, in the program or in a literal string of it that parses as a program (a
// quoted word, a here-document, a here-string, the string of an `eval`), that gives a builtin which takes
// the name of a variable a name built at run time or a glob (`unset ${n}ENO`, `read -r LINEN?`, `read -r
// LINE@(N|X)O`): the variable it sets may be a counter, which then holds any text. The words of a call
// are read as the parser splits them, so a redirection (`&>f`, `{fd}<<<x`, `< <(:)`), a quoted separator
// or an option value between the builtin and its name hides nothing. A NAME=value word counts by its
// name, and an `eval` given a word built at run time runs one. A string with such a builtin in it that
// does not parse is searched as text, up to the end of its line or a `;`.
func (a *analysis) opensCounters(file *syntax.File, src string) bool {
	scripts := 0
	var scan func(file *syntax.File, src string, depth int) bool
	var text func(text string, depth int) bool
	text = func(body string, depth int) bool {
		plain := quoteRemover.Replace(body)
		if !nameWords.MatchString(body) && !nameWords.MatchString(plain) {
			return false
		}
		if depth >= maxNameDepth || scripts >= maxNameScripts {
			return true
		}
		scripts++
		inner, err := parseShell(body, a.deadline)
		if err != nil {
			return looseNames.MatchString(body) || looseNames.MatchString(plain)
		}
		return scan(inner, body, depth+1)
	}
	scan = func(file *syntax.File, src string, depth int) bool {
		open := false
		syntax.Walk(file, func(node syntax.Node) bool {
			if open {
				return false
			}
			var body string
			switch node := node.(type) {
			case *syntax.DeclClause:
				open = declOpensCounters(node)
			case *syntax.CallExpr:
				var strs []string
				open, strs = callOpensCounters(node)
				for _, str := range strs {
					open = open || text(str, depth)
				}
				// a word of several parts is one string (`'un'"set ..."`), whose parts no node reads whole
				for _, arg := range node.Args {
					if joined, literal := literalWord(arg); !open && literal && len(arg.Parts) > 1 {
						open = text(joined, depth)
					}
				}
			case *syntax.SglQuoted:
				if node.Dollar {
					open = text(ansiFull(node.Value), depth)
				} else {
					open = text(node.Value, depth)
				}
			case *syntax.DblQuoted:
				body = wordText(&syntax.Word{Parts: []syntax.WordPart{node}}, src)
				open = text(body, depth)
			case *syntax.Redirect:
				if node.Hdoc != nil {
					open = text(wordText(node.Hdoc, src), depth)
				}
			}
			return !open
		})
		return open
	}
	return scan(file, src, 0)
}

// wordText is the text a word stands for as far as it is spelled out: literal text and quoted text with
// the escapes the shell removes, and the source of each part that is built at run time.
func wordText(word *syntax.Word, src string) string {
	var sb strings.Builder
	var add func(parts []syntax.WordPart, quoted bool)
	add = func(parts []syntax.WordPart, quoted bool) {
		for _, part := range parts {
			switch part := part.(type) {
			case *syntax.Lit:
				if quoted {
					sb.WriteString(unescapeDouble(part.Value))
				} else {
					sb.WriteString(unescapeLit(part.Value))
				}
			case *syntax.SglQuoted:
				sb.WriteString(part.Value)
			case *syntax.DblQuoted:
				add(part.Parts, true)
			default:
				if start, end := int(part.Pos().Offset()), int(part.End().Offset()); start >= 0 && start <= end && end <= len(src) {
					sb.WriteString(src[start:end])
				}
			}
		}
	}
	add(word.Parts, false)
	return sb.String()
}

// unescapeDouble removes the backslashes a double-quoted string drops: before `$`, a backquote, `"`, a
// backslash and a newline.
func unescapeDouble(text string) string {
	if !strings.Contains(text, `\`) {
		return text
	}
	var sb strings.Builder
	for index := 0; index < len(text); index++ {
		if text[index] == '\\' && index+1 < len(text) && strings.IndexByte("$`\"\\\n", text[index+1]) >= 0 {
			index++
		}
		sb.WriteByte(text[index])
	}
	return sb.String()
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
			if !literal || (option != "--" && !bareOption.MatchString(option)) {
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
		for position := 0; position < len(rest); position++ {
			option, literal := literalWord(rest[position])
			switch {
			case literal && option == "-v":
				position++
				if position < len(rest) && dynamicWord(rest[position], true) {
					return true, nil
				}
			case !literal && startsWithLit(rest[position], "-v"):
				if dynamicWord(rest[position], true) {
					return true, nil
				}
			case literal && strings.HasPrefix(option, "-") && option != "--":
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
	return false, nil
}

// literalWord is the text of a word made only of literal text and quoted literal text, with the
// backslashes of the unquoted parts removed, and in double quotes those before `$`, a backquote, `"`, a
// backslash and a newline.
func literalWord(word *syntax.Word) (string, bool) {
	var sb strings.Builder
	for _, part := range word.Parts {
		switch part := part.(type) {
		case *syntax.Lit:
			sb.WriteString(unescapeLit(part.Value))
		case *syntax.SglQuoted:
			if part.Dollar {
				sb.WriteString(ansiFull(part.Value))
			} else {
				sb.WriteString(part.Value)
			}
		case *syntax.DblQuoted:
			for _, inner := range part.Parts {
				lit, ok := inner.(*syntax.Lit)
				if !ok {
					return "", false
				}
				sb.WriteString(unescapeDouble(lit.Value))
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
