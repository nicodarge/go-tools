package apireview

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

var (
	errOutsideRoot = errors.New("path is outside the root directory")
	errNotRegular  = errors.New("not a regular file")
	errGitDir      = errors.New("path is inside a .git directory")
	errStopWalk    = errors.New("stop walking")
)

// confiner gives the tools access to the files under one root directory and nothing else.
type confiner struct {
	// abs is the root as it was given, made absolute; root is the same directory with every symbolic
	// link resolved. A model that was shown abs can pass paths under it.
	abs  string
	root string
	fsys *os.Root
}

func newConfiner(dir string) (*confiner, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("root %q: %w", dir, err)
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return nil, fmt.Errorf("root %q: %w", dir, err)
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return nil, fmt.Errorf("root %q: %w", dir, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("root %q is not a directory", dir)
	}
	fsys, err := os.OpenRoot(resolved)
	if err != nil {
		return nil, fmt.Errorf("root %q: %w", dir, err)
	}
	return &confiner{abs: abs, root: resolved, fsys: fsys}, nil
}

func (c *confiner) release() {
	_ = c.fsys.Close()
}

// resolve maps a path given by the model to a place inside the root. It returns the path relative
// to the root, slash-separated and "." for the root itself, and what it names. A path that leaves
// the root, by an absolute name, a ".." element or a symbolic link, is refused.
func (c *confiner) resolve(name string) (string, fs.FileInfo, error) {
	if name == "" {
		return "", nil, errors.New("path is empty")
	}
	candidate := filepath.Clean(name)
	if !filepath.IsAbs(candidate) {
		candidate = filepath.Join(c.root, candidate)
	} else if rel, ok := within(c.abs, candidate); ok {
		candidate = filepath.Join(c.root, rel)
	}
	if _, ok := within(c.root, candidate); !ok {
		return "", nil, fmt.Errorf("%s: %w", name, errOutsideRoot)
	}
	resolved, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return "", nil, fmt.Errorf("%s: %s", name, reason(err))
	}
	rel, ok := within(c.root, resolved)
	if !ok {
		return "", nil, fmt.Errorf("%s: %w", name, errOutsideRoot)
	}
	if slices.Contains(strings.Split(filepath.ToSlash(rel), "/"), ".git") {
		return "", nil, fmt.Errorf("%s: %w", name, errGitDir)
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", nil, fmt.Errorf("%s: %s", name, reason(err))
	}
	return filepath.ToSlash(rel), info, nil
}

// within reports whether target is dir or lies below it, and its path relative to dir.
func within(dir, target string) (string, bool) {
	rel, err := filepath.Rel(dir, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return rel, true
}

func reason(err error) string {
	var pathErr *fs.PathError
	if errors.As(err, &pathErr) {
		return pathErr.Err.Error()
	}
	return err.Error()
}

// openRegular opens the regular file at rel, a path that resolve returned. The open does not block
// on a FIFO, and what was opened is checked again, so a file swapped for a device after resolve is
// refused too.
func (c *confiner) openRegular(rel string) (*os.File, error) {
	f, err := c.fsys.OpenFile(filepath.FromSlash(rel), os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, fmt.Errorf("%s: %s", rel, reason(err))
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("%s: %s", rel, reason(err))
	}
	if !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, fmt.Errorf("%s: %w", rel, errNotRegular)
	}
	return f, nil
}

// walk calls visit for each regular file at or under base, in lexical order. visit gets the path
// relative to the root and the one relative to base, and returns false to stop. A symbolic link, a
// device, a FIFO and anything named .git are never visited; resolve already refuses a base inside
// one. The result says whether the walk stopped at the file limit.
func (c *confiner) walk(ctx context.Context, base string, visit func(rel, sub string) bool) (bool, error) {
	baseRel, info, err := c.resolve(base)
	if err != nil {
		return false, err
	}
	if !info.IsDir() {
		if !info.Mode().IsRegular() {
			return false, fmt.Errorf("%s: %w", base, errNotRegular)
		}
		visit(baseRel, path.Base(baseRel))
		return false, nil
	}
	start := filepath.Join(c.root, filepath.FromSlash(baseRel))
	visited := 0
	limited := false
	walkErr := filepath.WalkDir(start, func(p string, d fs.DirEntry, entryErr error) error {
		if entryErr != nil {
			return nil
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if d.Name() == ".git" {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		visited++
		if visited > maxWalkFiles {
			limited = true
			return errStopWalk
		}
		rel, relErr := filepath.Rel(c.root, p)
		sub, subErr := filepath.Rel(start, p)
		if relErr != nil || subErr != nil {
			return nil
		}
		if !visit(filepath.ToSlash(rel), filepath.ToSlash(sub)) {
			return errStopWalk
		}
		return nil
	})
	if errors.Is(walkErr, errStopWalk) {
		walkErr = nil
	}
	return limited, walkErr
}
