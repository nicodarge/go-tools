package prreviewguard

import (
	"regexp"
	"strings"
)

const pathWrappers = "`\"'()[],;"

var (
	reviewedHead   = regexp.MustCompile(`(?i)Reviewed\s+([0-9a-f]{7,40})\s+against\s+merge\s+base\s+([0-9a-f]{7,40}|-)`)
	reviewedPath   = regexp.MustCompile(`(?i)^\s+in\s+(\S+)`)
	readyOnly      = regexp.MustCompile(`(?i)^\s*ready\s+to\s+merge[\s.!]*$`)
	emptySection   = regexp.MustCompile(`(?i)^(?:[-*]\s*)?none\.?$`)
	emphasis       = regexp.MustCompile(`</?[A-Za-z]+>|[*_]`)
	nonBlocking    = regexp.MustCompile(`(?i)^(?:nits?|questions?|pre-pr\s+steps?)[\s:*_]*$`)
	findingPrefix  = regexp.MustCompile(`(?i)^(?:critical|important)`)
	lineMarkup     = regexp.MustCompile(`^(?:<[^>\n]*>|[^A-Za-z<])*`)
	setextUnder    = regexp.MustCompile(`^[ \t]*(?:-{2,}|={2,})[ \t]*$`)
	mdHeading      = regexp.MustCompile(`^[ \t>]*#{1,6}(?:[ \t]|$)`)
	boldLine       = regexp.MustCompile(`^[ \t>*-]*\*\*`)
	findingTail    = regexp.MustCompile(`^[ \t]*(?:\([^)\n]*\))?`)
	notReady       = regexp.MustCompile(`\bnot\s+ready\b`)
	needsChanges   = regexp.MustCompile(`needs\s+(?:changes|discussion)`)
	verdictHeading = "### Verdict"
)

type clause struct {
	start, end int
	sha, base  string
	path       string
}

func isAlnum(b byte) bool {
	return b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

// findReviewed finds every `Reviewed <sha> against merge base <sha|-> [in <path>]` clause.
func findReviewed(s string) []clause {
	var out []clause
	pos := 0
	for pos < len(s) {
		loc := reviewedHead.FindStringSubmatchIndex(s[pos:])
		if loc == nil {
			break
		}
		start, end := pos+loc[0], pos+loc[1]
		if end < len(s) && isAlnum(s[end]) {
			pos = start + 1
			continue
		}
		c := clause{start: start, end: end, sha: s[pos+loc[2] : pos+loc[3]], base: s[pos+loc[4] : pos+loc[5]]}
		if m := reviewedPath.FindStringSubmatchIndex(s[end:]); m != nil {
			token := s[end+m[2] : end+m[3]]
			if len(token) >= 2 && strings.HasSuffix(token, ".") {
				token = token[:len(token)-1]
			}
			c.path = token
			c.end = end + m[2] + len(token)
		}
		out = append(out, c)
		pos = c.end
	}
	return out
}

func replaceReviewed(s string) string {
	var sb strings.Builder
	last := 0
	for _, c := range findReviewed(s) {
		sb.WriteString(s[last:c.start])
		sb.WriteString(" ")
		last = c.end
	}
	sb.WriteString(s[last:])
	return sb.String()
}

func verdictSection(message string) (int, string) {
	heading := strings.LastIndex(message, verdictHeading)
	if heading < 0 {
		return -1, ""
	}
	return heading, message[heading:]
}

func emptied(text string) bool {
	return emptySection.MatchString(strings.TrimSpace(emphasis.ReplaceAllString(text, "")))
}

func core(line string) string {
	loc := lineMarkup.FindStringIndex(line)
	return line[loc[1]:]
}

func findingEnd(line string) (int, bool) {
	loc := findingPrefix.FindStringIndex(line)
	if loc == nil {
		return 0, false
	}
	if loc[1] < len(line) && isAlnum(line[loc[1]]) {
		return 0, false
	}
	return loc[1], true
}

func blockingSection(before string) bool {
	lines := strings.Split(strings.ReplaceAll(before, "\r", ""), "\n")
	underlined := func(index int) bool {
		return index+1 < len(lines) && setextUnder.MatchString(lines[index+1]) && strings.TrimSpace(lines[index]) != ""
	}
	for index, line := range lines {
		end, ok := findingEnd(core(line))
		if !ok {
			continue
		}
		atx := strings.HasPrefix(strings.TrimLeft(line, " \t>"), "#")
		tail := core(line)[end:]
		tail = findingTail.ReplaceAllString(tail, "")
		tail = tail[lineMarkup.FindStringIndex(tail)[1]:]
		body := []string{tail}
		for position := index + 1; position < len(lines); position++ {
			following := lines[position]
			if setextUnder.MatchString(following) && position == index+1 {
				continue
			}
			if _, label := findingEnd(core(following)); label || mdHeading.MatchString(following) {
				break
			}
			if nonBlocking.MatchString(core(following)) && emptied(strings.Join(body, "\n")) {
				break
			}
			if !atx && boldLine.MatchString(following) {
				break
			}
			if underlined(position) && !emptySection.MatchString(strings.TrimSpace(following)) {
				break
			}
			body = append(body, following)
		}
		if !emptied(strings.Join(body, "\n")) {
			return true
		}
	}
	return false
}

type outcome struct {
	sha, base, path, verdict string
}

// reviewOutcome reads a pr-reviewer report: the commit and merge base its Verdict clause names, and
// `needs-changes` for a Critical or Important finding, for `needs changes` / `needs discussion` and
// for `not ready`, `clean` only when the verdict sentence is nothing but `ready to merge`. The string
// says why nothing can be recorded.
func reviewOutcome(message string) (outcome, string) {
	heading, section := verdictSection(message)
	if heading < 0 {
		return outcome{}, "the report has no Verdict section"
	}
	found := findReviewed(section)
	if len(found) == 0 {
		return outcome{}, "the Verdict section carries no 'Reviewed <sha> against merge base <sha>' clause"
	}
	last := found[len(found)-1]
	path := strings.Trim(last.path, pathWrappers)
	rest := ""
	if _, after, ok := strings.Cut(section, "\n"); ok {
		rest = after
	}
	sentence := strings.ToLower(replaceReviewed(rest))
	out := outcome{sha: strings.ToLower(last.sha), base: strings.ToLower(last.base), path: path}
	switch {
	case blockingSection(message[:heading]) || needsChanges.MatchString(sentence) || notReady.MatchString(sentence):
		out.verdict = "needs-changes"
		return out, ""
	case readyOnly.MatchString(sentence):
		out.verdict = "clean"
		return out, ""
	}
	return outcome{}, "the Verdict section says neither 'ready to merge' nor 'needs changes' / 'needs discussion'"
}

func hasClause(message string) bool {
	_, section := verdictSection(message)
	return len(findReviewed(section)) > 0
}
