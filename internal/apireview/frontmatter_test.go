package apireview

import "testing"

func TestStripFrontMatter(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"block and blank lines", "---\nname: x\nmodel: sonnet\n---\n\nBody\nmore\n", "Body\nmore\n"},
		{"crlf", "---\r\nname: x\r\n---\r\nBody\r\n", "Body\r\n"},
		{"trailing blanks on the delimiters", "---  \nname: x\n---\t\nBody", "Body"},
		{"empty block", "---\n---\nBody", "Body"},
		{"no front matter", "Body\n---\nnot a block\n---\n", "Body\n---\nnot a block\n---\n"},
		{"never closed", "---\nname: x\nBody\n", "---\nname: x\nBody\n"},
		{"opening delimiter with text", "--- x\nname: x\n---\nBody", "--- x\nname: x\n---\nBody"},
		{"only the first block", "---\na: 1\n---\nBody\n---\nb: 2\n---\n", "Body\n---\nb: 2\n---\n"},
		{"block only", "---\na: 1\n---\n", ""},
		{"empty", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := stripFrontMatter(tt.in); got != tt.want {
				t.Errorf("stripFrontMatter(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}
