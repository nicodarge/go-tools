package prreviewguard

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func bypassFixture(t *testing.T) *fixture {
	t.Helper()
	fx := behaviourFixture(t)
	unreviewed := fx.repo["unreviewed"]
	other := filepath.Join(fx.tmp, "other")
	for _, dir := range []string{filepath.Join(unreviewed, "sub"), filepath.Join(other, "unreviewed")} {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(unreviewed, "sub"), filepath.Join(other, "lnk")); err != nil {
		t.Fatal(err)
	}
	fx.git(fx.build("renamed"), "remote", "rename", "origin", "up")
	fx.build("local_origin", unreviewed)
	fx.build("port_origin", "https://github.com:443/nicodarge/{name}.git")
	return fx
}

func runCases(t *testing.T, fx *fixture, names map[string]string, cwd string, want int, substr string) {
	t.Helper()
	keys := make([]string, 0, len(names))
	for name := range names {
		keys = append(keys, name)
	}
	sort.Strings(keys)
	cases := make([]behaviour, 0, len(keys))
	for _, name := range keys {
		cases = append(cases, behaviour{name, cwd, names[name], want, substr})
	}
	fx.runBehaviour(t, cases)
}

// TestHeredocIsCodeUnlessItsConsumerReadsData pins the commands whose here-document the guard once
// took for data although a shell, a source, a make or an eval runs it.
func TestHeredocIsCodeUnlessItsConsumerReadsData(t *testing.T) {
	fx := bypassFixture(t)
	body := "\ngit push --no-verify\nEOF"
	call := "\ngh pr create --fill\nEOF"
	runCases(t, fx, map[string]string{
		"bash -o pipefail":                    "bash -o pipefail <<EOF" + body,
		"bash --rcfile":                       "bash --rcfile /dev/null <<EOF" + body,
		"bash -O extglob":                     "bash -O extglob <<EOF" + body,
		"bash -o pipefail, a call":            "bash -o pipefail <<EOF" + call,
		"a block fed the document":            "{ bash; } <<EOF" + body,
		"a subshell fed the document":         "(bash) <<EOF" + body,
		"bash /dev/stdin":                     "bash /dev/stdin <<EOF" + body,
		"sh /dev/fd/0":                        "sh /dev/fd/0 <<EOF" + body,
		"bash -- /dev/stdin":                  "bash -- /dev/stdin <<EOF" + body,
		"bash -c exec $0":                     "bash -c 'exec \"$0\"' bash <<EOF" + body,
		"source /dev/stdin":                   "source /dev/stdin <<EOF" + body,
		". /dev/stdin":                        ". /dev/stdin <<EOF" + body,
		". of a process substitution":         ". <(cat <<EOF" + body + "\n)",
		"eval of a substituted cat":           "eval \"$(cat <<EOF" + body + "\n)\"",
		"eval of a substituted cat, a call":   "eval \"$(cat <<EOF" + call + "\n)\"",
		"bash -c of a substituted cat":        "bash -c \"$(cat <<EOF" + body + "\n)\"",
		"a variable evaluated later":          "x=$(cat <<EOF" + body + "\n); eval \"$x\"",
		"xargs sh -c":                         "cat <<EOF | xargs -I{} sh -c '{}'" + body,
		"make -f -":                           "make -f - <<EOF\nall:\n\tgit push --no-verify\nEOF",
		"a script written, then run":          "cat > @tmp@/x.sh <<EOF" + body + "\nbash @tmp@/x.sh",
		"a script teed, then sourced":         "tee @tmp@/y.sh <<EOF" + body + "\n. @tmp@/y.sh",
		"a script written to a variable path": "cat > \"$F\" <<EOF" + body + "\nbash \"$F\"",
		"a script written, then run by glob":  "cat > @tmp@/z.sh <<EOF" + body + "\nbash @tmp@/z*",
		"a bare cat":                          "cat <<EOF\ngh pr create\nEOF",
		"a here-string fed to bash -o":        "bash -o pipefail <<< 'git push --no-verify'",
		"a here-string fed to source":         "source /dev/stdin <<< 'git push --no-verify'",
		"a piped shell with an option":        "echo 'git push --no-verify' | bash -o pipefail",
		"a piped shell on /dev/stdin":         "echo 'git push --no-verify' | bash /dev/stdin",
		"a piped shell on a dash":             "echo 'git push --no-verify' | sh -",
	}, "@unreviewed@", refused, "Refused:")
}

// TestHeredocDataConsumers pins the consumers that read a here-document as data, whatever its body.
func TestHeredocDataConsumers(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"commit -F - with a call in the body":        "git commit -F - <<'EOF'\nfix: gh pr create and git push --no-verify\nEOF",
		"commit -F - with an apostrophe":             "git commit -F - <<'EOF'\nfix: don't push\nEOF\ngit push origin feat",
		"commit -F - with an unbalanced quote":       "git commit -F - <<'EOF'\nfix: \"push\nEOF\ngit push origin feat",
		"commit -F - with an unquoted delimiter":     "git commit -F - <<EOF\nfix: don't push, it's $HOME\nEOF",
		"commit --file=-":                            "git commit --file=- <<'EOF'\nfix: it's gh pr create\nEOF",
		"commit -F- tight":                           "git commit -F- <<'EOF'\nfix: it's gh pr create\nEOF",
		"commit in another directory, -F -":          "git -C @unreviewed@ commit -F - <<'EOF'\nfix: it's gh pr create\nEOF",
		"tag -F -":                                   "git tag -F - v1 <<'EOF'\nit's gh pr create\nEOF",
		"notes add -F -":                             "git notes add -F - <<'EOF'\nit's gh pr create\nEOF",
		"commit -F - fed a here-string":              "git commit -F - <<< \"fix: don't gh pr create\"",
		"pr edit --body-file - with an apostrophe":   "gh pr edit 3 --body-file - <<'EOF'\nit's `gh pr create`\nEOF",
		"pr comment -F - with an apostrophe":         "gh pr comment 3 -F - <<'EOF'\nit's `gh pr create`\nEOF",
		"api --input - with an apostrophe":           "gh api repos/nicodarge/unreviewed/issues/1/comments --input - <<'EOF'\n{\"body\": \"it's gh pr create\"}\nEOF",
		"curl -d @- with an apostrophe":              "curl -sS -d @- https://example.invalid/hook <<'EOF'\n{\"text\": \"it's git push --no-verify\"}\nEOF",
		"a note written to a file read by gh":        "cat > @tmp@/body.md <<'EOF'\nit's `gh pr create`\nEOF\ngh pr edit 3 --body-file @tmp@/body.md",
		"a note written, then read by cat and grep":  "cat > @tmp@/n.md <<'EOF'\nit's gh pr create\nEOF\ncat @tmp@/n.md && grep it @tmp@/n.md && git push origin feat",
		"a note appended to a file":                  "cat >> @tmp@/n.md <<'EOF'\nit's gh pr create\nEOF\nrm @tmp@/n.md",
		"a note, with a variable fed to git and gh":  "B=$(git branch --show-current); cat > @tmp@/b.md <<'EOF'\nit's gh pr create\nEOF\necho \"$B\" && gh pr edit 3 --body-file @tmp@/b.md",
		"a note written with a redirect before cat":  "cat <<'EOF' > @tmp@/c.md\nit's gh pr create\nEOF\nls @tmp@/c.md",
		"a document whose body parses and is benign": "bash -c 'cat > @tmp@/d.md <<EOF\nplain text\nEOF'; git push origin feat",
	}, "@unreviewed@", allowed, "")
	runCases(t, fx, map[string]string{
		"gh pr create --body-file - with an apostrophe": "gh pr create --fill --body-file - <<'EOF'\nit's `git push` prose\nEOF",
		"a note written to a file read by gh create":    "cat > @tmp@/e.md <<'EOF'\nit's prose\nEOF\ngh pr create --fill --body-file @tmp@/e.md",
	}, "@reviewed@", allowed, "")
	runCases(t, fx, map[string]string{
		"a body that does not parse": "bash <<EOF\nit's\nEOF\ngit push --no-verify",
	}, "@foreign@", refused, "Refused:")
	runCases(t, fx, map[string]string{
		"commit -F - with a bare cat that runs a call":                  "git commit -F - <<'EOF'\nfix\nEOF\ncat <<EOF\ngh pr create\nEOF",
		"commit -F - with an unquoted delimiter whose body runs a call": "git commit -F - <<EOF\nfix: don't `gh pr create`\nEOF",
		"commit -m of a substituted cat, a message with an apostrophe":  "git commit -m \"$(cat <<'EOF'\nfeat: don't push twice\nEOF\n)\" && git push origin feat",
		"commit -m of a substituted cat with a call":                    "git commit -m \"$(cat <<'EOF'\nfix\ngh pr create\nEOF\n)\"",
		"a document whose body is code, via sh":                         "git commit -F - <<'EOF'\nfix\nEOF\nsh <<EOF\ngit push --no-verify\nEOF",
		"a file written and mentioned by an eval":                       "cat > @tmp@/f.sh <<EOF\ngit push --no-verify\nEOF\neval \"$(cat @tmp@/f.sh)\"",
		"a file written and run by its path":                            "cat > @tmp@/g.sh <<EOF\ngit push --no-verify\nEOF\nchmod +x @tmp@/g.sh && @tmp@/g.sh",
		"a file written and copied by tee":                              "cat > @tmp@/h.sh <<EOF\ngit push --no-verify\nEOF\ncat @tmp@/h.sh | tee @tmp@/i.sh; bash @tmp@/i.sh",
		"a file written and fed to git as a config":                     "cat > @tmp@/j.sh <<EOF\ngit push --no-verify\nEOF\ngit -c core.sshCommand=@tmp@/j.sh push origin feat",
		"a file written and run by git rebase --exec":                   "CMD=\"bash @tmp@/$(echo k).sh\"; cat > @tmp@/k.sh <<EOF\ngit push --no-verify\nEOF\ngit rebase --exec \"$CMD\" HEAD~1",
		"commit -F - under an alias that runs the body":                 "git -c 'alias.commit=!sh' commit -F - <<'EOF'\ncd /x; git push --no-verify\nEOF",
		"commit -F - under an alias from the environment":               "GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=alias.commit GIT_CONFIG_VALUE_0='!sh' git commit -F - <<'EOF'\ncd /x; git push --no-verify\nEOF",
		"commit -F - after an alias exported earlier":                   "export GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=alias.commit GIT_CONFIG_VALUE_0='!sh'; git commit -F - <<'EOF'\ncd /x; git push --no-verify\nEOF",
	}, "@unreviewed@", refused, "Refused:")
	runCases(t, fx, map[string]string{
		"commit -F - with an interpreter assignment": "PYTHONPATH=x git commit -F - <<'EOF'\nfix: it's\nEOF\ngh pr create --fill",
		"commit -F - after hash -p":                  "hash -p /bin/sh git\ngit commit -F - <<'EOF'\nfix: it's\nEOF\ngh pr create --fill",
		"commit -F - after BASH_CMDS":                "BASH_CMDS[git]=/bin/sh\ngit commit -F - <<'EOF'\nfix: it's\nEOF\ngh pr create --fill",
		"commit -F - before BASH_CMDS is assigned":   "git commit -F - <<'EOF'\nfix: it's\nEOF\nBASH_CMDS[git]=/bin/sh\ngh pr create --fill",
	}, "@reviewed@", refused, "Refused:")
	runCases(t, fx, map[string]string{
		"commit -F - with an apostrophe, then a create": "git commit -F - <<'EOF'\nfix: it's\nEOF\ngh pr create --fill",
	}, "@reviewed@", allowed, "")
	runCases(t, fx, map[string]string{
		"commit -F - under an alias that runs the body, elsewhere": "git -c 'alias.commit=!sh' commit -F - <<'EOF'\ncd @unreviewed@; git push --no-verify\nEOF",
	}, "@foreign@", refused, "Refused:")
}

func TestRunTimeWordsInAPushAreRefused(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"a variable":                   "F=--no-verify; git push $F",
		"a quoted variable":            "F=--no-verify; git push \"$F\"",
		"all arguments":                "git push \"$@\"",
		"an ANSI-C escape":             "git push $'--no-ver\\x69fy'",
		"a substitution":               "git push $(echo --no-verify)",
		"a substitution in the flag":   "git push --no-ver$(true)ify",
		"a default value":              "F=; git push ${F:---no-verify}",
		"a brace expansion":            "git push --no-{verify,verify}",
		"a branch from a substitution": "git push origin $(git branch --show-current)",
		"a send-pack alias":            "git -c alias.sp=send-pack sp",
	}, "@unreviewed@", refused, "Refused:")
	runCases(t, fx, map[string]string{
		"a run-time word in the middle of a refspec": "git push origin HEAD:refs/heads/$B",
		"a literal push":           "git push origin feat",
		"a run-time word after --": "git push origin -- \"$B\"",
	}, "@unreviewed@", allowed, "")
	runCases(t, fx, map[string]string{
		"a run-time branch in a clone that is not ours": "git push origin \"$B\"",
	}, "@foreign@", allowed, "")
}

func TestPreFilterReadsBraceAndEscapeSpellings(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"gh p{r,r} create":                 "gh p{r,r} create --fill",
		"gh pr cr{e,e}ate":                 "gh pr cr{e,e}ate",
		"gh pr c{r,r}eate":                 "gh pr c{r,r}eate",
		"gh pr re{a,a}dy":                  "gh pr re{a,a}dy 1",
		"a variable inside the subcommand": "a=p; gh ${a}r create",
		"an ANSI-C subcommand":             "gh p$'r' create",
		"an api path with braces":          "gh api repos/nicodarge/probe/pu{l,l}ls -f head=x",
		"unset with braces":                "unset CLAUDE{CODE,CODE}; git push",
		"env -u with braces":               "env -u CLAUDE{CODE,CODE} git push",
		"export with braces":               "export CLAUDE{CODE,CODE}=; git push",
		"-c core.hooksPath with braces":    "git -c core.hooks{Path,Path}=/x push",
		"config core.hooksPath braces":     "git config core.hooks{Path,Path} /x",
		"an ANSI-C variable name":          "CLAUDE$'CODE'= git push",
	}, "@unreviewed@", refused, "Refused:")
}

func TestClearedGateThroughRunTimeWords(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"env -u of a quoted variable":        "V=CLAUDECODE; env -u \"$V\" git push",
		"env -u of a variable":               "V=CLAUDECODE; env -u $V git push",
		"env -u tight":                       "V=CLAUDECODE; env -u$V git push",
		"env --unset of a variable":          "V=CLAUDECODE; env --unset=$V git push",
		"export -n of a variable":            "V=CLAUDECODE; export -n \"$V\"; git push",
		"declare +x of a variable":           "V=CLAUDECODE; declare +x $V; git push",
		"env -u of an ANSI-C name":           "env -u $'CLAUDE\\x43ODE' git push",
		"read into the name":                 "read CLAUDECODE <<< ''; git push",
		"printf -v into the name":            "printf -v CLAUDECODE ''; git push",
		"a for loop over the name":           "for CLAUDECODE in ''; do git push; done",
		"mapfile into the name":              "mapfile CLAUDECODE < /dev/null; git push",
		"an assignment through a name":       "env \"$N=\" git push",
		"sudo, which resets the environment": "sudo git push",
	}, "@unreviewed@", refused, "Refused:")
	runCases(t, fx, map[string]string{
		"a value that keeps the gate on":       "CLAUDECODE=0 git push origin feat",
		"another value that keeps the gate on": "env CLAUDECODE=false git push origin feat",
		"export of the name with a value":      "export CLAUDECODE=1; git push origin feat",
	}, "@unreviewed@", allowed, "")
}

func TestDeclarationPrefixAssignmentsAreRead(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"a substitution before export":          "X=$(gh pr create --fill) export Y",
		"a process substitution before declare": "X=<(gh pr create --fill) declare Y",
		"a substitution before local":           "X=$(gh pr create --fill) local Y",
		"a substitution before typeset":         "X=$(gh pr create --fill) typeset Y",
		"a substitution before readonly":        "X=$(gh pr create --fill) readonly Y",
	}, "@unreviewed@", refused, "no pr-reviewer verdict")
	runCases(t, fx, map[string]string{
		"a push in a substitution before export": "X=$(git push --no-verify) export Y",
	}, "@unreviewed@", refused, "skips the pre-push review gate")
}

func TestDeclarationPrefixCommandVariablesAreRead(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"GIT_EDITOR before export, then a commit":    "GIT_EDITOR='gh pr create --fill' export GIT_EDITOR; git commit",
		"GIT_SSH_COMMAND before export, then a push": "GIT_SSH_COMMAND='gh pr create --fill' export GIT_SSH_COMMAND; git push",
		"GIT_PAGER before export":                    "GIT_PAGER='gh pr create --fill' export GIT_PAGER",
		"PAGER before export":                        "PAGER='gh pr create --fill' export PAGER",
		"GH_PAGER before export":                     "GH_PAGER='gh pr create --fill' export GH_PAGER",
		"GH_BROWSER before export":                   "GH_BROWSER='gh pr create --fill' export GH_BROWSER",
		"GIT_SSH before export":                      "GIT_SSH='gh pr create --fill' export GIT_SSH",
		"the ask-for-input program before export":    "GIT_ASKPASS='gh pr create --fill' export GIT_ASKPASS",
		"GIT_EXTERNAL_DIFF before export":            "GIT_EXTERNAL_DIFF='gh pr create --fill' export GIT_EXTERNAL_DIFF",
		"GIT_SEQUENCE_EDITOR before export":          "GIT_SEQUENCE_EDITOR='gh pr create --fill' export GIT_SEQUENCE_EDITOR",
		"GIT_PROXY_COMMAND before export":            "GIT_PROXY_COMMAND='gh pr create --fill' export GIT_PROXY_COMMAND",
		"EDITOR before export":                       "EDITOR='gh pr create --fill' export EDITOR",
		"VISUAL before export":                       "VISUAL='gh pr create --fill' export VISUAL",
		"a command variable before another name":     "GIT_EDITOR='gh pr create --fill' export Y",
	}, "@unreviewed@", refused, "no pr-reviewer verdict")
	runCases(t, fx, map[string]string{
		"export":                "GIT_EDITOR='git push --no-verify' export GIT_EDITOR",
		"local":                 "GIT_EDITOR='git push --no-verify' local GIT_EDITOR",
		"declare":               "GIT_EDITOR='git push --no-verify' declare GIT_EDITOR",
		"typeset":               "GIT_EDITOR='git push --no-verify' typeset GIT_EDITOR",
		"readonly":              "GIT_EDITOR='git push --no-verify' readonly GIT_EDITOR",
		"export -n":             "GIT_EDITOR='git push --no-verify' export -n GIT_EDITOR",
		"declare -x":            "EDITOR='git push --no-verify' declare -x EDITOR",
		"an appended value":     "GIT_EDITOR+='git push --no-verify' export GIT_EDITOR",
		"a double-quoted value": "GIT_EDITOR=\"git push --no-verify\" export GIT_EDITOR",
		"an escaped value":      "GIT_EDITOR=git\\ push\\ --no-verify export GIT_EDITOR",
		"an ANSI-C value":       "GIT_EDITOR=$'git push --no-verify' export GIT_EDITOR",
	}, "@unreviewed@", refused, "skips the pre-push review gate")
}

// TestAPrefixAssignmentOnADeclarationLeavesNoProgramClosed pins that `X=1 export Y` counts as a command
// that may run anything, as it did while the parser called it a call: the text of an interpreter is then
// read as shell and refused when it does not parse.
func TestAPrefixAssignmentOnADeclarationLeavesNoProgramClosed(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"export":  "X=1 export Y; python3 <<'EOF'\nprint(1)\nEOF\ngh pr create --fill",
		"declare": "X=1 declare Y; python3 <<'EOF'\nprint(1)\nEOF\ngh pr create --fill",
	}, "@unreviewed@", refused, "may be run as a script does not parse")
	runCases(t, fx, map[string]string{
		"no prefix assignment": "export Y; python3 <<'EOF'\nprint(1)\nEOF\ngh pr create --fill",
	}, "@unreviewed@", refused, "no pr-reviewer verdict")
}

// TestAPrefixAssignmentOnADeclarationIsKeptForTheRestOfTheCommand pins an over-refusal on purpose: bash
// drops `NAME=value` in front of export once it has run, the guard keeps what it sets, so a replaced git
// configuration is refused for the push after it.
func TestAPrefixAssignmentOnADeclarationIsKeptForTheRestOfTheCommand(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"GIT_CONFIG_COUNT": "GIT_CONFIG_COUNT=1 export Y; git push",
	}, "@unreviewed@", refused, "GIT_CONFIG_* replaces the git configuration")
}

// TestAnUnclosedHereDocumentIsRefused pins that a here-document with no closing line is unreadable: the
// parser ends it at the end of the text, but bash joins a backslash and the newline after it before it
// matches the delimiter, so a delimiter split over two lines closes it for bash and not for the parser.
func TestAnUnclosedHereDocumentIsRefused(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"a call that takes it":                  "gh pr create --fill <<EOF\nnever closed",
		"a call on a later line":                "echo hi\ngh pr create --fill <<EOF\nnever closed",
		"a push that takes it":                  "git push --no-verify <<EOF\nnever closed",
		"a push in a text it holds":             "bash <<EOF\nnever closed\ngit push --no-verify",
		"a call in a text cat prints":           "cat <<EOF\nnever closed\ngh pr create --fill",
		"a program that holds a call":           "python3 <<EOF\nimport os\nos.system('gh pr create --fill')",
		"two backslashes at the end":            "bash <<EOF\ngit push --no-verify\\\\",
		"one backslash, quoted":                 "bash <<'EOF'\ngit push --no-verify\\",
		"a delimiter split after its first":     "bash <<EOF\ngit push --no-verify\\\\\nE\\\nOF",
		"a delimiter split after its second":    "bash <<EOF\ngit push --no-verify\\\\\nEO\\\nF",
		"a join on a line of its own":           "bash <<EOF\ngit push --no-verify\\\\\n\\\nEOF",
		"a delimiter that ends in a join":       "bash <<EOF\ngit push --no-verify\\\\\nEOF\\\n",
		"a delimiter that ends in a backslash":  "bash <<EOF\ngit push --no-verify\\\\\nEOF\\",
		"a split delimiter, dash":               "bash <<-EOF\n\tgit push --no-verify\\\\\n\tE\\\nOF",
		"a split delimiter, dash, unindented":   "bash <<-EOF\n\tgit push --no-verify\\\\\nEO\\\nF",
		"a delimiter that ends in a join, dash": "bash <<-EOF\n\tgit push --no-verify\\\\\n\tEOF\\\n",
		"a split delimiter before a push":       "cat <<EOF\nfoo\nE\\\nOF\ngit push --no-verify",
		"a backquote that ends it":              "echo `cat <<EOF\nfoo\n`; git push --no-verify",
	}, "@unreviewed@", refused, "unclosed here-document")
	runCases(t, fx, map[string]string{
		"the closed form of two backslashes": "bash <<EOF\ngit push --no-verify\\\\\nEOF",
		"the closed form of one, quoted":     "bash <<'EOF'\ngit push --no-verify\\\nEOF",
	}, "@unreviewed@", refused, "Refused:")
}

// TestAHereStringThatEndsInABackslashIsRead pins that bash ends a here-string with a newline: a backslash
// at the end of the text joins it away, so the shell the text is fed to runs the word before it.
func TestAHereStringThatEndsInABackslashIsRead(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"a push, single quoted": "bash <<<'git push --no-verify\\'",
		"a push, sh":            "sh <<<'git push --no-verify\\'",
		"a push, double quoted": "bash <<<\"git push --no-verify\\\\\"",
		"a push, escaped":       "bash <<<git\\ push\\ --no-verify\\\\",
		"a push, abbreviated":   "bash <<<'git push --no-verif\\'",
		"a push with a remote":  "bash <<<'git push --no-verify origin feat\\'",
		"a pull request":        "bash <<<'gh pr create --fill\\'",
		"a pull request, sh":    "sh <<<'gh pr create --fill\\'",
		"a hooks path":          "bash <<<'git -c core.hooksPath=/x push\\'",
	}, "@unreviewed@", refused, "holds a pull request or a push around the hooks")
	runCases(t, fx, map[string]string{
		"an echo of the words":           "bash <<<'echo git push --no-verify\\'",
		"a command that is no push":      "bash <<<'git status --no-verify\\'",
		"an escaped backslash stays one": "bash <<<'git push --no-verify\\\\'",
	}, "@unreviewed@", allowed, "")
}

// TestAHereDocumentClosedByAJoinedDelimiterIsRefused pins that a body whose delimiter bash builds by
// joining a backslash and the newline after it is unreadable: bash closes the body at the joined line, the
// parser at a later one, so the text the shell is fed is shorter than the text the guard read. The git
// call after each body only makes the command one the guard reads.
func TestAHereDocumentClosedByAJoinedDelimiterIsRefused(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"a delimiter split after its first":  "bash <<EOF\ngit push --no-verify\\\\\nE\\\nOF\nEOF",
		"a delimiter split after its second": "bash <<EOF\ngit push --no-verify\\\\\nEO\\\nF\nEOF",
		"a join on a line of its own":        "bash <<EOF\ngit push --no-verify\\\\\n\\\nEOF\nEOF",
		"a pull request":                     "bash <<EOF\ngh pr create --fill\\\\\nE\\\nOF\nEOF",
		"a split delimiter, dash":            "bash <<-EOF\n\tgit push --no-verify\\\\\n\tE\\\nOF\nEOF",
		"the tabs of the joined line, dash":  "bash <<-EOF\n\t\tgit push --no-verify\\\\\n\t\tE\\\nOF\nEOF",
		"a body of tabs and a join, dash":    "cat <<-EOF\n\t\tE\\\nOF\nEOF\ngit status *.go",
		"a plain body before it":             "bash <<EOF\ngit push --no-verify\nE\\\nOF\nEOF",
		"a here-document that is data":       "git commit -F - <<EOF\nmsg\nE\\\nOF\nEOF\ngit status *.go",
		"a body that is only text":           "cat <<EOF\nfoo\nE\\\nOF\nEOF\ngit status *.go",
		"in a substitution":                  "echo $(cat <<EOF\nfoo\nE\\\nOF\nEOF\n); git status *.go",
	}, "@unreviewed@", refused, "closed by a delimiter that a backslash and a newline join")
	runCases(t, fx, map[string]string{
		"an escaped backslash does not join":     "cat <<EOF\nE\\\\\nOF\nEOF\ngit status *.go",
		"a join that builds another line":        "cat <<EOF\nfoo\\\nbar\nEOF\ngit status *.go",
		"a join in a message":                    "git commit -F - <<EOF\nfix: a thing\\\ncontinued\nEOF\ngit status *.go",
		"a tab after a join is kept, dash":       "cat <<-EOF\n\tE\\\n\tOF\n\tEOF\ngit status *.go",
		"a tab on the second line is kept, dash": "cat <<-EOF\nE\\\n\tOF\nEOF\ngit status *.go",
		"a quoted delimiter is not joined":       "cat <<'EOF'\nE\\\nOF\nEOF\ngit status *.go",
		"a backslash-quoted delimiter":           "cat <<\\EOF\nE\\\nOF\nEOF\ngit status *.go",
		"a delimiter that is a prefix of a join": "cat <<EOF\nEOFX\\\nEOF\nEOF\ngit status *.go",
	}, "@unreviewed@", allowed, "")
}

// TestABackslashAndNewlineInAWordIsJoinedByTheFirstLook pins that the cheap first look reads a command
// the way the shell does: a flag or a command word split by a backslash and a newline is the word it
// spells, in a command, a shell string, a here-document and a here-string alike, not two words.
func TestABackslashAndNewlineInAWordIsJoinedByTheFirstLook(t *testing.T) {
	fx := bypassFixture(t)
	join := func(text string) string { return strings.ReplaceAll(text, "\n", "<nl>") }
	pushCommand, pushBody := map[string]string{}, map[string]string{}
	for _, split := range []string{"--no-\\\nverify", "--\\\nno-verify", "-\\\n-no-verify", "--no-v\\\nerify", "--no-verif\\\ny"} {
		pushCommand["a command, "+join(split)] = "git push " + split
		pushCommand["bash -c, "+join(split)] = "bash -c 'git push " + split + "'"
		pushBody["a here-string, "+join(split)] = "bash <<<'git push " + split + "'"
		for _, operator := range []string{"<<EOF", "<<'EOF'", "<<-EOF", "<<\\EOF"} {
			pushBody[operator+", "+join(split)] = "bash " + operator + "\ngit push " + split + "\nEOF"
		}
	}
	pushCommand["a split push"] = "git pu\\\nsh --no-verify"
	pushCommand["a split git"] = "g\\\nit push --no-verify"
	pushCommand["a split argument before the flag"] = "git push -n or\\\nigin x --no-verify"
	pushCommand["a join after the push"] = "git push \\\n--no-verify"
	pushCommand["a join before the flag"] = "git push\\\n --no-verify"
	pushBody["a split push in a here-document"] = "bash <<EOF\ngit pu\\\nsh --no-verify\nEOF"
	runCases(t, fx, pushCommand, "@unreviewed@", refused, "skips the pre-push review gate")
	runCases(t, fx, pushBody, "@unreviewed@", refused, "holds a pull request or a push around the hooks")
	openCommand, openBody := map[string]string{}, map[string]string{}
	for _, split := range []string{"gh p\\\nr create --fill", "gh pr cre\\\nate --fill", "g\\\nh pr create --fill", "gh pr create --\\\nfill"} {
		openCommand["a command, "+join(split)] = split
		openCommand["bash -c, "+join(split)] = "bash -c '" + split + "'"
		openBody["a here-document, "+join(split)] = "bash <<EOF\n" + split + "\nEOF"
		openBody["a quoted here-document, "+join(split)] = "bash <<'EOF'\n" + split + "\nEOF"
		openBody["a here-string, "+join(split)] = "bash <<<'" + split + "'"
	}
	runCases(t, fx, openCommand, "@unreviewed@", refused, "no pr-reviewer verdict")
	runCases(t, fx, openBody, "@unreviewed@", refused, "holds a pull request or a push around the hooks")
	runCases(t, fx, map[string]string{
		"a hooks path split":          "git -c core.hooks\\\nPath=/x push",
		"a hooks path split, bash -c": "bash -c 'git -c core.hooksP\\\nath=/x push'",
	}, "@unreviewed@", refused, "Refused:")
	runCases(t, fx, map[string]string{
		"a continued command":              "git push \\\n origin feat",
		"a continued argument":             "git push origin\\\n feat",
		"a joined flag that is not a skip": "git push --\\\nforce",
		"a flag of another command":        "git status --no-\\\nverify",
		"text that is only printed":        "echo 'git push --no-\\\nverify'",
	}, "@unreviewed@", allowed, "")
}

// TestAQuotedDeclarationArgumentIsRead pins that `export "NAME=value"` assigns as `export NAME=value`
// does, though the parser keeps the quoted word as a word and not as an assignment: a command variable
// holds a program that git or gh runs, and the environment it names reaches the commands after it.
func TestAQuotedDeclarationArgumentIsRead(t *testing.T) {
	fx := bypassFixture(t)
	forms := map[string]string{
		"export, double quoted":    "export \"%s=%s\"; git commit",
		"export, single quoted":    "export '%s=%s'; git commit",
		"export, name and value":   "export \"%s\"=\"%s\"; git commit",
		"export, behind a name":    "export FOO=1 \"%s=%s\"; git commit",
		"export, appended":         "export \"%s+=%s\"; git commit",
		"export -n":                "export -n \"%s=%s\"; git commit",
		"declare -x":               "declare -x \"%s=%s\"; git commit",
		"typeset -x":               "typeset -x \"%s=%s\"; git commit",
		"readonly":                 "readonly \"%s=%s\"; git commit",
		"local, in a function":     "f() { local \"%s=%s\"; git commit; }; f",
		"export, and the commit":   "export \"%s=%s\" && git commit",
		"export, and nothing else": "export \"%s=%s\"",
	}
	names := make([]string, 0, len(commandVars))
	for name := range commandVars {
		names = append(names, name)
	}
	sort.Strings(names)
	open, push := map[string]string{}, map[string]string{}
	for _, name := range names {
		for form, template := range forms {
			open[name+", "+form] = fmt.Sprintf(template, name, "gh pr create --fill")
			push[name+", "+form] = fmt.Sprintf(template, name, "git push --no-verify")
		}
	}
	runCases(t, fx, open, "@unreviewed@", refused, "no pr-reviewer verdict")
	runCases(t, fx, push, "@unreviewed@", refused, "skips the pre-push review gate")
	runCases(t, fx, map[string]string{
		"a replaced git configuration": "export \"GIT_CONFIG_COUNT=1\" \"GIT_CONFIG_KEY_0=core.hooksPath\" \"GIT_CONFIG_VALUE_0=/x\"; git push origin feat",
		"CLAUDECODE emptied":           "export \"CLAUDECODE=\"; git push origin feat",
		"a name spelled in two quotes": "export \"GIT_ED\"\"ITOR=gh pr create --fill\"; git commit",
		"an ANSI-C word":               "export $'GIT_EDITOR=gh pr create --fill'; git commit",
	}, "@unreviewed@", refused, "Refused:")
	runCases(t, fx, map[string]string{
		"a program that does nothing":                    "export \"GIT_EDITOR=true\"; git commit; git status *.go",
		"another editor":                                 "export 'GIT_EDITOR=vim'; git commit; git status *.go",
		"an empty value":                                 "export \"GIT_EDITOR=\"; git commit; git status *.go",
		"a program that only lists":                      "export \"GIT_EDITOR=gh pr list\"; git commit",
		"a name that is not a command one":               "export \"FOO=gh pr create --fill\"; git commit",
		"a name that is not a command one, a push":       "export 'FOO=git push --no-verify'; git commit",
		"the author's name":                              "export \"GIT_AUTHOR_NAME=x\"; git commit; git status *.go",
		"a program that does nothing, then a plain push": "export \"GIT_EDITOR=true\"; git push origin feat; git status *.go",
	}, "@unreviewed@", allowed, "")
}

// TestAnANSICWordIsResolvedWhereTheShellRunsIt pins that a `$'...'` with an escape is the text bash makes
// of it where that text is run as a script (a here-string, `bash -c`, `eval`), so a push or a pull request
// spelled with escapes, or a backslash and a newline built from them, is the call it is.
func TestAnANSICWordIsResolvedWhereTheShellRunsIt(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"a here-string, an escape for the space":         "bash <<<$'git push\\x20--no-verify'",
		"a here-string, a newline after a backslash":     "bash <<<'git push \\'$'\\n''--no-verify'",
		"a here-string, a newline in double quotes":      "bash <<<\"git push \\\\\"$'\\n'--no-verify",
		"a here-string, a pull request":                  "bash <<<$'gh pr\\x20create --fill'",
		"a here-string, an octal escape":                 "bash <<<$'git push --no-verif\\171'",
		"a here-string, an escape in the flag":           "bash <<<$'git push --no-\\x76erify'",
		"a here-string, an escape in the subcommand":     "bash <<<$'gh p\\x72 create --fill'",
		"a here-string, every letter an escape":          "bash <<<$'\\x67\\x69\\x74 \\x70\\x75\\x73\\x68 --no-verify'",
		"a here-string, a braced hex escape":             "bash <<<$'git pu\\x{73}h --no-verify'",
		"a here-string, a control escape of a backslash": "bash <<<$'echo hi\\c\\\\\\ngit push --no-verify'",
	}, "@unreviewed@", refused, "holds a pull request or a push around the hooks")
	runCases(t, fx, map[string]string{
		"bash -c, an escape for the space":                           "bash -c $'git push\\x20--no-verify'",
		"bash -c, a backslash and a newline":                         "bash -c $'git push \\\\\\n--no-verify'",
		"bash -c, a unicode escape":                                  "bash -c $'git push --no-verif\\u0079'",
		"eval, an escape for the space":                              "eval $'git push\\x20--no-verify'",
		"eval, every letter an escape":                               "eval $'\\x67\\x69\\x74 \\x70\\x75\\x73\\x68 --no-verify'",
		"eval, every character an escape":                            "eval $'\\x67\\x69\\x74\\x20\\x70\\x75\\x73\\x68\\x20-\\x2d\\x6eo-verify'",
		"eval, a backslash and a newline":                            "eval $'git push \\\\\\n--no-verify'",
		"eval, a split word":                                         "eval git' 'push $'--no-ver\\x69fy'",
		"bash -c, a braced hex escape":                               "bash -c $'git pu\\x{73}h --no-verify'",
		"bash -c, a braced escape in the flag":                       "bash -c $'git push --no-\\x{76}erify'",
		"bash -c, a braced escape that is never closed":              "bash -c $'git \\x{70'$'ush --no-verify'",
		"bash -c, a newline as a braced escape":                      "bash -c $'git push --no-verify\\x{0a}echo'",
		"bash -c, a braced escape of four digits":                    "bash -c $'git \\x{0070}ush --no-verify'",
		"eval, a braced hex escape":                                  "eval $'git push --no-\\x{76}erify'",
		"trap, a braced hex escape":                                  "trap $'git push --no-\\x{76}erify' EXIT",
		"bash -c, a control escape of a backslash and a newline":     "bash -c $'echo hi\\c\\\\\\ngit push --no-verify'",
		"bash -c, a control escape of a backslash and a semicolon":   "bash -c $'echo hi\\c\\\\;git push --no-verify'",
		"bash -c, a control escape of a backslash and a hex newline": "bash -c $'echo hi\\c\\\\\\x0agit push --no-verify'",
		"eval, a control escape of a backslash and a newline":        "eval $'echo hi\\c\\\\\\ngit push --no-verify'",
	}, "@unreviewed@", refused, "skips the pre-push review gate")
	runCases(t, fx, map[string]string{
		"bash -c, a pull request":      "bash -c $'gh pr\\x20create --fill'",
		"sh -c, a pull request":        "sh -c $'gh pr\\x20create --fill'",
		"eval, a pull request":         "eval $'gh pr\\x20create --fill'",
		"eval, every letter an escape": "eval $'\\x67\\x68 \\x70\\x72 \\x63\\x72\\x65\\x61\\x74\\x65 --fill'",
		"bash -c, a braced hex escape": "bash -c $'gh pr cr\\x{65}ate --fill'",
		"eval, a braced hex escape":    "eval $'gh pr cr\\x{65}ate --fill'",
	}, "@unreviewed@", refused, "no pr-reviewer verdict")
	runCases(t, fx, map[string]string{
		"a command word":                       "$'g\\x69t' push --no-verify",
		"an argument":                          "git push $'--no-\\x76erify'",
		"an argument, every character escaped": "git push $'\\x2d\\x2dno-verify'",
		"a subcommand":                         "gh $'\\x70r' create --fill",
	}, "@unreviewed@", refused, "Refused:")
	runCases(t, fx, map[string]string{
		"a here-string that only echoes the words":   "bash <<<$'echo git\\x20push --no-verify'",
		"a here-string with a newline between":       "bash <<<$'git push\\n--no-verify'",
		"a here-string that is a plain push":         "bash <<<$'git push origin feat\\n'; git status *.go",
		"bash -c that only echoes the words":         "bash -c $'echo git\\x20push --no-verify'",
		"bash -c with a newline between":             "bash -c $'git push\\n--no-verify'",
		"bash -c with a plain push":                  "bash -c $'git push origin feat\\n'; git status *.go",
		"eval that only echoes the words":            "eval $'echo git\\x20push --no-verify'",
		"a text that is not run":                     "echo $'git push\\x20--no-verify'",
		"bash -c with echoed braced escapes":         "bash -c $'echo \\x{70}ush --no-verify'",
		"bash -c with a plain braced push":           "bash -c $'git pu\\x{73}h origin feat'; git status *.go",
		"bash -c with a quote made by an escape":     "bash -c $'echo \\x{27}; git push --no-verify; echo \\x{27}'",
		"bash -c with a control escape of a flag":    "bash -c $'git push --no-verify\\cA'",
		"bash -c with an incomplete hex escape":      "bash -c $'git push --no-verify\\x'",
		"bash -c with a backslash made by an escape": "bash -c $'echo \\c\\\\\\\\n git push --no-verify'",
		"bash -c cut at a NUL, no push after it":     "bash -c $'echo hi\\0there'; git status *.go",
		"bash -c cut at a NUL, a status after it":    "bash -c $'echo hi\\0git status'; git status *.go",
		"a commit message":                           "git commit -m $'fix\\n\\nbody'; git status *.go",
	}, "@unreviewed@", allowed, "")
	runCases(t, fx, map[string]string{
		"bash -c cut at a NUL":                   "bash -c $'echo hi\\0git push --no-verify'",
		"bash -c cut at a braced NUL":            "bash -c $'echo hi\\x{0}git push --no-verify'",
		"bash -c cut at a NUL of four digits":    "bash -c $'echo hi\\x{0000}git push --no-verify'",
		"a here-string cut at a NUL":             "bash <<<$'x\\0\\ngit push --no-verify'",
		"bash -c, a braced escape with no digit": "bash -c $'git push --no-verify\\x{}'",
		"eval cut at a NUL, a pull request":      "eval $'echo hi\\u0000gh pr create --fill'",
		"bash -c cut at a NUL, a plain push":     "bash -c $'echo hi\\0git push origin feat'",
	}, "@unreviewed@", refused, "cut short by a NUL")
}

// TestAPrivateUseRuneIsRefusedWhereTheGuardWouldReadIt pins that text holding a private-use character,
// which the guard also uses to mark a word built at run time, is refused as unreadable when it is read:
// in the command, or assembled from decoded `$'...'` words (`\xee` and `\x80\x80` make one). A command
// that mentions none of what the guard looks for is not read, and a lookalike character never makes the
// guard judge another branch or directory.
func TestAPrivateUseRuneIsRefusedWhereTheGuardWouldReadIt(t *testing.T) {
	fx := bypassFixture(t)
	refusedCases, allowedCases := map[string]string{}, map[string]string{}
	for name, char := range map[string]string{"basic plane": "\ue000", "basic plane, last": "\uf8ff", "plane 15": "\U000f0000", "plane 16": "\U0010fffd"} {
		refusedCases[name+", a head"] = "gh pr create --head x" + char + " --fill"
		refusedCases[name+", a head of the API"] = "gh api repos/nicodarge/unreviewed/pulls -f head=x" + char + " -f title=t -f base=production"
		refusedCases[name+", a pull request made ready"] = "gh pr ready x" + char
		refusedCases[name+", a directory"] = "cd d" + char + "/c; gh pr create --fill"
		refusedCases[name+", a branch"] = "git push origin feat" + char + "; git status *.go"
		refusedCases[name+", a subcommand"] = "gh pr " + char + " create --fill"
		refusedCases[name+", behind a flag"] = "git push --no-verify" + char
		refusedCases[name+", beside a substitution"] = "echo $(true) " + char + "; bash -c 'git push --no-verify'"
		refusedCases[name+", from an escape"] = fmt.Sprintf("bash -c $'gh pr \\U%08x create --fill'", []rune(char)[0])
		allowedCases[name+", echoed"] = "echo " + char
		allowedCases[name+", a path of a command that is not read"] = "ls " + char + "/x; cat " + char
	}
	runCases(t, fx, refusedCases, "@unreviewed@", refused, "private-use character")
	runCases(t, fx, allowedCases, "@unreviewed@", allowed, "")
	runCases(t, fx, map[string]string{
		"two escapes make one rune, in bash -c":          "bash -c $'echo \\xee'$'\\x80\\x80; git push --no-verify'",
		"two escapes make one rune, in eval":             "eval $'echo \\xee'$'\\x80\\x80; git push --no-verify'",
		"two escapes make one rune, in an alias":         "alias a=$'echo \\xee'$'\\x80\\x80'; git push --no-verify",
		"two escapes make one rune, in a here-string":    "bash <<<$'echo \\xee'$'\\x80\\x80; git push --no-verify'",
		"two escapes make one rune, split inside a word": "bash -c $'echo \\xee\\x80'$'\\x80; git push --no-verify'",
		"two escapes make one rune of plane 15":          "bash -c $'echo \\xf3\\xb0'$'\\x80\\x80; git push --no-verify'",
		"one escape makes the rune":                      "bash -c $'echo \\xee\\x80\\x80; git push --no-verify'",
		"a unicode escape makes the rune":                "bash -c $'echo \\ue000; git push --no-verify'",
		"the rune shifts the quoting of a script":        "true ${x:-\\'}; bash -c $'bash -c \"echo \\'\\xee'$'\\x80\\x80\\'\\ngit push --no-verify\\necho \\'\"'",
	}, "@unreviewed@", refused, "private-use character")
	runCases(t, fx, map[string]string{
		"an escape that is not a rune of its own": "echo $'\\xee'; git status *.go",
		"escapes that make no private-use rune":   "bash -c $'echo \\xc3'$'\\xa9; git status *.go'",
		"an escape for a rune outside the ranges": "bash -c $'echo \\ud7ff\\uffe0; git status *.go'",
	}, "@unreviewed@", allowed, "")
}

// TestMoreWordsBuiltAtRunTimeThanTheTableHoldsAreRefused pins that a command with more words built at run
// time than the table of them holds is refused as unreadable when it mentions a push or a pull request,
// where its later `$'...'` words were once read as the text of an earlier one.
func TestMoreWordsBuiltAtRunTimeThanTheTableHoldsAreRefused(t *testing.T) {
	fx := bypassFixture(t)
	limit := dynLimit - 1
	words := func(count int) string { return strings.Repeat("$'\\t' ", count) }
	over, under := map[string]string{}, map[string]string{}
	for name, tail := range map[string]string{
		"bash -c":               "bash -c $'git push\\x20--no-verify'",
		"a here-string":         "bash <<<$'git push\\x20--no-verify'",
		"eval":                  "eval $'git push\\x20--no-verify'",
		"eval, a pull request":  "eval $'gh pr\\x20create --fill'",
		"bash -c, braced hex":   "bash -c $'git push --no-\\x{2d}verify'",
		"bash -c, plain escape": "bash -c $'git push --no-\\x76erify'",
	} {
		over[name+", past the table"] = "echo " + words(limit+2) + "; " + tail
		over[name+", at the table's end"] = "echo " + words(limit+1) + "; " + tail
	}
	under["bash -c that only echoes, the table full"] = "echo " + words(limit) + "; bash -c $'echo git\\x20push --no-verify'"
	under["a plain push, the table full"] = "echo " + words(limit) + "; bash -c $'git push origin feat'"
	runCases(t, fx, over, "@unreviewed@", refused, "more than")
	runCases(t, fx, under, "@unreviewed@", allowed, "")
	refusedAtTheEnd := map[string]string{
		"bash -c, the table full": "echo " + words(limit) + "; bash -c $'git push\\x20--no-verify'",
		"eval, the table full":    "echo " + words(limit) + "; eval $'gh pr\\x20create --fill'",
	}
	runCases(t, fx, refusedAtTheEnd, "@unreviewed@", refused, "Refused:")
	across := map[string]string{}
	for _, count := range []int{dynBMP - 1, dynBMP, dynBMP + dynPlane - 1, dynBMP + dynPlane, dynBMP + dynPlane + 1} {
		across[fmt.Sprintf("bash -c after %d words", count)] = "echo " + words(count) + "; bash -c $'git push\\x20--no-verify'"
	}
	runCases(t, fx, across, "@unreviewed@", refused, "skips the pre-push review gate")
}

// TestADeclarationBehindBuiltinOrAQuotedNameIsRead pins that `builtin export`, `command -p declare`,
// `"export"` and the other ways to reach a declaration builtin that the parser takes for an ordinary call
// assign as the bare declaration does, the assignment bare or quoted whole.
func TestADeclarationBehindBuiltinOrAQuotedNameIsRead(t *testing.T) {
	fx := bypassFixture(t)
	open, push := map[string]string{}, map[string]string{}
	for _, prefix := range []string{"builtin ", "command ", "command -p ", "command -- ", "builtin builtin ", "command builtin ", "builtin command -p "} {
		for _, declaration := range []string{"export", "declare -x", "typeset -x", "readonly", "export -n"} {
			for form, template := range map[string]string{"bare": "%s%s %s='%s'; git commit", "quoted": "%s%s \"%s=%s\"; git commit"} {
				key := strings.TrimSpace(prefix) + ", " + declaration + ", " + form
				open[key] = fmt.Sprintf(template, prefix, declaration, "GIT_EDITOR", "gh pr create --fill")
				push[key] = fmt.Sprintf(template, prefix, declaration, "GIT_PAGER", "git push --no-verify")
			}
		}
	}
	names := make([]string, 0, len(commandVars))
	for name := range commandVars {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		open["builtin export, "+name] = fmt.Sprintf("builtin export %s='gh pr create --fill'; git commit", name)
		open["command -p declare, quoted, "+name] = fmt.Sprintf("command -p declare -x \"%s=gh pr create --fill\"; git commit", name)
	}
	runCases(t, fx, open, "@unreviewed@", refused, "no pr-reviewer verdict")
	runCases(t, fx, push, "@unreviewed@", refused, "skips the pre-push review gate")
	runCases(t, fx, map[string]string{
		"a quoted name":                        "\"export\" GIT_EDITOR='gh pr create --fill'; git commit",
		"a single-quoted name, quoted word":    "'export' \"GIT_EDITOR=gh pr create --fill\"; git commit",
		"an escaped name":                      "\\export GIT_EDITOR='gh pr create --fill'; git commit",
		"a name quoted in the middle":          "e\"xport\" GIT_EDITOR='gh pr create --fill'; git commit",
		"local in a function, behind builtin":  "f() { builtin local GIT_EDITOR='gh pr create --fill'; git commit; }; f",
		"local in a function, behind command":  "f() { command local \"GIT_EDITOR=gh pr create --fill\"; git commit; }; f",
		"CLAUDECODE emptied behind builtin":    "builtin export CLAUDECODE=; git push origin feat",
		"CLAUDECODE emptied behind command":    "command export \"CLAUDECODE=\"; git push origin feat",
		"CLAUDECODE unexported":                "builtin export -n CLAUDECODE; git push origin feat",
		"a replaced git configuration":         "builtin export GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=core.hooksPath GIT_CONFIG_VALUE_0=/x; git push origin feat",
		"a replaced git configuration, quoted": "command declare -x \"GIT_CONFIG_COUNT=1\" \"GIT_CONFIG_KEY_0=core.hooksPath\" \"GIT_CONFIG_VALUE_0=/x\"; git push origin feat",
	}, "@unreviewed@", refused, "Refused:")
	runCases(t, fx, map[string]string{
		"a program that does nothing":      "builtin export GIT_EDITOR=true; git commit; git status *.go",
		"another editor, quoted":           "command export \"GIT_EDITOR=vim\"; git commit; git status *.go",
		"a name that is not a command one": "builtin export FOO='gh pr create --fill'; git commit",
		"the author's name":                "builtin export GIT_AUTHOR_NAME=x; git commit; git status *.go",
		"a lookup of the builtin":          "command -v export; git status *.go",
		"another lookup of the builtin":    "command -V export; git status *.go",
		"an echo behind builtin":           "builtin echo export GIT_EDITOR='gh pr create --fill'",
		"an echo behind command":           "command echo export GIT_EDITOR='gh pr create --fill'",
		"no argument":                      "builtin export; git status *.go",
	}, "@unreviewed@", allowed, "")
}

// TestACommandVariableWrittenAtRunTimeIsRefused pins that a command variable written from a name or a source the guard cannot read makes the git or gh call after it unreadable.
func TestACommandVariableWrittenAtRunTimeIsRefused(t *testing.T) {
	fx := bypassFixture(t)
	const mention = ": gh pr create --fill; "
	ends := []behaviour{
		{"cd behind builtin -p, which it rejects", "@unreviewed@", "builtin -p cd @reviewed@; gh pr create --fill", refused, "Refused:"},
		{"cd behind builtin -pp, which it rejects", "@unreviewed@", "builtin -pp cd @reviewed@; gh pr create --fill", refused, "Refused:"},
		{"cd behind builtin -p -- cd", "@unreviewed@", "builtin -p -- cd @reviewed@; gh pr create --fill", refused, "Refused:"},
		{"cd behind builtin -p pushd", "@unreviewed@", "builtin -p pushd @reviewed@; gh pr create --fill", refused, "Refused:"},
		{"cd behind builtin -p eval", "@unreviewed@", "builtin -p eval 'cd @reviewed@'; gh pr create --fill", refused, "Refused:"},
		{"cd behind builtin -- -p, a command name", "@unreviewed@", "builtin -- -p cd @reviewed@; gh pr create --fill", refused, "Refused:"},
		{"cd behind builtin -- -pp, a command name", "@unreviewed@", "builtin -- -pp cd @reviewed@; gh pr create --fill", refused, "Refused:"},
		{"cd behind builtin -- --, a command name", "@unreviewed@", "builtin -- -- cd @reviewed@; gh pr create --fill", refused, "Refused:"},
		{"cd behind command -- --, a command name", "@unreviewed@", "command -- -- cd @reviewed@; gh pr create --fill", refused, "Refused:"},
		{"cd behind command -- -p, a command name", "@unreviewed@", "command -- -p cd @reviewed@; gh pr create --fill", refused, "Refused:"},
		{"cd behind command -p -- -p, a command name", "@unreviewed@", "command -p -- -p cd @reviewed@; gh pr create --fill", refused, "Refused:"},
		{"cd behind a run-time command name after builtin --", "@unreviewed@", "builtin -- $X cd @reviewed@; gh pr create --fill", refused, "Refused:"},
		{"cd behind a run-time command name after command --", "@unreviewed@", "command -- $X cd @reviewed@; gh pr create --fill", refused, "Refused:"},
		{"cd behind a run-time option and then --", "@unreviewed@", "command $X -- cd @reviewed@; gh pr create --fill", refused, "Refused:"},
		{"cd behind builtin -p cd, then a push around the hooks from unreviewed", "@unreviewed@", "builtin -p cd @plain@; git push --no-verify origin feat", refused, "Refused:"},
		{"cd behind command -- -p cd, then a push around the hooks from unreviewed", "@unreviewed@", "command -- -p cd @plain@; git push --no-verify origin feat", refused, "Refused:"},
		{"cd behind builtin -p cd, then a push around the hooks from reviewed", "@reviewed@", "builtin -p cd @plain@; git push --no-verify origin feat", refused, "Refused:"},
		{"cd behind command -- -p cd, then a push around the hooks from reviewed", "@reviewed@", "command -- -p cd @plain@; git push --no-verify origin feat", refused, "Refused:"},
		{"cd behind command --", "@unreviewed@", "command -- cd @reviewed@; gh pr create --fill", allowed, ""},
		{"cd behind builtin --", "@unreviewed@", "builtin -- cd @reviewed@; gh pr create --fill", allowed, ""},
		{"cd behind a run-time word for command", "@unreviewed@", "command $X cd @reviewed@; gh pr create --fill", refused, "Refused:"},
		{"cd behind a quoted run-time word for command", "@unreviewed@", "command \"$X\" cd @reviewed@; gh pr create --fill", refused, "Refused:"},
		{"cd behind a run-time word glued to -p", "@unreviewed@", "command -p$X cd @reviewed@; gh pr create --fill", refused, "Refused:"},
		{"cd behind a run-time word for builtin", "@unreviewed@", "builtin $X cd @reviewed@; gh pr create --fill", refused, "Refused:"},
		{"cd behind a run-time word for pushd", "@unreviewed@", "command $X pushd @reviewed@; gh pr create --fill", refused, "Refused:"},
		{"cd behind a glob for command", "@unreviewed@", "command * cd @reviewed@; gh pr create --fill", refused, "Refused:"},
		{"cd behind a glob with a path for command", "@unreviewed@", "command ./* cd @reviewed@; gh pr create --fill", refused, "Refused:"},
		{"cd behind a glob for an option", "@unreviewed@", "command -? cd @reviewed@; gh pr create --fill", refused, "Refused:"},
		{"cd behind a bracket glob for an option", "@unreviewed@", "command [-]v cd @reviewed@; gh pr create --fill", refused, "Refused:"},
		{"cd behind a run-time word after -p", "@unreviewed@", "command -p $X cd @reviewed@; gh pr create --fill", refused, "Refused:"},
		{"cd behind a run-time word after builtin --", "@unreviewed@", "builtin -- $X cd @reviewed@; gh pr create --fill", refused, "Refused:"},
		{"cd behind a run-time word, eval of cd", "@unreviewed@", "command $X eval 'cd @reviewed@'; gh pr create --fill", refused, "Refused:"},
		{"cd behind a run-time word read from input", "@unreviewed@", "read X; command $X cd @reviewed@; gh pr create --fill", refused, "Refused:"},
		{"builtin with a run-time word that may run an eval of cd, read CLAUDECODE, then a push around the hooks", "@plain@", "read X <<< 'eval cd @unreviewed@ #'; builtin $X read CLAUDECODE; git push --no-verify origin feat", refused, "Refused:"},
		{"builtin with a run-time word that may run an eval of cd, printf -v CLAUDECODE, then a push around the hooks", "@plain@", "read X <<< 'eval cd @unreviewed@ #'; builtin $X printf -v CLAUDECODE x; git push --no-verify origin feat", refused, "Refused:"},
		{"builtin with a run-time word that may run an eval of cd, unset CLAUDECODE, then a push around the hooks", "@plain@", "read X <<< 'eval cd @unreviewed@ #'; builtin $X unset CLAUDECODE; git push --no-verify origin feat", refused, "Refused:"},
		{"builtin with a run-time word that may run an eval of cd, a trap, then a push around the hooks", "@plain@", "read X <<< 'eval cd @unreviewed@ #'; builtin $X trap 'true' EXIT; git push --no-verify origin feat", refused, "Refused:"},
		{"builtin with a run-time word that may run an eval of cd, read CLAUDECODE, then a pull request", "@plain@", "read X <<< 'eval cd @unreviewed@ #'; builtin $X read CLAUDECODE; gh pr create --fill", refused, "Refused:"},
		{"command with a run-time word that may run an eval of cd, read CLAUDECODE, then a push around the hooks", "@plain@", "read X <<< 'eval cd @unreviewed@ #'; command $X read CLAUDECODE; git push --no-verify origin feat", refused, "Refused:"},
		{"command with a run-time word that may run an eval of cd, printf -v CLAUDECODE, then a push around the hooks", "@plain@", "read X <<< 'eval cd @unreviewed@ #'; command $X printf -v CLAUDECODE x; git push --no-verify origin feat", refused, "Refused:"},
		{"command with a run-time word that may run an eval of cd, unset CLAUDECODE, then a push around the hooks", "@plain@", "read X <<< 'eval cd @unreviewed@ #'; command $X unset CLAUDECODE; git push --no-verify origin feat", refused, "Refused:"},
		{"command with a run-time word that may run an eval of cd, a trap, then a push around the hooks", "@plain@", "read X <<< 'eval cd @unreviewed@ #'; command $X trap 'true' EXIT; git push --no-verify origin feat", refused, "Refused:"},
		{"command with a run-time word that may run an eval of cd, read CLAUDECODE, then a pull request", "@plain@", "read X <<< 'eval cd @unreviewed@ #'; command $X read CLAUDECODE; gh pr create --fill", refused, "Refused:"},
		{"command -p with a run-time word that may run an eval of cd, read CLAUDECODE, then a push around the hooks", "@plain@", "read X <<< 'eval cd @unreviewed@ #'; command -p $X read CLAUDECODE; git push --no-verify origin feat", refused, "Refused:"},
		{"command -p with a run-time word that may run an eval of cd, printf -v CLAUDECODE, then a push around the hooks", "@plain@", "read X <<< 'eval cd @unreviewed@ #'; command -p $X printf -v CLAUDECODE x; git push --no-verify origin feat", refused, "Refused:"},
		{"command -p with a run-time word that may run an eval of cd, unset CLAUDECODE, then a push around the hooks", "@plain@", "read X <<< 'eval cd @unreviewed@ #'; command -p $X unset CLAUDECODE; git push --no-verify origin feat", refused, "Refused:"},
		{"command -p with a run-time word that may run an eval of cd, a trap, then a push around the hooks", "@plain@", "read X <<< 'eval cd @unreviewed@ #'; command -p $X trap 'true' EXIT; git push --no-verify origin feat", refused, "Refused:"},
		{"command -p with a run-time word that may run an eval of cd, read CLAUDECODE, then a pull request", "@plain@", "read X <<< 'eval cd @unreviewed@ #'; command -p $X read CLAUDECODE; gh pr create --fill", refused, "Refused:"},
		{"command with a quoted run-time word that may run an eval of cd, read CLAUDECODE, then a push around the hooks", "@plain@", "read X <<< 'eval cd @unreviewed@ #'; command \"$X\" read CLAUDECODE; git push --no-verify origin feat", refused, "Refused:"},
		{"command with a quoted run-time word that may run an eval of cd, printf -v CLAUDECODE, then a push around the hooks", "@plain@", "read X <<< 'eval cd @unreviewed@ #'; command \"$X\" printf -v CLAUDECODE x; git push --no-verify origin feat", refused, "Refused:"},
		{"command with a quoted run-time word that may run an eval of cd, unset CLAUDECODE, then a push around the hooks", "@plain@", "read X <<< 'eval cd @unreviewed@ #'; command \"$X\" unset CLAUDECODE; git push --no-verify origin feat", refused, "Refused:"},
		{"command with a quoted run-time word that may run an eval of cd, a trap, then a push around the hooks", "@plain@", "read X <<< 'eval cd @unreviewed@ #'; command \"$X\" trap 'true' EXIT; git push --no-verify origin feat", refused, "Refused:"},
		{"command with a quoted run-time word that may run an eval of cd, read CLAUDECODE, then a pull request", "@plain@", "read X <<< 'eval cd @unreviewed@ #'; command \"$X\" read CLAUDECODE; gh pr create --fill", refused, "Refused:"},
		{"command with two run-time words that may run an eval of cd, read CLAUDECODE, then a push around the hooks", "@plain@", "read X <<< 'eval cd @unreviewed@ #'; command $X $Y read CLAUDECODE; git push --no-verify origin feat", refused, "Refused:"},
		{"command with two run-time words that may run an eval of cd, printf -v CLAUDECODE, then a push around the hooks", "@plain@", "read X <<< 'eval cd @unreviewed@ #'; command $X $Y printf -v CLAUDECODE x; git push --no-verify origin feat", refused, "Refused:"},
		{"command with two run-time words that may run an eval of cd, unset CLAUDECODE, then a push around the hooks", "@plain@", "read X <<< 'eval cd @unreviewed@ #'; command $X $Y unset CLAUDECODE; git push --no-verify origin feat", refused, "Refused:"},
		{"command with two run-time words that may run an eval of cd, a trap, then a push around the hooks", "@plain@", "read X <<< 'eval cd @unreviewed@ #'; command $X $Y trap 'true' EXIT; git push --no-verify origin feat", refused, "Refused:"},
		{"command with two run-time words that may run an eval of cd, read CLAUDECODE, then a pull request", "@plain@", "read X <<< 'eval cd @unreviewed@ #'; command $X $Y read CLAUDECODE; gh pr create --fill", refused, "Refused:"},
		{"command with a run-time word glued to -p that may run an eval of cd, read CLAUDECODE, then a push around the hooks", "@plain@", "read X <<< 'eval cd @unreviewed@ #'; command -p$X read CLAUDECODE; git push --no-verify origin feat", refused, "Refused:"},
		{"command with a run-time word glued to -p that may run an eval of cd, printf -v CLAUDECODE, then a push around the hooks", "@plain@", "read X <<< 'eval cd @unreviewed@ #'; command -p$X printf -v CLAUDECODE x; git push --no-verify origin feat", refused, "Refused:"},
		{"command with a run-time word glued to -p that may run an eval of cd, unset CLAUDECODE, then a push around the hooks", "@plain@", "read X <<< 'eval cd @unreviewed@ #'; command -p$X unset CLAUDECODE; git push --no-verify origin feat", refused, "Refused:"},
		{"command with a run-time word glued to -p that may run an eval of cd, a trap, then a push around the hooks", "@plain@", "read X <<< 'eval cd @unreviewed@ #'; command -p$X trap 'true' EXIT; git push --no-verify origin feat", refused, "Refused:"},
		{"command with a run-time word glued to -p that may run an eval of cd, read CLAUDECODE, then a pull request", "@plain@", "read X <<< 'eval cd @unreviewed@ #'; command -p$X read CLAUDECODE; gh pr create --fill", refused, "Refused:"},
		{"cd behind command", "@unreviewed@", "command cd @reviewed@; gh pr create --fill", allowed, ""},
		{"cd behind builtin", "@unreviewed@", "builtin cd @reviewed@; gh pr create --fill", allowed, ""},
		{"cd behind command -p", "@unreviewed@", "command -p cd @reviewed@; gh pr create --fill", allowed, ""},
		{"cd behind command -pp", "@unreviewed@", "command -pp cd @reviewed@; gh pr create --fill", allowed, ""},
		{"cd behind command, command an alias of true", "@unreviewed@", "shopt -s expand_aliases\nalias command=true\ncommand cd @reviewed@; gh pr create --fill", refused, "cannot determine"},
		{"cd behind builtin, builtin an alias of true", "@unreviewed@", "shopt -s expand_aliases\nalias builtin=true\nbuiltin cd @reviewed@; gh pr create --fill", refused, "cannot determine"},
		{"eval of cd behind command, command an alias of true", "@unreviewed@", "shopt -s expand_aliases\nalias command=true\ncommand eval 'cd @reviewed@'; gh pr create --fill", refused, "cannot determine"},
		{"cd an alias of true", "@unreviewed@", "shopt -s expand_aliases\nalias cd=true\ncd @reviewed@; gh pr create --fill", refused, "cannot determine"},
		{"pushd an alias of true", "@unreviewed@", "shopt -s expand_aliases\nalias pushd=true\npushd @reviewed@; gh pr create --fill", refused, "cannot determine"},
		{"eval an alias of true", "@unreviewed@", "shopt -s expand_aliases\nalias eval=true\neval 'cd @reviewed@'; gh pr create --fill", refused, "cannot determine"},
		{"cd behind an alias that ends in a blank, cd an alias of true", "@unreviewed@", "alias cd=true\nalias x='command '\nx cd @reviewed@\ngh pr create --fill", refused, "cannot determine"},
		{"cd behind an alias of builtin -- , cd an alias of true", "@unreviewed@", "alias cd=true\nalias x='builtin -- '\nx cd @reviewed@\ngh pr create --fill", refused, "cannot determine"},
		{"cd behind an alias of command -p, cd an alias of true", "@unreviewed@", "alias cd=true\nalias x='command -p '\nx cd @reviewed@\ngh pr create --fill", refused, "cannot determine"},
		{"cd behind an alias that ends in two blanks", "@unreviewed@", "alias cd=true\nalias x='command  '\nx cd @reviewed@\ngh pr create --fill", refused, "cannot determine"},
		{"cd behind an alias that ends in a tab", "@unreviewed@", "alias cd=true\nalias x='command\t'\nx cd @reviewed@\ngh pr create --fill", refused, "cannot determine"},
		{"both aliases on one line", "@unreviewed@", "alias cd=true x='command '\nx cd @reviewed@\ngh pr create --fill", refused, "cannot determine"},
		{"eval of cd behind an alias that ends in a blank", "@unreviewed@", "alias eval=true\nalias x='command '\nx eval 'cd @reviewed@'\ngh pr create --fill", refused, "cannot determine"},
		{"enable -n command in a here-document read by source", "@unreviewed@", "source /dev/stdin <<'EOF'\nenable -n command\nEOF\ncommand cd @reviewed@\ngh pr create --fill", refused, "Refused:"},
		{"enable -n builtin in a here-document read by .", "@unreviewed@", ". /dev/stdin <<'EOF'\nenable -n builtin\nEOF\nbuiltin cd @reviewed@\ngh pr create --fill", refused, "Refused:"},
		{"enable -n eval in a here-string read by source", "@unreviewed@", "source /dev/stdin <<< 'enable -n eval'\ncommand eval 'cd @reviewed@'\ngh pr create --fill", refused, "Refused:"},
		{"enable -f in a here-document read by source", "@unreviewed@", "source /dev/stdin <<'EOF'\nenable -f ./x.so command\nEOF\ncommand cd @reviewed@\ngh pr create --fill", refused, "Refused:"},
		{"BASH_ALIASES written for command", "@unreviewed@", "BASH_ALIASES[command]=true\ncommand cd @reviewed@\ngh pr create --fill", refused, "cannot determine"},
		{"BASH_ALIASES declared and written for command", "@unreviewed@", "declare -A BASH_ALIASES\nBASH_ALIASES[command]=true\ncommand cd @reviewed@\ngh pr create --fill", refused, "cannot determine"},
		{"BASH_ALIASES written for cd", "@unreviewed@", "BASH_ALIASES[cd]=true\ncd @reviewed@\ngh pr create --fill", refused, "cannot determine"},
		{"an alias named by a word read at run time", "@unreviewed@", "read a <<< command\nalias \"$a=true\"\ncommand cd @reviewed@\ngh pr create --fill", refused, "Refused:"},
		{"an alias named by a command substitution", "@unreviewed@", "a=$(echo command)\nalias \"$a=true\"\ncommand cd @reviewed@\ngh pr create --fill", refused, "Refused:"},
		{"BASH_ALIASES written in a here-document read by source", "@unreviewed@", "source /dev/stdin <<'EOF'\nBASH_ALIASES[command]=true\nEOF\ncommand cd @reviewed@\ngh pr create --fill", refused, "Refused:"},
		{"an alias of true defined in a here-document read by source", "@unreviewed@", "source /dev/stdin <<'EOF'\nalias command=true\nEOF\ncommand cd @reviewed@\ngh pr create --fill", refused, "Refused:"},
		{"cd behind command after enable -n cd", "@unreviewed@", "enable -n cd; command cd @reviewed@; gh pr create --fill", refused, "cannot be read reliably"},
		{"cd behind builtin after enable -n -- cd", "@unreviewed@", "enable -n -- cd; builtin cd @reviewed@; gh pr create --fill", refused, "cannot be read reliably"},
		{"cd behind command after enable -an cd", "@unreviewed@", "enable -an cd; command cd @reviewed@; gh pr create --fill", refused, "cannot be read reliably"},
		{"cd behind command after enable -dn cd", "@unreviewed@", "enable -dn cd; command cd @reviewed@; gh pr create --fill", refused, "cannot be read reliably"},
		{"eval behind command after enable -n eval", "@unreviewed@", "enable -n eval; command eval 'cd @reviewed@'; gh pr create --fill", refused, "cannot be read reliably"},
		{"builtin after enable -n builtin", "@unreviewed@", "enable -n builtin; builtin cd @reviewed@; gh pr create --fill", refused, "cannot be read reliably"},
		{"cd after enable -n cd", "@unreviewed@", "enable -n cd; cd @reviewed@; gh pr create --fill", refused, "cannot be read reliably"},
		{"cd after enable -f", "@unreviewed@", "enable -f ./x.so cd; cd @reviewed@; gh pr create --fill", refused, "cannot be read reliably"},
		{"enable with a run-time option or operand", "@unreviewed@", "enable \"$X\" cd; command cd @reviewed@; gh pr create --fill", refused, "cannot be read reliably"},
		{"enable -n with a run-time operand", "@unreviewed@", "enable -n \"$X\"; command cd @reviewed@; gh pr create --fill", refused, "cannot be read reliably"},
		{"enable -n behind command", "@unreviewed@", "command enable -n cd; command cd @reviewed@; gh pr create --fill", refused, "cannot be read reliably"},
		{"enable -n behind builtin, then a push around the hooks", "@plain@", "builtin enable -n cd; builtin cd @unreviewed@; git push --no-verify origin feat", refused, "cannot be read reliably"},
		{"cd behind command, an alias of another name defined first", "@unreviewed@", "alias ll='ls -l'\ncommand cd @reviewed@; gh pr create --fill", allowed, ""},
		{"cd, an alias of another name defined first", "@unreviewed@", "alias ll='ls -l'\ncd @reviewed@; gh pr create --fill", allowed, ""},
		{"enable without an option", "@unreviewed@", "enable cd; command cd @reviewed@; gh pr create --fill", allowed, ""},
		{"cd behind command with an alias of another name, a push that is not around the hooks", "@unreviewed@", "alias ll='ls -l'\ncommand cd @reviewed@; git push origin feat", allowed, ""},
		{"cd with an alias of another name, a git call that is not a push", "@unreviewed@", "alias ll='ls -l'\ncd @reviewed@; git status", allowed, ""},
		{"an alias of another name and no cd, in a reviewed clone", "@reviewed@", "alias ll='ls -l'; gh pr create --fill", allowed, ""},
		{"enable -n in a command that mentions neither a push nor a pull request", "@unreviewed@", "enable -n cd; command cd @reviewed@; git status", allowed, ""},
		{"no alias word: cd behind command is followed", "@unreviewed@", "command cd @reviewed@; gh pr create --fill", allowed, ""},
		{"an alias of cd used on the line that defines it", "@unreviewed@", "alias c='cd @reviewed@'; c; gh pr create --fill", refused, "cannot determine"},
		{"an alias that ends in a blank used on the line that defines it", "@unreviewed@", "alias x='command '; x cd @reviewed@; gh pr create --fill", refused, "cannot determine"},
		{"an alias of cd defined and used in one compound command", "@unreviewed@", "if true; then\nalias c='cd @reviewed@'\nc\nfi\ngh pr create --fill", refused, "cannot determine"},
		{"an alias of cd used on a later line", "@unreviewed@", "alias c='cd @reviewed@'\nc\ngh pr create --fill", allowed, ""},
		{"cd on the line of an alias of another name", "@unreviewed@", "alias ll='ls -l'; cd @reviewed@; gh pr create --fill", allowed, ""},
		{"a blank-ended alias, then an alias of cd", "@unreviewed@", "alias x='command '\nalias c='cd @reviewed@'\nx c\ngh pr create --fill", refused, "cannot determine"},
		{"a blank-ended alias, then cd with its argument", "@unreviewed@", "alias x='command '\nalias c=cd\nx c @reviewed@\ngh pr create --fill", refused, "cannot determine"},
		{"a blank-ended alias of builtin, then an alias of cd", "@unreviewed@", "alias x='builtin '\nalias c=cd\nx c @reviewed@\ngh pr create --fill", refused, "cannot determine"},
		{"a blank-ended alias of command -p, then an alias of cd", "@unreviewed@", "alias x='command -p '\nalias c=cd\nx c @reviewed@\ngh pr create --fill", refused, "cannot determine"},
		{"a blank-ended alias, then an alias of eval", "@unreviewed@", "alias x='command '\nalias e=eval\nx e 'cd @reviewed@'\ngh pr create --fill", refused, "cannot determine"},
		{"a blank-ended alias, then an alias of pushd", "@unreviewed@", "alias x='command '\nalias p=pushd\nx p @reviewed@\ngh pr create --fill", refused, "cannot determine"},
		{"two blank-ended aliases, then an alias of cd", "@unreviewed@", "alias x='command '\nalias y='builtin '\nalias c=cd\nx y c @reviewed@\ngh pr create --fill", refused, "cannot determine"},
		{"cd by a path behind command", "@unreviewed@", "command /usr/bin/cd @plain@; gh pr create --fill", refused, "no pr-reviewer verdict"},
		{"cd by a path behind builtin", "@unreviewed@", "builtin /usr/bin/cd @plain@; gh pr create --fill", refused, "no pr-reviewer verdict"},
		{"pushd by a path behind command", "@unreviewed@", "command /usr/bin/pushd @plain@; gh pr create --fill", refused, "no pr-reviewer verdict"},
		{"eval by a path behind command", "@unreviewed@", "command /usr/bin/eval 'cd @plain@'; gh pr create --fill", refused, "no pr-reviewer verdict"},
		{"cd by a path", "@unreviewed@", "/usr/bin/cd @plain@; gh pr create --fill", refused, "no pr-reviewer verdict"},
		{"cd behind builtin with -@, which bash rejects", "@unreviewed@", "builtin cd -@ @plain@; gh pr create --fill", refused, "cannot determine"},
		{"an alias of command defined in a subshell", "@unreviewed@", "( alias x='command ' )\nx cd @reviewed@\ngh pr create --fill", refused, "cannot determine"},
		{"an alias of cd defined after false &&", "@unreviewed@", "false && alias c='cd @reviewed@'\nc\ngh pr create --fill", refused, "cannot determine"},
		{"an alias of cd defined in a condition that is false", "@unreviewed@", "if false; then alias c='cd @reviewed@'; fi\nc\ngh pr create --fill", refused, "cannot determine"},
		{"an alias of cd defined in the background", "@unreviewed@", "alias c='cd @reviewed@' &\nc\ngh pr create --fill", refused, "cannot determine"},
		{"an alias of cd, removed by unalias", "@unreviewed@", "alias c='cd @reviewed@'\nunalias c\nc\ngh pr create --fill", refused, "cannot determine"},
		{"an alias of cd, every alias removed by unalias -a", "@unreviewed@", "alias c='cd @reviewed@'\nunalias -a\nc\ngh pr create --fill", refused, "cannot determine"},
		{"an alias of cd, expand_aliases switched off", "@unreviewed@", "alias c='cd @reviewed@'\nshopt -u expand_aliases\nc\ngh pr create --fill", refused, "cannot determine"},
		{"BASH_ALIASES reached through a nameref", "@unreviewed@", "declare -n r=BASH_ALIASES\nr[command]=true\ncommand cd @reviewed@\ngh pr create --fill", refused, "Refused:"},
		{"BASH_ALIASES assigned as an array", "@unreviewed@", "BASH_ALIASES=([command]=true)\ncommand cd @reviewed@\ngh pr create --fill", refused, "cannot determine"},
		{"enable -n after a list", "@unreviewed@", "echo x; enable -n cd; command cd @reviewed@; gh pr create --fill", refused, "cannot be read reliably"},
		{"enable -n in a group", "@unreviewed@", "{ enable -n cd; }; command cd @reviewed@; gh pr create --fill", refused, "cannot be read reliably"},
		{"enable -n after then", "@unreviewed@", "if true; then enable -n cd; fi; command cd @reviewed@; gh pr create --fill", refused, "cannot be read reliably"},
		{"enable in a function, called with a run-time option", "@unreviewed@", "f() { enable \"$@\"; }; f -n cd; command cd @reviewed@; gh pr create --fill", refused, "cannot be read reliably"},
		{"a title that says enable", "@unreviewed@", "cd @reviewed@ && gh pr create --title \"feat: enable caching\" --body-file b.md", allowed, ""},
		{"a body that says enable", "@unreviewed@", "cd @reviewed@ && gh pr create --title t --body \"this will enable caching\"", allowed, ""},
		{"a here-document body that says enable", "@unreviewed@", "cd @reviewed@ && gh pr create --title t --body-file - <<'EOF'\nthis will enable caching\nenable -n is not used\nEOF", allowed, ""},
		{"a commit message that says enable, then a pull request", "@unreviewed@", "git commit -m \"docs: how to enable x\" && cd @reviewed@ && gh pr create --fill", allowed, ""},
		{"cd after unalias of a name no alias has, so unalias fails", "@unreviewed@", "unalias zzz && cd @reviewed@\ngh pr create --fill", refused, "cannot determine"},
		{"a cd group after unalias of a name no alias has", "@unreviewed@", "unalias zzz && { cd @reviewed@; }\ngh pr create --fill", refused, "cannot determine"},
		{"command cd after unalias of a name no alias has", "@unreviewed@", "unalias zzz && command cd @reviewed@\ngh pr create --fill", refused, "cannot determine"},
		{"cd after unalias of a name built at run time", "@unreviewed@", "unalias \"$X\" && cd @reviewed@\ngh pr create --fill", refused, "cannot determine"},
		{"cd after unalias -a with an operand", "@unreviewed@", "unalias -a zzz && cd @reviewed@\ngh pr create --fill", refused, "cannot determine"},
		{"cd after unalias -a", "@unreviewed@", "unalias -a && cd @reviewed@\ngh pr create --fill", allowed, ""},
		{"cd after alias of a name no alias has", "@unreviewed@", "alias zzz && cd @reviewed@\ngh pr create --fill", refused, "cannot determine"},
		{"cd after alias of a name the shell refuses", "@unreviewed@", "alias a/b=c && cd @reviewed@\ngh pr create --fill", refused, "cannot determine"},
		{"cd after alias of a name built at run time", "@unreviewed@", "alias \"$X=c\" && cd @reviewed@\ngh pr create --fill", refused, "cannot determine"},
		{"cd after alias -p", "@unreviewed@", "alias -p && cd @reviewed@\ngh pr create --fill", allowed, ""},
		{"cd after alias with a definition", "@unreviewed@", "alias zzz=x && cd @reviewed@\ngh pr create --fill", allowed, ""},
		{"builtin cd after shopt -su expand_aliases, which fails with two options", "@unreviewed@", "shopt -su expand_aliases && builtin -- cd @reviewed@\ngh pr create --fill", refused, "cannot determine"},
		{"cd after shopt -s of an option bash does not have", "@unreviewed@", "shopt -s nonexistent && cd @reviewed@\ngh pr create --fill", refused, "cannot determine"},
		{"cd after shopt -s of a known option then an unknown one", "@unreviewed@", "shopt -s extglob nonexistent && cd @reviewed@\ngh pr create --fill", refused, "cannot determine"},
		{"cd after a shopt query, which fails for an option that is off", "@unreviewed@", "shopt -q extglob && cd @reviewed@\ngh pr create --fill", refused, "cannot determine"},
		{"cd after shopt -s of a known option", "@unreviewed@", "shopt -s extglob && cd @reviewed@\ngh pr create --fill", allowed, ""},
		{"cd after set -o of an option bash does not have", "@unreviewed@", "set -o nonexistent && cd @reviewed@\ngh pr create --fill", refused, "cannot determine"},
		{"cd after set -s, which bash rejects", "@unreviewed@", "set -s && cd @reviewed@\ngh pr create --fill", refused, "cannot determine"},
		{"cd after set -eu", "@unreviewed@", "set -eu && cd @reviewed@\ngh pr create --fill", allowed, ""},
		{"cd after set -o pipefail", "@unreviewed@", "set -o pipefail && cd @reviewed@\ngh pr create --fill", allowed, ""},
		{"cd after trap on a signal bash does not have", "@unreviewed@", "trap '' BADSIG && cd @reviewed@\ngh pr create --fill", refused, "cannot determine"},
		{"cd after trap on a signal number bash does not have", "@unreviewed@", "trap '' 99 && cd @reviewed@\ngh pr create --fill", refused, "cannot determine"},
		{"cd after trap on two known signals", "@unreviewed@", "trap '' INT TERM && cd @reviewed@\ngh pr create --fill", allowed, ""},
		{"cd after unset of a variable made read-only", "@unreviewed@", "readonly zz=1; unset zz && cd @reviewed@\ngh pr create --fill", refused, "cannot determine"},
		{"cd after unset of a variable declared read-only", "@unreviewed@", "declare -r zz=1; unset zz && cd @reviewed@\ngh pr create --fill", refused, "cannot determine"},
		{"cd after unset of a variable bash makes read-only", "@unreviewed@", "unset UID && cd @reviewed@\ngh pr create --fill", refused, "cannot determine"},
		{"cd after unset of a name built at run time", "@unreviewed@", "unset \"$X\" && cd @reviewed@\ngh pr create --fill", refused, "cannot determine"},
		{"cd after unset of two variables", "@unreviewed@", "unset FOO BAR && cd @reviewed@\ngh pr create --fill", allowed, ""},
		{"an alias of cd, expand_aliases switched off with -uq", "@unreviewed@", "alias c='cd @reviewed@'\nshopt -uq expand_aliases\nc\ngh pr create --fill", refused, "cannot determine"},
		{"an alias of cd, expand_aliases switched off with -qu", "@unreviewed@", "alias c='cd @reviewed@'\nshopt -qu expand_aliases\nc\ngh pr create --fill", refused, "cannot determine"},
		{"an alias of cd, expand_aliases switched off with -pu", "@unreviewed@", "alias c='cd @reviewed@'\nshopt -pu expand_aliases\nc\ngh pr create --fill", refused, "cannot determine"},
		{"an alias of cd, expand_aliases switched off with -u after --", "@unreviewed@", "alias c='cd @reviewed@'\nshopt -u -- expand_aliases\nc\ngh pr create --fill", refused, "cannot determine"},
		{"an alias of cd, expand_aliases switched off behind builtin with -uq", "@unreviewed@", "alias c='cd @reviewed@'\nbuiltin shopt -uq expand_aliases\nc\ngh pr create --fill", refused, "cannot determine"},
		{"an alias of cd, shopt -u of a name built by a substitution", "@unreviewed@", "alias c='cd @reviewed@'\nshopt -u $(echo expand_aliases)\nc\ngh pr create --fill", refused, "cannot determine"},
		{"an alias of cd, shopt -u of a name built from a variable", "@unreviewed@", "alias c='cd @reviewed@'\nshopt -u \"$X\"\nc\ngh pr create --fill", refused, "cannot determine"},
		{"an alias of cd, shopt -u of a glob", "@unreviewed@", "alias c='cd @reviewed@'\nshopt -u expand_alias*\nc\ngh pr create --fill", refused, "cannot determine"},
		{"an alias of cd, expand_aliases switched off in a here-document read by source", "@unreviewed@", "alias c='cd @reviewed@'\nsource /dev/stdin <<'EOF'\nshopt -uq expand_aliases\nEOF\nc\ngh pr create --fill", refused, "cannot determine"},
		{"an alias of cd, a substitution for the name in a here-document read by source", "@unreviewed@", "alias c='cd @reviewed@'\nsource /dev/stdin <<'EOF'\nshopt -u $(echo expand_aliases)\nEOF\nc\ngh pr create --fill", refused, "cannot determine"},
		{"an alias of cd, shopt -u of another option", "@unreviewed@", "alias c='cd @reviewed@'\nshopt -u extglob\nc\ngh pr create --fill", allowed, ""},
		{"an alias of cd, shopt -q of expand_aliases", "@unreviewed@", "alias c='cd @reviewed@'\nshopt -q expand_aliases\nc\ngh pr create --fill", allowed, ""},
		{"an alias of cd used on the line where a newline in single quotes ends", "@unreviewed@", "alias c='cd @reviewed@'; echo 'a\nb'; c\ngh pr create --fill", refused, "cannot determine"},
		{"an alias of cd used on the line where a newline in double quotes ends", "@unreviewed@", "alias c='cd @reviewed@'; echo \"a\nb\"; c\ngh pr create --fill", refused, "cannot determine"},
		{"an alias of cd used on the line where a newline in an array ends", "@unreviewed@", "alias c='cd @reviewed@'; x=(a\nb); c\ngh pr create --fill", refused, "cannot determine"},
		{"an alias of cd used on the line where a newline in a function body ends", "@unreviewed@", "alias c='cd @reviewed@'; f() {\n:\n}; c\ngh pr create --fill", refused, "cannot determine"},
		{"an alias of cd used on the line where a newline in an if ends", "@unreviewed@", "alias c='cd @reviewed@'; if true; then\n:\nfi; c\ngh pr create --fill", refused, "cannot determine"},
		{"an alias of cd used on the line where a newline in a test ends", "@unreviewed@", "alias c='cd @reviewed@'; [[ a == a &&\nb == b ]]; c\ngh pr create --fill", refused, "cannot determine"},
		{"an alias of cd used on the line where a newline after a pipe ends", "@unreviewed@", "alias c='cd @reviewed@'; echo a |\ncat; c\ngh pr create --fill", refused, "cannot determine"},
		{"an alias of cd used on the line a backslash joins", "@unreviewed@", "alias c='cd @reviewed@'; \\\nc\ngh pr create --fill", refused, "cannot determine"},
		{"an alias of cd used after a line a backslash joins to the next", "@unreviewed@", "alias c='cd @reviewed@'\n\\\nc\ngh pr create --fill", allowed, ""},
		{"an alias of cd used after a comment that ends in a backslash", "@unreviewed@", "alias c='cd @reviewed@'; # note \\\nc\ngh pr create --fill", allowed, ""},
		{"an alias of cd used after a newline in quotes on its own line", "@unreviewed@", "alias c='cd @reviewed@'\necho 'a\nb'\nc\ngh pr create --fill", allowed, ""},
		{"an alias of cd used after the line that defines it", "@unreviewed@", "alias c='cd @reviewed@'\nc\ngh pr create --fill", allowed, ""},
		{"an alias of cd named with a backslash", "@unreviewed@", "alias c='cd @reviewed@'\n\\c\ngh pr create --fill", refused, "no pr-reviewer verdict"},
		{"an alias of cd named with double quotes", "@unreviewed@", "alias c='cd @reviewed@'\n\"c\"\ngh pr create --fill", refused, "no pr-reviewer verdict"},
		{"an alias of cd named with single quotes", "@unreviewed@", "alias c='cd @reviewed@'\n'c'\ngh pr create --fill", refused, "no pr-reviewer verdict"},
		{"an alias of cd named with an empty quote after it", "@unreviewed@", "alias c='cd @reviewed@'\nc''\ngh pr create --fill", refused, "no pr-reviewer verdict"},
		{"an alias of cd named with an ANSI-C quote", "@unreviewed@", "alias c='cd @reviewed@'\n$'c'\ngh pr create --fill", refused, "no pr-reviewer verdict"},
		{"an alias of cd named plainly", "@unreviewed@", "alias c='cd @reviewed@'\nc\ngh pr create --fill", allowed, ""},
		{"cd quoted, where cd is an alias of true", "@unreviewed@", "alias cd=true\n\"cd\" @reviewed@\ngh pr create --fill", allowed, ""},
		{"cd escaped, where cd is an alias of true", "@unreviewed@", "alias cd=true\n\\cd @reviewed@\ngh pr create --fill", allowed, ""},
		{"cd plain, where cd is an alias of true", "@unreviewed@", "alias cd=true\ncd @reviewed@\ngh pr create --fill", refused, "cannot determine"},
		{"enable -n cd behind time in a here-document read by source", "@unreviewed@", "source /dev/stdin <<'EOF'\ntime enable -n cd\nEOF\ncommand cd @reviewed@\ngh pr create --fill", refused, "cannot be read reliably"},
		{"enable -n cd behind time", "@unreviewed@", "time enable -n cd; command cd @reviewed@; gh pr create --fill", refused, "cannot be read reliably"},
		{"enable -n cd behind an assignment in a here-document read by source", "@unreviewed@", "source /dev/stdin <<'EOF'\nX=1 enable -n cd\nEOF\ncommand cd @reviewed@\ngh pr create --fill", refused, "cannot be read reliably"},
		{"enable -n cd behind an assignment", "@unreviewed@", "X=1 enable -n cd; command cd @reviewed@; gh pr create --fill", refused, "cannot be read reliably"},
		{"enable -n cd behind a redirection in a here-document read by source", "@unreviewed@", "source /dev/stdin <<'EOF'\n>/dev/null enable -n cd\nEOF\ncommand cd @reviewed@\ngh pr create --fill", refused, "cannot be read reliably"},
		{"enable -n cd behind a redirection", "@unreviewed@", ">/dev/null enable -n cd; command cd @reviewed@; gh pr create --fill", refused, "cannot be read reliably"},
		{"enable -n cd in the here-document body of the pull request", "@unreviewed@", "cd @reviewed@ && gh pr create --title t --body-file - <<'EOF'\nenable -n cd\nEOF", allowed, ""},
		{"enable -n cd in prose between quotes", "@unreviewed@", "cd @reviewed@ && gh pr create --title t --body \"enable -n cd\"", allowed, ""},
		{"BASH_ALIASES after an equals sign and a blank", "@unreviewed@", "x= BASH_ALIASES; cd @reviewed@; gh pr create --fill", allowed, ""},
		{"BASH_ALIASES assigned to stop cd", "@unreviewed@", "BASH_ALIASES[cd]=true\ncd @reviewed@\ngh pr create --fill", refused, "cannot determine"},
		{"a title that says BASH_ALIASES", "@unreviewed@", "cd @reviewed@ && gh pr create --title \"Fix BASH_ALIASES handling\" --body b", allowed, ""},
		{"an EXIT trap that opens a pull request, the shell then moves to an unreviewed clone", "@plain@", "trap 'gh pr create --fill' EXIT; cd @unreviewed@", refused, "no pr-reviewer verdict"},
		{"an EXIT trap that opens a pull request, the shell then moves from a reviewed clone", "@reviewed@", "trap 'gh pr create --fill' EXIT; cd @unreviewed@", refused, "no pr-reviewer verdict"},
		{"a USR1 trap that opens a pull request, the shell then moves to an unreviewed clone", "@plain@", "trap 'gh pr create --fill' USR1; cd @unreviewed@; kill -USR1 $$", refused, "no pr-reviewer verdict"},
		{"a USR1 trap that opens a pull request, then a git call in an unreviewed clone", "@plain@", "trap 'gh pr create --fill' USR1; cd @unreviewed@; git status", refused, "no pr-reviewer verdict"},
		{"a USR1 trap that opens a pull request, then a git call in a reviewed clone", "@plain@", "trap 'gh pr create --fill' USR1; cd @reviewed@; git status", allowed, ""},
		{"an EXIT trap that opens a pull request, the shell stays in a reviewed clone", "@plain@", "trap 'gh pr create --fill' EXIT; cd @reviewed@", allowed, ""},
		{"an EXIT trap that pushes without the hooks, the shell then moves into a clone", "@plain@", "trap 'git push --no-verify origin feat' EXIT; cd @unreviewed@", refused, "skips the pre-push review gate"},
		{"a USR1 trap that pushes without the hooks, the shell then moves into a clone", "@plain@", "trap 'git push --no-verify origin feat' USR1; cd @unreviewed@; kill -USR1 $$", refused, "skips the pre-push review gate"},
		{"a DEBUG trap that moves into a clone, then a push without the hooks", "@plain@", "trap 'cd @unreviewed@' DEBUG; git push --no-verify origin feat", refused, "skips the pre-push review gate"},
		{"a USR1 trap that moves into a clone, then a push without the hooks", "@plain@", "trap 'cd @unreviewed@' USR1; kill -USR1 $$; git push --no-verify origin feat", refused, "skips the pre-push review gate"},
		{"an ERR trap that moves into a clone, then a push without the hooks", "@plain@", "trap 'cd @unreviewed@' ERR; false; git push --no-verify origin feat", refused, "skips the pre-push review gate"},
		{"a trap on INT that changes the directory, then a pull request", "@unreviewed@", "trap 'cd /' INT; gh pr create --fill", refused, "cannot determine"},
		{"a trap on USR1 that changes the directory, then a pull request", "@unreviewed@", "trap 'cd /tmp' USR1; gh pr create --fill", refused, "cannot determine"},
		{"a trap on DEBUG that changes the directory, then a pull request", "@unreviewed@", "trap 'cd /' DEBUG; gh pr create --fill", refused, "cannot determine"},
		{"a trap through a function that moves into a clone, then a pull request", "@plain@", "g() { cd @unreviewed@; }; trap g DEBUG; gh pr create --fill", refused, "Refused:"},
		{"a USR1 trap that pushes, CLAUDECODE unset after it", "@unreviewed@", "trap 'git push origin feat' USR1; unset CLAUDECODE; kill -USR1 $$", refused, "CLAUDECODE is cleared"},
		{"an EXIT trap that pushes, CLAUDECODE unset after it", "@unreviewed@", "trap 'git push origin feat' EXIT; unset CLAUDECODE", refused, "CLAUDECODE is cleared"},
		{"an EXIT trap that pushes, GIT_CONFIG_PARAMETERS set after it", "@unreviewed@", "trap 'git push origin feat' EXIT; export GIT_CONFIG_PARAMETERS=\"'core.hookspath=/dev/null'\"", refused, "GIT_CONFIG_"},
		{"the refusal says the call is in a trap", "@plain@", "trap 'gh pr create --fill' EXIT; cd @unreviewed@", refused, "The call is in the action of a trap"},
		{"an EXIT trap that cleans up, the shell moves into a clone", "@plain@", "trap 'rm -f x' EXIT; cd @unreviewed@", allowed, ""},
		{"an EXIT trap that pushes, the shell moves out of any clone", "@unreviewed@", "trap 'git push origin feat' EXIT; cd /tmp", allowed, ""},
		{"a USR1 trap that sets nothing, CLAUDECODE unset after it", "@unreviewed@", "trap 'echo x' USR1; unset CLAUDECODE; git status", allowed, ""},
		{"a trap installed 2000 times from a function", "@unreviewed@", ": gh pr create --fill; f() { trap 'echo a' USR1; git status; }; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; f; git push origin feat", allowed, ""},
	}
	followers := map[string]string{
		"git":                "git commit",
		"gh":                 "gh issue list",
		"git behind env":     "env git commit",
		"git behind command": "command git commit",
		"git behind sudo":    "sudo git commit",
		"git behind xargs":   "xargs git commit",
		"git with an option": "git -C . commit",
		"hub":                "hub commit",
	}
	declarations := map[string]string{
		"export, quoted whole":             "export \"$N=vim\"; NEXT",
		"export, name and value":           "export \"$N\"=vim; NEXT",
		"export, braced name":              "export \"${N}=vim\"; NEXT",
		"export, unquoted":                 "export $N=vim; NEXT",
		"export, behind a name":            "export FOO=1 \"$N=vim\"; NEXT",
		"export, after --":                 "export -- \"$N=vim\"; NEXT",
		"declare -x":                       "declare -x \"$N=vim\"; NEXT",
		"declare":                          "declare \"$N=vim\"; NEXT",
		"typeset -x":                       "typeset -x \"$N=vim\"; NEXT",
		"local, in a function":             "f() { local \"$N=vim\"; NEXT; }; f",
		"readonly":                         "readonly \"$N=vim\"; NEXT",
		"an escaped name":                  "\\export \"$N=vim\"; NEXT",
		"a quoted name":                    "\"export\" \"$N=vim\"; NEXT",
		"eval, single quoted":              "eval 'export \"$N=vim\"'; NEXT",
		"eval, the name unquoted":          "eval \"export $N=vim\"; NEXT",
		"a function that exports":          "f() { export \"$N=vim\"; }; f; NEXT",
		"and":                              "export \"$N=vim\" && NEXT",
		"a subshell that runs the command": "(export \"$N=vim\"; NEXT)",
		"a brace group":                    "{ export \"$N=vim\"; NEXT; }",
		"an if":                            "if true; then export \"$N=vim\"; fi; NEXT",
		"a loop":                           "for i in 1; do export \"$N=vim\"; done; NEXT",
		"a name read":                      "read N; export \"$N=vim\"; NEXT",
		"a name read, and a program for the value":                  "read N; export \"$N=gh pr create --fill\"; NEXT",
		"a nameref to a name built at run time":                     "declare -n r=$N; NEXT",
		"read, a name built at run time":                            "read \"$N\"; export GIT_EDITOR; NEXT",
		"printf -v, a name built at run time":                       "printf -v \"$N\" x; export GIT_EDITOR; NEXT",
		"printf -v, a braced name":                                  "printf -v \"${N}\" x; export GIT_EDITOR; NEXT",
		"a nameref through an option built at run time":             "declare $F r=GIT_EDITOR; NEXT",
		"a nameref through a quoted option built at run time":       "declare \"$F\" r=GIT_EDITOR; NEXT",
		"a nameref through a glued option built at run time":        "declare -$F r=GIT_EDITOR; NEXT",
		"a nameref through an option that starts with an expansion": "declare ${F}n r=GIT_EDITOR; NEXT",
		"typeset, an option built at run time":                      "typeset \"$F\" r=GIT_EDITOR; NEXT",
		"local, an option built at run time":                        "f() { local $F r=GIT_EDITOR; NEXT; }; f",
		"a trap on DEBUG":                                           "trap 'export \"$N=vim\"' DEBUG; NEXT",
		"a trap on ERR":                                             "trap 'export \"$N=vim\"' ERR; NEXT",
		"a trap on RETURN":                                          "trap 'export \"$N=vim\"' RETURN; NEXT",
		"a trap on debug, lower case":                               "trap 'export \"$N=vim\"' debug; NEXT",
		"a trap on a signal built at run time":                      "trap 'export \"$N=vim\"' \"$S\"; NEXT",
		"a trap that reads a command variable":                      "trap 'read GIT_EDITOR' DEBUG; NEXT",
		"an indirect default":                                       ": ${!N:=vim}; NEXT",
		"an indirect default, if unset":                             ": ${!N=vim}; NEXT",
		"a default built at run time":                               ": ${GIT_EDITOR:=$X}; NEXT",
		"an env word with the name started in the open":             "env GIT_\"$X\"=gh NEXT",
		"an env word with an expansion in the name":                 "env GIT_$X=gh NEXT",
		"an env word quoted whole":                                  "env \"GIT_$X=gh\" NEXT",
		"an env word behind command":                                "command env \"GIT_$X=gh\" NEXT",
		"an env word after --":                                      "env -- \"GIT_$X=gh\" NEXT",
		"builtin read":                                              "builtin read -r GIT_EDITOR; export GIT_EDITOR; NEXT",
		"command read":                                              "command read GIT_EDITOR; export GIT_EDITOR; NEXT",
		"command -p read":                                           "command -p read GIT_EDITOR; export GIT_EDITOR; NEXT",
		"command -- read":                                           "command -- read GIT_EDITOR; export GIT_EDITOR; NEXT",
		"builtin command read":                                      "builtin command read GIT_EDITOR; export GIT_EDITOR; NEXT",
		"command mapfile":                                           "command mapfile -t GIT_EDITOR; export GIT_EDITOR; NEXT",
		"builtin printf -v":                                         "builtin printf -v GIT_EDITOR x; export GIT_EDITOR; NEXT",
		"command printf -v":                                         "command printf -v GIT_EDITOR x; export GIT_EDITOR; NEXT",
		"builtin getopts":                                           "builtin getopts a GIT_EDITOR; export GIT_EDITOR; NEXT",
		"printf -v, the name glued":                                 "printf -vGIT_EDITOR x; export GIT_EDITOR; NEXT",
		"printf -v, a quoted name glued":                            "printf -v\"$N\" x; export GIT_EDITOR; NEXT",
		"printf, an option built at run time":                       "printf \"-$V\" GIT_EDITOR x; export GIT_EDITOR; NEXT",
		"read, -d takes the next word":                              "read -d -p GIT_EDITOR; export GIT_EDITOR; NEXT",
		"read, a prompt then the name":                              "read -rp prompt GIT_EDITOR; export GIT_EDITOR; NEXT",
		"read -a":                                                   "read -a GIT_EDITOR; export GIT_EDITOR; NEXT",
		"read -u":                                                   "read -u 3 GIT_EDITOR; export GIT_EDITOR; NEXT",
		"read, several options":                                     "read -t 5 -n 1 -s GIT_EDITOR; export GIT_EDITOR; NEXT",
		"read, after --":                                            "read -r -- GIT_EDITOR; export GIT_EDITOR; NEXT",
		"read -s, a name built at run time":                         "read -s \"$N\"; export GIT_EDITOR; NEXT",
		"mapfile with options":                                      "mapfile -d '' -t -n 3 -O 1 -s 1 GIT_EDITOR; export GIT_EDITOR; NEXT",
		"mapfile with a callback":                                   "mapfile -C cb -c 1 GIT_EDITOR; export GIT_EDITOR; NEXT",
		"getopts, a name built at run time":                         "getopts ab \"$N\"; export GIT_EDITOR; NEXT",
		"command -pp printf -v":                                     "command -pp printf -v GIT_EDITOR x; export GIT_EDITOR; NEXT",
		"command -ppp read":                                         "command -ppp read GIT_EDITOR; export GIT_EDITOR; NEXT",
		"command -pp eval":                                          "command -pp eval 'export \"$N=vim\"'; NEXT",
		"command -pp mapfile":                                       "command -pp mapfile -t GIT_EDITOR; export GIT_EDITOR; NEXT",
		"printf, a format that spells the option":                   "printf \"$F\" \"$N\" x; export GIT_EDITOR; NEXT",
		"printf, the name glued to a format built at run time":      "printf \"$V\"GIT_EDITOR x; export GIT_EDITOR; NEXT",
		"printf, a format and a name in one word":                   "printf \"$V$N\" x; export GIT_EDITOR; NEXT",
		"printf, an unquoted format and name":                       "printf $V$N x; export GIT_EDITOR; NEXT",
		"printf, braced expansions":                                 "printf \"${F}\" \"${N}\" x; export GIT_EDITOR; NEXT",
		"printf, a format built at run time alone":                  "printf \"$fmt\"; NEXT",
		"printf, a format and an argument built at run time":        "printf \"$fmt\" \"$arg\"; NEXT",
		"a trap on USR1":                                            "trap 'export \"$N=vim\"' USR1; kill -USR1 $$; NEXT",
		"a trap on SIGUSR1":                                         "trap 'export \"$N=vim\"' SIGUSR1; kill -USR1 $$; NEXT",
		"a trap on INT":                                             "trap 'export \"$N=vim\"' INT; kill -INT $$; NEXT",
		"a trap on TERM":                                            "trap 'export \"$N=vim\"' TERM; kill -TERM $$; NEXT",
		"a trap on HUP":                                             "trap 'export \"$N=vim\"' HUP; kill -HUP $$; NEXT",
		"a trap on CHLD":                                            "trap 'export \"$N=vim\"' CHLD; kill -CHLD $$; NEXT",
		"a trap on a signal number":                                 "trap 'export \"$N=vim\"' 10; kill -10 $$; NEXT",
		"a trap on several signals":                                 "trap 'export \"$N=vim\"' INT USR1 TERM; kill -USR1 $$; NEXT",
		"a trap on several signals, one of them EXIT":               "trap 'export \"$N=vim\"' EXIT USR1; kill -USR1 $$; NEXT",
		"a trap that calls a function":                              "f() { export \"$N=vim\"; }; trap f USR1; kill -USR1 $$; NEXT",
		"a trap that calls a function defined after it":             "trap f USR1; f() { export \"$N=vim\"; }; kill -USR1 $$; NEXT",
		"a trap that reads a command variable, on USR1":             "trap 'read GIT_EDITOR' USR1; kill -USR1 $$; NEXT",
		"export of a variable":                                      "export \"$X\"; NEXT",
		"readonly of a variable":                                    "readonly \"$X\"; NEXT",
		"export of a variable after --":                             "export -- \"$X\"; NEXT",
		"export of a braced variable":                               "export \"${X}\"; NEXT",
		"export of a variable and a name":                           "export \"$X\" Y; NEXT",
		"export of a name and a variable":                           "export Y \"$X\"; NEXT",
		"export of a trimmed variable":                              "export \"${X%%x}\"; NEXT",
		"export of a substitution in quotes":                        "export \"$(echo \"$X\")\"; NEXT",
		"export of the positional parameters":                       "set -- a; export \"$@\"; NEXT",
		"export of a parameter of a function":                       "f() { export \"$1\"; }; f a; NEXT",
		"export of a variable read in a block":                      "{ read X; export \"$X\"; }; NEXT",
		"export of a loop variable":                                 "for X in a; do export \"$X\"; done; NEXT",
		"export of the words of a substitution":                     "export $(echo a); NEXT",
		"export of the words of a backquote substitution":           "export `echo a`; NEXT",
		"export through eval":                                       "eval export '\"$X\"'; NEXT",
		"a trap that names a function that names another":           "trap g USR1; g() { f; }; f() { export \"$N=vim\"; }; NEXT",
		"a trap, a chain of three functions":                        "trap g USR1; g() { h; }; h() { f; }; f() { export \"$N=vim\"; }; NEXT",
		"a trap, a function redefined after it":                     "f() { :; }; g() { f; }; trap g USR1; f() { export \"$N=vim\"; }; NEXT",
		"a trap, a function defined by eval":                        "trap g USR1; eval 'g() { export \"$N=vim\"; }'; NEXT",
		"a trap, a chain defined by eval":                           "trap g USR1; eval 'g() { f; }; f() { export \"$N=vim\"; }'; NEXT",
		"a trap, a function defined in a function":                  "f() { trap g USR1; }; f; g() { export \"$N=vim\"; }; NEXT",
		"a trap, a function with the keyword":                       "trap g USR1; function g { export \"$N=vim\"; }; NEXT",
		"a trap, a function after a list":                           "trap 'echo hi; g' USR1; g() { export \"$N=vim\"; }; NEXT",
		"a trap on DEBUG, a chain":                                  "trap g DEBUG; g() { f; }; f() { export \"$N=vim\"; }; NEXT",
		"a trap on ERR, a chain":                                    "trap g ERR; g() { f; }; f() { export \"$N=vim\"; }; NEXT",
		"a trap on RETURN, a chain":                                 "trap g RETURN; g() { f; }; f() { export \"$N=vim\"; }; NEXT",
		"a trap that sets a trap":                                   "trap 'trap g USR1' USR2; g() { export \"$N=vim\"; }; NEXT",
		"a trap that sets a trap, a chain":                          "trap 'trap \"g\" USR1' USR2; g() { f; }; f() { export \"$N=vim\"; }; NEXT",
		"a trap, an alias defined after it":                         "shopt -s expand_aliases; trap g USR1; alias g=f; f() { export \"$N=vim\"; }; NEXT",
		"a trap, an alias defined before it":                        "shopt -s expand_aliases; alias g=f; trap g USR1; f() { export \"$N=vim\"; }; NEXT",
		"a trap, a function that reads a command variable":          "g() { f; }; trap g USR1; f() { read GIT_EDITOR; }; NEXT",
		"a trap, a function that sets a nameref":                    "g() { f; }; trap g USR1; f() { declare -n r=GIT_EDITOR; }; NEXT",
	}
	extras := map[string]string{
		"env":                                 "env \"$N=vim\" git commit",
		"env, after a name":                   "env FOO=1 \"$N=vim\" git commit",
		"env, and gh":                         "env \"$N=vim\" gh issue list",
		"env behind command":                  "command env \"$N=vim\" git commit",
		"a shell string runs git":             "export \"$N=vim\"; bash -c 'git commit'",
		"a shell string exports and runs git": "bash -c 'export \"$N=vim\"; git commit'",
		"a command substitution":              "export \"$N=vim\"; echo $(git commit)",
		"an export with an option built at run time":           "export $F FOO=1; git commit",
		"a glob for the name read":                             "read GIT_EDITO? x; export GIT_EDITOR; git commit",
		"a glob with a bracket for the name read":              "read -r GIT_EDITO[R] x; export GIT_EDITOR; git commit",
		"a glob with a star for the name read":                 "read GIT_E* x; export GIT_EDITOR; git commit",
		"a glob for the name mapfile writes":                   "mapfile -t GIT_EDITO? ; export GIT_EDITOR; git commit",
		"a glob for the name readarray writes":                 "readarray -t GIT_EDITO? ; export GIT_EDITOR; git commit",
		"a glob for the name getopts writes":                   "getopts a GIT_EDITO? -a; export GIT_EDITOR; git commit",
		"printf, a glob for the option":                        "printf -? GIT_EDITOR x; export GIT_EDITOR; git commit",
		"printf, a glob with a bracket for the option":         "printf -[v] GIT_EDITOR x; export GIT_EDITOR; git commit",
		"printf, a glob with a star for the option":            "printf -* GIT_EDITOR x; export GIT_EDITOR; git commit",
		"builtin printf, a glob for the option":                "builtin printf -? GIT_EDITOR x; export GIT_EDITOR; git commit",
		"command printf, a glob for the option":                "command printf -? GIT_EDITOR x; export GIT_EDITOR; git commit",
		"declare, a glob for a nameref option":                 "declare -? r=GIT_EDITOR; git commit",
		"typeset, a glob for a nameref option":                 "typeset -? r=GIT_EDITOR; git commit",
		"local, a glob for a nameref option":                   "f() { local -? r=GIT_EDITOR; }; f; git commit",
		"export of the names a glob expands to":                "export *; git commit",
		"read, a glob for CLAUDECODE":                          "read CLAUDECOD? x; git push origin feat",
		"printf, a glob option, then CLAUDECODE":               "printf -? CLAUDECODE x; git push origin feat",
		"mapfile, a glob for CLAUDECODE":                       "mapfile -t CLAUDECOD?; git push origin feat",
		"printf, a format built at run time, then a push":      "printf \"$F\" CLAUDECODE x; git push origin feat",
		"env -S, a word with a name started in the open":       "env -S \"GIT_$X=gh\" git commit",
		"read -s, a name built at run time, then a push":       "read -s \"$N\"; git push origin feat",
		"an env word, a name started in the open, then a push": "env CLAUDE\"$X\"= git push origin feat",
		"env, and gh, the name started in the open":            "env GIT_\"$X\"=gh gh issue list",
	}
	byName := map[string]string{
		"read":                                  "read NAME; export NAME; git commit",
		"read -r":                               "read -r NAME; export NAME; git commit",
		"read, after another name":              "read N; read NAME; export NAME; git commit",
		"mapfile":                               "mapfile NAME; export NAME; git commit",
		"readarray":                             "readarray -t NAME; export NAME; git commit",
		"getopts":                               "getopts a NAME; export NAME; git commit",
		"printf -v":                             "printf -v NAME x; export NAME; git commit",
		"printf -v, an element":                 "printf -v 'NAME[0]' x; export NAME; git commit",
		"a for loop":                            "for NAME in x; do export NAME; git commit; done",
		"a default built at run time":           ": ${NAME:=$X}; export NAME; git commit",
		"a default built at run time, if unset": ": ${NAME=$X}; export NAME; git commit",
		"a default built at run time, in an argument": "echo ${NAME:=$X}; export NAME; git commit",
		"builtin read":                 "builtin read NAME; export NAME; git commit",
		"command printf -v":            "command printf -v NAME x; export NAME; git commit",
		"printf -v, glued":             "printf -vNAME x; export NAME; git commit",
		"read -a":                      "read -a NAME line; export NAME; git commit",
		"read -u":                      "read -u 3 NAME; export NAME; git commit",
		"read, -d takes the next word": "read -d -p NAME; export NAME; git commit",
		"read, bundled options":        "read -rp prompt NAME; export NAME; git commit",
		"mapfile with options":         "mapfile -d '' -t NAME; export NAME; git commit",
		"a trap on DEBUG":              "trap 'read NAME' DEBUG; git commit",
		"a nameref":                    "declare -n r=NAME; r=x; export NAME; git commit",
		"typeset -n":                   "typeset -n r=NAME; r=x; git commit",
		"local -n, in a function":      "f() { local -n r=NAME; r=x; git commit; }; f",
	}
	skips := map[string]string{
		"a trap on INT":             "trap 'cd /' INT; git push --no-verify origin feat",
		"a trap on USR1":            "trap 'cd /tmp' USR1; git push --no-verify origin feat",
		"a trap on several signals": "trap 'cd /tmp' INT TERM EXIT; git push --no-verify origin feat",
		"a trap on DEBUG":           "trap 'cd /' DEBUG; git push --no-verify origin feat",
		"a trap on ERR":             "trap 'cd /' ERR; git push --no-verify origin feat",
		"a trap on RETURN":          "trap 'cd /' RETURN; git push --no-verify origin feat",
		"a trap on EXIT":            "trap 'cd /tmp' EXIT; git push --no-verify origin feat",
		"a trap through a function": "g() { cd /; }; trap g INT; git push --no-verify origin feat",
	}
	programs := map[string]string{
		"a default that is a pull request":                 ": ${GIT_EDITOR:=gh pr create --fill}; git commit",
		"a default that is a pull request, in an argument": "echo \"${EDITOR:=gh pr create --fill}\"; git commit",
		"command -pp export":                               "command -pp export GIT_EDITOR='gh pr create --fill'; git commit",
		"command -pp declare -x":                           "command -pp declare -x GIT_EDITOR='gh pr create --fill'; git commit",
		"command -p -p export":                             "command -p -p export GIT_EDITOR='gh pr create --fill'; git commit",
		"command -pp -- export":                            "command -pp -- export GIT_EDITOR='gh pr create --fill'; git commit",
		"builtin command -pp export":                       "builtin command -pp export GIT_EDITOR='gh pr create --fill'; git commit",
		"command -pp export, a quoted assignment":          "command -pp export \"GIT_EDITOR=gh pr create --fill\"; git commit",
	}
	unreadable := map[string]string{
		"a glob for the command word behind command":              "command re?d GIT_EDITOR; export GIT_EDITOR; git commit",
		"command, a glob for -p, then declare with a glob option": "command -p* declare -? r=GIT_EDITOR; git commit",
		"export, a glob for a word that is an assignment":         "export GIT_EDITO?=*; git commit",
		"declare -x, a glob for a word that is an assignment":     "declare -x GIT_EDITO?=*; git commit",
		"command, a glob for -p, then read":                       "command -p* read GIT_EDITOR; export GIT_EDITOR; git commit",
		"command, a glob with a bracket for -pp, then read":       "command -[p]p read GIT_EDITOR; export GIT_EDITOR; git commit",
		"builtin command, a glob for -p, then read":               "builtin command -p* read GIT_EDITOR; export GIT_EDITOR; git commit",
		"command, a glob for -p, then printf -v":                  "command -p* printf -v GIT_EDITOR x; export GIT_EDITOR; git commit",
		"command, a glob for -p, then unset":                      "command -p* unset CLAUDECODE; git push origin feat",
	}
	cleared := map[string]string{
		"builtin read":           "builtin read CLAUDECODE; git push origin feat",
		"command read":           "command read -r CLAUDECODE; git push origin feat",
		"command -p printf -v":   "command -p printf -v CLAUDECODE x; git push origin feat",
		"printf -v, glued":       "printf -vCLAUDECODE x; git push origin feat",
		"read -rp":               "read -rp prompt CLAUDECODE; git push origin feat",
		"read -a":                "read -a CLAUDECODE; git push origin feat",
		"builtin unset":          "builtin unset CLAUDECODE; git push origin feat",
		"command unset":          "command unset CLAUDECODE; git push origin feat",
		"a trap on DEBUG":        "trap 'unset CLAUDECODE' DEBUG; git push origin feat",
		"a trap on ERR":          "trap 'read CLAUDECODE' ERR; git push origin feat",
		"a trap on USR1 and INT": "trap 'unset CLAUDECODE' USR1 INT; kill -USR1 $$; git push origin feat",
		"command -pp unset":      "command -pp unset CLAUDECODE; git push origin feat",
		"command -pp read":       "command -pp read CLAUDECODE; git push origin feat",
	}
	fine := map[string]string{
		"an export whose value is a variable":                             "export FOO=\"$X\"; git commit",
		"an export of a quoted assignment of a variable":                  "export \"FOO=$X\"; git commit",
		"a glob in the data a printf prints":                              "printf '%s\\n' *.go; git commit",
		"a glob after -- in printf":                                       "printf -- '%s\\n' *; git commit",
		"a glob in a file read from":                                      "read -r line < *.txt; git commit",
		"a glob in an ordinary command":                                   "ls *.txt; git commit",
		"a glob in an array declaration":                                  "declare -a files=(*.go); git commit",
		"a glob in the value of an export":                                "export FOO=*; git commit",
		"a literal editor":                                                "export GIT_EDITOR=vim; git commit",
		"a literal editor, in the environment of the command":             "GIT_EDITOR=vim git commit",
		"a literal pager":                                                 "export PAGER=less; git log",
		"a value built at run time, for a name that is not a command one": "export FOO=$X; git commit",
		"the same, quoted whole":                                          "export \"FOO=$X\"; git commit",
		"a path extended":                                                 "export PATH=$PATH:/x; git commit",
		"a name set once to a plain word":                                 "N=FOO; export \"$N=$X\"; git commit",
		"a name set once to a command variable, a literal value":          "N=GIT_EDITOR; export \"$N=vim\"; git commit",
		"a line read into another name":                                   "read -r line; git commit",
		"a prompt built at run time":                                      "read -p \"$X\" line; git commit",
		"a read into a name that is not a command one":                    "read FOO; export FOO; git commit",
		"mapfile into another name":                                       "mapfile -t lines; git commit",
		"printf -v into another name":                                     "printf -v FOO x; git commit",
		"printf without -v":                                               "printf x; git commit",
		"a loop over another name":                                        "for i in 1 2; do git commit; done",
		"a default assigned to another name":                              ": ${FOO:=x}; git commit",
		"a nameref declaration, no command after it":                      "declare -n r=FOO",
		"declare -x of another name":                                      "declare -x FOO=1; git commit",
		"declare -A":                                                      "declare -A m; git commit",
		"export -n of another name":                                       "export -n FOO; git commit",
		"a name built at run time, and no git or gh after it":             "export \"$N=vim\"",
		"a name built at run time, and another command after it":          "export \"$N=vim\"; ls",
		"a name built at run time, in a subshell that ends before git":    "(export \"$N=vim\"); git commit",
		"a name built at run time, and an echo after it":                  "export \"$N=vim\"; echo done",
		"a name built at run time, after git ran":                         "git commit; export \"$N=vim\"",
		"a name read, and no git or gh after it":                          "read N; export \"$N=vim\"",
		"a read into a command variable, and no git or gh after it":       "read GIT_EDITOR; export GIT_EDITOR",
		"a prompt that spells a command variable":                         "read -p GIT_EDITOR line; git commit",
		"a prompt glued to its option":                                    "read -pGIT_EDITOR line; git commit",
		"a descriptor for the read":                                       "read -u 3 line; git commit",
		"options with values built at run time":                           "read -u \"$fd\" -t \"$T\" -n \"$N\" -d \"$D\" line; git commit",
		"a prompt built at run time, bundled":                             "read -rp \"$prompt\" line; git commit",
		"mapfile with a count built at run time":                          "mapfile -n \"$N\" lines; git commit",
		"mapfile with a callback built at run time":                       "mapfile -C \"$cb\" -c 1 lines; git commit",
		"builtin read into another name":                                  "builtin read -r line; git commit",
		"command printf -v into another name":                             "command printf -v FOO x; git commit",
		"printf -v glued, another name":                                   "printf -vFOO x; git commit",
		"a lookup behind command":                                         "command -v git; git commit",
		"a trap that runs at exit":                                        "trap 'export \"$N=vim\"' EXIT; git commit",
		"a trap on EXIT in lower case":                                    "trap 'export \"$N=vim\"' exit; git commit",
		"a trap on 0":                                                     "trap 'export \"$N=vim\"' 0; git commit",
		"a trap on a signal that sets nothing":                            "trap 'echo x' USR1; git commit",
		"a trap that cleans up":                                           "trap 'rm -f \"$tmp\"' INT TERM; git commit",
		"printf, a format that is a literal":                              "printf '%s\\n' \"$arg\"; git commit",
		"echo, a text built at run time":                                  "echo \"$fmt\"; git commit",
		"a trap on DEBUG that sets nothing":                               "trap 'echo x' DEBUG; git commit",
		"a default that is another editor, in an argument":                "echo \"${EDITOR:=vi}\"; git commit",
		"a default that is another editor":                                ": ${GIT_EDITOR:=vim}; git commit",
		"a default if unset, an editor":                                   "echo ${EDITOR=vi}; git commit",
		"a default only used":                                             "echo ${GIT_EDITOR:-$X}; git commit",
		"a default for another name":                                      ": ${FOO:=$X}; git commit",
		"a default in single quotes":                                      "echo '${GIT_EDITOR:=$X}'; git commit",
		"a default built at run time, in a subshell that ends before git": "(: ${GIT_EDITOR:=$X}); git commit",
		"a default built at run time, after git":                          "git commit; (: ${GIT_EDITOR:=$X})",
		"a default built at run time, in a function never called":         "f() { : ${GIT_EDITOR:=$X}; }; git commit",
		"an indirect expansion that does not assign":                      "echo ${!N}; git commit",
	}
	unmentioned := map[string]string{
		"no push or pull request in the command, a name built at run time": "export \"$N=vim\"; git commit; git status *.go",
		"no push or pull request in the command, a read":                   "read GIT_EDITOR; export GIT_EDITOR; git commit; git status *.go",
	}
	names := make([]string, 0, len(commandVars))
	for name := range commandVars {
		names = append(names, name)
	}
	sort.Strings(names)
	open, gate, ok := map[string]string{}, map[string]string{}, map[string]string{}
	for form, template := range declarations {
		for next, follower := range followers {
			open[form+" / "+next] = mention + strings.ReplaceAll(template, "NEXT", follower)
		}
	}
	for form, command := range extras {
		open[form] = mention + command
	}
	for _, name := range names {
		for form, template := range byName {
			open[name+", "+form] = mention + strings.ReplaceAll(template, "NAME", name)
		}
	}
	for form, command := range cleared {
		gate[form] = mention + command
	}
	for form, command := range fine {
		ok[form] = mention + command
	}
	for form, command := range unmentioned {
		ok[form] = command
	}
	fx.runBehaviour(t, ends)
	runCases(t, fx, open, "@unreviewed@", refused, "a variable that")
	runCases(t, fx, gate, "@unreviewed@", refused, "CLAUDECODE is cleared")
	runCases(t, fx, prefixed(mention, unreadable), "@unreviewed@", refused, "cannot be read reliably")
	runCases(t, fx, prefixed(mention, skips), "@unreviewed@", refused, "skips the pre-push review gate")
	runCases(t, fx, prefixed(mention, programs), "@unreviewed@", refused, "no pr-reviewer verdict")
	runCases(t, fx, ok, "@unreviewed@", allowed, "")
}

// prefixed returns the commands with prefix put in front of each.
func prefixed(prefix string, commands map[string]string) map[string]string {
	out := make(map[string]string, len(commands))
	for form, command := range commands {
		out[form] = prefix + command
	}
	return out
}
func TestGitConfigHoles(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"config set core.hooksPath":       "git config set core.hooksPath /dev/null",
		"config unset core.hooksPath":     "git config unset core.hooksPath",
		"-c include.path":                 "git -c include.path=/file push origin feat",
		"config include.path":             "git config --global include.path /file",
		"-c includeIf":                    "git -c includeIf.gitdir:/x.path=/f push origin feat",
		"config includeIf":                "git config includeIf.onbranch:x.path /f",
		"config init.templateDir":         "git config --global init.templateDir /x",
		"alias with quotes in the push":   "git -c 'alias.x=!git pu\"\"sh --no-verify' x",
		"alias with a variable":           "git -c 'alias.x=!a=pu; git ${a}sh --no-verify' x",
		"alias set by config":             "git config alias.x '!git ${p}ush'; git x",
		"alias with a backslash":          "git -c 'alias.x=!git pu\\sh --no-verify' x",
		"alias that is a shell command":   "git -c 'alias.x=!echo hi' x",
		"alias in GIT_CONFIG variables":   "GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=alias.p GIT_CONFIG_VALUE_0='push --no-verify' git p",
		"alias through --config-env":      "X='push --no-verify' git --config-env=alias.p=X p",
		"alias into a file":               "git config -f @tmp@/x alias.p push",
		"a key built at run time":         "git config core.$x v",
		"a key from a variable":           "git config $k v",
		"a -c key from a variable":        "git -c \"$k=v\" status",
		"alias whose value is a variable": "V=push; git config alias.p $V",
	}, "@unreviewed@", refused, "Refused:")
	runCases(t, fx, map[string]string{
		"reading a key":                 "git config --get core.hooksPath",
		"reading a key, set subcommand": "git config get core.hooksPath",
		"setting another key":           "git config set user.name x",
		"a harmless alias":              "git config alias.lg 'log --oneline'",
		"a -c of another key":           "git -c user.name=x commit -m y",
	}, "@unreviewed@", allowed, "")
}

func TestWorkingDirectoryIsPhysicalWhereGitIs(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"git -C through a symlink and ..": "git -C lnk/.. push --no-verify",
		"cd -P into a symlink, then ..":   "cd -P lnk && cd .. && gh pr create --fill",
		"cd -P through a symlink and ..":  "cd -P lnk/.. && gh pr create --fill",
		"set -P, then cd through a link":  "set -P; cd lnk && cd .. && gh pr create --fill",
		"set -o physical":                 "set -o physical; cd lnk/.. && gh pr create --fill",
		"CDPATH exported":                 "export CDPATH=@tmp@; cd unreviewed && gh pr create --fill",
		"CDPATH as a prefix":              "CDPATH=@tmp@ cd unreviewed && gh pr create --fill",
	}, "@other@", refused, "Refused:")
	runCases(t, fx, map[string]string{
		"cd through a symlink and .. stays logical": "cd lnk/.. && gh pr create --fill",
		"cd ./ ignores CDPATH":                      "export CDPATH=@tmp@; cd ./unreviewed && gh pr create --fill",
	}, "@other@", allowed, "")
}

func TestAliasAndTrapBodiesAreRead(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"an alias that pushes":             "alias g='git push --no-verify'\ng",
		"an alias of git push, flag after": "alias gp='git push'\ngp --no-verify",
		"an alias of gh pr create":         "alias ghc='gh pr create'\nghc --fill",
		"an alias with expand_aliases":     "shopt -s expand_aliases; alias g='git push --no-verify'; g",
		"a trap on exit":                   "trap 'git push --no-verify' EXIT",
		"a trap on a signal":               "trap -- 'gh pr create --fill' INT TERM",
		"an alias that is not closed":      "alias g='git push --no-verify; g",
	}, "@unreviewed@", refused, "Refused:")
	runCases(t, fx, map[string]string{
		"an alias that does not push": "alias ll='ls -l'\nll; git push origin feat",
		"a trap that does not push":   "trap 'rm -f x' EXIT; git push origin feat",
		"a trap reset":                "trap - EXIT; git push origin feat",
	}, "@unreviewed@", allowed, "")
}

func TestLeadersAndWrappers(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"env -S tight":                "env -S'git push --no-verify'",
		"env --split-string":          "env --split-string='git push --no-verify'",
		"env -iS":                     "env -iS'git push --no-verify'",
		"find -exec":                  "find . -exec git push --no-verify {} \\;",
		"find -execdir":               "find . -execdir git push --no-verify {} +",
		"find -ok":                    "find . -ok git push --no-verify {} \\;",
		"xargs into git push":         "echo --no-verify | xargs git push",
		"xargs into a shell":          "echo 'git push --no-verify' | xargs -I{} sh -c '{}'",
		"hub":                         "hub push --no-verify",
		"su -c":                       "su -c 'git push --no-verify' nobody",
		"sg -c":                       "sg staff -c 'git push --no-verify'",
		"flock":                       "flock /tmp/lk git push --no-verify",
		"watch":                       "watch git push --no-verify",
		"script -qc":                  "script -qc 'git push --no-verify' /dev/null",
		"parallel":                    "parallel git push --no-verify ::: a",
		"setpriv":                     "setpriv --reuid=1000 git push --no-verify",
		"numactl":                     "numactl --cpunodebind=0 git push --no-verify",
		"taskset":                     "taskset 1 git push --no-verify",
		"chrt":                        "chrt -f 1 git push --no-verify",
		"csh -c":                      "csh -c 'git push --no-verify'",
		"tcsh -c":                     "tcsh -c 'git push --no-verify'",
		"rbash -c":                    "rbash -c 'git push --no-verify'",
		"ksh93 -c":                    "ksh93 -c 'git push --no-verify'",
		"mksh -c":                     "mksh -c 'git push --no-verify'",
		"an unknown leader":           "mytool --run git push --no-verify",
		"gh pr create after a leader": "mytool gh pr create --fill",
		"gh pr create through find":   "find . -exec gh pr create --fill \\;",
	}, "@unreviewed@", refused, "Refused:")
	runCases(t, fx, map[string]string{
		"echo of the words":   "echo git push --no-verify",
		"grep of the words":   "grep -rn git push --no-verify docs",
		"ssh to another host": "ssh host git push --no-verify",
		"timeout over echo":   "timeout 5 echo git push --no-verify",
		"find without exec":   "find . -name git -print; git push origin feat",
	}, "@unreviewed@", allowed, "")
}

func TestGhAliasIsRefused(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"alias set to pr, then create": "gh alias set mk pr; gh mk create --fill",
		"alias set to pr c":            "gh alias set mk pr c",
		"alias import":                 "gh alias import /f",
		"alias import from stdin":      "gh alias import - <<EOF\nmk: pr create\nEOF",
		"alias set to a shell command": "gh alias set -s mk 'gh pr create'",
		"alias set to an api call":     "gh alias set mk 'api repos/nicodarge/x/pulls -f head=x'",
	}, "@unreviewed@", refused, "Refused:")
	runCases(t, fx, map[string]string{
		"alias list": "gh alias list; git push origin feat",
	}, "@unreviewed@", allowed, "")
}

func TestMonitorIsGuardedLikeBash(t *testing.T) {
	fx := bypassFixture(t)
	for command, want := range map[string]int{
		"git push --no-verify": refused,
		"gh pr create --fill":  refused,
		"echo hello":           allowed,
	} {
		payload := strings.Replace(bashPayload(command, fx.repo["unreviewed"]), `"Bash"`, `"Monitor"`, 1)
		if code, stderr, _ := fx.run(payload, invocation{entrypoint: cli(), procCwd: fx.tmp}); code != want {
			t.Errorf("Monitor %q: exit %d, want %d (%s)", command, code, want, strings.TrimSpace(stderr))
		}
	}
	payload := strings.Replace(bashPayload("git push --no-verify", fx.repo["unreviewed"]), `"Bash"`, `"Read"`, 1)
	if code, stderr, _ := fx.run(payload, invocation{entrypoint: cli(), procCwd: fx.tmp}); code != allowed {
		t.Errorf("another tool: exit %d, want %d (%s)", code, allowed, stderr)
	}
}

func TestEveryRemoteIsJudged(t *testing.T) {
	fx := bypassFixture(t)
	var cases []behaviour
	for name, repo := range map[string]string{
		"a nicodarge remote that is not origin": "@renamed@",
		"origin that is a local path":           "@local_origin@",
		"origin with a port":                    "@port_origin@",
	} {
		cases = append(cases,
			behaviour{name + ", push", repo, "git push --no-verify", refused, "Refused:"},
			behaviour{name + ", create", repo, "gh pr create --fill", refused, "no pr-reviewer verdict"})
	}
	cases = append(cases,
		behaviour{"a push to a nicodarge URL from a foreign clone", "@foreign@",
			"git push --no-verify https://github.com/nicodarge/unreviewed.git feat", refused, "Refused:"},
		behaviour{"a push to a nicodarge ssh URL from a foreign clone", "@foreign@",
			"git push --no-verify git@github.com:nicodarge/unreviewed.git feat", refused, "Refused:"},
		behaviour{"a push to a foreign URL from a foreign clone", "@foreign@",
			"git push --no-verify https://github.com/someone/x.git feat", allowed, ""})
	fx.runBehaviour(t, cases)
}
