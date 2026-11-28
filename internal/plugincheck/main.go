package plugincheck

import (
	"errors"
	"flag"
	"fmt"
	"io"
)

const usage = `usage: paperclip-plugin-check [--tag vX.Y.Z] [--binary FILE] <plugin directory>`

// Main runs the command line and returns the exit code: 0 when the directory is valid, 1 when it
// is not, 2 on a usage error. Every problem found is printed on stderr, one per line.
func Main(args []string, stdout, stderr io.Writer) int {
	set := flag.NewFlagSet("paperclip-plugin-check", flag.ContinueOnError)
	set.SetOutput(io.Discard)
	var o Options
	set.StringVar(&o.Tag, "tag", "", "")
	set.StringVar(&o.Binary, "binary", "", "")
	if err := set.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			_, _ = fmt.Fprintln(stdout, usage)
			return 0
		}
		return usageError(stderr, err.Error())
	}
	if set.NArg() != 1 {
		return usageError(stderr, "exactly one plugin directory is required")
	}
	errs := Check(set.Arg(0), o)
	for _, err := range errs {
		_, _ = fmt.Fprintf(stderr, "paperclip-plugin-check: %v\n", err)
	}
	if len(errs) > 0 {
		return 1
	}
	_, _ = fmt.Fprintf(stdout, "paperclip-plugin-check: %s is valid\n", set.Arg(0))
	return 0
}

func usageError(stderr io.Writer, why string) int {
	_, _ = fmt.Fprintf(stderr, "paperclip-plugin-check: %s\n%s\n", why, usage)
	return 2
}
