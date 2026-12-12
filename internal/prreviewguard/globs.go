package prreviewguard

import (
	"iter"
	"slices"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// globTriggers are the strings the guard decides on when a gh or git call spells them: the words that
// open a pull request, push or go around the hooks, the options that take a value, and the names of
// the repositories and configuration keys it judges.
var globTriggers = func() []string {
	out := slices.Clone(triggerWords)
	out = append(out, "alias", "config", "nicodarge", "repos", "repositories", "core.hookspath", "include.path",
		"includeif.a.path", "init.templatedir", "-C", "-c", "--git-dir", "--work-tree", "--config-env", "--namespace",
		"--super-prefix", "--attr-source", "--repo", "--head")
	for flag := range ghValueFlags {
		out = append(out, flag)
	}
	slices.Sort(out)
	return slices.Compact(out)
}()

// globPlaceholder stands in a pattern for a character the shell does not take as a glob.
const globPlaceholder = "\x01"

// globPattern is the pattern the shell makes of a word: its quoted and escaped characters never match
// anything but themselves, and a part that expands at run time may be any text.
func globPattern(w *syntax.Word) string {
	return partsPattern(w.Parts, false)
}

var globChars = strings.NewReplacer("*", globPlaceholder, "?", globPlaceholder, "[", globPlaceholder)

func partsPattern(parts []syntax.WordPart, quoted bool) string {
	var sb strings.Builder
	for _, part := range parts {
		switch p := part.(type) {
		case *syntax.Lit:
			if quoted {
				sb.WriteString(globChars.Replace(p.Value))
			} else if braceExpansion.MatchString(p.Value) {
				sb.WriteString("*")
			} else {
				sb.WriteString(litPattern(p.Value))
			}
		case *syntax.SglQuoted:
			if p.Dollar && strings.Contains(p.Value, `\`) {
				sb.WriteString(globChars.Replace(untilNUL(ansiFull(p.Value))))
			} else {
				sb.WriteString(globChars.Replace(p.Value))
			}
		case *syntax.DblQuoted:
			sb.WriteString(partsPattern(p.Parts, true))
		default:
			sb.WriteString("*")
		}
	}
	return sb.String()
}

func litPattern(text string) string {
	var sb strings.Builder
	for index := 0; index < len(text); index++ {
		if text[index] == '\\' && index+1 < len(text) {
			index++
			if strings.IndexByte("*?[", text[index]) >= 0 {
				sb.WriteString(globPlaceholder)
				continue
			}
		}
		sb.WriteByte(text[index])
	}
	return sb.String()
}

// globSpells is true when the unquoted glob in w may expand to a string the guard decides on: the whole
// word, the name before an `=` (a git configuration key), and, in a call of gh, each part between
// slashes (an API path, a repository).
func globSpells(w *syntax.Word, ghCall bool) bool {
	pattern := globPattern(w)
	candidates := []string{pattern}
	if ghCall {
		candidates = append(candidates, strings.Split(pattern, "/")...)
	}
	if key, _, found := strings.Cut(pattern, "="); found {
		candidates = append(candidates, key)
	}
	for _, candidate := range candidates {
		if candidate == "" {
			continue
		}
		lower := strings.ToLower(candidate)
		for _, trigger := range globTriggers {
			if globMatches(candidate, trigger) || globMatches(lower, trigger) {
				return true
			}
		}
	}
	return false
}

// lastBracketClose is where the last unescaped `]` of the unquoted text of w is: part and offset, or
// part -1 when there is none.
func lastBracketClose(w *syntax.Word) (part, offset int) {
	part, offset = -1, -1
	for index, p := range w.Parts {
		lit, ok := p.(*syntax.Lit)
		if !ok {
			continue
		}
		for position := 0; position < len(lit.Value); position++ {
			switch lit.Value[position] {
			case '\\':
				position++
			case ']':
				part, offset = index, position
			}
		}
	}
	return part, offset
}

// globWord is the word with each run of unquoted glob characters one run-time marker, so the word reads
// as built at run time while the text around the glob stays what it is. A `[` is a glob only when a `]`
// follows it.
func (k *walker) globWord(w *syntax.Word) string {
	closePart, closeOffset := lastBracketClose(w)
	var sb, run strings.Builder
	flushRun := func() {
		if run.Len() > 0 {
			marker := k.a.addDyn(run.String())
			if k.a.globRunes == nil {
				k.a.globRunes = map[rune]bool{}
			}
			for _, r := range marker {
				k.a.globRunes[r] = true
			}
			sb.WriteString(marker)
			run.Reset()
		}
	}
	for index, part := range w.Parts {
		if _, ok := part.(*syntax.ExtGlob); ok {
			run.WriteString(k.slice(part))
			continue
		}
		lit, ok := part.(*syntax.Lit)
		if ok && braceExpansion.MatchString(lit.Value) && strings.ContainsAny(lit.Value, "*?[") {
			run.WriteString(lit.Value)
			continue
		}
		if !ok || braceExpansion.MatchString(lit.Value) {
			flushRun()
			k.writeParts(&sb, []syntax.WordPart{part}, false)
			continue
		}
		for position := 0; position < len(lit.Value); position++ {
			c := lit.Value[position]
			switch {
			case c == '\\' && position+1 < len(lit.Value):
				position++
				flushRun()
				sb.WriteByte(lit.Value[position])
			case c == '*', c == '?', c == '[' && (index < closePart || (index == closePart && position < closeOffset)):
				run.WriteByte(c)
			default:
				flushRun()
				sb.WriteByte(c)
			}
		}
	}
	flushRun()
	return sb.String()
}

// markGlobs rewrites the words of a call that carry an unquoted glob the shell may expand to something
// the guard decides on, so each reads as built at run time. A glob that cannot spell any of them
// (`*.go`, `src/*`) is left as written, and so is one after a command whose arguments are text
// (`sudo rm *`) when no gh or git comes first. With nullglob set in the command, every glob after the gh
// or git word of a call is marked: one with no match is no word, and the next word moves up. It reports
// whether it marked a word.
func (k *walker) markGlobs(args []*syntax.Word, words []string) (marked bool) {
	isGit := func(word string) bool {
		name := baseName(word)
		return name == "gh" || name == "git" || name == "hub" || hasDyn(word)
	}
	first := baseName(words[0])
	gitLike := slices.ContainsFunc(words, isGit) || wrappers[first] || shells[first] || first == "find" || first == "eval"
	ghCall := slices.ContainsFunc(words, func(word string) bool {
		name := baseName(word)
		return name == "gh" || name == "hub" || hasDyn(word)
	})
	stop := len(args)
	for index, word := range words {
		if isGit(word) {
			break
		}
		if printers[baseName(word)] {
			stop = index + 1
			break
		}
	}
	gitAt := slices.IndexFunc(words, isGit)
	for index := 1; index < stop; index++ {
		vanishes := k.a.nullglob && gitAt >= 0 && index > gitAt
		if !globbed(args[index]) || !(globSpells(args[index], ghCall) || vanishes) {
			continue
		}
		if !gitLike && strings.Trim(globPattern(args[index]), "*?[]!^") == "" {
			continue
		}
		words[index] = k.globWord(args[index])
		marked = true
	}
	return marked
}

// shifts is true for the marker of a glob or of a brace expansion, which become several words.
func (a *analysis) shifts(r rune) bool { return a.globRunes[r] || a.braced[r] }

// mayShift is true for a word with a glob or a brace expansion in it: it may be several words, which
// moves the words after it up to the place of the value of the option before it.
func (a *analysis) mayShift(word string) bool { return strings.IndexFunc(word, a.shifts) >= 0 }

// globOpens is true when a word with a glob or a brace expansion, as the value of an option, may expand
// to words that shift the subcommand of the call: all of them start with the text before the first part
// built at run time, so that text is empty, starts with a dash (a file named `--repo` or `-R` is an
// option that takes a word of the call as its value), or is the start of one of names, the words the
// guard decides on. A slash before the first glob is in every word, and none that takes the next word
// as its value has one, unless a part built at run time follows that slash and may split it.
func (a *analysis) globOpens(word string, names iter.Seq[string]) bool {
	if at := strings.IndexFunc(word, a.shifts); at >= 0 {
		if slash := strings.LastIndex(word[:at], "/"); slash >= 0 {
			return strings.ContainsFunc(word[slash:], func(r rune) bool { return isDynRune(r) && !a.shifts(r) })
		}
	}
	prefix := word
	if at := strings.IndexFunc(word, isDynRune); at >= 0 {
		prefix = word[:at]
	}
	if prefix == "" || prefix[0] == '-' {
		return true
	}
	prefix = strings.ToLower(prefix)
	for name := range names {
		if strings.HasPrefix(strings.ToLower(name), prefix) {
			return true
		}
	}
	return false
}
