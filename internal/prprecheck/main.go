// Package prprecheck runs the deterministic checks that precede a pull request review: the body
// against the diff, and the names the diff removes against what the tree still refers to.
package prprecheck

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	checkBodyUntouched     = "body-names-untouched"
	checkDiffUnmentioned   = "diff-unmentioned"
	checkRemovedReferenced = "removed-referenced"
	checkRemovedUnchecked  = "removed-unchecked"
	checkBodyUnchecked     = "body-unchecked"

	maxBodyBytes  = 1 << 20
	maxFieldLen   = 200
	maxMessageLen = 600
	maxPrinted    = 100
	runTimeout    = 5 * time.Minute

	exitClean    = 0
	exitFindings = 1
	exitError    = 2
)

const usage = `usage: pr-precheck --base <rev> --head <rev> --body-file <path> [--repo <dir>] [--format lines|markdown]

Checks a pull request before its review, in the git repository of --repo (default: the current
directory), and prints one finding per line. Exit status: 0 no finding, 1 findings, 2 usage or error.
`

var checkOrder = []string{checkBodyUntouched, checkDiffUnmentioned, checkBodyUnchecked, checkRemovedReferenced, checkRemovedUnchecked}

var checkTitles = map[string]string{
	checkBodyUntouched:     "The body's Changes list names a path the diff does not touch",
	checkDiffUnmentioned:   "The diff changes a file the body never mentions",
	checkRemovedReferenced: "A name the diff removes is still referenced",
	checkBodyUnchecked:     "A check of the body against the diff was not run",
	checkRemovedUnchecked:  "Something the check of removed names could not look into",
}

// finding is one result. Its fields are cleaned (see clean) before they are printed: they are built
// from paths of the repository, tokens of the body and declared names, all of them untrusted.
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
	ctx, cancel := context.WithTimeout(context.Background(), runTimeout)
	defer cancel()
	err = g.prepare(ctx)
	var findings []finding
	if err == nil {
		findings, err = runChecks(ctx, g, base, head, body)
	}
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
	patch, fb, err := g.patch(ctx, baseSHA, headSHA)
	if err != nil {
		return nil, err
	}
	if fb != nil && (fb.Unread > 0 || fb.ExitCode != 0) {
		msg := fmt.Sprintf("the patch was over the output limit when read as text: %s that git takes for binary %s not read, the names they remove are not checked", sourceFiles(fb.Unread), wasWere(fb.Unread))
		switch {
		case fb.ExitCode != 0 && fb.Unread == 0:
			msg = fmt.Sprintf("git failed (exit %d) to print the patch as text: it was read as git prints it, and none of its source files is one that git takes for binary", fb.ExitCode)
		case fb.ExitCode != 0:
			msg = fmt.Sprintf("git failed (exit %d) to print the patch as text: %s that git takes for binary %s not read, the names they remove are not checked", fb.ExitCode, sourceFiles(fb.Unread), wasWere(fb.Unread))
		}
		out = append(out, finding{Check: checkRemovedUnchecked, Subject: "patch", Message: msg})
	}
	removed, err := checkRemoved(ctx, g, baseSHA, headSHA, parsePatch(patch))
	if err != nil {
		return nil, err
	}
	out = append(out, removed...)
	if g.attrGap != "" && slices.ContainsFunc(slices.Concat(tree, cs.Touched), func(f string) bool { return path.Base(f) == ".gitattributes" }) {
		out = append(out, finding{Check: checkRemovedUnchecked, Subject: "git", Message: g.attrGap})
	}
	for i := range out {
		out[i].Path = clean(out[i].Path)
		out[i].Subject = clean(out[i].Subject)
		out[i].Message = cleanMessage(out[i].Message)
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

const cleanAllowed = "._/+@:=,()#~-"

// clean maps every rune of s outside [A-Za-z0-9._/+@:=,()#~-] to `?` (a space and a backtick
// included, so no word separated by a space and no code span can come out of a path) and cuts the
// result to maxFieldLen runes (an ellipsis marks the cut). It is an allowlist: what git allows in a file name is not trusted.
func clean(s string) string {
	return sanitize(s, cleanAllowed, maxFieldLen)
}

// cleanMessage is clean for a message, which also keeps the spaces and quotes of its own text.
func cleanMessage(s string) string {
	return sanitize(s, cleanAllowed+" '", maxMessageLen)
}

func sanitize(s, allowed string, limit int) string {
	var b strings.Builder
	n := 0
	for _, r := range s {
		if n == limit {
			b.WriteString("...")
			break
		}
		if r < 0x80 && (r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune(allowed, r)) {
			b.WriteRune(r)
		} else {
			b.WriteByte('?')
		}
		n++
	}
	return b.String()
}

// capFindings keeps the first maxPrinted findings and returns how many it dropped.
func capFindings(findings []finding) ([]finding, int) {
	if len(findings) <= maxPrinted {
		return findings, 0
	}
	return findings[:maxPrinted], len(findings) - maxPrinted
}

// writeLines prints `check<TAB>path<TAB>line<TAB>subject<TAB>message`, line 0 and an empty subject
// where a check has none, and a last `truncated` line when findings were left out.
func writeLines(w io.Writer, findings []finding) error {
	shown, dropped := capFindings(findings)
	for _, f := range shown {
		if _, err := fmt.Fprintf(w, "%s\t%s\t%d\t%s\t%s\n", f.Check, f.Path, f.Line, f.Subject, f.Message); err != nil {
			return err
		}
	}
	if dropped > 0 {
		_, err := fmt.Fprintf(w, "truncated\t\t0\t\t%d more findings not shown\n", dropped)
		return err
	}
	return nil
}

// writeMarkdown prints the findings as a list; the location and the message of each are one code
// span, which the cleaning leaves no backtick to close.
func writeMarkdown(w io.Writer, findings []finding) error {
	shown, dropped := capFindings(findings)
	if _, err := fmt.Fprintf(w, "### pr-precheck: %d finding(s)\n", len(findings)); err != nil {
		return err
	}
	for _, check := range checkOrder {
		first := true
		for _, f := range shown {
			if f.Check != check {
				continue
			}
			if first {
				if _, err := fmt.Fprintf(w, "\n%s:\n\n", checkTitles[check]); err != nil {
					return err
				}
				first = false
			}
			where := cmp.Or(f.Path, f.Subject)
			if f.Line > 0 {
				where = fmt.Sprintf("%s:%d", f.Path, f.Line)
			}
			if _, err := fmt.Fprintf(w, "- `%s: %s`\n", where, f.Message); err != nil {
				return err
			}
		}
	}
	if dropped > 0 {
		_, err := fmt.Fprintf(w, "\n%d more findings not shown.\n", dropped)
		return err
	}
	return nil
}
