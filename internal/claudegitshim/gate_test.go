package claudegitshim

import (
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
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

// TestPullRequestGate holds the wiring of the shim to the shared verdict decision (internal/reviewverdict
// holds the decision itself): which directory, repository, head and pull request the call hands it.
func TestPullRequestGate(t *testing.T) {
	clean := func(w *world, work, tip string) string { w.verdict(work, "feat", tip, "clean"); return "" }
	tests := []struct {
		name    string
		args    string
		env     []string
		setup   func(w *world, work, tip string) string // returns the directory to run in; "" for work
		refused string
	}{
		{name: "a clean verdict for the pushed tip", args: "pr create --title t", setup: clean},
		{name: "new is an alias of create", args: "pr new", setup: clean},
		{name: "no verdict at all", args: "pr create", refused: "gh pr create: no pr-reviewer verdict is recorded for feat"},
		{name: "--head of the reviewed branch", args: "pr create --head feat",
			setup: func(w *world, work, tip string) string {
				w.verdict(work, "feat", tip, "clean")
				w.run(work, "checkout", "-q", "production")
				return ""
			}},
		{name: "--head of an unreviewed branch", args: "pr create -H production", refused: "no pr-reviewer verdict is recorded for production",
			setup: clean},
		{name: "-R of this repository", args: "pr create -R nicodarge/ours", setup: clean},
		{name: "-R of another nicodarge repository", args: "pr create -R nicodarge/other", refused: "-R nicodarge/other runs in the clone of nicodarge/ours"},
		{name: "-R given as a URL", args: "pr create -R https://github.com/nicodarge/other", refused: "runs in the clone of nicodarge/ours"},
		{name: "GH_REPO of another nicodarge repository", args: "pr create", env: []string{"GH_REPO=nicodarge/other"},
			refused: "-R nicodarge/other runs in the clone of nicodarge/ours"},
		{name: "-R wins over GH_REPO", args: "pr create -R nicodarge/ours", env: []string{"GH_REPO=nicodarge/other"}, setup: clean},
		{name: "outside a clone, naming a nicodarge repository", args: "pr create -R nicodarge/ours", refused: "outside a git clone",
			setup: func(w *world, _, _ string) string { return w.mkdir(w.tmp + "/plain") }},
		{name: "outside a clone, naming nothing", args: "pr create",
			setup: func(w *world, _, _ string) string { return w.mkdir(w.tmp + "/plain") }},
		{name: "ready of the current branch", args: "pr ready", setup: clean},
		{name: "ready of the current branch, unreviewed", args: "pr ready", refused: "gh pr ready: no pr-reviewer verdict"},
		{name: "ready --undo needs no verdict", args: "pr ready --undo"},
		{name: "ready --undo of a pull request", args: "pr ready 5 --undo"},
		{name: "ready of a number", args: "pr ready 5", setup: clean},
		{name: "ready of a number, unreviewed", args: "pr ready 5", refused: "no pr-reviewer verdict is recorded for feat"},
		{name: "ready of #number", args: "pr ready #5", setup: clean},
		{name: "ready of a URL", args: "pr ready https://github.com/nicodarge/ours/pull/5", setup: clean},
		{name: "ready of a branch", args: "pr ready feat", setup: clean},
		{name: "ready of a number that is not readable", args: "pr ready 6", refused: "gh pr ready 6: the pull request could not be read"},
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

func TestPullRequestGateIsBounded(t *testing.T) {
	w, work, tip := oursClone(t)
	w.verdict(work, "feat", tip, "clean")
	timedOut := func(tool string) RunFunc {
		return func(dir string, env []string, path string, args ...string) (string, int, error) {
			if filepath.Base(path) == tool {
				return "", 0, fmt.Errorf("%s %w after 1s", tool, ErrTimeout)
			}
			return ExecRun(dir, env, path, args...)
		}
	}
	for _, tc := range []struct{ name, tool, args string }{
		{"a git that times out", "git", "pr create"},
		{"a gh api that times out", "gh", "pr ready 5"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := w.shim(work)
			s.Run = timedOut(tc.tool)
			got := s.decideGh(splitArgs(tc.args))
			if !strings.Contains(got, "timed out") {
				t.Fatalf("got %q, want a refusal that says it timed out", got)
			}
		})
	}
	t.Run("a deadline that has passed", func(t *testing.T) {
		g := &gate{shim: w.shim(work), gitPath: w.git, deadline: time.Now().Add(-time.Second)}
		if code, _ := g.git(work, "status"); code != -1 || !errors.Is(g.failed, errDeadline) {
			t.Fatalf("code %d, failed %v", code, g.failed)
		}
	})
	t.Run("a git that cannot start", func(t *testing.T) {
		s := w.shim(work)
		s.RealPaths["git"] = "/nonexistent/git"
		if got := s.decideGh(splitArgs("pr create")); !strings.Contains(got, "could not be checked") {
			t.Fatalf("got %q", got)
		}
	})
}

func TestExecRunWithinKillsAtTheLimit(t *testing.T) {
	sleep, err := exec.LookPath("sleep")
	if err != nil {
		t.Skip("sleep is not installed")
	}
	start := time.Now()
	_, _, err = ExecRunWithin(50*time.Millisecond, "", nil, sleep, "30")
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("got %v, want ErrTimeout", err)
	}
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Fatalf("took %s", elapsed)
	}
	if out, code, runErr := ExecRunWithin(time.Minute, "", nil, sleep, "0"); runErr != nil || code != 0 || out != "" {
		t.Fatalf("a quick process: %q %d %v", out, code, runErr)
	}
}
