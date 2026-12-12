package claudegitshim

import (
	"fmt"
	"strconv"
	"strings"
)

// flagSpec describes one flag of a gh command as pflag reads it: a value flag takes `--long value`,
// `--long=value`, `-sVALUE`, `-s value` and `-s=value`; a bool flag takes only `--long` or `--long=bool`.
type flagSpec struct {
	long  string
	short byte
	value bool
}

func valueFlag(long string, short byte) flagSpec {
	return flagSpec{long: long, short: short, value: true}
}
func boolFlag(long string, short byte) flagSpec { return flagSpec{long: long, short: short} }

type flagValue struct {
	name  string
	value string
}

// ghArgs is a gh command line read against the flags of its command.
type ghArgs struct {
	flags       []flagValue
	positionals []string
}

func (g *ghArgs) all(name string) []string {
	var out []string
	for _, f := range g.flags {
		if f.name == name {
			out = append(out, f.value)
		}
	}
	return out
}

func (g *ghArgs) last(name string) (string, bool) {
	values := g.all(name)
	if len(values) == 0 {
		return "", false
	}
	return values[len(values)-1], true
}

// boolean is the value of a bool flag; an unreadable one is an error.
func (g *ghArgs) boolean(name string) (value, set bool, err error) {
	text, ok := g.last(name)
	if !ok {
		return false, false, nil
	}
	parsed, parseErr := strconv.ParseBool(text)
	if parseErr != nil {
		return false, true, fmt.Errorf("--%s=%s is not a boolean", name, text)
	}
	return parsed, true, nil
}

// parseGhFlags reads args as pflag does for the command whose flags are specs. A flag that is not in specs
// is an error, since its arity is unknown, except -h, which cobra adds as the shorthand of --help to every
// command that does not take -h for something else.
func parseGhFlags(specs []flagSpec, args []string) (*ghArgs, error) {
	parsed := &ghArgs{}
	long := map[string]flagSpec{}
	short := map[byte]flagSpec{}
	for _, spec := range specs {
		long[spec.long] = spec
		if spec.short != 0 {
			short[spec.short] = spec
		}
	}
	index := 0
	for index < len(args) {
		arg := args[index]
		index++
		switch {
		case arg == "--":
			parsed.positionals = append(parsed.positionals, args[index:]...)
			return parsed, nil
		case strings.HasPrefix(arg, "--"):
			name, value, glued := strings.Cut(arg[2:], "=")
			spec, ok := long[name]
			if !ok {
				return nil, fmt.Errorf("gh flag --%s is not one this shim knows", name)
			}
			switch {
			case glued:
			case spec.value:
				if index >= len(args) {
					return nil, fmt.Errorf("gh flag --%s is missing its value", name)
				}
				value = args[index]
				index++
			default:
				value = "true"
			}
			parsed.flags = append(parsed.flags, flagValue{name: spec.long, value: value})
		case strings.HasPrefix(arg, "-") && len(arg) > 1:
			cluster := arg[1:]
			for cluster != "" {
				spec, ok := short[cluster[0]]
				if !ok && cluster[0] == 'h' {
					parsed.flags = append(parsed.flags, flagValue{name: "help", value: "true"})
					cluster = cluster[1:]
					continue
				}
				if !ok {
					return nil, fmt.Errorf("gh flag -%c is not one this shim knows", cluster[0])
				}
				rest := cluster[1:]
				var value string
				switch {
				case len(rest) > 1 && rest[0] == '=':
					value, cluster = rest[1:], ""
				case !spec.value:
					value, cluster = "true", rest
				case rest != "":
					value, cluster = rest, ""
				case index < len(args):
					value, cluster = args[index], ""
					index++
				default:
					return nil, fmt.Errorf("gh flag -%c is missing its value", spec.short)
				}
				parsed.flags = append(parsed.flags, flagValue{name: spec.long, value: value})
			}
		default:
			parsed.positionals = append(parsed.positionals, arg)
		}
	}
	return parsed, nil
}

// ghCommandWords finds the first n command words of a gh command line the way cobra does before it knows
// the flags of the command it is on: a flag without `=` that is not --help takes the next word as its
// value. It returns the words and the arguments left once they are removed.
func ghCommandWords(args []string, n int) (words, rest []string) {
	var kept []string
	index := 0
	for index < len(args) && len(words) < n {
		arg := args[index]
		index++
		switch {
		case arg == "--":
			return words, append(kept, args[index-1:]...)
		case strings.HasPrefix(arg, "--"):
			kept = append(kept, arg)
			if !strings.Contains(arg, "=") && arg != "--help" && index < len(args) {
				kept = append(kept, args[index])
				index++
			}
		case strings.HasPrefix(arg, "-") && len(arg) > 1:
			kept = append(kept, arg)
			if len(arg) == 2 && arg != "-h" && index < len(args) {
				kept = append(kept, args[index])
				index++
			}
		default:
			words = append(words, arg)
		}
	}
	return words, append(kept, args[index:]...)
}

var (
	ghHelpFlag = boolFlag("help", 0)
	ghRepoFlag = valueFlag("repo", 'R')

	ghPRCreateFlags = []flagSpec{ghHelpFlag, ghRepoFlag, valueFlag("assignee", 'a'), valueFlag("attach", 0), valueFlag("base", 'B'),
		valueFlag("body", 'b'), valueFlag("body-file", 'F'), boolFlag("draft", 'd'), boolFlag("dry-run", 0),
		boolFlag("editor", 'e'), boolFlag("fill", 'f'), boolFlag("fill-first", 0), boolFlag("fill-verbose", 0),
		valueFlag("head", 'H'), valueFlag("label", 'l'), valueFlag("milestone", 'm'), boolFlag("no-maintainer-edit", 0),
		valueFlag("project", 'p'), valueFlag("recover", 0), valueFlag("reviewer", 'r'), valueFlag("template", 'T'),
		valueFlag("title", 't'), boolFlag("web", 'w')}
	ghPRReadyFlags = []flagSpec{ghHelpFlag, ghRepoFlag, boolFlag("undo", 0)}
	ghPRMergeFlags = []flagSpec{ghHelpFlag, ghRepoFlag, boolFlag("admin", 0), valueFlag("author-email", 'A'), boolFlag("auto", 0),
		valueFlag("body", 'b'), valueFlag("body-file", 'F'), boolFlag("delete-branch", 'd'), boolFlag("disable-auto", 0),
		valueFlag("match-head-commit", 0), boolFlag("merge", 'm'), boolFlag("rebase", 'r'), boolFlag("squash", 's'),
		valueFlag("subject", 't')}
	ghPREditFlags = []flagSpec{ghHelpFlag, ghRepoFlag, valueFlag("add-assignee", 0), valueFlag("add-label", 0),
		valueFlag("add-project", 0), valueFlag("add-reviewer", 0), valueFlag("attach", 0), valueFlag("base", 'B'),
		valueFlag("body", 'b'), valueFlag("body-file", 'F'), valueFlag("milestone", 'm'), valueFlag("remove-assignee", 0),
		valueFlag("remove-label", 0), boolFlag("remove-milestone", 0), valueFlag("remove-project", 0),
		valueFlag("remove-reviewer", 0), valueFlag("title", 't')}

	ghSearchFlags = []flagSpec{ghHelpFlag, ghRepoFlag, valueFlag("app", 0), boolFlag("archived", 0), valueFlag("assignee", 0),
		valueFlag("author", 0), valueFlag("closed", 0), valueFlag("commenter", 0), valueFlag("comments", 0),
		valueFlag("created", 0), valueFlag("interactions", 0), valueFlag("involves", 0), valueFlag("jq", 'q'),
		valueFlag("json", 0), valueFlag("label", 0), valueFlag("language", 0), valueFlag("limit", 'L'),
		boolFlag("locked", 0), valueFlag("match", 0), valueFlag("mentions", 0), valueFlag("milestone", 0),
		boolFlag("no-assignee", 0), boolFlag("no-label", 0), boolFlag("no-milestone", 0), boolFlag("no-project", 0),
		valueFlag("order", 0), valueFlag("owner", 0), valueFlag("project", 0), valueFlag("reactions", 0),
		valueFlag("search-type", 0), valueFlag("sort", 0), valueFlag("state", 0), valueFlag("team-mentions", 0),
		valueFlag("template", 't'), valueFlag("updated", 0), valueFlag("visibility", 0), boolFlag("web", 'w'),
		boolFlag("include-prs", 0), valueFlag("base", 'B'), valueFlag("checks", 0), boolFlag("draft", 0),
		valueFlag("head", 'H'), boolFlag("merged", 0), valueFlag("merged-at", 0), valueFlag("review", 0),
		valueFlag("review-requested", 0), valueFlag("reviewed-by", 0)}

	ghAPIFlags = []flagSpec{ghHelpFlag, boolFlag("allow-escape-sequences", 0), valueFlag("cache", 0), valueFlag("field", 'F'),
		valueFlag("header", 'H'), valueFlag("hostname", 0), boolFlag("include", 'i'), valueFlag("input", 0),
		valueFlag("jq", 'q'), valueFlag("method", 'X'), boolFlag("paginate", 0), valueFlag("preview", 'p'),
		valueFlag("raw-field", 'f'), boolFlag("silent", 0), boolFlag("slurp", 0), valueFlag("template", 't'),
		boolFlag("verbose", 0)}

	ghAuthStatusFlags = []flagSpec{ghHelpFlag, boolFlag("active", 'a'), valueFlag("hostname", 'h'), valueFlag("jq", 0),
		valueFlag("json", 0), boolFlag("no-refresh", 0), boolFlag("show-token", 't'), valueFlag("template", 0)}
)
