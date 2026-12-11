package prreviewguard

import (
	"regexp"
	"strings"
	"unicode/utf8"

	"mvdan.cc/sh/v3/syntax"
)

// A word the shell builds at run time (a parameter, a command or arithmetic expansion, a process
// substitution, a brace expansion, an ANSI-C string with escapes) is one private-use rune in the
// string a word resolves to, so a plain string comparison never equals it and hasDyn finds it. The
// rune indexes the source text of the expansion in analysis.dyn.
const (
	dynBase = 0xE000
	dynMax  = 0xF8FF
)

var braceExpansion = regexp.MustCompile(`\{[^{}]*(?:,|\.\.)[^{}]*\}`)

func isDynRune(r rune) bool { return r >= dynBase && r <= dynMax }

func hasDyn(s string) bool { return strings.IndexFunc(s, isDynRune) >= 0 }

func (a *analysis) addDyn(raw string) string {
	index := len(a.dyn)
	if index > dynMax-dynBase {
		index = dynMax - dynBase
	} else {
		a.dyn = append(a.dyn, raw)
	}
	return string(rune(dynBase + index))
}

// raw is s with every run-time expansion written back as its source text.
func (a *analysis) raw(s string) string {
	if !hasDyn(s) {
		return s
	}
	var sb strings.Builder
	for _, r := range s {
		if !isDynRune(r) {
			sb.WriteRune(r)
			continue
		}
		if index := int(r - dynBase); index < len(a.dyn) {
			sb.WriteString(a.dyn[index])
		} else {
			sb.WriteString("$?")
		}
	}
	return sb.String()
}

func unescapeBare(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var sb strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
		}
		sb.WriteByte(s[i])
	}
	return sb.String()
}

func unescapeQuoted(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var sb strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			switch s[i+1] {
			case '$', '`', '"', '\\':
				i++
			case '\n':
				i++
				continue
			}
		}
		sb.WriteByte(s[i])
	}
	return sb.String()
}

func (k *walker) slice(n syntax.Node) string {
	start, end := int(n.Pos().Offset()), int(n.End().Offset())
	if start < 0 || end > len(k.src) || start > end {
		return "$?"
	}
	return k.src[start:end]
}

func (k *walker) word(w *syntax.Word) string {
	if w == nil {
		return ""
	}
	var sb strings.Builder
	k.writeParts(&sb, w.Parts, false)
	return sb.String()
}

func (k *walker) words(list []*syntax.Word) []string {
	out := make([]string, 0, len(list))
	for _, w := range list {
		out = append(out, k.word(w))
	}
	return out
}

func (k *walker) writeParts(sb *strings.Builder, parts []syntax.WordPart, quoted bool) {
	for _, part := range parts {
		switch p := part.(type) {
		case *syntax.Lit:
			switch {
			case quoted:
				sb.WriteString(unescapeQuoted(p.Value))
			case braceExpansion.MatchString(p.Value):
				sb.WriteString(k.a.addDyn(p.Value))
			default:
				sb.WriteString(unescapeBare(p.Value))
			}
		case *syntax.SglQuoted:
			if p.Dollar && strings.Contains(p.Value, `\`) {
				sb.WriteString(k.a.addDyn(k.slice(p)))
			} else {
				sb.WriteString(p.Value)
			}
		case *syntax.DblQuoted:
			k.writeParts(sb, p.Parts, true)
		case *syntax.ParamExp:
			if value, ok := k.knownValue(p); ok {
				sb.WriteString(value)
			} else {
				sb.WriteString(k.a.addDyn(k.slice(part)))
			}
		default:
			sb.WriteString(k.a.addDyn(k.slice(part)))
		}
	}
}

// globbed reports an unquoted `*`, `?` or `[` in the word: the file names it expands to are unknown.
// A lone `[` is the test command, not a bracket expression.
func globbed(w *syntax.Word) bool {
	if len(w.Parts) == 1 {
		if lit, ok := w.Parts[0].(*syntax.Lit); ok && lit.Value == "[" {
			return false
		}
	}
	for _, part := range w.Parts {
		if lit, ok := part.(*syntax.Lit); ok && strings.ContainsAny(lit.Value, "*?[") {
			return true
		}
	}
	return false
}

// heredocText is the text a here-document hands to its command: literal when the delimiter is quoted. A
// body the parser ends at the end of the command, not at a delimiter line, lacks the newline bash adds
// to it, and a trailing backslash joins that newline.
func (k *walker) heredocText(r *syntax.Redirect) string {
	if r.Hdoc == nil {
		return ""
	}
	var sb strings.Builder
	if delimiterQuoted(r.Word) {
		for _, part := range r.Hdoc.Parts {
			if lit, ok := part.(*syntax.Lit); ok {
				sb.WriteString(lit.Value)
			} else {
				sb.WriteString(k.a.addDyn(k.slice(part)))
			}
		}
	} else {
		k.writeParts(&sb, r.Hdoc.Parts, true)
	}
	if text := sb.String(); text != "" && !strings.HasSuffix(text, "\n") {
		return text + "\n"
	}
	return sb.String()
}

func delimiterQuoted(w *syntax.Word) bool {
	if w == nil {
		return false
	}
	for _, part := range w.Parts {
		switch p := part.(type) {
		case *syntax.SglQuoted, *syntax.DblQuoted:
			return true
		case *syntax.Lit:
			if strings.Contains(p.Value, `\`) {
				return true
			}
		}
	}
	return false
}

func lossyUTF8(raw []byte) string {
	if utf8.Valid(raw) {
		return string(raw)
	}
	return strings.ToValidUTF8(string(raw), "�")
}
