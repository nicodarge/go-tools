// Command claude-pr-review-guard is the Claude Code hook that gates pull-request creation on a clean
// recorded review verdict and refuses a push around the pre-push gate. It reads one hook payload on
// standard input and exits 0 to let the call through or 2 to refuse it.
package main

import (
	"os"

	"github.com/nicodarge/go-tools/internal/prreviewguard"
)

func main() {
	prreviewguard.WatchMemory(os.Stderr, os.Exit)
	wd, err := os.Getwd()
	if err != nil {
		wd = ""
	}
	os.Exit(prreviewguard.Run(os.Stdin, os.Stdout, os.Stderr, os.Environ(), wd))
}
