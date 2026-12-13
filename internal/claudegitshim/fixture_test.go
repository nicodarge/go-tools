package claudegitshim

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// world is a temporary HOME with the managed global configuration, and real git to read it with.
type world struct {
	t     *testing.T
	tmp   string
	home  string
	hooks string
	git   string
	env   []string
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
	w := &world{t: t, tmp: tmp, home: filepath.Join(tmp, "home"), hooks: filepath.Join(tmp, "hooks"), git: gitPath, files: map[string]string{}}
	for _, dir := range []string{w.home, w.hooks} {
		if err = os.MkdirAll(dir, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	w.write(filepath.Join(w.home, ".gitconfig"), "[core]\n\thooksPath = "+w.hooks+"\n[user]\n\temail = t@example.invalid\n\tname = T\n"+
		"[commit]\n\tgpgsign = false\n[init]\n\tdefaultBranch = production\n")
	w.env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + w.home, "GIT_CONFIG_NOSYSTEM=1", "LC_ALL=C"}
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

func (w *world) shim(cwd string, extraEnv ...string) *Shim {
	return &Shim{Env: append(append([]string{}, w.env...), extraEnv...), Cwd: cwd, HooksDir: w.hooks,
		RealPaths: map[string]string{"git": w.git, "gh": "/fake/gh"}}
}

// verdict appends a verdict line for the branch feat to the clone's pr-review-verdict file.
func (w *world) verdict(work, sha, verdict string) {
	w.t.Helper()
	path := filepath.Join(work, ".git", "pr-review-verdict")
	w.write(path, w.files[filepath.Clean(path)]+"feat "+sha+" "+verdict+"\n")
}

// scriptedRun answers the calls of the fake gh and hands everything else to the process.
type scriptedRun struct {
	answers map[string]string
	calls   [][]string
}

func (r *scriptedRun) run(dir string, env []string, path string, args ...string) (string, int, error) {
	if path != "/fake/gh" {
		return ExecRun(dir, env, path, args...)
	}
	r.calls = append(r.calls, args)
	if out, ok := r.answers[strings.Join(args, " ")]; ok {
		return out, 0, nil
	}
	return "", 1, nil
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
