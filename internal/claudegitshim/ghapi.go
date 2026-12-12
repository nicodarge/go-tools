package claudegitshim

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"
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
			return "gh api POST " + path + " opens a pull request outside `gh pr create`, which checks the review verdict"
		case method == "PUT" && prMergeAPIPath.MatchString(path):
			return "gh api PUT " + path + " merges a pull request outside `gh pr merge`, which needs --squash and --match-head-commit"
		case path == "search/issues":
			if reason := s.apiSearch(endpoint, fields); reason != "" {
				return reason
			}
		}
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
	for _, chunk := range strings.Split(apiQuery(endpoint), "&") {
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
