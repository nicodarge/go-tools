// Command paperclip-plugin-check validates the structure of a built Paperclip plugin directory:
// its package.json, its manifest module, its worker shim and, optionally, the static binary the
// shim starts.
package main

import (
	"os"

	"github.com/nicodarge/go-tools/internal/plugincheck"
)

func main() {
	os.Exit(plugincheck.Main(os.Args[1:], os.Stdout, os.Stderr))
}
