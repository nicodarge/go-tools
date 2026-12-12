package claudegitshim

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/nicodarge/go-tools/internal/reviewverdict"
)

var prURLPattern = regexp.MustCompile(`(?i)^https?://[^/]+/([^/]+)/([^/]+)/pull/(\d+)(?:[/?#].*)?$`)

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

type prHead struct {
	Head struct {
		Ref  string `json:"ref"`
		SHA  string `json:"sha"`
		Repo struct {
			FullName string `json:"full_name"`
		} `json:"repo"`
	} `json:"head"`
}

// pullRequestHead reads the head branch and commit of the pull request target names, with a REST call
// of the real gh.
func (g *gate) pullRequestHead(cwd, slug, target string) (branch, tip, why string) {
	var path string
	switch match := prURLPattern.FindStringSubmatch(target); {
	case match != nil:
		slug = strings.ToLower(match[1] + "/" + match[2])
		path = "repos/" + slug + "/pulls/" + match[3]
	case strings.Trim(target, "#0123456789") == "" && strings.TrimPrefix(target, "#") != "":
		path = "repos/" + slug + "/pulls/" + strings.TrimPrefix(target, "#")
	default:
		owner, name, hasOwner := strings.Cut(target, ":")
		if !hasOwner {
			owner, name = strings.Split(slug, "/")[0], target
		}
		path = "repos/" + slug + "/pulls?state=open&per_page=2&head=" + url.QueryEscape(owner+":"+name)
	}
	limit, ok := g.limit(ghAPITimeout)
	if !ok {
		return "", "", "the pull request could not be read with gh api " + path + ": " + errDeadline.Error()
	}
	out, code, err := g.shim.run(limit, cwd, g.ghPath, "api", path)
	switch {
	case err != nil:
		return "", "", "the pull request could not be read with gh api " + path + ": " + err.Error()
	case code != 0:
		return "", "", "the pull request could not be read with gh api " + path
	}
	var heads []prHead
	if strings.HasPrefix(strings.TrimSpace(out), "[") {
		if json.Unmarshal([]byte(out), &heads) != nil || len(heads) != 1 {
			return "", "", "the target does not name exactly one open pull request"
		}
	} else {
		var one prHead
		if json.Unmarshal([]byte(out), &one) != nil {
			return "", "", "the pull request could not be read"
		}
		heads = []prHead{one}
	}
	head := heads[0].Head
	if head.Ref == "" || !reviewverdict.FullSHA.MatchString(head.SHA) {
		return "", "", "the pull request's head branch could not be read"
	}
	if !strings.EqualFold(head.Repo.FullName, slug) {
		return "", "", "the pull request's head is in " + head.Repo.FullName + ", not in " + slug + ", and has no verdict here"
	}
	return head.Ref, head.SHA, ""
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
	req.Cwd = s.Cwd
	req.NamedText = "-R " + req.Repo
	if req.Repo == "" {
		req.NamedText = "-R GH_REPO"
	}
	if target != "" {
		req.PinnedHead = func(slug string) (branch, tip, refusal string) {
			ref, sha, why := g.pullRequestHead(req.Cwd, slug, target)
			if why != "" {
				return "", "", fmt.Sprintf("%s %s: %s.", req.What, target, why)
			}
			return ref, sha, ""
		}
	}
	reason := reviewverdict.Checker{Git: g.git, ReadFile: s.readFile}.Check(req)
	if g.failed != nil {
		return "the review verdict could not be checked: " + g.failed.Error()
	}
	return reason
}
