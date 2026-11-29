package prprecheck

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	maxGitOutput = 128 << 20
	gitTimeout   = 2 * time.Minute
)

var errOutputTooLarge = errors.New("git output too large")

// hardenedConfig is set on every git command, over the configuration of the repository under
// review, so that it cannot change what the commands read or how they print it.
var hardenedConfig = []string{
	"core.quotepath=off",
	"core.attributesFile=" + os.DevNull,
	"diff.relative=false",
	"grep.column=false",
}

var (
	gitVersionRe = regexp.MustCompile(`^git version (\d+)\.(\d+)`)
	objectIDRe   = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)
)

// gitRepo runs read-only git commands in a repository. Arguments reach git as an argument vector,
// never through a shell.
type gitRepo struct {
	bin string
	dir string
	// maxOutput caps the standard output of one git command.
	maxOutput int
	// attrSource is the empty tree, which git reads gitattributes from instead of the checkout (a
	// `-diff` or `binary` attribute of the tree under review would hide a file from `git grep -I`).
	// It is empty, and the gitattributes of the checkout apply, before prepare or when git is older
	// than 2.40.
	attrSource string
	// attrGap says why attrSource is empty after prepare: what a finding tells the reader when the
	// tree holds a .gitattributes.
	attrGap string
}

const (
	attrGapOld     = "this git cannot ignore the .gitattributes of the checkout (it needs 2.40 or newer): a file marked -diff or binary there is not searched for references"
	attrGapUnknown = "the version of this git could not be read, so the .gitattributes of the checkout were not ignored: a file marked -diff or binary there is not searched for references"
	attrGapNoTree  = "this git did not give the id of the empty tree, so the .gitattributes of the checkout were not ignored: a file marked -diff or binary there is not searched for references"
)

func openRepo(dir string) (*gitRepo, error) {
	bin, err := exec.LookPath("git")
	if err != nil {
		return nil, fmt.Errorf("git not found: %w", err)
	}
	return &gitRepo{bin: bin, dir: dir, maxOutput: maxGitOutput}, nil
}

// prepare finds out what the installed git can do, once the repository exists.
func (g *gitRepo) prepare(ctx context.Context) error {
	out, err := g.output(ctx, "version")
	if err != nil {
		return err
	}
	return g.configure(ctx, out)
}

// configure sets attrSource from the output of `git version`; a git that cannot read gitattributes
// from a tree leaves it empty and says why in attrGap.
func (g *gitRepo) configure(ctx context.Context, versionOutput string) error {
	g.attrSource, g.attrGap = "", attrGapUnknown
	m := gitVersionRe.FindStringSubmatch(strings.TrimSpace(versionOutput))
	if m == nil {
		return nil
	}
	major, _ := strconv.Atoi(m[1])
	minor, _ := strconv.Atoi(m[2])
	if major < 2 || major == 2 && minor < 40 {
		g.attrGap = attrGapOld
		return nil
	}
	id, err := g.output(ctx, "hash-object", "-t", "tree", "--stdin")
	if err != nil {
		return err
	}
	g.attrSource, g.attrGap = adoptEmptyTree(id)
	return nil
}

// adoptEmptyTree is the attrSource and the attrGap that go with the output of `git hash-object`
// for an empty tree.
func adoptEmptyTree(output string) (string, string) {
	if id := strings.TrimSpace(output); objectIDRe.MatchString(id) {
		return id, ""
	}
	return "", attrGapNoTree
}

type capWriter struct {
	buf  bytes.Buffer
	max  int
	over bool
}

func (w *capWriter) Write(p []byte) (int, error) {
	if w.buf.Len()+len(p) > w.max {
		w.over = true
		return 0, errOutputTooLarge
	}
	return w.buf.Write(p)
}

// run executes `git <args>` and returns its standard output and exit code. The error is set when
// git could not run to completion (not found, killed on timeout, output over the cap); a non-zero
// exit code is not an error here.
func (g *gitRepo) run(ctx context.Context, args ...string) (string, int, error) {
	return g.runCapped(ctx, g.maxOutput, args...)
}

// runCapped is run with its own cap on the standard output.
func (g *gitRepo) runCapped(ctx context.Context, limit int, args ...string) (string, int, error) {
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	out := &capWriter{max: limit}
	var stderr capWriter
	stderr.max = 1 << 16
	argv := []string{"git", "-C", g.dir, "--no-pager", "--no-replace-objects"}
	if g.attrSource != "" {
		argv = append(argv, "--attr-source="+g.attrSource)
	}
	for _, c := range hardenedConfig {
		argv = append(argv, "-c", c)
	}
	argv = append(argv, args...)
	cmd := &exec.Cmd{
		Path:   g.bin,
		Args:   argv,
		Env:    append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0", "GIT_ATTR_NOSYSTEM=1", "LC_ALL=C"),
		Stdout: out,
		Stderr: &stderr,
	}
	if err := cmd.Start(); err != nil {
		return "", 0, fmt.Errorf("start git: %w", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var waitErr error
	select {
	case waitErr = <-done:
	case <-ctx.Done():
		_ = cmd.Process.Kill()
		waitErr = <-done
		return "", 0, fmt.Errorf("git %s: %w", args[0], errors.Join(ctx.Err(), waitErr))
	}
	if out.over {
		return "", 0, fmt.Errorf("git %s: %w", args[0], errOutputTooLarge)
	}
	var exit *exec.ExitError
	switch {
	case waitErr == nil:
		return out.buf.String(), 0, nil
	case errors.As(waitErr, &exit):
		return out.buf.String(), exit.ExitCode(), nil
	}
	return "", 0, fmt.Errorf("git %s: %w", args[0], waitErr)
}

// output is run for a command that must exit 0.
func (g *gitRepo) output(ctx context.Context, args ...string) (string, error) {
	out, code, err := g.run(ctx, args...)
	if err != nil {
		return "", err
	}
	if code != 0 {
		return "", fmt.Errorf("git %s exited %d", args[0], code)
	}
	return out, nil
}

// resolve turns rev into the commit it names.
func (g *gitRepo) resolve(ctx context.Context, rev string) (string, error) {
	if rev == "" || strings.HasPrefix(rev, "-") {
		return "", fmt.Errorf("invalid revision %q", rev)
	}
	out, code, err := g.run(ctx, "rev-parse", "--verify", "--quiet", "--end-of-options", rev+"^{commit}")
	if err != nil {
		return "", err
	}
	sha := strings.TrimSpace(out)
	if code != 0 || sha == "" {
		return "", fmt.Errorf("%q is not a commit of the repository", rev)
	}
	return sha, nil
}

func splitNul(s string) []string {
	parts := strings.Split(s, "\x00")
	for len(parts) > 0 && parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}
	return parts
}

// changeSet is the files a diff touches.
type changeSet struct {
	// Changed lists each changed path once, a rename as its new path.
	Changed []string
	// Touched lists every path the diff touches, a rename as both of its paths.
	Touched []string
	// OldOf maps the new path of a rename to the old one.
	OldOf map[string]string
}

func (g *gitRepo) changes(ctx context.Context, base, head string) (changeSet, error) {
	out, err := g.output(ctx, "diff", "--name-status", "-z", "--no-ext-diff", "--ignore-submodules=none",
		"-M", base, head, "--")
	if err != nil {
		return changeSet{}, err
	}
	cs := changeSet{OldOf: map[string]string{}}
	parts := splitNul(out)
	for i := 0; i < len(parts); i++ {
		status := parts[i]
		if status == "" || i+1 >= len(parts) {
			return changeSet{}, errors.New("unexpected git diff --name-status output")
		}
		i++
		switch status[0] {
		case 'R', 'C':
			if i+1 >= len(parts) {
				return changeSet{}, errors.New("unexpected git diff --name-status output")
			}
			cs.OldOf[parts[i+1]] = parts[i]
			cs.Touched = append(cs.Touched, parts[i], parts[i+1])
			cs.Changed = append(cs.Changed, parts[i+1])
			i++
		default:
			cs.Touched = append(cs.Touched, parts[i])
			cs.Changed = append(cs.Changed, parts[i])
		}
	}
	return cs, nil
}

func (g *gitRepo) treeFiles(ctx context.Context, rev string, recursive bool) ([]string, error) {
	args := []string{"ls-tree", "--name-only", "-z", "--full-tree"}
	if recursive {
		args = append(args, "-r")
	}
	out, err := g.output(ctx, append(args, rev, "--")...)
	if err != nil {
		return nil, err
	}
	return splitNul(out), nil
}

// fileWithin returns the file at rev, and false instead of its content when it is over limit
// bytes: git is stopped at limit+1 bytes, so a huge blob is never held in memory.
func (g *gitRepo) fileWithin(ctx context.Context, rev, path string, limit int) (string, bool, error) {
	out, code, err := g.runCapped(ctx, limit+1, "cat-file", "blob", rev+":"+path)
	if errors.Is(err, errOutputTooLarge) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if code != 0 {
		return "", false, fmt.Errorf("git cat-file exited %d", code)
	}
	return out, true, nil
}

// patchFallback says a patch could not be read as text.
type patchFallback struct {
	// ExitCode is git's exit status when it failed, 0 when the patch was over the output cap.
	ExitCode int
	// Unread counts the changed files of a language the search reads that git takes for binary and
	// that the patch read without --text does not hold.
	Unread int
}

// patch returns the patch from base to head with no context, read as text whatever git takes the
// files for. A patch git cannot print that way (over the output cap, or git failing on it) is read
// again as git prints it by default, which holds `Binary files differ` for a file it takes for
// binary; the fallback is then not nil.
func (g *gitRepo) patch(ctx context.Context, base, head string) (string, *patchFallback, error) {
	args := func(text bool) []string {
		a := []string{"diff", "--no-color", "--no-ext-diff", "--no-textconv", "--no-renames",
			"--unified=0", "--inter-hunk-context=0", "--src-prefix=a/", "--dst-prefix=b/"}
		if text {
			a = append(a, "--text")
		}
		return append(a, base, head, "--")
	}
	out, code, err := g.run(ctx, args(true)...)
	if err == nil && code == 0 {
		return out, nil, nil
	}
	if err != nil && !errors.Is(err, errOutputTooLarge) {
		return "", nil, err
	}
	fb := &patchFallback{ExitCode: code}
	out, err = g.output(ctx, args(false)...)
	if err != nil {
		return "", nil, err
	}
	stat, err := g.output(ctx, "diff", "--numstat", "-z", "--no-ext-diff", "--no-textconv", "--no-renames", base, head, "--")
	if err != nil {
		return "", nil, err
	}
	for _, rec := range splitNul(stat) {
		if p, ok := strings.CutPrefix(rec, "-\t-\t"); ok && langOf(p) != langAny && !skippedPath(p) {
			fb.Unread++
		}
	}
	return out, fb, nil
}

type grepHit struct {
	Path string
	Line int
	Text string
}

// grep searches the tree of rev for the fixed string or, with extended true, the extended regular
// expression pattern; fixed matches are whole words. A search without a match is not an error.
func (g *gitRepo) grep(ctx context.Context, rev, pattern string, extended bool) ([]grepHit, error) {
	mode := []string{"-w", "-F"}
	if extended {
		mode = []string{"-E"}
	}
	args := append([]string{"grep", "-n", "-I", "--null", "--no-color", "--no-recurse-submodules", "--full-name"}, mode...)
	out, code, err := g.run(ctx, append(args, "-e", pattern, rev, "--", ":(top)")...)
	if err != nil {
		return nil, err
	}
	if code == 1 {
		return nil, nil
	}
	if code != 0 {
		return nil, fmt.Errorf("git grep exited %d", code)
	}
	var hits []grepHit
	prefix := rev + ":"
	pending := ""
	for _, rec := range strings.Split(out, "\n") {
		// A path may hold a newline: its record is then cut in two or more lines, which have no
		// third field until the last one.
		rec = pending + rec
		parts := strings.SplitN(rec, "\x00", 3)
		if len(parts) != 3 {
			pending = ""
			if strings.HasPrefix(rec, prefix) {
				pending = rec + "\n"
			}
			continue
		}
		pending = ""
		if !strings.HasPrefix(parts[0], prefix) {
			continue
		}
		n, convErr := strconv.Atoi(parts[1])
		if convErr != nil {
			continue
		}
		hits = append(hits, grepHit{Path: strings.TrimPrefix(parts[0], prefix), Line: n, Text: parts[2]})
	}
	return hits, nil
}

// binaryFiles lists the files of rev, among those the pathspecs name, that `git grep -I` skips as
// binary: the ones `git grep -a` finds a line in and `git grep -I` does not.
func (g *gitRepo) binaryFiles(ctx context.Context, rev string, pathspecs []string) ([]string, error) {
	list := func(mode string) (map[string]bool, error) {
		args := append([]string{"grep", "-l", "--null", "--no-recurse-submodules", "--full-name", mode, "-e", "", rev, "--"}, pathspecs...)
		out, code, err := g.run(ctx, args...)
		if err != nil {
			return nil, err
		}
		if code != 0 && code != 1 {
			return nil, fmt.Errorf("git grep exited %d", code)
		}
		files := map[string]bool{}
		for _, f := range splitNul(out) {
			if p, ok := strings.CutPrefix(f, rev+":"); ok {
				files[p] = true
			}
		}
		return files, nil
	}
	text, err := list("-I")
	if err != nil {
		return nil, err
	}
	all, err := list("-a")
	if err != nil {
		return nil, err
	}
	var out []string
	for f := range all {
		if !text[f] {
			out = append(out, f)
		}
	}
	slices.Sort(out)
	return out, nil
}

type changedLine struct {
	N    int
	Text string
}

type fileChange struct {
	Path    string
	Removed []changedLine
	Added   []changedLine
	// LongRemoved counts the removed lines over maxLineLen bytes, which are not kept.
	LongRemoved int
}

var hunkRe = regexp.MustCompile(`^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@`)

const maxLineLen = 4096

// parsePatch reads the output of `git diff --unified=0`: it follows the line counts of each hunk
// header, so a removed line that starts with `-- ` is never taken for a file header.
func parsePatch(data string) []fileChange {
	var files []fileChange
	var oldPath string
	cur := -1
	var oldN, newN, oldLeft, newLeft int
	for _, l := range strings.Split(data, "\n") {
		if oldLeft > 0 || newLeft > 0 {
			switch {
			case strings.HasPrefix(l, "-") && oldLeft > 0:
				if len(l) <= maxLineLen {
					files[cur].Removed = append(files[cur].Removed, changedLine{N: oldN, Text: l[1:]})
				} else {
					files[cur].LongRemoved++
				}
				oldN++
				oldLeft--
			case strings.HasPrefix(l, "+") && newLeft > 0:
				if len(l) <= maxLineLen {
					files[cur].Added = append(files[cur].Added, changedLine{N: newN, Text: l[1:]})
				}
				newN++
				newLeft--
			}
			continue
		}
		switch {
		case strings.HasPrefix(l, "diff --git "):
			cur, oldPath = -1, ""
		case strings.HasPrefix(l, "--- "):
			oldPath = headerPath(l[4:], "a/")
		case strings.HasPrefix(l, "+++ "):
			path := headerPath(l[4:], "b/")
			if path == "" {
				path = oldPath
			}
			files = append(files, fileChange{Path: path})
			cur = len(files) - 1
		case strings.HasPrefix(l, "@@ ") && cur >= 0:
			m := hunkRe.FindStringSubmatch(l)
			if m == nil {
				continue
			}
			oldN, oldLeft = atoiDefault(m[1], 0), atoiDefault(m[2], 1)
			newN, newLeft = atoiDefault(m[3], 0), atoiDefault(m[4], 1)
		}
	}
	return files
}

func atoiDefault(s string, def int) int {
	if s == "" {
		return def
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return def
	}
	return n
}

// headerPath is the path of a `---` or `+++` header, "" for /dev/null.
func headerPath(s, prefix string) string {
	s = strings.TrimSuffix(s, "\t")
	if strings.HasPrefix(s, `"`) {
		if u, err := strconv.Unquote(s); err == nil {
			s = u
		}
	}
	if s == "/dev/null" {
		return ""
	}
	return strings.TrimPrefix(s, prefix)
}
