package prreviewguard

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestMain(m *testing.M) {
	switch filepath.Base(os.Args[0]) {
	case "gh":
		os.Exit(fakeGH())
	case "pr-review-record":
		os.Exit(fakeRecord())
	}
	os.Exit(m.Run())
}

// fakeGH answers `gh pr view` from FAKE_GH_STDOUT, FAKE_GH_STDERR and FAKE_GH_EXIT.
func fakeGH() int {
	if out := os.Getenv("FAKE_GH_STDOUT"); out != "" {
		fmt.Println(out)
	}
	if text := os.Getenv("FAKE_GH_STDERR"); text != "" {
		fmt.Fprintln(os.Stderr, text)
	}
	code, _ := strconv.Atoi(os.Getenv("FAKE_GH_EXIT"))
	return code
}

// fakeRecord appends `<branch> <sha> <verdict> <merge base>` to the verdict file, as pr-review-record does.
func fakeRecord() int {
	if len(os.Args) < 2 {
		return 2
	}
	wd, err := os.Getwd()
	if err != nil {
		return 1
	}
	git := func(args ...string) string {
		out, _, _ := runIn(wd, os.Environ(), "git", args...)
		return out
	}
	sha := git("rev-parse", "HEAD")
	if len(os.Args) > 2 {
		sha = os.Args[2]
	}
	base := git("symbolic-ref", "--short", "-q", "refs/remotes/origin/HEAD")
	for _, candidate := range []string{"origin/production", "origin/main", "origin/master"} {
		if base == "" && git("rev-parse", "--verify", "-q", candidate+"^{commit}") != "" {
			base = candidate
		}
	}
	mergeBase := "-"
	if base != "" {
		if mb := git("merge-base", base, sha); mb != "" {
			mergeBase = mb
		}
	}
	branch := git("rev-parse", "--abbrev-ref", "HEAD")
	common := git("rev-parse", "--path-format=absolute", "--git-common-dir")
	f, err := os.OpenFile(filepath.Clean(filepath.Join(common, "pr-review-verdict")), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return 1
	}
	defer func() { _ = f.Close() }()
	if _, err = fmt.Fprintf(f, "%s %s %s %s\n", branch, sha, os.Args[1], mergeBase); err != nil {
		return 1
	}
	fmt.Printf("pr-review-record: %s %s %s\n", branch, strings.TrimSpace(sha)[:7], os.Args[1])
	return 0
}
