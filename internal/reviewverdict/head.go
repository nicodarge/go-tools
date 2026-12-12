package reviewverdict

import (
	"encoding/json"
	"net/url"
	"regexp"
	"strings"
)

var prURLPattern = regexp.MustCompile(`(?i)^https?://[^/]+/([^/]+)/([^/]+)/pull/(\d+)(?:[/?#].*)?$`)

// GH runs `gh args...` in cwd and returns its standard output and exit code. An error is a gh that could
// not run or passed its limit; the caller bounds the call, whatever its mechanism.
type GH func(cwd string, args ...string) (stdout string, code int, err error)

type prHead struct {
	Head struct {
		Ref  string `json:"ref"`
		SHA  string `json:"sha"`
		Repo struct {
			FullName string `json:"full_name"`
		} `json:"repo"`
	} `json:"head"`
}

// pullRequestHead reads the head branch and commit of the pull request target names, with a REST call of
// gh: a number, `#number` or URL names the pull request, anything else is the head branch of the one open
// pull request in slug. It refuses a head that is not in the repository it was looked up in.
func (c Checker) pullRequestHead(cwd, slug, target string) (branch, tip, why string) {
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
	if c.GH == nil {
		return "", "", "the pull request could not be read: no gh to read it with"
	}
	out, code, err := c.GH(cwd, "api", path)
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
	if head.Ref == "" || !FullSHA.MatchString(head.SHA) {
		return "", "", "the pull request's head branch could not be read"
	}
	if !strings.EqualFold(head.Repo.FullName, slug) {
		return "", "", "the pull request's head is in " + head.Repo.FullName + ", not in " + slug + ", and has no verdict here"
	}
	return head.Ref, head.SHA, ""
}
