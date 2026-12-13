// Command api-review reviews a pull request by calling the Anthropic Messages API directly: it
// sends a prompt and a system prompt, lets the model read the checkout through three read-only
// tools, and prints one JSON object shaped like the result of `claude -p --output-format json`.
// It exits 0 on success, 1 on any error and 124 when -timeout expires.
package main

import (
	"os"

	"github.com/nicodarge/go-tools/internal/apireview"
)

func main() {
	os.Exit(apireview.Main(os.Args[1:], os.Stdout, os.Stderr))
}
