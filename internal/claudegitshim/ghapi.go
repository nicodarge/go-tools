package claudegitshim

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/nicodarge/go-tools/internal/reviewverdict"
)

var apiHostPrefix = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*://[^/]+`)

func cutAt(s, sep string) string {
	before, _, _ := strings.Cut(s, sep)
	return before
}

// apiPath is the path a `gh api` endpoint reaches as the server reads it: without host, query or
// fragment, percent-decoded, with empty and `.` segments dropped, `..` applied and the first segment
// in lower case.
func apiPath(endpoint string) string {
	path := cutAt(cutAt(apiHostPrefix.ReplaceAllString(endpoint, ""), "#"), "?")
	if decoded, err := url.PathUnescape(path); err == nil {
		path = decoded
	}
	var parts []string
	for _, segment := range strings.Split(path, "/") {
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
	_, query, _ := strings.Cut(cutAt(apiHostPrefix.ReplaceAllString(endpoint, ""), "#"), "?")
	return query
}

// apiQueryReadings are the parameters of the endpoint's query string under both readings of it: split at `&`
// only, and split at `&` and at `;`. The server may do either, and a parameter is judged as each reading
// finds it.
func apiQueryReadings(endpoint string) [2][]string {
	query := apiQuery(endpoint)
	var ampersand []string
	for _, chunk := range strings.Split(query, "&") {
		if chunk != "" {
			ampersand = append(ampersand, chunk)
		}
	}
	return [2][]string{ampersand, strings.FieldsFunc(query, func(r rune) bool { return r == '&' || r == ';' })}
}

// apiQueryChunks are the parameters of both readings of the query string, each once.
func apiQueryChunks(endpoint string) []string {
	var chunks []string
	for _, reading := range apiQueryReadings(endpoint) {
		for _, chunk := range reading {
			if !slices.Contains(chunks, chunk) {
				chunks = append(chunks, chunk)
			}
		}
	}
	return chunks
}

type apiField struct {
	key, value string
	typed      bool
}

// ghAPI judges a `gh api` call: the method is -X/--method, else POST when fields or --input are given
// and GET otherwise, as gh decides it.
func (s *Shim) ghAPI(rest []string) string {
	parsed, err := parseGhFlags(ghAPIFlags, rest)
	if err != nil {
		return "gh api: " + err.Error()
	}
	if helping, _, _ := parsed.boolean("help"); helping {
		return ""
	}
	var fields []apiField
	for _, flag := range parsed.flags {
		if flag.name != "field" && flag.name != "raw-field" {
			continue
		}
		key, value, _ := strings.Cut(flag.value, "=")
		fields = append(fields, apiField{key: key, value: value, typed: flag.name == "field"})
	}
	input, hasInput := parsed.last("input")
	method := "GET"
	if explicit, ok := parsed.last("method"); ok {
		method = strings.ToUpper(strings.TrimSpace(explicit))
	} else if len(fields) > 0 || hasInput {
		method = "POST"
	}
	for _, header := range parsed.all("header") {
		if name, _, _ := strings.Cut(header, ":"); strings.EqualFold(strings.TrimSpace(name), methodOverrideName) {
			return "gh api -H " + methodOverrideName + " changes the method after the shim has read it"
		}
	}
	for _, endpoint := range parsed.positionals {
		path := apiPath(endpoint)
		switch {
		case path == "graphql":
			if method != "GET" {
				if reason := s.graphqlMutations(fields, input, hasInput); reason != "" {
					return reason
				}
			}
		case method == "POST" && prCreateAPIPath.MatchString(path):
			if reason := s.apiCreate(endpoint, path, fields, hasInput); reason != "" {
				return reason
			}
		case method == "PUT" && prMergeAPIPath.MatchString(path):
			if reason := s.apiMerge(endpoint, path, fields, input, hasInput); reason != "" {
				return reason
			}
		case path == "search/issues":
			if reason := s.apiSearch(endpoint, fields); reason != "" {
				return reason
			}
		}
	}
	return ""
}

var (
	apiOwnerHolder = regexp.MustCompile(`^(?:\{owner\}|:owner)$`)
	apiRepoHolder  = regexp.MustCompile(`^(?:\{repo\}|:repo)$`)
	apiName        = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
)

// apiCreate judges POST repos/<owner>/<repo>/pulls as `gh pr create` is judged: the head branch comes
// from a `head` field or the query, `{branch}` is the current branch, and the shared verdict check decides.
// A repository named by id, a head read from a file or a body, and several heads are refused once the
// call runs in a nicodarge clone, as in the text hook.
func (s *Shim) apiCreate(endpoint, path string, fields []apiField, hasInput bool) string {
	what := "gh api (opens a pull request)"
	parts := strings.Split(path, "/")
	if parts[0] != "repos" || len(parts) != 4 {
		return what + ": the repository cannot be read from " + path + ", which is not repos/<owner>/<repo>/pulls, " +
			"so it cannot be checked against a clean verdict; use `gh pr create`"
	}
	req := reviewverdict.Request{What: what}
	owner, name := parts[1], parts[2]
	switch {
	case apiOwnerHolder.MatchString(owner) && apiRepoHolder.MatchString(name):
		req.Repo = getenv(s.Env, "GH_REPO")
	case apiName.MatchString(owner) && apiName.MatchString(name):
		req.Repo = owner + "/" + name
		req.NamedText = "repository " + req.Repo
	default:
		return what + ": the repository in " + path + " is not fully named, so it cannot be checked against a clean verdict"
	}
	type head struct {
		text string
		set  bool
	}
	var heads []head
	var unreadable []string
	var perReading [2]map[head]bool
	for reading, chunks := range apiQueryReadings(endpoint) {
		perReading[reading] = map[head]bool{}
		for _, chunk := range chunks {
			key, value, _ := strings.Cut(chunk, "=")
			if decoded, err := url.QueryUnescape(key); err == nil && decoded == "head" {
				if text, decodeErr := url.QueryUnescape(value); decodeErr == nil {
					heads = append(heads, head{text: text, set: true})
					perReading[reading][head{text: text, set: true}] = true
				} else {
					unreadable = append(unreadable, "the head in the query string cannot be read")
				}
			}
		}
	}
	if !maps.Equal(perReading[0], perReading[1]) {
		unreadable = append(unreadable, "the head in the query string reads differently when `;` separates parameters")
	}
	for _, f := range fields {
		if f.key != "head" {
			continue
		}
		switch {
		case f.typed && strings.HasPrefix(f.value, "@"):
			unreadable = append(unreadable, "the head field is read from a file")
		case f.typed && f.value == "{branch}":
			heads = append(heads, head{})
		case f.typed && strings.ContainsAny(f.value, "{}"):
			unreadable = append(unreadable, "the head field holds a placeholder other than {branch}")
		default:
			heads = append(heads, head{text: f.value, set: true})
		}
	}
	if hasInput {
		unreadable = append(unreadable, "--input sends a body this shim does not read, so the head branch is unknown")
	}
	distinct := map[head]bool{}
	for _, h := range heads {
		distinct[h] = true
	}
	if len(distinct) > 1 {
		unreadable = append(unreadable, "the call names more than one head")
	}
	if len(heads) > 0 {
		req.Head, req.HeadSet = heads[0].text, heads[0].set
	}
	req.HeadUnreadable = strings.Join(unreadable, "; ")
	return s.checkReview(req, "")
}

// apiMerge allows PUT repos/<owner>/<repo>/pulls/<n>/merge (and its merge-async twin) only with
// merge_method=squash and the sha of the head that was checked, as `gh pr merge` needs --squash and
// --match-head-commit, refuses a bypass_rules or merge_action field of any value (merge_action=direct_merge
// merges past a merge queue), and scans the commit title and message for an assistant attribution. The
// fields come from -f/-F or from an --input JSON file; a body the shim cannot read is refused. The rule
// reads fields only: any query string is refused, and so is a -f/-F next to --input that names a parameter
// the rule reads (gh sends those as query parameters, and the body is the file).
func (s *Shim) apiMerge(endpoint, path string, fields []apiField, input string, hasInput bool) string {
	for _, chunk := range apiQueryChunks(endpoint) {
		name, _, _ := strings.Cut(chunk, "=")
		decoded, err := url.QueryUnescape(name)
		if err != nil {
			return "gh api PUT " + path + " has a query string whose parameter names cannot be read, so it cannot be checked"
		}
		if reason := mergeParameterReason(path, decoded, "in the query string"); reason != "" {
			return reason
		}
	}
	if apiQuery(endpoint) != "" {
		return "gh api PUT " + path + " has a query string, which the shim does not read; " +
			"send the parameters as -f/-F fields, or in the --input file when there is one"
	}
	values := map[string]string{}
	for _, f := range fields {
		if isBypassRules(f.key) || isMergeAction(f.key) {
			return mergeParameterReason(path, f.key, "")
		}
		if hasInput {
			if reason := mergeParameterReason(path, f.key, "next to --input, where gh sends it in the query string"); reason != "" {
				return reason
			}
		}
		text, reason := s.fieldText(f)
		if reason != "" {
			return reason
		}
		values[f.key] = text
	}
	if hasInput {
		if input == "-" {
			return "gh api PUT " + path + " --input - reads standard input, which the shim cannot check"
		}
		data, err := s.readFile(input)
		if err != nil {
			return fmt.Sprintf("gh api PUT %s --input %s cannot be read, so it cannot be checked", path, input)
		}
		var body map[string]any
		if json.Unmarshal(data, &body) != nil {
			return fmt.Sprintf("gh api PUT %s --input %s is not a JSON object, so it cannot be checked", path, input)
		}
		for key, value := range body {
			if isBypassRules(key) || isMergeAction(key) {
				return mergeParameterReason(path, key, "")
			}
			if text, ok := value.(string); ok {
				values[key] = text
			}
		}
	}
	if values["merge_method"] != "squash" || !hexSHA.MatchString(values["sha"]) {
		return "gh api PUT " + path + " merges a pull request: it needs merge_method=squash and sha=<head sha>, " +
			"as `gh pr merge` needs --squash and --match-head-commit"
	}
	for _, key := range []string{"commit_title", "commit_message"} {
		if reason := s.scanText(key, values[key]); reason != "" {
			return "gh api PUT " + path + ": " + reason
		}
	}
	return ""
}

// isBypassRules reports whether a request field is GitHub's bypass_rules, spelled alone or as an array
// (`bypass_rules[]`, `bypass_rules[key]`), which merges past the branch rules.
func isBypassRules(key string) bool {
	return strings.HasPrefix(strings.ToLower(mergeKeyName(key)), "bypass_rules")
}

// isMergeAction reports whether a request field is the merge-async endpoint's merge_action, whose
// direct_merge value merges past a merge queue; the shim cannot know every value it takes, so none is let
// through.
func isMergeAction(key string) bool {
	return strings.HasPrefix(strings.ToLower(mergeKeyName(key)), "merge_action")
}

// mergeRuleKeys are the parameters the merge rule reads, in lower case; one given where the rule does not
// read it (the query string, a field next to --input) would be sent to the server unchecked. A key is looked
// up by mergeKeyName, so `merge_method[]`, `sha[x]` and `[merge_method]` count as the parameter they extend.
var mergeRuleKeys = setOf("merge_method", "sha", "commit_title", "commit_message")

// mergeKeyName is the parameter a request key names for the server: the key without its leading brackets,
// up to its next bracket, so `[merge_method]`, `]merge_method` and `[sha][x]` are `merge_method` and `sha`.
func mergeKeyName(key string) string {
	name := strings.TrimLeft(key, "[]")
	if i := strings.IndexAny(name, "[]"); i >= 0 {
		name = name[:i]
	}
	return name
}

// mergeParameterReason is the refusal for a merge parameter given where the rule does not read it, or ""
// when key is not one. where is empty for a field the rule reads but refuses outright.
func mergeParameterReason(path, key, where string) string {
	switch {
	case isBypassRules(key):
		return "gh api PUT " + path + " sends bypass_rules, which merges past the branch rules"
	case isMergeAction(key):
		return "gh api PUT " + path + " sends merge_action, whose direct_merge value merges past a merge queue"
	case where != "" && mergeRuleKeys[strings.ToLower(mergeKeyName(key))]:
		return "gh api PUT " + path + " sends " + key + " " + where + ", which the shim does not read; " +
			"send it as a -f/-F field, or in the --input file when there is one"
	}
	return ""
}

// fieldText is the text a -f/-F field carries: -F reads `@file`.
func (s *Shim) fieldText(f apiField) (string, string) {
	if !f.typed || !strings.HasPrefix(f.value, "@") {
		return f.value, ""
	}
	path := f.value[1:]
	if path == "-" {
		return "", "gh api -F " + f.key + "=@- reads standard input, which the shim cannot check"
	}
	data, err := s.readFile(path)
	if err != nil {
		return "", fmt.Sprintf("gh api -F %s=@%s cannot be read, so it cannot be checked", f.key, path)
	}
	return string(data), ""
}

// graphqlMutations refuses a graphql request that opens, readies or merges a pull request. A body that
// cannot be read is refused, since the request is not a read.
func (s *Shim) graphqlMutations(fields []apiField, input string, hasInput bool) string {
	var texts []string
	for _, f := range fields {
		if f.key != "query" {
			continue
		}
		text, reason := s.fieldText(f)
		if reason != "" {
			return reason
		}
		texts = append(texts, text)
	}
	if hasInput {
		if input == "-" {
			return "gh api graphql --input - reads standard input, which the shim cannot check; use a file or -f query=..."
		}
		data, err := s.readFile(input)
		if err != nil {
			return fmt.Sprintf("gh api graphql --input %s cannot be read, so it cannot be checked", input)
		}
		texts = append(texts, string(data))
		var body struct {
			Query string `json:"query"`
		}
		if json.Unmarshal(data, &body) == nil && body.Query != "" {
			texts = append(texts, body.Query)
		}
	}
	for _, text := range texts {
		if match := prMutationPattern.FindString(text); match != "" {
			return "gh api graphql " + match + " opens, readies or merges a pull request outside `gh pr create`, " +
				"`gh pr ready` and `gh pr merge`, which check it"
		}
	}
	return ""
}

// apiSearch judges a search/issues request: its q parameter, from the URL or from a field.
func (s *Shim) apiSearch(endpoint string, fields []apiField) string {
	var queries []string
	for _, chunk := range apiQueryChunks(endpoint) {
		name, value, _ := strings.Cut(chunk, "=")
		if decodedName, err := url.QueryUnescape(name); err == nil && decodedName == "q" {
			decoded, decodeErr := url.QueryUnescape(value)
			if decodeErr != nil {
				return "gh api search/issues has a q parameter that cannot be read"
			}
			queries = append(queries, decoded)
		}
	}
	for _, f := range fields {
		if f.key != "q" {
			continue
		}
		text, reason := s.fieldText(f)
		if reason != "" {
			return reason
		}
		queries = append(queries, text)
	}
	for _, query := range queries {
		if sweepQualifier.MatchString(query) && !archivedQualifier.MatchString(query) {
			return "gh api search/issues sweeps an owner or organization without leaving archived repositories out; " +
				"add archived:false to q"
		}
	}
	return ""
}
