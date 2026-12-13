package apireview

import "strings"

// stripFrontMatter removes a leading YAML front matter block, the lines from an opening `---` to
// the next line that is exactly `---`, together with the blank lines that follow it. Text that does
// not open with such a block, or whose block is never closed, is returned unchanged.
func stripFrontMatter(text string) string {
	rest, ok := cutLine(text, "---")
	if !ok {
		return text
	}
	for len(rest) > 0 {
		var line string
		line, rest = nextLine(rest)
		if strings.TrimRight(line, " \t\r") == "---" {
			return strings.TrimLeft(rest, "\r\n")
		}
	}
	return text
}

// cutLine returns what follows the first line of text when that line is exactly want.
func cutLine(text, want string) (string, bool) {
	line, rest := nextLine(text)
	if strings.TrimRight(line, " \t\r") != want {
		return "", false
	}
	return rest, true
}

func nextLine(text string) (line, rest string) {
	line, rest, _ = strings.Cut(text, "\n")
	return line, rest
}
