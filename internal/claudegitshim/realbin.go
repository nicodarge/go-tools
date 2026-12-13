package claudegitshim

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

var compiledIn = map[string][]string{
	"git": {"/usr/bin/git", "/bin/git"},
	"gh":  {"/usr/bin/gh", "/bin/gh"},
}

// Every process the shim starts to judge a call is bounded: a call that passes its limit is killed and
// refused, never waited for and never let through.
const (
	// gitTimeout bounds one local git call: a configuration read, a ref lookup.
	gitTimeout = 5 * time.Second
	// ghLocalTimeout bounds the gh call that reads only gh's own configuration (`gh alias list`).
	ghLocalTimeout = 5 * time.Second
	// ghAPITimeout bounds the gh call that reaches the GitHub API (the head of a readied pull request).
	ghAPITimeout = 15 * time.Second
	// reviewDeadline bounds the whole verdict check of `gh pr create` and `gh pr ready`, however many git
	// calls it makes; each call gets what is left of it when that is less than its own limit.
	reviewDeadline = 30 * time.Second
	// waitDelay is how long a finished process may keep its output open before the call is an error.
	waitDelay = time.Second
)

// ErrTimeout is the error of a process that was killed for passing its limit.
var ErrTimeout = errors.New("timed out")

// RunFunc runs path with args in dir under env and returns its standard output and exit code. An error
// is a program that could not be run at all.
type RunFunc func(dir string, env []string, path string, args ...string) (stdout string, code int, err error)

// ExecRun is the RunFunc that starts the process, bounded by gitTimeout.
func ExecRun(dir string, env []string, path string, args ...string) (string, int, error) {
	return ExecRunWithin(gitTimeout, dir, env, path, args...)
}

// ExecRunWithin starts the process and kills it when it has not ended after timeout, which is an error
// that wraps ErrTimeout.
func ExecRunWithin(timeout time.Duration, dir string, env []string, path string, args ...string) (string, int, error) {
	var out bytes.Buffer
	cmd := &exec.Cmd{Path: path, Args: append([]string{filepath.Base(path)}, args...), Dir: dir, Env: env, Stdout: &out, WaitDelay: waitDelay}
	if err := cmd.Start(); err != nil {
		return "", 0, err
	}
	var waited error
	done := make(chan struct{})
	go func() {
		waited = cmd.Wait()
		close(done)
	}()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-done:
		var exit *exec.ExitError
		if waited != nil && !errors.As(waited, &exit) {
			return "", 0, waited
		}
	case <-timer.C:
		_ = cmd.Process.Kill()
		<-done
		return "", 0, fmt.Errorf("%s %w after %s", filepath.Base(path), ErrTimeout, timeout)
	}
	return out.String(), cmd.ProcessState.ExitCode(), nil
}

// run runs a real tool and gives it timeout; a Run the shim was given is answerable for its own bound.
func (s *Shim) run(timeout time.Duration, dir, path string, args ...string) (string, int, error) {
	return s.runWith(s.Env, timeout, dir, path, args...)
}

// runWith is run with another environment.
func (s *Shim) runWith(env []string, timeout time.Duration, dir, path string, args ...string) (string, int, error) {
	if s.Run != nil {
		return s.Run(dir, env, path, args...)
	}
	return ExecRunWithin(timeout, dir, env, path, args...)
}

func (s *Shim) isSelf(info os.FileInfo) bool {
	return s.Self != nil && os.SameFile(s.Self, info)
}

func executable(path string) (os.FileInfo, bool) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
		return nil, false
	}
	return info, true
}

// realBinary is the program the call is handed to: the first compiled-in location that holds an
// executable that is not the shim, else the first PATH entry that does, never the directory the shim
// was started from.
func (s *Shim) realBinary(name string) (string, error) {
	if path, ok := s.RealPaths[name]; ok {
		return path, nil
	}
	for _, path := range compiledIn[name] {
		if info, ok := executable(path); ok && !s.isSelf(info) {
			return path, nil
		}
	}
	own := ""
	if strings.Contains(s.Argv0, "/") {
		if dir, err := filepath.EvalSymlinks(filepath.Dir(s.Argv0)); err == nil {
			own = dir
		}
	}
	for _, dir := range filepath.SplitList(getenv(s.Env, "PATH")) {
		if dir == "" {
			dir = "."
		}
		if resolved, err := filepath.EvalSymlinks(dir); err == nil && own != "" && resolved == own {
			continue
		}
		path := filepath.Join(dir, name)
		if info, ok := executable(path); ok && !s.isSelf(info) {
			return path, nil
		}
	}
	return "", fmt.Errorf("no real %s found: none of %s and no other PATH entry has one", name, strings.Join(compiledIn[name], ", "))
}
