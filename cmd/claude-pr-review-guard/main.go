// Command claude-pr-review-guard is the Claude Code hook that gates pull-request creation on a clean
// recorded review verdict and refuses a push around the pre-push gate. It reads one hook payload on
// standard input and exits 0 to let the call through or 2 to refuse it.
package main

import (
	"io"
	"os"

	"github.com/nicodarge/go-tools/internal/prreviewguard"
)

func main() {
	os.Exit(run(os.Stdin, os.Stdout, os.Stderr, os.Environ(), os.Exit))
}

func run(stdin io.Reader, stdout, stderr io.Writer, env []string, exit func(int)) int {
	defer prreviewguard.WatchMemory(stderr, exit)()
	wd, err := os.Getwd()
	if err != nil {
		wd = ""
	}
	return prreviewguard.Run(stdin, stdout, stderr, env, wd)
}
