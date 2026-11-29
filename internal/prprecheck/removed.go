package prprecheck

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
)

const (
	maxNames       = 400
	maxHitsPerName = 5
)

type removedName struct {
	decl
	Path string
	Line int
}

// checkRemoved reports every name the diff declares no more that the head tree still refers to.
// A name is dropped from the report when the head tree still declares it anywhere a reference could
// mean it: a moved declaration, another Hiera layer, another package.
func checkRemoved(ctx context.Context, g *gitRepo, base, head string, changes []fileChange) ([]finding, error) {
	removed := map[string]removedName{}
	addedLines := map[string]map[int]bool{}
	r := newRefReader(g, head)
	for _, fc := range changes {
		if skippedPath(fc.Path) {
			continue
		}
		if fc.LongRemoved > 0 && langOf(fc.Path) != langAny {
			r.note(fc.Path, fc.Path, fmt.Sprintf("%d removed lines over %d bytes were not read for declarations", fc.LongRemoved, maxLineLen))
		}
		var oldBlocks map[int]string
		if langOf(fc.Path) == langGo {
			var ok bool
			var err error
			if oldBlocks, ok, err = blocksAt(ctx, g, base, fc.Path, fc.Removed); err != nil {
				return nil, err
			} else if !ok {
				r.note(fc.Path, fc.Path, fmt.Sprintf("file over %d bytes, not read: the removed const, var and type block members in it are not checked", maxReadBytes))
			}
		}
		for _, l := range fc.Removed {
			for _, d := range extract(fc.Path, l.Text, oldBlocks[l.N]) {
				if _, seen := removed[d.Name]; !seen {
					removed[d.Name] = removedName{decl: d, Path: fc.Path, Line: l.N}
				}
			}
		}
		addedLines[fc.Path] = map[int]bool{}
		for _, l := range fc.Added {
			addedLines[fc.Path][l.N] = true
		}
	}
	names := slices.Sorted(maps.Keys(removed))
	if len(names) > maxNames {
		r.note("", "removed-names", fmt.Sprintf("the diff removes %d names, only the first %d in alphabetical order were searched", len(names), maxNames))
		names = names[:maxNames]
	}
	if len(names) > 0 {
		if err := noteBinaryFiles(ctx, r); err != nil {
			return nil, err
		}
	}
	var out []finding
	for _, n := range names {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		fs, err := referencesTo(ctx, r, removed[n], addedLines)
		if err != nil {
			return nil, err
		}
		out = append(out, fs...)
	}
	notes := slices.SortedFunc(maps.Keys(r.unchecked), func(a, b finding) int {
		return cmp.Or(strings.Compare(a.Path, b.Path), strings.Compare(a.Subject, b.Subject), strings.Compare(a.Message, b.Message))
	})
	return append(out, notes...), nil
}

// sourceSuffixes are the file name endings langOf gives a language.
var sourceSuffixes = []string{".go", ".py", ".sh", ".bash", ".sh.epp", ".pp", ".yaml", ".yml", ".eyaml"}

func sourceFiles(n int) string {
	if n == 1 {
		return "1 source file"
	}
	return fmt.Sprintf("%d source files", n)
}

func wasWere(n int) string {
	if n == 1 {
		return "was"
	}
	return "were"
}

// noteBinaryFiles reports the files of a language the search reads that `git grep -I` skips as
// binary (a NUL byte in a source file is enough): a reference in one would go unreported.
func noteBinaryFiles(ctx context.Context, r *refReader) error {
	specs := make([]string, len(sourceSuffixes))
	for i, suffix := range sourceSuffixes {
		specs[i] = ":(top,glob)**/*" + suffix
	}
	files, err := r.g.binaryFiles(ctx, r.head, specs)
	if errors.Is(err, errOutputTooLarge) {
		r.note("", "binary-files", fmt.Sprintf("the list of files git takes for binary is over %d bytes: the files that are were not reported", r.g.maxOutput))
		return nil
	}
	if err != nil {
		return err
	}
	var binary []string
	for _, f := range files {
		if !skippedPath(f) && langOf(f) != langAny {
			binary = append(binary, f)
		}
	}
	if len(binary) > 0 {
		r.note("", "binary-files", fmt.Sprintf("%s git takes for binary %s not searched (first: %s): references to removed names are not checked", sourceFiles(len(binary)), wasWere(len(binary)), binary[0]))
	}
	return nil
}

// blocksAt reads the file at rev, only when one of the lines starts with a tab (the shape of a
// const, var or type block member), and maps its lines to their block. It is false when the file
// is over maxReadBytes and was not read.
func blocksAt(ctx context.Context, g *gitRepo, rev, file string, lines []changedLine) (map[int]string, bool, error) {
	if !slices.ContainsFunc(lines, func(l changedLine) bool { return strings.HasPrefix(l.Text, "\t") }) {
		return nil, true, nil
	}
	content, ok, err := g.fileWithin(ctx, rev, file, maxReadBytes)
	if err != nil || !ok {
		return nil, false, err
	}
	return goBlocks(content), true, nil
}

func referencesTo(ctx context.Context, r *refReader, rn removedName, addedLines map[string]map[int]bool) ([]finding, error) {
	g, head := r.g, r.head
	pattern, extended := rn.Name, false
	if rn.Lang == langFlag {
		pattern = `(^|[^A-Za-z0-9_-])--?` + regexp.QuoteMeta(rn.Name) + `($|[^A-Za-z0-9_-])`
		extended = true
	}
	hits, err := g.grep(ctx, head, pattern, extended)
	if errors.Is(err, errOutputTooLarge) {
		r.note("", rn.Name, fmt.Sprintf("the search output is over %d bytes: the name was not checked", g.maxOutput))
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	scoped := slices.DeleteFunc(slices.Clone(hits), func(h grepHit) bool { return !inScope(rn, h) })
	if len(scoped) > maxScannedHits {
		r.note("", rn.Name, fmt.Sprintf("%d references over the limit of %d: the name was not checked", len(scoped), maxScannedHits))
		return nil, nil
	}
	if bound, err := boundToClass(ctx, r, rn); err != nil || bound {
		return nil, err
	}
	if rn.Kind == "key" && slices.ContainsFunc(hits, func(h grepHit) bool {
		return langOf(h.Path) == langPP && lookupHasDefault(h.Text, rn.Name)
	}) {
		return nil, nil
	}
	var out []finding
	for i, h := range scoped {
		if i%64 == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		block := ""
		if langOf(h.Path) == langGo && strings.HasPrefix(h.Text, "\t") {
			f, err := r.file(ctx, h.Path)
			if err != nil {
				return nil, err
			}
			if !f.big {
				if f.blocks == nil {
					f.blocks = goBlocks(f.src)
				}
				block = f.blocks[h.Line]
			}
		}
		for _, d := range extract(h.Path, h.Text, block) {
			if d.Name == rn.Name {
				return nil, nil
			}
		}
	}
	more := 0
	for i, h := range scoped {
		if i%64 == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		if strings.HasSuffix(h.Path, ".md") && addedLines[h.Path][h.Line] {
			continue
		}
		ref, err := r.isReference(ctx, rn, h)
		if err != nil {
			return nil, err
		}
		if !ref {
			continue
		}
		if len(out) == maxHitsPerName {
			more++
			continue
		}
		out = append(out, finding{
			Check:   checkRemovedReferenced,
			Path:    h.Path,
			Line:    h.Line,
			Subject: rn.Name,
			Message: fmt.Sprintf("%s %s removed at %s:%d is still referenced", rn.Kind, clean(rn.Name), clean(rn.Path), rn.Line),
		})
	}
	if more > 0 {
		out[len(out)-1].Message += fmt.Sprintf(" (%d more references not shown)", more)
	}
	return out, nil
}

// toolStem is the file name of a script without its extension and its test marker, which the file
// of its tests shares.
func toolStem(p string) string {
	stem := strings.TrimSuffix(path.Base(p), path.Ext(p))
	stem = strings.TrimPrefix(strings.TrimPrefix(stem, "test-"), "test_")
	return strings.TrimSuffix(strings.TrimSuffix(stem, "-test"), "_test")
}

// inScope tells whether a hit is in a file where the removed name could be meant: same language
// for a language-bound declaration; for a flag, the declaring Go package's directory, or the files
// whose name holds the declaring script's.
func inScope(rn removedName, h grepHit) bool {
	if skippedPath(h.Path) {
		return false
	}
	switch rn.Lang {
	case langGo, langPy, langSh:
		return langOf(h.Path) == rn.Lang
	case langFlag:
		if langOf(rn.Path) == langGo {
			return path.Dir(h.Path) == path.Dir(rn.Path)
		}
		return strings.Contains(path.Base(h.Path), toolStem(rn.Path))
	}
	return true
}

// boundToClass tells whether a Hiera key `class::param` is the automatic binding of a parameter of
// a class or defined type the head tree still declares (its file holds `$param`): removing the key
// from one data file leaves the parameter and its other values.
func boundToClass(ctx context.Context, r *refReader, rn removedName) (bool, error) {
	i := strings.LastIndex(rn.Name, "::")
	if rn.Kind != "key" || i < 0 {
		return false, nil
	}
	owner, param := rn.Name[:i], rn.Name[i+2:]
	hits, err := r.g.grep(ctx, r.head, owner, false)
	if errors.Is(err, errOutputTooLarge) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for _, h := range hits {
		if langOf(h.Path) != langPP {
			continue
		}
		for _, d := range extract(h.Path, h.Text, "") {
			if d.Name != owner {
				continue
			}
			f, err := r.file(ctx, h.Path)
			if err != nil {
				return false, err
			}
			if !f.big && r.re("param:"+param, `\$`+regexp.QuoteMeta(param)+`\b`).MatchString(f.src) {
				return true, nil
			}
		}
	}
	return false, nil
}

// lookupHasDefault tells whether the line holds a Puppet `lookup(` of the key with a default: a
// fourth argument or `default_value`. A call that does not close on the line has none we can see.
func lookupHasDefault(line, key string) bool {
	i := strings.Index(line, "lookup(")
	if i < 0 || !strings.Contains(line[i:], key) {
		return false
	}
	args, depth, quote := 1, 0, byte(0)
	body := line[i+len("lookup("):]
	for j := 0; j < len(body); j++ {
		c := body[j]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '\'' || c == '"':
			quote = c
		case c == '(' || c == '[' || c == '{':
			depth++
		case c == ')' && depth == 0:
			return args >= 4 || strings.Contains(body[:j], "default_value")
		case c == ')' || c == ']' || c == '}':
			depth--
		case c == ',' && depth == 0:
			args++
		}
	}
	return false
}
