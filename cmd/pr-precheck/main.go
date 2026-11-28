// Command pr-precheck runs deterministic checks on a pull request before its review: the body
// against the diff, and the names the diff removes against what the tree still refers to. It
// prints one finding per line and exits 0 (none), 1 (findings) or 2 (usage or error).
package main

import (
	"os"

	"github.com/nicodarge/go-tools/internal/prprecheck"
)

func main() {
	os.Exit(prprecheck.Main(os.Args[1:], os.Stdout, os.Stderr))
}
