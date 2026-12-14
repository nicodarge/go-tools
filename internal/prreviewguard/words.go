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
// rune indexes the source text of the expansion in analysis.dyn: the table runs through the private-use
// area of the basic plane and then through the two private-use planes. Text that holds a private-use
// rune of its own, in the command or assembled from decoded `$'...'` words, is refused (noMarkers), so
// it is never taken for one of these.
const (
	dynBase   = 0xE000
	dynMax    = 0xF8FF
	planeA    = 0xF0000
	planeAMax = 0xFFFFD
	planeB    = 0x100000
	planeBMax = 0x10FFFD
	dynBMP    = dynMax - dynBase + 1
	dynPlane  = planeAMax - planeA + 1
	dynLimit  = dynBMP + 2*dynPlane
)

var braceExpansion = regexp.MustCompile(`\{[^{}]*(?:,|\.\.)[^{}]*\}`)

func isDynRune(r rune) bool {
	return (r >= dynBase && r <= dynMax) || (r >= planeA && r <= planeAMax) || (r >= planeB && r <= planeBMax)
}

func dynRune(index int) rune {
	switch {
	case index < dynBMP:
		return rune((dynBase + index) & 0x1fffff)
	case index < dynBMP+dynPlane:
		return rune((planeA + index - dynBMP) & 0x1fffff)
	}
	return rune((planeB + index - dynBMP - dynPlane) & 0x1fffff)
}

func dynIndex(r rune) int {
	switch {
	case r <= dynMax:
		return int(r - dynBase)
	case r <= planeAMax:
		return int(r-planeA) + dynBMP
	}
	return int(r-planeB) + dynBMP + dynPlane
}

// noMarkers gives up on text that holds a private-use rune, which would read as the marker of a word.
func noMarkers(text string) {
	if hasDyn(text) {
		giveUp("the text holds a private-use character, which the guard uses to mark a word built at run time")
	}
}

func hasDyn(s string) bool { return strings.IndexFunc(s, isDynRune) >= 0 }

func (a *analysis) addDyn(raw string) string {
	index := len(a.dyn)
	if index >= dynLimit {
		giveUp("more than %d words built at run time", dynLimit)
	}
	a.dyn = append(a.dyn, raw)
	return string(dynRune(index))
}

// spreadsAtEmpty is true for an expansion that becomes one word per element even inside double quotes
// (`"$@"`, `"${arr[@]}"`, `"${@:2}"`, `"${!arr[@]}"`, `"${!prefix@}"`), so none when there is no element.
// `"$*"` and `"${arr[*]}"` stay one word.
func spreadsAtEmpty(p *syntax.ParamExp) bool {
	if p.Length {
		return false
	}
	if p.Names == syntax.NamesPrefixWords || (p.Param != nil && p.Param.Value == "@") {
		return true
	}
	index, ok := p.Index.(*syntax.Word)
	if !ok || len(index.Parts) != 1 {
		return false
	}
	lit, ok := index.Parts[0].(*syntax.Lit)
	return ok && lit.Value == "@"
}

// addVanishing is addDyn for a parameter or a command substitution; one outside quotes expands to
// no word at all when it is empty, and so does `"$@"` with no argument, which moves the next word up
// (see mayVanish).
func (a *analysis) addVanishing(raw string, quoted bool) string {
	marker := a.addDyn(raw)
	if !quoted {
		if a.vanishing == nil {
			a.vanishing = map[rune]bool{}
		}
		for _, r := range marker {
			a.vanishing[r] = true
		}
	}
	return marker
}

// hasGlob is true for a word with a glob marked in it: it may be several words, which moves the words
// after it, and the first of them, up to the place of the value of the option before it.
func (a *analysis) hasGlob(word string) bool {
	return strings.IndexFunc(word, func(r rune) bool { return a.globRunes[r] }) >= 0
}

// mayVanish is true for a word made only of expansions outside quotes: it is no word when they are all
// empty, so the word after it takes its place, as the value of an option before it. With nullglob, a word
// with a glob in it is no word either when nothing matches.
func (a *analysis) mayVanish(word string) bool {
	if word == "" {
		return false
	}
	if a.nullglob && a.hasGlob(word) {
		return true
	}
	for _, r := range word {
		if !a.vanishing[r] {
			return false
		}
	}
	return true
}

// addANSI is addDyn for a `$'...'` word with an escape in it; value writes back its decoded body.
func (a *analysis) addANSI(raw, body string) string {
	index := len(a.dyn)
	word := a.addDyn(raw)
	full := ansiFull(body)
	text := untilNUL(full)
	if a.ansi == nil {
		a.ansi = map[int]string{}
	}
	a.ansi[index] = text
	if len(text) != len(full) {
		if flat := flatHint(full); pushHint(flat) || mentionsOpening(flat) {
			if a.ansiCut == nil {
				a.ansiCut = map[int]bool{}
			}
			a.ansiCut[index] = true
		}
	}
	return word
}

// raw is s with every run-time expansion written back as its source text.
func (a *analysis) raw(s string) string {
	return a.written(s, false)
}

// value is raw with each `$'...'` decoded, for a word the shell runs as a script.
func (a *analysis) value(s string) string {
	return a.written(s, true)
}

// opaque is value with every expansion the walk of the syntax tree reaches itself (a command
// substitution, a parameter, an arithmetic expansion) written as a `0`, so that what is left is the text
// only a re-reading can see: a quoted `$(...)`, or one a variable holds.
func (a *analysis) opaque(s string) string {
	if !hasDyn(s) {
		return s
	}
	var sb strings.Builder
	for _, r := range s {
		if !isDynRune(r) {
			sb.WriteRune(r)
			continue
		}
		if text, ok := a.ansi[dynIndex(r)]; ok {
			if a.ansiCut[dynIndex(r)] {
				giveUp("a $'...' cut short by a NUL, next to a push or a pull request, which a shell may read otherwise")
			}
			sb.WriteString(text)
		} else {
			sb.WriteByte('0')
		}
	}
	out := sb.String()
	noMarkers(out)
	return out
}

func (a *analysis) written(s string, decoded bool) string {
	if !hasDyn(s) {
		return s
	}
	var sb strings.Builder
	for _, r := range s {
		if !isDynRune(r) {
			sb.WriteRune(r)
			continue
		}
		index := dynIndex(r)
		if text, ok := a.ansi[index]; ok && decoded {
			if a.ansiCut[index] {
				giveUp("a $'...' cut short by a NUL, next to a push or a pull request, which a shell may read otherwise")
			}
			sb.WriteString(text)
		} else if index < len(a.dyn) {
			sb.WriteString(a.dyn[index])
		} else {
			sb.WriteString("$?")
		}
	}
	out := sb.String()
	noMarkers(out)
	return out
}

// unansi is word with each `$'...'` whose text is known decoded, the other parts built at run time kept:
// what a name or an assignment spelled with escapes says.
func (a *analysis) unansi(word string) string {
	if !hasDyn(word) {
		return word
	}
	var sb strings.Builder
	for _, r := range word {
		if isDynRune(r) {
			if text, ok := a.ansi[dynIndex(r)]; ok {
				if a.ansiCut[dynIndex(r)] {
					giveUp("a $'...' cut short by a NUL, next to a push or a pull request, which a shell may read otherwise")
				}
				noMarkers(text)
				sb.WriteString(text)
				continue
			}
		}
		sb.WriteRune(r)
	}
	return sb.String()
}

func untilNUL(text string) string {
	if nul := strings.IndexByte(text, 0); nul >= 0 {
		return text[:nul]
	}
	return text
}

// ansiFull is the text bash 5.3 makes of the body of a `$'...'` word, with what follows a NUL kept.
func ansiFull(body string) string {
	return ansiDecode(body, false)
}

// printfFormat is the text the escapes of a `printf` format make: those of a `$'...'` word, except that
// `\c` is two plain characters and `\x` takes no braces.
func printfFormat(body string) string {
	return ansiDecode(body, true)
}

func ansiDecode(body string, format bool) string {
	var sb strings.Builder
	digits := func(from, most int, base int) (value, count int) {
		for count < most && from+count < len(body) {
			digit := strings.IndexByte("0123456789abcdef0123456789ABCDEF", body[from+count])
			if digit < 0 || digit%16 >= base {
				break
			}
			value = value*base + digit%16
			count++
		}
		return value, count
	}
	for index := 0; index < len(body); index++ {
		if body[index] != '\\' || index+1 >= len(body) {
			sb.WriteByte(body[index])
			continue
		}
		index++
		switch escape := body[index]; escape {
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
		case '\\', '\'', '"', '?':
			sb.WriteByte(escape)
		case '0', '1', '2', '3', '4', '5', '6', '7':
			value, count := digits(index, 3, 8)
			sb.WriteByte(byte(value & 0xff))
			index += count - 1
		case 'x':
			from, most := index+1, 2
			braced := !format && from < len(body) && body[from] == '{'
			if braced {
				from, most = from+1, len(body)
			}
			value, count := digits(from, most, 16)
			switch {
			case braced:
				index = from + count - 1
				if from+count < len(body) && body[from+count] == '}' {
					index++
				}
				sb.WriteByte(byte(value & 0xff))
			case count > 0:
				sb.WriteByte(byte(value & 0xff))
				index += count
			default:
				sb.WriteString(`\x`)
			}
		case 'u', 'U':
			most := 4
			if escape == 'U' {
				most = 8
			}
			if value, count := digits(index+1, most, 16); count > 0 {
				sb.WriteRune(rune(value & 0x7fffffff))
				index += count
			} else {
				sb.WriteByte('\\')
				sb.WriteByte(escape)
			}
		case 'c':
			if format || index+1 >= len(body) {
				sb.WriteString(`\c`)
				break
			}
			index++
			switch operand := body[index]; operand {
			case '?':
				sb.WriteByte(0x7f)
			case '\\':
				sb.WriteByte(0x1c)
				if index+1 < len(body) && body[index+1] == '\\' {
					index++
				}
			default:
				sb.WriteByte(operand & 0x1f)
			}
		default:
			sb.WriteByte('\\')
			sb.WriteByte(escape)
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

// braceWord reads a word that holds a brace expansion, which the shell makes into several words: the
// unquoted text of the word, with each part that is not a literal (a quote, an expansion, a
// substitution) taken as one character, is tested for one, since a quote or an expansion inside an
// alternative splits the word into parts and no literal holds the braces. The text before the braces
// stays as it is when keepPrefix is set, and the rest of the word is one part built at run time, kept
// in braced.
func (k *walker) braceWord(w *syntax.Word, keepPrefix bool) (string, bool) {
	var text strings.Builder
	starts := make([]int, len(w.Parts))
	for index, part := range w.Parts {
		starts[index] = text.Len()
		if lit, ok := part.(*syntax.Lit); ok {
			text.WriteString(lit.Value)
		} else {
			text.WriteByte('x')
		}
	}
	flat := text.String()
	found := braceExpansion.FindStringIndex(flat)
	if found == nil {
		return "", false
	}
	// a match is the innermost brace pair; the expansion starts at the first unescaped brace before it
	for position := 0; position < found[0]; position++ {
		if flat[position] == '\\' {
			position++
		} else if flat[position] == '{' {
			found[0] = position
			break
		}
	}
	var sb strings.Builder
	start := int(w.Pos().Offset())
	opens := len(w.Parts)
	for index, part := range w.Parts {
		if lit, ok := part.(*syntax.Lit); ok && found[0] < starts[index]+len(lit.Value) {
			opens = index
			if keepPrefix {
				offset := found[0] - starts[index]
				k.writeParts(&sb, w.Parts[:index], false)
				sb.WriteString(unescapeBare(lit.Value[:offset]))
				start = int(lit.Pos().Offset()) + offset
			}
			break
		}
	}
	raw := "$?"
	if end := int(w.End().Offset()); start >= 0 && start <= end && end <= len(k.src) {
		raw = k.src[start:end]
	}
	marker := k.a.addDyn(raw)
	k.a.register(&k.a.braced, marker)
	sb.WriteString(marker)
	if keepPrefix && expandsAtRunTime(w.Parts[min(opens, len(w.Parts)):]) {
		// the braced marker stands for several words, so the slash rule treats the text after it as
		// unreadable; a part built at run time inside or after the braces must keep it open
		sb.WriteString(k.a.addDyn(raw))
	}
	return sb.String(), true
}

// register notes each rune of a marker in the set of markers that stand for several words.
func (a *analysis) register(set *map[rune]bool, marker string) {
	if *set == nil {
		*set = map[rune]bool{}
	}
	for _, r := range marker {
		(*set)[r] = true
	}
}

// expandsAtRunTime is true when a part is an expansion or a substitution outside quotes, or a quoted
// expansion that spreads into several words or none.
func expandsAtRunTime(parts []syntax.WordPart) bool {
	for _, part := range parts {
		switch p := part.(type) {
		case *syntax.ParamExp, *syntax.CmdSubst, *syntax.ArithmExp, *syntax.ProcSubst:
			return true
		case *syntax.DblQuoted:
			for _, inner := range p.Parts {
				if exp, ok := inner.(*syntax.ParamExp); ok && spreadsAtEmpty(exp) {
					return true
				}
			}
		}
	}
	return false
}

func (k *walker) word(w *syntax.Word) string {
	if w == nil {
		return ""
	}
	if text, ok := k.braceWord(w, true); ok {
		return text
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
				sb.WriteString(k.a.addANSI(k.slice(p), p.Value))
			} else {
				sb.WriteString(p.Value)
			}
		case *syntax.DblQuoted:
			k.writeParts(sb, p.Parts, true)
		case *syntax.ParamExp:
			k.paramAssigns(p)
			if value, ok := k.knownValue(p); ok {
				sb.WriteString(value)
			} else {
				sb.WriteString(k.a.addVanishing(k.slice(part), quoted && !spreadsAtEmpty(p)))
			}
		case *syntax.CmdSubst:
			sb.WriteString(k.a.addVanishing(k.slice(part), quoted))
		default:
			sb.WriteString(k.a.addDyn(k.slice(part)))
		}
	}
}

// globbed reports an unquoted `*`, `?` or `[`, or an extended pattern (`!(x)`, `@(x|y)`), in the word: the file names it expands to are unknown.
// A lone `[` is the test command, not a bracket expression.
func globbed(w *syntax.Word) bool {
	if len(w.Parts) == 1 {
		if lit, ok := w.Parts[0].(*syntax.Lit); ok && lit.Value == "[" {
			return false
		}
	}
	for _, part := range w.Parts {
		switch p := part.(type) {
		case *syntax.Lit:
			if strings.ContainsAny(p.Value, "*?[") {
				return true
			}
		case *syntax.ExtGlob:
			return true
		}
	}
	return false
}

// heredocText is the text a here-document hands to its command: literal when the delimiter is quoted.
func (k *walker) heredocText(r *syntax.Redirect) string {
	if r.Hdoc == nil {
		return ""
	}
	parts := r.Hdoc.Parts
	if r.Op == syntax.DashHdoc {
		parts = withoutLeadingTabs(parts)
	}
	var sb strings.Builder
	if delimiterQuoted(r.Word) {
		for _, part := range parts {
			if lit, ok := part.(*syntax.Lit); ok {
				sb.WriteString(lit.Value)
			} else {
				sb.WriteString(k.a.addDyn(k.slice(part)))
			}
		}
		return sb.String()
	}
	k.writeParts(&sb, parts, true)
	return sb.String()
}

// withoutLeadingTabs are the parts of a `<<-` here-document body with the tabs at the start of each line
// removed, as the shell removes them. The parser keeps the tabs in its literals. Where the delimiter is
// quoted a line is a physical line, and the backslash and newline ending one stay in the text; where it is
// not, the parser has already dropped a backslash and newline, so the next physical line continues the
// logical one and keeps its tabs.
func withoutLeadingTabs(parts []syntax.WordPart) []syntax.WordPart {
	out := make([]syntax.WordPart, len(parts))
	atLineStart := true
	for i, part := range parts {
		lit, ok := part.(*syntax.Lit)
		if !ok {
			out[i] = part
			atLineStart = false
			continue
		}
		var sb strings.Builder
		for j, line := range strings.SplitAfter(lit.Value, "\n") {
			if j > 0 || atLineStart {
				line = strings.TrimLeft(line, "\t")
			}
			sb.WriteString(line)
		}
		stripped := *lit
		stripped.Value = sb.String()
		out[i] = &stripped
		atLineStart = strings.HasSuffix(lit.Value, "\n")
	}
	return out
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
