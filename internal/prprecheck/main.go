// Package prprecheck runs the deterministic checks that precede a pull request review: the body
// against the diff, and the names the diff removes against what the tree still refers to.
package prprecheck

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const (
	checkBodyUntouched     = "body-names-untouched"
	checkDiffUnmentioned   = "diff-unmentioned"
	checkRemovedReferenced = "removed-referenced"

	maxBodyBytes = 1 << 20

	exitClean    = 0
	exitFindings = 1
	exitError    = 2
)

const usage = `usage: pr-precheck --base <rev> --head <rev> --body-file <path> [--repo <dir>] [--format lines|markdown]

Checks a pull request before its review, in the git repository of --repo (default: the current
directory), and prints one finding per line. Exit status: 0 no finding, 1 findings, 2 usage or error.
`

var checkOrder = []string{checkBodyUntouched, checkDiffUnmentioned, checkRemovedReferenced}

var checkTitles = map[string]string{
	checkBodyUntouched:     "The body's Changes list names a path the diff does not touch",
	checkDiffUnmentioned:   "The diff changes a file the body never mentions",
	checkRemovedReferenced: "A name the diff removes is still referenced",
}

// finding is one result. Every field is printable text built from a path of the repository, a
// token of the body that passed the path rules, or a declared name.
type finding struct {
	Check   string
	Path    string
	Line    int
	Subject string
	Message string
}

// Main runs the command line and returns the exit status.
func Main(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("pr-precheck", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var base, head, bodyFile, repoDir, format string
	fs.StringVar(&base, "base", "", "")
	fs.StringVar(&head, "head", "", "")
	fs.StringVar(&bodyFile, "body-file", "", "")
	fs.StringVar(&repoDir, "repo", ".", "")
	fs.StringVar(&format, "format", "lines", "")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			_, _ = io.WriteString(stdout, usage)
			return exitClean
		}
		return usageError(stderr, err.Error())
	}
	switch {
	case fs.NArg() != 0:
		return usageError(stderr, "unexpected argument "+fs.Arg(0))
	case base == "" || head == "" || bodyFile == "":
		return usageError(stderr, "--base, --head and --body-file are required")
	case format != "lines" && format != "markdown":
		return usageError(stderr, "--format is lines or markdown")
	}
	body, err := readBody(bodyFile)
	if err != nil {
		return usageError(stderr, err.Error())
	}
	g, err := openRepo(repoDir)
	if err != nil {
		return usageError(stderr, err.Error())
	}
	findings, err := runChecks(context.Background(), g, base, head, body)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "pr-precheck: %v\n", err)
		return exitError
	}
	if len(findings) == 0 {
		return exitClean
	}
	var werr error
	if format == "markdown" {
		werr = writeMarkdown(stdout, findings)
	} else {
		werr = writeLines(stdout, findings)
	}
	if werr != nil {
		_, _ = fmt.Fprintf(stderr, "pr-precheck: %v\n", werr)
		return exitError
	}
	return exitFindings
}

func usageError(stderr io.Writer, msg string) int {
	_, _ = fmt.Fprintf(stderr, "pr-precheck: %s\n%s", msg, usage)
	return exitError
}

func readBody(p string) (string, error) {
	f, err := os.Open(filepath.Clean(p))
	if err != nil {
		return "", fmt.Errorf("read the body: %w", err)
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxBodyBytes+1))
	if err != nil {
		return "", fmt.Errorf("read the body: %w", err)
	}
	if len(data) > maxBodyBytes {
		return "", errors.New("the body file is over 1 MiB")
	}
	return string(data), nil
}

// runChecks runs every check on the change from base to head and returns the findings in a fixed order.
func runChecks(ctx context.Context, g *gitRepo, base, head, body string) ([]finding, error) {
	baseSHA, err := g.resolve(ctx, base)
	if err != nil {
		return nil, err
	}
	headSHA, err := g.resolve(ctx, head)
	if err != nil {
		return nil, err
	}
	cs, err := g.changes(ctx, baseSHA, headSHA)
	if err != nil {
		return nil, err
	}
	tree, err := g.treeFiles(ctx, headSHA, true)
	if err != nil {
		return nil, err
	}
	baseTop, err := g.treeFiles(ctx, baseSHA, false)
	if err != nil {
		return nil, err
	}
	top := map[string]bool{}
	for _, f := range slices.Concat(tree, cs.Touched, baseTop) {
		top[strings.SplitN(f, "/", 2)[0]] = true
	}
	var out []finding
	info := parseBody(body, func(seg string) bool { return top[seg] })
	out = append(out, checkBody(info, cs, tree)...)
	patch, err := g.patch(ctx, baseSHA, headSHA)
	if err != nil {
		return nil, err
	}
	removed, err := checkRemoved(ctx, g, baseSHA, headSHA, parsePatch(patch))
	if err != nil {
		return nil, err
	}
	out = append(out, removed...)
	for i := range out {
		out[i].Path = clean(out[i].Path)
		out[i].Message = clean(out[i].Message)
		out[i].Subject = clean(out[i].Subject)
	}
	slices.SortFunc(out, func(a, b finding) int {
		if c := slices.Index(checkOrder, a.Check) - slices.Index(checkOrder, b.Check); c != 0 {
			return c
		}
		if c := strings.Compare(a.Path, b.Path); c != 0 {
			return c
		}
		if a.Line != b.Line {
			return a.Line - b.Line
		}
		return strings.Compare(a.Subject, b.Subject)
	})
	return slices.Compact(out), nil
}

// clean replaces what could break a line or a Markdown span in text taken from the repository.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == '`' || r == 0xfffd {
			return '?'
		}
		return r
	}, s)
}

// writeLines prints `check<TAB>path<TAB>line<TAB>subject<TAB>message`, line 0 and an empty subject
// where a check has none.
func writeLines(w io.Writer, findings []finding) error {
	for _, f := range findings {
		if _, err := fmt.Fprintf(w, "%s\t%s\t%d\t%s\t%s\n", f.Check, f.Path, f.Line, f.Subject, f.Message); err != nil {
			return err
		}
	}
	return nil
}

func writeMarkdown(w io.Writer, findings []finding) error {
	if _, err := fmt.Fprintf(w, "### pr-precheck: %d finding(s)\n", len(findings)); err != nil {
		return err
	}
	for _, check := range checkOrder {
		first := true
		for _, f := range findings {
			if f.Check != check {
				continue
			}
			if first {
				if _, err := fmt.Fprintf(w, "\n%s:\n\n", checkTitles[check]); err != nil {
					return err
				}
				first = false
			}
			where := f.Path
			if f.Line > 0 {
				where = fmt.Sprintf("%s:%d", f.Path, f.Line)
			}
			if _, err := fmt.Fprintf(w, "- `%s`: %s\n", where, f.Message); err != nil {
				return err
			}
		}
	}
	return nil
}
