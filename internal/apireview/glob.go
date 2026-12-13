package apireview

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"
)

// fileGlob selects files by a glob. A pattern with no slash is matched against the file name at any
// depth; one with a slash is matched against the path below the searched directory.
type fileGlob struct {
	re     *regexp.Regexp
	byName bool
}

// newFileGlob compiles pattern; an empty pattern selects everything and returns nil.
func newFileGlob(pattern string) (*fileGlob, error) {
	pattern = strings.TrimPrefix(pattern, "./")
	if pattern == "" {
		return nil, nil
	}
	re, err := compileGlob(pattern)
	if err != nil {
		return nil, err
	}
	return &fileGlob{re: re, byName: !strings.Contains(pattern, "/")}, nil
}

// matches reports whether the file at sub, a slash-separated path below the searched directory, is
// selected. A nil glob selects every file.
func (g *fileGlob) matches(sub string) bool {
	if g == nil {
		return true
	}
	if g.byName {
		sub = path.Base(sub)
	}
	return g.re.MatchString(sub)
}

// compileGlob translates a glob into an anchored regular expression: `*` and `?` stay within a path
// element, `**` crosses elements (`**/` also matches no element at all), `[abc]`, `[a-z]` and
// `[!abc]` are character classes, `{a,b}` is an alternation and a backslash escapes the next
// character.
func compileGlob(pattern string) (*regexp.Regexp, error) {
	runes := []rune(pattern)
	var b strings.Builder
	b.WriteString("^")
	braces := 0
	for i := 0; i < len(runes); i++ {
		switch r := runes[i]; r {
		case '*':
			if i+1 < len(runes) && runes[i+1] == '*' {
				for i+1 < len(runes) && runes[i+1] == '*' {
					i++
				}
				if i+1 < len(runes) && runes[i+1] == '/' {
					i++
					b.WriteString("(?:.*/)?")
				} else {
					b.WriteString(".*")
				}
			} else {
				b.WriteString("[^/]*")
			}
		case '?':
			b.WriteString("[^/]")
		case '[':
			class, next, ok := globClass(runes, i)
			if !ok {
				b.WriteString(`\[`)
				continue
			}
			b.WriteString(class)
			i = next
		case '{':
			braces++
			b.WriteString("(?:")
		case '}':
			if braces == 0 {
				b.WriteString(`\}`)
				continue
			}
			braces--
			b.WriteString(")")
		case ',':
			if braces == 0 {
				b.WriteString(",")
				continue
			}
			b.WriteString("|")
		case '\\':
			if i+1 < len(runes) {
				i++
				b.WriteString(regexp.QuoteMeta(string(runes[i])))
			} else {
				b.WriteString(`\\`)
			}
		default:
			b.WriteString(regexp.QuoteMeta(string(r)))
		}
	}
	if braces != 0 {
		return nil, errors.New("invalid glob: unclosed {")
	}
	b.WriteString("$")
	re, err := regexp.Compile(b.String())
	if err != nil {
		return nil, fmt.Errorf("invalid glob: %w", err)
	}
	return re, nil
}

// globClass translates the character class that opens at runes[start]. It returns the regular
// expression, the index of the closing bracket and false when the class is never closed.
func globClass(runes []rune, start int) (string, int, bool) {
	i := start + 1
	negated := false
	if i < len(runes) && (runes[i] == '!' || runes[i] == '^') {
		negated = true
		i++
	}
	var body strings.Builder
	first := i
	for ; i < len(runes); i++ {
		r := runes[i]
		if r == ']' && i > first {
			if body.Len() == 0 {
				return "", 0, false
			}
			if negated {
				return "[^/" + body.String() + "]", i, true
			}
			return "[" + body.String() + "]", i, true
		}
		if r == '\\' || r == '[' || r == ']' || r == '^' {
			body.WriteByte('\\')
		}
		body.WriteRune(r)
	}
	return "", 0, false
}
