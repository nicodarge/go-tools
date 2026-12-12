package prreviewguard

import (
	"errors"
	"fmt"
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

// unreadProcessSubstitution is an error for a `<(` or `>(` that the parser kept as text and that a shell
// runs as a process substitution: the inside of an extended glob and of the word of `${name:?word}`,
// `${name:=word}` and the like, and a regular expression of `=~`. It is never part of a legitimate pattern.
// Text a shell does not expand that way is left alone: a quoted string, a here-document body, arithmetic,
// an escaped bracket.
func unreadProcessSubstitution(root syntax.Node) error {
	hdocs := map[*syntax.Word]bool{}
	var shield []bool
	var found error
	syntax.Walk(root, func(n syntax.Node) bool {
		if n == nil {
			if len(shield) > 0 {
				shield = shield[:len(shield)-1]
			}
			return true
		}
		current := len(shield) > 0 && shield[len(shield)-1]
		switch x := n.(type) {
		case *syntax.Redirect:
			if x.Hdoc != nil {
				hdocs[x.Hdoc] = true
			}
		case *syntax.CmdSubst, *syntax.ProcSubst:
			current = false
		case *syntax.DblQuoted, *syntax.SglQuoted, *syntax.ArithmExp, *syntax.ArithmCmd, *syntax.CStyleLoop, *syntax.LetClause:
			current = true
		case *syntax.Word:
			current = current || hdocs[x]
		case *syntax.Lit:
			if !current && found == nil && textProcessSubstitution(x.Value) {
				found = fmt.Errorf("%s: a process substitution inside text the parser does not read as one", x.Pos())
			}
		}
		shield = append(shield, current)
		return found == nil
	})
	return found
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
