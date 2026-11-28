package prreviewguard

import (
	"regexp"
	"strings"
)

// hit is something a command does that the guard judges: opening or readying a pull request, or
// pushing around the pre-push gate.
type hit struct {
	action         string
	argv           []string
	repo           string
	head           string
	headSet        bool
	target         string
	reason         string
	api            bool
	repoUnreadable string
	headUnreadable string
	envRepo        bool
	ours           bool
}

const (
	actionCreate = "create"
	actionReady  = "ready"
	actionBypass = "bypass"
)

var ghValueFlags = setOf("-R", "--repo", "--hostname", "-H", "--head", "--base", "-B", "-t", "--title", "-b", "--body",
	"--body-file", "-F", "-l", "--label", "-a", "--assignee", "-r", "--reviewer", "-m", "--milestone",
	"-p", "--project", "-T", "--template", "--recover", "--add-label", "--remove-label",
	"--add-assignee", "--remove-assignee", "--add-reviewer", "--remove-reviewer", "--add-project",
	"--remove-project", "--subject", "--search", "-S", "--author", "-A", "--state", "-s", "--json",
	"-q", "--jq", "--limit", "-L", "--match-head-commit")

var (
	apiLongFlags = setOf("--cache", "--field", "--header", "--hostname", "--input", "--jq", "--method", "--preview",
		"--raw-field", "--template")
	apiShortFlags = map[byte]string{'F': "--field", 'H': "--header", 'X': "--method", 'f': "--raw-field",
		'p': "--preview", 'q': "--jq", 't': "--template"}

	apiPullsPath   = regexp.MustCompile(`(?i)(?:^|/)pulls/?(?:\?.*)?$`)
	apiRepoPath    = regexp.MustCompile(`(?i)^/?repos/([^/?]+)/([^/?]+)/pulls/?(?:\?.*)?$`)
	apiHostPrefix  = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*://[^/]+`)
	apiOwnerHolder = regexp.MustCompile(`^(?:\{owner\}|:owner)$`)
	apiRepoHolder  = regexp.MustCompile(`^(?:\{repo\}|:repo)$`)
	apiName        = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
	apiMutation    = regexp.MustCompile(`\b(?:createPullRequest|markPullRequestReadyForReview)\b`)
	apiGraphQL     = regexp.MustCompile(`(?i)createPullRequest|markPullRequestReadyForReview`)
	apiBrace       = regexp.MustCompile(`^\{[^{}/]*\}$`)
	trickyDots     = regexp.MustCompile(`(?:^|[^.])\.\.(?:[^.]|$)`)
	trickyPercent  = regexp.MustCompile(`(?i)%2e`)
	trickyQuote    = regexp.MustCompile(`['"]`)
	trickyBackslsh = regexp.MustCompile(`\\`)
	bareParam      = regexp.MustCompile(`^\$(?:([A-Za-z_][A-Za-z0-9_]*)|\{([A-Za-z_][A-Za-z0-9_]*)\})$`)
	aliasPR        = regexp.MustCompile(`(?s)\bpr\s+(?:create|new|ready)\b|\bapi\b.*\bpulls\b`)
)

var ghAliasRisky = regexp.MustCompile(`(?is)^\s*(?:pr\b|!|api\s*(?:-|$))|graphql|\$`)

// ghAliasUnreadable is true for a `gh alias set` that may define a pull-request command or a shell
// command: a shell alias, or an expansion that starts with pr, `!` or a bare api, names GraphQL, or
// has a placeholder or a run-time word.
func ghAliasUnreadable(args, expansion []string) bool {
	for _, arg := range args {
		if arg == "-s" || arg == "--shell" || strings.HasPrefix(arg, "--shell=") {
			return true
		}
	}
	if len(expansion) < 2 {
		return len(expansion) == 0
	}
	text := strings.Join(expansion[1:], " ")
	return hasDyn(text) || ghAliasRisky.MatchString(text)
}

func setOf(items ...string) map[string]bool {
	out := make(map[string]bool, len(items))
	for _, item := range items {
		out[item] = true
	}
	return out
}

type headValue struct {
	text string
	set  bool
}

type queryField struct {
	text  string
	typed bool
}

type apiSeen struct {
	method     string
	fields     bool
	input      bool
	heads      []headValue
	unreadable []string
	queries    []queryField
}

func dedupe(items []string) string {
	seen := map[string]bool{}
	var out []string
	for _, item := range items {
		if !seen[item] {
			seen[item] = true
			out = append(out, item)
		}
	}
	return strings.Join(out, "; ")
}

func (s *apiSeen) option(flag, value string) {
	switch flag {
	case "--method":
		s.method = strings.ToUpper(value)
	case "--input":
		s.input = true
		s.unreadable = append(s.unreadable, "--input sends a body this hook cannot read, so the head branch is unknown")
	case "--raw-field", "--field":
		s.fields = true
		key, text, _ := strings.Cut(value, "=")
		typed := flag == "--field"
		if hasDyn(key) {
			s.unreadable = append(s.unreadable, "a field name is built at run time")
			return
		}
		if key == "query" {
			s.queries = append(s.queries, queryField{text: text, typed: typed})
		}
		if key != "head" {
			return
		}
		switch {
		case hasDyn(text):
			s.unreadable = append(s.unreadable, "the head field is built at run time")
		case typed && strings.HasPrefix(text, "@"):
			s.unreadable = append(s.unreadable, "the head field is read from a file")
		case typed && text == "{branch}":
			s.heads = append(s.heads, headValue{})
		case typed && strings.ContainsAny(text, "{}"):
			s.unreadable = append(s.unreadable, "the head field holds a placeholder other than {branch}")
		default:
			s.heads = append(s.heads, headValue{text: text, set: true})
		}
	}
}

// apiArguments reads the arguments after `gh api` as pflag does, notes the options into seen and
// returns the positionals.
func apiArguments(args []string, seen *apiSeen) []string {
	var positionals []string
	index := 0
	for index < len(args) {
		arg := args[index]
		index++
		switch {
		case arg == "--":
			positionals = append(positionals, args[index:]...)
			return positionals
		case strings.HasPrefix(arg, "--"):
			name, value, equals := strings.Cut(arg, "=")
			if !apiLongFlags[name] {
				continue
			}
			if !equals {
				if index >= len(args) {
					giveUp("a flag at the end of the command is missing its value")
				}
				value = args[index]
				index++
			}
			seen.option(name, value)
		case strings.HasPrefix(arg, "-") && len(arg) > 1:
			cluster := arg[1:]
			for cluster != "" {
				flag, known := apiShortFlags[cluster[0]]
				cluster = cluster[1:]
				if !known {
					continue
				}
				var value string
				switch {
				case strings.HasPrefix(cluster, "=") && len(cluster) > 1:
					value = cluster[1:]
				case cluster != "":
					value = cluster
				case index < len(args):
					value = args[index]
					index++
				default:
					giveUp("a flag at the end of the command is missing its value")
				}
				seen.option(flag, value)
				break
			}
		default:
			positionals = append(positionals, arg)
		}
	}
	return positionals
}

func afterAPI(args []string) int {
	skip := false
	for index, arg := range args {
		switch {
		case skip:
			skip = false
		case ghValueFlags[arg]:
			skip = true
		case !strings.HasPrefix(arg, "-"):
			return index + 1
		}
	}
	return len(args)
}

func (k *walker) graphqlHit(args []string, seen *apiSeen) *hit {
	var unreadableWhy []string
	if seen.input {
		unreadableWhy = append(unreadableWhy, "--input sends a body")
	}
	for _, q := range seen.queries {
		if apiMutation.MatchString(q.text) {
			return &hit{action: actionCreate, argv: args, api: true, repoUnreadable: "a GraphQL mutation that opens or " +
				"readies a pull request names its repository and branch by node id, which this hook cannot read"}
		}
		switch {
		case q.typed && strings.HasPrefix(q.text, "@"):
			unreadableWhy = append(unreadableWhy, "the query is read from a file")
		case hasDyn(q.text):
			unreadableWhy = append(unreadableWhy, "the query is built at run time")
		}
	}
	if len(unreadableWhy) == 0 {
		return nil
	}
	return &hit{action: actionCreate, argv: args, api: true, repoUnreadable: "a GraphQL call whose query cannot be read (" +
		dedupe(unreadableWhy) + ") may open or ready a pull request"}
}

func stripHost(endpoint string) string {
	return apiHostPrefix.ReplaceAllString(endpoint, "")
}

func cutAt(s, sep string) string {
	before, _, _ := strings.Cut(s, sep)
	return before
}

func unhex(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	}
	return 0, false
}

func unquote(s string) string {
	if !strings.Contains(s, "%") {
		return s
	}
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			hi, okHi := unhex(s[i+1])
			lo, okLo := unhex(s[i+2])
			if okHi && okLo {
				out = append(out, hi<<4|lo)
				i += 2
				continue
			}
		}
		out = append(out, s[i])
	}
	return strings.ToValidUTF8(string(out), "\uFFFD")
}
