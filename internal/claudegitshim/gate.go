package claudegitshim

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/nicodarge/go-tools/internal/reviewverdict"
)

var errDeadline = errors.New("the review check's deadline passed")

// gate runs the git and gh calls of one verdict check, each bounded and all of them together bounded by
// reviewDeadline. The first call that cannot run, or passes its limit, ends the check: failed holds it.
type gate struct {
	shim     *Shim
	gitPath  string
	ghPath   string
	deadline time.Time
	failed   error
}

// limit is timeout, or what is left of the deadline when that is less; false when nothing is left.
func (g *gate) limit(timeout time.Duration) (time.Duration, bool) {
	remaining := time.Until(g.deadline)
	return min(timeout, remaining), remaining > 0
}

// git runs `git -C cwd args...` and returns its exit code and trimmed standard output; a git that cannot
// run is remembered in failed.
func (g *gate) git(cwd string, args ...string) (int, string) {
	if g.failed != nil {
		return -1, ""
	}
	limit, ok := g.limit(gitTimeout)
	if !ok {
		g.failed = fmt.Errorf("git %s: %w", strings.Join(args, " "), errDeadline)
		return -1, ""
	}
	out, code, err := g.shim.run(limit, "", g.gitPath, append([]string{"-C", cwd}, args...)...)
	if err != nil {
		g.failed = fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
		return -1, ""
	}
	return code, strings.TrimSpace(out)
}

// gh runs `gh args...` for the check, bounded by ghAPITimeout and by what is left of the deadline.
func (g *gate) gh(cwd string, args ...string) (string, int, error) {
	limit, ok := g.limit(ghAPITimeout)
	if !ok {
		return "", 0, errDeadline
	}
	return g.shim.run(limit, cwd, g.ghPath, args...)
}

// checkReview judges a pull request that is opened or readied from the clone at the current directory:
// req names the call, and target is the pull request `gh pr ready` names, if any. It returns the refusal,
// or "".
func (s *Shim) checkReview(req reviewverdict.Request, target string) string {
	gitPath, err := s.realBinary("git")
	if err != nil {
		return err.Error()
	}
	ghPath, err := s.realBinary("gh")
	if err != nil {
		return err.Error()
	}
	g := &gate{shim: s, gitPath: gitPath, ghPath: ghPath, deadline: time.Now().Add(reviewDeadline)}
	req.Cwd, req.Target = s.Cwd, target
	if req.NamedText == "" {
		req.NamedText = "-R " + req.Repo
		if req.Repo == "" {
			req.NamedText = "-R GH_REPO"
		}
	}
	record := reviewverdict.WorkstationRecord
	if s.Profile.Sandbox {
		record = reviewverdict.AgentRecord
	}
	reason := reviewverdict.Checker{Git: g.git, GH: g.gh, ReadFile: s.readFile, Record: record}.Check(req)
	if g.failed != nil {
		return "the review verdict could not be checked: " + g.failed.Error()
	}
	return reason
}
