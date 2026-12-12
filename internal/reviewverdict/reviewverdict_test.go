package reviewverdict

import (
	"errors"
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

// fakeGH answers `gh api <path>` from a table and records the paths it was asked for.
type fakeGH struct {
	answers map[string]string
	code    int
	err     error
	asked   []string
}

func (f *fakeGH) run(_ string, args ...string) (string, int, error) {
	path := args[len(args)-1]
	f.asked = append(f.asked, strings.Join(args, " "))
	if f.err != nil {
		return "", 0, f.err
	}
	if out, ok := f.answers[path]; ok {
		return out, f.code, nil
	}
	return "", 1, nil
}

func headJSON(ref, sha, repo string) string {
	return `{"head":{"ref":"` + ref + `","sha":"` + sha + `","repo":{"full_name":"` + repo + `"}}}`
}

// baseJSON adds the base repository to a pull request's JSON, which the API always answers.
func baseJSON(pull, repo string) string {
	return strings.TrimSuffix(pull, "}") + `,"base":{"repo":{"full_name":"` + repo + `"}}}`
}

func TestCheckReadsTheHeadOfAReadiedPullRequest(t *testing.T) {
	w, work, tip := oursClone(t)
	w.verdict(work, "feat", tip, "clean")
	other := strings.Repeat("a", 40)
	one := headJSON("feat", tip, "nicodarge/ours")
	byBranch := "repos/{owner}/{repo}/pulls?state=open&per_page=2&head={owner}:feat"
	byOwnerBranch := "repos/{owner}/{repo}/pulls?state=open&per_page=2&head=nicodarge%3Afeat"
	named := "repos/nicodarge/ours/pulls?state=open&per_page=2&head=nicodarge%3Afeat"
	tests := []struct {
		name    string
		target  string
		repo    string
		path    string
		answer  string
		code    int
		err     error
		refused string
	}{
		{name: "a number", target: "5", path: "repos/{owner}/{repo}/pulls/5", answer: one},
		{name: "#number", target: "#5", path: "repos/{owner}/{repo}/pulls/5", answer: one},
		{name: "a URL", target: "https://github.com/nicodarge/ours/pull/5", path: "repos/nicodarge/ours/pulls/5", answer: one},
		{name: "a URL of another repository", target: "https://github.com/nicodarge/other/pull/5",
			path: "repos/nicodarge/other/pulls/5", answer: one, refused: "the pull request's head is in nicodarge/ours, not in nicodarge/other"},
		{name: "a branch", target: "feat", path: byBranch, answer: "[" + one + "]"},
		{name: "an owner:branch", target: "nicodarge:feat", path: byOwnerBranch, answer: "[" + one + "]"},
		{name: "a branch of the repository the call names", target: "feat", repo: "nicodarge/ours", path: named, answer: "[" + one + "]"},
		{name: "a base that is a remote of the clone", target: "5", path: "repos/{owner}/{repo}/pulls/5", answer: baseJSON(one, "nicodarge/ours")},
		{name: "a base in another case", target: "5", path: "repos/{owner}/{repo}/pulls/5", answer: baseJSON(one, "NicoDarge/Ours")},
		{name: "a base that is not a remote of the clone", target: "5", path: "repos/{owner}/{repo}/pulls/5",
			answer: baseJSON(headJSON("feat", tip, "nicodarge/other"), "nicodarge/other"), refused: "nicodarge/other, which gh resolved for this call and which is not a remote of this clone"},
		{name: "a head in a fork of the base", target: "5", path: "repos/{owner}/{repo}/pulls/5",
			answer: baseJSON(headJSON("feat", tip, "someone/ours"), "nicodarge/ours"), refused: "the pull request's head is in someone/ours, not in nicodarge/ours"},
		{name: "the repository the call names", target: "5", repo: "NicoDarge/Ours", path: "repos/nicodarge/ours/pulls/5", answer: one},
		{name: "the head of another commit", target: "5", path: "repos/{owner}/{repo}/pulls/5",
			answer: headJSON("feat", other, "nicodarge/ours"), refused: "gh pr ready 5: the pull request head is aaaaaaa but local feat is " + tip[:7]},
		{name: "a head in a fork", target: "5", path: "repos/{owner}/{repo}/pulls/5",
			answer: headJSON("feat", tip, "someone/ours"), refused: "gh pr ready 5: the pull request's head is in someone/ours, not in nicodarge/ours, and has no verdict here."},
		{name: "a head in the same repository in another case", target: "5", path: "repos/{owner}/{repo}/pulls/5",
			answer: headJSON("feat", tip, "NicoDarge/Ours")},
		{name: "a head with no branch", target: "5", path: "repos/{owner}/{repo}/pulls/5",
			answer: headJSON("", tip, "nicodarge/ours"), refused: "gh pr ready 5: the pull request's head branch could not be read."},
		{name: "a head with no commit", target: "5", path: "repos/{owner}/{repo}/pulls/5",
			answer: `{"head":{"ref":"feat","repo":{"full_name":"nicodarge/ours"}}}`, refused: "the pull request's head branch could not be read"},
		{name: "a head branch that is not local", target: "5", path: "repos/{owner}/{repo}/pulls/5",
			answer: headJSON("ghost", tip, "nicodarge/ours"), refused: "branch ghost does not exist"},
		{name: "not JSON", target: "5", path: "repos/{owner}/{repo}/pulls/5", answer: "<html>",
			refused: "gh pr ready 5: the pull request could not be read."},
		{name: "two pull requests for the branch", target: "feat", path: byBranch, answer: "[" + one + "," + one + "]",
			refused: "gh pr ready feat: the target does not name exactly one open pull request."},
		{name: "none", target: "feat", path: byBranch, answer: "[]", refused: "exactly one open pull request"},
		{name: "a gh that fails", target: "6", path: "x", refused: "gh pr ready 6: the pull request could not be read with gh api repos/{owner}/{repo}/pulls/6."},
		{name: "a gh that errors", target: "5", err: errors.New("gh timed out after 15s"),
			refused: "could not be read with gh api repos/{owner}/{repo}/pulls/5: gh timed out after 15s."},
		{name: "a gh that exits 1 with output", target: "5", path: "repos/{owner}/{repo}/pulls/5", answer: one, code: 1,
			refused: "could not be read with gh api"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gh := &fakeGH{answers: map[string]string{tc.path: tc.answer}, code: tc.code, err: tc.err}
			c := w.checker()
			c.GH = gh.run
			got := c.Check(Request{What: "gh pr ready", Cwd: work, Repo: tc.repo, NamedText: "-R " + tc.repo, Target: tc.target})
			if (tc.refused == "") != (got == "") || !strings.Contains(got, tc.refused) {
				t.Fatalf("got %q, want a refusal containing %q", got, tc.refused)
			}
			if len(gh.asked) != 1 || !strings.HasPrefix(gh.asked[0], "api ") {
				t.Errorf("gh was asked %q, want one `api <path>` call", gh.asked)
			}
		})
	}
	t.Run("no gh to read it with", func(t *testing.T) {
		got := w.checker().Check(Request{What: "gh pr ready", Cwd: work, NamedText: "-R GH_REPO", Target: "5"})
		if !strings.Contains(got, "no gh to read it with") {
			t.Fatalf("got %q", got)
		}
	})
	t.Run("no pull request is read for a call that names none", func(t *testing.T) {
		gh := &fakeGH{}
		c := w.checker()
		c.GH = gh.run
		if got := c.Check(Request{What: "gh pr ready", Cwd: work, NamedText: "-R GH_REPO"}); got != "" || len(gh.asked) != 0 {
			t.Fatalf("got %q, gh asked %q", got, gh.asked)
		}
	})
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

func TestCheckAgentRecord(t *testing.T) {
	line := func(tip string) string { return "feat " + tip + " clean\n" }
	tests := []struct {
		name    string
		req     Request
		setup   func(w *world, work, tip string) string // returns the directory to run in; "" for work
		refused string
	}{
		{name: "a clean record for the tip", setup: func(w *world, work, tip string) string { w.agentRecord(work, line(tip)); return "" }},
		{name: "a clean record for a tip that is not pushed", setup: func(w *world, work, _ string) string {
			w.write(work+"/f", "three")
			w.run(work, "commit", "-qam", "three")
			w.agentRecord(work, line(w.run(work, "rev-parse", "HEAD")))
			return ""
		}},
		{name: "a clean record for a tip pushed by URL only", setup: func(w *world, work, tip string) string {
			w.run(work, "update-ref", "-d", "refs/remotes/origin/feat")
			w.run(work, "config", "--unset", "branch.feat.remote")
			w.run(work, "config", "--unset", "branch.feat.merge")
			w.agentRecord(work, line(tip))
			return ""
		}},
		{name: "no record file", refused: "(last: \"none\")"},
		{name: "an empty record", refused: "(last: \"none\")", setup: func(w *world, work, _ string) string { w.agentRecord(work, ""); return "" }},
		{name: "the workstation record alone", refused: "no clean local review", setup: func(w *world, work, tip string) string {
			w.verdict(work, "feat", tip, "clean")
			return ""
		}},
		{name: "needs-changes", refused: "no clean local review", setup: func(w *world, work, tip string) string {
			w.agentRecord(work, "feat "+tip+" needs-changes\n")
			return ""
		}},
		{name: "needs-changes after clean", refused: "no clean local review", setup: func(w *world, work, tip string) string {
			w.agentRecord(work, line(tip)+"feat "+tip+" needs-changes\n")
			return ""
		}},
		{name: "clean after needs-changes", setup: func(w *world, work, tip string) string {
			w.agentRecord(work, "feat "+tip+" needs-changes\n"+line(tip))
			return ""
		}},
		{name: "clean for an older commit", refused: "no clean local review", setup: func(w *world, work, tip string) string {
			w.agentRecord(work, line(tip))
			w.write(work+"/f", "three")
			w.run(work, "commit", "-qam", "three")
			return ""
		}},
		{name: "a record of another branch", refused: "no clean local review", setup: func(w *world, work, tip string) string {
			w.agentRecord(work, "other "+tip+" clean\n")
			return ""
		}},
		{name: "a branch whose name starts with the reviewed one", refused: "no clean local review", setup: func(w *world, work, tip string) string {
			w.agentRecord(work, "feature "+tip+" clean\n")
			return ""
		}},
		{name: "a fourth field, which reviewed_clean does not accept", refused: "no clean local review",
			setup: func(w *world, work, tip string) string { w.agentRecord(work, "feat "+tip+" clean extra\n"); return "" }},
		{name: "a line ending in a carriage return", refused: "no clean local review",
			setup: func(w *world, work, tip string) string { w.agentRecord(work, "feat "+tip+" clean\r\n"); return "" }},
		{name: "a tab between the fields", refused: "no clean local review",
			setup: func(w *world, work, tip string) string { w.agentRecord(work, "feat\t"+tip+" clean\n"); return "" }},
		{name: "a leading blank on the line", refused: "no clean local review",
			setup: func(w *world, work, tip string) string { w.agentRecord(work, " "+line(tip)); return "" }},
		{name: "a short commit hash", refused: "no clean local review",
			setup: func(w *world, work, tip string) string { w.agentRecord(work, "feat "+tip[:8]+" clean\n"); return "" }},
		{name: "a clean line for another branch last does not hide this one", setup: func(w *world, work, tip string) string {
			w.agentRecord(work, line(tip)+"other "+tip+" needs-changes\n")
			return ""
		}},
		{name: "the head of the reviewed branch", req: Request{Head: "feat", HeadSet: true},
			setup: func(w *world, work, tip string) string {
				w.agentRecord(work, line(tip))
				w.run(work, "checkout", "-q", "production")
				return ""
			}},
		{name: "the head of an unreviewed branch", req: Request{Head: "production", HeadSet: true}, refused: "no clean local review",
			setup: func(w *world, work, tip string) string { w.agentRecord(work, line(tip)); return "" }},
		{name: "a detached HEAD", refused: "detached HEAD",
			setup: func(w *world, work, _ string) string { w.run(work, "checkout", "-q", "--detach"); return "" }},
		{name: "another nicodarge repository", req: Request{Repo: "nicodarge/other"}, refused: "runs in the clone of nicodarge/ours",
			setup: func(w *world, work, tip string) string { w.agentRecord(work, line(tip)); return "" }},
		{name: "a clone of another owner", refused: "", setup: func(w *world, _, _ string) string {
			return w.repo("foreign", "https://github.com/other/foreign.git")
		}},
		{name: "a linked worktree reads its own git directory", setup: func(w *world, work, tip string) string {
			tree := w.tmp + "/tree"
			w.run(work, "worktree", "add", "-q", "-b", "wt", tree, tip)
			w.write(w.run(tree, "rev-parse", "--absolute-git-dir")+"/"+AgentRecordFile, "wt "+tip+" clean\n")
			w.run(tree, "push", "-q", "origin", "wt")
			return tree
		}},
		{name: "a linked worktree with the record in the common directory only", refused: "no clean local review",
			setup: func(w *world, work, tip string) string {
				tree := w.tmp + "/tree"
				w.run(work, "worktree", "add", "-q", "-b", "wt", tree, tip)
				w.write(work+"/.git/"+AgentRecordFile, "wt "+tip+" clean\n")
				return tree
			}},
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
			req.Cwd, req.What = cwd, "gh pr create"
			req.NamedText = "-R " + req.Repo
			checker := w.checker()
			checker.Record = AgentRecord
			got := checker.Check(req)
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

func TestCheckWorkstationRecordIgnoresTheAgentRecord(t *testing.T) {
	w, work, tip := oursClone(t)
	w.agentRecord(work, "feat "+tip+" clean\n")
	got := w.checker().Check(Request{What: "gh pr create", Cwd: work})
	if !strings.Contains(got, "no pr-reviewer verdict is recorded for feat") {
		t.Fatalf("got %q", got)
	}
}
