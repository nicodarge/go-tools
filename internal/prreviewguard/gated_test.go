package prreviewguard

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestRequiredLiterals(t *testing.T) {
	for pattern, want := range map[string][]string{
		`\bgit\b`:           {"git"},
		`(?i)\bPush\b`:      {"push/fold"},
		`foo|bar`:           {"bar", "foo"},
		`\b(?:ab|ac)d\b`:    {"abd", "acd"},
		`x[yz]?w`:           {"xw", "xyw", "xzw"},
		`a*`:                nil,
		`x|y*`:              nil,
		`(?s).+`:            nil,
		`(?i)\x{212a}`:      {"k/fold"},
		`(?:foo|ba+r)z`:     {"z"},
		`[a-z]+bypass[0-9]`: {"bypass"},
	} {
		var got []string
		for _, n := range requiredLiterals(pattern) {
			if n.fold {
				got = append(got, n.text+"/fold")
			} else {
				got = append(got, n.text)
			}
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("%s: required %q, want %q", pattern, got, want)
		}
	}
}

// TestGatedPatternsAgreeWithTheirRegularExpressions pins that the scan for a literal never turns away a
// text the regular expression matches: each pattern is tried on its own literals, on them in upper case, on
// the letters a case-folded match reads as ASCII ones, and on text that holds none.
func TestGatedPatternsAgreeWithTheirRegularExpressions(t *testing.T) {
	patterns := []*gated{wordPush, wordPR, wordGit, wordSendPack, wordAliasTab, bypassHint, evaluators, nameWords,
		looseNames, runTimeNames, promptExpansion, promptAssigned, integerDecl, arithmeticContext, homeWord, trapWord,
		readonlyWords, failglobWords, apiGraphQL, extGlobSpelling, wordNullglob, mustGated(`(?i)\bk\b`), mustGated(`(?i)\bs[a-z]+\b`)}
	for index, g := range patterns {
		texts := []string{"", "echo hello", "x = 1 ; y", "K", "ſa", "K", "S"}
		for _, n := range g.needles {
			for _, around := range []string{"%s", " %s ", "x%sx", ";%s;", "-%s", "$%s", "(%s)"} {
				texts = append(texts, fmt.Sprintf(around, n.text), strings.ToUpper(fmt.Sprintf(around, n.text)))
			}
		}
		for _, text := range texts {
			if got, want := g.MatchString(text), g.Regexp.MatchString(text); got != want {
				t.Errorf("pattern %d on %q: gated %v, regular expression %v", index, text, got, want)
			}
			if got, want := len(g.FindAllStringIndex(text, -1)), len(g.Regexp.FindAllStringIndex(text, -1)); got != want {
				t.Errorf("pattern %d on %q: gated finds %d, regular expression %d", index, text, got, want)
			}
		}
	}
}
