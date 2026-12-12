package claudegitshim

import (
	"encoding/json"
	"fmt"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const (
	maxRemotes     = 16
	maxRemoteDepth = 3
)

var (
	originPattern = regexp.MustCompile(`(?i)^(?:https://(?:[^@/]+@)?github\.com(?::\d+)?/|ssh://git@[^/@\s]+/|git@[^:/@\s]+:)nicodarge/([^/]+?)(?:\.git)?/?$`)
	fullSHA       = regexp.MustCompile(`^[0-9a-f]{40}$`)
	prURLPattern  = regexp.MustCompile(`(?i)^https?://[^/]+/([^/]+)/([^/]+)/pull/(\d+)(?:[/?#].*)?$`)
)

// repoSlug is owner/name, in lower case, of a `[HOST/]OWNER/REPO` or URL repository spec, or "".
func repoSlug(spec string) string {
	spec = strings.TrimSuffix(strings.Trim(strings.TrimSpace(spec), "/"), ".git")
	parts := strings.Split(spec, "/")
	if len(parts) >= 2 {
		return strings.ToLower(parts[len(parts)-2] + "/" + parts[len(parts)-1])
	}
	return ""
}

type ourRemote struct{ name, slug string }

func isLocalPath(remote string) bool {
	return strings.HasPrefix(remote, "/") || strings.HasPrefix(remote, "./") || strings.HasPrefix(remote, "../") ||
		strings.HasPrefix(remote, "file://")
}

// gate is the verdict check of the pr-review guard hook, done with the real directory and environment.
type gate struct {
	shim    *Shim
	gitPath string
	ghPath  string
	failed  error
}

// git runs `git -C cwd args...` and returns its exit code and trimmed standard output; a git that cannot
// run is remembered in failed.
func (g *gate) git(cwd string, args ...string) (int, string) {
	out, code, err := g.shim.run("", g.gitPath, append([]string{"-C", cwd}, args...)...)
	if err != nil {
		if g.failed == nil {
			g.failed = fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
		}
		return -1, ""
	}
	return code, strings.TrimSpace(out)
}

func (g *gate) rev(cwd, ref string) string {
	code, out := g.git(cwd, "rev-parse", "--verify", "-q", ref+"^{commit}")
	if code == 0 && fullSHA.MatchString(out) {
		return out
	}
	return ""
}

// ourRemotes are the remotes of the clone at cwd that lead to a nicodarge repository, origin first: by a
// URL, fetch or push, or by a path to another clone on this machine that does.
func (g *gate) ourRemotes(cwd string, depth int) []ourRemote {
	code, out := g.git(cwd, "remote")
	if code != 0 {
		return nil
	}
	names := strings.Fields(out)
	slices.SortStableFunc(names, func(a, b string) int {
		switch {
		case a == "origin" && b != "origin":
			return -1
		case b == "origin" && a != "origin":
			return 1
		}
		return 0
	})
	var found []ourRemote
	for _, name := range names[:min(len(names), maxRemotes)] {
		var urls []string
		for _, args := range [][]string{{"remote", "get-url", "--all", name}, {"remote", "get-url", "--push", "--all", name}} {
			if status, text := g.git(cwd, args...); status == 0 {
				urls = append(urls, strings.Split(text, "\n")...)
			}
		}
		for _, remote := range urls {
			remote = strings.TrimSpace(remote)
			if match := originPattern.FindStringSubmatch(remote); match != nil {
				found = append(found, ourRemote{name: name, slug: "nicodarge/" + strings.ToLower(match[1])})
				break
			}
			if !isLocalPath(remote) || depth >= maxRemoteDepth {
				continue
			}
			dir := strings.TrimPrefix(remote, "file://")
			if !filepath.IsAbs(dir) {
				dir = filepath.Join(cwd, dir)
			}
			if nested := g.ourRemotes(dir, depth+1); len(nested) > 0 {
				found = append(found, ourRemote{name: name, slug: nested[0].slug})
				break
			}
		}
	}
	return found
}

func short(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

// readVerdicts reads a pr-review-verdict file as the pre-push gate does: one line per verdict, `<branch>
// <sha> <verdict> [<merge-base>]`.
func (s *Shim) readVerdicts(path string) [][]string {
	data, err := s.readFile(path)
	if err != nil {
		return nil
	}
	var lines [][]string
	for _, line := range strings.Split(strings.ToValidUTF8(string(data), "�"), "\n") {
		lines = append(lines, strings.Fields(strings.ReplaceAll(line, "\r", "")))
	}
	return lines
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
	out, code, err := g.shim.run(cwd, g.ghPath, "api", path)
	if err != nil || code != 0 {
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
	if !strings.EqualFold(head.Repo.FullName, slug) {
		return "", "", "the pull request's head is in " + head.Repo.FullName + ", not in " + slug + ", and has no verdict here"
	}
	return head.Ref, head.SHA, ""
}

type gateRequest struct {
	what    string // "gh pr create" or "gh pr ready"
	repo    string // the repository the call names with -R or GH_REPO, as typed
	head    string // --head, as typed
	headSet bool
	target  string // the pull request `gh pr ready` names
}

// checkReview judges a pull request that is opened or readied from the clone at the current directory, as
// the pr-review guard hook does for a nicodarge repository: it returns the refusal, or "".
func (s *Shim) checkReview(req gateRequest) string {
	gitPath, err := s.realBinary("git")
	if err != nil {
		return err.Error()
	}
	ghPath, err := s.realBinary("gh")
	if err != nil {
		return err.Error()
	}
	g := &gate{shim: s, gitPath: gitPath, ghPath: ghPath}
	reason := g.check(req)
	if g.failed != nil {
		return g.failed.Error()
	}
	return reason
}

// check is the body of checkReview, with the real git and gh resolved.
func (g *gate) check(req gateRequest) string {
	what, cwd := req.what, g.shim.Cwd
	named := repoSlug(req.repo)
	namedOurs := strings.HasPrefix(named, "nicodarge/")
	namedText := "-R " + req.repo
	if req.repo == "" {
		namedText = "-R GH_REPO"
	}
	code, top := g.git(cwd, "rev-parse", "--show-toplevel")
	if code != 0 {
		if namedOurs {
			return fmt.Sprintf("%s %s runs outside a git clone (%s); cd into the clone first.", what, namedText, cwd)
		}
		return ""
	}
	remotes := g.ourRemotes(cwd, 0)
	if len(remotes) == 0 {
		if namedOurs {
			return fmt.Sprintf("%s %s runs in %s, whose remotes (origin included) are not a nicodarge repository; "+
				"run it from that repository's own clone.", what, namedText, top)
		}
		return ""
	}
	if namedOurs && !slices.ContainsFunc(remotes, func(o ourRemote) bool { return o.slug == named }) {
		return fmt.Sprintf("%s %s runs in the clone of %s; "+
			"run it from the clone of the repository the pull request is for.", what, namedText, remotes[0].slug)
	}

	branch, branchSet := req.head, req.headSet
	pinnedTip := ""
	switch {
	case req.target != "":
		slug := named
		if slug == "" {
			slug = remotes[0].slug
		}
		ref, tip, why := g.pullRequestHead(cwd, slug, req.target)
		if why != "" {
			return fmt.Sprintf("%s %s: %s.", what, req.target, why)
		}
		branch, pinnedTip, branchSet = ref, tip, true
	case !branchSet:
		var out string
		code, out = g.git(cwd, "symbolic-ref", "--short", "-q", "HEAD")
		if code != 0 || out == "" {
			return fmt.Sprintf("%s on a detached HEAD in %s: check out the reviewed branch.", what, top)
		}
		branch = out
	case strings.Contains(branch, ":"):
		owner, name, _ := strings.Cut(branch, ":")
		if strings.ToLower(owner) != "nicodarge" {
			return fmt.Sprintf("%s: the head %s:%s is a branch of %s's fork, which has no verdict in %s; "+
				"open the pull request from a branch of this repository.", what, owner, name, owner, top)
		}
		branch = name
	}

	tip := g.rev(cwd, "refs/heads/"+branch)
	if tip == "" {
		return fmt.Sprintf("%s: branch %s does not exist in %s.", what, branch, top)
	}
	recorded := "pr-review-record clean " + tip
	if pinnedTip != "" && pinnedTip != tip {
		return fmt.Sprintf("%s: the pull request head is %s but local %s is %s; "+
			"push or fetch so they agree, then review and record that commit.", what, short(pinnedTip), branch, short(tip))
	}

	code, common := g.git(cwd, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if code != 0 || common == "" {
		return fmt.Sprintf("%s: the git directory of %s could not be determined.", what, top)
	}
	var mine [][]string
	for _, fields := range g.shim.readVerdicts(filepath.Join(common, "pr-review-verdict")) {
		if len(fields) > 0 && fields[0] == branch {
			mine = append(mine, fields)
		}
	}
	if len(mine) == 0 || len(mine[len(mine)-1]) < 3 {
		return fmt.Sprintf("%s: no pr-reviewer verdict is recorded for %s in %s. Run pr-reviewer on the "+
			"branch tip, then `%s`, before opening or readying the pull request.", what, branch, top, recorded)
	}
	last := mine[len(mine)-1]
	if last[2] != "clean" {
		return fmt.Sprintf("%s: the last pr-reviewer verdict on %s was '%s' (commit %s). "+
			"Apply the findings, re-run pr-reviewer on the new commit and record it clean.", what, branch, last[2], short(last[1]))
	}
	if last[1] != tip {
		return fmt.Sprintf("%s: %s is at %s but the last clean pr-reviewer verdict is for %s. "+
			"Re-run pr-reviewer on %s, then `%s`.", what, branch, short(tip), short(last[1]), short(tip), recorded)
	}

	code, upstream := g.git(cwd, "rev-parse", "--verify", "-q", branch+"@{upstream}")
	if code != 0 {
		upstream = ""
	}
	pushed := []string{upstream}
	for _, o := range remotes {
		pushed = append(pushed, g.rev(cwd, "refs/remotes/"+o.name+"/"+branch))
	}
	if !slices.Contains(pushed, tip) {
		var have []string
		for _, p := range pushed {
			if p != "" && !slices.Contains(have, short(p)) {
				have = append(have, short(p))
			}
		}
		slices.Sort(have)
		listed := "branch not pushed"
		if len(have) > 0 {
			listed = strings.Join(have, ", ")
		}
		return fmt.Sprintf("%s: %s at %s is not what origin has (%s). Push the reviewed "+
			"commit first (git fetch origin if you pushed from elsewhere).", what, branch, short(tip), listed)
	}
	return ""
}
