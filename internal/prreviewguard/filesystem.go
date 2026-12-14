package prreviewguard

import (
	"path/filepath"
	"strings"
)

// A directory the guard follows a cd or a `git -C` to is read as it is when the hook runs. A command of the
// program that renames, removes, replaces or changes the mode of a file earlier in the same call makes that
// reading wrong (`mv R R.x; cd R` stays where it was, `ln -sfn other R; cd R` goes elsewhere), so the files
// such a command names are noted, and a directory that one of them is, holds, or is held by is not known.

// fsChangers are the commands that rename, remove, replace or change the mode, owner or mount of the files
// they are given. Every operand they have is read as one of those files.
var fsChangers = setOf("mv", "rm", "rmdir", "unlink", "chmod", "chown", "chgrp", "ln", "setfacl", "chattr", "mount", "umount")

// maxTouched bounds the files noted; more than that and every directory is read as unknown.
const maxTouched = 64

// touchedFile is a file a command of the program changes: the path as written, and the ones it reaches
// through the symbolic links that exist when the hook runs.
type touchedFile struct {
	paths []string
}

// noteFilesystemChange notes the operands of a command that changes files, the value of a long option given
// with `=` (`--target-directory=D`, which `mv` and `ln` take under any abbreviation) and the rest of a short
// option word after its first `t` (`-tD`, `-sftD`). An operand built at run time, a glob, one the guard cannot
// place (a relative path in a directory it does not know) or one past maxTouched may be any file, and every
// directory after it is unknown.
func (k *walker) noteFilesystemChange(words []string, st *state) {
	index := wrappedAt(words)
	if index >= len(words) || !fsChangers[baseName(words[index])] {
		return
	}
	options, takesNext := true, false
	for _, word := range words[index+1:] {
		switch {
		case takesNext:
			// getopt hands the next word to -t whatever it looks like: `mv -t -X f` moves f into ./-X
			takesNext = false
			k.touch(word, st)
		case options && word == "--":
			options = false
		case options && strings.HasPrefix(word, "--"):
			if _, value, ok := strings.Cut(word, "="); ok {
				k.touch(value, st)
			} else if strings.HasPrefix("--target-directory", word) {
				takesNext = true
			}
		case options && len(word) > 1 && strings.HasPrefix(word, "-"):
			if _, value, ok := strings.Cut(word, "t"); ok {
				if value != "" {
					k.touch(value, st)
				} else {
					takesNext = true
				}
			}
		default:
			k.touch(word, st)
		}
	}
}

func (k *walker) touch(word string, st *state) {
	a := k.a
	path := k.expandUser(word)
	switch {
	case a.touchedAny:
		return
	case k.runTime(word) || strings.ContainsAny(word, "*?[{") || strings.HasPrefix(path, "~") || len(a.touched) >= maxTouched:
		a.touchedAny = true
		return
	case filepath.IsAbs(path):
		path = filepath.Clean(path)
	case st.cwdKnown:
		path = joinPath(st.cwd, path)
	default:
		a.touchedAny = true
		return
	}
	a.touched = append(a.touched, touchedFile{paths: pathVariants(path)})
}

// pathVariants is path and the places it reaches through the symbolic links that exist: its directory
// resolved, and the file itself when it exists (chmod and chown follow a link, mv and rm do not).
func pathVariants(path string) []string {
	variants := []string{path}
	add := func(variant string) {
		for _, known := range variants {
			if known == variant {
				return
			}
		}
		variants = append(variants, variant)
	}
	if dir, err := filepath.EvalSymlinks(filepath.Dir(path)); err == nil {
		add(filepath.Join(dir, filepath.Base(path)))
	}
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		add(resolved)
	}
	return variants
}

// touches is true when a file an earlier command changed may be a directory one of paths names, or hold it,
// or be the `.git` of it: the cd or the git -C to it is then not read as reaching what it reaches now.
func (a *analysis) touches(paths ...string) bool {
	if a.touchedAny {
		return true
	}
	if len(a.touched) == 0 {
		return false
	}
	var targets []string
	for _, path := range paths {
		if path != "" {
			targets = append(targets, pathVariants(filepath.Clean(path))...)
		}
	}
	for _, changed := range a.touched {
		for _, from := range changed.paths {
			for _, to := range targets {
				if from == to || strings.HasPrefix(to, strings.TrimSuffix(from, "/")+"/") || isGitAbove(from, to) {
					return true
				}
			}
		}
	}
	return false
}

// isGitAbove is true for the `.git` of dir or of a directory above it, or a file in one: git finds the
// repository of a subdirectory by walking up to the first `.git`.
func isGitAbove(path, dir string) bool {
	for d := dir; ; d = filepath.Dir(d) {
		if isGitOf(path, d) {
			return true
		}
		if d == "/" || d == "." {
			return false
		}
	}
}

// isGitOf is true for the `.git` of dir, or a file in it.
func isGitOf(path, dir string) bool {
	rest, ok := strings.CutPrefix(path, dir+"/")
	return ok && (rest == ".git" || strings.HasPrefix(rest, ".git/"))
}
