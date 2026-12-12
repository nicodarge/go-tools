package claudegitshim

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

var compiledIn = map[string][]string{
	"git": {"/usr/bin/git", "/bin/git"},
	"gh":  {"/usr/bin/gh", "/bin/gh"},
}

// RunFunc runs path with args in dir under env and returns its standard output and exit code. An error
// is a program that could not be run at all.
type RunFunc func(dir string, env []string, path string, args ...string) (stdout string, code int, err error)

// ExecRun is the RunFunc that starts the process.
func ExecRun(dir string, env []string, path string, args ...string) (string, int, error) {
	var out bytes.Buffer
	cmd := &exec.Cmd{Path: path, Args: append([]string{filepath.Base(path)}, args...), Dir: dir, Env: env, Stdout: &out}
	err := cmd.Run()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		return "", 0, err
	}
	return out.String(), cmd.ProcessState.ExitCode(), nil
}

func (s *Shim) run(dir, path string, args ...string) (string, int, error) {
	if s.Run != nil {
		return s.Run(dir, s.Env, path, args...)
	}
	return ExecRun(dir, s.Env, path, args...)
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
