package prreviewguard

import (
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// apiPath is the path a `gh api` endpoint reaches as the server reads it: without host, query or
// fragment, percent-decoded, with empty and `.` segments dropped, `..` applied and the first segment
// in lower case. A run-time expansion stays whole in its segment.
func (k *walker) apiPath(endpoint string) string {
	path := cutAt(cutAt(stripHost(endpoint), "#"), "?")
	var parts []string
	for _, segment := range strings.Split(unquote(path), "/") {
		switch segment {
		case "", ".":
		case "..":
			if len(parts) > 0 {
				parts = parts[:len(parts)-1]
			}
		default:
			parts = append(parts, segment)
		}
	}
	if len(parts) > 0 {
		parts[0] = strings.ToLower(parts[0])
	}
	return strings.Join(parts, "/")
}

func apiQuery(endpoint string) string {
	_, query, _ := strings.Cut(cutAt(stripHost(endpoint), "#"), "?")
	return query
}

// endpointUnreadable is true when endpoint is built at run time in a way that could still spell
// `repos/<owner>/<repo>/pulls` or `repositories/<id>/pulls`, judged on the path as the server reads it.
func (k *walker) endpointUnreadable(endpoint string) bool {
	if apiBrace.MatchString(endpoint) {
		return true
	}
	written := strings.TrimLeft(cutAt(cutAt(stripHost(endpoint), "#"), "?"), "/")
	if hasDyn(written) {
		text := k.a.raw(written)
		for _, tricky := range []*regexp.Regexp{trickyDots, trickyPercent, trickyQuote, trickyBackslsh} {
			if tricky.MatchString(text) {
				return true
			}
		}
	}
	return pathUnreadable(k.apiPath(endpoint))
}

func pathUnreadable(path string) bool {
	if !hasDyn(path) {
		return false
	}
	segments := strings.Split(path, "/")
	if hasDyn(segments[0]) {
		return true
	}
	slot := 0
	switch segments[0] {
	case "repos":
		slot = 3
	case "repositories":
		slot = 2
	default:
		return false
	}
	if slices.ContainsFunc(segments[1:min(slot, len(segments))], hasDyn) {
		return true
	}
	if len(segments) <= slot || !hasDyn(segments[slot]) {
		return false
	}
	return len(segments) == slot+1
}

func queryPairs(query string) [][2]string {
	var out [][2]string
	for _, chunk := range strings.Split(query, "&") {
		if chunk == "" {
			continue
		}
		name, value, _ := strings.Cut(chunk, "=")
		out = append(out, [2]string{queryUnescape(name), queryUnescape(value)})
	}
	return out
}

func queryUnescape(s string) string {
	if decoded, err := url.QueryUnescape(s); err == nil {
		return decoded
	}
	return unquote(strings.ReplaceAll(s, "+", " "))
}

// apiHit is the Hit when `gh api <args>` opens or readies a pull request, else nil.
func (k *walker) apiHit(args []string) *hit {
	seen := &apiSeen{}
	positionals := apiArguments(args[afterAPI(args):], seen)
	for _, endpoint := range positionals {
		if k.apiPath(endpoint) == "graphql" {
			return k.graphqlHit(args, seen)
		}
	}
	sends := seen.fields || seen.input
	if seen.method != "POST" && (!sends || seen.method == "GET") {
		return nil
	}
	var pulls []string
	for _, endpoint := range positionals {
		if apiPullsPath.MatchString(k.apiPath(endpoint)) {
			pulls = append(pulls, endpoint)
		}
	}
	if len(pulls) == 0 {
		unreadable := len(positionals) == 0
		for _, endpoint := range positionals {
			unreadable = unreadable || k.endpointUnreadable(endpoint)
		}
		if unreadable {
			return &hit{action: actionCreate, argv: args, api: true,
				repoUnreadable: "the endpoint of this gh api call, which sends fields or a body, cannot be read"}
		}
		return nil
	}

	endpoint := pulls[0]
	path := k.apiPath(endpoint)
	for _, pair := range queryPairs(apiQuery(endpoint)) {
		if pair[0] != "head" {
			continue
		}
		if hasDyn(pair[1]) {
			seen.unreadable = append(seen.unreadable, "the head in the query string is built at run time")
		} else {
			seen.heads = append(seen.heads, headValue{text: pair[1], set: true})
		}
	}
	h := &hit{action: actionCreate, argv: args, api: true}
	if match := apiRepoPath.FindStringSubmatch(path); match != nil {
		owner, name := match[1], match[2]
		switch {
		case apiOwnerHolder.MatchString(owner) && apiRepoHolder.MatchString(name):
		case apiName.MatchString(owner) && apiName.MatchString(name):
			h.repo = owner + "/" + name
		default:
			h.repoUnreadable = "the repository in " + k.a.raw(endpoint) + " is not fully named"
		}
	} else {
		h.repoUnreadable = "the repository cannot be read from " + k.a.raw(endpoint) + ", which is not repos/<owner>/<repo>/pulls"
	}
	distinct := map[headValue]bool{}
	for _, v := range seen.heads {
		distinct[v] = true
	}
	if len(distinct) > 1 {
		seen.unreadable = append(seen.unreadable, "the call names more than one head")
	}
	if len(seen.heads) > 0 {
		h.head, h.headSet = seen.heads[0].text, seen.heads[0].set
	}
	h.headUnreadable = dedupe(seen.unreadable)
	return h
}

// subcommandValues are the values of the variable that is the subcommand of a gh call, when it is
// known here: the subcommand is one run-time word that is `$name` or `${name}` and nothing else, the
// program has set the variable to plain literal words before this call (literalValues), gh is written
// as itself, and no other word of the call is built at run time or spells create, new or ready.
func (k *walker) subcommandValues(sub string, args []string) ([]string, bool) {
	match := bareParam.FindStringSubmatch(k.a.raw(sub))
	if utf8.RuneCountInString(sub) != 1 || match == nil {
		return nil, false
	}
	values, ok := k.a.literals[match[1]+match[2]]
	if !ok || !k.a.liveLiterals[match[1]+match[2]] {
		return nil, false
	}
	skipped := false
	for _, arg := range args {
		if arg == sub && !skipped {
			skipped = true
			continue
		}
		if hasDyn(arg) || arg == "create" || arg == "new" || arg == "ready" {
			return nil, false
		}
	}
	return values, true
}

// valueHit judges the call once for each value its subcommand variable holds, as the words the value
// splits into; it is the hit of the one value that makes one, and the call is refused when several do.
func (k *walker) valueHit(args []string, sub string, values []string) *hit {
	at := slices.Index(args, sub)
	var found *hit
	for _, value := range values {
		words := append(append(append([]string{}, args[:at]...), strings.Fields(value)...), args[at+1:]...)
		if h := k.ghHit(words, true); h != nil {
			if found != nil {
				giveUp("a gh subcommand variable that holds more than one pull request call")
			}
			found = h
		}
	}
	return found
}

// ghHit is the Hit when `gh <args>` creates a pull request or marks one ready, else nil.
func (k *walker) ghHit(args []string, literalGh bool) *hit {
	var positionals []string
	var repo, head string
	var headSet, undo, helping bool
	skipValue := ""
	isPR := func() bool { return len(positionals) > 0 && positionals[0] == "pr" }
	for _, arg := range args {
		if skipValue != "" {
			switch {
			case skipValue == "-R" || skipValue == "--repo":
				repo = arg
			case (skipValue == "--head" || skipValue == "-H") && isPR():
				head, headSet = arg, true
			}
			skipValue = ""
			continue
		}
		switch {
		case arg == "--help" || arg == "-h":
			helping = true
		case arg == "--undo":
			undo = true
		case ghValueFlags[arg]:
			skipValue = arg
		case strings.HasPrefix(arg, "--") && strings.Contains(arg, "="):
			name, value, _ := strings.Cut(arg, "=")
			switch {
			case name == "--repo":
				repo = value
			case name == "--head" && isPR():
				head, headSet = value, true
			}
		case strings.HasPrefix(arg, "-R") && len(arg) > 2:
			repo = arg[2:]
		case strings.HasPrefix(arg, "-H") && len(arg) > 2 && isPR():
			head, headSet = arg[2:], true
		case strings.HasPrefix(arg, "-"):
		default:
			positionals = append(positionals, arg)
		}
	}
	if skipValue != "" {
		giveUp("a flag at the end of the command is missing its value")
	}
	if len(positionals) == 0 {
		return nil
	}
	switch {
	case positionals[0] == "api":
		return k.apiHit(args)
	case positionals[0] == "alias":
		if len(positionals) > 1 && positionals[1] == "import" {
			giveUp("gh alias import defines commands this hook cannot read")
		}
		if len(positionals) > 1 && positionals[1] == "set" && ghAliasUnreadable(args, positionals[2:]) {
			giveUp("gh alias set defines a command that may open a pull request or run a shell command")
		}
		for _, arg := range positionals {
			text := k.a.raw(arg)
			if aliasPR.MatchString(text) || apiGraphQL.MatchString(text) {
				giveUp("a gh alias for pr create / pr ready or for a pull-request API call")
			}
		}
		return nil
	case hasDyn(positionals[0]):
		values, known := k.subcommandValues(positionals[0], args)
		if k.a.prMentioned || !literalGh || !known {
			giveUp("gh with a subcommand built at run time that is not a variable set to literal words in this command")
		}
		return k.valueHit(args, positionals[0], values)
	}
	if positionals[0] != "pr" || len(positionals) < 2 {
		return nil
	}
	if hasDyn(positionals[1]) {
		giveUp("gh pr with a subcommand built at run time")
	}
	var action string
	switch positionals[1] {
	case "create", "new":
		action = actionCreate
	case "ready":
		action = actionReady
	default:
		return nil
	}
	if helping || (action == actionReady && undo) {
		return nil
	}
	h := &hit{action: action, argv: args, repo: repo, head: head, headSet: headSet}
	if action == actionReady && len(positionals) > 2 {
		h.target = positionals[2]
	}
	return h
}
