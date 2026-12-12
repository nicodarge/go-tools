// Command claude-git-shim stands in front of git and gh inside Claude Code's shell commands. It is
// installed as symlinks named git and gh and dispatches on the name it was started as: it refuses a call
// that skips the managed git hooks, opens, readies or merges a pull request outside the review rules,
// or reads a credential, with exit 2, and otherwise replaces itself with the real git or gh.
package main

import (
	"fmt"
	"io"
	"os"

	"golang.org/x/sys/unix"

	"github.com/nicodarge/go-tools/internal/claudegitshim"
)

const (
	exitRefused = 2
	exitNoExec  = 127
)

func main() {
	os.Exit(run(os.Args, os.Environ(), os.Stderr, unix.Exec, claudegitshim.ProfilePath, 0))
}

// run takes the profile file and the uid that must own it as parameters; unix.Exec is the one call that
// replaces the process, which gosec flags as G204 when it is syscall.Exec.
func run(argv, env []string, stderr io.Writer, execve func(path string, argv, env []string) error, profilePath string, profileOwner int) int {
	wd, err := os.Getwd()
	if err != nil {
		wd = ""
	}
	profile, err := claudegitshim.LoadProfile(profilePath, profileOwner)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "claude-git-shim: refused: %v\n", err)
		return exitRefused
	}
	shim := &claudegitshim.Shim{Env: env, Cwd: wd, Profile: profile}
	if len(argv) > 0 {
		shim.Argv0 = argv[0]
	}
	if self, statErr := os.Stat("/proc/self/exe"); statErr == nil {
		shim.Self = self
	}
	decision := shim.Decide(argv)
	if decision.Refusal != "" {
		_, _ = fmt.Fprintf(stderr, "claude-git-shim: refused: %s\n", decision.Refusal)
		return exitRefused
	}
	err = execve(decision.Path, decision.Args, decision.Env)
	_, _ = fmt.Fprintf(stderr, "claude-git-shim: cannot run %s: %v\n", decision.Path, err)
	return exitNoExec
}
