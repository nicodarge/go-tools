package prprecheck

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

func topOf(names ...string) func(string) bool {
	return func(s string) bool { return slices.Contains(names, s) }
}

func TestNormalizeToken(t *testing.T) {
	top := topOf("cmd", "internal", "modules", ".github")
	accepted := map[string]string{
		"cmd/pr-precheck":         "cmd/pr-precheck",
		"cmd/pr-precheck/":        "cmd/pr-precheck",
		"./README.md":             "README.md",
		"internal/x/main.go:12":   "internal/x/main.go",
		"internal/x/main.go#L3":   "internal/x/main.go",
		"internal/x/main.go:3-9":  "internal/x/main.go",
		"scripts/pr-review.sh":    "scripts/pr-review.sh",
		".github/workflows/a.yml": ".github/workflows/a.yml",
		"go.mod":                  "go.mod",
		"other/dir/file.yaml":     "other/dir/file.yaml",
	}
	for raw, want := range accepted {
		if got, ok := normalizeToken(raw, top); !ok || got != want {
			t.Errorf("normalizeToken(%q) = %q, %v; want %q", raw, got, ok, want)
		}
	}
	refused := []string{
		"", "and/or", "yes/no", "TCP/UDP", "1/2", "foo/bar", "/etc/ssh/sshd_config", "~/x.go", "../x.go",
		"cmd/../x", "a//b.go", "git commit -m", "$HOME/x.go", "*.go", "cmd/*", "https://x.io/a.go",
		"github.com/foo/bar.go", "foo::bar", "--flag", "v1.2.3", "Node.js", "example.com", "main", "x\ny.go",
		"cmd/<tool>", "{a,b}/c.go", ".gitignore", "a;b.go",
	}
	for _, raw := range refused {
		if got, ok := normalizeToken(raw, top); ok {
			t.Errorf("normalizeToken(%q) = %q, accepted", raw, got)
		}
	}
}

func TestParseBodyFindsOnlyChangesSections(t *testing.T) {
	top := topOf("cmd", "docs")
	body := strings.Join([]string{
		"## Summary",
		"- touches `cmd/summary-only`",
		"",
		"## Changes",
		"- `cmd/a`: new tool",
		"  continued on `docs/a.md`",
		"* second `README.md` and `and/or`",
		"1. numbered `cmd/b`",
		"```",
		"- `cmd/in-fence`",
		"```",
		"<!-- - `cmd/in-comment` -->",
		"",
		"## Test plan",
		"- [ ] run `cmd/test-plan`",
		"",
		"**What changed**",
		"- `docs/c.md`",
		"",
		"**Other**",
		"- `docs/not-in-section.md`",
	}, "\n")
	info := parseBody(body, top)
	var got [][]string
	for _, it := range info.Items {
		got = append(got, it.Tokens)
	}
	want := [][]string{{"cmd/a", "docs/a.md"}, {"README.md"}, {"cmd/b"}, {"docs/c.md"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("tokens per item = %v, want %v", got, want)
	}
}

func TestParseBodyHeadingVariants(t *testing.T) {
	for _, h := range []string{"## What", "### Changes", "**Changes**", "Changes:", "## Files changed", "## What changed"} {
		info := parseBody(h+"\n\n- `cmd/a`\n", topOf("cmd"))
		if len(info.Items) != 1 {
			t.Errorf("%q: items = %+v", h, info.Items)
		}
	}
	for _, h := range []string{"## Why", "## Change log", "## Test plan", "Changes to the tests are listed below"} {
		if info := parseBody(h+"\n\n- `cmd/a`\n", topOf("cmd")); len(info.Items) != 0 {
			t.Errorf("%q: items = %+v", h, info.Items)
		}
	}
}

func TestParseBodyWithoutChangesList(t *testing.T) {
	info := parseBody("Fixes the thing in `cmd/a`.\n\n- a bullet about `cmd/b`\n", topOf("cmd"))
	if len(info.Items) != 0 {
		t.Fatalf("items = %+v", info.Items)
	}
	if got := checkBody(info, changeSet{Changed: []string{"x.go"}, Touched: []string{"x.go"}}, nil); got != nil {
		t.Fatalf("findings = %+v", got)
	}
}

func bodyFindings(body string, touched, changed, tree []string) []string {
	return bodyFindingsOld(body, touched, changed, nil, tree)
}

func bodyFindingsOld(body string, touched, changed []string, oldOf map[string]string, tree []string) []string {
	info := parseBody(body, topOf("cmd", "internal", "docs", "modules"))
	var out []string
	for _, f := range checkBody(info, changeSet{Changed: changed, Touched: touched, OldOf: oldOf}, tree) {
		out = append(out, f.Check+" "+f.Path+" "+f.Message)
	}
	return out
}

func TestCheckBodyNamedButUntouched(t *testing.T) {
	tree := []string{"cmd/a/main.go", "docs/guide.md", "README.md"}
	body := "## Changes\n- `cmd/a`: tool\n- `docs/guide.md`: doc\n- `docs/missing.md`: new doc\n"
	got := bodyFindings(body, []string{"cmd/a/main.go"}, []string{"cmd/a/main.go"}, tree)
	want := []string{
		"body-names-untouched docs/guide.md named in the Changes list but not touched by the diff (exists unchanged)",
		"body-names-untouched docs/missing.md named in the Changes list but not touched by the diff (not in the tree)",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}

func TestCheckBodyTokenMatching(t *testing.T) {
	touched := []string{"internal/pkg/foo.go", "modules/gr_x/manifests/init.pp", "README.md"}
	body := "## Changes\n- `internal/pkg` and `pkg/foo.go` and `foo.go`\n- `modules/gr_x`\n- `README.md`\n"
	if got := bodyFindings(body, touched, touched, touched); got != nil {
		t.Fatalf("findings = %q", got)
	}
}

func TestCheckBodySkipsNegationsAndReferences(t *testing.T) {
	tree := []string{"docs/guide.md", "cmd/x/main.go", "cfg/app.yaml"}
	body := strings.Join([]string{
		"## Changes",
		"- `docs/guide.md` is unchanged",
		"- does not touch `cmd/x`",
		"- reads its defaults from `cfg/app.yaml`",
		"- a follow-up will update `docs/other.md`",
		"- see `docs/guide.md`",
	}, "\n")
	got := bodyFindings(body, []string{"a.go"}, nil, tree)
	if len(got) != 0 {
		t.Fatalf("findings = %q", got)
	}
}

func TestCheckBodyReferenceVerbDoesNotHideAMissingFile(t *testing.T) {
	body := "## Changes\n- uses `docs/new.md`\n"
	got := bodyFindings(body, []string{"a.go"}, nil, []string{"a.go"})
	if len(got) != 1 || !strings.Contains(got[0], "not in the tree") {
		t.Fatalf("findings = %q", got)
	}
}

func TestCheckBodyChangedButUnmentioned(t *testing.T) {
	changed := []string{
		"cmd/a/main.go", "cmd/a/main_test.go", "go.sum", "internal/x/testdata/in.txt",
		"docs/guide.md", "scripts/run.sh", "internal/y/y.go",
	}
	body := "## Changes\n- `cmd/a`: tool\n\nAlso edited run.sh and docs/guide.md.\n"
	got := bodyFindings(body, changed, changed, changed)
	want := []string{"diff-unmentioned internal/y/y.go changed by the diff but never mentioned in the body"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}

func TestCheckBodyMentionBoundaries(t *testing.T) {
	cases := []struct {
		text, file string
		want       bool
	}{
		{"edit main.go now", "cmd/a/main.go", true},
		{"edit cmd/a/main.go", "cmd/a/main.go", true},
		{"edit domain.go", "cmd/a/main.go", false},
		{"edit main.gox", "cmd/a/main.go", false},
		{"edit my-main.go", "cmd/a/main.go", false},
		{"main.go", "main.go", true},
		{"edited main.go. Then", "cmd/a/main.go", true},
		{"edited main.go.bak", "cmd/a/main.go", false},
	}
	for _, c := range cases {
		if got := mentions(c.text, c.file); got != c.want {
			t.Errorf("mentions(%q, %q) = %v", c.text, c.file, got)
		}
	}
}

func TestCheckBodyReverseNeedsPathsAndASmallDiff(t *testing.T) {
	changed := []string{"a.go", "b.go"}
	if got := bodyFindings("## Changes\n- refactor the parser\n", changed, changed, changed); got != nil {
		t.Errorf("prose list: %q", got)
	}
	many := make([]string, maxBodyChanged+1)
	for i := range many {
		many[i] = "pkg/f" + strings.Repeat("x", i) + ".go"
	}
	want := []string{
		"body-names-untouched docs/g.md named in the Changes list but not touched by the diff (not in the tree)",
		"body-unchecked  the diff changes 51 files, over 50: the files it changes were not compared with the body",
	}
	if got := bodyFindings("## Changes\n- `docs/g.md`\n", many, many, many); !reflect.DeepEqual(got, want) {
		t.Errorf("large diff: got %q\nwant %q", got, want)
	}
	if got := bodyFindings("## Changes\n- refactor the parser\n", many, many, many); got != nil {
		t.Errorf("large diff, prose list: %q", got)
	}
}

func TestCheckBodyNegationAppliesToItsClause(t *testing.T) {
	tree := []string{"cmd/a/main.go", "docs/guide.md", "docs/other.md", "README.md"}
	touched := []string{"cmd/a/main.go"}
	cases := []struct {
		body string
		want []string
	}{
		{"## Changes\n- `docs/guide.md` is unchanged; `docs/other.md` is updated\n", []string{"docs/other.md"}},
		{"## Changes\n- `docs/guide.md` is left alone, but `docs/other.md` is rewritten\n", []string{"docs/other.md"}},
		{"## Changes\n- `docs/guide.md` does not change. `docs/other.md` changes.\n", []string{"docs/other.md"}},
		{"## Changes\n- `docs/guide.md` is unchanged\n", nil},
		{"## Changes\n- `docs/guide.md` is unchanged, `docs/other.md` too\n", nil},
		{"## Changes\n- reads `docs/guide.md`; `docs/other.md` is rewritten\n", []string{"docs/other.md"}},
	}
	for _, c := range cases {
		var got []string
		for _, f := range bodyFindings(c.body, touched, touched, tree) {
			if fields := strings.Fields(f); fields[0] == checkBodyUntouched {
				got = append(got, fields[1])
			}
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q: got %q, want %q", c.body, got, c.want)
		}
	}
}

func TestCheckBodyReferenceWordIsOneOfTheClauseNotOfAFileName(t *testing.T) {
	tree := []string{"cmd/a/main.go", "use.go", "internal/use.go", "from/x.go", "docs/guide.md", "docs/see-also.md", "docs/use-case.md", "docs/from.md", "scripts/still.sh"}
	touched := []string{"cmd/a/main.go"}
	cases := []struct {
		body string
		want []string
	}{
		{"## Changes\n- `use.go`: rewritten\n", []string{"use.go"}},
		{"## Changes\n- `internal/use.go` is rewritten\n", []string{"internal/use.go"}},
		{"## Changes\n- `from/x.go` is rewritten\n", []string{"from/x.go"}},
		{"## Changes\n- `docs/see-also.md` is rewritten\n", []string{"docs/see-also.md"}},
		{"## Changes\n- `scripts/still.sh` is rewritten\n", []string{"scripts/still.sh"}},
		{"## Changes\n- `docs/guide.md` documents use.go\n", []string{"docs/guide.md"}},
		{"## Changes\n- `docs/guide.md` documents internal/use.go and from/x.go\n", []string{"docs/guide.md"}},
		{"## Changes\n- `docs/guide.md` documents use-case.md\n", []string{"docs/guide.md"}},
		{"## Changes\n- `docs/guide.md` documents a/b/use and x.use\n", []string{"docs/guide.md"}},
		{"## Changes\n- `docs/guide.md` documents a/b/c-use\n", []string{"docs/guide.md"}},
		{"## Changes\n- `docs/guide.md` renames `see` to x\n", []string{"docs/guide.md"}},
		{"## Changes\n- `docs/guide.md` documents the use-case\n", nil},
		{"## Changes\n- `docs/guide.md` documents a re-use of x\n", nil},
		{"## Changes\n- `docs/guide.md` documents the read/write split\n", nil},
		{"## Changes\n- `docs/guide.md` holds the text use.\n", nil},
		{"## Changes\n- reads `docs/guide.md`\n", nil},
		{"## Changes\n- `docs/guide.md` is read by `cmd/a`, see.\n", nil},
		{"## Changes\n- `use.go` still reads `docs/guide.md`\n", nil},
		{"## Changes\n- the parser uses `docs/guide.md` for use.go\n", nil},
		{"## Changes\n- See `docs/guide.md`.\n", nil},
		{"## Changes\n- `docs/guide.md` (see below)\n", nil},
		{"## Changes\n- `docs/use-case.md` is from the same family\n", nil},
		{"## Changes\n- `docs/from.md` is used by `cmd/a`\n", nil},
	}
	for _, c := range cases {
		var got []string
		for _, f := range bodyFindings(c.body, touched, touched, tree) {
			if fields := strings.Fields(f); fields[0] == checkBodyUntouched {
				got = append(got, fields[1])
			}
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q: got %q, want %q", c.body, got, c.want)
		}
	}
}

func TestCheckBodyNegationIsOneOfTheClauseNotOfAFileName(t *testing.T) {
	tree := []string{"cmd/a/main.go", "later.go", "without.go", "cmd/except/main.go", "docs/never.md", "docs/follow-up.md", "docs/guide.md", "docs/unchanged-notes.md"}
	touched := []string{"cmd/a/main.go"}
	cases := []struct {
		body string
		want []string
	}{
		{"## Changes\n- `later.go`: rewritten\n", []string{"later.go"}},
		{"## Changes\n- `without.go` is rewritten\n", []string{"without.go"}},
		{"## Changes\n- `cmd/except/main.go` is rewritten\n", []string{"cmd/except/main.go"}},
		{"## Changes\n- `docs/never.md` is rewritten\n", []string{"docs/never.md"}},
		{"## Changes\n- `docs/follow-up.md` is rewritten\n", []string{"docs/follow-up.md"}},
		{"## Changes\n- `docs/unchanged-notes.md` is rewritten\n", []string{"docs/unchanged-notes.md"}},
		{"## Changes\n- `docs/guide.md` documents without.go\n", []string{"docs/guide.md"}},
		{"## Changes\n- `docs/guide.md` documents later.go and cmd/except/main.go\n", []string{"docs/guide.md"}},
		{"## Changes\n- `docs/guide.md` is rewritten, never-ending.md\n", []string{"docs/guide.md"}},
		{"## Changes\n- `docs/guide.md` adds `unchanged`\n", []string{"docs/guide.md"}},
		{"## Changes\n- `docs/guide.md` is rewritten, never-ending\n", nil},
		{"## Changes\n- `docs/guide.md` is unchanged/untouched\n", nil},
		{"## Changes\n- `docs/guide.md` does not/never change\n", nil},
		{"## Changes\n- `docs/guide.md` is left alone, but `later.go` is rewritten\n", []string{"later.go"}},
		{"## Changes\n- `docs/guide.md` is unchanged\n", nil},
		{"## Changes\n- `docs/guide.md` is not touched\n", nil},
		{"## Changes\n- `docs/guide.md` is for later.\n", nil},
		{"## Changes\n- `docs/guide.md` is a follow-up\n", nil},
		{"## Changes\n- `docs/guide.md` does not change\n", nil},
		{"## Changes\n- `docs/guide.md` doesn't change\n", nil},
		{"## Changes\n- `docs/guide.md` is rewritten without `later.go`\n", nil},
	}
	for _, c := range cases {
		var got []string
		for _, f := range bodyFindings(c.body, touched, touched, tree) {
			if fields := strings.Fields(f); fields[0] == checkBodyUntouched {
				got = append(got, fields[1])
			}
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q: got %q, want %q", c.body, got, c.want)
		}
	}
}

func TestHasWord(t *testing.T) {
	cases := []struct {
		text string
		want bool
	}{
		{"holds the text use.", true},
		{"holds use. and more", true},
		{"use", true},
		{"use.go", false},
		{"x.use", false},
		{"holds x.use.", false},
		{"a/b/use", false},
		{"a/b/c-use", false},
		{"use-case.md", false},
		{"a/use", true},
		{"re-use", true},
		{"use-case", true},
		{"(see below)", true},
		{"the use, then", true},
		{"renames `see` to x", false},
		{"is see/use.", true},
		{"a/b/c\tuse/y", true},
		{"a/b/c\nuse/y", true},
	}
	for _, c := range cases {
		if got := hasWord(referenceWordRe, c.text); got != c.want {
			t.Errorf("%q: got %v, want %v", c.text, got, c.want)
		}
	}
}

func TestCheckBodyRenameCountsBothPaths(t *testing.T) {
	touched := []string{"old/name.go", "new/name.go"}
	changed := []string{"new/name.go"}
	got := bodyFindingsOld("## Changes\n- renamed `old/name.go`\n", touched, changed,
		map[string]string{"new/name.go": "old/name.go"}, []string{"new/name.go"})
	if got != nil {
		t.Fatalf("findings = %q", got)
	}
}

func TestCheckBodyConsumersAndStillReadExistingFiles(t *testing.T) {
	tree := []string{"docs/guide.md", "cfg/app.yaml"}
	body := "## Changes\n- the consumers of `docs/guide.md` keep working\n- `cfg/app.yaml` still holds the defaults\n"
	if got := bodyFindings(body, []string{"a.go"}, nil, tree); got != nil {
		t.Fatalf("findings = %q", got)
	}
}

func TestCheckBodyScriptTestsAndChecksAreNotRequired(t *testing.T) {
	changed := []string{"cmd/a/main.go", "scripts/test-run.sh", "scripts/check-run.py", "scripts/run.sh", "scripts/test_x.py", "scripts/check-run.md"}
	got := bodyFindings("## Changes\n- `cmd/a`: tool\n", changed, changed, changed)
	want := []string{
		"diff-unmentioned scripts/run.sh changed by the diff but never mentioned in the body",
		"diff-unmentioned scripts/check-run.md changed by the diff but never mentioned in the body",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}
