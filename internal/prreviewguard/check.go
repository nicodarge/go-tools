package prreviewguard

import (
	"fmt"

	"github.com/nicodarge/go-tools/internal/reviewverdict"
)

func (r *runner) checkBypass(h *hit, cwd string, known bool) string {
	if h.ours {
		return h.reason
	}
	if !known {
		return h.reason + " It runs in a directory this hook cannot determine (a cd or -C to a variable, a " +
			"substitution, `cd -`, a path that does not exist, popd, a glob or a blank in the target, a redirection " +
			"of the cd other than to /dev/null, a statement before the cd on the same line that may make bash " +
			"abandon the line, or a return, break or continue before it in the same body); use a literal " +
			"existing path, on a line of its own."
	}
	if code, _ := r.git(cwd, "rev-parse", "--show-toplevel"); code != 0 {
		return ""
	}
	if len(r.verdicts().OurRemotes(cwd)) > 0 {
		return h.reason
	}
	return ""
}

// check judges one hit in the directory it runs in; it returns the refusal, or "" to let it through.
func (r *runner) check(h *hit, cwd string, known bool) string {
	if h.action == actionBypass {
		return r.checkBypass(h, cwd, known)
	}
	what := "gh pr ready"
	switch {
	case h.api:
		what = "gh api (opens or readies a pull request)"
	case h.action == actionCreate:
		what = "gh pr create"
	}
	if h.repoUnreadable != "" {
		return fmt.Sprintf("%s: %s, so it cannot be checked against a clean verdict. Use `gh pr create` / "+
			"`gh pr ready`, or `gh api repos/<owner>/<repo>/pulls -f head=<branch> ...`.", what, h.repoUnreadable)
	}
	namedText := "-R " + h.repo
	switch {
	case h.api && h.repo != "":
		namedText = "repository " + h.repo
	case h.repo == "":
		namedText = "-R GH_REPO"
	}

	if !known {
		return what + " runs in a directory this hook cannot determine (a cd to a variable, a substitution, " +
			"`cd -`, a path that does not exist, popd, a glob or a blank in the target, a redirection of the cd " +
			"other than to /dev/null, a statement before the cd on the same line that may make bash abandon " +
			"the line, or a return, break or continue before it in the same body). Run it as " +
			"`cd <clone> && gh pr ...` with a literal existing path, on a line of its own."
	}
	req := reviewverdict.Request{What: what, Cwd: cwd, Repo: h.repo, EnvRepo: h.envRepo, NamedText: namedText,
		Head: h.head, HeadSet: h.headSet, HeadUnreadable: h.headUnreadable}
	if h.action == actionReady {
		req.Target = h.target
	}
	return r.verdicts().Check(req)
}
