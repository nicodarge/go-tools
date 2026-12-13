package apireview

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// callTool runs a tool the way the loop does and returns its result and error flag.
func callTool(t *testing.T, c *confiner, name string, input map[string]any) (string, bool) {
	t.Helper()
	raw, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	return c.execute(t.Context(), name, raw)
}

func mustOK(t *testing.T, c *confiner, name string, input map[string]any) string {
	t.Helper()
	out, isError := callTool(t, c, name, input)
	if isError {
		t.Fatalf("%s %v failed: %s", name, input, out)
	}
	return out
}

func mustFail(t *testing.T, c *confiner, name string, input map[string]any, want string) {
	t.Helper()
	out, isError := callTool(t, c, name, input)
	if !isError {
		t.Fatalf("%s %v succeeded: %q", name, input, out)
	}
	if !strings.Contains(out, want) {
		t.Fatalf("%s %v error %q does not contain %q", name, input, out, want)
	}
}

func lines(n int, width int) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "%0*d\n", width, i)
	}
	return b.String()
}

func TestReadNumbersLines(t *testing.T) {
	tr := newTree(t)
	tr.write("root/f.txt", "one\ntwo\r\nthree")
	c := tr.confiner(t)
	got := mustOK(t, c, "read", map[string]any{"path": "f.txt"})
	if want := "     1\tone\n     2\ttwo\n     3\tthree\n"; got != want {
		t.Errorf("read = %q, want %q", got, want)
	}
}

func TestReadOffsetAndLimit(t *testing.T) {
	tr := newTree(t)
	tr.write("root/f.txt", lines(10, 2))
	c := tr.confiner(t)
	got := mustOK(t, c, "read", map[string]any{"path": "f.txt", "offset": 3, "limit": 2})
	want := "     3\t03\n     4\t04\n[output truncated after line 4: call read again with offset=5 for the rest]"
	if got != want {
		t.Errorf("read = %q, want %q", got, want)
	}
	got = mustOK(t, c, "read", map[string]any{"path": "f.txt", "offset": 9, "limit": 5})
	if want := "     9\t09\n    10\t10\n"; got != want {
		t.Errorf("read to the end = %q, want %q", got, want)
	}
	got = mustOK(t, c, "read", map[string]any{"path": "f.txt", "offset": 11})
	if !strings.Contains(got, "past the end of the file, which has 10 lines") {
		t.Errorf("read past the end = %q", got)
	}
}

func TestReadLineCap(t *testing.T) {
	tr := newTree(t)
	tr.write("root/big.txt", lines(2500, 1))
	c := tr.confiner(t)
	for _, input := range []map[string]any{{"path": "big.txt"}, {"path": "big.txt", "limit": 100000}} {
		got := mustOK(t, c, "read", input)
		if n := strings.Count(got, "\n"); n != 2000 {
			t.Errorf("%v: %d newlines, want 2000 lines and a note with none", input, n)
		}
		if !strings.HasSuffix(got, "[output truncated after line 2000: call read again with offset=2001 for the rest]") {
			t.Errorf("%v: no truncation note at the end: %q", input, got[max(0, len(got)-120):])
		}
	}
	rest := mustOK(t, c, "read", map[string]any{"path": "big.txt", "offset": 2001})
	if strings.Contains(rest, "truncated") || !strings.HasSuffix(rest, "  2500\t2500\n") {
		t.Errorf("the rest of the file = %q", rest)
	}
}

func TestReadByteCap(t *testing.T) {
	tr := newTree(t)
	tr.write("root/wide.txt", lines(1500, 100))
	c := tr.confiner(t)
	got := mustOK(t, c, "read", map[string]any{"path": "wide.txt"})
	if len(got) > maxToolOutputBytes+200 {
		t.Errorf("output is %d bytes, over the cap of %d", len(got), maxToolOutputBytes)
	}
	m := regexp.MustCompile(`truncated after line (\d+): call read again with offset=(\d+)`).FindStringSubmatch(got)
	if m == nil {
		t.Fatalf("no truncation note: %q", got[max(0, len(got)-200):])
	}
	if m[1] == "1500" || m[1] == "2000" {
		t.Errorf("truncated after line %s, want fewer lines than the file has", m[1])
	}
}

func TestReadCutsLongLines(t *testing.T) {
	tr := newTree(t)
	tr.write("root/long.txt", strings.Repeat("x", 100000)+"\nshort\n")
	c := tr.confiner(t)
	got := mustOK(t, c, "read", map[string]any{"path": "long.txt"})
	first, rest, _ := strings.Cut(got, "\n")
	if want := "     1\t" + strings.Repeat("x", maxLineBytes) + " [line cut]"; first != want {
		t.Errorf("first line is %d bytes, want %d", len(first), len(want))
	}
	if rest != "     2\tshort\n" {
		t.Errorf("rest = %q", rest)
	}
}

func TestReadEmptyFile(t *testing.T) {
	tr := newTree(t)
	tr.write("root/empty.txt", "")
	c := tr.confiner(t)
	if got := mustOK(t, c, "read", map[string]any{"path": "empty.txt"}); got != "(the file is empty)" {
		t.Errorf("read = %q", got)
	}
}

func TestReadRefusals(t *testing.T) {
	tr := newTree(t)
	tr.write("root/bin.dat", "abc\x00def\n")
	c := tr.confiner(t)
	mustFail(t, c, "read", map[string]any{"path": "bin.dat"}, "binary")
	mustFail(t, c, "read", map[string]any{"path": "sub"}, "directory")
	mustFail(t, c, "read", map[string]any{"path": "nope.txt"}, "no such file")
	mustFail(t, c, "read", map[string]any{"path": "../outside/secret.txt"}, "outside the root")
	mustFail(t, c, "read", map[string]any{"path": filepath.Join(tr.outside, "secret.txt")}, "outside the root")
	mustFail(t, c, "read", map[string]any{"path": "link-out-file"}, "outside the root")
	mustFail(t, c, "read", map[string]any{"path": "a.txt", "offset": -1}, "negative")
	mustFail(t, c, "read", map[string]any{"path": "a.txt", "limit": -1}, "negative")
	mustFail(t, c, "read", map[string]any{"path": "a.txt", "extra": 1}, "invalid tool input")
	mustFail(t, c, "read", map[string]any{"path": 7}, "invalid tool input")
	mustFail(t, c, "read", map[string]any{}, "empty")
}

func TestExecuteRefusesBadInput(t *testing.T) {
	tr := newTree(t)
	c := tr.confiner(t)
	for _, raw := range []string{``, `{`, `[]`, `{"path":"a.txt"} {}`, `null`} {
		out, isError := c.execute(t.Context(), "read", json.RawMessage(raw))
		if !isError {
			t.Errorf("read %q succeeded: %q", raw, out)
		}
	}
	if out, isError := c.execute(t.Context(), "bash", json.RawMessage(`{"command":"id"}`)); !isError || !strings.Contains(out, "unknown tool") {
		t.Errorf("unknown tool = %q, %v", out, isError)
	}
}

func TestExecuteTurnsAPanicIntoAnError(t *testing.T) {
	saved := toolDefs
	t.Cleanup(func() { toolDefs = saved })
	toolDefs = append(append([]toolDef{}, saved...), toolDef{name: "boom", run: func(context.Context, *confiner, json.RawMessage) (string, error) {
		panic("kaboom")
	}})
	tr := newTree(t)
	c := tr.confiner(t)
	if out, isError := c.execute(t.Context(), "boom", json.RawMessage(`{}`)); !isError || !strings.Contains(out, "kaboom") {
		t.Errorf("execute = %q, %v", out, isError)
	}
}

func TestGrep(t *testing.T) {
	tr := newTree(t)
	tr.write("root/main.go", "package main\nfunc Foo() {}\nfunc bar() {}\n")
	tr.write("root/sub/util.go", "package sub\nfunc Foo2() {}\n")
	tr.write("root/sub/notes.txt", "foo in lower case\n")
	tr.write("root/.git/config", "func Foo in git\n")
	tr.write("root/data.bin", "func Foo\x00binary\n")
	tr.write("outside/leak.go", "func Foo leaked\n")
	if err := os.Symlink(filepath.Join(tr.outside, "leak.go"), filepath.Join(tr.root, "leak-link.go")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(tr.outside, filepath.Join(tr.root, "sub", "out")); err != nil {
		t.Fatal(err)
	}
	c := tr.confiner(t)

	got := mustOK(t, c, "grep", map[string]any{"pattern": `func Foo`})
	if want := "main.go:2:func Foo() {}\nsub/util.go:2:func Foo2() {}\n"; got != want {
		t.Errorf("grep = %q, want %q", got, want)
	}
	got = mustOK(t, c, "grep", map[string]any{"pattern": `(?i)^FOO`, "glob": "*.txt"})
	if want := "sub/notes.txt:1:foo in lower case\n"; got != want {
		t.Errorf("grep with a name glob = %q, want %q", got, want)
	}
	got = mustOK(t, c, "grep", map[string]any{"pattern": `Foo`, "glob": "sub/*.go"})
	if want := "sub/util.go:2:func Foo2() {}\n"; got != want {
		t.Errorf("grep with a path glob = %q, want %q", got, want)
	}
	got = mustOK(t, c, "grep", map[string]any{"pattern": `Foo`, "path": "sub", "glob": "*.go"})
	if want := "sub/util.go:2:func Foo2() {}\n"; got != want {
		t.Errorf("grep under a directory = %q, want %q", got, want)
	}
	got = mustOK(t, c, "grep", map[string]any{"pattern": `Foo`, "path": "main.go"})
	if want := "main.go:2:func Foo() {}\n"; got != want {
		t.Errorf("grep in one file = %q, want %q", got, want)
	}
	if got := mustOK(t, c, "grep", map[string]any{"pattern": `nothing like this`}); got != "no matches" {
		t.Errorf("grep without a match = %q", got)
	}
	mustFail(t, c, "grep", map[string]any{"pattern": `(`}, "invalid pattern")
	mustFail(t, c, "grep", map[string]any{"pattern": ``}, "pattern must be")
	mustFail(t, c, "grep", map[string]any{"pattern": strings.Repeat("a", maxPatternBytes+1)}, "pattern must be")
	mustFail(t, c, "grep", map[string]any{"pattern": `x`, "path": "../outside"}, "outside the root")
	mustFail(t, c, "grep", map[string]any{"pattern": `x`, "path": "link-out-dir"}, "outside the root")
	mustFail(t, c, "grep", map[string]any{"pattern": `x`, "glob": "{a"}, "invalid glob")
}

func TestGrepMatchCap(t *testing.T) {
	tr := newTree(t)
	tr.write("root/many.txt", strings.Repeat("hit\n", 300))
	tr.write("root/z.txt", "hit\n")
	c := tr.confiner(t)
	got := mustOK(t, c, "grep", map[string]any{"pattern": `hit`})
	if n := strings.Count(got, ":hit\n"); n != maxGrepMatches {
		t.Errorf("%d matches, want the cap of %d", n, maxGrepMatches)
	}
	if !strings.Contains(got, "[truncated at 200 matches") {
		t.Errorf("no truncation note: %q", got[max(0, len(got)-150):])
	}
	if strings.Contains(got, "z.txt") {
		t.Error("the search went on past the cap")
	}
}

func TestGrepByteCapAndLongLines(t *testing.T) {
	tr := newTree(t)
	tr.write("root/wide.txt", strings.Repeat(strings.Repeat("y", 1000)+"\n", 250))
	c := tr.confiner(t)
	got := mustOK(t, c, "grep", map[string]any{"pattern": `y`})
	if len(got) > maxToolOutputBytes+200 {
		t.Errorf("output is %d bytes, over the cap of %d", len(got), maxToolOutputBytes)
	}
	if !strings.Contains(got, "[line cut]") || !strings.Contains(got, "[truncated at") {
		t.Errorf("output has no cut line or no note: %q", got[max(0, len(got)-150):])
	}
}

func TestGrepSkipsLargeFiles(t *testing.T) {
	tr := newTree(t)
	tr.write("root/large.txt", strings.Repeat("needle\n", maxGrepFileBytes/7+10))
	tr.write("root/small.txt", "needle\n")
	c := tr.confiner(t)
	got := mustOK(t, c, "grep", map[string]any{"pattern": `needle`})
	if want := "small.txt:1:needle\n[skipped 1 files over 2 MiB]"; got != want {
		t.Errorf("grep = %q, want %q", got, want)
	}
}

func TestGlob(t *testing.T) {
	tr := newTree(t)
	for _, name := range []string{"main.go", "main_test.go", "sub/util.go", "sub/deep/more.go", "sub/notes.txt", "a.md", "b.md", ".git/HEAD"} {
		tr.write("root/"+name, "x\n")
	}
	tr.write("outside/leak.go", "x\n")
	if err := os.Symlink(filepath.Join(tr.outside, "leak.go"), filepath.Join(tr.root, "leak-link.go")); err != nil {
		t.Fatal(err)
	}
	c := tr.confiner(t)
	tests := []struct {
		name  string
		input map[string]any
		want  string
	}{
		{"name at any depth", map[string]any{"pattern": "*.go"}, "main.go\nmain_test.go\nsub/deep/more.go\nsub/util.go\n"},
		{"double star", map[string]any{"pattern": "sub/**/*.go"}, "sub/deep/more.go\nsub/util.go\n"},
		{"double star in front", map[string]any{"pattern": "**/*_test.go"}, "main_test.go\n"},
		{"one level", map[string]any{"pattern": "sub/*.go"}, "sub/util.go\n"},
		{"braces", map[string]any{"pattern": "*.{md,txt}"}, "a.md\na.txt\nb.md\nsub/b.txt\nsub/notes.txt\n"},
		{"class", map[string]any{"pattern": "[ab].md"}, "a.md\nb.md\n"},
		{"negated class", map[string]any{"pattern": "[!a].md"}, "b.md\n"},
		{"question mark", map[string]any{"pattern": "?.md"}, "a.md\nb.md\n"},
		{"under a directory", map[string]any{"pattern": "*.go", "path": "sub"}, "sub/deep/more.go\nsub/util.go\n"},
		{"leading dot slash", map[string]any{"pattern": "./sub/*.go"}, "sub/util.go\n"},
		{"nothing", map[string]any{"pattern": "*.rs"}, "no files match"},
		{"the git directory", map[string]any{"pattern": "HEAD"}, "no files match"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := mustOK(t, c, "glob", tt.input); got != tt.want {
				t.Errorf("glob %v = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
	mustFail(t, c, "glob", map[string]any{"pattern": "*", "path": "../outside"}, "outside the root")
	mustFail(t, c, "glob", map[string]any{"pattern": "*", "path": "link-out-dir"}, "outside the root")
	mustFail(t, c, "glob", map[string]any{"pattern": ""}, "pattern must be")
	mustFail(t, c, "glob", map[string]any{"pattern": "{a,b"}, "unclosed")
}

func TestGlobCap(t *testing.T) {
	tr := newTree(t)
	for i := range maxGlobResults + 100 {
		tr.write(fmt.Sprintf("root/many/f%04d.txt", i), "x")
	}
	c := tr.confiner(t)
	got := mustOK(t, c, "glob", map[string]any{"pattern": "many/*.txt"})
	paths := strings.Split(strings.TrimSuffix(got, "\n[truncated at 500 paths: narrow the pattern or path]"), "\n")
	if len(paths) != maxGlobResults || !strings.HasSuffix(got, "[truncated at 500 paths: narrow the pattern or path]") {
		t.Errorf("%d paths, note at the end: %v", len(paths), strings.HasSuffix(got, "[truncated at 500 paths: narrow the pattern or path]"))
	}
	if paths[0] != "many/f0000.txt" || paths[maxGlobResults-1] != fmt.Sprintf("many/f%04d.txt", maxGlobResults-1) {
		t.Errorf("first %q, last %q", paths[0], paths[maxGlobResults-1])
	}
}

func TestCompileGlob(t *testing.T) {
	tests := []struct {
		pattern string
		match   []string
		refuse  []string
	}{
		{"*.go", []string{"a.go", ".go"}, []string{"a/b.go", "a.gox"}},
		{"**", []string{"a", "a/b/c"}, nil},
		{"a/**", []string{"a/b", "a/b/c"}, []string{"a"}},
		{"**/a", []string{"a", "x/a", "x/y/a"}, []string{"xa", "a/b"}},
		{"a/**/b", []string{"a/b", "a/x/b", "a/x/y/b"}, []string{"a/xb"}},
		{"a?c", []string{"abc"}, []string{"a/c", "ac"}},
		{"[a-c]x", []string{"ax", "cx"}, []string{"dx", "/x"}},
		{"[!a-c]x", []string{"dx"}, []string{"ax", "/x"}},
		{"[]]x", []string{"]x"}, []string{"ax"}},
		{"{a,b{c,d}}.go", []string{"a.go", "bc.go", "bd.go"}, []string{"b.go", "c.go"}},
		{`a\*b`, []string{"a*b"}, []string{"axb"}},
		{"a.b+c(d)", []string{"a.b+c(d)"}, []string{"aXb+c(d)"}},
		{"a,b", []string{"a,b"}, []string{"a", "b"}},
		{"a}", []string{"a}"}, nil},
		{"[abc", []string{"[abc"}, []string{"a"}},
	}
	for _, tt := range tests {
		t.Run(tt.pattern, func(t *testing.T) {
			re, err := compileGlob(tt.pattern)
			if err != nil {
				t.Fatal(err)
			}
			for _, s := range tt.match {
				if !re.MatchString(s) {
					t.Errorf("%q does not match %q (%s)", tt.pattern, s, re)
				}
			}
			for _, s := range tt.refuse {
				if re.MatchString(s) {
					t.Errorf("%q matches %q (%s)", tt.pattern, s, re)
				}
			}
		})
	}
	for _, bad := range []string{"{a,b", "{{a}"} {
		if _, err := compileGlob(bad); err == nil {
			t.Errorf("compileGlob(%q) succeeded", bad)
		}
	}
}

func TestToolSchemasAreStrict(t *testing.T) {
	params := toolParams()
	if len(params) != 3 {
		t.Fatalf("%d tools, want glob, grep and read", len(params))
	}
	for _, p := range params {
		raw, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		var tool struct {
			Name        string `json:"name"`
			Strict      bool   `json:"strict"`
			InputSchema struct {
				Type                 string         `json:"type"`
				Properties           map[string]any `json:"properties"`
				Required             []string       `json:"required"`
				AdditionalProperties *bool          `json:"additionalProperties"`
			} `json:"input_schema"`
		}
		if unmarshalErr := json.Unmarshal(raw, &tool); unmarshalErr != nil {
			t.Fatal(unmarshalErr)
		}
		if !tool.Strict || tool.InputSchema.Type != "object" || tool.InputSchema.AdditionalProperties == nil || *tool.InputSchema.AdditionalProperties {
			t.Errorf("%s: schema is not strict: %s", tool.Name, raw)
		}
		for _, name := range tool.InputSchema.Required {
			if _, ok := tool.InputSchema.Properties[name]; !ok {
				t.Errorf("%s: required property %q is not defined", tool.Name, name)
			}
		}
	}
}

func TestGitDirectoriesAreUnreachable(t *testing.T) {
	tr := newTree(t)
	c := tr.confiner(t)
	mustFail(t, c, "read", map[string]any{"path": ".git/config"}, ".git directory")
	mustFail(t, c, "read", map[string]any{"path": "sub/.git/x"}, ".git directory")
	mustFail(t, c, "read", map[string]any{"path": "link-git"}, ".git directory")
	mustFail(t, c, "grep", map[string]any{"pattern": "core", "path": ".git"}, ".git directory")
	mustFail(t, c, "grep", map[string]any{"pattern": "nested", "path": "sub/.git"}, ".git directory")
	mustFail(t, c, "grep", map[string]any{"pattern": "core", "path": "link-git"}, ".git directory")
	mustFail(t, c, "glob", map[string]any{"pattern": "*", "path": ".git"}, ".git directory")
	mustFail(t, c, "glob", map[string]any{"pattern": "*", "path": "sub/.git"}, ".git directory")
	if got := mustOK(t, c, "grep", map[string]any{"pattern": "core|nested"}); got != "no matches" {
		t.Errorf("a search from the root reached a .git directory: %q", got)
	}
	if got := mustOK(t, c, "glob", map[string]any{"pattern": "**/*", "path": "sub"}); got != "sub/b.txt\n" {
		t.Errorf("glob under sub = %q", got)
	}
}

func TestGlobOnAFileMatchesItsName(t *testing.T) {
	tr := newTree(t)
	c := tr.confiner(t)
	if got := mustOK(t, c, "grep", map[string]any{"pattern": "beta", "path": "sub/b.txt", "glob": "*.txt"}); got != "sub/b.txt:1:beta\n" {
		t.Errorf("name glob on a file = %q", got)
	}
	if got := mustOK(t, c, "grep", map[string]any{"pattern": "beta", "path": "sub/b.txt", "glob": "sub/*.txt"}); got != "no matches" {
		t.Errorf("path glob on a file = %q, want the file name only to be matched", got)
	}
	if got := mustOK(t, c, "glob", map[string]any{"pattern": "*.txt", "path": "sub/b.txt"}); got != "sub/b.txt\n" {
		t.Errorf("glob on a file = %q", got)
	}
}

func TestGitFileIsNeverSearched(t *testing.T) {
	tr := newTree(t)
	if err := os.MkdirAll(filepath.Join(tr.root, "mod"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tr.root, "mod", ".git"), []byte("gitdir: ../.git/modules/mod\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := tr.confiner(t)
	mustFail(t, c, "read", map[string]any{"path": "mod/.git"}, ".git directory")
	if got := mustOK(t, c, "grep", map[string]any{"pattern": "gitdir"}); got != "no matches" {
		t.Errorf("a search reached a .git file: %q", got)
	}
	if got := mustOK(t, c, "glob", map[string]any{"pattern": "**/*", "path": "mod"}); got != "no files match" {
		t.Errorf("glob listed a .git file: %q", got)
	}
}
