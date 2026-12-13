package reviewverdict

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// world is a temporary HOME and real git to read it with.
type world struct {
	t   *testing.T
	tmp string
	git string
	env []string
	// files is what write last put in each file, so a record is appended to without reading it back.
	files map[string]string
}

func newWorld(t *testing.T) *world {
	t.Helper()
	gitPath, err := systemTool("git")
	if err != nil {
		t.Skip("git is not installed")
	}
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	w := &world{t: t, tmp: tmp, git: gitPath, files: map[string]string{}}
	home := filepath.Join(tmp, "home")
	w.mkdir(home)
	w.write(filepath.Join(home, ".gitconfig"), "[user]\n\temail = t@example.invalid\n\tname = T\n"+
		"[commit]\n\tgpgsign = false\n[init]\n\tdefaultBranch = production\n")
	w.env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "GIT_CONFIG_NOSYSTEM=1", "LC_ALL=C"}
	return w
}

func (w *world) write(path, text string) {
	w.t.Helper()
	w.files[filepath.Clean(path)] = text
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) mkdir(path string) string {
	w.t.Helper()
	if err := os.MkdirAll(path, 0o750); err != nil {
		w.t.Fatal(err)
	}
	return path
}

// run runs real git with the world's environment.
func (w *world) run(dir string, args ...string) string {
	w.t.Helper()
	var out, errBuf bytes.Buffer
	cmd := &exec.Cmd{Path: w.git, Args: append([]string{"git"}, args...), Dir: dir, Env: w.env, Stdout: &out, Stderr: &errBuf}
	if err := cmd.Run(); err != nil {
		w.t.Fatalf("git %v: %v: %s", args, err, errBuf.String())
	}
	return strings.TrimSpace(out.String())
}

// gitFunc is the Git of a Checker over real git.
func (w *world) gitFunc(cwd string, args ...string) (int, string) {
	var out bytes.Buffer
	cmd := &exec.Cmd{Path: w.git, Args: append([]string{"git", "-C", cwd}, args...), Env: w.env, Stdout: &out}
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return 0, strings.TrimSpace(out.String())
	case errors.As(err, &exit):
		return exit.ExitCode(), strings.TrimSpace(out.String())
	}
	w.t.Fatalf("git %v: %v", args, err)
	return -1, ""
}

// repo makes a clone whose fetch URL is origin and whose pushes go to a local bare repository, with the
// branches production and feat pushed.
func (w *world) repo(name, origin string) string {
	w.t.Helper()
	bare := filepath.Join(w.tmp, name+".git")
	work := filepath.Join(w.tmp, name)
	w.run("", "init", "--bare", "-q", bare)
	w.run("", "init", "-q", work)
	w.write(filepath.Join(work, "f"), "one")
	w.run(work, "add", "f")
	w.run(work, "commit", "-qm", "one")
	w.run(work, "remote", "add", "origin", origin)
	w.run(work, "remote", "set-url", "--push", "origin", bare)
	w.run(work, "push", "-q", "origin", "production")
	w.run(work, "checkout", "-qb", "feat")
	w.write(filepath.Join(work, "f"), "two")
	w.run(work, "commit", "-qam", "two")
	w.run(work, "push", "-q", "-u", "origin", "feat")
	return work
}

// verdict appends a verdict line to the clone's pr-review-verdict file.
func (w *world) verdict(work, branch, sha, verdict string) {
	w.t.Helper()
	path := filepath.Join(work, ".git", "pr-review-verdict")
	w.write(path, w.files[filepath.Clean(path)]+branch+" "+sha+" "+verdict+"\n")
}

// agentRecord writes the text as the clone's gro-review-verdict file, the record of the agents' review_record.
func (w *world) agentRecord(work, text string) {
	w.t.Helper()
	w.write(filepath.Join(work, ".git", AgentRecordFile), text)
}

// systemTool is the program name stands for, found at its system location first and only then on PATH:
// under claude-git-shim PATH starts with the shim, which would judge the calls that build a fixture with
// an isolated git configuration.
func systemTool(name string) (string, error) {
	for _, dir := range []string{"/usr/bin", "/bin", "/usr/local/bin"} {
		path := filepath.Join(dir, name)
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0 {
			return path, nil
		}
	}
	return exec.LookPath(name)
}
