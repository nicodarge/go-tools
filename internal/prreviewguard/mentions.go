package prreviewguard

import (
	"regexp"
	"strconv"
	"strings"
)

var (
	quoteChars   = strings.NewReplacer("'", "", `"`, "", `\`, "")
	wordPR       = mustGated(`(?i)\bpr\b`)
	wordCreate   = mustGated(`(?i)\b(?:create|new|ready)\b`)
	wordAPI      = mustGated(`(?i)\bapi\b`)
	wordPulls    = mustGated(`(?i)\bpulls\b`)
	wordGraphQL  = mustGated(`(?i)\bgraphql\b`)
	wordGH       = mustGated(`\bgh\b`)
	wordGit      = mustGated(`\bgit\b`)
	wordHub      = mustGated(`\bhub\b`)
	wordPullReq  = mustGated(`(?i)\bpull-request\b`)
	wordSendPack = mustGated(`\bsend-pack\b`)
	wordPush     = mustGated(`(?i)\bpush\b`)
	wordEnvExec  = mustGated(`(?i)\b(?:env|exec)\b`)
	wordResetGit = mustGated(`\b(?:sudo|doas|su|runuser)\b[^;&|\n]*\bgit\b`)
	wordAlias    = mustGated(`\balias\b`)
	wordAliasTab = mustGated(`(?m)(?:^|<<<|[;&|(){!]|\b(?:do|then|else|elif|if|while|until|eval|trap)\b)[ \t]*(?:(?:builtin|command)[ \t]+(?:-\S*[ \t]+)*)*enable[ \t]+[-$\x60]` +
		`|\bBASH_ALIASES(?:\[|\+?=)|=BASH_ALIASES\b`)
	wordConfig   = mustGated(`\bconfig\b|(?:^|\s)-c\b|--config-env`)
	configHint   = mustGated(`(?i)\bincludeif\.|\binclude\.|\btemplatedir\b|\balias\.[a-z]`)
	specialSyn   = regexp.MustCompile(`[{*?\[]|\$'`)
	percentCode  = regexp.MustCompile(`%[0-9A-Fa-f]{2}`)
	dynamicChars = regexp.MustCompile("[$`]")
	dynamicLead  = regexp.MustCompile("^[ \t({!]*(?:[A-Za-z_][A-Za-z0-9_]*=\\S*[ \t]+)*[$`]")
	bypassHint   = mustGated(`(?:^|[^\w-])--no-(?:v(?:e(?:r(?:i(?:fy?)?)?)?)?)?(?:[^\w-]|$)` +
		`|(?i:\bhookspath\b)` +
		`|\bGIT_CONFIG_(?:COUNT|KEY_\d+|VALUE_\d+|PARAMETERS|GLOBAL|SYSTEM|NOSYSTEM)\b` +
		"|\\bGIT_CONFIG_\\w*[*?\\[{$`]" +
		`|\bCLAUDECODE\b` +
		`|alias\.\w+\s*=` +
		`|\bconfig\s+(?:--\S+\s+)*alias\.`)
)

const (
	maxBraceWords  = 64
	maxBraceRounds = 8
)

var braceGroup = regexp.MustCompile(`\{[^{}]*,[^{}]*\}`)

// blankContinuation is a backslash, the blanks git drops under --whitespace=fix and a newline; linePrefixes
// strip the one or two characters a patch puts before each line (`+`, `-` or a space for a unified diff;
// `< ` or `> ` for a normal one; `+ `, `- `, `! ` or two blanks for a context one), so the text of a patch
// reads as the file it writes.
// Form feed and vertical tab are not blanks to git. removedLines and addedLines delete the lines a patch
// removes and the lines it adds, so a word split across a removed line reads joined in the file the patch
// makes, and in the file a reversed patch makes.
var (
	blankContinuation = regexp.MustCompile(`\\[ \t\r]*\n`)
	linePrefixes      = []*regexp.Regexp{regexp.MustCompile(`(?m)^[^\n]`), regexp.MustCompile(`(?m)^[^\n][^\n]?`)}
	removedLines      = regexp.MustCompile(`(?m)^[-<][^\n]*(?:\n|$)`)
	addedLines        = regexp.MustCompile(`(?m)^[+>][^\n]*(?:\n|$)`)
)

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

// hintText is the command as the cheap first look reads it: ANSI-C quotes, quotes and backslashes
// removed, and every brace expansion written out, so `p"u"sh`, `p$'u'sh` and `p{u,u}sh` all show up
// as push. It is also read with each backslash-newline pair joined and each `$'...'` decoded, as the
// shell does; the text as written stays too.
func hintText(command string) string {
	texts := []string{command}
	if strings.Contains(command, "$'") && strings.Contains(command, `\`) {
		texts = append(texts, decodeANSIQuotes(command))
	}
	for _, text := range texts {
		if !strings.Contains(text, "\\") {
			continue
		}
		if strings.Contains(text, "\\\n") {
			texts = append(texts, strings.ReplaceAll(text, "\\\n", ""))
		}
		if blankContinuation.MatchString(text) {
			texts = append(texts, blankContinuation.ReplaceAllString(text, ""))
			for _, strip := range linePrefixes {
				texts = append(texts, blankContinuation.ReplaceAllString(strip.ReplaceAllString(text, ""), ""))
			}
			for _, drop := range []*regexp.Regexp{removedLines, addedLines} {
				kept := drop.ReplaceAllString(text, "")
				for _, strip := range linePrefixes {
					texts = append(texts, blankContinuation.ReplaceAllString(strip.ReplaceAllString(kept, ""), ""))
				}
			}
		}
	}
	flats := make([]string, len(texts))
	for index, text := range texts {
		flats[index] = flatHint(text)
	}
	return strings.Join(flats, "\n")
}

// decodeANSIQuotes replaces each `$'...'` of the text, up to the first quote no backslash escapes, with
// what it expands to.
func decodeANSIQuotes(text string) string {
	var sb strings.Builder
	copied := 0
	for from := 0; from < len(text); {
		start := strings.Index(text[from:], "$'")
		if start < 0 {
			break
		}
		start += from
		end := start + 2
		for end < len(text) && text[end] != '\'' {
			if text[end] == '\\' {
				end++
			}
			end++
		}
		if end >= len(text) {
			break
		}
		sb.WriteString(text[copied:start])
		sb.WriteString(ansiFull(text[start+2 : end]))
		copied, from = end+1, end+1
	}
	if copied == 0 {
		return text
	}
	sb.WriteString(text[copied:])
	return sb.String()
}

// splitSegments is the text split at each newline, `;`, `&` and `|`.
func splitSegments(flat string) []string {
	var segments []string
	for {
		at := strings.IndexAny(flat, "\n;&|")
		if at < 0 {
			return append(segments, flat)
		}
		segments = append(segments, flat[:at])
		flat = flat[at+1:]
	}
}

func flatHint(command string) string {
	return expandBraceWords(quoteChars.Replace(strings.ReplaceAll(command, "$'", "'")))
}

// expandBraceWords is the text with expandBraceToken applied to each run of non-blank characters that holds a
// `{`; the rest is left as it is.
func expandBraceWords(text string) string {
	var sb strings.Builder
	copied := 0
	for from := 0; from < len(text); {
		at := strings.IndexByte(text[from:], '{')
		if at < 0 {
			break
		}
		at += from
		start, end := at, at
		for start > copied && !isBlank(text[start-1]) {
			start--
		}
		for end < len(text) && !isBlank(text[end]) {
			end++
		}
		sb.WriteString(text[copied:start])
		sb.WriteString(expandBraceToken(text[start:end]))
		copied, from = end, end
	}
	if copied == 0 {
		return text
	}
	sb.WriteString(text[copied:])
	return sb.String()
}

func isBlank(char byte) bool {
	return char == ' ' || char == '\t' || char == '\n' || char == '\f' || char == '\r'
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
	if mentionsPRCreate(flat) || (wordHub.MatchString(flat) && wordPullReq.MatchString(flat)) {
		return true
	}
	for _, segment := range splitSegments(flat) {
		if wordAPI.MatchString(segment) && (wordPulls.MatchString(segment) || wordGraphQL.MatchString(segment)) {
			return true
		}
	}
	return false
}

// spellsBypass is true for a hint text that spells a way around the hooks: the words bypassHint holds, or
// a push with an expansion on the same line, whose argument may be --no-verify.
func spellsBypass(flat string) bool {
	if bypassHint.MatchString(flat) {
		return true
	}
	for _, segment := range splitSegments(flat) {
		if wordPush.MatchString(segment) && dynamicChars.MatchString(segment) {
			return true
		}
	}
	return false
}

// spellsOpeningOrBypass is true for a hint text that spells a pull request to open or a way around the hooks.
func spellsOpeningOrBypass(flat string) bool {
	return mentionsOpening(flat) || spellsBypass(flat)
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
	if promptAssigned.MatchString(flat) {
		return true
	}
	if appendedCommandVar.MatchString(flat) || selfReferencing(flat) || selfReferencing(command) || configHomeTouched(flat, command) {
		return true
	}
	if mentionsCall(flat, command) {
		return true
	}
	for _, printed := range printedVariants(command) {
		if mentionsCall(hintText(printed), command) {
			return true
		}
	}
	return false
}

var printsText = regexp.MustCompile(`\b(?:printf|echo)\b`)

// mentionsCall is the first look of a command that spells a pull request, a push or a git or gh call the
// guard reads, without the clauses for a command variable that holds its old value and a moved home.
func mentionsCall(flat, command string) bool {
	if mentionsPullRequest(flat) || wordSendPack.MatchString(flat) || (wordHub.MatchString(flat) && wordPullReq.MatchString(flat)) {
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
	segments := splitSegments(flat)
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
	if globSpelledNarrow(flat) {
		return true
	}
	if extGlobSpelling.MatchString(command) && (wordGit.MatchString(flat) || wordGH.MatchString(flat) || wordHub.MatchString(flat)) {
		return true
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

// triggerWords are the words a glob in the text of a program may stand for: the ones that open a pull
// request, push, or go around the hooks.
var triggerWords = []string{"gh", "git", "hub", "pr", "create", "new", "ready", "push", "send-pack", "api", "pulls", "graphql", "pull-request",
	"--no-verify", "--no-verif", "--no-veri", "--no-ver", "--no-ve", "--no-v"}

var globToken = regexp.MustCompile(`[A-Za-z0-9_*?\[\]!^:=.-]+`)

const maxGlobToken = 48

// globMatches is true when pattern, a word with `*`, `?` and `[...]` in it, can expand to word.
func globMatches(pattern, word string) bool {
	px, wx, star, mark := 0, 0, -1, 0
	for wx < len(word) {
		if px < len(pattern) {
			switch c := pattern[px]; c {
			case '*':
				star, mark = px, wx
				px++
				continue
			case '?':
				px++
				wx++
				continue
			case '[':
				if end, ok := classEnd(pattern, px); ok {
					if inClass(pattern[px+1:end], word[wx]) {
						px, wx = end+1, wx+1
						continue
					}
				} else if c == word[wx] {
					px++
					wx++
					continue
				}
			default:
				if c == word[wx] {
					px++
					wx++
					continue
				}
			}
		}
		if star < 0 {
			return false
		}
		mark++
		px, wx = star+1, mark
	}
	for px < len(pattern) && pattern[px] == '*' {
		px++
	}
	return px == len(pattern)
}

// classEnd is the index of the `]` that closes the bracket expression that opens at pattern[open].
func classEnd(pattern string, open int) (int, bool) {
	index := open + 1
	if index < len(pattern) && (pattern[index] == '!' || pattern[index] == '^') {
		index++
	}
	if index < len(pattern) && pattern[index] == ']' {
		index++
	}
	for ; index < len(pattern); index++ {
		if end, ok := posixGroupEnd(pattern, index); ok {
			index = end
			continue
		}
		if pattern[index] == ']' {
			return index, true
		}
	}
	return 0, false
}

// posixGroupEnd is the index of the last character of the `[:class:]`, `[=c=]` or `[.c.]` group that
// opens at text[open], which sits inside a bracket expression and does not close it.
func posixGroupEnd(text string, open int) (int, bool) {
	if open+3 >= len(text) || text[open] != '[' || !strings.ContainsRune(":=.", rune(text[open+1])) {
		return 0, false
	}
	if end := strings.Index(text[open+2:], text[open+1:open+2]+"]"); end >= 0 {
		return open + 2 + end + 1, true
	}
	return 0, false
}

func inClass(class string, c byte) bool {
	negated := class != "" && (class[0] == '!' || class[0] == '^')
	if negated {
		class = class[1:]
	}
	found := false
	for index := 0; index < len(class); index++ {
		if _, ok := posixGroupEnd(class, index); ok {
			return true
		}
		if index+2 < len(class) && class[index+1] == '-' {
			found = found || (class[index] <= c && c <= class[index+2])
			index += 2
			continue
		}
		found = found || class[index] == c
	}
	return found != negated
}

// globSpelled is true for a word of the text that is a glob and can expand to one of the triggerWords:
// `p?sh`, `g[i]t`, `cr*e`. A word that only has a glob character in it, as the code of a program has
// them, expands to none.
func globSpelled(flat string) bool {
	return globSpelledAmong(flat, triggerWords, false)
}

// globSpelledNarrow is globSpelled for a shell command, where `p*` and `n*` are everyday words: a token
// with a `*` counts only when two of its characters are literal.
func globSpelledNarrow(flat string) bool {
	return globSpelledAmong(flat, triggerWords, true)
}

// extGlobSpelling is the start of an extended pattern (`!(x)`, `@(x|y)`), which may match any word.
var extGlobSpelling = mustGated(`[?*+@!]\(`)

// wordNullglob is the option that makes a glob with no match vanish from the arguments, read in the hint
// text, where quotes and backslashes are gone (a quote pair inside the word), or a `shopt`, `bash -O` or
// `BASHOPTS=` operand that has an expansion or a glob in it and so may spell it.
var wordNullglob = mustGated("nullglob|\\bshopt\\b[^\n;&|]*[$`*?\\[{]|\\s-O\\s*\\S*[$`*?\\[{]|\\bBASHOPTS=\\S*[$`*?\\[{]")

// pushWords and openingWords are the triggerWords a push around the hooks and a pull request spell.
var (
	pushWords    = []string{"push", "send-pack", "--no-verify", "--no-verif", "--no-veri", "--no-ver", "--no-ve", "--no-v"}
	openingWords = []string{"pr", "create", "new", "ready", "pulls", "graphql", "pull-request", "hub"}
)

func globSpelledAmong(flat string, words []string, narrow bool) bool {
	for _, token := range globToken.FindAllString(flat, -1) {
		if len(token) > maxGlobToken || !strings.ContainsAny(token, "*?[") || strings.Trim(token, "*?[]!^") == "" {
			continue
		}
		if narrow && strings.Contains(token, "*") && len(strings.Trim(token, "*?[]!^")) < 2 {
			continue
		}
		for _, word := range words {
			if globMatches(strings.ToLower(token), word) {
				return true
			}
		}
	}
	return false
}

// joinedLiterals are the quotes between two string literals that a language puts together ("p" "r",
// "p" + "r", 'p”r').
var joinedLiterals = regexp.MustCompile(`["'](?:\s|\\\n|#[^\n]*\n)*\+?(?:\s|\\\n|#[^\n]*\n)*[rRbBfFuU]{0,2}["']`)

// mentionsProgram is mentions for the text of a program in a language other than shell (what an
// interpreter reads from a here-document): the words it spells, as above, with the literals it joins
// put together, a push next to a git, gh or hub word, hub's pull-request, a gh or api word next to a `$`
// or a backtick on one line (a command built from the environment), an api word next to a percent code,
// and a glob that expands to one of the trigger words. A `[`, a `{`, a `?` or a `*` next to a git or gh
// word is the syntax of the language, not a way to spell a command, and a command computed by the
// program itself is not read, as in the program of `python3 -c`.
func mentionsProgram(command string) bool {
	if namedEscape.MatchString(command) && wordsNamedEscapeHides.MatchString(hintText(command)) {
		return true
	}
	decoded := stringEscape.ReplaceAllStringFunc(command, decodeEscape)
	for _, text := range []string{command, joinedLiterals.ReplaceAllString(command, ""), decoded, joinedLiterals.ReplaceAllString(decoded, "")} {
		if programWords(hintText(text)) {
			return true
		}
	}
	return false
}

func programWords(flat string) bool {
	switch {
	case mentionsPullRequest(flat), wordSendPack.MatchString(flat), bypassHint.MatchString(flat):
		return true
	case wordHub.MatchString(flat) && wordPullReq.MatchString(flat):
		return true
	case wordPush.MatchString(flat) && (wordGit.MatchString(flat) || wordGH.MatchString(flat) || wordHub.MatchString(flat)):
		return true
	case wordAlias.MatchString(flat) && wordGH.MatchString(flat), wordGit.MatchString(flat) && configHint.MatchString(flat):
		return true
	}
	for _, segment := range splitSegments(flat) {
		if (dynamicChars.MatchString(segment) && (wordGH.MatchString(segment) || wordAPI.MatchString(segment))) ||
			(wordAPI.MatchString(segment) && percentCode.MatchString(segment)) {
			return true
		}
	}
	return globSpelled(flat)
}

// namedEscape is a \N{name} escape of a string literal: the character it stands for is looked up by its
// Unicode name, which no table here knows, so a text that has one next to a word it could be spelling is
// refused as unreadable.
var namedEscape = regexp.MustCompile(`\\N\{`)

var wordsNamedEscapeHides = regexp.MustCompile(`(?i)\b(?:gh|git|hub|pr|api|push|create|ready|pulls|graphql)\b`)

var stringEscape = regexp.MustCompile(`\\(?:x[0-9a-fA-F]{2}|u[0-9a-fA-F]{4}|U[0-9a-fA-F]{8}|u\{[0-9a-fA-F]{1,6}\}|[0-7]{1,3})`)

// decodeEscape is the character a \xNN, \uNNNN, \UNNNNNNNN, \u{N} or octal escape of a string literal stands for.
func decodeEscape(escape string) string {
	digits, base := escape[1:], 16
	switch digits[0] {
	case 'x', 'u', 'U':
		digits = strings.Trim(digits[1:], "{}")
	default:
		base = 8
	}
	value, err := strconv.ParseInt(digits, base, 32)
	if err != nil {
		return escape
	}
	return string(rune(value))
}
