package claudegitshim

import (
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

func gateShim(w *world, cwd string, answers map[string]string, env ...string) *Shim {
	run := &scriptedRun{answers: answers}
	s := w.shim(cwd, env...)
	s.Run = run.run
	return s
}

func TestPullRequestGate(t *testing.T) {
	tests := []struct {
		name    string
		args    string
		env     []string
		setup   func(w *world, work, tip string) string // returns the directory to run in; "" for work
		refused string
	}{
		{name: "a clean verdict for the pushed tip", args: "pr create --title t",
			setup: func(w *world, work, tip string) string { w.verdict(work, "feat", tip, "clean"); return "" }},
		{name: "new is an alias of create", args: "pr new",
			setup: func(w *world, work, tip string) string { w.verdict(work, "feat", tip, "clean"); return "" }},
		{name: "no verdict at all", args: "pr create", refused: "no pr-reviewer verdict is recorded for feat"},
		{name: "a verdict for another branch only", args: "pr create", refused: "no pr-reviewer verdict is recorded for feat",
			setup: func(w *world, work, tip string) string { w.verdict(work, "other", tip, "clean"); return "" }},
		{name: "needs changes", args: "pr create", refused: "was 'needs-changes'",
			setup: func(w *world, work, tip string) string { w.verdict(work, "feat", tip, "needs-changes"); return "" }},
		{name: "needs changes after clean", args: "pr create", refused: "was 'needs-changes'",
			setup: func(w *world, work, tip string) string {
				w.verdict(work, "feat", tip, "clean")
				w.verdict(work, "feat", tip, "needs-changes")
				return ""
			}},
		{name: "clean for an older commit", args: "pr create", refused: "last clean pr-reviewer verdict is for",
			setup: func(w *world, work, tip string) string {
				w.verdict(work, "feat", tip, "clean")
				w.write(work+"/f", "three")
				w.run(work, "commit", "-qam", "three")
				w.run(work, "push", "-q", "origin", "feat")
				return ""
			}},
		{name: "clean for a tip that is not pushed", args: "pr create", refused: "is not what origin has",
			setup: func(w *world, work, _ string) string {
				w.write(work+"/f", "three")
				w.run(work, "commit", "-qam", "three")
				w.verdict(work, "feat", w.run(work, "rev-parse", "HEAD"), "clean")
				return ""
			}},
		{name: "a detached HEAD", args: "pr create", refused: "detached HEAD",
			setup: func(w *world, work, _ string) string { w.run(work, "checkout", "-q", "--detach"); return "" }},
		{name: "--head of the reviewed branch", args: "pr create --head feat",
			setup: func(w *world, work, tip string) string {
				w.verdict(work, "feat", tip, "clean")
				w.run(work, "checkout", "-q", "production")
				return ""
			}},
		{name: "--head of an unreviewed branch", args: "pr create -H production", refused: "no pr-reviewer verdict is recorded for production",
			setup: func(w *world, work, tip string) string { w.verdict(work, "feat", tip, "clean"); return "" }},
		{name: "--head of a branch that does not exist", args: "pr create --head nope", refused: "branch nope does not exist"},
		{name: "--head owner:branch of ours", args: "pr create --head nicodarge:feat",
			setup: func(w *world, work, tip string) string { w.verdict(work, "feat", tip, "clean"); return "" }},
		{name: "--head owner:branch of a fork", args: "pr create --head someone:feat", refused: "fork"},
		{name: "-R of this repository", args: "pr create -R nicodarge/ours",
			setup: func(w *world, work, tip string) string { w.verdict(work, "feat", tip, "clean"); return "" }},
		{name: "-R of another nicodarge repository", args: "pr create -R nicodarge/other", refused: "runs in the clone of nicodarge/ours"},
		{name: "-R given as a URL", args: "pr create -R https://github.com/nicodarge/other", refused: "runs in the clone of nicodarge/ours"},
		{name: "GH_REPO of another nicodarge repository", args: "pr create", env: []string{"GH_REPO=nicodarge/other"},
			refused: "runs in the clone of nicodarge/ours"},
		{name: "-R wins over GH_REPO", args: "pr create -R nicodarge/ours", env: []string{"GH_REPO=nicodarge/other"},
			setup: func(w *world, work, tip string) string { w.verdict(work, "feat", tip, "clean"); return "" }},
		{name: "outside a clone, naming a nicodarge repository", args: "pr create -R nicodarge/ours", refused: "outside a git clone",
			setup: func(w *world, _, _ string) string { return w.mkdir(w.tmp + "/plain") }},
		{name: "outside a clone, naming another repository", args: "pr create -R other/repo",
			setup: func(w *world, _, _ string) string { return w.mkdir(w.tmp + "/plain") }},
		{name: "outside a clone, naming nothing", args: "pr create",
			setup: func(w *world, _, _ string) string { return w.mkdir(w.tmp + "/plain") }},
		{name: "a clone of another owner, naming a nicodarge repository", args: "pr create -R nicodarge/ours",
			refused: "are not a nicodarge repository",
			setup:   func(w *world, _, _ string) string { return w.repo("foreign", "https://github.com/other/foreign.git") }},
		{name: "a clone of another owner, naming nothing", args: "pr create",
			setup: func(w *world, _, _ string) string { return w.repo("foreign", "https://github.com/other/foreign.git") }},
		{name: "a clone whose remote is a path to a clone of ours", args: "pr create", refused: "no pr-reviewer verdict",
			setup: func(w *world, work, _ string) string {
				w.run("", "clone", "-q", work, w.tmp+"/mirror")
				return w.tmp + "/mirror"
			}},
		{name: "ready of the current branch", args: "pr ready",
			setup: func(w *world, work, tip string) string { w.verdict(work, "feat", tip, "clean"); return "" }},
		{name: "ready of the current branch, unreviewed", args: "pr ready", refused: "gh pr ready: no pr-reviewer verdict"},
		{name: "ready --undo needs no verdict", args: "pr ready --undo"},
		{name: "ready --undo of a pull request", args: "pr ready 5 --undo"},
		{name: "ready of a number", args: "pr ready 5",
			setup: func(w *world, work, tip string) string { w.verdict(work, "feat", tip, "clean"); return "" }},
		{name: "ready of a number, unreviewed", args: "pr ready 5", refused: "no pr-reviewer verdict is recorded for feat"},
		{name: "ready of #number", args: "pr ready #5",
			setup: func(w *world, work, tip string) string { w.verdict(work, "feat", tip, "clean"); return "" }},
		{name: "ready of a URL", args: "pr ready https://github.com/nicodarge/ours/pull/5",
			setup: func(w *world, work, tip string) string { w.verdict(work, "feat", tip, "clean"); return "" }},
		{name: "ready of a branch", args: "pr ready feat",
			setup: func(w *world, work, tip string) string { w.verdict(work, "feat", tip, "clean"); return "" }},
		{name: "ready of a number that is not readable", args: "pr ready 6", refused: "could not be read"},
		{name: "ready of two", args: "pr ready 5 6", refused: "more than one"},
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
			head := `{"head":{"ref":"feat","sha":"` + tip + `","repo":{"full_name":"nicodarge/ours"}}}`
			answers := map[string]string{
				"api repos/nicodarge/ours/pulls/5":                                           head,
				"api repos/nicodarge/ours/pulls?state=open&per_page=2&head=nicodarge%3Afeat": "[" + head + "]",
			}
			s := gateShim(w, cwd, answers, tc.env...)
			got := s.decideGh(splitArgs(tc.args))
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

func TestPullRequestGateReadsTheHeadOfAReadiedPullRequest(t *testing.T) {
	w, work, tip := oursClone(t)
	w.verdict(work, "feat", tip, "clean")
	other := strings.Repeat("a", 40)
	tests := []struct {
		name    string
		answer  string
		refused string
	}{
		{"the head of another commit", `{"head":{"ref":"feat","sha":"` + other + `","repo":{"full_name":"nicodarge/ours"}}}`, "the pull request head is"},
		{"a head in a fork", `{"head":{"ref":"feat","sha":"` + tip + `","repo":{"full_name":"someone/ours"}}}`, "has no verdict here"},
		{"a head with no branch", `{"head":{"ref":"","sha":"` + tip + `","repo":{"full_name":"nicodarge/ours"}}}`, "could not be read"},
		{"not JSON", `<html>`, "could not be read"},
		{"a head that matches", `{"head":{"ref":"feat","sha":"` + tip + `","repo":{"full_name":"NicoDarge/Ours"}}}`, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := gateShim(w, work, map[string]string{"api repos/nicodarge/ours/pulls/5": tc.answer})
			got := s.decideGh(splitArgs("pr ready 5"))
			if (tc.refused == "") != (got == "") || !strings.Contains(got, tc.refused) {
				t.Fatalf("got %q, want a refusal containing %q", got, tc.refused)
			}
		})
	}
}

func TestPullRequestGateReadsTheBranchTargetThroughRest(t *testing.T) {
	w, work, tip := oursClone(t)
	w.verdict(work, "feat", tip, "clean")
	head := `{"head":{"ref":"feat","sha":"` + tip + `","repo":{"full_name":"nicodarge/ours"}}}`
	for _, tc := range []struct {
		name    string
		answer  string
		refused string
	}{
		{"two pull requests for the branch", "[" + head + "," + head + "]", "exactly one open pull request"},
		{"none", "[]", "exactly one open pull request"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := gateShim(w, work, map[string]string{"api repos/nicodarge/ours/pulls?state=open&per_page=2&head=nicodarge%3Afeat": tc.answer})
			if got := s.decideGh(splitArgs("pr ready feat")); !strings.Contains(got, tc.refused) {
				t.Fatalf("got %q, want a refusal containing %q", got, tc.refused)
			}
		})
	}
}
