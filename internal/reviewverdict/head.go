package reviewverdict

import (
	"encoding/json"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

var prURLPattern = regexp.MustCompile(`(?i)^https?://[^/]+/([^/]+)/([^/]+)/pull/(\d+)(?:[/?#].*)?$`)

// GH runs `gh args...` in cwd and returns its standard output and exit code. An error is a gh that could
// not run or passed its limit; the caller bounds the call, whatever its mechanism.
type GH func(cwd string, args ...string) (stdout string, code int, err error)

type prRepo struct {
	Repo struct {
		FullName string `json:"full_name"`
	} `json:"repo"`
}

type prHead struct {
	Head struct {
		prRepo
		Ref string `json:"ref"`
		SHA string `json:"sha"`
	} `json:"head"`
	Base prRepo `json:"base"`
}

// Placeholders gh fills with the repository it resolves for the call (`-R`, GH_REPO, the clone's remotes
// and `gh repo set-default`), so that a bare target is read in the repository gh itself would use.
const (
	ownerPlaceholder = "{owner}"
	repoPlaceholder  = "{repo}"
)

// pullRequestHead reads the head branch and commit of the pull request target names, with a REST call of
// gh: a number, `#number` or URL names the pull request, anything else is the head branch of the one open
// pull request. A URL names its repository, and so does named (the repository the call names with -R or
// GH_REPO); a bare target is read through gh's own placeholders for the repository, so that the pull
// request is the one `gh pr ready <target>` would ready. It refuses a head that is not in the repository
// it was looked up in, and a repository gh resolved that is not a remote of the clone (ours).
func (c Checker) pullRequestHead(cwd, named, target string, ours []Remote) (branch, tip, why string) {
	slug := named
	var path string
	switch match := prURLPattern.FindStringSubmatch(target); {
	case match != nil:
		slug = strings.ToLower(match[1] + "/" + match[2])
		path = "repos/" + slug + "/pulls/" + match[3]
	case strings.Trim(target, "#0123456789") == "" && strings.TrimPrefix(target, "#") != "":
		path = "repos/" + repoPath(slug) + "/pulls/" + strings.TrimPrefix(target, "#")
	default:
		owner, name, hasOwner := strings.Cut(target, ":")
		if !hasOwner {
			owner, name = ownerPlaceholder, target
			if slug != "" {
				owner = strings.Split(slug, "/")[0]
			}
		}
		path = "repos/" + repoPath(slug) + "/pulls?state=open&per_page=2&head=" + escapeHead(owner, name)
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
	if head.Ref == "" || !fullSHA.MatchString(head.SHA) {
		return "", "", "the pull request's head branch could not be read"
	}
	if slug == "" {
		slug = heads[0].Base.Repo.FullName
		if slug == "" && len(ours) > 0 {
			slug = ours[0].Slug
		}
		if !slices.ContainsFunc(ours, func(o Remote) bool { return strings.EqualFold(o.Slug, slug) }) {
			return "", "", "the pull request is in " + slug + ", which gh resolved for this call and which is not a remote of this clone"
		}
	}
	if !strings.EqualFold(head.Repo.FullName, slug) {
		return "", "", "the pull request's head is in " + head.Repo.FullName + ", not in " + slug + ", and has no verdict here"
	}
	return head.Ref, head.SHA, ""
}

// repoPath is owner/name of slug, or gh's placeholders for the repository it resolves when slug is empty.
func repoPath(slug string) string {
	if slug == "" {
		return ownerPlaceholder + "/" + repoPlaceholder
	}
	return slug
}

// escapeHead is the `head` query value owner:name; the owner placeholder stays as it is, for gh to fill.
func escapeHead(owner, name string) string {
	if owner == ownerPlaceholder {
		return owner + ":" + url.QueryEscape(name)
	}
	return url.QueryEscape(owner + ":" + name)
}
