package prprecheck

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

type testRepo struct {
	t   *testing.T
	g   *gitRepo
	dir string
}

// newTestRepo makes an empty repository whose git ignores every user and system configuration.
func newTestRepo(t *testing.T) *testRepo {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_AUTHOR_NAME", "t")
	t.Setenv("GIT_AUTHOR_EMAIL", "t@example.invalid")
	t.Setenv("GIT_COMMITTER_NAME", "t")
	t.Setenv("GIT_COMMITTER_EMAIL", "t@example.invalid")
	dir := t.TempDir()
	g, err := openRepo(dir)
	if err != nil {
		t.Fatal(err)
	}
	r := &testRepo{t: t, g: g, dir: dir}
	r.git("init", "-q", "-b", "production")
	return r
}

func (r *testRepo) git(args ...string) string {
	r.t.Helper()
	out, err := r.g.output(context.Background(), args...)
	if err != nil {
		r.t.Fatalf("git %v: %v", args, err)
	}
	return out
}

func (r *testRepo) write(name, content string) {
	r.t.Helper()
	p := filepath.Join(r.dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		r.t.Fatal(err)
	}
}

func (r *testRepo) remove(name string) {
	r.t.Helper()
	if err := os.Remove(filepath.Join(r.dir, name)); err != nil {
		r.t.Fatal(err)
	}
}

func (r *testRepo) commit(msg string) string {
	r.t.Helper()
	r.git("add", "-A")
	r.git("-c", "commit.gpgsign=false", "commit", "-q", "-m", msg)
	return strings.TrimSpace(r.git("rev-parse", "HEAD"))
}

type result struct {
	code           int
	stdout, stderr string
}

// precheck runs the command line against the repository.
func (r *testRepo) precheck(base, head, body string, extra ...string) result {
	r.t.Helper()
	bodyFile := filepath.Join(r.t.TempDir(), "body.md")
	if err := os.WriteFile(bodyFile, []byte(body), 0o600); err != nil {
		r.t.Fatal(err)
	}
	args := append([]string{"--repo", r.dir, "--base", base, "--head", head, "--body-file", bodyFile}, extra...)
	var out, errOut bytes.Buffer
	code := Main(args, &out, &errOut)
	return result{code: code, stdout: out.String(), stderr: errOut.String()}
}

// lines is the stdout of a result without its trailing newline, "" when empty.
func (res result) lines() []string {
	s := strings.TrimSuffix(res.stdout, "\n")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

// tsv builds the expected line of a finding in the default format.
func tsv(check, p string, line int, subject, msg string) string {
	return strings.Join([]string{check, p, strconv.Itoa(line), subject, msg}, "\t")
}
