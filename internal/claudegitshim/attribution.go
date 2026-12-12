package claudegitshim

import "regexp"

var attributionPatterns = []struct {
	pattern *regexp.Regexp
	what    string
}{
	{regexp.MustCompile(`(?i)generated\s+(?:with|by)\s+\[?\s*claude`), `a "Generated with [Claude Code]" footer`},
	{regexp.MustCompile(`(?i)co-authored-by:\s*claude`), `a "Co-Authored-By: Claude" trailer`},
	{regexp.MustCompile(`(?i)noreply@anthropic\.com`), "the noreply@anthropic.com address"},
	{regexp.MustCompile("(?m)^[ \t]*\U0001F916"), "a robot emoji line"},
}

// attribution names the assistant attribution text carries, or "".
func attribution(text string) string {
	for _, p := range attributionPatterns {
		if p.pattern.MatchString(text) {
			return p.what
		}
	}
	return ""
}
