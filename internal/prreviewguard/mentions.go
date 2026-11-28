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

func pushHint(flat string) bool {
	return wordPush.MatchString(flat) || bypassHint.MatchString(flat)
}

// mentions is the cheap first look at a command, on the text with quotes and backslashes removed so
// `p"r" cr""eate` still shows up. A command that does not parse is refused only when this is true, so
// a parser fault never blocks an ordinary Bash call; a command that parses is read only when it is true.
func mentions(command string) bool {
	flat := quoteChars.Replace(command)
	switch {
	case wordPR.MatchString(flat) && wordCreate.MatchString(flat):
		return true
	case apiGraphQL.MatchString(flat):
		return true
	case wordAPI.MatchString(flat) && (wordPulls.MatchString(flat) || wordGraphQL.MatchString(flat)):
		return true
	case wordSendPack.MatchString(flat):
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
		gh := wordGH.FindStringIndex(segment)
		if gh == nil {
			continue
		}
		pr := wordPR.FindStringIndex(segment[gh[1]:])
		if pr != nil && dynamicChars.MatchString(segment[gh[1]+pr[1]:]) {
			return true
		}
	}
	if !pushHint(flat) {
		return false
	}
	if bypassHint.MatchString(flat) || wordEnvExec.MatchString(flat) {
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
