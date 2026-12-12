package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestRunExitCodes(t *testing.T) {
	dir := t.TempDir()
	profile := func(text string, mode os.FileMode) string {
		path := filepath.Join(dir, strings.ReplaceAll(text, "\n", "_")+mode.String())
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
		return path
	}
	env := []string{"PATH=/usr/bin:/bin", "HOME=" + dir, "GIT_CONFIG_NOSYSTEM=1"}
	tests := []struct {
		name     string
		argv     []string
		profile  string
		owner    int
		exitErr  error
		wantCode int
		wantErr  string // a substring of standard error
		wantExec bool
	}{
		{name: "a call that passes is handed to exec, which fails", argv: []string{"git", "--version"}, profile: "absent",
			exitErr: errors.New("boom"), wantCode: exitNoExec, wantErr: "claude-git-shim: cannot run", wantExec: true},
		{name: "a refused call", argv: []string{"git", "push", "--no-verify"}, profile: "absent", wantCode: exitRefused,
			wantErr: "claude-git-shim: refused: git push --no-verify"},
		{name: "a name that is neither git nor gh", argv: []string{"claude-git-shim"}, profile: "absent", wantCode: exitRefused, wantErr: "usage"},
		{name: "an unknown profile", argv: []string{"git", "--version"}, profile: profile("bogus\n", 0o644), owner: os.Getuid(),
			wantCode: exitRefused, wantErr: "unknown profile"},
		{name: "a profile owned by another uid", argv: []string{"git", "--version"}, profile: profile("sandbox\n", 0o644), owner: os.Getuid() + 1,
			wantCode: exitRefused, wantErr: "not owned by uid"},
		{name: "a sandbox profile that passes", argv: []string{"git", "--version"}, profile: profile("sandbox\n", 0o644), owner: os.Getuid(),
			exitErr: errors.New("boom"), wantCode: exitNoExec, wantExec: true},
		{name: "a sandbox profile still refuses --no-verify", argv: []string{"git", "commit", "--no-verify"}, profile: profile("sandbox\n", 0o644),
			owner: os.Getuid(), wantCode: exitRefused, wantErr: "skips the managed hooks"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := tc.profile
			if path == "absent" {
				path = filepath.Join(dir, "no-such-profile")
			}
			var stderr bytes.Buffer
			var execArgv []string
			execve := func(_ string, argv, _ []string) error {
				execArgv = argv
				return tc.exitErr
			}
			got := run(tc.argv, env, &stderr, execve, path, tc.owner)
			if got != tc.wantCode {
				t.Fatalf("exit %d, want %d (stderr %q)", got, tc.wantCode, stderr.String())
			}
			if !strings.Contains(stderr.String(), tc.wantErr) {
				t.Errorf("stderr %q lacks %q", stderr.String(), tc.wantErr)
			}
			if tc.wantExec != (execArgv != nil) {
				t.Errorf("exec called = %v, want %v", execArgv != nil, tc.wantExec)
			}
			if tc.wantExec && !slices.Equal(execArgv[1:], tc.argv[1:]) {
				t.Errorf("exec argv %v, want the call's %v", execArgv, tc.argv)
			}
		})
	}
}
