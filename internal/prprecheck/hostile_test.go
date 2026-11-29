package prprecheck

import (
	"cmp"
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
			if strings.Contains(c.newContent, "\x00") {
				want = append(want, tsv(checkRemovedUnchecked, "a.go", 0, "a.go", "file git takes for binary, not searched: references to removed names in it are not checked"))
			}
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

// runWithGit runs the checks as a git that says versionOutput would: an old one is told no
// --attr-source.
func runWithGit(t *testing.T, r *testRepo, versionOutput, base, head, body string) []finding {
	t.Helper()
	g, err := openRepo(r.dir)
	if err != nil {
		t.Fatal(err)
	}
	if err = g.configure(t.Context(), versionOutput); err != nil {
		t.Fatal(err)
	}
	if g.attrSource != "" {
		t.Fatalf("attrSource = %q", g.attrSource)
	}
	got, err := runChecks(t.Context(), g, base, head, body)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

const (
	oldGitVersion     = "git version 2.39.5 (Apple Git-154)\n"
	unreadableVersion = "git: command not found\n"
)

var (
	oldGitFinding     = finding{Check: checkRemovedUnchecked, Subject: "git", Message: attrGapOld}
	unknownGitFinding = finding{Check: checkRemovedUnchecked, Subject: "git", Message: attrGapUnknown}
)

func TestGitThatCannotIgnoreTheCheckoutAttributesSaysSo(t *testing.T) {
	r := newTestRepo(t)
	r.write(".gitattributes", "*.png binary\n")
	r.write("a.go", "package a\n\nfunc Keep() {}\n")
	base := r.commit("base")
	r.write("a.go", "package a\n\nfunc Keep() { println() }\n")
	head := r.commit("head")
	body := "## Changes\n- `a.go`: print\n"
	if res := r.precheck(base, head, body); res.code != exitClean {
		t.Fatalf("recent git: %+v", res)
	}
	for version, want := range map[string]finding{oldGitVersion: oldGitFinding, unreadableVersion: unknownGitFinding} {
		if got := runWithGit(t, r, version, base, head, body); !reflect.DeepEqual(got, []finding{want}) {
			t.Errorf("%q: %+v", version, got)
		}
	}
}

func TestOldGitIsSilentWhereNoGitattributesExist(t *testing.T) {
	r := newTestRepo(t)
	r.write("a.go", "package a\n\nfunc Keep() {}\n")
	base := r.commit("base")
	r.write("a.go", "package a\n\nfunc Keep() { println() }\n")
	head := r.commit("head")
	for _, version := range []string{oldGitVersion, unreadableVersion} {
		if got := runWithGit(t, r, version, base, head, "## Changes\n- `a.go`: print\n"); len(got) != 0 {
			t.Errorf("%q: %+v", version, got)
		}
	}
}

func TestOldGitSaysSoWhenTheDiffRemovesTheGitattributes(t *testing.T) {
	r := newTestRepo(t)
	r.write("nested/.gitattributes", "*.go -diff\n")
	r.write("a.go", "package a\n\nfunc Keep() {}\n")
	base := r.commit("base")
	r.remove("nested/.gitattributes")
	head := r.commit("head")
	got := runWithGit(t, r, oldGitVersion, base, head, "")
	if !slices.Contains(got, oldGitFinding) {
		t.Errorf("%+v", got)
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
		{Check: checkRemovedReferenced, Path: "use.go", Line: 3, Subject: "Gone", Message: "func Gone removed at a.go:3 is still referenced"},
		oldGitFinding,
		{Check: checkRemovedUnchecked, Path: "a.go", Subject: "a.go", Message: "file git takes for binary, not searched: references to removed names in it are not checked"},
	}
	got := runWithGit(t, r, oldGitVersion, base, head, "")
	slices.SortFunc(got, func(a, b finding) int {
		return cmp.Or(strings.Compare(a.Check, b.Check), strings.Compare(a.Path, b.Path))
	})
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestPatchTooLargeAsTextIsReadAsGitPrintsIt(t *testing.T) {
	r := newTestRepo(t)
	r.write("a.go", "package a\n\nfunc Gone() {}\n")
	r.write("use.go", "package a\n\nfunc use() { Gone() }\n")
	r.write("blob.bin", strings.Repeat("\x00one\n", 20000))
	r.write("other.bin", strings.Repeat("\x00two\n", 20000))
	base := r.commit("base")
	r.write("a.go", "package a\n")
	r.write("blob.bin", strings.Repeat("\x00three\n", 20000))
	r.write("other.bin", strings.Repeat("\x00four\n", 20000))
	head := r.commit("head")
	g, err := openRepo(r.dir)
	if err != nil {
		t.Fatal(err)
	}
	if err = g.prepare(t.Context()); err != nil {
		t.Fatal(err)
	}
	g.maxOutput = 100 << 10
	got, err := runChecks(t.Context(), g, base, head, "")
	if err != nil {
		t.Fatal(err)
	}
	want := []finding{
		{Check: checkRemovedReferenced, Path: "use.go", Line: 3, Subject: "Gone", Message: "func Gone removed at a.go:3 is still referenced"},
		{Check: checkRemovedUnchecked, Subject: "patch", Message: "the patch could not be read as text: 2 changed files that git takes for binary were not read, the names they remove are not checked"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestSourceFileGitTakesForBinaryIsReported(t *testing.T) {
	r := newTestRepo(t)
	r.write("a.go", "package a\n\nfunc Gone() {}\n")
	r.write("use.go", "package a\n\nfunc use() { Gone() }\n\x00")
	r.write("empty.py", "")
	r.write("vendor/x/v.go", "\x00\n")
	r.write("pic.png", "\x00\n")
	r.write("nested/deep/run.sh", "echo\n\x00\n")
	r.write("ok.yaml", "a: b\n")
	base := r.commit("base")
	r.write("a.go", "package a\n")
	head := r.commit("head")
	res := r.precheck(base, head, "")
	msg := "file git takes for binary, not searched: references to removed names in it are not checked"
	want := []string{
		tsv(checkRemovedUnchecked, "nested/deep/run.sh", 0, "nested/deep/run.sh", msg),
		tsv(checkRemovedUnchecked, "use.go", 0, "use.go", msg),
	}
	if res.code != exitFindings || !reflect.DeepEqual(res.lines(), want) {
		t.Errorf("code %d\n got %q\nwant %q", res.code, res.lines(), want)
	}
}

func TestBinaryFilesAreNotListedWhenNothingIsRemoved(t *testing.T) {
	r := newTestRepo(t)
	r.write("a.go", "package a\n\x00")
	base := r.commit("base")
	r.write("b.txt", "x\n")
	head := r.commit("head")
	if res := r.precheck(base, head, ""); res.code != exitClean {
		t.Fatalf("%+v", res)
	}
}

func TestSourceSuffixesAreTheLanguagesOfLangOf(t *testing.T) {
	for _, suffix := range sourceSuffixes {
		if langOf("dir/name"+suffix) == langAny {
			t.Errorf("%s is no language of langOf", suffix)
		}
	}
	for _, name := range []string{"x.txt", "x.md", "x.sh.sample", "x.gox"} {
		if langOf(name) != langAny {
			t.Errorf("%s has a language", name)
		}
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
		if err := g.configure(t.Context(), out); err != nil {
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
