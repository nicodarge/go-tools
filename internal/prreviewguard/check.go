package prreviewguard

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

var originPattern = regexp.MustCompile(`(?i)^(?:https://(?:[^@/]+@)?github\.com/|ssh://git@[^/@\s]+/|git@[^:/@\s]+:)nicodarge/([^/]+?)(?:\.git)?/?$`)

func repoSlug(spec string) string {
	parts := strings.Split(strings.Trim(strings.TrimSpace(spec), "/"), "/")
	if len(parts) >= 2 {
		return strings.ToLower(parts[len(parts)-2] + "/" + parts[len(parts)-1])
	}
	return ""
}

func (r *runner) checkBypass(h *hit, cwd string, known bool) string {
	if !known {
		return h.reason + " It runs in a directory this hook cannot determine (a cd or -C to a variable, a " +
			"substitution, `cd -`, a path that does not exist, or popd); use a literal existing path."
	}
	if code, _ := r.git(cwd, "rev-parse", "--show-toplevel"); code != 0 {
		return ""
	}
	if code, url := r.git(cwd, "remote", "get-url", "origin"); code == 0 && originPattern.MatchString(url) {
		return h.reason
	}
	return ""
}

type prInfo struct {
	HeadRefName string `json:"headRefName"`
	HeadRefOid  string `json:"headRefOid"`
}

func (r *runner) pullRequestHead(h *hit, cwd string) (prInfo, bool) {
	args := []string{"pr", "view", h.target, "--json", "headRefName,headRefOid"}
	if h.repo != "" {
		args = append(args, "-R", h.repo)
	}
	res, err := r.exec(cwd, ghTimeout, "gh", args...)
	if err != nil || res.code != 0 {
		return prInfo{}, false
	}
	var info prInfo
	if json.Unmarshal([]byte(res.stdout), &info) != nil || info.HeadRefName == "" || info.HeadRefOid == "" {
		return prInfo{}, false
	}
	return info, true
}

func readVerdicts(path string) [][]string {
	data, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		return nil
	}
	var lines [][]string
	for _, line := range strings.Split(strings.ToValidUTF8(string(data), "�"), "\n") {
		lines = append(lines, strings.Fields(strings.ReplaceAll(line, "\r", "")))
	}
	return lines
}

func short(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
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
	named := ""
	if h.repo != "" {
		named = repoSlug(h.repo)
	}
	namedOurs := strings.HasPrefix(named, "nicodarge/") || h.envRepo
	namedText := "-R " + h.repo
	switch {
	case h.api && h.repo != "":
		namedText = "repository " + h.repo
	case h.repo == "":
		namedText = "-R GH_REPO"
	}

	if !known {
		return what + " runs in a directory this hook cannot determine (a cd to a variable, a substitution, " +
			"`cd -`, a path that does not exist, or popd). Run it as `cd <clone> && gh pr ...` with a " +
			"literal existing path."
	}
	code, top := r.git(cwd, "rev-parse", "--show-toplevel")
	if code != 0 {
		if namedOurs {
			return fmt.Sprintf("%s %s runs outside a git clone (%s); cd into the clone first.", what, namedText, cwd)
		}
		return ""
	}
	code, url := r.git(cwd, "remote", "get-url", "origin")
	var match []string
	if code == 0 {
		match = originPattern.FindStringSubmatch(url)
	}
	if match == nil {
		if namedOurs {
			return fmt.Sprintf("%s %s runs in %s, whose origin is not a nicodarge repository; "+
				"run it from that repository's own clone.", what, namedText, top)
		}
		return ""
	}
	if strings.HasPrefix(named, "nicodarge/") && named != "nicodarge/"+strings.ToLower(match[1]) {
		return fmt.Sprintf("%s %s runs in the clone of nicodarge/%s; "+
			"run it from the clone of the repository the pull request is for.", what, namedText, match[1])
	}

	if h.headUnreadable != "" {
		return fmt.Sprintf("%s runs in %s, a nicodarge clone, but %s. Give the branch as a literal "+
			"`-f head=<branch>` field, or open the pull request with `gh pr create --head <branch>`.", what, top, h.headUnreadable)
	}
	branch, branchSet := h.head, h.headSet
	pinnedTip := ""
	switch {
	case h.action == actionReady && h.target != "":
		info, ok := r.pullRequestHead(h, cwd)
		if !ok {
			return fmt.Sprintf("%s %s: the pull request's head branch could not be read with gh.", what, h.target)
		}
		branch, pinnedTip = info.HeadRefName, info.HeadRefOid
	case !branchSet:
		var out string
		code, out = r.git(cwd, "symbolic-ref", "--short", "-q", "HEAD")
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

	tip := r.rev(cwd, "refs/heads/"+branch)
	if tip == "" {
		return fmt.Sprintf("%s: branch %s does not exist in %s.", what, branch, top)
	}
	recorded := "pr-review-record clean " + tip
	if pinnedTip != "" && pinnedTip != tip {
		return fmt.Sprintf("%s: the pull request head is %s but local %s is %s; "+
			"push or fetch so they agree, then review and record that commit.", what, short(pinnedTip), branch, short(tip))
	}

	code, common := r.git(cwd, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if code != 0 || common == "" {
		return fmt.Sprintf("%s: the git directory of %s could not be determined.", what, top)
	}
	var mine [][]string
	for _, fields := range readVerdicts(filepath.Join(common, "pr-review-verdict")) {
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

	code, upstream := r.git(cwd, "rev-parse", "--verify", "-q", branch+"@{upstream}")
	if code != 0 {
		upstream = ""
	}
	origin := r.rev(cwd, "refs/remotes/origin/"+branch)
	if tip != upstream && tip != origin {
		var have []string
		for _, p := range []string{upstream, origin} {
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
