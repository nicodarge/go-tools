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
	clean := func(w *world, work, tip string) string { w.verdict(work, tip); return "" }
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
				w.verdict(work, tip)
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

		{name: "api create of a reviewed head", args: "api repos/nicodarge/ours/pulls -f head=feat -f title=t -f base=production", setup: clean},
		{name: "api create of an unreviewed head", args: "api repos/nicodarge/ours/pulls -f head=feat -f title=t",
			refused: "gh api (opens a pull request): no pr-reviewer verdict is recorded for feat"},
		{name: "api create of another branch than the reviewed one", args: "api repos/nicodarge/ours/pulls -f head=production", setup: clean,
			refused: "no pr-reviewer verdict is recorded for production"},
		{name: "api create with the {branch} head", args: "api repos/nicodarge/ours/pulls -F head={branch}", setup: clean},
		{name: "api create with a typed head", args: "api repos/nicodarge/ours/pulls -F head=feat", setup: clean},
		{name: "api create with no head names the current branch", args: "api -X POST repos/nicodarge/ours/pulls", setup: clean},
		{name: "api create with the head in the query", args: "api -X POST repos/nicodarge/ours/pulls?head=production", setup: clean,
			refused: "no pr-reviewer verdict is recorded for production"},
		{name: "api create with a head read from a file", args: "api repos/nicodarge/ours/pulls -F head=@head.txt", setup: clean,
			refused: "a nicodarge clone, but the head field is read from a file"},
		{name: "api create with another placeholder", args: "api repos/nicodarge/ours/pulls -F head={x}", setup: clean,
			refused: "the head field holds a placeholder other than {branch}"},
		{name: "api create with a body file", args: "api repos/nicodarge/ours/pulls --input body.json", setup: clean,
			refused: "--input sends a body this shim does not read"},
		{name: "api create with two heads", args: "api repos/nicodarge/ours/pulls -f head=feat -f head=production", setup: clean,
			refused: "the call names more than one head"},
		{name: "api create with a head that a semicolon cuts short", args: "api -X POST repos/nicodarge/ours/pulls?head=feat;x=1", setup: clean,
			refused: "the call names more than one head"},
		{name: "api create with a head after a semicolon", args: "api -X POST repos/nicodarge/ours/pulls?x=1;head=production", setup: clean,
			refused: "reads differently when `;` separates parameters"},
		{name: "api create with a head and another parameter after an ampersand", args: "api -X POST repos/nicodarge/ours/pulls?head=feat&x=1", setup: clean},
		{name: "api create with the same head twice", args: "api repos/nicodarge/ours/pulls -f head=feat -f head=feat", setup: clean},
		{name: "api create of another nicodarge repository", args: "api repos/nicodarge/other/pulls -f head=feat", setup: clean,
			refused: "repository nicodarge/other runs in the clone of nicodarge/ours"},
		{name: "api create of a repository of another owner", args: "api repos/someone/else/pulls -f head=feat", setup: clean},
		{name: "api create of a repository of another owner, an unreviewed head", args: "api repos/someone/else/pulls -f head=x", setup: clean,
			refused: "branch x does not exist"},
		{name: "api create by repository id", args: "api repositories/1/pulls -f head=feat", setup: clean, refused: "cannot be read from repositories/1/pulls"},
		{name: "api create with placeholders", args: "api repos/{owner}/{repo}/pulls -f head=feat", setup: clean},
		{name: "api create with placeholders, unreviewed", args: "api repos/{owner}/{repo}/pulls -f head=feat", refused: "no pr-reviewer verdict is recorded for feat"},
		{name: "api create with placeholders and another GH_REPO", args: "api repos/{owner}/{repo}/pulls -f head=feat", setup: clean,
			env: []string{"GH_REPO=nicodarge/other"}, refused: "runs in the clone of nicodarge/ours"},
		{name: "api create with :owner/:repo placeholders", args: "api repos/:owner/:repo/pulls -f head=feat", setup: clean},
		{name: "api create outside a clone, naming a nicodarge repository", args: "api repos/nicodarge/ours/pulls -f head=feat", refused: "outside a git clone",
			setup: func(w *world, _, _ string) string { return w.mkdir(w.tmp + "/plain") }},
		{name: "api read of the pulls is not a create", args: "api repos/nicodarge/ours/pulls"},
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
				"api repos/{owner}/{repo}/pulls/5":                                           head,
				"api repos/{owner}/{repo}/pulls?state=open&per_page=2&head={owner}:feat":     "[" + head + "]",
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

func TestPullRequestGateIsBounded(t *testing.T) {
	w, work, tip := oursClone(t)
	w.verdict(work, tip)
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

// agentRecord appends a line for the branch feat to the clone's gro-review-verdict file, the record of the agents' review_record.
func (w *world) agentRecord(work, sha, verdict string) {
	w.t.Helper()
	path := filepath.Join(work, ".git", "gro-review-verdict")
	w.write(path, w.files[filepath.Clean(path)]+"feat "+sha+" "+verdict+"\n")
}

// TestPullRequestGateProfiles holds that each profile reads its own record: the workstation one the
// pr-review-verdict file and a pushed tip, the sandbox one the gro-review-verdict file and no push.
func TestPullRequestGateProfiles(t *testing.T) {
	workstation := func(w *world, work, tip string) { w.verdict(work, tip) }
	agent := func(w *world, work, tip string) { w.agentRecord(work, tip, "clean") }
	unpushed := func(w *world, work, _ string) string {
		w.write(work+"/f", "three")
		w.run(work, "commit", "-qam", "three")
		return ""
	}
	plain := func(w *world, _, _ string) string { return w.mkdir(w.tmp + "/plain") }
	tests := []struct {
		name    string
		sandbox bool
		args    string
		record  func(w *world, work, tip string)
		setup   func(w *world, work, tip string) string // runs after the record; returns the directory
		refused string
	}{
		{name: "workstation: its record", args: "pr create", record: workstation},
		{name: "workstation: the agents' record is not read", args: "pr create", record: agent, refused: "no pr-reviewer verdict is recorded for feat"},
		{name: "workstation: an unpushed tip", args: "pr create", record: workstation, setup: unpushed, refused: "clean pr-reviewer verdict is for"},
		{name: "sandbox: its record", sandbox: true, args: "pr create", record: agent},
		{name: "sandbox: the workstation record is not read", sandbox: true, args: "pr create", record: workstation, refused: "no clean local review"},
		{name: "sandbox: no record", sandbox: true, args: "pr create", refused: "no clean local review"},
		{name: "sandbox: a record for an older commit", sandbox: true, args: "pr create", record: agent, setup: unpushed, refused: "no clean local review"},
		{name: "sandbox: needs-changes last", sandbox: true, args: "pr create", refused: "no clean local review",
			record: func(w *world, work, tip string) {
				agent(w, work, tip)
				w.agentRecord(work, tip, "needs-changes")
			}},
		{name: "sandbox: --head", sandbox: true, args: "pr create --head feat", record: agent,
			setup: func(w *world, work, _ string) string { w.run(work, "checkout", "-q", "production"); return "" }},
		{name: "sandbox: -R of another repository", sandbox: true, args: "pr create -R nicodarge/other", record: agent, refused: "runs in the clone of nicodarge/ours"},
		{name: "sandbox: ready", sandbox: true, args: "pr ready", record: agent},
		{name: "sandbox: ready needs no record", sandbox: true, args: "pr ready"},
		{name: "sandbox: ready of a number", sandbox: true, args: "pr ready 5", record: agent},
		{name: "sandbox: ready of a number needs no record", sandbox: true, args: "pr ready 5"},
		{name: "sandbox: ready of a number, the record is for an older commit", sandbox: true, args: "pr ready 5", record: agent, setup: unpushed},
		{name: "sandbox: ready of a number, needs-changes last", sandbox: true, args: "pr ready 5",
			record: func(w *world, work, tip string) {
				agent(w, work, tip)
				w.agentRecord(work, tip, "needs-changes")
			}},
		{name: "sandbox: ready of #number", sandbox: true, args: "pr ready #5"},
		{name: "sandbox: ready of a URL", sandbox: true, args: "pr ready https://github.com/nicodarge/ours/pull/5"},
		{name: "sandbox: ready of a branch", sandbox: true, args: "pr ready feat"},
		{name: "sandbox: ready of a pull request of another repository", sandbox: true, args: "pr ready 5 -R nicodarge/other"},
		{name: "sandbox: ready from outside a clone", sandbox: true, args: "pr ready 5 -R nicodarge/x", setup: plain},
		{name: "sandbox: ready from outside a clone, by URL", sandbox: true, args: "pr ready https://github.com/nicodarge/x/pull/5", setup: plain},
		{name: "sandbox: ready from outside a clone, bare", sandbox: true, args: "pr ready", setup: plain},
		{name: "sandbox: ready still reads its flags", sandbox: true, args: "pr ready --frobnicate", refused: "gh pr ready:"},
		{name: "sandbox: create from outside a clone still names a repository", sandbox: true, args: "pr create -R nicodarge/x", setup: plain,
			refused: "outside a git clone"},
		{name: "workstation: ready without a record", args: "pr ready", refused: "gh pr ready: no pr-reviewer verdict"},
		{name: "workstation: ready from outside a clone", args: "pr ready 5 -R nicodarge/x", setup: plain, refused: "outside a git clone"},
		{name: "workstation: ready by URL from outside a clone", args: "pr ready https://github.com/nicodarge/x/pull/5 -R nicodarge/x", setup: plain,
			refused: "outside a git clone"},
		{name: "sandbox: ready --undo needs no record", sandbox: true, args: "pr ready --undo"},
		{name: "sandbox: the body rules still apply", sandbox: true, args: "pr create --body x", record: agent, refused: "--body-file"},
		{name: "sandbox: merge still needs --match-head-commit", sandbox: true, args: "pr merge 5 --squash", refused: "--match-head-commit"},
		{name: "sandbox: merge with both flags", sandbox: true, args: "pr merge 5 --squash --match-head-commit 0123456789abcdef0123456789abcdef01234567"},
		{name: "sandbox: ready of two numbers passes through to gh", sandbox: true, args: "pr ready 5 6"},
		{name: "sandbox: the REST merge stays refused", sandbox: true, args: "api -X PUT repos/nicodarge/ours/pulls/5/merge", refused: "merge"},
		{name: "sandbox: the async REST merge stays refused", sandbox: true, args: "api -X PUT repos/nicodarge/ours/pulls/5/merge-async", refused: "merges a pull request"},
		{name: "sandbox: the async REST merge with the squash and the sha", sandbox: true,
			args: "api -X PUT repos/nicodarge/ours/pulls/5/merge-async -f merge_method=squash -f sha=0123456789abcdef0123456789abcdef01234567"},
		{name: "sandbox: the REST merge with bypass_rules", sandbox: true,
			args:    "api -X PUT repos/nicodarge/ours/pulls/5/merge -f merge_method=squash -f sha=0123456789abcdef0123456789abcdef01234567 -F bypass_rules=true",
			refused: "bypass_rules"},
		{name: "sandbox: the async REST merge with bypass_rules", sandbox: true,
			args:    "api -X PUT repos/nicodarge/ours/pulls/5/merge-async -f merge_method=squash -f sha=0123456789abcdef0123456789abcdef01234567 -F bypass_rules=true",
			refused: "bypass_rules"},
		{name: "sandbox: pr view is allowed", sandbox: true, args: "pr view 5"},
		{name: "workstation: pr view is refused", args: "pr view 5", refused: "GraphQL"},
		{name: "workstation: the async REST merge stays refused", args: "api -X PUT repos/nicodarge/ours/pulls/5/merge-async", refused: "merges a pull request"},
		{name: "workstation: the async REST merge with bypass_rules",
			args:    "api -X PUT repos/nicodarge/ours/pulls/5/merge-async -f merge_method=squash -f sha=0123456789abcdef0123456789abcdef01234567 -F bypass_rules=true",
			refused: "bypass_rules"},
		{name: "workstation: merge needs --match-head-commit as well", args: "pr merge 5 --squash", refused: "--match-head-commit"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w, work, tip := oursClone(t)
			if tc.record != nil {
				tc.record(w, work, tip)
			}
			cwd := work
			if tc.setup != nil {
				if dir := tc.setup(w, work, tip); dir != "" {
					cwd = dir
				}
			}
			if cwd == work {
				tip = w.run(work, "rev-parse", "HEAD")
			}
			head := `{"head":{"ref":"feat","sha":"` + tip + `","repo":{"full_name":"nicodarge/ours"}}}`
			s := gateShim(w, cwd, map[string]string{"api repos/{owner}/{repo}/pulls/5": head})
			s.Profile = Profile{Sandbox: tc.sandbox}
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
