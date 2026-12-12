// Package claudegitshim is the program that stands in front of git and gh inside Claude Code's shell
// commands. It is installed as two symlinks, git and gh, in a directory the shell puts first in PATH; it
// judges the real argv and the real environment of the call, which a hook that reads the command text
// can only guess at, and then either refuses with exit 2 or replaces itself with the real binary.
package claudegitshim

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	// ManagedHooksDir is the directory the global core.hooksPath points at on a managed workstation
	// (gr_devtools::githooks, parameter hooks_dir).
	ManagedHooksDir = "/usr/local/share/git-hooks"

	hopsVariable = "CLAUDE_GIT_SHIM_HOPS"
	maxHops      = 3
	maxFileBytes = 4 << 20
)

// Decision is what to do with one call: refuse it, or exec Path with Args and Env.
type Decision struct {
	Refusal string
	Path    string
	Args    []string
	Env     []string
}

// Shim holds what a decision reads. The zero value of every optional field is the production default.
type Shim struct {
	// Env is the environment of the call.
	Env []string
	// Cwd is the working directory of the call.
	Cwd string
	// Self is the shim's own executable, so that it never resolves to itself.
	Self os.FileInfo
	// Argv0 is the path the shim was started as.
	Argv0 string
	// Profile is the rule set; the zero value is the workstation profile.
	Profile Profile
	// HooksDir is the managed hooks directory; ManagedHooksDir when empty.
	HooksDir string
	// RealPaths overrides the search for the real binaries, by name.
	RealPaths map[string]string
	// Run runs a real tool; the default starts the process.
	Run RunFunc
	// ReadFile reads a body file; the default is os.ReadFile.
	ReadFile func(path string) ([]byte, error)

	listed map[string]map[string]bool
}

// Decide judges the call argv (argv[0] included) and returns what to do with it.
func (s *Shim) Decide(argv []string) Decision {
	if len(argv) == 0 {
		return refuse("usage: run it through a symlink named git or gh")
	}
	name := filepath.Base(argv[0])
	if name != "git" && name != "gh" {
		return Decision{Refusal: "usage: invoked as " + strconv.Quote(name) + "; install it as a symlink named git or gh"}
	}
	s.Env = normalizeEnv(s.Env)
	hops := 0
	if value, ok := lookupEnv(s.Env, hopsVariable); ok {
		parsed, err := strconv.Atoi(value)
		if err != nil || parsed < 0 {
			return refuse(hopsVariable + " is not a count")
		}
		hops = parsed
	}
	if hops >= maxHops {
		return refuse(fmt.Sprintf("more than %d nested calls through the shim, which looks like a loop", maxHops))
	}
	path, err := s.realBinary(name)
	if err != nil {
		return refuse(err.Error())
	}
	var (
		reason string
		extra  []string
	)
	if name == "git" {
		reason, extra = s.decideGit(argv[1:])
	} else {
		reason = s.decideGh(argv[1:])
	}
	if reason != "" {
		return refuse(reason)
	}
	env := setEnv(s.Env, hopsVariable, strconv.Itoa(hops+1))
	for _, kv := range extra {
		key, value, _ := strings.Cut(kv, "=")
		env = setEnv(env, key, value)
	}
	return Decision{Path: path, Args: append([]string{name}, argv[1:]...), Env: env}
}

func refuse(reason string) Decision { return Decision{Refusal: reason} }

func (s *Shim) readFile(path string) ([]byte, error) {
	if s.ReadFile != nil {
		return s.ReadFile(path)
	}
	return os.ReadFile(filepath.Clean(path))
}

func (s *Shim) hooksDir() string {
	if s.HooksDir != "" {
		return s.HooksDir
	}
	return ManagedHooksDir
}

// normalizeEnv keeps the last value of a variable that appears twice, as a process started by Go would
// see it, so that the checks and the exec'd program read one environment.
func normalizeEnv(env []string) []string {
	last := map[string]int{}
	for index, kv := range env {
		key, _, _ := strings.Cut(kv, "=")
		last[key] = index
	}
	out := make([]string, 0, len(last))
	for index, kv := range env {
		key, _, _ := strings.Cut(kv, "=")
		if last[key] == index {
			out = append(out, kv)
		}
	}
	return out
}

func lookupEnv(env []string, name string) (string, bool) {
	value, found := "", false
	for _, kv := range env {
		if key, v, ok := strings.Cut(kv, "="); ok && key == name {
			value, found = v, true
		}
	}
	return value, found
}

func getenv(env []string, name string) string {
	value, _ := lookupEnv(env, name)
	return value
}

func setEnv(env []string, name, value string) []string {
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if key, _, _ := strings.Cut(kv, "="); key != name {
			out = append(out, kv)
		}
	}
	return append(out, name+"="+value)
}
