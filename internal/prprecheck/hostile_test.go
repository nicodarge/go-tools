package prprecheck

import (
	"cmp"
	"errors"
	"os"
	"os/exec"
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
				want = append(want, tsv(checkRemovedUnchecked, "", 0, "binary-files", "1 source file git takes for binary was not searched (first: a.go): references to removed names are not checked"))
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
		{Check: checkRemovedUnchecked, Subject: "binary-files", Message: "1 source file git takes for binary was not searched (first: a.go): references to removed names are not checked"},
		oldGitFinding,
	}
	got := runWithGit(t, r, oldGitVersion, base, head, "")
	slices.SortFunc(got, func(a, b finding) int {
		return cmp.Or(strings.Compare(a.Check, b.Check), strings.Compare(a.Path, b.Path), strings.Compare(a.Subject, b.Subject))
	})
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

// patchTooLarge makes a change of two big binary files, named name1 and name2, and a removed Go
// name, and runs the checks with an output cap the patch read as text is over.
func patchTooLarge(t *testing.T, name1, name2 string) []finding {
	t.Helper()
	r := newTestRepo(t)
	r.write("a.go", "package a\n\nfunc Gone() {}\n")
	r.write("use.go", "package a\n\nfunc use() { Gone() }\n")
	r.write(name1, strings.Repeat("\x00one\n", 20000))
	r.write(name2, strings.Repeat("\x00two\n", 20000))
	base := r.commit("base")
	r.write("a.go", "package a\n")
	r.write(name1, strings.Repeat("\x00three\n", 20000))
	r.write(name2, strings.Repeat("\x00four\n", 20000))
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
	return got
}

func TestPatchTooLargeAsTextIsReadAsGitPrintsIt(t *testing.T) {
	referenced := finding{Check: checkRemovedReferenced, Path: "use.go", Line: 3, Subject: "Gone", Message: "func Gone removed at a.go:3 is still referenced"}
	got := patchTooLarge(t, "blob.py", "other.bin")
	want := []finding{
		referenced,
		{Check: checkRemovedUnchecked, Subject: "patch", Message: "the patch was over the output limit when read as text: 1 source file that git takes for binary was not read, the names they remove are not checked"},
		{Check: checkRemovedUnchecked, Subject: "binary-files", Message: "1 source file git takes for binary was not searched (first: blob.py): references to removed names are not checked"},
	}
	slices.SortFunc(got, func(a, b finding) int {
		return cmp.Or(strings.Compare(a.Check, b.Check), strings.Compare(a.Subject, b.Subject))
	})
	slices.SortFunc(want, func(a, b finding) int {
		return cmp.Or(strings.Compare(a.Check, b.Check), strings.Compare(a.Subject, b.Subject))
	})
	if !reflect.DeepEqual(got, want) {
		t.Errorf("one source file:\n got %+v\nwant %+v", got, want)
	}
	if other := patchTooLarge(t, "blob.bin", "other.png"); !reflect.DeepEqual(other, []finding{referenced}) {
		t.Errorf("files of no language: %+v", other)
	}
	got = patchTooLarge(t, "blob.py", "other.sh")
	if !slices.ContainsFunc(got, func(f finding) bool {
		return strings.Contains(f.Message, "2 source files that git takes for binary were not read")
	}) {
		t.Errorf("two source files: %+v", got)
	}
}

const realGitEnv = "PRPRECHECK_TEST_REAL_GIT"

// TestMain turns the test binary, linked as `git`, into a git that exits 3 on a `diff --text` and
// is the real one otherwise.
func TestMain(m *testing.M) {
	if filepath.Base(os.Args[0]) == "git" {
		args := os.Args[1:]
		if slices.Contains(args, "--text") {
			os.Exit(3)
		}
		cmd := &exec.Cmd{Path: os.Getenv(realGitEnv), Args: append([]string{"git"}, args...), Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr}
		if err := cmd.Run(); err != nil {
			var exit *exec.ExitError
			if errors.As(err, &exit) {
				os.Exit(exit.ExitCode())
			}
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// textPatchFails runs the checks with a git that exits 3 on a `diff --text`, on a change that
// removes a Go name and, when binary is not empty, changes a file of that name git takes for binary.
func textPatchFails(t *testing.T, binary string) []finding {
	t.Helper()
	r := newTestRepo(t)
	r.write("a.go", "package a\n\nfunc Gone() {}\n")
	r.write("use.go", "package a\n\nfunc use() { Gone() }\n")
	if binary != "" {
		r.write(binary, "\x00one\n")
	}
	base := r.commit("base")
	r.write("a.go", "package a\n")
	if binary != "" {
		r.write(binary, "\x00two\n")
	}
	head := r.commit("head")
	g, err := openRepo(r.dir)
	if err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(t.TempDir(), "git")
	if err = os.Symlink(self, script); err != nil {
		t.Fatal(err)
	}
	t.Setenv(realGitEnv, g.bin)
	g.bin = script
	if err = g.prepare(t.Context()); err != nil {
		t.Fatal(err)
	}
	got, err := runChecks(t.Context(), g, base, head, "")
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestGitFailingOnTheTextPatchIsReported(t *testing.T) {
	referenced := finding{Check: checkRemovedReferenced, Path: "use.go", Line: 3, Subject: "Gone", Message: "func Gone removed at a.go:3 is still referenced"}
	got := textPatchFails(t, "")
	want := []finding{
		referenced,
		{Check: checkRemovedUnchecked, Subject: "patch", Message: "git failed (exit 3) to print the patch as text: it was read as git prints it, and none of its source files is one that git takes for binary"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("no binary source file:\n got %+v\nwant %+v", got, want)
	}
	got = textPatchFails(t, "blob.py")
	want = []finding{
		referenced,
		{Check: checkRemovedUnchecked, Subject: "patch", Message: "git failed (exit 3) to print the patch as text: 1 source file that git takes for binary was not read, the names they remove are not checked"},
		{Check: checkRemovedUnchecked, Subject: "binary-files", Message: "1 source file git takes for binary was not searched (first: blob.py): references to removed names are not checked"},
	}
	slices.SortFunc(got, func(a, b finding) int {
		return cmp.Or(strings.Compare(a.Check, b.Check), strings.Compare(a.Subject, b.Subject))
	})
	slices.SortFunc(want, func(a, b finding) int {
		return cmp.Or(strings.Compare(a.Check, b.Check), strings.Compare(a.Subject, b.Subject))
	})
	if !reflect.DeepEqual(got, want) {
		t.Errorf("one binary source file:\n got %+v\nwant %+v", got, want)
	}
}

func TestEverySourceSuffixIsALanguage(t *testing.T) {
	for _, suffix := range sourceSuffixes {
		if langOf("dir/x"+suffix) == langAny {
			t.Errorf("%s", suffix)
		}
	}
}

func TestEmptyTreeIdIsChecked(t *testing.T) {
	for _, out := range []string{"", "fatal: x", "4b825dc642cb6eb9a060e54bf8d69288fbee490", "4B825DC642CB6EB9A060E54BF8D69288FBEE4904"} {
		if src, gap := adoptEmptyTree(out); src != "" || gap != attrGapNoTree {
			t.Errorf("%q: %q, %q", out, src, gap)
		}
	}
	if src, gap := adoptEmptyTree("4b825dc642cb6eb9a060e54bf8d69288fbee4904\n"); src == "" || gap != "" {
		t.Errorf("valid id: %q, %q", src, gap)
	}
}

func TestSourceFileGitTakesForBinaryIsReported(t *testing.T) {
	r := newTestRepo(t)
	r.write("a.go", "package a\n\nfunc Gone() {}\n")
	r.write("use.go", "package a\n\nfunc use() { Gone() }\n\x00")
	r.write("empty.py", "")
	r.write("vendor/x/v.go", "\x00\n")
	r.write("pic.png", "\x00\n")
	r.write("notes.txt", "x\x00y\n")
	r.write("nested/deep/run.sh", "echo\n\x00\n")
	r.write("ok.yaml", "a: b\n")
	base := r.commit("base")
	r.write("a.go", "package a\n")
	head := r.commit("head")
	res := r.precheck(base, head, "")
	want := []string{tsv(checkRemovedUnchecked, "", 0, "binary-files", "2 source files git takes for binary were not searched (first: nested/deep/run.sh): references to removed names are not checked")}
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
