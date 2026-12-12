package claudegitshim

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/nicodarge/go-tools/internal/reviewverdict"
)

const graphqlAdvice = "reads through GraphQL, whose quota every session shares; use the REST API instead: " +
	"`gh api repos/<owner>/<repo>/pulls/<n>`, `.../pulls/<n>/files`, `.../commits/<sha>/check-runs`, " +
	"`.../commits/<sha>/status`, `.../pulls?state=open`"

var (
	ghBuiltins = setOf("accessibility", "actions", "agent-task", "alias", "api", "attestation", "auth", "browse", "cache",
		"codespace", "completion", "config", "copilot", "discussion", "environment", "event", "exit-codes", "extension",
		"formatting", "gist", "gpg-key", "help", "issue", "label", "licenses", "mintty", "org", "pr", "preview", "project",
		"reference", "release", "repo", "ruleset", "run", "search", "secret", "skill", "ssh-key", "status", "telemetry",
		"variable", "version", "workflow")
	ghReadCommands = setOf("view", "list", "ls", "checks", "diff", "status")
	ghNamedPR      = setOf("create", "new", "ready", "merge", "edit", "view", "list", "ls", "checks", "diff", "status")
	// ghNamedCommands are the commands the rules judge, by group.
	ghNamedCommands = map[string]map[string]bool{"pr": ghNamedPR, "auth": setOf("token", "status"),
		"search": setOf("issues", "prs")}

	sweepQualifier     = regexp.MustCompile(`(?i)(?:^|[\s(])-?(?:user|org):`)
	archivedQualifier  = regexp.MustCompile(`(?i)(?:^|[\s(])archived:\s*false(?:$|[\s)])`)
	hexSHA             = regexp.MustCompile(`^[0-9a-fA-F]{7,64}$`)
	prCreateAPIPath    = regexp.MustCompile(`(?i)^(?:repos/[^/]+/[^/]+|repositories/[^/]+)/pulls$`)
	prMergeAPIPath     = regexp.MustCompile(`(?i)^(?:repos/[^/]+/[^/]+|repositories/[^/]+)/pulls/[^/]+/merge$`)
	prMutationPattern  = regexp.MustCompile(`(?i)\b(?:createPullRequest|markPullRequestReadyForReview|mergePullRequest|enablePullRequestAutoMerge)\b`)
	methodOverrideName = "x-http-method-override"
)

// decideGh applies the gh rules to args (without argv[0]) and returns the refusal, or "".
func (s *Shim) decideGh(args []string) string { return s.judgeGh(args, true) }

// judgeGh is decideGh; expandAlias is false for the expansion of an alias, which gh does not expand again.
func (s *Shim) judgeGh(args []string, expandAlias bool) string {
	words, rest := ghCommandWords(args, 1)
	if len(words) == 0 {
		return ""
	}
	top := words[0]
	switch top {
	case "api":
		return s.ghAPI(rest)
	case "pr", "auth", "search":
		words, rest = ghCommandWords(args, 2)
		if len(words) < 2 {
			return ""
		}
		return s.ghSubcommand(top, words[1], rest)
	}
	if ghBuiltins[top] || !expandAlias {
		return ""
	}
	expansion, reason := s.expandGhAlias(top, rest)
	if reason != "" || expansion == nil {
		return reason
	}
	return s.judgeGh(expansion, false)
}

func (s *Shim) ghSubcommand(top, sub string, rest []string) string {
	switch top + " " + sub {
	case "pr create", "pr new":
		return s.ghPRCreate(rest)
	case "pr ready":
		return s.ghPRReady(rest)
	case "pr merge":
		return s.ghPRMerge(rest)
	case "pr edit":
		return s.ghPREdit(rest)
	case "auth token":
		return "gh auth token prints a credential"
	case "auth status":
		return ghAuthStatus(rest)
	case "search issues", "search prs":
		return ghSearch(top+" "+sub, rest)
	}
	if top == "pr" && ghReadCommands[sub] && !s.Profile.Sandbox {
		for _, arg := range rest {
			if arg == "--help" || arg == "--help=true" || arg == "-h" {
				return ""
			}
		}
		return "gh pr " + sub + " " + graphqlAdvice
	}
	return ""
}

func ghAuthStatus(rest []string) string {
	parsed, err := parseGhFlags(ghAuthStatusFlags, rest)
	if err != nil {
		return "gh auth status: " + err.Error()
	}
	if helping, _, _ := parsed.boolean("help"); helping {
		return ""
	}
	show, _, err := parsed.boolean("show-token")
	switch {
	case err != nil:
		return "gh auth status: " + err.Error()
	case show:
		return "gh auth status --show-token prints a credential"
	}
	return ""
}

func ghSearch(what string, rest []string) string {
	parsed, err := parseGhFlags(ghSearchFlags, rest)
	if err != nil {
		return "gh " + what + ": " + err.Error()
	}
	if helping, _, _ := parsed.boolean("help"); helping {
		return ""
	}
	query := strings.Join(parsed.positionals, " ")
	if len(parsed.all("owner")) == 0 && !sweepQualifier.MatchString(query) {
		return ""
	}
	archived, set, err := parsed.boolean("archived")
	switch {
	case err != nil:
		return "gh " + what + ": " + err.Error()
	case set && !archived, archivedQualifier.MatchString(query):
		return ""
	}
	return "gh " + what + " sweeps an owner or organization without leaving archived repositories out; " +
		"add --archived=false (or archived:false to the query)"
}

// ghRepoFor is the repository a call names: -R/--repo, else GH_REPO.
func (s *Shim) ghRepoFor(parsed *ghArgs) string {
	if repo, ok := parsed.last("repo"); ok {
		return repo
	}
	return getenv(s.Env, "GH_REPO")
}

func (s *Shim) scanText(flag, text string) string {
	if what := attribution(text); what != "" {
		return fmt.Sprintf("%s carries %s; the pull request text carries no assistant attribution", flag, what)
	}
	return ""
}

func (s *Shim) scanFile(flag, path string) string {
	if path == "-" {
		return flag + " - reads standard input, which the shim cannot check; write the text to a file"
	}
	data, err := s.readFile(path)
	if err != nil {
		return fmt.Sprintf("%s %s cannot be read, so it cannot be checked for an assistant attribution", flag, path)
	}
	if len(data) > maxFileBytes {
		return fmt.Sprintf("%s %s is too large to check", flag, path)
	}
	return s.scanText(flag+" "+path, string(data))
}

// scanPullRequestText checks the title, subject, body and body file of a call for an attribution.
func (s *Shim) scanPullRequestText(parsed *ghArgs, textFlags ...string) string {
	for _, flag := range textFlags {
		for _, value := range parsed.all(flag) {
			if reason := s.scanText("--"+flag, value); reason != "" {
				return reason
			}
		}
	}
	for _, path := range parsed.all("body-file") {
		if reason := s.scanFile("--body-file", path); reason != "" {
			return reason
		}
	}
	return ""
}

func (s *Shim) ghPRCreate(rest []string) string {
	parsed, err := parseGhFlags(ghPRCreateFlags, rest)
	if err != nil {
		return "gh pr create: " + err.Error()
	}
	if helping, _, _ := parsed.boolean("help"); helping {
		return ""
	}
	if len(parsed.all("body")) > 0 {
		return "gh pr create --body/-b puts the body on the command line; write it to a file and use --body-file"
	}
	if reason := s.scanPullRequestText(parsed, "title"); reason != "" {
		return "gh pr create: " + reason
	}
	head, headSet := parsed.last("head")
	return s.checkReview(reviewverdict.Request{What: "gh pr create", Repo: s.ghRepoFor(parsed), Head: head, HeadSet: headSet}, "")
}

func (s *Shim) ghPRReady(rest []string) string {
	parsed, err := parseGhFlags(ghPRReadyFlags, rest)
	if err != nil {
		return "gh pr ready: " + err.Error()
	}
	if helping, _, _ := parsed.boolean("help"); helping {
		return ""
	}
	undo, _, err := parsed.boolean("undo")
	switch {
	case err != nil:
		return "gh pr ready: " + err.Error()
	case undo:
		return ""
	case len(parsed.positionals) > 1:
		return "gh pr ready names more than one pull request"
	}
	target := ""
	if len(parsed.positionals) == 1 {
		target = parsed.positionals[0]
	}
	return s.checkReview(reviewverdict.Request{What: "gh pr ready", Repo: s.ghRepoFor(parsed)}, target)
}

func (s *Shim) ghPREdit(rest []string) string {
	parsed, err := parseGhFlags(ghPREditFlags, rest)
	if err != nil {
		return "gh pr edit: " + err.Error()
	}
	if helping, _, _ := parsed.boolean("help"); helping {
		return ""
	}
	if len(parsed.all("body")) > 0 {
		return "gh pr edit --body/-b puts the body on the command line; write it to a file and use --body-file"
	}
	if reason := s.scanPullRequestText(parsed, "title"); reason != "" {
		return "gh pr edit: " + reason
	}
	return ""
}

func (s *Shim) ghPRMerge(rest []string) string {
	parsed, err := parseGhFlags(ghPRMergeFlags, rest)
	if err != nil {
		return "gh pr merge: " + err.Error()
	}
	if helping, _, _ := parsed.boolean("help"); helping {
		return ""
	}
	var values [4]bool
	for index, name := range []string{"disable-auto", "merge", "rebase", "squash"} {
		value, _, boolErr := parsed.boolean(name)
		if boolErr != nil {
			return "gh pr merge: " + boolErr.Error()
		}
		values[index] = value
	}
	disableAuto, merge, rebase, squash := values[0], values[1], values[2], values[3]
	if disableAuto {
		return ""
	}
	if merge || rebase {
		return "gh pr merge --merge/--rebase: pull requests are squash merged; use --squash"
	}
	if !squash {
		return "gh pr merge needs --squash"
	}
	if sha, ok := parsed.last("match-head-commit"); !ok || !hexSHA.MatchString(sha) {
		return "gh pr merge needs --match-head-commit <head sha>, the commit that was checked"
	}
	if reason := s.scanPullRequestText(parsed, "subject", "body"); reason != "" {
		return "gh pr merge: " + reason
	}
	return ""
}

var lingeringPlaceholder = regexp.MustCompile(`\$\d`)

// expandGhAlias is the command line a user alias of gh runs, expanded as gh does it: with a `$` in the
// expansion the arguments replace `$1`, `$2`... one by one, without one they are appended. The shim
// judges that command line as if it had been typed. It returns nil for a name that is no alias and for a
// shell alias, whose `gh` goes through the shim again, and a refusal for an alias it cannot read.
func (s *Shim) expandGhAlias(name string, caller []string) ([]string, string) {
	ghPath, err := s.realBinary("gh")
	if err != nil {
		return nil, err.Error()
	}
	out, code, err := s.run(ghLocalTimeout, s.Cwd, ghPath, "alias", "list")
	switch {
	case err != nil:
		return nil, "the gh aliases could not be read (" + err.Error() + "), so " + name + " cannot be told from an alias"
	case code != 0:
		return nil, "the gh aliases could not be read, so " + name + " cannot be told from an alias"
	}
	for _, line := range strings.Split(out, "\n") {
		alias, expansion, ok := strings.Cut(line, ":")
		if !ok || strings.TrimSpace(alias) != name {
			continue
		}
		expansion = strings.TrimSpace(expansion)
		if strings.HasPrefix(expansion, "!") {
			return nil, ""
		}
		var extra []string
		if strings.Contains(expansion, "$") {
			for index, arg := range caller {
				expansion = strings.ReplaceAll(expansion, fmt.Sprintf("$%d", index+1), arg)
			}
			if lingeringPlaceholder.MatchString(expansion) {
				return nil, "the gh alias " + name + " has a placeholder that its arguments do not fill, so it cannot be read; run the command itself"
			}
		} else {
			extra = caller
		}
		words, splitErr := splitCmdline(expansion)
		if splitErr != nil || len(words) == 0 {
			return nil, "the gh alias " + name + " cannot be read; run the command itself"
		}
		return append(words, extra...), ""
	}
	return nil, ""
}
