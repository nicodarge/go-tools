package reviewverdict

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const oursURL = "git@github.com:nicodarge/ours.git"

// oursClone is a clone of a nicodarge repository on branch feat, pushed, with no verdict recorded.
func oursClone(t *testing.T) (w *world, work, tip string) {
	t.Helper()
	w = newWorld(t)
	work = w.repo("ours", oursURL)
	return w, work, w.run(work, "rev-parse", "HEAD")
}

func (w *world) checker() Checker { return Checker{Git: w.gitFunc} }

func TestCheck(t *testing.T) {
	clean := func(w *world, work, tip string) string { w.verdict(work, "feat", tip, "clean"); return "" }
	tests := []struct {
		name    string
		req     Request
		setup   func(w *world, work, tip string) string // returns the directory to run in; "" for work
		refused string
	}{
		{name: "a clean verdict for the pushed tip", setup: clean},
		{name: "no verdict at all", refused: "no pr-reviewer verdict is recorded for feat"},
		{name: "a verdict for another branch only", refused: "no pr-reviewer verdict is recorded for feat",
			setup: func(w *world, work, tip string) string { w.verdict(work, "other", tip, "clean"); return "" }},
		{name: "needs changes", refused: "was 'needs-changes'",
			setup: func(w *world, work, tip string) string { w.verdict(work, "feat", tip, "needs-changes"); return "" }},
		{name: "needs changes after clean", refused: "was 'needs-changes'",
			setup: func(w *world, work, tip string) string {
				w.verdict(work, "feat", tip, "clean")
				w.verdict(work, "feat", tip, "needs-changes")
				return ""
			}},
		{name: "clean after needs changes", setup: func(w *world, work, tip string) string {
			w.verdict(work, "feat", tip, "needs-changes")
			w.verdict(work, "feat", tip, "clean")
			return ""
		}},
		{name: "a verdict line with two fields", refused: "no pr-reviewer verdict is recorded for feat",
			setup: func(w *world, work, tip string) string {
				w.write(work+"/.git/pr-review-verdict", "feat "+tip+"\n")
				return ""
			}},
		{name: "clean for an older commit", refused: "last clean pr-reviewer verdict is for",
			setup: func(w *world, work, tip string) string {
				w.verdict(work, "feat", tip, "clean")
				w.write(work+"/f", "three")
				w.run(work, "commit", "-qam", "three")
				w.run(work, "push", "-q", "origin", "feat")
				return ""
			}},
		{name: "clean for a tip that is not pushed", refused: "is not what origin has",
			setup: func(w *world, work, _ string) string {
				w.write(work+"/f", "three")
				w.run(work, "commit", "-qam", "three")
				w.verdict(work, "feat", w.run(work, "rev-parse", "HEAD"), "clean")
				return ""
			}},
		{name: "a detached HEAD", refused: "detached HEAD",
			setup: func(w *world, work, _ string) string { w.run(work, "checkout", "-q", "--detach"); return "" }},
		{name: "the head of the reviewed branch", req: Request{Head: "feat", HeadSet: true},
			setup: func(w *world, work, tip string) string {
				w.verdict(work, "feat", tip, "clean")
				w.run(work, "checkout", "-q", "production")
				return ""
			}},
		{name: "the head of an unreviewed branch", req: Request{Head: "production", HeadSet: true},
			refused: "no pr-reviewer verdict is recorded for production", setup: clean},
		{name: "the head of a branch that does not exist", req: Request{Head: "nope", HeadSet: true},
			refused: "branch nope does not exist"},
		{name: "owner:branch of ours", req: Request{Head: "nicodarge:feat", HeadSet: true}, setup: clean},
		{name: "owner:branch in another case", req: Request{Head: "NicoDarge:feat", HeadSet: true}, setup: clean},
		{name: "owner:branch of a fork", req: Request{Head: "someone:feat", HeadSet: true}, refused: "fork"},
		{name: "a head that cannot be read", req: Request{HeadUnreadable: "the head is built at run time"},
			refused: "a nicodarge clone, but the head is built at run time"},
		{name: "a head that cannot be read, outside a clone", req: Request{HeadUnreadable: "x"},
			setup: func(w *world, _, _ string) string { return w.mkdir(w.tmp + "/plain") }},
		{name: "this repository", req: Request{Repo: "nicodarge/ours"}, setup: clean},
		{name: "this repository in another case", req: Request{Repo: "NicoDarge/Ours"}, setup: clean},
		{name: "another nicodarge repository", req: Request{Repo: "nicodarge/other"}, refused: "runs in the clone of nicodarge/ours"},
		{name: "a repository given as a URL", req: Request{Repo: "https://github.com/nicodarge/other"},
			refused: "runs in the clone of nicodarge/ours"},
		{name: "a repository with a .git suffix is not this one", req: Request{Repo: "nicodarge/ours.git"},
			refused: "runs in the clone of nicodarge/ours"},
		{name: "a repository of another owner", req: Request{Repo: "other/repo"}, setup: clean},
		{name: "a nicodarge repository named another way", req: Request{EnvRepo: true}, setup: clean},
		{name: "outside a clone, naming a nicodarge repository", req: Request{Repo: "nicodarge/ours"},
			refused: "outside a git clone",
			setup:   func(w *world, _, _ string) string { return w.mkdir(w.tmp + "/plain") }},
		{name: "outside a clone, naming a nicodarge repository another way", req: Request{EnvRepo: true},
			refused: "outside a git clone",
			setup:   func(w *world, _, _ string) string { return w.mkdir(w.tmp + "/plain") }},
		{name: "outside a clone, naming another repository", req: Request{Repo: "other/repo"},
			setup: func(w *world, _, _ string) string { return w.mkdir(w.tmp + "/plain") }},
		{name: "outside a clone, naming nothing",
			setup: func(w *world, _, _ string) string { return w.mkdir(w.tmp + "/plain") }},
		{name: "a clone of another owner, naming a nicodarge repository", req: Request{Repo: "nicodarge/ours"},
			refused: "are not a nicodarge repository",
			setup:   func(w *world, _, _ string) string { return w.repo("foreign", "https://github.com/other/foreign.git") }},
		{name: "a clone of another owner, naming nothing",
			setup: func(w *world, _, _ string) string { return w.repo("foreign", "https://github.com/other/foreign.git") }},
		{name: "a clone whose remote is a path to a clone of ours", refused: "no pr-reviewer verdict",
			setup: func(w *world, work, _ string) string {
				w.run("", "clone", "-q", work, w.tmp+"/mirror")
				return w.tmp + "/mirror"
			}},
		{name: "a pull request head that is the local tip", req: Request{What: "gh pr ready"}, setup: clean},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w, work, tip := oursClone(t)
			cwd := work
			if tc.setup != nil {
				if dir := tc.setup(w, work, tip); dir != "" {
					cwd = dir
				}
			}
			req := tc.req
			req.Cwd = cwd
			if req.What == "" {
				req.What = "gh pr create"
			}
			req.NamedText = "-R " + req.Repo
			got := w.checker().Check(req)
			if tc.refused == "" {
				if got != "" {
					t.Fatalf("refused: %s", got)
				}
				return
			}
			if !strings.Contains(got, tc.refused) {
				t.Fatalf("got %q, want a refusal containing %q", got, tc.refused)
			}
		})
	}
}

func TestCheckSpellsTheCallInTheRefusal(t *testing.T) {
	w, work, tip := oursClone(t)
	w.verdict(work, "feat", tip, "clean")
	got := w.checker().Check(Request{What: "gh api (opens or readies a pull request)", Cwd: work, Repo: "x/y",
		NamedText: "repository x/y"})
	if got != "" {
		t.Fatalf("a repository of another owner was refused: %s", got)
	}
	got = w.checker().Check(Request{What: "gh pr ready", Cwd: w.mkdir(w.tmp + "/plain"), Repo: "nicodarge/ours", NamedText: "-R nicodarge/ours"})
	want := "gh pr ready -R nicodarge/ours runs outside a git clone (" + w.tmp + "/plain); cd into the clone first."
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestCheckReadsThePinnedHead(t *testing.T) {
	w, work, tip := oursClone(t)
	w.verdict(work, "feat", tip, "clean")
	other := strings.Repeat("a", 40)
	tests := []struct {
		name    string
		branch  string
		tip     string
		refusal string
		slug    string
		refused string
	}{
		{name: "the head is the local tip", branch: "feat", tip: tip},
		{name: "the head is another commit", branch: "feat", tip: other, refused: "the pull request head is aaaaaaa but local feat is " + tip[:7]},
		{name: "the head is a branch that does not exist", branch: "nope", tip: tip, refused: "branch nope does not exist"},
		{name: "the head cannot be read", refusal: "gh pr ready 5: not readable.", refused: "gh pr ready 5: not readable."},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var slug string
			got := w.checker().Check(Request{What: "gh pr ready", Cwd: work, NamedText: "-R GH_REPO",
				PinnedHead: func(s string) (string, string, string) { slug = s; return tc.branch, tc.tip, tc.refusal }})
			if (tc.refused == "") != (got == "") || !strings.Contains(got, tc.refused) {
				t.Fatalf("got %q, want a refusal containing %q", got, tc.refused)
			}
			if slug != "nicodarge/ours" {
				t.Errorf("the pull request was looked up in %q, want the clone's repository", slug)
			}
		})
	}
	w.checker().Check(Request{What: "gh pr ready", Cwd: work, Repo: "NicoDarge/Ours", NamedText: "-R x",
		PinnedHead: func(s string) (string, string, string) {
			if s != "nicodarge/ours" {
				t.Errorf("the pull request was looked up in %q, want the repository the call names", s)
			}
			return "feat", tip, ""
		}})
}

func TestRepoSlug(t *testing.T) {
	for spec, want := range map[string]string{
		"nicodarge/ours":                        "nicodarge/ours",
		" NicoDarge/Ours/ ":                     "nicodarge/ours",
		"github.com/nicodarge/ours":             "nicodarge/ours",
		"https://github.com/nicodarge/ours":     "nicodarge/ours",
		"https://github.com/nicodarge/ours.git": "nicodarge/ours.git",
		"ours":                                  "",
		"":                                      "",
		"https://github.com/nicodarge/ours/pull/5": "pull/5",
	} {
		if got := RepoSlug(spec); got != want {
			t.Errorf("RepoSlug(%q) = %q, want %q", spec, got, want)
		}
	}
}

func TestOriginPattern(t *testing.T) {
	for url, want := range map[string]bool{
		"git@github.com:nicodarge/ours.git":              true,
		"https://github.com/nicodarge/ours":              true,
		"https://user@github.com/NicoDarge/Ours.git/":    true,
		"ssh://git@github.com/nicodarge/ours":            true,
		"https://github.com/other/ours":                  false,
		"https://github.com/nicodarge/ours/extra":        false,
		"https://evil.example/nicodarge/ours":            false,
		"https://github.com.evil.example/nicodarge/ours": false,
		"/srv/clone": false,
	} {
		if got := OriginPattern.MatchString(url); got != want {
			t.Errorf("OriginPattern(%q) = %v, want %v", url, got, want)
		}
	}
}

func TestOurRemotesPutsOriginFirstAndFollowsPaths(t *testing.T) {
	w, work, _ := oursClone(t)
	w.run(work, "remote", "add", "aaa", "https://github.com/nicodarge/zed.git")
	w.run(work, "remote", "add", "plain", "https://github.com/other/zed.git")
	got := w.checker().OurRemotes(work)
	want := []Remote{{Name: "origin", Slug: "nicodarge/ours"}, {Name: "aaa", Slug: "nicodarge/zed"}}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	w.run("", "clone", "-q", work, w.tmp+"/mirror")
	if got := w.checker().OurRemotes(w.tmp + "/mirror"); len(got) != 1 || got[0].Slug != "nicodarge/ours" || got[0].Name != "origin" {
		t.Fatalf("a clone of a clone: got %v", got)
	}
	if got := w.checker().OurRemotes(w.mkdir(w.tmp + "/plain")); got != nil {
		t.Fatalf("outside a clone: got %v", got)
	}
}

func TestVerdictsSplitsTheFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pr-review-verdict")
	if err := os.WriteFile(path, []byte("feat abc clean\r\n\nother \xff def needs-changes x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got := Checker{}.Verdicts(path)
	want := [][]string{{"feat", "abc", "clean"}, {}, {"other", "�", "def", "needs-changes", "x"}, {}}
	if len(got) != len(want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	for i := range want {
		if !slices.Equal(got[i], want[i]) {
			t.Errorf("line %d: got %q, want %q", i, got[i], want[i])
		}
	}
	if got := (Checker{}).Verdicts(path + ".none"); got != nil {
		t.Errorf("a missing file: got %q", got)
	}
}

func TestShort(t *testing.T) {
	for sha, want := range map[string]string{"": "", "abc": "abc", "abcdefg": "abcdefg", "abcdefgh": "abcdefg"} {
		if got := Short(sha); got != want {
			t.Errorf("Short(%q) = %q, want %q", sha, got, want)
		}
	}
}
