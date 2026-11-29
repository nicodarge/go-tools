package prprecheck

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
)

const maxBodyChanged = 50

var (
	htmlCommentRe = regexp.MustCompile(`(?s)<!--.*?-->`)
	fenceRe       = regexp.MustCompile("^\\s{0,3}(?:```|~~~)")
	headingRe     = regexp.MustCompile(`^\s{0,3}#{1,6}\s`)
	boldHeadingRe = regexp.MustCompile(`^\s{0,3}(?:\*\*|__)[^*_]+(?:\*\*|__)\s*:?\s*$`)
	changesRe     = regexp.MustCompile(`(?i)^\s{0,3}(?:#{1,6}\s*)?(?:\*\*|__)?\s*` +
		`(?:changes|changes made|changes in this pr|file changes|what|what changed|what's changed|` +
		`files|files changed|changed files|summary of changes|modifications)` +
		`\s*:?\s*(?:\*\*|__)?\s*:?\s*$`)
	bulletRe     = regexp.MustCompile(`^\s*(?:[-*+]|\d+[.)])\s+`)
	backtickRe   = regexp.MustCompile("`([^`\\n]+)`")
	lineSuffixRe = regexp.MustCompile(`(?:#L\d+(?:-L?\d+)?|:\d+(?:-\d+)?)$`)
	tokenCharsRe = regexp.MustCompile(`^[A-Za-z0-9_.+/-]+$`)
	negationRe   = regexp.MustCompile(`(?i)\b(?:unchanged|untouched|not (?:changed|touched|modified|included|part)|` +
		`no changes?|unlike|instead of|rather than|left (?:alone|as is)|out of scope|follow-?up|later|` +
		`separate (?:pr|pull)|does not|doesn't|don't|do not|never|without|except|excluding|not in this)\b`)
	clauseRe        = regexp.MustCompile(`;|\.\s|\s[—–]\s|\s--?\s|,\s+(?:but|while|whereas)\s`)
	referenceWordRe = regexp.MustCompile(`(?i)\b(?:see|reads?|uses?|used by|consumers?|still|calls?|imports?|mirrors?|matches|` +
		`same as|like|per|based on|consistent with|as in|compare|refers? to|documented in|described in|from)\b`)
	codeSpanRe = regexp.MustCompile("`[^`\\n]*`")
)

var pathExts = []string{
	"go", "md", "yaml", "yml", "py", "sh", "bash", "pp", "epp", "erb", "json", "toml", "tf", "hcl",
	"conf", "cfg", "txt", "mod", "sum", "lock", "rb", "ts", "rs",
}

// listItem is one bullet of a Changes-style section.
type listItem struct {
	Text    string
	Tokens  []string
	Clauses []clause
}

// clause is a part of a bullet that a negation or a reference word applies to alone.
type clause struct {
	Text   string
	Tokens []string
}

type bodyInfo struct {
	Text  string
	Items []listItem
	// Tokens are the path tokens of the whole body, whatever the section.
	Tokens []string
}

// parseBody finds the bullets under a heading such as "Changes" or "What changed" and the path
// tokens (backticked, path-shaped) each names. Fenced code and HTML comments are ignored; top says
// whether a name is a top-level entry of the tree, which is what makes `cmd/x` a path and `and/or`
// not one.
func parseBody(body string, top func(string) bool) bodyInfo {
	body = htmlCommentRe.ReplaceAllString(body, "")
	var kept []string
	fenced := false
	for _, l := range strings.Split(body, "\n") {
		if fenceRe.MatchString(l) {
			fenced = !fenced
			continue
		}
		if !fenced {
			kept = append(kept, strings.TrimRight(l, "\r"))
		}
	}
	info := bodyInfo{Text: strings.Join(kept, "\n")}
	inSection := false
	for _, l := range kept {
		switch {
		case changesRe.MatchString(l):
			inSection = true
			continue
		case headingRe.MatchString(l) || boldHeadingRe.MatchString(l):
			inSection = false
			continue
		}
		if !inSection {
			continue
		}
		if bulletRe.MatchString(l) {
			info.Items = append(info.Items, listItem{Text: bulletRe.ReplaceAllString(l, "")})
		} else if len(info.Items) > 0 && strings.TrimSpace(l) != "" && strings.HasPrefix(l, " ") {
			info.Items[len(info.Items)-1].Text += " " + strings.TrimSpace(l)
		}
	}
	info.Tokens = pathTokens(info.Text, top)
	for i := range info.Items {
		info.Items[i].Tokens = pathTokens(info.Items[i].Text, top)
		for _, c := range clauseRe.Split(info.Items[i].Text, -1) {
			info.Items[i].Clauses = append(info.Items[i].Clauses, clause{Text: c, Tokens: pathTokens(c, top)})
		}
	}
	return info
}

func pathTokens(text string, top func(string) bool) []string {
	var out []string
	for _, m := range backtickRe.FindAllStringSubmatch(text, -1) {
		if tok, ok := normalizeToken(m[1], top); ok && !slices.Contains(out, tok) {
			out = append(out, tok)
		}
	}
	return out
}

// normalizeToken accepts a backticked word as a repository path only when it cannot be anything
// else: a plain path charset, no `..`, and either a known file extension or a first segment that
// is a top-level entry of the tree.
func normalizeToken(raw string, top func(string) bool) (string, bool) {
	s := strings.TrimSpace(raw)
	s = lineSuffixRe.ReplaceAllString(s, "")
	s = strings.TrimPrefix(s, "./")
	s = strings.TrimSuffix(s, "/")
	if s == "" || !tokenCharsRe.MatchString(s) || strings.HasPrefix(s, "/") || strings.HasPrefix(s, "-") {
		return "", false
	}
	segs := strings.Split(s, "/")
	for _, seg := range segs {
		if seg == "" || seg == ".." || seg == "." {
			return "", false
		}
	}
	ext := strings.TrimPrefix(path.Ext(segs[len(segs)-1]), ".")
	hasExt := ext != "" && slices.Contains(pathExts, ext)
	if len(segs) == 1 {
		return s, hasExt && !strings.HasPrefix(s, ".")
	}
	first := segs[0]
	if top(first) {
		return s, true
	}
	if !hasExt || (strings.Contains(first, ".") && !strings.HasPrefix(first, ".")) {
		return "", false
	}
	return s, true
}

// touches tells whether the diff changes what the token names: the file itself, a directory
// holding a changed file, or, for a token that is only a file name or a partial path, a changed
// file ending in it.
func touches(tok string, files []string) bool {
	for _, f := range files {
		if f == tok || strings.HasPrefix(f, tok+"/") || strings.HasSuffix(f, "/"+tok) {
			return true
		}
	}
	return false
}

// mentions tells whether text names file, by its path or its base name, bounded by characters that
// cannot extend a file name.
func mentions(text, file string) bool {
	for _, needle := range []string{file, path.Base(file)} {
		for from := 0; ; {
			i := strings.Index(text[from:], needle)
			if i < 0 {
				break
			}
			start, end := from+i, from+i+len(needle)
			endsName := end == len(text) || !nameChar(text[end]) || (text[end] == '.' && (end+1 == len(text) || !nameChar(text[end+1])))
			if (start == 0 || !nameChar(text[start-1])) && endsName {
				return true
			}
			from = start + 1
		}
	}
	return false
}

func isSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\r' || b == '\n'
}

func wordChar(b byte) bool {
	return b == '_' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

func nameChar(b byte) bool {
	return b == '_' || b == '-' || b == '.' || b == '/' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

func exemptFromMention(file string) bool {
	base := path.Base(file)
	switch {
	case strings.HasSuffix(base, ".sum"), strings.HasSuffix(base, ".lock"), base == "package-lock.json",
		strings.HasPrefix(base, "CHANGELOG"):
		return true
	case strings.HasSuffix(base, "_test.go"), strings.HasPrefix(base, "test_") && strings.HasSuffix(base, ".py"),
		strings.HasSuffix(base, "_test.py"), strings.HasSuffix(base, "_spec.rb"):
		return true
	case (strings.HasPrefix(base, "test-") || strings.HasPrefix(base, "check-")) && (strings.HasSuffix(base, ".py") || strings.HasSuffix(base, ".sh")):
		return true
	}
	for _, seg := range strings.Split(path.Dir(file), "/") {
		switch seg {
		case "testdata", "tests", "test", "spec", "fixtures":
			return true
		}
	}
	return false
}

// isReference tells whether the clause holds a reference word as a word of its own.
func isReference(text string) bool {
	return hasWord(referenceWordRe, text)
}

// isNegation tells whether the clause holds a negation as a word of its own.
func isNegation(text string) bool {
	return hasWord(negationRe, text)
}

// hasWord tells whether re matches the text as a word of its own: a code span is left out, and so
// is a match that is part of a file name or a path (`use.go`, `later.go`, `a/b/from`, `x-use.md`),
// as the backticks around a path are optional in prose. A `/` or `-` next to the match makes it
// part of one only when its whitespace-delimited token also holds a `.` or two `/`, so `and/or`,
// `unchanged/untouched` and `re-use` stay words; a bare `cmd/from` is read as one too.
func hasWord(re *regexp.Regexp, text string) bool {
	text = codeSpanRe.ReplaceAllString(text, " ")
	for _, m := range re.FindAllStringIndex(text, -1) {
		start, end := m[0], m[1]
		dot := start > 0 && text[start-1] == '.' ||
			end < len(text) && text[end] == '.' && end+1 < len(text) && wordChar(text[end+1])
		joined := start > 0 && (text[start-1] == '/' || text[start-1] == '-') ||
			end < len(text) && (text[end] == '/' || text[end] == '-')
		if dot || joined && fileNameShaped(text, start, end) {
			continue
		}
		return true
	}
	return false
}

// fileNameShaped tells whether the whitespace-delimited token around text[start:end], less the
// punctuation of a sentence, holds a `.` or two `/`.
func fileNameShaped(text string, start, end int) bool {
	from, to := start, end
	for from > 0 && !isSpace(text[from-1]) {
		from--
	}
	for to < len(text) && !isSpace(text[to]) {
		to++
	}
	tok := strings.Trim(text[from:to], ".,;:!?()\"'")
	return strings.Contains(tok, ".") || strings.Count(tok, "/") >= 2
}

// checkBody compares the Changes-style list of the body with the diff. A negation or a reference
// word skips the paths of its own clause (see clauseRe), not the whole bullet. A changed file counts as
// mentioned when any path token of the body (not only the list) names it or a directory holding
// it, or its name appears in the text, or, for a rename, the same holds for its old path.
func checkBody(info bodyInfo, cs changeSet, tree []string) []finding {
	var out []finding
	pathTokenSeen := false
	for _, it := range info.Items {
		if len(it.Tokens) > 0 {
			pathTokenSeen = true
		}
		for _, c := range it.Clauses {
			if isNegation(c.Text) {
				continue
			}
			for _, tok := range c.Tokens {
				if touches(tok, cs.Touched) {
					continue
				}
				exists := touches(tok, tree)
				if exists && isReference(c.Text) {
					continue
				}
				msg := "named in the Changes list but not touched by the diff"
				if exists {
					msg += " (exists unchanged)"
				} else {
					msg += " (not in the tree)"
				}
				out = append(out, finding{Check: checkBodyUntouched, Path: tok, Message: msg})
			}
		}
	}
	if !pathTokenSeen {
		return out
	}
	if len(cs.Changed) > maxBodyChanged {
		return append(out, finding{Check: checkBodyUnchecked, Subject: checkDiffUnmentioned,
			Message: fmt.Sprintf("the diff changes %d files, over %d: the files it changes were not compared with the body", len(cs.Changed), maxBodyChanged)})
	}
	for _, f := range cs.Changed {
		if exemptFromMention(f) || mentioned(info, f) || (cs.OldOf[f] != "" && mentioned(info, cs.OldOf[f])) {
			continue
		}
		out = append(out, finding{Check: checkDiffUnmentioned, Path: f, Message: "changed by the diff but never mentioned in the body"})
	}
	return out
}

func mentioned(info bodyInfo, file string) bool {
	for _, tok := range info.Tokens {
		if touches(tok, []string{file}) {
			return true
		}
	}
	return mentions(info.Text, file)
}
