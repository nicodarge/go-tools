package prreviewguard

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// maxExtGlobPadding bounds the bytes of padding the extended globs of one text cost to read: each pattern
// is parsed behind as many spaces as its offset, so that what it holds keeps its position in the text.
const maxExtGlobPadding = 64 << 20

var errTooManyExtGlobs = errors.New("too many extended globs to read")

// exposeExtGlobs puts what the patterns of a program expand next to them. The parser hands the inside
// of `@(…)`, `+(…)`, `?(…)`, `*(…)` and `!(…)` back as one literal, but a shell expands `$(…)`, a
// backquote, `${…}` and `$((…))` in it, so a command or an assignment can hide there: `[[ $x == @($(git
// push --no-verify)) ]]`. Each pattern is read as the body of a here-document (quotes are plain text and
// every expansion is live, which is more than bash does inside single quotes) and the result is added to
// the word as a double-quoted part after the pattern, which stays as it is so the word is still one that
// expands to unknown names. A pattern that does not read that way is an error: the shell would fail on it
// or read it differently.
func exposeExtGlobs(file *syntax.File) error {
	return exposeExtGlobsWithin(file, maxExtGlobPadding)
}

func exposeExtGlobsWithin(file *syntax.File, budget int) error {
	queue := []syntax.Node{file}
	for len(queue) > 0 {
		if err := unreadProcessSubstitution(queue[0]); err != nil {
			return err
		}
		var words []*syntax.Word
		syntax.Walk(queue[0], func(n syntax.Node) bool {
			if word, ok := n.(*syntax.Word); ok && hasExtGlob(word) {
				words = append(words, word)
			}
			return true
		})
		queue = queue[1:]
		for _, word := range words {
			parts := make([]syntax.WordPart, 0, len(word.Parts)+1)
			for _, part := range word.Parts {
				parts = append(parts, part)
				glob, ok := part.(*syntax.ExtGlob)
				if !ok {
					continue
				}
				body, err := extGlobBody(glob, &budget)
				if err != nil {
					return err
				}
				parts = append(parts, body)
				queue = append(queue, body)
			}
			word.Parts = parts
		}
	}
	return nil
}

func hasExtGlob(word *syntax.Word) bool {
	for _, part := range word.Parts {
		if _, ok := part.(*syntax.ExtGlob); ok {
			return true
		}
	}
	return false
}

// extGlobBody reads the inside of a pattern as a double-quoted word whose parts sit at the offsets they
// have in the text the pattern is in.
func extGlobBody(glob *syntax.ExtGlob, budget *int) (*syntax.DblQuoted, error) {
	start, end := int(glob.Pattern.Pos().Offset()), int(glob.Pattern.End().Offset())
	text := glob.Pattern.Value
	if end-start != len(text) {
		return nil, fmt.Errorf("%s: the extended glob holds text the parser changed", glob.OpPos)
	}
	if *budget -= start; *budget < 0 {
		return nil, fmt.Errorf("%s: %w", glob.OpPos, errTooManyExtGlobs)
	}
	word, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Document(strings.NewReader(strings.Repeat(" ", start) + text))
	if err != nil {
		return nil, fmt.Errorf("%s: the extended glob does not read as an expansion (%w)", glob.OpPos, err)
	}
	var parts []syntax.WordPart
	if word != nil {
		parts = word.Parts
	}
	pad := start
	for pad > 0 && len(parts) > 0 {
		lit, ok := parts[0].(*syntax.Lit)
		if !ok || strings.TrimLeft(lit.Value[:min(pad, len(lit.Value))], " ") != "" {
			break
		}
		if len(lit.Value) > pad {
			lit.Value = lit.Value[pad:]
			lit.ValuePos = glob.Pattern.Pos()
			break
		}
		pad -= len(lit.Value)
		parts = parts[1:]
	}
	closing := glob.End()
	return &syntax.DblQuoted{
		Left:  glob.Pattern.Pos(),
		Right: syntax.NewPos(closing.Offset()-1, closing.Line(), closing.Col()-1),
		Parts: parts,
	}, nil
}

const (
	shieldOpen   = iota // a shell expands the text
	shieldWeak          // inside double quotes: it expands `$` and a backquote, and `<(` is plain text
	shieldStrong        // inside single quotes or a here-document body: it expands nothing
)

// shielding is what the text of a node is, to a shell: how far quotes protect it, whether it is read as
// arithmetic, whether it is the word of an expansion inside double quotes, which a shell reads again, and
// whether that word is one where `$'` is not a quote (the word of `${v:?word}` in double quotes).
type shielding struct {
	level  int
	arith  bool
	reread bool
	inWord bool
}

// quotedDefault is true for the operators whose word is plain text under double quotes (`${v:-word}`,
// `${v:=word}`, `${v:+word}` and the forms without a colon); the word of any other operator is read as a
// pattern or a command, and a `<(` in it runs.
func quotedDefault(x *syntax.ParamExp) bool {
	if x.Exp == nil {
		return false
	}
	switch x.Exp.Op {
	case syntax.DefaultUnset, syntax.DefaultUnsetOrNull, syntax.AssignUnset, syntax.AssignUnsetOrNull,
		syntax.AlternateUnset, syntax.AlternateUnsetOrNull:
		return true
	}
	return false
}

// unreadProcessSubstitution is an error for text the parser kept whole that a shell reads as more than text:
//
//   - a `<(` or `>(` that it runs as a process substitution: the inside of an extended glob, the word of an
//     expansion, a regular expression of `=~`, an index or an arithmetic text;
//   - a `$'...'` that decodes to `$` or a backquote inside the word of an expansion, or in a pattern, that is
//     in double quotes: the shell reads what it makes again as a substitution.
//
// Double quotes protect a `<(` only in plain text and in the word of `${v:-word}`, `${v:=word}`,
// `${v:+word}` (and without the colon); the word of another operator, an index, a slice, a replacement and
// arithmetic are read as the shell reads them unquoted. Single quotes and a here-document body protect it,
// except in arithmetic and for a `$'...'` in the word of one of those operators, where `$'` is no quote. A
// command, process or backquote substitution starts again with nothing protecting it.
func unreadProcessSubstitution(root syntax.Node) error {
	hdocs := map[*syntax.Word]bool{}
	var shield []shielding
	var found error
	syntax.Walk(root, func(n syntax.Node) bool {
		if n == nil {
			if len(shield) > 0 {
				shield = shield[:len(shield)-1]
			}
			return true
		}
		var current shielding
		if len(shield) > 0 {
			current = shield[len(shield)-1]
		}
		switch x := n.(type) {
		case *syntax.Redirect:
			if x.Hdoc != nil {
				hdocs[x.Hdoc] = true
			}
		case *syntax.CmdSubst:
			current = shielding{reread: current.reread || current.level == shieldWeak}
		case *syntax.ProcSubst:
			current = shielding{reread: current.reread}
		case *syntax.ParamExp:
			current.reread = current.reread || current.level == shieldWeak
			if current.level == shieldWeak && !quotedDefault(x) {
				current.level = shieldOpen
				current.inWord = true
			}
			current.arith = current.arith || x.Index != nil || x.Slice != nil
		case *syntax.ArithmExp, *syntax.ArithmCmd, *syntax.CStyleLoop, *syntax.LetClause:
			current.arith = true
		case *syntax.BinaryTest:
			switch x.Op {
			case syntax.TsEql, syntax.TsNeq, syntax.TsLeq, syntax.TsGeq, syntax.TsLss, syntax.TsGtr:
				current.arith = true
			}
		case *syntax.DblQuoted:
			if current.level == shieldOpen && !current.arith && !x.Dollar {
				current.level = shieldWeak
			}
		case *syntax.SglQuoted:
			if current.reread && x.Dollar && rereadsAsExpansion(ansiFull(x.Value)) {
				found = fmt.Errorf("%s: a $'...' that makes a dollar or a backquote inside a word the shell reads again", x.Pos())
			}
			if (current.arith || current.inWord && x.Dollar) && textProcessSubstitution(x.Value) {
				found = fmt.Errorf("%s: a process substitution inside single quotes in arithmetic, which do not protect it", x.Pos())
			}
			if current.level == shieldOpen {
				current.level = shieldStrong
			}
		case *syntax.ExtGlob:
			if current.reread && ansiQuotedText.MatchString(x.Pattern.Value) {
				for _, quoted := range ansiQuotedText.FindAllStringSubmatch(x.Pattern.Value, -1) {
					if rereadsAsExpansion(ansiFull(quoted[1])) {
						found = fmt.Errorf("%s: a $'...' that makes a dollar or a backquote in a pattern the shell reads again", x.OpPos)
					}
				}
			}
		case *syntax.Word:
			if hdocs[x] {
				current.level = shieldStrong
			}
		case *syntax.Lit:
			if current.level == shieldOpen && found == nil && textProcessSubstitution(x.Value) {
				found = fmt.Errorf("%s: a process substitution inside text the parser does not read as one", x.Pos())
			}
		}
		shield = append(shield, current)
		return found == nil
	})
	return found
}

var ansiQuotedText = regexp.MustCompile(`\$'((?:[^'\\]|\\.)*)'`)

// rereadsAsExpansion is true for the text a `$'...'` decodes to when it holds what starts an expansion.
func rereadsAsExpansion(decoded string) bool {
	return strings.ContainsAny(decoded, "$`")
}

// textProcessSubstitution is true for a value that holds `<(` or `>(` with no backslash before the bracket
// that escapes it.
func textProcessSubstitution(value string) bool {
	for index := 0; index+1 < len(value); index++ {
		if (value[index] != '<' && value[index] != '>') || value[index+1] != '(' {
			continue
		}
		backslashes := 0
		for before := index - 1; before >= 0 && value[before] == '\\'; before-- {
			backslashes++
		}
		if backslashes%2 == 0 {
			return true
		}
	}
	return false
}
