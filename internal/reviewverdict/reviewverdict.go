// Package reviewverdict decides whether a pull request may be opened or readied from a clone: whether
// the branch tip has a clean pr-reviewer verdict recorded in the clone and is pushed. The text hook
// (prreviewguard) and the run-time shim (claudegitshim) both call it, each with its own way to run git.
package reviewverdict

import (
	"fmt"
	"os"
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
	// OriginPattern matches the URL of a remote that is a nicodarge repository; its one group is the name.
	OriginPattern = regexp.MustCompile(`(?i)^(?:https://(?:[^@/]+@)?github\.com(?::\d+)?/|ssh://git@[^/@\s]+/|git@[^:/@\s]+:)nicodarge/([^/]+?)(?:\.git)?/?$`)
	// FullSHA matches a full commit hash.
	FullSHA = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

// Git runs `git -C cwd args...` and returns its exit code and trimmed standard output. A git that cannot
// run is the caller's to handle: the caller's Git panics or records the failure and returns -1.
type Git func(cwd string, args ...string) (code int, stdout string)

// Remote is a remote of a clone that leads to a nicodarge repository.
type Remote struct{ Name, Slug string }

// Checker holds how to run git and gh and how to read the verdict file.
type Checker struct {
	Git Git
	// GH reads the head of the pull request a Request names; only a Request with a Target needs it.
	GH GH
	// ReadFile reads the verdict file; os.ReadFile when nil.
	ReadFile func(path string) ([]byte, error)
}

// Request is one `gh pr create` or `gh pr ready`, already read by the caller.
type Request struct {
	// What names the call in a refusal: "gh pr create", "gh pr ready".
	What string
	// Cwd is the directory the call runs in, which must exist.
	Cwd string
	// Repo is the repository the call names with -R or GH_REPO, as typed; empty when it names none.
	Repo string
	// EnvRepo is true when the call names a nicodarge repository some other way than Repo.
	EnvRepo bool
	// NamedText is how a refusal spells the repository the call names.
	NamedText string
	// Head is the head branch the call names, when HeadSet; the current branch otherwise.
	Head    string
	HeadSet bool
	// HeadUnreadable, when set, is why the head branch cannot be read; it refuses once the clone is known
	// to be a nicodarge one.
	HeadUnreadable string
	// Target is the pull request `gh pr ready` names (a number, `#number`, URL or head branch), when it
	// names one; its head branch and commit are read through Checker.GH.
	Target string
}

// RepoSlug is owner/name, in lower case, of a `[HOST/]OWNER/REPO` or URL repository spec, or "".
func RepoSlug(spec string) string {
	parts := strings.Split(strings.Trim(strings.TrimSpace(spec), "/"), "/")
	if len(parts) >= 2 {
		return strings.ToLower(parts[len(parts)-2] + "/" + parts[len(parts)-1])
	}
	return ""
}

// Short is the first seven characters of a commit hash.
func Short(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

func isLocalPath(url string) bool {
	return strings.HasPrefix(url, "/") || strings.HasPrefix(url, "./") || strings.HasPrefix(url, "../") || strings.HasPrefix(url, "file://")
}

// Rev is the full hash of the commit ref names in the clone at cwd, or "".
func (c Checker) Rev(cwd, ref string) string {
	code, out := c.Git(cwd, "rev-parse", "--verify", "-q", ref+"^{commit}")
	if code == 0 && FullSHA.MatchString(out) {
		return out
	}
	return ""
}

// OurRemotes are the remotes of the clone at cwd that lead to a nicodarge repository, origin first:
// by a URL, fetch or push, or by a path to another clone on this machine that does.
func (c Checker) OurRemotes(cwd string) []Remote {
	return c.ourRemotes(cwd, 0)
}

func (c Checker) ourRemotes(cwd string, depth int) []Remote {
	code, out := c.Git(cwd, "remote")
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
	var found []Remote
	for _, name := range names[:min(len(names), maxRemotes)] {
		var urls []string
		for _, args := range [][]string{{"remote", "get-url", "--all", name}, {"remote", "get-url", "--push", "--all", name}} {
			if status, text := c.Git(cwd, args...); status == 0 {
				urls = append(urls, strings.Split(text, "\n")...)
			}
		}
		for _, url := range urls {
			url = strings.TrimSpace(url)
			if match := OriginPattern.FindStringSubmatch(url); match != nil {
				found = append(found, Remote{Name: name, Slug: "nicodarge/" + strings.ToLower(match[1])})
				break
			}
			if !isLocalPath(url) || depth >= maxRemoteDepth {
				continue
			}
			dir := strings.TrimPrefix(url, "file://")
			if !filepath.IsAbs(dir) {
				dir = filepath.Join(cwd, dir)
			}
			if nested := c.ourRemotes(dir, depth+1); len(nested) > 0 {
				found = append(found, Remote{Name: name, Slug: nested[0].Slug})
				break
			}
		}
	}
	return found
}

// Verdicts reads a pr-review-verdict file: one line per verdict, `<branch> <sha> <verdict> [<merge-base>]`,
// split into fields.
func (c Checker) Verdicts(path string) [][]string {
	read := c.ReadFile
	if read == nil {
		read = func(p string) ([]byte, error) { return os.ReadFile(filepath.Clean(p)) }
	}
	data, err := read(path)
	if err != nil {
		return nil
	}
	var lines [][]string
	for _, line := range strings.Split(strings.ToValidUTF8(string(data), "�"), "\n") {
		lines = append(lines, strings.Fields(strings.ReplaceAll(line, "\r", "")))
	}
	return lines
}

// Check judges a pull request opened or readied from the clone at req.Cwd, for a nicodarge repository: it
// returns the refusal, or "" to let it through.
func (c Checker) Check(req Request) string {
	what, cwd := req.What, req.Cwd
	named := ""
	if req.Repo != "" {
		named = RepoSlug(req.Repo)
	}
	namedOurs := strings.HasPrefix(named, "nicodarge/") || req.EnvRepo
	namedText := req.NamedText

	code, top := c.Git(cwd, "rev-parse", "--show-toplevel")
	if code != 0 {
		if namedOurs {
			return fmt.Sprintf("%s %s runs outside a git clone (%s); cd into the clone first.", what, namedText, cwd)
		}
		return ""
	}
	remotes := c.OurRemotes(cwd)
	if len(remotes) == 0 {
		if namedOurs {
			return fmt.Sprintf("%s %s runs in %s, whose remotes (origin included) are not a nicodarge repository; "+
				"run it from that repository's own clone.", what, namedText, top)
		}
		return ""
	}
	if strings.HasPrefix(named, "nicodarge/") && !slices.ContainsFunc(remotes, func(o Remote) bool { return o.Slug == named }) {
		return fmt.Sprintf("%s %s runs in the clone of %s; "+
			"run it from the clone of the repository the pull request is for.", what, namedText, remotes[0].Slug)
	}

	if req.HeadUnreadable != "" {
		return fmt.Sprintf("%s runs in %s, a nicodarge clone, but %s. Give the branch as a literal "+
			"`-f head=<branch>` field, or open the pull request with `gh pr create --head <branch>`.", what, top, req.HeadUnreadable)
	}
	branch, branchSet := req.Head, req.HeadSet
	pinnedTip := ""
	switch {
	case req.Target != "":
		slug := named
		if slug == "" {
			slug = remotes[0].Slug
		}
		ref, sha, why := c.pullRequestHead(cwd, slug, req.Target)
		if why != "" {
			return fmt.Sprintf("%s %s: %s.", what, req.Target, why)
		}
		branch, pinnedTip = ref, sha
	case !branchSet:
		var out string
		code, out = c.Git(cwd, "symbolic-ref", "--short", "-q", "HEAD")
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

	tip := c.Rev(cwd, "refs/heads/"+branch)
	if tip == "" {
		return fmt.Sprintf("%s: branch %s does not exist in %s.", what, branch, top)
	}
	recorded := "pr-review-record clean " + tip
	if pinnedTip != "" && pinnedTip != tip {
		return fmt.Sprintf("%s: the pull request head is %s but local %s is %s; "+
			"push or fetch so they agree, then review and record that commit.", what, Short(pinnedTip), branch, Short(tip))
	}

	code, common := c.Git(cwd, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if code != 0 || common == "" {
		return fmt.Sprintf("%s: the git directory of %s could not be determined.", what, top)
	}
	var mine [][]string
	for _, fields := range c.Verdicts(filepath.Join(common, "pr-review-verdict")) {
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
			"Apply the findings, re-run pr-reviewer on the new commit and record it clean.", what, branch, last[2], Short(last[1]))
	}
	if last[1] != tip {
		return fmt.Sprintf("%s: %s is at %s but the last clean pr-reviewer verdict is for %s. "+
			"Re-run pr-reviewer on %s, then `%s`.", what, branch, Short(tip), Short(last[1]), Short(tip), recorded)
	}

	code, upstream := c.Git(cwd, "rev-parse", "--verify", "-q", branch+"@{upstream}")
	if code != 0 {
		upstream = ""
	}
	pushed := []string{upstream}
	for _, o := range remotes {
		pushed = append(pushed, c.Rev(cwd, "refs/remotes/"+o.Name+"/"+branch))
	}
	if !slices.Contains(pushed, tip) {
		var have []string
		for _, p := range pushed {
			if p != "" && !slices.Contains(have, Short(p)) {
				have = append(have, Short(p))
			}
		}
		slices.Sort(have)
		listed := "branch not pushed"
		if len(have) > 0 {
			listed = strings.Join(have, ", ")
		}
		return fmt.Sprintf("%s: %s at %s is not what origin has (%s). Push the reviewed "+
			"commit first (git fetch origin if you pushed from elsewhere).", what, branch, Short(tip), listed)
	}
	return ""
}
