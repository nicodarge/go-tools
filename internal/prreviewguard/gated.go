package prreviewguard

import (
	"regexp"
	"regexp/syntax"
	"strings"
)

const (
	maxGateSet = 64
	maxGateLen = 32
)

// gated is a regular expression that is looked for only in a text which holds one of the literals every
// match of it holds. The scan for a literal is a vector instruction and the match of a large text is not,
// so a text of hundreds of kilobytes that cannot match is turned away at a thousandth of the cost.
type gated struct {
	*regexp.Regexp
	needles []needle
}

// needle is a literal, in lower case when the match ignores case.
type needle struct {
	text string
	fold bool
}

func mustGated(pattern string) *gated {
	return &gated{Regexp: regexp.MustCompile(pattern), needles: requiredLiterals(pattern)}
}

// MatchString reports what the regular expression does, after the cheaper scan.
func (g *gated) MatchString(text string) bool {
	if len(g.needles) > 0 && !g.holds(text) {
		return false
	}
	return g.Regexp.MatchString(text)
}

// FindAllStringIndex is what the regular expression finds, after the cheaper scan.
func (g *gated) FindAllStringIndex(text string, limit int) [][]int {
	if len(g.needles) > 0 && !g.holds(text) {
		return nil
	}
	return g.Regexp.FindAllStringIndex(text, limit)
}

// FindAllStringSubmatch is what the regular expression finds, after the cheaper scan.
func (g *gated) FindAllStringSubmatch(text string, limit int) [][]string {
	if len(g.needles) > 0 && !g.holds(text) {
		return nil
	}
	return g.Regexp.FindAllStringSubmatch(text, limit)
}

// holds is true when the text has one of the needles, or may match with none of them in it: a letter
// that a case-folded match reads as an ASCII one without it being so (U+017F folds to s, U+212A to k).
func (g *gated) holds(text string) bool {
	lower, lowered := "", false
	for _, n := range g.needles {
		if !n.fold {
			if strings.Contains(text, n.text) {
				return true
			}
			continue
		}
		if !lowered {
			if strings.Contains(text, "\u017f") || strings.Contains(text, "\u212a") {
				return true
			}
			lower, lowered = strings.ToLower(text), true
		}
		if strings.Contains(lower, n.text) {
			return true
		}
	}
	return false
}

// requiredLiterals returns literals of which every match of the pattern holds at least one, or nil when
// the pattern has none that it can name (a case-folded literal, a class, a repetition that may be empty).
func requiredLiterals(pattern string) []needle {
	parsed, err := syntax.Parse(pattern, syntax.Perl)
	if err != nil {
		return nil
	}
	set, ok := requiredSet(parsed.Simplify())
	if !ok {
		return nil
	}
	seen := map[needle]bool{}
	var distinct []needle
	for _, n := range set {
		if !seen[n] {
			seen[n] = true
			distinct = append(distinct, n)
		}
	}
	return distinct
}

func requiredSet(re *syntax.Regexp) ([]needle, bool) {
	if set, ok := exactSet(re); ok {
		if shortest(set) == 0 {
			return nil, false
		}
		return set, true
	}
	switch re.Op {
	case syntax.OpCapture, syntax.OpPlus:
		return requiredSet(re.Sub[0])
	case syntax.OpRepeat:
		if re.Min >= 1 {
			return requiredSet(re.Sub[0])
		}
	case syntax.OpAlternate:
		var union []needle
		for _, sub := range re.Sub {
			set, ok := requiredSet(sub)
			if !ok {
				return nil, false
			}
			union = append(union, set...)
		}
		return union, len(union) <= maxGateSet*maxGateSet
	case syntax.OpConcat:
		var best []needle
		consider := func(set []needle, ok bool) {
			if ok && shortest(set) > 0 && (best == nil || shortest(set) > shortest(best) ||
				(shortest(set) == shortest(best) && len(set) < len(best))) {
				best = set
			}
		}
		var run []needle
		inRun := false
		flush := func() {
			if inRun {
				consider(run, true)
			}
			run, inRun = nil, false
		}
		for _, sub := range re.Sub {
			set, ok := exactSet(sub)
			if !ok {
				flush()
				consider(requiredSet(sub))
				continue
			}
			if !inRun {
				run, inRun = []needle{{}}, true
			}
			if joined := product(run, set); joined != nil {
				run = joined
				continue
			}
			flush()
			run, inRun = product([]needle{{}}, set), true
			if run == nil {
				inRun = false
			}
		}
		flush()
		return best, best != nil
	}
	return nil, false
}

// exactSet returns every text the expression can match, when there are few and the case is not folded.
func exactSet(re *syntax.Regexp) ([]needle, bool) {
	switch re.Op {
	case syntax.OpEmptyMatch, syntax.OpBeginLine, syntax.OpEndLine, syntax.OpBeginText, syntax.OpEndText,
		syntax.OpWordBoundary, syntax.OpNoWordBoundary:
		return []needle{{}}, true
	case syntax.OpLiteral:
		text := string(re.Rune)
		fold := re.Flags&syntax.FoldCase != 0
		if len(text) > maxGateLen || (fold && !isASCII(text)) {
			return nil, false
		}
		if fold {
			text = strings.ToLower(text)
		}
		return []needle{{text, fold}}, true
	case syntax.OpCapture:
		return exactSet(re.Sub[0])
	case syntax.OpQuest:
		set, ok := exactSet(re.Sub[0])
		if !ok {
			return nil, false
		}
		return append([]needle{{}}, set...), len(set) < maxGateSet
	case syntax.OpCharClass:
		var set []needle
		for index := 0; index+1 < len(re.Rune); index += 2 {
			if re.Rune[index+1]-re.Rune[index] >= 8 || len(set) >= 8 {
				return nil, false
			}
			for char := re.Rune[index]; char <= re.Rune[index+1]; char++ {
				set = append(set, needle{text: string(char)})
			}
		}
		return set, len(set) > 0 && len(set) <= 8
	case syntax.OpAlternate:
		var union []needle
		for _, sub := range re.Sub {
			set, ok := exactSet(sub)
			if !ok {
				return nil, false
			}
			union = append(union, set...)
			if len(union) > maxGateSet {
				return nil, false
			}
		}
		return union, true
	case syntax.OpConcat:
		run := []needle{{}}
		for _, sub := range re.Sub {
			set, ok := exactSet(sub)
			if !ok {
				return nil, false
			}
			if run = product(run, set); run == nil {
				return nil, false
			}
		}
		return run, true
	}
	return nil, false
}

// product is every text of a followed by one of b, or nil when there are too many or they are too long.
func product(a, b []needle) []needle {
	if len(a)*len(b) > maxGateSet {
		return nil
	}
	out := make([]needle, 0, len(a)*len(b))
	for _, x := range a {
		for _, y := range b {
			if len(x.text)+len(y.text) > maxGateLen {
				return nil
			}
			joined := needle{x.text + y.text, x.fold || y.fold}
			if joined.fold {
				joined.text = strings.ToLower(joined.text)
			}
			out = append(out, joined)
		}
	}
	return out
}

func shortest(set []needle) int {
	least := -1
	for _, n := range set {
		if least < 0 || len(n.text) < least {
			least = len(n.text)
		}
	}
	return least
}

func isASCII(text string) bool {
	for index := 0; index < len(text); index++ {
		if text[index] >= 0x80 {
			return false
		}
	}
	return true
}
