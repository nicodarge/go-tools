package prreviewguard

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/nicodarge/go-tools/internal/reviewverdict"
)

const (
	gitTimeout = 20 * time.Second
	ghTimeout  = 30 * time.Second
	// waitDelay is how long a process that ended, or was killed at its limit, may keep its output open
	// (a descendant holding the pipe) before the call is an error.
	waitDelay = time.Second
)

// failure is the panic value of a guard that broke: the call is refused rather than let through.
type failure struct{ err error }

func fail(format string, args ...any) {
	panic(failure{err: fmt.Errorf(format, args...)})
}

type runner struct {
	env      []string
	deadline time.Time
	spelled  spelled
}

func (r *runner) getenv(name string) string {
	prefix := name + "="
	value := ""
	for _, kv := range r.env {
		if strings.HasPrefix(kv, prefix) {
			value = kv[len(prefix):]
		}
	}
	return value
}

func (r *runner) lookPath(name string) string {
	for _, dir := range filepath.SplitList(r.getenv("PATH")) {
		if dir == "" {
			dir = "."
		}
		path := filepath.Join(dir, name)
		if info, err := os.Stat(path); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			return path
		}
	}
	return ""
}

type result struct {
	code   int
	stdout string
	stderr string
}

var (
	errTimeout  = errors.New("timed out")
	errDeadline = errors.New("the hook's overall deadline passed")
)

func (r *runner) exec(dir string, timeout time.Duration, name string, args ...string) (result, error) {
	if remaining := time.Until(r.deadline); remaining <= 0 {
		return result{}, errDeadline
	} else if remaining < timeout {
		timeout = remaining
	}
	path := name
	if !strings.Contains(name, "/") {
		path = r.lookPath(name)
	}
	if path == "" {
		return result{}, fmt.Errorf("%s: not found in PATH", name)
	}
	var stdout, stderr bytes.Buffer
	cmd := &exec.Cmd{Path: path, Args: append([]string{name}, args...), Env: r.env, Dir: dir, Stdout: &stdout, Stderr: &stderr, WaitDelay: waitDelay}
	if err := cmd.Start(); err != nil {
		return result{}, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		var exit *exec.ExitError
		if err != nil && !errors.As(err, &exit) {
			return result{}, err
		}
	case <-time.After(timeout):
		_ = cmd.Process.Kill()
		return result{}, errors.Join(errTimeout, <-done)
	}
	return result{code: cmd.ProcessState.ExitCode(), stdout: stdout.String(), stderr: stderr.String()}, nil
}

// git runs `git -C cwd args...`: its exit code and trimmed standard output. A git that cannot run is
// a failure of the guard.
func (r *runner) git(cwd string, args ...string) (int, string) {
	res, err := r.exec("", gitTimeout, "git", append([]string{"-C", cwd}, args...)...)
	if err != nil {
		fail("git %s: %v", strings.Join(args, " "), err)
	}
	return res.code, strings.TrimSpace(res.stdout)
}

// verdicts is the shared verdict decision, run through this runner's git.
func (r *runner) verdicts() reviewverdict.Checker {
	return reviewverdict.Checker{Git: r.git, GH: r.gh}
}

// gh runs `gh args...`; a gh that cannot run or passes its limit is an error the verdict decision refuses on.
func (r *runner) gh(cwd string, args ...string) (stdout string, code int, err error) {
	res, err := r.exec(cwd, ghTimeout, "gh", args...)
	if errors.Is(err, errTimeout) {
		err = errTimeout
	}
	return res.stdout, res.code, err
}

func (r *runner) rev(cwd, ref string) string { return r.verdicts().Rev(cwd, ref) }
