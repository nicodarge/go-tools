package claudegitshim

import (
	"errors"
	"io/fs"
	"slices"
	"strings"
	"testing"
)

const (
	robotBody   = "Fixes the thing.\n\n\U0001F916 made by a machine\n"
	createdBody = "Fixes the thing.\n\nGenerated with [Claude Code](https://claude.com/claude-code)\n"
	trailerBody = "Fixes the thing.\n\nCo-Authored-By: Claude Sonnet <noreply@anthropic.com>\n"
	mailBody    = "Signed by noreply@anthropic.com\n"
	cleanBody   = "Fixes the thing.\n\n## Test plan\n\n- [x] checked\n"
)

// splitArgs splits a command line at spaces; a tilde stands for a space inside a word.
func splitArgs(line string) []string {
	out := strings.Fields(line)
	for index := range out {
		out[index] = strings.ReplaceAll(out[index], "~", " ")
	}
	return out
}

func ghShim(files map[string]string, aliases string) (*Shim, *scriptedRun) {
	run := &scriptedRun{answers: map[string]string{"alias list": aliases}}
	return &Shim{
		Env:       []string{"PATH=/nonexistent"},
		Cwd:       "/work",
		RealPaths: map[string]string{"git": "/fake/git", "gh": "/fake/gh"},
		Run:       run.run,
		ReadFile: func(path string) ([]byte, error) {
			if text, ok := files[path]; ok {
				return []byte(text), nil
			}
			return nil, fs.ErrNotExist
		},
	}, run
}

func TestDecideGh(t *testing.T) {
	files := map[string]string{
		"robot.md":   robotBody,
		"created.md": createdBody,
		"trailer.md": trailerBody,
		"mail.md":    mailBody,
		"clean.md":   cleanBody,
		"big.md":     strings.Repeat("x", maxFileBytes+1),
		"mutation.graphql": "mutation { createPullRequest(input: {repositoryId: \"x\", baseRefName: \"a\", headRefName: \"b\", title: \"t\"}) " +
			"{ pullRequest { url } } }",
		"merge.json":       `{"query": "mutation { mergePullRequest(input: {pullRequestId: \"x\"}) { clientMutationId } }"}`,
		"escaped.json":     `{"query": "mutation { createPullRequest(input: {}) { clientMutationId } }"}`,
		"read.json":        `{"query": "query { viewer { login } }"}`,
		"squash.json":      `{"merge_method": "squash", "sha": "abc1234"}`,
		"skiprules.json":   `{"merge_method": "squash", "sha": "abc1234", "bypass_rules": true}`,
		"mergecommit.json": `{"merge_method": "merge", "sha": "abc1234"}`,
		"directmerge.json": `{"merge_method": "squash", "sha": "abc1234", "merge_action": "direct_merge"}`,
		"enqueue.json":     `{"query": "mutation { enqueuePullRequest(input: {pullRequestId: \"x\"}) { clientMutationId } }"}`,
		"read.txt":         "not json",
	}
	tests := []struct {
		name    string
		args    string
		refused string // a substring of the refusal; "" lets the call through
	}{
		// the REST equivalents
		{"pr view", "pr view 1", "GraphQL"},
		{"pr view with json", "pr view 1 --json number", "GraphQL"},
		{"pr list", "pr list --state open", "GraphQL"},
		{"pr ls", "pr ls", "GraphQL"},
		{"pr checks", "pr checks 3", "GraphQL"},
		{"pr diff", "pr diff 3", "GraphQL"},
		{"pr status", "pr status", "GraphQL"},
		{"-R before the command words", "-R o/r pr view 1", "GraphQL"},
		{"-R between the command words", "pr -R o/r view 1", "GraphQL"},
		{"help of a refused command", "pr view --help", ""},
		{"pr checkout is not named", "pr checkout 3", ""},
		{"pr comment is not named", "pr comment 3 --body hi", ""},
		{"pr alone", "pr", ""},
		{"repo view is not named", "repo view o/r", ""},
		{"help command", "help pr view", ""},
		{"no arguments", "", ""},
		{"--version", "--version", ""},

		// credentials
		{"auth token", "auth token", "credential"},
		{"auth token with a host", "auth token --hostname github.com", "credential"},
		{"auth token with a user", "auth token -u me", "credential"},
		{"auth status", "auth status", ""},
		{"auth status -t", "auth status -t", "credential"},
		{"auth status --show-token", "auth status --show-token", "credential"},
		{"auth status clustered", "auth status -at", "credential"},
		{"auth status --show-token=true", "auth status --show-token=true", "credential"},
		{"auth status --show-token=false", "auth status --show-token=false", ""},
		{"auth status -h is the host", "auth status -h github.com", ""},
		{"auth login is not named", "auth login --with-token", ""},
		{"auth status with an unknown flag", "auth status --frobnicate", "not one this shim knows"},

		// search
		{"search prs by owner", "search prs --owner nicodarge foo", "archived"},
		{"search issues by owner, glued", "search issues --owner=nicodarge", "archived"},
		{"search issues by owner, left out archived", "search issues --owner=nicodarge --archived=false", ""},
		{"search issues archived=0", "search issues --owner x --archived=0", ""},
		{"search issues, archived is true", "search issues --owner x --archived", "archived"},
		{"search issues, archived=true", "search issues --owner x --archived=true", "archived"},
		{"search by a user qualifier", "search issues user:nicodarge is:open", "archived"},
		{"search by an org qualifier", "search prs org:acme is:open", "archived"},
		{"search by a negated user qualifier", "search prs -- -user:acme foo", "archived"},
		{"search with archived:false", "search issues user:nicodarge archived:false", ""},
		{"search with archived: false", "search issues org:acme archived:false is:open", ""},
		{"search with archived:true in the query", "search issues org:acme archived:true", "archived"},
		{"search of one repository", "search issues -R o/r foo", ""},
		{"search with no owner", "search issues foo bar", ""},
		{"search repos is not named", "search repos --owner x", ""},
		{"search with an unknown flag", "search issues --frobnicate x --owner a", "not one this shim knows"},
		{"search with a bad archived value", "search issues --owner a --archived=maybe", "not a boolean"},

		// gh api
		{"api read", "api repos/o/r/pulls/1", ""},
		{"api list pulls", "api repos/o/r/pulls", ""},
		{"api POST by -f", "api repos/o/r/pulls -f title=x -f head=b -f base=main", "could not be checked"},
		{"api POST by -X", "api -X POST repos/o/r/pulls", "could not be checked"},
		{"api POST by --method=", "api --method=POST /repos/o/r/pulls/", "could not be checked"},
		{"api POST glued", "api -XPOST repos/o/r/pulls", "could not be checked"},
		{"api POST by --input", "api repos/o/r/pulls --input body.json", "could not be checked"},
		{"api POST lower case", "api -X post repos/o/r/pulls", "could not be checked"},
		{"api POST with a host", "api https://api.github.com/repos/o/r/pulls -X POST", "could not be checked"},
		{"api POST with a placeholder", "api repos/{owner}/{repo}/pulls -f head=b", "could not be checked"},
		{"api POST with dot segments", "api repos/o/r/x/../pulls -f head=b", "could not be checked"},
		{"api POST with an escaped slash", "api repos/o/r/pulls%2F -f head=b", "could not be checked"},
		{"api POST with a query", "api repos/o/r/pulls?x=1 -f head=b", "could not be checked"},
		{"api POST by repository id", "api repositories/123/pulls -f head=b", "cannot be read from repositories/123/pulls"},
		{"api explicit GET with fields", "api -X GET repos/o/r/pulls -f state=open", ""},
		{"api POST to issues", "api repos/o/r/issues -f title=x", ""},
		{"api PUT merge", "api -X PUT repos/o/r/pulls/5/merge", "merges a pull request"},
		{"api PUT merge by fields, without the sha", "api repos/o/r/pulls/5/merge -X PUT -f merge_method=squash", "merges a pull request"},
		{"api PUT merge squash with the sha", "api repos/o/r/pulls/5/merge -X PUT -f merge_method=squash -f sha=abc1234", ""},
		{"api PUT merge squash with a typed sha", "api repos/o/r/pulls/5/merge -X PUT -f merge_method=squash -F sha=abc1234", ""},
		{"api PUT merge squash with the sha, method implied", "api repos/o/r/pulls/5/merge -f merge_method=squash -f sha=0123456789abcdef0123456789abcdef01234567 -X PUT", ""},
		{"api PUT merge with a merge commit", "api repos/o/r/pulls/5/merge -X PUT -f merge_method=merge -f sha=abc1234", "merges a pull request"},
		{"api PUT merge with the rebase method", "api repos/o/r/pulls/5/merge -X PUT -f merge_method=rebase -f sha=abc1234", "merges a pull request"},
		{"api PUT merge with no method", "api repos/o/r/pulls/5/merge -X PUT -f sha=abc1234", "merges a pull request"},
		{"api PUT merge with a sha that is not hexadecimal", "api repos/o/r/pulls/5/merge -X PUT -f merge_method=squash -f sha=HEAD", "merges a pull request"},
		{"api PUT merge with an attribution", "api repos/o/r/pulls/5/merge -X PUT -f merge_method=squash -f sha=abc1234 -f commit_message=Co-Authored-By:Claude", "Co-Authored-By"},
		{"api PUT merge with a clean message", "api repos/o/r/pulls/5/merge -X PUT -f merge_method=squash -f sha=abc1234 -f commit_title=fixes", ""},
		{"api PUT merge from a file", "api repos/o/r/pulls/5/merge -X PUT --input squash.json", ""},
		{"api PUT merge from a file that merges", "api repos/o/r/pulls/5/merge -X PUT --input mergecommit.json", "merges a pull request"},
		{"api PUT merge from a file that is missing", "api repos/o/r/pulls/5/merge -X PUT --input missing.json", "cannot be read"},
		{"api PUT merge from stdin", "api repos/o/r/pulls/5/merge -X PUT --input -", "standard input"},
		{"api PUT merge from a file that is not JSON", "api repos/o/r/pulls/5/merge -X PUT --input read.txt", "not a JSON object"},
		{"api PUT merge by a typed file field", "api repos/o/r/pulls/5/merge -X PUT -f merge_method=squash -F sha=@missing.txt", "cannot be read"},
		{"api PUT merge-async", "api -X PUT repos/o/r/pulls/5/merge-async", "merges a pull request"},
		{"api PUT merge-async with a merge commit", "api repos/o/r/pulls/5/merge-async -X PUT -f merge_method=merge -f sha=abc1234", "merges a pull request"},
		{"api PUT merge-async without the sha", "api repos/o/r/pulls/5/merge-async -X PUT -f merge_method=squash", "merges a pull request"},
		{"api PUT merge-async squash with the sha", "api repos/o/r/pulls/5/merge-async -X PUT -f merge_method=squash -f sha=abc1234", ""},
		{"api PUT merge-async with an attribution", "api repos/o/r/pulls/5/merge-async -X PUT -f merge_method=squash -f sha=abc1234 -f commit_message=Co-Authored-By:Claude", "Co-Authored-By"},
		{"api PUT merge-async from a file", "api repos/o/r/pulls/5/merge-async -X PUT --input squash.json", ""},
		{"api PUT merge-async with bypass_rules", "api repos/o/r/pulls/5/merge-async -X PUT -f merge_method=squash -f sha=abc1234 -F bypass_rules=true", "bypass_rules"},
		{"api PUT merge-async with bypass_rules=false", "api repos/o/r/pulls/5/merge-async -X PUT -f merge_method=squash -f sha=abc1234 -F bypass_rules=false", "bypass_rules"},
		{"api PUT merge with bypass_rules", "api repos/o/r/pulls/5/merge -X PUT -f merge_method=squash -f sha=abc1234 -F bypass_rules=true", "bypass_rules"},
		{"api PUT merge with an array bypass_rules", "api repos/o/r/pulls/5/merge -X PUT -f merge_method=squash -f sha=abc1234 -f bypass_rules[]=x", "bypass_rules"},
		{"api PUT merge with bypass_rules from a file", "api repos/o/r/pulls/5/merge -X PUT --input skiprules.json", "bypass_rules"},
		{"api PUT merge-async with merge_action=direct_merge", "api repos/o/r/pulls/5/merge-async -X PUT -f merge_method=squash -f sha=abc1234 -f merge_action=direct_merge", "merge_action"},
		{"api PUT merge-async with merge_action of another value", "api repos/o/r/pulls/5/merge-async -X PUT -f merge_method=squash -f sha=abc1234 -f merge_action=merge_queue", "merge_action"},
		{"api PUT merge-async with a typed merge_action", "api repos/o/r/pulls/5/merge-async -X PUT -f merge_method=squash -f sha=abc1234 -F merge_action=direct_merge", "merge_action"},
		{"api PUT merge-async with merge_action in the query string", "api repos/o/r/pulls/5/merge-async?merge_action=direct_merge -X PUT -f merge_method=squash -f sha=abc1234", "merge_action"},
		{"api PUT merge-async with merge_action in a file", "api repos/o/r/pulls/5/merge-async -X PUT --input directmerge.json", "merge_action"},
		{"api PUT merge with merge_action", "api repos/o/r/pulls/5/merge -X PUT -f merge_method=squash -f sha=abc1234 -f merge_action=direct_merge", "merge_action"},
		{"api PUT merge with bypass_rules in the query string", "api repos/o/r/pulls/5/merge?bypass_rules=true -X PUT -f merge_method=squash -f sha=abc1234", "bypass_rules"},
		{"api PUT merge-async with bypass_rules in the query string", "api repos/o/r/pulls/5/merge-async?bypass_rules=false -X PUT -f merge_method=squash -f sha=abc1234", "bypass_rules"},
		{"api PUT merge with an array bypass_rules in the query string", "api repos/o/r/pulls/5/merge?bypass_rules[]=x -X PUT -f merge_method=squash -f sha=abc1234", "bypass_rules"},
		{"api PUT merge with an escaped bypass_rules in the query string", "api repos/o/r/pulls/5/merge?bypass%5Frules=true -X PUT -f merge_method=squash -f sha=abc1234", "bypass_rules"},
		{"api PUT merge with a later bypass_rules in the query string", "api repos/o/r/pulls/5/merge?x=1&bypass_rules=true -X PUT -f merge_method=squash -f sha=abc1234", "bypass_rules"},
		{"api PUT merge with merge_method in the query string", "api repos/o/r/pulls/5/merge?merge_method=squash -X PUT -f sha=abc1234", "merge_method in the query string"},
		{"api PUT merge with merge_method=merge in the query string", "api repos/o/r/pulls/5/merge?merge_method=merge -X PUT -f merge_method=squash -f sha=abc1234", "merge_method in the query string"},
		{"api PUT merge with an escaped merge_method in the query string", "api repos/o/r/pulls/5/merge?merge%5Fmethod=merge -X PUT -f merge_method=squash -f sha=abc1234", "merge_method in the query string"},
		{"api PUT merge with sha in the query string", "api repos/o/r/pulls/5/merge?sha=abc1234 -X PUT -f merge_method=squash", "sha in the query string"},
		{"api PUT merge-async with sha in the query string", "api repos/o/r/pulls/5/merge-async?sha=abc1234 -X PUT -f merge_method=squash -f sha=abc1234", "sha in the query string"},
		{"api PUT merge with a SHA in capitals in the query string", "api repos/o/r/pulls/5/merge?SHA=abc1234 -X PUT -f merge_method=squash -f sha=abc1234", "SHA in the query string"},
		{"api PUT merge with commit_message in the query string", "api repos/o/r/pulls/5/merge?commit_message=Co-Authored-By:Claude -X PUT -f merge_method=squash -f sha=abc1234", "commit_message in the query string"},
		{"api PUT merge with commit_title in the query string", "api repos/o/r/pulls/5/merge?commit_title=x -X PUT -f merge_method=squash -f sha=abc1234", "commit_title in the query string"},
		{"api PUT merge with a query string that cannot be decoded", "api repos/o/r/pulls/5/merge?%zz=1 -X PUT -f merge_method=squash -f sha=abc1234", "cannot be read"},
		{"api PUT merge with a bracketed merge_method in the query string", "api repos/o/r/pulls/5/merge?[merge_method]=merge -X PUT -f merge_method=squash -f sha=abc1234", "[merge_method] in the query string"},
		{"api PUT merge with a merge_method behind a closing bracket in the query string", "api repos/o/r/pulls/5/merge?]merge_method=x -X PUT -f merge_method=squash -f sha=abc1234", "]merge_method in the query string"},
		{"api PUT merge with a bracketed bypass_rules in the query string", "api repos/o/r/pulls/5/merge?[bypass_rules]=x -X PUT -f merge_method=squash -f sha=abc1234", "bypass_rules"},
		{"api PUT merge-async with a bracketed merge_action in the query string", "api repos/o/r/pulls/5/merge-async?[merge_action]=direct_merge -X PUT -f merge_method=squash -f sha=abc1234", "merge_action"},
		{"api PUT merge with a trailing question mark", "api repos/o/r/pulls/5/merge? -X PUT -f merge_method=squash -f sha=abc1234", ""},
		{"api PUT merge with another query parameter", "api repos/o/r/pulls/5/merge?x=1 -X PUT -f merge_method=squash -f sha=abc1234", "has a query string"},
		{"api PUT merge with an array merge_method in the query string", "api repos/o/r/pulls/5/merge?merge_method[]=merge -X PUT -f merge_method=squash -f sha=abc1234", "merge_method[] in the query string"},
		{"api PUT merge with an indexed sha in the query string", "api repos/o/r/pulls/5/merge?sha[x]=abc1234 -X PUT -f merge_method=squash -f sha=abc1234", "sha[x] in the query string"},
		{"api PUT merge with merge_method after a semicolon in the query string", "api repos/o/r/pulls/5/merge?x=1;merge_method=merge -X PUT -f merge_method=squash -f sha=abc1234", "merge_method in the query string"},
		{"api PUT merge with bypass_rules after a semicolon in the query string", "api repos/o/r/pulls/5/merge?x=1;bypass_rules=true -X PUT -f merge_method=squash -f sha=abc1234", "bypass_rules"},
		{"api PUT merge with two other query parameters joined by a semicolon", "api repos/o/r/pulls/5/merge?x=1;y=2 -X PUT -f merge_method=squash -f sha=abc1234", "has a query string"},
		{"api PUT merge with query parameters that only start like rule keys", "api repos/o/r/pulls/5/merge?sha1=1&merge_methods=1 -X PUT -f merge_method=squash -f sha=abc1234", "has a query string"},
		{"api PUT merge-async with another query parameter", "api repos/o/r/pulls/5/merge-async?x=1 -X PUT -f merge_method=squash -f sha=abc1234", "has a query string"},
		{"api PUT merge from a file with merge_method in a field", "api repos/o/r/pulls/5/merge -X PUT --input mergecommit.json -f merge_method=squash", "next to --input"},
		{"api PUT merge from a file with a sha field", "api repos/o/r/pulls/5/merge -X PUT --input squash.json -f sha=abc1234", "next to --input"},
		{"api PUT merge from a file with a typed merge_method field", "api repos/o/r/pulls/5/merge-async -X PUT --input mergecommit.json -F merge_method=squash", "next to --input"},
		{"api PUT merge from a file with a commit_message field", "api repos/o/r/pulls/5/merge -X PUT --input squash.json -f commit_message=x", "next to --input"},
		{"api PUT merge from a file with a bypass_rules field", "api repos/o/r/pulls/5/merge -X PUT --input squash.json -F bypass_rules=true", "bypass_rules"},
		{"api PUT merge from a file with a bracketed merge_method field", "api repos/o/r/pulls/5/merge -X PUT --input squash.json -f [merge_method]=merge", "next to --input"},
		{"api PUT merge from a file with a doubly bracketed sha field", "api repos/o/r/pulls/5/merge -X PUT --input squash.json -f [sha][x]=abc1234", "next to --input"},
		{"api PUT merge from a file with another field", "api repos/o/r/pulls/5/merge -X PUT --input squash.json -f x=1", ""},
		{"api PUT merge from a file with an indexed sha field", "api repos/o/r/pulls/5/merge -X PUT --input squash.json -f sha[x]=abc1234", "next to --input"},
		{"api PUT merge from a file with an array merge_method field", "api repos/o/r/pulls/5/merge -X PUT --input squash.json -f merge_method[]=merge", "next to --input"},
		{"api PUT merge from a file with an indexed field of another name", "api repos/o/r/pulls/5/merge -X PUT --input squash.json -f x[y]=1", ""},
		{"api GET merge-async", "api repos/o/r/pulls/5/merge-async", ""},
		{"api GET merge status", "api repos/o/r/pulls/5/merge", ""},
		{"api method override header", "api -X POST -H X-HTTP-Method-Override:PUT repos/o/r/pulls/5/merge", "changes the method"},
		{"api -h is help", "api -h x repos/o/r", ""},
		{"api with an unknown flag", "api --frobnicate repos/o/r", "not one this shim knows"},
		{"api help", "api --help", ""},
		{"api create mutation", "api graphql -f query=mutation{createPullRequest(input:{}){x}}", "createPullRequest"},
		{"api ready mutation", "api graphql -f query=mutation{markPullRequestReadyForReview(input:{}){x}}", "markPullRequestReadyForReview"},
		{"api merge mutation", "api graphql -f query=mutation{mergePullRequest(input:{}){x}}", "mergePullRequest"},
		{"api auto-merge mutation", "api graphql -f query=mutation{enablePullRequestAutoMerge(input:{}){x}}", "enablePullRequestAutoMerge"},
		{"api enqueue mutation", "api graphql -f query=mutation{enqueuePullRequest(input:{}){x}}", "enqueuePullRequest"},
		{"api enqueue mutation, any case", "api graphql -f query=mutation{ENQUEUEPULLREQUEST(input:{}){x}}", "ENQUEUEPULLREQUEST"},
		{"api enqueue mutation from a file", "api graphql --input enqueue.json", "enqueuePullRequest"},
		{"api a merge queue read", "api graphql -f query={repository(owner:o,name:r){mergeQueue{id}}}", ""},
		{"api mutation, any case", "api graphql -f query=mutation{CREATEPULLREQUEST(input:{}){x}}", "CREATEPULLREQUEST"},
		{"api mutation from a typed field file", "api graphql -F query=@mutation.graphql", "createPullRequest"},
		{"api mutation from stdin", "api graphql -F query=@-", "standard input"},
		{"api mutation from a missing file", "api graphql -F query=@missing.graphql", "cannot be read"},
		{"api a raw field is not a file", "api graphql -f query=@mutation.graphql", ""},
		{"api input from stdin", "api graphql --input -", "standard input"},
		{"api input from a missing file", "api graphql --input missing.json", "cannot be read"},
		{"api input with a merge", "api graphql --input merge.json", "mergePullRequest"},
		{"api input with an escaped name", "api graphql --input escaped.json", "createPullRequest"},
		{"api input that reads", "api graphql --input read.json", ""},
		{"api a read query", "api graphql -f query={viewer{login}}", ""},
		{"api a read query with variables", "api graphql -f query=query($o:String!){repository(owner:$o){id}} -F o=nicodarge", ""},
		{"api explicit GET graphql", "api graphql -X GET -f query=mutation{createPullRequest(input:{}){x}}", ""},
		{"api graphql path with a slash", "api /graphql -f query=mutation{createPullRequest(input:{}){x}}", "createPullRequest"},
		{"api graphql in upper case", "api GraphQL -f query=mutation{createPullRequest(input:{}){x}}", "createPullRequest"},
		{"api search of an owner", "api search/issues?q=user%3Anicodarge+is%3Aopen", "archived"},
		{"api search of an owner, archived out", "api search/issues?q=user%3Anicodarge+archived%3Afalse", ""},
		{"api search of an owner after a semicolon", "api search/issues?x=1;q=user%3Anicodarge+is%3Aopen", "archived"},
		{"api search of an owner with archived out cut by a trailing semicolon", "api search/issues?q=user%3Anicodarge+archived%3Afalse;", "archived"},
		{"api search of an owner with archived out cut by a semicolon", "api search/issues?q=user%3Anicodarge+archived%3Afalse;is%3Aopen", "archived"},
		{"api search of an owner after a semicolon, archived out", "api search/issues?x=1;q=user%3Anicodarge+archived%3Afalse", ""},
		{"api search by a field", "api -X GET search/issues -f q=org:acme", "archived"},
		{"api search by a field, archived out", "api -X GET search/issues -f q=org:acme~archived:false", ""},
		{"api search of a repository", "api -X GET search/issues -f q=repo:a/b~is:open", ""},
		{"api search in a file", "api -X GET search/issues -F q=@missing.txt", "cannot be read"},
		{"api search with no q", "api search/issues", ""},
		{"api search of code", "api search/code?q=user%3Aacme", ""},

		// gh pr merge
		{"merge squash with the sha", "pr merge 5 --squash --match-head-commit abc1234", ""},
		{"merge -s with a glued sha", "pr merge -s --match-head-commit=0123456789abcdef0123456789abcdef01234567 7", ""},
		{"merge with --admin", "pr merge 5 --admin --squash --match-head-commit abc1234", ""},
		{"merge with --auto", "pr merge 5 --auto --squash --match-head-commit abc1234 --delete-branch", ""},
		{"merge --disable-auto", "pr merge 5 --disable-auto", ""},
		{"merge help", "pr merge --help", ""},
		{"merge without --squash", "pr merge 5 --match-head-commit abc1234", "--squash"},
		{"merge --merge", "pr merge 5 --merge --match-head-commit abc1234", "squash merged"},
		{"merge -m", "pr merge 5 -m --squash --match-head-commit abc1234", "squash merged"},
		{"merge --rebase", "pr merge 5 --rebase --match-head-commit abc1234", "squash merged"},
		{"merge -r", "pr merge 5 -r --match-head-commit abc1234", "squash merged"},
		{"merge --squash=false", "pr merge 5 --squash=false --match-head-commit abc1234", "--squash"},
		{"merge without the sha", "pr merge 5 --squash", "--match-head-commit"},
		{"merge with an empty sha", "pr merge 5 --squash --match-head-commit=", "--match-head-commit"},
		{"merge with a sha that is not hexadecimal", "pr merge 5 --squash --match-head-commit HEAD", "--match-head-commit"},
		{"merge with a short sha", "pr merge 5 --squash --match-head-commit abc12", "--match-head-commit"},
		{"merge with an unknown flag", "pr merge 5 --squash --frobnicate", "not one this shim knows"},
		{"merge body with an attribution", "pr merge 5 --squash --match-head-commit abc1234 --body-file robot.md", "robot emoji"},
		{"merge body from a file that is clean", "pr merge 5 --squash --match-head-commit abc1234 -F clean.md", ""},
		{"merge body from stdin", "pr merge 5 --squash --match-head-commit abc1234 --body-file -", "standard input"},
		{"merge body text with an attribution", "pr merge 5 --squash --match-head-commit abc1234 --body Co-Authored-By:Claude", "Co-Authored-By"},
		{"merge body text that is clean", "pr merge 5 --squash --match-head-commit abc1234 --body fixes", ""},
		{"merge subject with an attribution", "pr merge 5 --squash --match-head-commit abc1234 -t Generated~with~Claude", "assistant attribution"},

		// the text of a pull request
		{"create with --body", "pr create --title t --body x", "--body"},
		{"create with -b", "pr create -b x", "--body"},
		{"create with -bx", "pr create -bx", "--body"},
		{"create with --body=", "pr create --body=x", "--body"},
		{"new with --body", "pr new --body x", "--body"},
		{"create with the robot line", "pr create --body-file robot.md", "robot emoji"},
		{"create with the footer", "pr create -F created.md", "Generated with"},
		{"create with the trailer", "pr create --body-file=trailer.md", "Co-Authored-By"},
		{"create with the address", "pr create --body-file mail.md", "noreply@anthropic.com"},
		{"create with a body file on stdin", "pr create --body-file -", "standard input"},
		{"create with a body file that is missing", "pr create --body-file missing.md", "cannot be read"},
		{"create with a body file that is too large", "pr create --body-file big.md", "too large"},
		{"create with an attribution in the title", "pr create --title Generated~with~[Claude~Code] -F clean.md", "--title"},
		{"edit with --body", "pr edit 1 --body x", "--body"},
		{"edit with -b", "pr edit 1 -b x", "--body"},
		{"edit with the robot line", "pr edit 1 --body-file robot.md", "robot emoji"},
		{"edit with a title", "pr edit 1 -t Co-Authored-By:Claude", "--title"},
		{"edit with a clean body file", "pr edit 1 --body-file clean.md", ""},
		{"edit labels", "pr edit 1 --add-label x", ""},
		{"edit with an unknown flag", "pr edit 1 --frobnicate", "not one this shim knows"},
		{"create help", "pr create --help", ""},
		{"create -h", "pr create -h", ""},
		{"create -h with a body prints help", "pr create -h --body x", ""},
		{"merge -h", "pr merge -h", ""},
		{"merge -dh", "pr merge -dh", ""},
		{"edit -h", "pr edit -h", ""},
		{"ready -h", "pr ready -h", ""},
		{"pr view -h", "pr view -h", ""},
		{"search issues -h", "search issues -h --owner x", ""},
		{"api -h before the endpoint", "api -h", ""},
		{"-h before the command words", "-h pr create", ""},
		{"auth status -h is the host", "auth status -h github.com --show-token", "credential"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := ghShim(files, "")
			got := s.decideGh(splitArgs(tc.args))
			if tc.refused == "" {
				if got != "" {
					t.Fatalf("refused: %s", got)
				}
				return
			}
			if !strings.Contains(got, tc.refused) {
				t.Fatalf("got %q, want a refusal containing %q", got, tc.refused)
			}
		})
	}
}

func TestDecideGhAliases(t *testing.T) {
	aliases := "co: pr checkout\nprc:\tpr create\nsh: !echo hi\nw: pr view $1\nv: api repos/x/y\nmerge-it: pr merge\n" +
		"var: $1 view\nsearcher: search issues --owner x\nstatus-me: pr status\nauthtok: auth token\n" +
		"lead: -R nicodarge/x pr merge\nleadlong: --repo=nicodarge/x pr merge $1\nleadapi: -R x api -X PUT repos/o/r/pulls/5/merge\n" +
		"leadview: -R x pr view 1\nmergeapi: api -X PUT repos/o/r/pulls/5/merge\nleadok: -R x pr merge 5 --squash --match-head-commit abc1234\nchain: prc\n" +
		"two: pr view $1 --json $2\nmerge-sq: pr merge --squash --match-head-commit $1\nquoted: api -f 'q=a b' repos/x/y\n" +
		"open: pr create --title 'x\n"
	tests := []struct {
		name    string
		args    string
		refused string
	}{
		{"a harmless alias", "co 5", ""},
		{"an alias of pr create is judged", "prc --title x", "could not be checked"},
		{"a shell alias", "sh", ""},
		{"an alias of pr view with a placeholder", "w 1", "GraphQL"},
		{"an alias of api", "v", ""},
		{"an alias of pr merge", "merge-it 5", "needs --squash"},
		{"an alias that starts with a placeholder", "var", "placeholder"},
		{"an alias that starts with a placeholder it is given", "var pr", "GraphQL"},
		{"an alias of a search", "searcher", "archived"},
		{"an alias of pr status", "status-me", "GraphQL"},
		{"an alias of auth token", "authtok", "credential"},
		{"an expansion that starts with -R", "lead 5", "needs --squash"},
		{"an expansion that starts with --repo=", "leadlong 5", "needs --squash"},
		{"an expansion that starts with -R and runs api", "leadapi", "not one this shim knows"},
		{"an expansion that runs the merge API", "mergeapi", "merges a pull request"},
		{"an expansion that starts with -R and reads", "leadview", "GraphQL"},
		{"an expansion that starts with -R and is allowed", "leadok", ""},
		{"an alias with the flags in its arguments", "merge-it 5 --merge", "squash merged"},
		{"an alias with the flags of its expansion", "merge-sq abc1234 5", ""},
		{"an alias that cannot be filled", "two 1", "placeholder"},
		{"an alias that is filled", "two 1 number", "GraphQL"},
		{"an alias of an alias is not expanded again", "chain", ""},
		{"an alias with a quoted word", "quoted", ""},
		{"an alias with an unclosed quote", "open", "cannot be read"},
		{"a name that is no alias", "frobnicate", ""},
		{"a built-in command", "repo view", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s, run := ghShim(nil, aliases)
			got := s.decideGh(splitArgs(tc.args))
			if (tc.refused == "") != (got == "") || !strings.Contains(got, tc.refused) {
				t.Fatalf("got %q, want a refusal containing %q", got, tc.refused)
			}
			if strings.HasPrefix(tc.args, "repo") && len(run.calls) != 0 {
				t.Errorf("a built-in command read the aliases: %v", run.calls)
			}
		})
	}
}

func TestDecideGhRefusesWhenTheAliasesCannotBeRead(t *testing.T) {
	s := &Shim{Env: []string{"PATH=/nonexistent"}, RealPaths: map[string]string{"gh": "/fake/gh"},
		Run: func(string, []string, string, ...string) (string, int, error) { return "", 0, errors.New("boom") }}
	if got := s.decideGh([]string{"frobnicate"}); !strings.Contains(got, "aliases could not be read") {
		t.Fatalf("got %q", got)
	}
	s.Run = func(string, []string, string, ...string) (string, int, error) { return "", 1, nil }
	if got := s.decideGh([]string{"frobnicate"}); !strings.Contains(got, "aliases could not be read") {
		t.Fatalf("got %q", got)
	}
}

func TestGhCommandWords(t *testing.T) {
	tests := []struct {
		name      string
		args      string
		n         int
		wantWords string
		wantRest  string
	}{
		{"plain", "pr create --title x", 2, "pr create", "--title x"},
		{"flag before", "-R o/r pr view 1", 2, "pr view", "-R o/r 1"},
		{"flag between", "pr -R o/r view 1", 2, "pr view", "-R o/r 1"},
		{"glued value", "--repo=o/r pr view", 2, "pr view", "--repo=o/r"},
		{"an unknown flag takes the next word", "--web pr view", 2, "view", "--web pr"},
		{"--help does not", "--help pr view", 2, "pr view", "--help"},
		{"one word", "api repos/o/r -X POST", 1, "api", "repos/o/r -X POST"},
		{"-- ends the search", "pr -- create", 2, "pr", "-- create"},
		{"short cluster takes no value", "-abc pr view", 2, "pr view", "-abc"},
		{"-h takes no value", "-h pr view", 2, "pr view", "-h"},
		{"another short flag takes one", "-x pr view", 2, "view", "-x pr"},
		{"nothing", "", 2, "", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			words, rest := ghCommandWords(strings.Fields(tc.args), tc.n)
			if !slices.Equal(words, strings.Fields(tc.wantWords)) || !slices.Equal(rest, strings.Fields(tc.wantRest)) {
				t.Fatalf("got %q and %q", words, rest)
			}
		})
	}
}

func TestParseGhFlags(t *testing.T) {
	tests := []struct {
		name    string
		args    string
		wantPos string
		check   func(*ghArgs) bool
		wantErr bool
	}{
		{"long value", "--title x pos", "pos", func(g *ghArgs) bool { v, _ := g.last("title"); return v == "x" }, false},
		{"long glued", "--title=x", "", func(g *ghArgs) bool { v, _ := g.last("title"); return v == "x" }, false},
		{"short value", "-t x", "", func(g *ghArgs) bool { v, _ := g.last("title"); return v == "x" }, false},
		{"short glued", "-tx", "", func(g *ghArgs) bool { v, _ := g.last("title"); return v == "x" }, false},
		{"short equals", "-t=x", "", func(g *ghArgs) bool { v, _ := g.last("title"); return v == "x" }, false},
		{"cluster of bools then a value", "-dwt x", "", func(g *ghArgs) bool {
			d, _, _ := g.boolean("draft")
			v, _ := g.last("title")
			return d && v == "x"
		}, false},
		{"bool with a value", "--draft=false", "", func(g *ghArgs) bool { d, set, _ := g.boolean("draft"); return !d && set }, false},
		{"a bool takes no separate value", "--draft false", "false", func(g *ghArgs) bool { d, _, _ := g.boolean("draft"); return d }, false},
		{"flags after positionals", "pos --title x pos2", "pos pos2", func(g *ghArgs) bool { return len(g.all("title")) == 1 }, false},
		{"-- ends the flags", "-- --title x", "--title x", func(g *ghArgs) bool { return len(g.flags) == 0 }, false},
		{"repeated", "--label a --label b", "", func(g *ghArgs) bool { return slices.Equal(g.all("label"), []string{"a", "b"}) }, false},
		{"missing value", "--title", "", nil, true},
		{"missing short value", "-t", "", nil, true},
		{"unknown long", "--nope", "", nil, true},
		{"unknown short", "-Z", "", nil, true},
		{"-h is help", "-h", "", func(g *ghArgs) bool { h, _, _ := g.boolean("help"); return h }, false},
		{"-h in a cluster", "-dh", "", func(g *ghArgs) bool { h, _, _ := g.boolean("help"); d, _, _ := g.boolean("draft"); return h && d }, false},
		{"a lone dash is a positional", "-", "-", func(_ *ghArgs) bool { return true }, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseGhFlags(ghPRCreateFlags, strings.Fields(tc.args))
			if (err != nil) != tc.wantErr {
				t.Fatalf("error %v, want error %v", err, tc.wantErr)
			}
			if tc.wantErr {
				return
			}
			if !slices.Equal(got.positionals, strings.Fields(tc.wantPos)) || !tc.check(got) {
				t.Fatalf("got %+v", got)
			}
		})
	}
}

func TestAttribution(t *testing.T) {
	tests := []struct {
		name string
		text string
		want bool
	}{
		{"clean", cleanBody, false},
		{"the footer", createdBody, true},
		{"the footer in lower case", "generated with [claude code]", true},
		{"the footer written by", "Generated by Claude", true},
		{"the trailer", "Co-authored-by: Claude <x>", true},
		{"the address", "ping noreply@anthropic.com", true},
		{"the robot line", "\U0001F916 made it", true},
		{"the robot line, indented", "text\n   \U0001F916 made it", true},
		{"a robot mid-line is not the line", "the \U0001F916 robot", false},
		{"a human co-author", "Co-Authored-By: Alex <a@example.com>", false},
		{"the word claude", "Claude is mentioned in the docs", false},
		{"generated with something else", "Generated with protoc", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := attribution(tc.text) != ""; got != tc.want {
				t.Fatalf("attribution(%q) found = %v, want %v", tc.text, got, tc.want)
			}
		})
	}
}

// TestDecideGhProfiles holds that the GraphQL-reading pr commands are refused on a workstation, where
// the quota is the owner's shared one, and allowed in the sandbox, where an agent's installation token
// has a quota of its own, and that every other rule is the same in both profiles.
func TestDecideGhProfiles(t *testing.T) {
	tests := []struct {
		name        string
		args        string
		workstation string // a substring of the refusal; "" lets the call through
		sandbox     string
	}{
		{"pr view", "pr view 1 --json number", "GraphQL", ""},
		{"pr list", "pr list --state open", "GraphQL", ""},
		{"pr ls", "pr ls", "GraphQL", ""},
		{"pr checks", "pr checks 3", "GraphQL", ""},
		{"pr diff", "pr diff 3", "GraphQL", ""},
		{"pr status", "pr status", "GraphQL", ""},
		{"pr view behind -R", "-R o/r pr view 1", "GraphQL", ""},
		{"pr view -h", "pr view -h", "", ""},
		{"a search by owner", "search prs --owner nicodarge foo", "archived", "archived"},
		{"a search by owner without archived repositories", "search prs --owner nicodarge --archived=false foo", "", ""},
		{"a search by user qualifier", "search issues user:nicodarge is:open", "archived", "archived"},
		{"a search by user qualifier without archived repositories", "search issues user:nicodarge archived:false", "", ""},
		{"api search of an owner", "api search/issues?q=org%3Aacme", "archived", "archived"},
		{"api search of an owner without archived repositories", "api search/issues?q=org%3Aacme+archived%3Afalse", "", ""},
		{"pr merge without the flags", "pr merge 5", "--squash", "--squash"},
		{"pr create with --body", "pr create --body x", "--body", "--body"},
		{"auth token", "auth token", "credential", "credential"},
	}
	for _, tc := range tests {
		for _, profile := range []struct {
			name string
			p    Profile
			want string
		}{{"workstation", Profile{}, tc.workstation}, {"sandbox", Profile{Sandbox: true}, tc.sandbox}} {
			t.Run(profile.name+": "+tc.name, func(t *testing.T) {
				s, _ := ghShim(nil, "")
				s.Profile = profile.p
				got := s.decideGh(splitArgs(tc.args))
				if profile.want == "" {
					if got != "" {
						t.Fatalf("refused: %s", got)
					}
					return
				}
				if !strings.Contains(got, profile.want) {
					t.Fatalf("got %q, want a refusal containing %q", got, profile.want)
				}
			})
		}
	}
}
