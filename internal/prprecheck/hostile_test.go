package prprecheck

import (
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

const (
	gitlinkOld = "1111111111111111111111111111111111111111"
	gitlinkNew = "2222222222222222222222222222222222222222"

	gitmodulesPlain     = "[submodule \"libs/foo\"]\n\tpath = libs/foo\n\turl = ../foo\n"
	gitmodulesIgnoreAll = gitmodulesPlain + "\tignore = all\n"
)

// setGitlink stages a gitlink at p, which needs no submodule behind it.
func (r *testRepo) setGitlink(p, sha string) {
	r.t.Helper()
	r.git("update-index", "--add", "--cacheinfo", "160000,"+sha+","+p)
}

// commitIndex commits what is staged, where `commit` stages the working tree first.
func (r *testRepo) commitIndex(msg string) string {
	r.t.Helper()
	r.git("-c", "commit.gpgsign=false", "commit", "-q", "-m", msg)
	return strings.TrimSpace(r.git("rev-parse", "HEAD"))
}

func TestGitlinkChangeIsSeenWhateverTheRepositoryIgnores(t *testing.T) {
	variants := map[string]func(r *testRepo){
		"gitmodules ignore=all": func(r *testRepo) { r.write(".gitmodules", gitmodulesIgnoreAll) },
		"repository config ignore=all": func(r *testRepo) {
			r.write(".gitmodules", gitmodulesPlain)
			r.git("config", "submodule.libs/foo.ignore", "all")
		},
		"diff.ignoreSubmodules=all": func(r *testRepo) {
			r.write(".gitmodules", gitmodulesPlain)
			r.git("config", "diff.ignoreSubmodules", "all")
		},
		"diff.submodule=log": func(r *testRepo) {
			r.write(".gitmodules", gitmodulesPlain)
			r.git("config", "diff.submodule", "log")
		},
	}
	for name, setup := range variants {
		t.Run(name, func(t *testing.T) {
			r := newTestRepo(t)
			setup(r)
			r.write("a.go", "package a\n\nfunc Keep() {}\n")
			r.git("add", "-A")
			r.setGitlink("libs/foo", gitlinkOld)
			base := r.commitIndex("base")
			r.write("a.go", "package a\n\nfunc Keep() { println() }\n")
			r.git("add", "-A")
			r.setGitlink("libs/foo", gitlinkNew)
			head := r.commitIndex("head")

			res := r.precheck(base, head, "## Changes\n- `a.go`: print\n")
			want := []string{tsv(checkDiffUnmentioned, "libs/foo", 0, "", "changed by the diff but never mentioned in the body")}
			if res.code != exitFindings || !reflect.DeepEqual(res.lines(), want) {
				t.Errorf("gitlink not in the body: code %d\n got %q\nwant %q", res.code, res.lines(), want)
			}
			if res := r.precheck(base, head, "## Changes\n- `a.go`: print\n- `libs/foo`: bump\n"); res.code != exitClean {
				t.Errorf("gitlink named in the body: %+v", res)
			}
		})
	}
}

func TestAttributesAndBinaryContentDoNotHideARemovedName(t *testing.T) {
	const withGone = "package a\n\nfunc Gone() {}\n\nfunc Keep() {}\n"
	const withoutGone = "package a\n\nfunc Keep() {}\n"
	cases := []struct {
		name, attributes, newContent string
	}{
		{"diff unset", "*.go -diff\n", withoutGone},
		{"binary", "*.go binary\n", withoutGone},
		{"diff unset on the declaring file only", "a.go -diff\n", withoutGone},
		{"NUL byte in the new content", "", withoutGone + "\x00\n"},
		{"diff unset on the referring file", "use.go -diff\n", withoutGone},
		{"binary on the referring file", "use.go binary\n", withoutGone},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newTestRepo(t)
			r.write("a.go", withGone)
			r.write("use.go", "package a\n\nfunc use() { Gone() }\n")
			if c.attributes != "" {
				r.write(".gitattributes", c.attributes)
			}
			base := r.commit("base")
			r.write("a.go", c.newContent)
			head := r.commit("head")
			res := r.precheck(base, head, "")
			want := []string{tsv(checkRemovedReferenced, "use.go", 3, "Gone", "func Gone removed at a.go:3 is still referenced")}
			if res.code != exitFindings || !reflect.DeepEqual(res.lines(), want) {
				t.Errorf("code %d\n got %q\nwant %q", res.code, res.lines(), want)
			}
		})
	}
}

func TestReplaceRefsDoNotHideTheDiff(t *testing.T) {
	r := newTestRepo(t)
	r.write("a.go", "package a\n\nfunc Keep() {}\n")
	base := r.commit("base")
	r.write("a.go", "package a\n\nfunc Keep() { println() }\n")
	head := r.commit("head")
	r.git("replace", head, base)
	res := r.precheck(base, head, "## Changes\n- `b.go`: other\n")
	want := []string{
		tsv(checkBodyUntouched, "b.go", 0, "", "named in the Changes list but not touched by the diff (not in the tree)"),
		tsv(checkDiffUnmentioned, "a.go", 0, "", "changed by the diff but never mentioned in the body"),
	}
	if res.code != exitFindings || !reflect.DeepEqual(res.lines(), want) {
		t.Errorf("code %d\n got %q\nwant %q", res.code, res.lines(), want)
	}
}

func TestRepositoryConfigurationDoesNotChangeWhatIsRead(t *testing.T) {
	// The two removals are one hunk, with context lines, under diff.interHunkContext.
	const before = "package a\n\nfunc Gone() {}\n\n// one\n// two\n// three\nfunc AlsoGone() {}\n"
	const after = "package a\n\n// one\n// two\n// three\n"
	configs := map[string][][2]string{
		"no configuration":    nil,
		"inter-hunk context":  {{"diff.interHunkContext", "10"}},
		"grep.column":         {{"grep.column", "true"}},
		"mnemonic prefixes":   {{"diff.mnemonicPrefix", "true"}},
		"no prefixes":         {{"diff.noprefix", "true"}},
		"context":             {{"diff.context", "5"}},
		"external diff":       {{"diff.external", "false"}},
		"textconv":            {{"diff.evil.textconv", "false"}},
		"quoted paths":        {{"core.quotePath", "true"}},
		"colour":              {{"color.ui", "always"}, {"color.diff", "always"}, {"color.grep", "always"}},
		"submodule recursion": {{"submodule.recurse", "true"}},
		"pattern type":        {{"grep.patternType", "perl"}},
		"no renames":          {{"diff.renames", "false"}},
		"rename limit":        {{"diff.renameLimit", "1"}},
		"attributes file":     {{"core.attributesFile", "attrs"}},
		"fsmonitor":           {{"core.fsmonitor", "false"}},
		"sparse checkout":     {{"core.sparseCheckout", "true"}},
		"abbreviation":        {{"core.abbrev", "4"}},
		"pager":               {{"core.pager", "false"}},
	}
	want := []string{
		tsv(checkRemovedReferenced, "use.go", 3, "AlsoGone", "func AlsoGone removed at a.go:8 is still referenced"),
		tsv(checkRemovedReferenced, "use.go", 3, "Gone", "func Gone removed at a.go:3 is still referenced"),
	}
	for name, cfg := range configs {
		t.Run(name, func(t *testing.T) {
			r := newTestRepo(t)
			r.write("a.go", before)
			r.write("use.go", "package a\n\nfunc use() { Gone(); AlsoGone() }\n")
			r.write(".gitattributes", "*.go diff=evil\n")
			base := r.commit("base")
			r.write("a.go", after)
			head := r.commit("head")
			for _, kv := range cfg {
				val := kv[1]
				if kv[0] == "core.attributesFile" {
					val = filepath.Join(r.dir, "attrs")
					r.write("attrs", "*.go -diff\n")
				}
				r.git("config", kv[0], val)
			}
			res := r.precheck(base, head, "")
			if res.code != exitFindings || !reflect.DeepEqual(res.lines(), want) {
				t.Errorf("code %d\n got %q\nwant %q", res.code, res.lines(), want)
			}
		})
	}
}

func TestRunFromASubdirectoryReadsTheWholeRepository(t *testing.T) {
	r := newTestRepo(t)
	r.write("sub/x.txt", "x\n")
	r.write("a.go", "package a\n\nfunc Gone() {}\n")
	r.write("client.go", "package a\n\nfunc use() { Gone() }\n")
	base := r.commit("base")
	r.write("a.go", "package a\n")
	r.write("sub/x.txt", "y\n")
	head := r.commit("head")
	body := "## Changes\n- `a.go`: drop\n- `sub/x.txt`: change\n- `client.go`: adapt\n"
	want := []string{
		tsv(checkBodyUntouched, "client.go", 0, "", "named in the Changes list but not touched by the diff (exists unchanged)"),
		tsv(checkRemovedReferenced, "client.go", 3, "Gone", "func Gone removed at a.go:3 is still referenced"),
	}
	for _, relative := range []string{"false", "true"} {
		r.git("config", "diff.relative", relative)
		for _, dir := range []string{r.dir, filepath.Join(r.dir, "sub")} {
			res := r.precheck(base, head, body, "--repo", dir)
			if res.code != exitFindings || !reflect.DeepEqual(res.lines(), want) {
				t.Errorf("diff.relative=%s from %s: code %d\n got %q\nwant %q", relative, dir, res.code, res.lines(), want)
			}
		}
	}
}

func TestGrepColumnConfigurationDoesNotCorruptTheHits(t *testing.T) {
	r := newTestRepo(t)
	r.write("lib.sh", "do_thing() {\n  :\n}\n")
	r.write("use.sh", "source lib.sh\ndo_thing\n")
	base := r.commit("base")
	r.write("lib.sh", ":\n")
	head := r.commit("head")
	want := []string{tsv(checkRemovedReferenced, "use.sh", 2, "do_thing", "function do_thing removed at lib.sh:1 is still referenced")}
	for _, column := range []string{"false", "true"} {
		r.git("config", "grep.column", column)
		if res := r.precheck(base, head, ""); res.code != exitFindings || !reflect.DeepEqual(res.lines(), want) {
			t.Errorf("grep.column=%s: code %d\n got %q\nwant %q", column, res.code, res.lines(), want)
		}
	}
}

func TestPathsThatLookLikeOptionsAndRefs(t *testing.T) {
	r := newTestRepo(t)
	r.write("a.go", "package a\n\nfunc Gone() {}\n")
	for _, p := range []string{"HEAD.go", "-x.go", "--output=y.go", "refs/heads/z.go", "ü.go"} {
		r.write(p, "package a\n\nfunc use() { Gone() }\n")
	}
	base := r.commit("base")
	r.write("a.go", "package a\n")
	head := r.commit("head")
	res := r.precheck(base, head, "")
	want := []string{
		tsv(checkRemovedReferenced, "--output=y.go", 3, "Gone", "func Gone removed at a.go:3 is still referenced"),
		tsv(checkRemovedReferenced, "-x.go", 3, "Gone", "func Gone removed at a.go:3 is still referenced"),
		tsv(checkRemovedReferenced, "?.go", 3, "Gone", "func Gone removed at a.go:3 is still referenced"),
		tsv(checkRemovedReferenced, "HEAD.go", 3, "Gone", "func Gone removed at a.go:3 is still referenced"),
	}
	if res.code != exitFindings || !reflect.DeepEqual(res.lines(), want) {
		t.Errorf("code %d\n got %q\nwant %q", res.code, res.lines(), want)
	}
}

// runWithOldGit runs the checks as a git that says it is 2.39 would: it is told no
// --attr-source.
func runWithOldGit(t *testing.T, r *testRepo, base, head, body string) []finding {
	t.Helper()
	g, err := openRepo(r.dir)
	if err != nil {
		t.Fatal(err)
	}
	g.versionOutput = "git version 2.39.5 (Apple Git-154)\n"
	got, err := runChecks(t.Context(), g, base, head, body)
	if err != nil {
		t.Fatal(err)
	}
	if g.attrSource != "" {
		t.Fatalf("attrSource = %q", g.attrSource)
	}
	return got
}

var oldGitFinding = finding{
	Check:   checkRemovedUnchecked,
	Subject: "git",
	Message: "this git cannot ignore the .gitattributes of the checkout (it needs 2.40 or newer): a file marked -diff or binary there is not searched for references",
}

func TestGitThatCannotIgnoreTheCheckoutAttributesSaysSo(t *testing.T) {
	r := newTestRepo(t)
	r.write("a.go", "package a\n\nfunc Keep() {}\n")
	base := r.commit("base")
	r.write("a.go", "package a\n\nfunc Keep() { println() }\n")
	head := r.commit("head")
	body := "## Changes\n- `a.go`: print\n"
	if res := r.precheck(base, head, body); res.code != exitClean {
		t.Fatalf("recent git: %+v", res)
	}
	if got := runWithOldGit(t, r, base, head, body); !reflect.DeepEqual(got, []finding{oldGitFinding}) {
		t.Fatalf("old git: %+v", got)
	}
}

func TestDiffIsReadWhateverTheAttributesSayWithAnOldGit(t *testing.T) {
	r := newTestRepo(t)
	r.write(".gitattributes", "a.go -diff\n")
	r.write("a.go", "package a\n\nfunc Gone() {}\n")
	r.write("use.go", "package a\n\nfunc use() { Gone() }\n")
	base := r.commit("base")
	r.write("a.go", "package a\n")
	head := r.commit("head")
	want := []finding{
		oldGitFinding,
		{Check: checkRemovedReferenced, Path: "use.go", Line: 3, Subject: "Gone", Message: "func Gone removed at a.go:3 is still referenced"},
	}
	got := runWithOldGit(t, r, base, head, "")
	slices.SortFunc(got, func(a, b finding) int { return strings.Compare(a.Check, b.Check) })
	slices.SortFunc(want, func(a, b finding) int { return strings.Compare(a.Check, b.Check) })
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestAttrSourceNeedsGit240(t *testing.T) {
	r := newTestRepo(t)
	for out, want := range map[string]bool{
		"git version 2.39.9\n":           false,
		"git version 2.40.0\n":           true,
		"git version 2.53.0\n":           true,
		"git version 3.0.1\n":            true,
		"git version 1.99.0\n":           false,
		"git version 2.50.1 (Apple Git)": true,
		"something else":                 false,
	} {
		g, err := openRepo(r.dir)
		if err != nil {
			t.Fatal(err)
		}
		g.versionOutput = out
		if err := g.prepare(t.Context()); err != nil {
			t.Fatal(err)
		}
		if got := g.attrSource != ""; got != want {
			t.Errorf("%q: attrSource %q", out, g.attrSource)
		}
		if want && g.attrSource != "4b825dc642cb6eb9a060e54bf8d69288fbee4904" {
			t.Errorf("%q: attrSource is not the empty tree: %q", out, g.attrSource)
		}
	}
}
