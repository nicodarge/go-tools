package prreviewguard

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

type corpus struct {
	Stubs map[string]string `json:"stubs"`
	Cases []corpusCase      `json:"cases"`
}

type corpusCase struct {
	Name       string  `json:"name"`
	Want       int     `json:"want"`
	Substr     *string `json:"substr"`
	Entrypoint *string `json:"entrypoint"`
	Payload    string  `json:"payload"`
	Cwd        *string `json:"cwd"`
	PathPrefix *string `json:"path_prefix"`
}

var (
	echoStdout = regexp.MustCompile(`^echo '(.*)'$`)
	headMarker = regexp.MustCompile(`@HEAD:([a-z_]+)@`)
)

// stubEnv turns the gh stub script of the corpus into the environment the test binary's fake gh reads.
func stubEnv(script string, fx *fixture) []string {
	script = headMarker.ReplaceAllStringFunc(script, func(m string) string {
		return fx.git(fx.repo[headMarker.FindStringSubmatch(m)[1]], "rev-parse", "HEAD")
	})
	switch {
	case strings.HasPrefix(script, "echo boom"):
		return []string{"FAKE_GH_STDERR=boom", "FAKE_GH_EXIT=1"}
	case echoStdout.MatchString(script):
		return []string{"FAKE_GH_STDOUT=" + echoStdout.FindStringSubmatch(script)[1]}
	default:
		return []string{"FAKE_GH_STDOUT=" + strings.TrimPrefix(script, "echo ")}
	}
}

// buildAll creates the repositories of the corpus, in the order its source suite creates them.
func buildAll(fx *fixture) {
	fx.build("unreviewed")
	reviewed := fx.build("reviewed")
	fx.record(reviewed, "clean")
	needs := fx.build("needs_changes")
	fx.record(needs, "needs-changes")
	regressed := fx.build("regressed")
	fx.record(regressed, "clean")
	fx.record(regressed, "needs-changes")
	recleaned := fx.build("recleaned")
	fx.record(recleaned, "needs-changes")
	fx.record(recleaned, "clean")
	stale := fx.build("stale")
	fx.record(stale, "clean")
	fx.commit(stale, "three")
	fx.git(stale, "push", "-q", "--no-verify", "origin", "feat")
	unpushed := fx.build("unpushed")
	fx.commit(unpushed, "three")
	fx.record(unpushed, "clean")
	neverPushed := fx.build("never_pushed")
	fx.git(neverPushed, "checkout", "-qb", "local-only")
	fx.commit(neverPushed, "three")
	fx.record(neverPushed, "clean")
	otherBranch := fx.build("other_branch")
	fx.record(otherBranch, "clean")
	fx.git(otherBranch, "checkout", "-qb", "feat2")
	fx.commit(otherBranch, "three")
	fx.git(otherBranch, "push", "-q", "--no-verify", "-u", "origin", "feat2")
	detached := fx.build("detached")
	fx.record(detached, "clean")
	fx.git(detached, "checkout", "-q", "--detach")
	crlf := fx.build("crlf")
	common := fx.git(crlf, "rev-parse", "--path-format=absolute", "--git-common-dir")
	fx.writeFile(filepath.Join(common, "pr-review-verdict"), "feat "+fx.git(crlf, "rev-parse", "HEAD")+" clean\r\n")
	junk := fx.build("junk")
	common = fx.git(junk, "rev-parse", "--path-format=absolute", "--git-common-dir")
	fx.writeFile(filepath.Join(common, "pr-review-verdict"), "feat\nfeat only-two\n")
	worktree := filepath.Join(fx.tmp, "reviewed_wt")
	fx.git(reviewed, "worktree", "add", "-q", worktree, "-b", "wt", "feat")
	fx.git(worktree, "push", "-q", "--no-verify", "-u", "origin", "wt")
	for index, origin := range []string{
		"git@github.com:nicodarge/{name}.git", "ssh://git@github.com/nicodarge/{name}",
		"https://user:token@github.com/nicodarge/{name}", "https://github.com/NicoDarge/{name}.git",
		"https://github.com/nicodarge/{name}/", "git@github-nico:nicodarge/{name}.git",
		"ssh://git@github-nico/nicodarge/{name}", "ssh://git@github-nico:2222/nicodarge/{name}.git",
		"git@gitlab.com:nicodarge/{name}.git",
	} {
		fx.build("origin_"+strconv.Itoa(index), origin)
	}
	for index, origin := range []string{
		"https://github.com/someone/{name}.git", "https://github.com/nicodarge-fork/{name}.git",
		"https://github.com.example.invalid/nicodarge/{name}.git", "https://notgithub.com/nicodarge/{name}.git",
		"https://github.com/someone/nicodarge/{name}.git", "git@github-nico:someone/{name}.git",
		"git@github-nico:nicodarge-fork/{name}.git", "ssh://deploy@github-nico/nicodarge/{name}.git",
		"ssh://git@github-nico/someone/{name}.git",
	} {
		fx.build("foreign_"+strconv.Itoa(index), origin)
	}
	fx.build("origin_alias", "git@github-nico:nicodarge/{name}.git")
	fx.bareGit("init", "-q", filepath.Join(fx.tmp, "no_origin"))
	if err := os.Mkdir(filepath.Join(fx.tmp, "plain_dir"), 0o750); err != nil {
		fx.t.Fatal(err)
	}
	apiRepo := fx.build("api_repo")
	fx.record(apiRepo, "clean")
	fx.git(apiRepo, "checkout", "-qb", "unrev")
	fx.commit(apiRepo, "three")
	fx.git(apiRepo, "push", "-q", "--no-verify", "-u", "origin", "unrev")
	fx.git(apiRepo, "checkout", "-q", "feat")
}

func loadCorpus(t *testing.T) corpus {
	t.Helper()
	data, err := os.ReadFile("testdata/parity.json")
	if err != nil {
		t.Fatal(err)
	}
	var c corpus
	if err = json.Unmarshal(data, &c); err != nil {
		t.Fatal(err)
	}
	return c
}

type difference struct {
	want   int
	substr string
	why    string
}

var intentional = map[string]difference{}

func TestParityCorpus(t *testing.T) {
	c := loadCorpus(t)
	fx := newFixture(t)
	buildAll(fx)
	sub := func(s string) string { return strings.ReplaceAll(s, "@TMP@", fx.tmp) }
	different := 0
	for _, tc := range c.Cases {
		in := invocation{entrypoint: tc.Entrypoint}
		if tc.Cwd != nil {
			in.procCwd = sub(*tc.Cwd)
		}
		if tc.PathPrefix != nil {
			in.withGH = true
			in.ghEnv = stubEnv(c.Stubs[*tc.PathPrefix], fx)
		}
		code, stderr, _ := fx.run(sub(tc.Payload), in)
		want, substr := tc.Want, ""
		if tc.Substr != nil {
			substr = *tc.Substr
		}
		if diff, ok := intentional[tc.Name]; ok {
			want, substr = diff.want, diff.substr
		}
		switch {
		case code != want:
			different++
			t.Errorf("%s: exit %d, want %d (%s)", tc.Name, code, want, strings.TrimSpace(stderr))
		case !strings.Contains(stderr, substr):
			different++
			t.Errorf("%s: stderr %q lacks %q", tc.Name, strings.TrimSpace(stderr), substr)
		}
	}
	t.Logf("%d corpus cases, %d differ", len(c.Cases), different)
}
