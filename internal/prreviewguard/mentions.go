package prreviewguard

import (
	"regexp"
	"strings"
)

var (
	quoteChars   = strings.NewReplacer("'", "", `"`, "", `\`, "")
	wordPR       = regexp.MustCompile(`(?i)\bpr\b`)
	wordCreate   = regexp.MustCompile(`(?i)\b(?:create|new|ready)\b`)
	wordAPI      = regexp.MustCompile(`(?i)\bapi\b`)
	wordPulls    = regexp.MustCompile(`(?i)\bpulls\b`)
	wordGraphQL  = regexp.MustCompile(`(?i)\bgraphql\b`)
	wordGH       = regexp.MustCompile(`\bgh\b`)
	wordGit      = regexp.MustCompile(`\bgit\b`)
	wordSendPack = regexp.MustCompile(`\bsend-pack\b`)
	wordPush     = regexp.MustCompile(`(?i)\bpush\b`)
	wordEnvExec  = regexp.MustCompile(`(?i)\b(?:env|exec)\b`)
	wordResetGit = regexp.MustCompile(`\b(?:sudo|doas|su|runuser)\b[^;&|\n]*\bgit\b`)
	wordAlias    = regexp.MustCompile(`\balias\b`)
	wordConfig   = regexp.MustCompile(`\bconfig\b|(?:^|\s)-c\b|--config-env`)
	configHint   = regexp.MustCompile(`(?i)\bincludeif\.|\binclude\.|\btemplatedir\b|\balias\.[a-z]`)
	specialSyn   = regexp.MustCompile(`[{*?\[]|\$'`)
	percentCode  = regexp.MustCompile(`%[0-9A-Fa-f]{2}`)
	dynamicChars = regexp.MustCompile("[$`]")
	dynamicLead  = regexp.MustCompile("^[ \t({!]*(?:[A-Za-z_][A-Za-z0-9_]*=\\S*[ \t]+)*[$`]")
	segmentSplit = regexp.MustCompile(`[\n;&|]`)
	bypassHint   = regexp.MustCompile(`(?:^|[^\w-])--no-v(?:e(?:r(?:i(?:fy?)?)?)?)?(?:[^\w-]|$)` +
		`|(?i:\bhookspath\b)` +
		`|\bGIT_CONFIG_(?:COUNT|KEY_\d+|VALUE_\d+|PARAMETERS|GLOBAL|SYSTEM|NOSYSTEM)\b` +
		`|\bCLAUDECODE\b` +
		`|alias\.\w+\s*=` +
		`|\bconfig\s+(?:--\S+\s+)*alias\.`)
)

const (
	maxBraceWords  = 64
	maxBraceRounds = 8
)

var braceGroup = regexp.MustCompile(`\{[^{}]*,[^{}]*\}`)

// expandBraceToken is the words a brace expansion makes of one word, joined by spaces; a word with no
// group, or that would make more than maxBraceWords, is returned as it is.
func expandBraceToken(token string) string {
	if !strings.Contains(token, "{") {
		return token
	}
	words := []string{token}
	for round := 0; round < maxBraceRounds; round++ {
		var next []string
		changed := false
		for _, word := range words {
			loc := braceGroup.FindStringIndex(word)
			if loc == nil {
				next = append(next, word)
				continue
			}
			changed = true
			for _, option := range strings.Split(word[loc[0]+1:loc[1]-1], ",") {
				next = append(next, word[:loc[0]]+option+word[loc[1]:])
			}
		}
		if len(next) > maxBraceWords {
			return token
		}
		words = next
		if !changed {
			break
		}
	}
	return strings.Join(words, " ")
}

var wordToken = regexp.MustCompile(`\S+`)

// hintText is the command as the cheap first look reads it: ANSI-C quotes, quotes and backslashes
// removed, and every brace expansion written out, so `p"u"sh`, `p$'u'sh` and `p{u,u}sh` all show up
// as push.
func hintText(command string) string {
	return wordToken.ReplaceAllStringFunc(quoteChars.Replace(strings.ReplaceAll(command, "$'", "'")), expandBraceToken)
}

func pushHint(flat string) bool {
	return wordPush.MatchString(flat) || wordSendPack.MatchString(flat) || bypassHint.MatchString(flat)
}

// mentionsPRCreate is true for a hint text that spells `pr` next to create, new or ready, or a GraphQL
// mutation that opens or readies a pull request.
func mentionsPRCreate(flat string) bool {
	return (wordPR.MatchString(flat) && wordCreate.MatchString(flat)) || apiGraphQL.MatchString(flat)
}

// mentionsOpening is true for a hint text with a call that opens a pull request: mentionsPRCreate, or
// one line that has an api call with pulls or graphql in it.
func mentionsOpening(flat string) bool {
	if mentionsPRCreate(flat) {
		return true
	}
	for _, segment := range segmentSplit.Split(flat, -1) {
		if wordAPI.MatchString(segment) && (wordPulls.MatchString(segment) || wordGraphQL.MatchString(segment)) {
			return true
		}
	}
	return false
}

// mentionsPullRequest is true for a hint text that spells opening or readying a pull request: the above,
// or an api call with pulls or graphql.
func mentionsPullRequest(flat string) bool {
	if mentionsPRCreate(flat) {
		return true
	}
	return wordAPI.MatchString(flat) && (wordPulls.MatchString(flat) || wordGraphQL.MatchString(flat))
}

// mentions is the cheap first look at a command, on the text with quotes and backslashes removed so
// `p"r" cr""eate` still shows up. A command that does not parse is refused only when this is true, so
// a parser fault never blocks an ordinary Bash call; a command that parses is read only when it is true.
func mentions(command string) bool {
	flat := hintText(command)
	if mentionsPullRequest(flat) || wordSendPack.MatchString(flat) {
		return true
	}
	if (wordGit.MatchString(flat) || wordGH.MatchString(flat)) && specialSyn.MatchString(command) {
		return true
	}
	if (wordPush.MatchString(flat) || wordPulls.MatchString(flat) || wordGraphQL.MatchString(flat) || wordPR.MatchString(flat)) &&
		specialSyn.MatchString(command) {
		return true
	}
	if wordAlias.MatchString(flat) && (wordGH.MatchString(flat) || pushHint(flat)) {
		return true
	}
	if wordGit.MatchString(flat) && configHint.MatchString(flat) {
		return true
	}
	segments := segmentSplit.Split(flat, -1)
	for _, segment := range segments {
		if wordAPI.MatchString(segment) && (dynamicChars.MatchString(segment) || percentCode.MatchString(segment)) {
			return true
		}
	}
	for _, segment := range segments {
		if !dynamicChars.MatchString(segment) {
			continue
		}
		if wordGH.MatchString(segment) || (wordGit.MatchString(segment) && wordConfig.MatchString(segment)) {
			return true
		}
	}
	if !pushHint(flat) {
		return false
	}
	if bypassHint.MatchString(flat) || wordEnvExec.MatchString(flat) || wordResetGit.MatchString(flat) {
		return true
	}
	for _, segment := range segments {
		if dynamicChars.MatchString(segment) && wordGit.MatchString(segment) {
			return true
		}
		if dynamicLead.MatchString(segment) {
			return true
		}
	}
	return false
}
