package claudegitshim

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// noRealGit stands in for the real git where no path to it exists: it lists status as a built-in and finds
// no configuration.
func noRealGit(_ string, _ []string, _ string, args ...string) (string, int, error) {
	if len(args) > 0 && strings.HasPrefix(args[0], "--list-cmds=") {
		return "status\n", 0, nil
	}
	return "", 1, nil
}

func TestDecideDispatchesOnTheNameItWasStartedAs(t *testing.T) {
	tests := []struct {
		name    string
		argv    []string
		wantErr string
	}{
		{"git", []string{"git", "status"}, ""},
		{"gh", []string{"/usr/local/libexec/claude-shims/gh", "repo", "view"}, ""},
		{"other name", []string{"claude-git-shim", "status"}, "usage"},
		{"git-like name", []string{"gitx"}, "usage"},
		{"no argv", nil, "usage"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := &Shim{Env: []string{"PATH=/nonexistent"}, RealPaths: map[string]string{"git": "/real/git", "gh": "/real/gh"}, Run: noRealGit}
			d := s.Decide(tc.argv)
			if tc.wantErr == "" {
				if d.Refusal != "" || !strings.HasPrefix(d.Path, "/real/") {
					t.Fatalf("got %+v, want a pass through", d)
				}
				if d.Args[0] != filepath.Base(tc.argv[0]) || !slices.Equal(d.Args[1:], tc.argv[1:]) {
					t.Errorf("argv changed: %v from %v", d.Args, tc.argv)
				}
				return
			}
			if !strings.HasPrefix(d.Refusal, tc.wantErr) {
				t.Fatalf("got %+v, want a refusal starting with %q", d, tc.wantErr)
			}
		})
	}
}

func TestDecideCountsHops(t *testing.T) {
	tests := []struct {
		name    string
		env     []string
		want    string
		refused bool
	}{
		{"none yet", nil, "CLAUDE_GIT_SHIM_HOPS=1", false},
		{"second", []string{"CLAUDE_GIT_SHIM_HOPS=1"}, "CLAUDE_GIT_SHIM_HOPS=2", false},
		{"third", []string{"CLAUDE_GIT_SHIM_HOPS=2"}, "CLAUDE_GIT_SHIM_HOPS=3", false},
		{"past three", []string{"CLAUDE_GIT_SHIM_HOPS=3"}, "", true},
		{"far past", []string{"CLAUDE_GIT_SHIM_HOPS=40"}, "", true},
		{"not a count", []string{"CLAUDE_GIT_SHIM_HOPS=x"}, "", true},
		{"negative", []string{"CLAUDE_GIT_SHIM_HOPS=-1"}, "", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := &Shim{Env: tc.env, RealPaths: map[string]string{"git": "/real/git"}}
			d := s.Decide([]string{"git", "--version"})
			if tc.refused != (d.Refusal != "") {
				t.Fatalf("got %+v, refused want %v", d, tc.refused)
			}
			if !tc.refused && !slices.Contains(d.Env, tc.want) {
				t.Errorf("env %v lacks %s", d.Env, tc.want)
			}
		})
	}
}

func TestNormalizeEnvKeepsTheLastValueOfADuplicate(t *testing.T) {
	got := normalizeEnv([]string{"A=1", "B=2", "A=3", "C="})
	want := []string{"B=2", "A=3", "C="}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestRealBinaryNeverResolvesToTheShim(t *testing.T) {
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	shimDir := filepath.Join(tmp, "shims")
	realDir := filepath.Join(tmp, "real")
	otherDir := filepath.Join(tmp, "other")
	for _, dir := range []string{shimDir, realDir, otherDir} {
		if err = os.MkdirAll(dir, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	selfPath, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh is not installed")
	}
	self, err := os.Stat(selfPath)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(selfPath, filepath.Join(shimDir, "git")); err != nil {
		t.Fatal(err)
	}
	testBinary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	realGit := filepath.Join(realDir, "git")
	if err = os.Symlink(testBinary, realGit); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(selfPath, filepath.Join(otherDir, "gh")); err != nil {
		t.Fatal(err)
	}
	saved := compiledIn
	t.Cleanup(func() { compiledIn = saved })

	tests := []struct {
		name     string
		compiled []string
		path     string
		argv0    string
		want     string
		wantErr  bool
	}{
		{"compiled-in wins over PATH", []string{realGit}, shimDir, "git", realGit, false},
		{"compiled-in that is the shim is skipped", []string{filepath.Join(shimDir, "git")}, shimDir + ":" + realDir, "git", realGit, false},
		{"the directory the shim started from is skipped", []string{"/nonexistent/git"}, shimDir + ":" + realDir, filepath.Join(shimDir, "git"), realGit, false},
		{"a PATH entry that holds the shim is skipped by identity", []string{"/nonexistent/git"}, shimDir + ":" + realDir, "git", realGit, false},
		{"nothing real is an error", []string{"/nonexistent/git"}, shimDir, "git", "", true},
		{"a symlink to the shim in another directory is skipped", []string{"/nonexistent/gh"}, otherDir, "gh", "", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			name := filepath.Base(tc.argv0)
			compiledIn = map[string][]string{name: tc.compiled}
			s := &Shim{Env: []string{"PATH=" + tc.path}, Self: self, Argv0: tc.argv0}
			got, gotErr := s.realBinary(name)
			if (gotErr != nil) != tc.wantErr || got != tc.want {
				t.Fatalf("got %q, %v; want %q, error %v", got, gotErr, tc.want, tc.wantErr)
			}
		})
	}
}
