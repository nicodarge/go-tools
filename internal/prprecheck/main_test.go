package prprecheck

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestUsageErrors(t *testing.T) {
	r := newTestRepo(t)
	r.write("a.txt", "a\n")
	sha := r.commit("one")
	cases := map[string][]string{
		"no flags":            {},
		"missing body":        {"--repo", r.dir, "--base", sha, "--head", sha},
		"missing base":        {"--repo", r.dir, "--head", sha, "--body-file", "x"},
		"unknown flag":        {"--nope"},
		"positional":          {"--repo", r.dir, "--base", sha, "--head", sha, "--body-file", "x", "extra"},
		"bad format":          {"--repo", r.dir, "--base", sha, "--head", sha, "--body-file", "x", "--format", "xml"},
		"body file not found": {"--repo", r.dir, "--base", sha, "--head", sha, "--body-file", filepath.Join(r.dir, "missing.md")},
	}
	for name, args := range cases {
		var out, errOut strings.Builder
		if code := Main(args, &out, &errOut); code != exitError || out.String() != "" || errOut.Len() == 0 {
			t.Errorf("%s: code %d, stdout %q, stderr %q", name, code, out.String(), errOut.String())
		}
	}
}

func TestHelp(t *testing.T) {
	var out, errOut strings.Builder
	if code := Main([]string{"-h"}, &out, &errOut); code != exitClean || !strings.HasPrefix(out.String(), "usage: pr-precheck") || errOut.Len() != 0 {
		t.Fatalf("code %d, stdout %q, stderr %q", code, out.String(), errOut.String())
	}
}

func TestRevisionErrorsExitTwo(t *testing.T) {
	r := newTestRepo(t)
	r.write("a.txt", "a\n")
	sha := r.commit("one")
	for _, c := range [][2]string{{"nope", sha}, {sha, "nope"}, {"--output=/dev/null", sha}} {
		if res := r.precheck(c[0], c[1], ""); res.code != exitError || res.stdout != "" || res.stderr == "" {
			t.Errorf("%v: %+v", c, res)
		}
	}
}

func TestNotARepository(t *testing.T) {
	r := newTestRepo(t)
	r.write("body.md", "")
	var out, errOut strings.Builder
	args := []string{"--repo", t.TempDir(), "--base", "a", "--head", "b", "--body-file", filepath.Join(r.dir, "body.md")}
	if code := Main(args, &out, &errOut); code != exitError {
		t.Fatalf("code %d, stderr %q", code, errOut.String())
	}
}

func TestBodyOverLimitIsAnError(t *testing.T) {
	r := newTestRepo(t)
	r.write("a.txt", "a\n")
	sha := r.commit("one")
	if res := r.precheck(sha, sha, strings.Repeat("x", maxBodyBytes+1)); res.code != exitError {
		t.Fatalf("%+v", res)
	}
}

func TestCleanChangeHasNoOutput(t *testing.T) {
	r := newTestRepo(t)
	r.write("a.go", "package a\n\nfunc Keep() {}\n")
	base := r.commit("base")
	r.write("a.go", "package a\n\nfunc Keep() { println() }\n")
	head := r.commit("head")
	for _, format := range []string{"lines", "markdown"} {
		res := r.precheck(base, head, "## Changes\n- `a.go`: print\n", "--format", format)
		if res.code != exitClean || res.stdout != "" || res.stderr != "" {
			t.Errorf("%s: %+v", format, res)
		}
	}
}

func TestBodyAgainstDiff(t *testing.T) {
	r := newTestRepo(t)
	r.write("cmd/a/main.go", "package main\n")
	r.write("docs/guide.md", "guide\n")
	r.write("scripts/run.sh", "#!/bin/sh\n")
	base := r.commit("base")
	r.write("cmd/a/main.go", "package main\n\nfunc main() {}\n")
	r.write("scripts/run.sh", "#!/bin/sh\necho x\n")
	head := r.commit("head")
	body := "## Summary\nx\n\n## Changes\n- `cmd/a`: entry point\n- `docs/guide.md`: describe it\n- `docs/new.md`: a new page\n"
	res := r.precheck(base, head, body)
	want := []string{
		tsv(checkBodyUntouched, "docs/guide.md", 0, "", "named in the Changes list but not touched by the diff (exists unchanged)"),
		tsv(checkBodyUntouched, "docs/new.md", 0, "", "named in the Changes list but not touched by the diff (not in the tree)"),
		tsv(checkDiffUnmentioned, "scripts/run.sh", 0, "", "changed by the diff but never mentioned in the body"),
	}
	if res.code != exitFindings || !reflect.DeepEqual(res.lines(), want) {
		t.Fatalf("code %d\n got %q\nwant %q", res.code, res.lines(), want)
	}
}

func TestBodyRenameAndDeleteAreTouched(t *testing.T) {
	r := newTestRepo(t)
	r.write("old/name.go", "package old\n\nfunc Thing() {}\n")
	r.write("gone.md", "bye\n")
	base := r.commit("base")
	r.write("new/name.go", "package old\n\nfunc Thing() {}\n")
	r.remove("old/name.go")
	r.remove("gone.md")
	head := r.commit("head")
	res := r.precheck(base, head, "## Changes\n- renamed `old/name.go`\n- removed `gone.md`\n")
	if res.code != exitClean {
		t.Fatalf("%+v", res)
	}
}

func TestMarkdownFormat(t *testing.T) {
	r := newTestRepo(t)
	r.write("a.go", "package a\n\nfunc Gone() {}\n")
	r.write("b.go", "package a\n\nfunc use() { Gone() }\n")
	base := r.commit("base")
	r.write("a.go", "package a\n")
	head := r.commit("head")
	res := r.precheck(base, head, "## Changes\n- `a.go`\n- `c.go`\n", "--format", "markdown")
	want := strings.Join([]string{
		"### pr-precheck: 2 finding(s)",
		"",
		"The body's Changes list names a path the diff does not touch:",
		"",
		"- `c.go`: named in the Changes list but not touched by the diff (not in the tree)",
		"",
		"A name the diff removes is still referenced:",
		"",
		"- `b.go:3`: func Gone removed at a.go:3 is still referenced",
		"",
	}, "\n")
	if res.code != exitFindings || res.stdout != want {
		t.Fatalf("code %d\n got %q\nwant %q", res.code, res.stdout, want)
	}
}

func TestOutputIsSanitized(t *testing.T) {
	r := newTestRepo(t)
	r.write("a.txt", "a\n")
	base := r.commit("base")
	r.write("evil`\tname\n.sh", "x\n")
	r.write("other.txt", "b\n")
	head := r.commit("head")
	res := r.precheck(base, head, "## Changes\n- `other.txt`\n")
	lines := res.lines()
	if res.code != exitFindings || len(lines) != 1 {
		t.Fatalf("%+v", res)
	}
	if got := strings.Count(lines[0], "\t"); got != 4 || strings.Contains(lines[0], "`") {
		t.Fatalf("line not sanitized: %q", lines[0])
	}
}

func TestCleanReplacesControlCharacters(t *testing.T) {
	if got := clean("a\tb\nc`d\x00e\x7f"); got != "a?b?c?d?e?" {
		t.Fatalf("clean = %q", got)
	}
}
