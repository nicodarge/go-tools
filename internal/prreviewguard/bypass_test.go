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

// TestGitConfigFromTheEnvironmentIsRead pins that a configuration key whose value git runs as a command
// is read when GIT_CONFIG_KEY_<n> and GIT_CONFIG_VALUE_<n> or GIT_CONFIG_PARAMETERS set it, as the shell
// string it is, as `-c` sets it: wherever the two halves of a pair are assigned, in either order.
func TestGitConfigFromTheEnvironmentIsRead(t *testing.T) {
	fx := bypassFixture(t)
	pairForms := map[string]string{
		"a prefix":                  "GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=%[1]s GIT_CONFIG_VALUE_0='%[2]s' git commit",
		"a prefix, value first":     "GIT_CONFIG_VALUE_0='%[2]s' GIT_CONFIG_KEY_0=%[1]s GIT_CONFIG_COUNT=1 git commit",
		"export":                    "export GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=%[1]s GIT_CONFIG_VALUE_0='%[2]s'; git commit",
		"export, two statements":    "export GIT_CONFIG_COUNT=1; export GIT_CONFIG_VALUE_0='%[2]s'; export GIT_CONFIG_KEY_0=%[1]s; git commit",
		"declare -x":                "declare -x GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=%[1]s GIT_CONFIG_VALUE_0='%[2]s'; git commit",
		"quoted words":              "GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=\"%[1]s\" GIT_CONFIG_VALUE_0=\"%[2]s\" git commit",
		"env":                       "env GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=%[1]s GIT_CONFIG_VALUE_0='%[2]s' git commit",
		"env, half exported":        "export GIT_CONFIG_KEY_0=%[1]s; env GIT_CONFIG_VALUE_0='%[2]s' git commit",
		"half a prefix":             "export GIT_CONFIG_KEY_0=%[1]s; GIT_CONFIG_VALUE_0='%[2]s' git commit",
		"a second pair":             "GIT_CONFIG_COUNT=2 GIT_CONFIG_KEY_0=user.name GIT_CONFIG_VALUE_0=x GIT_CONFIG_KEY_1=%[1]s GIT_CONFIG_VALUE_1='%[2]s' git commit",
		"a key assigned twice":      "export GIT_CONFIG_KEY_0=user.name GIT_CONFIG_VALUE_0=x; export GIT_CONFIG_KEY_0=%[1]s GIT_CONFIG_VALUE_0='%[2]s'; git commit",
		"a value assigned twice":    "export GIT_CONFIG_KEY_0=%[1]s GIT_CONFIG_VALUE_0=x; export GIT_CONFIG_VALUE_0='%[2]s'; git commit",
		"in a function":             "f() { export GIT_CONFIG_KEY_0=%[1]s GIT_CONFIG_VALUE_0='%[2]s'; }; f; git commit",
		"in a branch":               "if true; then export GIT_CONFIG_KEY_0=%[1]s GIT_CONFIG_VALUE_0='%[2]s'; fi; git commit",
		"bash -c":                   "bash -c \"GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=%[1]s GIT_CONFIG_VALUE_0='%[2]s' git commit\"",
		"eval":                      "eval \"export GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=%[1]s GIT_CONFIG_VALUE_0='%[2]s'\"; git commit",
		"exported, a shell after":   "export GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=%[1]s GIT_CONFIG_VALUE_0='%[2]s'; bash -c 'git commit'",
		"exported, nothing after":   "export GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=%[1]s GIT_CONFIG_VALUE_0='%[2]s'",
		"a key in upper case":       "GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=%[3]s GIT_CONFIG_VALUE_0='%[2]s' git commit",
		"a command that is not git": "GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=%[1]s GIT_CONFIG_VALUE_0='%[2]s' make",
	}
	listForms := map[string]string{
		"the old form":         "GIT_CONFIG_PARAMETERS=\"'%[1]s=%[2]s'\" git commit",
		"the form git writes":  "GIT_CONFIG_PARAMETERS=\"'%[1]s'='%[2]s'\" git commit",
		"after another":        "GIT_CONFIG_PARAMETERS=\"'user.name=x' '%[1]s=%[2]s'\" git commit",
		"before another":       "GIT_CONFIG_PARAMETERS=\"'%[1]s=%[2]s' 'user.name=x'\" git commit",
		"the new form, listed": "GIT_CONFIG_PARAMETERS=\"'user.name'='x' '%[1]s'='%[2]s'\" git commit",
		"export":               "export GIT_CONFIG_PARAMETERS=\"'%[1]s=%[2]s'\"; git commit",
		"env":                  "env GIT_CONFIG_PARAMETERS=\"'%[1]s=%[2]s'\" git commit",
		"white space around":   "GIT_CONFIG_PARAMETERS=\"  '%[1]s=%[2]s'  \" git commit",
		"bash -c":              "bash -c \"GIT_CONFIG_PARAMETERS=\\\"'%[1]s=%[2]s'\\\" git commit\"",
		"upper case":           "GIT_CONFIG_PARAMETERS=\"'%[3]s=%[2]s'\" git commit",
	}
	names := make([]string, 0, len(commandKeys))
	for name := range commandKeys {
		names = append(names, name)
	}
	sort.Strings(names)
	open, push := map[string]string{}, map[string]string{}
	for _, name := range names {
		for form, template := range pairForms {
			open[name+", "+form] = fmt.Sprintf(template, name, "gh pr create --fill", strings.ToUpper(name))
			push[name+", "+form] = fmt.Sprintf(template, name, "git push --no-verify", strings.ToUpper(name))
		}
		for form, template := range listForms {
			open[name+", list, "+form] = fmt.Sprintf(template, name, "gh pr create --fill", strings.ToUpper(name))
			push[name+", list, "+form] = fmt.Sprintf(template, name, "git push --no-verify", strings.ToUpper(name))
		}
	}
	runCases(t, fx, open, "@unreviewed@", refused, "no pr-reviewer verdict")
	runCases(t, fx, push, "@unreviewed@", refused, "skips the pre-push review gate")
	runCases(t, fx, map[string]string{
		"a quote in the value, the old form":        `GIT_CONFIG_PARAMETERS="'core.editor=sh -c '\''gh pr create --fill'\'''" git commit`,
		"a quote in the value, the new form":        `GIT_CONFIG_PARAMETERS="'core.editor'='sh -c '\''gh pr create --fill'\'''" git commit`,
		"a shell command with a prefix":             "GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=core.editor GIT_CONFIG_VALUE_0='true && gh pr create --fill' git commit",
		"a push around the hooks as the pager":      "GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=core.pager GIT_CONFIG_VALUE_0='git push --no-verify' git log",
		"a list that is not quoted, a pull request": "GIT_CONFIG_PARAMETERS=core.editor='gh pr create --fill' git commit",
		"a list that is an ANSI-C word":             "GIT_CONFIG_PARAMETERS=$'\\'core.editor=gh pr create --fill\\'' git commit",
	}, "@unreviewed@", refused, "Refused:")
	runCases(t, fx, map[string]string{
		"a list with an unclosed quote":      "GIT_CONFIG_PARAMETERS=\"'core.editor=vim\" git commit",
		"a quoted word followed by a word":   "GIT_CONFIG_PARAMETERS=\"'core.editor=vim'x\" git commit",
		"a value that is not quoted":         "GIT_CONFIG_PARAMETERS=\"'core.editor'=vim\" git commit",
		"a list with a word that is not one": "GIT_CONFIG_PARAMETERS=\"'user.name=x' core.editor=vim\" git commit",
	}, "@unreviewed@", refused, "GIT_CONFIG_PARAMETERS is not a list of quoted settings")
	runCases(t, fx, map[string]string{
		"a key built at run time":    "GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=\"$K\" GIT_CONFIG_VALUE_0=vim git commit",
		"a count built at run time":  "GIT_CONFIG_COUNT=\"$N\" GIT_CONFIG_KEY_0=core.editor GIT_CONFIG_VALUE_0=vim git commit",
		"a list with a key built so": "GIT_CONFIG_PARAMETERS=\"'$K=vim'\" git commit",
	}, "@unreviewed@", refused, "run-time key")
	runCases(t, fx, map[string]string{
		"a value built at run time":     "GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=core.editor GIT_CONFIG_VALUE_0=\"$V\" git commit",
		"a substitution for the editor": "GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=core.editor GIT_CONFIG_VALUE_0=\"$(echo vim)\" git commit",
	}, "@unreviewed@", refused, "built at run time")
	runCases(t, fx, map[string]string{
		"an editor that does nothing":             "GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=core.editor GIT_CONFIG_VALUE_0=true git commit",
		"another editor":                          "GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=core.editor GIT_CONFIG_VALUE_0=vim git commit",
		"a pager that only lists":                 "GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=core.pager GIT_CONFIG_VALUE_0='gh pr list' git log",
		"an empty value":                          "GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=core.editor GIT_CONFIG_VALUE_0= git commit",
		"a key that is not a command one":         "GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=user.name GIT_CONFIG_VALUE_0='gh pr create --fill' git commit",
		"a key that is not a command one, a push": "GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=user.name GIT_CONFIG_VALUE_0='git push --no-verify' git commit",
		"the author's name":                       "GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=user.name GIT_CONFIG_VALUE_0=x git commit",
		"two harmless pairs":                      "GIT_CONFIG_COUNT=2 GIT_CONFIG_KEY_0=user.name GIT_CONFIG_VALUE_0=x GIT_CONFIG_KEY_1=user.email GIT_CONFIG_VALUE_1=x@y git commit",
		"a harmless pair, then a command pair":    "GIT_CONFIG_COUNT=2 GIT_CONFIG_KEY_0=core.editor GIT_CONFIG_VALUE_0=vim GIT_CONFIG_KEY_1=user.name GIT_CONFIG_VALUE_1='gh pr create --fill' git commit",
		"a key and a value of two pairs":          "GIT_CONFIG_COUNT=2 GIT_CONFIG_KEY_0=core.editor GIT_CONFIG_VALUE_1='gh pr create --fill' git commit",
		"a value and no key":                      "GIT_CONFIG_VALUE_0='gh pr create --fill' git commit",
		"a key and no value":                      "GIT_CONFIG_KEY_0=core.editor git commit",
		"a value that is not a pair's":            "GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=core.editor GIT_CONFIG_VALUE_00='gh pr create --fill' git commit",
		"text that is only printed":               "echo GIT_CONFIG_KEY_0=core.editor GIT_CONFIG_VALUE_0='gh pr create --fill'",
		"the same on -c":                          "git -c core.editor=vim commit",
		"a -c key that is not a command one":      "git -c user.name='gh pr create --fill' commit",
		"a list with a harmless editor":           "GIT_CONFIG_PARAMETERS=\"'core.editor=true'\" git commit",
		"a list with a key that is not a command": "GIT_CONFIG_PARAMETERS=\"'user.name=gh pr create --fill'\" git commit",
		"a list of harmless settings":             "GIT_CONFIG_PARAMETERS=\"'user.name'='x' 'user.email=x@y'\" git commit",
		"a list with a key and no value":          "GIT_CONFIG_PARAMETERS=\"'core.editor'\" git commit",
		"a list that is not quoted, one setting":  "GIT_CONFIG_PARAMETERS=core.editor=vim git commit",
		"an empty list":                           "GIT_CONFIG_PARAMETERS= git commit",
		"an empty quoted list":                    "GIT_CONFIG_PARAMETERS=\"\" git commit",
		"a list with a pager that only lists":     "GIT_CONFIG_PARAMETERS=\"'core.pager=gh pr list'\" git log",
		"a list that only mentions the text":      "echo \"GIT_CONFIG_PARAMETERS='core.editor=gh pr create --fill'\"",
	}, "@unreviewed@", allowed, "")
	var keys strings.Builder
	for index := 0; index <= maxConfigValues; index++ {
		fmt.Fprintf(&keys, "export GIT_CONFIG_KEY_0=user.n%d; ", index)
	}
	runCases(t, fx, map[string]string{
		"more keys of one index than the guard pairs": keys.String() + "git commit",
	}, "@unreviewed@", refused, fmt.Sprintf("more than %d values assigned", maxConfigValues))
}

// TestGitConfigFromTheEnvironmentBuiltOrWrittenAtRunTimeIsRead pins the GIT_CONFIG_* variables whose key,
// number or list the guard cannot read: a program that runs make (or any child) inherits them whether or
// not a git word is in the command, so the value is read as a shell string and the list is refused.
func TestGitConfigFromTheEnvironmentBuiltOrWrittenAtRunTimeIsRead(t *testing.T) {
	fx := bypassFixture(t)
	call := "'gh pr create --fill'"
	runCases(t, fx, map[string]string{
		"a key from a substitution":           "K=$(echo core.editor); GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=$K GIT_CONFIG_VALUE_0=" + call + " make",
		"a quoted key from a substitution":    "K=$(echo core.editor); GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=\"$K\" GIT_CONFIG_VALUE_0=" + call + " make",
		"an exported key from a substitution": "K=$(echo core.editor); export GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=$K GIT_CONFIG_VALUE_0=" + call + "; make",
		"a key behind an unset variable":      "export GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=${NOPE}core.editor GIT_CONFIG_VALUE_0=" + call + "; make",
		"a key with an ANSI-C escape":         "export GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=$'core\\x2eeditor' GIT_CONFIG_VALUE_0=" + call + "; make",
		"a key set in a statement of its own": "K=$(echo core.editor); export GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=$K; export GIT_CONFIG_VALUE_0=" + call + "; make",
		"a number from a substitution":        "I=$(echo 0); export GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_$I=core.editor GIT_CONFIG_VALUE_$I=" + call + "; make",
		"a number, declare -x":                "I=$(echo 0); declare -x GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_$I=core.editor GIT_CONFIG_VALUE_$I=" + call + "; make",
		"a number, quoted":                    "I=$(echo 0); export \"GIT_CONFIG_VALUE_$I=gh pr create --fill\"; make",
	}, "@unreviewed@", refused, "no pr-reviewer verdict")
	runCases(t, fx, map[string]string{
		"a list from a substitution, exported": "P=$(printf \"'core.editor=gh pr create --fill'\"); export GIT_CONFIG_PARAMETERS=$P; make",
		"a list from a substitution, a prefix": "P=$(printf \"'core.editor=gh pr create --fill'\"); GIT_CONFIG_PARAMETERS=$P make",
		"a list from a substitution, quoted":   "P=$(printf \"'core.editor=gh pr create --fill'\"); GIT_CONFIG_PARAMETERS=\"$P\" make",
		"a list from a variable":               "GIT_CONFIG_PARAMETERS=\"$P\" make",
		"a list built at run time":             "GIT_CONFIG_PARAMETERS=\"$P\" git commit",
	}, "@unreviewed@", refused, "GIT_CONFIG_PARAMETERS is not a list of quoted settings")
	runCases(t, fx, map[string]string{
		"a key and a value from substitutions": "K=$(echo core.editor); V=$(echo 'gh pr create --fill'); GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=$K GIT_CONFIG_VALUE_0=$V make",
		"a key and a value from variables":     "GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=\"$K\" GIT_CONFIG_VALUE_0=\"$V\" make",
		"a name built whole":                   "N=$(echo GIT_EDITOR); export \"$N=gh pr create --fill\"; make",
	}, "@unreviewed@", refused, "built at run time")
	runCases(t, fx, map[string]string{
		"a number, env":                              "I=$(echo 0); env GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_$I=core.editor GIT_CONFIG_VALUE_$I=" + call + " make",
		"a list read":                                "read GIT_CONFIG_PARAMETERS <<< \"'core.hookspath=/dev/null'\"; export GIT_CONFIG_PARAMETERS; git push origin feat",
		"a list read, no git":                        "read GIT_CONFIG_PARAMETERS <<< \"'core.editor=gh pr create --fill'\"; export GIT_CONFIG_PARAMETERS; make",
		"a list written by printf -v":                "printf -v GIT_CONFIG_PARAMETERS \"'core.hookspath=/dev/null'\"; export GIT_CONFIG_PARAMETERS; git push origin feat",
		"a list written by printf -v, glued":         "printf -vGIT_CONFIG_PARAMETERS \"'core.hookspath=/dev/null'\"; export GIT_CONFIG_PARAMETERS; git push origin feat",
		"a list read behind builtin":                 "builtin read GIT_CONFIG_PARAMETERS <<< \"'core.hookspath=/dev/null'\"; export GIT_CONFIG_PARAMETERS; git push origin feat",
		"a list read by mapfile":                     "mapfile GIT_CONFIG_PARAMETERS <<< \"'core.hookspath=/dev/null'\"; export GIT_CONFIG_PARAMETERS; git push origin feat",
		"a list looped over":                         "for GIT_CONFIG_PARAMETERS in \"'core.hookspath=/dev/null'\"; do export GIT_CONFIG_PARAMETERS; git push origin feat; done",
		"a list chosen by select":                    "select GIT_CONFIG_PARAMETERS in \"'core.hookspath=/dev/null'\"; do export GIT_CONFIG_PARAMETERS; git push origin feat; break; done <<< 1",
		"a list given a default":                     ": ${GIT_CONFIG_PARAMETERS:=\"'core.hookspath=/dev/null'\"}; export GIT_CONFIG_PARAMETERS; git push origin feat",
		"a list given a default, no colon":           ": ${GIT_CONFIG_PARAMETERS=\"'core.hookspath=/dev/null'\"}; export GIT_CONFIG_PARAMETERS; git push origin feat",
		"a count, a key and a value read":            "read GIT_CONFIG_COUNT GIT_CONFIG_KEY_0 GIT_CONFIG_VALUE_0 <<< \"1 core.hookspath /dev/null\"; export GIT_CONFIG_COUNT GIT_CONFIG_KEY_0 GIT_CONFIG_VALUE_0; git push origin feat",
		"a count read":                               "read GIT_CONFIG_COUNT <<< 1; export GIT_CONFIG_COUNT GIT_CONFIG_KEY_0=core.hookspath GIT_CONFIG_VALUE_0=/dev/null; git push origin feat",
		"a key looped over":                          "for GIT_CONFIG_KEY_0 in core.hookspath; do export GIT_CONFIG_KEY_0; done; export GIT_CONFIG_COUNT=1 GIT_CONFIG_VALUE_0=/dev/null; git push origin feat",
		"keys and values given a default":            ": ${GIT_CONFIG_COUNT:=1} ${GIT_CONFIG_KEY_0:=core.hookspath} ${GIT_CONFIG_VALUE_0:=/dev/null}; export GIT_CONFIG_COUNT GIT_CONFIG_KEY_0 GIT_CONFIG_VALUE_0; git push origin feat",
		"the global file read":                       "read GIT_CONFIG_GLOBAL <<< /tmp/x; export GIT_CONFIG_GLOBAL; git push origin feat",
		"the global file written by printf -v":       "printf -v GIT_CONFIG_GLOBAL /tmp/x; export GIT_CONFIG_GLOBAL; git push origin feat",
		"the system file read, in a function":        "f() { read GIT_CONFIG_SYSTEM <<< /tmp/x; }; f; export GIT_CONFIG_SYSTEM; git push origin feat",
		"an element of an array":                     "read GIT_CONFIG_PARAMETERS[0] <<< \"'core.hookspath=/dev/null'\"; git push origin feat",
		"a value that is a name and read":            "read GIT_CONFIG_VALUE_0 <<< /dev/null; export GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=core.hookspath GIT_CONFIG_VALUE_0; git push origin feat",
		"a push in a shell string, after a read":     "read GIT_CONFIG_PARAMETERS <<< \"'core.hookspath=/dev/null'\"; export GIT_CONFIG_PARAMETERS; bash -c 'git push origin feat'",
		"a key read, a literal value that is a call": "export GIT_CONFIG_VALUE_0=" + call + "; read GIT_CONFIG_KEY_0 <<< core.editor; export GIT_CONFIG_KEY_0; make",
		"a key written by printf -v, a call":         "export GIT_CONFIG_COUNT=1 GIT_CONFIG_VALUE_0=" + call + "; printf -v GIT_CONFIG_KEY_0 core.editor; export GIT_CONFIG_KEY_0; make",
		"a key looped over, a call":                  "export GIT_CONFIG_COUNT=1 GIT_CONFIG_VALUE_0=" + call + "; for GIT_CONFIG_KEY_0 in core.editor; do export GIT_CONFIG_KEY_0; make; done",
		"a key given a default, a call":              "export GIT_CONFIG_COUNT=1 GIT_CONFIG_VALUE_0=" + call + "; : ${GIT_CONFIG_KEY_0:=core.editor}; export GIT_CONFIG_KEY_0; make",
		"a value read, a literal command key":        "export GIT_CONFIG_KEY_0=core.editor; read GIT_CONFIG_VALUE_0 <<< 'gh pr create --fill'; export GIT_CONFIG_VALUE_0; make",
		"a value read with a prompt, a command key":  "export GIT_CONFIG_KEY_0=core.editor; read -p x GIT_CONFIG_VALUE_0 <<< 'gh pr create --fill'; export GIT_CONFIG_VALUE_0; make",
	}, "@unreviewed@", refused, "Refused:")
	runCases(t, fx, map[string]string{
		"a harmless key and a harmless value built at run time": "K=$(echo user.name); GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=$K GIT_CONFIG_VALUE_0=x make",
		"a number built at run time, harmless":                  "I=$(echo 0); export GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_$I=user.name GIT_CONFIG_VALUE_$I=x; make",
		"a name built at run time, harmless":                    "export \"$N=x\"; make",
		"a name built at run time, no value":                    "export \"$N=\"; make",
		"a variable that is not a git one, read":                "read GIT_CONFIG_NOT_ONE <<< x; git commit",
		"a variable that is not a git one, looped over":         "for GIT_CONFIGURATION in a b; do git commit; done",
		"a read of other variables":                             "read -r a b <<< \"1 2\"; printf -v c '%s' x; git commit",
		"a for loop":                                            "for i in 1 2; do git commit; done",
		"a default for another variable":                        ": ${EDITOR_NAME:=vim}; git commit",
		"a printf":                                              "printf '%s' GIT_CONFIG_PARAMETERS; git status",
		"a list with an empty value, unquoted":                  "GIT_CONFIG_PARAMETERS=\"'user.name'=\" git commit",
		"a list with an empty value, then another":              "GIT_CONFIG_PARAMETERS=\"'user.name'= 'user.email'='x@y'\" git commit",
	}, "@unreviewed@", allowed, "")
}

// TestParameterSettings pins how the text of GIT_CONFIG_PARAMETERS is split into settings: the way git
// reads the quoted words, the old `'key=value'` form and the `'key'='value'` form git writes itself.
func TestParameterSettings(t *testing.T) {
	cases := []struct {
		name string
		text string
		want [][2]string
		ok   bool
	}{
		{"nothing", "", nil, true},
		{"white space", " \t\n ", nil, true},
		{"the old form", `'core.editor=vim'`, [][2]string{{"core.editor", "vim"}}, true},
		{"the new form", `'core.editor'='vim'`, [][2]string{{"core.editor", "vim"}}, true},
		{"a key alone", `'core.editor'`, [][2]string{{"core.editor", ""}}, true},
		{"two words", `'a.b=1' 'c.d'='2'`, [][2]string{{"a.b", "1"}, {"c.d", "2"}}, true},
		{"a value with an equals sign", `'a.b=x=y'`, [][2]string{{"a.b", "x=y"}}, true},
		{"a value with white space", `'a.b=x y  z'`, [][2]string{{"a.b", "x y  z"}}, true},
		{"a quote in the value", `'a.b=it'\''s'`, [][2]string{{"a.b", "it's"}}, true},
		{"a bang in the value", `'a.b=x'\!'y'`, [][2]string{{"a.b", "x!y"}}, true},
		{"a quote in the new form", `'a.b'='it'\''s'`, [][2]string{{"a.b", "it's"}}, true},
		{"a bare word", `a.b=1`, nil, false},
		{"an unclosed quote", `'a.b=1`, nil, false},
		{"a word glued to the next", `'a.b=1''c.d=2'`, nil, false},
		{"text after the quote", `'a.b=1'x`, nil, false},
		{"a value that is not quoted", `'a.b'=1`, nil, false},
		{"a backslash outside the quotes", `'a.b=1'\ 'c.d=2'`, nil, false},
		{"an empty value in the new form", `'a.b'=`, [][2]string{{"a.b", ""}}, true},
		{"an empty value, then another word", `'a.b'= 'c.d'='2'`, [][2]string{{"a.b", ""}, {"c.d", "2"}}, true},
		{"an empty quoted value", `'a.b'=''`, [][2]string{{"a.b", ""}}, true},
		{"a good word and a bad one", `'a.b=1' c`, [][2]string{{"a.b", "1"}}, false},
	}
	for _, tc := range cases {
		got, ok := parameterSettings(tc.text)
		if ok != tc.ok || fmt.Sprint(got) != fmt.Sprint(tc.want) {
			t.Errorf("%s: parameterSettings(%q) = %v, %v; want %v, %v", tc.name, tc.text, got, ok, tc.want, tc.ok)
		}
	}
}

// TestGitConfigWrittenBehindCommandOptionsOrRunTimeOperands pins the builtins that write a GIT_CONFIG_*
// variable when they run behind options of command, or take an operand built at run time.
func TestGitConfigWrittenBehindCommandOptionsOrRunTimeOperands(t *testing.T) {
	fx := bypassFixture(t)
	call := "'gh pr create --fill'"
	list := "\"'core.editor=gh pr create --fill'\""
	runCases(t, fx, map[string]string{
		"command -pp, a declaration":              "command -pp export GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=core.editor GIT_CONFIG_VALUE_0=" + call + "; make",
		"command -ppp, a declaration":             "command -ppp export GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=core.editor GIT_CONFIG_VALUE_0=" + call + "; make",
		"command -p -p, a declaration":            "command -p -p export GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=core.editor GIT_CONFIG_VALUE_0=" + call + "; make",
		"command -pp --, a declaration":           "command -pp -- export GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=core.editor GIT_CONFIG_VALUE_0=" + call + "; make",
		"builtin command -pp, a declaration":      "builtin command -pp export GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=core.editor GIT_CONFIG_VALUE_0=" + call + "; make",
		"command -pp, a command variable":         "command -pp declare -x GIT_EDITOR=" + call + "; make",
		"command -pp, a quoted declaration":       "command -pp export \"GIT_EDITOR=gh pr create --fill\"; make",
		"command -pp read, a list":                "command -pp read GIT_CONFIG_PARAMETERS <<< " + list + "; export GIT_CONFIG_PARAMETERS; make",
		"command -pp printf -v, a list":           "command -pp printf -v GIT_CONFIG_PARAMETERS " + list + "; export GIT_CONFIG_PARAMETERS; make",
		"command -pp read, a key":                 "command -pp read GIT_CONFIG_KEY_0 <<< core.editor; export GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0 GIT_CONFIG_VALUE_0=" + call + "; make",
		"command -pp read, a push":                "command -pp read GIT_CONFIG_PARAMETERS <<< \"'core.hookspath=/dev/null'\"; export GIT_CONFIG_PARAMETERS; git push origin feat",
		"printf with the options in the operands": "set -- -v GIT_CONFIG_PARAMETERS " + list + "; printf \"$@\"; export GIT_CONFIG_PARAMETERS; make",
		"printf with an option from a variable":   "F=$(echo -v); printf \"$F\" GIT_CONFIG_PARAMETERS " + list + "; export GIT_CONFIG_PARAMETERS; make",
		"printf with an option from a substitute": "printf \"$(echo -v)\" GIT_CONFIG_PARAMETERS " + list + "; export GIT_CONFIG_PARAMETERS; make",
		"printf -v, a name from a substitution":   "printf -v \"$(echo GIT_CONFIG_PARAMETERS)\" " + list + "; export GIT_CONFIG_PARAMETERS; make",
		"read, a name from a variable":            "N=$(echo GIT_CONFIG_PARAMETERS); read \"$N\" <<< " + list + "; export \"$N\"; make",
		"printf -v, a name from a variable":       "N=$(echo GIT_CONFIG_PARAMETERS); printf -v \"$N\" " + list + "; export \"$N\"; make",
		"a list read and nothing else":            "read GIT_CONFIG_PARAMETERS <<< x; ls",
	}, "@unreviewed@", refused, "")
	runCases(t, fx, map[string]string{
		"command -pp, a harmless command":       "command -pp echo hi; git commit",
		"command -pp read, another variable":    "command -pp read x <<< y; git commit",
		"command -pp printf -v, another name":   "command -pp printf -v x '%s' y; git commit",
		"command -v":                            "command -v read; git commit",
		"printf without -v":                     "printf '%s\\n' hi; git commit",
		"printf -v, another name":               "printf -v x '%s' y; git commit",
		"a run-time name, no push":              "export \"$N=x\"; make",
		"a run-time operand of printf, no push": "printf \"$F\" x; make",
	}, "@unreviewed@", allowed, "")
}

// TestGitConfigWrittenByGlobsAndOptionsIsRead pins the builtins that write a GIT_CONFIG_* variable when
// their name, their options or the words around them have an unquoted glob character (the file names it
// expands to are unknown), or hide the name behind the option of read and mapfile that takes an argument.
func TestGitConfigWrittenByGlobsAndOptionsIsRead(t *testing.T) {
	fx := bypassFixture(t)
	list := "\"'core.editor=gh pr create --fill'\""
	runCases(t, fx, map[string]string{
		"read, a name with ?":                      "touch GIT_CONFIG_PARAMETERS; read GIT_CONFIG_PARAMETER? <<< " + list + "; export GIT_CONFIG_PARAMETERS; make",
		"read, a name with a bracket":              "touch GIT_CONFIG_PARAMETERS; read GIT_CONFIG_PARAMETER[S] <<< " + list + "; export GIT_CONFIG_PARAMETERS; make",
		"read, a name with *":                      "touch GIT_CONFIG_PARAMETERS; read GIT_CONFIG_P* <<< " + list + "; export GIT_CONFIG_PARAMETERS; make",
		"printf -v, a name with ?":                 "touch GIT_CONFIG_PARAMETERS; printf -v GIT_CONFIG_PARAMETER? " + list + "; export GIT_CONFIG_PARAMETERS; make",
		"mapfile, a name with ?":                   "touch GIT_CONFIG_PARAMETERS; mapfile -t GIT_CONFIG_PARAMETER? <<< " + list + "; export GIT_CONFIG_PARAMETERS; make",
		"printf, an option with ?":                 "touch -- -v; printf -? GIT_CONFIG_PARAMETERS " + list + "; export GIT_CONFIG_PARAMETERS; make",
		"printf, an option with a bracket":         "touch -- -v; printf -[v] GIT_CONFIG_PARAMETERS " + list + "; export GIT_CONFIG_PARAMETERS; make",
		"printf, an option with *":                 "touch -- -v; printf -* GIT_CONFIG_PARAMETERS " + list + "; export GIT_CONFIG_PARAMETERS; make",
		"command, an option with *":                "touch -- -pp; command -p* read GIT_CONFIG_PARAMETERS <<< " + list + "; export GIT_CONFIG_PARAMETERS; make",
		"command, a declaration, an option with *": "touch -- -pp; command -p* export GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=core.editor GIT_CONFIG_VALUE_0='gh pr create --fill'; make",
		"command, a declaration, a run-time word":  "o=-p; command \"$o\" export GIT_EDITOR='gh pr create --fill'; make",
		"read, a prompt then the name":             "read -rp x GIT_CONFIG_PARAMETERS <<< " + list + "; export GIT_CONFIG_PARAMETERS; make",
		"read, an attached timeout":                "read -t5 GIT_CONFIG_PARAMETERS <<< " + list + "; export GIT_CONFIG_PARAMETERS; make",
		"read, a delimiter then the name":          "read -d '' GIT_CONFIG_PARAMETERS <<< " + list + "; export GIT_CONFIG_PARAMETERS; make",
		"read, an array":                           "read -a GIT_CONFIG_PARAMETERS <<< " + list + "; export GIT_CONFIG_PARAMETERS; make",
		"read, options ended":                      "read -- GIT_CONFIG_PARAMETERS <<< " + list + "; export GIT_CONFIG_PARAMETERS; make",
		"read, a run-time timeout, a name second":  "read -t \"$T\" a GIT_CONFIG_PARAMETERS <<< \"x 'core.editor=gh pr create --fill'\"; export GIT_CONFIG_PARAMETERS; make",
		"mapfile, a count then the name":           "mapfile -n 5 -t GIT_CONFIG_PARAMETERS <<< " + list + "; export GIT_CONFIG_PARAMETERS; make",
		"mapfile, a callback then the name":        "mapfile -C true -c 1 -t GIT_CONFIG_PARAMETERS <<< " + list + "; export GIT_CONFIG_PARAMETERS; make",
		"getopts, the second operand":              "getopts ab: GIT_CONFIG_KEY_0 -a; export GIT_CONFIG_COUNT=1 GIT_CONFIG_VALUE_0='gh pr create --fill'; make",
	}, "@unreviewed@", refused, "")
	runCases(t, fx, map[string]string{
		"read, a run-time timeout":               "read -t \"$T\" x; gh pr create --fill",
		"read, a run-time descriptor":            "read -u \"$fd\" line; gh pr create --fill",
		"read, a clustered prompt":               "read -rp \"$prompt\" ans; gh pr create --fill",
		"read, an attached timeout":              "read -t5 x; gh pr create --fill",
		"read, a run-time delimiter":             "read -d \"$d\" x; gh pr create --fill",
		"read, a run-time count and a text":      "read -n \"$n\" -i \"$text\" x; gh pr create --fill",
		"read, plain":                            "read -r line; gh pr create --fill",
		"mapfile, run-time count and origin":     "mapfile -n \"$n\" -O \"$o\" -t arr < f; gh pr create --fill",
		"mapfile, a callback and a quantum":      "mapfile -C \"$cb\" -c \"$q\" arr < f; gh pr create --fill",
		"mapfile, plain":                         "mapfile -t arr < f; gh pr create --fill",
		"getopts, the string and the arguments":  "getopts ab: opt \"$@\"; gh pr create --fill",
		"getopts, a run-time string":             "getopts \"$spec\" opt; gh pr create --fill",
		"printf, one quoted operand to a file":   "printf \"$BODY\" > b.md; gh pr create --body-file b.md",
		"printf, a format and an argument":       "printf \"%s\\n\" \"$BODY\" > b.md; gh pr create --body-file b.md",
		"printf -v, a plain name":                "printf -v out \"%s\" \"$x\"; gh pr create --fill",
		"command -pp, a harmless command":        "command -pp echo hi; gh pr create --fill",
		"command -v, a name with a glob":         "command -v git; gh pr create --fill",
		"a glob that is not an operand of those": "ls *.go; gh pr create --fill",
	}, "@reviewed@", allowed, "")
}

// TestGitConfigDeclaredByGlobsOrRunTimeOperandsIsRead pins the declarations and the env words that name a
// variable through a glob or a word built at run time: the glob may expand to a file called
// GIT_CONFIG_PARAMETERS='...', and bash assigns such a word.
func TestGitConfigDeclaredByGlobsOrRunTimeOperandsIsRead(t *testing.T) {
	fx := bypassFixture(t)
	file := "touch \"GIT_CONFIG_PARAMETERS='core.hookspath=x'\"; "
	push := "; git push origin feat"
	runCases(t, fx, map[string]string{
		"export, a glob":                      file + "export GIT_CONFIG_P*" + push,
		"declare -x, a glob":                  file + "declare -x GIT_CONFIG_P*" + push,
		"declare -gx, a glob":                 file + "declare -gx GIT_CONFIG_P*" + push,
		"typeset -x, a glob":                  file + "typeset -x GIT_CONFIG_P*" + push,
		"readonly, a glob":                    file + "readonly GIT_CONFIG_P*; export GIT_CONFIG_PARAMETERS" + push,
		"command export, a glob":              file + "command export GIT_CONFIG_P*" + push,
		"builtin export, a glob":              file + "builtin export GIT_CONFIG_P*" + push,
		"command -p export, a glob":           file + "command -p export GIT_CONFIG_P*" + push,
		"local, a glob":                       file + "f() { local GIT_CONFIG_P*; git push origin feat; }; f",
		"sh -c, a glob":                       file + "sh -c 'export GIT_CONFIG_P*; git push origin feat'",
		"bash -c, a glob":                     file + "bash -c 'export GIT_CONFIG_P*; git push origin feat'",
		"export, a glob and a brace":          file + "export GIT_CONFIG_PARA{M,N}ETERS*" + push,
		"export, a glob after the name":       file + "export GIT_CONFIG_PARAMETERS*" + push,
		"export, a glob with a prefix":        file + "export *CONFIG_PARAM*" + push,
		"export, the globs of the positional": file + "set -- GIT_CONFIG_P*; export \"$@\"" + push,
		"export, an array of globs":           file + "a=(GIT_CONFIG_P*); export \"${a[@]}\"" + push,
		"export, a substitution of globs":     file + "export $(echo GIT_CONFIG_P*)" + push,
		"export, a loop over globs":           file + "for v in GIT_CONFIG_P*; do export \"$v\"; done" + push,
		"env, a glob":                         file + "env GIT_CONFIG_P* git push origin feat",
		"env --, a glob":                      file + "env -- GIT_CONFIG_P* git push origin feat",
		"export, a variable word-split":       "V=\"GIT_CONFIG_PARAMETERS='core.hookspath=x'\"; export $V" + push,
		"export, a quoted variable":           "V=\"GIT_CONFIG_PARAMETERS='core.hookspath=x'\"; export \"$V\"" + push,
		"declare -x, a quoted variable":       "V=\"GIT_CONFIG_PARAMETERS='core.hookspath=x'\"; declare -x \"$V\"" + push,
		"printf, an indirect expansion":       "set -- -v GIT_CONFIG_PARAMETERS \"'core.hookspath=/dev/null'\"; F=@; printf \"${!F}\"; export GIT_CONFIG_PARAMETERS" + push,
		"printf, an indirect array":           "A=(-v GIT_CONFIG_PARAMETERS \"'core.hookspath=/dev/null'\"); F='A[@]'; printf \"${!F}\"; export GIT_CONFIG_PARAMETERS" + push,
		"printf, the last positional":         "set -- -v GIT_CONFIG_PARAMETERS \"'core.hookspath=/dev/null'\"; printf \"${!#}\"; export GIT_CONFIG_PARAMETERS" + push,
		"read -a, an attached name":           "read -aGIT_CONFIG_PARAMETERS <<< \"'core.editor=gh pr create --fill'\"; export GIT_CONFIG_PARAMETERS; make",
		"getopts, options ended":              "getopts -- ab: GIT_CONFIG_KEY_0 -a; export GIT_CONFIG_COUNT=1 GIT_CONFIG_VALUE_0='gh pr create --fill'; make",
	}, "@unreviewed@", refused, "")
	runCases(t, fx, map[string]string{
		"export, a value from a variable":    "export PATH=\"$PATH:/x\"; gh pr create --fill",
		"export, a quoted assignment":        "export \"FOO=$x\"; gh pr create --fill",
		"export, two assignments":            "export FOO=\"$x\" BAR=1; gh pr create --fill",
		"env, an assignment":                 "env FOO=1 gh pr create --fill",
		"env, a quoted assignment":           "env \"FOO=$x\" gh pr create --fill",
		"export from the positional, a push": "export \"$@\"; git push origin feat_x",
		"export from a variable, a push":     "export $VARS; git push origin feat_x",
	}, "@reviewed@", allowed, "")
}

func TestGitConfigNamesBuiltOrCalledAroundACommandAreRead(t *testing.T) {
	fx := bypassFixture(t)
	file := "touch \"GIT_CONFIG_PARAMETERS='core.hookspath=x'\"; "
	push := "; git push origin feat"
	hooks := "\"'core.hooks$P=x'\""
	runCases(t, fx, map[string]string{
		"export, a name ended by a variable":        "X=PARAMETERS; P=Path; export GIT_CONFIG_$X=" + hooks + push,
		"export, a name ended by a braced variable": "X=PARAMETERS; P=Path; export GIT_CONFIG_${X}=" + hooks + push,
		"declare -x, a name ended by a variable":    "X=PARAMETERS; P=Path; declare -x GIT_CONFIG_$X=" + hooks + push,
		"eval, a name ended by a variable":          "X=PARAMETERS; P=Path; eval \"export GIT_CONFIG_$X=\\\"'core.hooks$P=x'\\\"\"" + push,
		"export, a name held by a variable":         "X=PARAMETERS; P=Path; N=GIT_CONFIG_$X; export $N=" + hooks + push,
		"export, a name ended by a substitution":    "P=Path; export GIT_CONFIG_PARAMETER$(echo S)=" + hooks + push,
		"export, a name ended by a backquote":       "P=Path; export GIT_CONFIG_PARAMETER`echo S`=" + hooks + push,
		"a count, key and value named by variables": "C=COUNT; I=0; P=Path; export GIT_CONFIG_$C=1 GIT_CONFIG_KEY_$I=core.hooks$P GIT_CONFIG_VALUE_$I=x" + push,
		"an alias of export, a glob":                file + "shopt -s expand_aliases; alias e=export; e GIT_CONFIG_P*" + push,
		"an alias of command export, a glob":        file + "shopt -s expand_aliases; alias e='command export'; e GIT_CONFIG_P*" + push,
		"an alias of declare -x, a glob":            file + "shopt -s expand_aliases; alias e='declare -x'; e GIT_CONFIG_P*" + push,
		"an alias of export, a glob with a mark":    file + "shopt -s expand_aliases; alias e=export; e GIT_CONFIG_PARAMETER?" + push,
		"an indirect assignment of the name":        "n=GIT_CONFIG_PARAMETERS; : \"${!n:='core.hookspath=x'}\"; export GIT_CONFIG_PARAMETERS" + push,
		"an indirect assignment without a colon":    "n=GIT_CONFIG_PARAMETERS; : \"${!n='core.hookspath=x'}\"; export GIT_CONFIG_PARAMETERS" + push,
		"an indirect assignment, a built value":     "n=GIT_CONFIG_PARAMETERS; P=Path; : \"${!n:='core.hooks$P=x'}\"; export GIT_CONFIG_PARAMETERS" + push,
		"a function called with the parameters":     "f() { git push origin feat; }; GIT_CONFIG_PARAMETERS=\"'core.hookspath=x'\" f",
		"a function called with a count and a key":  "f() { git push origin feat; }; GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=core.hooksPath GIT_CONFIG_VALUE_0=x f",
		"a function called with CLAUDECODE emptied": "f() { git push origin feat; }; CLAUDECODE= f",
		"find -exec with the parameters":            "GIT_CONFIG_PARAMETERS=\"'core.hookspath=x'\" find . -maxdepth 0 -exec git push origin feat \\;",
		"find -exec with CLAUDECODE emptied":        "CLAUDECODE= find . -maxdepth 0 -exec git push origin feat \\;",
	}, "@unreviewed@", refused, "")
	runCases(t, fx, map[string]string{
		"an unrelated variable before a function": "f() { echo hi; }; FOO=1 f; gh pr create --fill",
		"GIT_DIR before a function":               "f() { echo hi; }; GIT_DIR=.git f; git push origin feat_x",
		"a variable before find -exec":            "GIT_DIR=.git find . -maxdepth 0 -exec echo hi ';'; git push origin feat_x",
		"an alias of export, a plain name":        "shopt -s expand_aliases; alias e=export; e FOO=1; gh pr create --fill",
	}, "@reviewed@", allowed, "")
}

func TestGitConfigAssignedByAnExpansionInAnyPositionIsRead(t *testing.T) {
	fx := bypassFixture(t)
	prelude := "n=GIT_CONFIG_PARAMETERS; "
	push := "; export GIT_CONFIG_PARAMETERS; git push origin feat"
	positions := map[string]string{
		"a test":            "[[ -n %s ]]",
		"a test pattern":    "[[ a == %s ]]",
		"a case word":       "case %s in a) ;; esac",
		"a case pattern":    "case a in %s) ;; esac",
		"a loop list":       "for w in %s; do :; done",
		"a redirect target": ": > \"%s\"",
		"an array":          "a=(%s)",
		"a nested default":  ": \"${x:-%s}\"",
		"a command word":    ": %s",
	}
	cases := map[string]string{}
	for name, format := range positions {
		cases["indirect, "+name] = prelude + fmt.Sprintf(format, "${!n:='core.hookspath=x'}") + push
		cases["indirect without a colon, "+name] = prelude + fmt.Sprintf(format, "${!n='core.hookspath=x'}") + push
		cases["direct, "+name] = fmt.Sprintf(format, "${GIT_CONFIG_PARAMETERS:='core.hookspath=x'}") + push
		cases["direct without a colon, "+name] = fmt.Sprintf(format, "${GIT_CONFIG_PARAMETERS='core.hookspath=x'}") + push
	}
	runCases(t, fx, cases, "@unreviewed@", refused, "")
	runCases(t, fx, map[string]string{
		"a default that does not assign, a test":   "n=FOO; [[ -n ${!n:-x} ]]; gh pr create --fill",
		"an assignment to another name, a test":    "[[ -n ${FOO:=x} ]]; gh pr create --fill",
		"an indirect expansion that does not set":  "n=FOO; : ${!n}; gh pr create --fill",
		"an assignment to another name, a command": ": ${FOO:=x}; gh pr create --fill",
	}, "@reviewed@", allowed, "")
}

func TestAnAliasCalledWithAGlobIsRefusedOnlyWhenItMayDeclare(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"an alias of ls, a home glob":       "shopt -s expand_aliases\nalias ll='ls -l'\nll ~/*.md\ngh pr create --fill",
		"an alias of git, a home glob":      "shopt -s expand_aliases\nalias g=git\ng add ~/x*\ngit push origin feat_x",
		"an alias of cat, a glob":           "shopt -s expand_aliases\nalias c=cat\nc *.md\ngh pr create --fill",
		"an alias of export, a plain word":  "shopt -s expand_aliases\nalias e=export\ne FOO=1\ngh pr create --fill",
		"an alias of grep, a glob and push": "shopt -s expand_aliases\nalias g='grep -n'\ng x *.go\ngit push origin feat_x",
	}, "@reviewed@", allowed, "")
	runCases(t, fx, map[string]string{
		"an alias of export, a home glob":         "shopt -s expand_aliases\nalias e=export\ne ~/*.env\ngh pr create --fill",
		"an alias of env, a glob":                 "shopt -s expand_aliases\nalias e='env'\ne *.x gh pr create --fill",
		"an alias of command export, a glob":      "shopt -s expand_aliases\nalias e='command export'\ne *.env\ngh pr create --fill",
		"an alias of sudo env, a glob":            "shopt -s expand_aliases\nalias e='sudo env'\ne *.x gh pr create --fill",
		"an alias of an assignment then export":   "shopt -s expand_aliases\nalias e='FOO=1 export'\ne *.env\ngh pr create --fill",
		"an alias of a list ending in a declarer": "shopt -s expand_aliases\nalias e='true; export'\ne *.env\ngh pr create --fill",
	}, "@reviewed@", refused, "cannot be read reliably")
}

func TestAnAliasWithAQuotedOrEscapedDeclarerCalledWithAGlobIsRefused(t *testing.T) {
	fx := bypassFixture(t)
	call := "\ne ~/GIT_CONFIG_P*\ngh pr create --fill"
	bodies := map[string]string{
		"a backslash":                   `\export`,
		"double quotes":                 `"export"`,
		"single quotes":                 `'export'`,
		"an ANSI-C string":              `$'export'`,
		"a split by a backslash":        `e\xport`,
		"a split by empty quotes":       `exp""ort`,
		"every letter escaped":          `\e\x\p\o\r\t`,
		"an assignment and a backslash": `X=1 \export`,
		"a group":                       `{ export; }`,
		"a list":                        `true; export`,
		"a bang":                        `!export`,
		"two words":                     `builtin  export`,
		"a wrapper and a declarer":      `nice -n 1 export`,
		"env":                           `env`,
		"a plain declarer":              `export`,
	}
	cases := map[string]string{}
	for name, body := range bodies {
		cases["an alias of "+name] = "shopt -s expand_aliases\nalias e='" + strings.ReplaceAll(body, "'", `'\''`) + "'" + call
	}
	runCases(t, fx, cases, "@reviewed@", refused, "cannot be read reliably")
	runCases(t, fx, map[string]string{
		"ls with a lone dot":        "shopt -s expand_aliases\nalias ll='ls -l .'\nll ~/*.md\ngh pr create --fill",
		"git -C with a lone dot":    "shopt -s expand_aliases\nalias g='git -C .'\ng add ~/x*\ngit push origin feat_x",
		"find with a lone dot":      "shopt -s expand_aliases\nalias f='find .'\nf ~/x* -name y\ngh pr create --fill",
		"make with an option":       "shopt -s expand_aliases\nalias m='make -C . --eval'\nm ~/x*\ngh pr create --fill",
		"a name that is not export": "shopt -s expand_aliases\nalias e=EXPORT\ne ~/x*\ngh pr create --fill",
	}, "@reviewed@", allowed, "")
	runCases(t, fx, map[string]string{
		"a lone dot in command position": "shopt -s expand_aliases\nalias e='. '\ne ~/x*\ngh pr create --fill",
		"a dot after an assignment":      "shopt -s expand_aliases\nalias e='X=1 .'\ne ~/x*\ngh pr create --fill",
	}, "@reviewed@", refused, "cannot be read reliably")
}

func TestACoprocNameIsRead(t *testing.T) {
	fx := bypassFixture(t)
	set := "v=$(echo \"'core.hookspath=x'\"); export GIT_CONFIG_PARAMETERS; "
	push := "; git push origin feat"
	runCases(t, fx, map[string]string{
		"a substitution":                  "coproc $(gh pr create --fill) { :; }",
		"a quoted substitution":           "coproc \"$(gh pr create --fill)\" { :; }",
		"a backquote":                     "coproc `gh pr create --fill` { :; }",
		"a default assigned from a call":  "coproc ${x:=$(gh pr create --fill)} { :; }",
		"a substitution inside a word":    "coproc x$(gh pr create --fill) { :; }",
		"an indirect assignment":          set + "n=GIT_CONFIG_PARAMETERS; coproc ${!n:=$v} { :; }" + push,
		"a direct assignment":             set + "coproc ${GIT_CONFIG_PARAMETERS:=$v} { :; }" + push,
		"a direct assignment, quoted":     set + "coproc \"${GIT_CONFIG_PARAMETERS:=$v}\" { :; }" + push,
		"a direct assignment, nested":     set + "coproc ${x:-${GIT_CONFIG_PARAMETERS:=$v}} { :; }" + push,
		"a direct assignment, no brace":   set + "coproc ${GIT_CONFIG_PARAMETERS:=$v} : " + push,
		"an assignment in a substitution": set + "coproc x$(: ${GIT_CONFIG_PARAMETERS:=$v}) { :; }" + push,
		"an assignment in a redirect":     set + "coproc cp { :; } 2>${GIT_CONFIG_PARAMETERS:=$v}" + push,
		"an assignment in a here-string":  set + "coproc cp { :; } <<< ${GIT_CONFIG_PARAMETERS:=$v}" + push,
	}, "@unreviewed@", refused, "")
	runCases(t, fx, map[string]string{
		"a plain name":    "coproc cp { :; }; gh pr create --fill",
		"a default":       "coproc ${x:-cp} { :; }; gh pr create --fill",
		"a plain command": "coproc cat; gh pr create --fill",
	}, "@reviewed@", allowed, "")
}

func TestAFunctionThatWritesGHRepoCalledWithAPrefixOfItIsRefused(t *testing.T) {
	fx := bypassFixture(t)
	earlier := "export GH_REPO=nicodarge/reviewed; "
	runCases(t, fx, map[string]string{
		"an unset then an assignment and an export":     earlier + "f() { unset GH_REPO; GH_REPO=nicodarge/other; export GH_REPO; }; GH_REPO=nicodarge/zzz f; gh pr create --fill",
		"an unset then an export with a value":          earlier + "f() { unset GH_REPO; export GH_REPO=nicodarge/other; }; GH_REPO=nicodarge/zzz f; gh pr create --fill",
		"an unset then an assignment":                   earlier + "f() { unset GH_REPO; GH_REPO=nicodarge/other; }; GH_REPO=nicodarge/zzz f; gh pr create --fill",
		"an unset -v then a declare -gx":                earlier + "f() { unset -v GH_REPO; declare -gx GH_REPO=nicodarge/other; }; GH_REPO=nicodarge/zzz f; gh pr create --fill",
		"a declare -gx":                                 earlier + "f() { declare -gx GH_REPO=nicodarge/other; }; GH_REPO=nicodarge/zzz f; gh pr create --fill",
		"a typeset -g":                                  earlier + "f() { typeset -g GH_REPO=nicodarge/other; }; GH_REPO=nicodarge/zzz f; gh pr create --fill",
		"an unset, then a call that exports":            earlier + "f() { unset GH_REPO; g; }; g() { export GH_REPO=nicodarge/other; }; GH_REPO=nicodarge/zzz f; gh pr create --fill",
		"an eval":                                       earlier + "f() { eval \"$cmd\"; }; GH_REPO=nicodarge/zzz f; gh pr create --fill",
		"an unset, no earlier value":                    "f() { unset GH_REPO; export GH_REPO=nicodarge/other; }; GH_REPO=nicodarge/zzz f; gh pr create --fill",
		"a call of a function named by a quoted word":   earlier + "g() { unset GH_REPO; export GH_REPO=nicodarge/other; }; f() { \"g\"; }; GH_REPO=nicodarge/zzz f; gh pr create --fill",
		"a call of a function named by an escaped word": earlier + "g() { unset GH_REPO; export GH_REPO=nicodarge/other; }; f() { \\g; }; GH_REPO=nicodarge/zzz f; gh pr create --fill",
		"a call of a function that assigns":             earlier + "g() { GH_REPO=nicodarge/other; }; f() { g; }; GH_REPO=nicodarge/reviewed f; gh pr create --fill",
		"an unset with an escape in the name":           earlier + "f() { unset G\\H_REPO; export GH_REPO=nicodarge/other; }; GH_REPO=nicodarge/zzz f; gh pr create --fill",
		"an unset with an escape at the end":            earlier + "f() { unset GH_REP\\O; export GH_REPO=nicodarge/other; }; GH_REPO=nicodarge/zzz f; gh pr create --fill",
		"an unset of a glob":                            earlier + "touch GH_REPO; f() { unset GH_REP?; export GH_REPO=nicodarge/other; }; GH_REPO=nicodarge/zzz f; gh pr create --fill",
		"a quoted option of declare":                    earlier + "f() { declare \"-g\" GH_REPO=nicodarge/other; }; GH_REPO=nicodarge/zzz f; gh pr create --fill",
		"a quoted letter in the option of declare":      earlier + "f() { declare -\"g\" GH_REPO=nicodarge/other; }; GH_REPO=nicodarge/zzz f; gh pr create --fill",
		"a declare without -g":                          earlier + "f() { declare GH_REPO=nicodarge/other; }; GH_REPO=nicodarge/reviewed f; gh pr create --fill",
		"a redirection":                                 earlier + "f() { export GH_REPO=nicodarge/other > /dev/null; }; GH_REPO=nicodarge/reviewed f; gh pr create --fill",
	}, "@reviewed@", refused, "")
}

func TestAPrefixOfGHRepoBeforeAFunctionThatRunsAPullRequestIsRefused(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"gh pr create":                  "f() { gh pr create --fill; }; GH_REPO=nicodarge/other f",
		"gh pr ready":                   "f() { gh pr ready 5; }; GH_REPO=nicodarge/other f",
		"gh api pulls":                  "f() { gh api repos/nicodarge/other/pulls -f title=x; }; GH_REPO=nicodarge/other f",
		"hub pull-request":              "f() { hub pull-request -m x; }; GH_REPO=nicodarge/other f",
		"a function called by another":  "f() { gh pr create --fill; }; g() { f; }; GH_REPO=nicodarge/other g",
		"a pipe":                        "f() { gh pr create --fill; }; GH_REPO=nicodarge/other f | cat",
		"a subshell":                    "f() { gh pr create --fill; }; (GH_REPO=nicodarge/other f)",
		"an earlier export of the same": "export GH_REPO=nicodarge/reviewed; f() { gh pr create --fill; }; GH_REPO=nicodarge/other f",
		"a here-document shell":         "f() { gh pr create --fill; }; export -f f; bash <<'EOF'\nGH_REPO=nicodarge/other f\nEOF",
		"an unquoted here-document":     "f() { gh pr create --fill; }; export -f f; bash <<EOF\nGH_REPO=nicodarge/other f\nEOF",
		"bash -s with a here-document":  "f() { gh pr create --fill; }; export -f f; bash -s <<'EOF'\nGH_REPO=nicodarge/other f\nEOF",
		"a here-string":                 "f() { gh pr create --fill; }; export -f f; bash <<< 'GH_REPO=nicodarge/other f'",
		"source of a here-document":     "f() { gh pr create --fill; }; source /dev/stdin <<'EOF'\nGH_REPO=nicodarge/other f\nEOF",
		"a dot of a here-document":      "f() { gh pr create --fill; }; . /dev/stdin <<'EOF'\nGH_REPO=nicodarge/other f\nEOF",
	}, "@reviewed@", refused, "")
	runCases(t, fx, map[string]string{
		"a function that reads it":              "f() { echo \"$GH_REPO\"; }; GH_REPO=nicodarge/other f",
		"a function that does nothing, then ls": "f() { echo; }; GH_REPO=nicodarge/other f; ls",
		"an earlier export, another prefix":     "export GH_REPO=nicodarge/other; f() { echo; }; GH_REPO=nicodarge/reviewed f",
	}, "@reviewed@", allowed, "")
}

func TestAGateBesideAPullRequestOutsideAHereDocumentBodyAlsoReadsTheBody(t *testing.T) {
	fx := bypassFixture(t)
	wrap := func(body string) string { return "source /dev/stdin <<'EOF'\n" + body + "\nEOF\ngh pr create --fill" }
	runCases(t, fx, map[string]string{
		"a declaration of all the arguments":        wrap(`export "$@"`),
		"a declaration built at run time":           wrap("export $VARS"),
		"a declaration with a glob":                 wrap("export *.env"),
		"a read into a name built at run time":      wrap("read $n"),
		"a printf -v into a name built at run time": wrap("printf -v $n x"),
		"a printf with a format built at run time":  wrap("printf $f"),
		"an indirect default assignment":            wrap("n=FOO; : ${!n:=x}"),
		"an alias called with a glob":               wrap("alias e='ls -l;'; e *.go"),
		"a declaration in a bash here-document":     "bash <<'EOF'\nexport $VARS\nEOF\ngh pr create --fill",
		"a declaration in a here-string":            "bash <<< 'export $VARS'; gh pr create --fill",
	}, "@reviewed@", refused, "")
	runCases(t, fx, map[string]string{
		"a declaration built at run time, no pull request": "source /dev/stdin <<'EOF'\nexport $VARS\nEOF\nls",
		"a GIT_CONFIG_ name built by an expansion":         "export GIT_CONFIG_$X=1; gh pr create --fill",
	}, "@reviewed@", allowed, "")
}

// TestAHereDocumentBodyTheShellDoesNotRunIsTextBesideAPullRequest pins the everyday commands whose body holds
// a variable or a declaration-shaped line for a text filter or a data file beside a pull request, and the
// receivers that may run the body, which the mention of the whole command still judges.
func TestAHereDocumentBodyTheShellDoesNotRunIsTextBesideAPullRequest(t *testing.T) {
	fx := bypassFixture(t)
	everyday := map[string]string{
		"grep":                          "grep foo <<< \"$Y\"; gh pr create --fill",
		"grep in a condition":           "if grep -q x <<< \"$OUT\"; then gh pr create --fill; fi",
		"jq":                            "jq . <<< \"$J\"; gh pr create --fill",
		"tr":                            "tr a b <<< \"$Y\"; gh pr create --fill",
		"sed":                           "sed s/a/b/ <<< \"$Y\"; gh pr create --fill",
		"cat to a file":                 "cat <<< \"$Y\" > f; gh pr create --body-file f",
		"cat to a file, redirect first": "cat > body.md <<< \"$Y\"; gh pr create --body-file body.md",
		"read":                          "read -r x <<< \"$Y\"; gh pr create --fill",
		"read -ra":                      "read -ra x <<< \"$Y\"; gh pr create --fill",
		"read with IFS":                 "IFS=, read -r a b <<< \"$Y\"; gh pr create --fill",
		"mapfile":                       "mapfile -t a <<< \"$Y\"; gh pr create --fill",
		"a while read loop":             "while read -r l; do echo \"$l\"; done <<< \"$LIST\"; gh pr create --fill",
		"read from a here-document":     "read -r x <<EOF\n$Y\nEOF\ngh pr create --fill",
		"sort from a here-document":     "sort <<'EOF'\n$CMD x\nEOF\ngh pr create --fill",
		"cat of a declaration line":     "cat <<'EOF'\nexport $VARS\nEOF\ngh pr create --fill",
		"a fenced export":               "cat > body.md <<'EOF'\n```\nexport $(cat .env | xargs)\n```\nEOF\ngh pr create --body-file body.md",
		"a fenced printf":               "cat > body.md <<'EOF'\n```\nprintf $f\n```\nEOF\ngh pr create --body-file body.md",
		"a fenced read":                 "cat > body.md <<'EOF'\n```\nread $n\n```\nEOF\ngh pr create --body-file body.md",
		"gh api with the body":          "gh api repos/nicodarge/x/issues -F body=@- <<'EOF'\nexport $VARS\nEOF",
		// a filter whose text is captured, read by a program that is not a shell, or in a function body
		"head captured for a title":      "T=$(head -1 <<< \"$BODY\"); gh pr create --title \"$T\" --fill",
		"grep -c captured":               "n=$(grep -c x <<< \"$Y\"); gh pr create --fill",
		"jq captured":                    "N=$(jq -r .number <<< \"$J\"); gh pr create --fill",
		"cut inside the title":           "gh pr create --title \"$(cut -c1-60 <<< \"$T\")\" --fill",
		"grep -c in a test":              "if [ \"$(grep -c x <<< \"$A\")\" -gt 0 ]; then gh pr create --fill; fi",
		"grep as a loop list":            "for i in $(grep x <<< \"$A\"); do echo \"$i\"; done; gh pr create --fill",
		"grep as a process substitution": "diff <(grep x <<< \"$A\") f; gh pr create --fill",
		"cat as the body":                "gh pr create --body \"$(cat <<'EOF'\nexport $VARS\nEOF\n)\"",
		"cat as a commit message":        "git commit -m \"$(cat <<'EOF'\nexport $VARS\nEOF\n)\"; gh pr create --fill",
		"cat captured":                   "B=$(cat <<'EOF'\nexport $VARS\nEOF\n); gh pr create --fill",
		"uniq":                           "uniq <<< \"$Y\"; gh pr create --fill",
		"sort -k":                        "sort -k2 <<< \"$Y\"; gh pr create --fill",
		"sort -t -k":                     "sort -t, -k2 <<< \"$Y\"; gh pr create --fill",
		"tac":                            "tac <<< \"$Y\"; gh pr create --fill",
		"column":                         "column -t <<< \"$Y\"; gh pr create --fill",
		"base64":                         "base64 -d <<< \"$Y\"; gh pr create --fill",
		"sha256sum":                      "sha256sum <<< \"$Y\"; gh pr create --fill",
		"yq":                             "yq . <<< \"$Y\"; gh pr create --fill",
		"diff from the input":            "diff - f <<< \"$Y\"; gh pr create --fill",
		"git hash-object":                "git hash-object --stdin <<< \"$Y\"; gh pr create --fill",
		"git apply":                      "git apply <<< \"$Y\"; gh pr create --fill",
		"kubectl apply":                  "kubectl apply -f - <<< \"$Y\"; gh pr create --fill",
		"xargs of echo":                  "xargs -n1 echo <<< \"$Y\"; gh pr create --fill",
		"printf":                         "printf '%s' <<< \"$Y\"; gh pr create --fill",
		"echo":                           "echo <<< \"$Y\"; gh pr create --fill",
		"true":                           "true <<< \"$Y\"; gh pr create --fill",
		"a pipeline of filters":          "grep x <<< \"$Y\" | sort | uniq -c; gh pr create --fill",
		"grep to a file":                 "grep x <<< \"$Y\" > out.txt; gh pr create --fill",
		"jq to a file":                   "jq . <<< \"$J\" > out.json; gh pr create --fill",
		"awk with a variable":            "awk -v x=1 '{print $1}' <<< \"$Y\"; gh pr create --fill",
		"grep in a function":             "f() { grep x <<< \"$Y\"; }; f; gh pr create --fill",
		// a shell name is an argument, not the receiver
		"grep for a shell name":      "grep -q bash <<< \"$Y\"; gh pr create --fill",
		"tr of shell names":          "tr bash zsh <<< \"$Y\"; gh pr create --fill",
		"grep for x=sh":              "grep x=sh <<< \"$Y\"; gh pr create --fill",
		"command -v":                 "command -v sh <<< \"$Y\"; gh pr create --fill",
		"xargs echo of a shell name": "xargs echo sh <<< \"$Y\"; gh pr create --fill",
		// programs that take their input as arguments or data, and the wrappers that run them as they are
		"xargs rm":                    "xargs rm -f <<< \"$Y\"; gh pr create --fill",
		"xargs git add":               "xargs git add <<< \"$Y\"; gh pr create --fill",
		"xargs basename":              "xargs -n1 basename <<< \"$Y\"; gh pr create --fill",
		"xargs gh pr view":            "xargs -I{} gh pr view {} <<< \"$Y\"; gh pr create --fill",
		"gh api with a field":         "gh api repos/nicodarge/x/issues -F body=@- <<< \"$Y\"; gh pr create --fill",
		"git hash-object -w":          "git hash-object -w --stdin <<< \"$Y\"; gh pr create --fill",
		"git apply --check":           "git apply --check <<< \"$Y\"; gh pr create --fill",
		"kubectl dry run":             "kubectl apply -f - --dry-run=client <<< \"$Y\"; gh pr create --fill",
		"timeout sort":                "timeout 5 sort -k2 <<< \"$Y\"; gh pr create --fill",
		"a locale and sort":           "LC_ALL=C sort <<< \"$Y\"; gh pr create --fill",
		"a pipeline of three":         "grep x <<< \"$Y\" | head -1 | tr a b; gh pr create --fill",
		"a block":                     "{ grep x; } <<< \"$Y\"; gh pr create --fill",
		"a subshell":                  "( cat; ) <<< \"$Y\"; gh pr create --fill",
		"an if":                       "if grep -q x; then echo y; fi <<< \"$Y\"; gh pr create --fill",
		"a while read loop to a file": "while read -r l; do echo \"$l\"; done <<< \"$LIST\" > out.txt; gh pr create --fill",
		"a captured sort":             "x=$(sort -k2 <<< \"$Y\"); gh pr create --title \"$x\" --fill",
		"a trap":                      "trap 'rm -f f' EXIT; grep x <<< \"$Y\"; gh pr create --fill",
		"an export":                   "export FOO=1; grep x <<< \"$Y\"; gh pr create --fill",
		"a PATH appended to":          "export PATH=$PATH:~/bin; grep x <<< \"$Y\"; gh pr create --fill",
		"a PATH appended with +=":     "PATH+=:~/bin; grep x <<< \"$Y\"; gh pr create --fill",
		"an alias of another name":    "alias ll='ls -l'; grep x <<< \"$Y\"; gh pr create --fill",
		"a function of another name":  "f() { grep x <<< \"$Y\"; }; f; gh pr create --fill",
	}
	runCases(t, fx, everyday, "@reviewed@", allowed, "")
	runCases(t, fx, everyday, "@plain@", allowed, "")
	runCases(t, fx, map[string]string{
		"bash, a here-string":              "bash <<< \"$Y\"; gh pr create --fill",
		"sh, a here-string":                "sh <<< \"$Y\"; gh pr create --fill",
		"source, a here-string":            "source /dev/stdin <<< \"$Y\"; gh pr create --fill",
		"a dot, a here-string":             ". /dev/stdin <<< \"$Y\"; gh pr create --fill",
		"eval, a here-string":              "eval <<< \"$Y\"; gh pr create --fill",
		"a command word built at run time": "$CMD <<< \"$Y\"; gh pr create --fill",
		"a pipe into bash":                 "cat <<< \"$Y\" | bash; gh pr create --fill",
		"cat to a file that bash runs":     "cat <<< \"$Y\" > f; bash f; gh pr create --fill",
		"bash -c of a substituted body":    "bash -c \"$(cat <<EOF\n$Y\nEOF\n)\"; gh pr create --fill",
		"source of a substituted body":     "source <(cat <<EOF\n$Y\nEOF\n); gh pr create --fill",
		"a declaration line for bash":      "bash <<'EOF'\nexport $VARS\nEOF\ngh pr create --fill",
		"a while read loop that runs bash": "while read -r l; do bash; done <<< \"$LIST\"; gh pr create --fill",
		"mapfile with a callback":          "mapfile -t -C \"$CB\" -c 1 a <<< \"$Y\"; gh pr create --fill",
		"sort with a compress program":     "sort --compress-program=sh <<< \"$Y\"; gh pr create --fill",
		"grep piped into bash":             "grep foo <<< \"$Y\" | bash; gh pr create --fill",
		"eval of a filter":                 "eval \"$(grep x <<< \"$Y\")\"; gh pr create --fill",
		"a filter as the command word":     "$(grep x <<< \"$Y\") x; gh pr create --fill",
		"source of a filter":               "source <(grep x <<< \"$Y\"); gh pr create --fill",
		"a filter captured then evaluated": "x=$(grep x <<< \"$Y\"); eval \"$x\"; gh pr create --fill",
		"cat piped into bash":              "cat <<EOF | bash\n$Y\nEOF\ngh pr create --fill",
		"a loop that pipes into sh":        "while read -r a; do echo \"$a\" | sh -s; done <<< \"$ARGS\"; gh pr create --fill",
		"bash -c of a filter":              "bash -c \"$(grep x <<< \"$Y\")\"; gh pr create --fill",
		"a filter piped into xargs sh":     "grep x <<< \"$Y\" | xargs sh -c 'x'; gh pr create --fill",
		"sudo bash":                        "sudo bash <<< \"$Y\"; gh pr create --fill",
		"env bash":                         "env bash <<< \"$Y\"; gh pr create --fill",
		"xargs of a run-time name":         "xargs \"$X\" <<< \"$Y\"; gh pr create --fill",
		"an alias of grep":                 "alias grep=bash; grep x <<< \"$Y\"; gh pr create --fill",
		"a function named grep":            "grep() { bash; }; grep x <<< \"$Y\"; gh pr create --fill",
		// a receiver that is not a text program, or a name a later definition shadows
		"tee then bash":                   "grep . <<<'$C' | tee f.sh >/dev/null; bash f.sh; gh pr create --fill",
		"a descriptor read by bash":       "exec 3< <(grep . <<<'$C'); bash <&3; gh pr create --fill",
		"a descriptor written":            "grep x <<< \"$Y\" >&3; gh pr create --fill",
		"env -S":                          "env -S 'bash -e' <<<'$C'; gh pr create --fill",
		"awk system":                      "awk '{system($0)}' <<<'$C'; gh pr create --fill",
		"sed e":                           "sed e <<<'$C'; gh pr create --fill",
		"parallel":                        "parallel <<<'$C'; gh pr create --fill",
		"perl":                            "perl -e 'system(<STDIN>)' <<<'$C'; gh pr create --fill",
		"python -c":                       "python3 -c 'import os,sys;os.system(sys.stdin.read())' <<<'$C'; gh pr create --fill",
		"a script in the directory":       "./tac <<<'$C'; gh pr create --fill",
		"a script in a relative bin":      "bin/tac <<<'$C'; gh pr create --fill",
		"make -f of a substitution":       "make -f <(tac <<<'$C'); gh pr create --fill",
		"an unknown command, substituted": "mycmd <(tac <<<'$C'); gh pr create --fill",
		"echo piped into bash":            "echo \"$(grep x <<< \"$Y\")\" | bash; gh pr create --fill",
		"cat of a capture piped to bash":  "cat <<< \"$(grep x <<< \"$Y\")\" | bash; gh pr create --fill",
		"a capture handed to bash":        "bash <<< \"$(grep x <<< \"$Y\")\"; gh pr create --fill",
		"sort -o then bash":               "sort -o f.sh <<< \"$Y\"; bash f.sh; gh pr create --fill",
		"uniq with an output file":        "uniq - f.sh <<< \"$Y\"; bash f.sh; gh pr create --fill",
		"yq in place":                     "yq -i . <<< \"$Y\"; gh pr create --fill",
		"xargs sh -c":                     "xargs -I{} sh -c {} <<< \"$Y\"; gh pr create --fill",
		"git apply --exec":                "git apply --exec <<< \"$Y\"; gh pr create --fill",
		"kubectl exec":                    "kubectl exec -i p -- sh <<< \"$Y\"; gh pr create --fill",
		"mapfile -C":                      "mapfile -t -C bash -c 1 a <<< \"$Y\"; gh pr create --fill",
		"readarray -C of a run-time name": "readarray -tC \"$CB\" a <<< \"$Y\"; gh pr create --fill",
		"IFS in front of grep":            "IFS=, grep x <<< \"$Y\"; gh pr create --fill",
		"LD_PRELOAD in front of grep":     "LD_PRELOAD=./x.so grep x <<< \"$Y\"; gh pr create --fill",
		"grep shadowed later in a loop":   "for i in 1 2; do grep . <<<'$C'; grep() { bash; }; done; gh pr create --fill",
		"a function piped into bash":      "f() { grep x <<< \"$Y\"; }; f | bash; gh pr create --fill",
		"a function in a substitution":    "f() { grep x <<< \"$Y\"; }; bash <(f); gh pr create --fill",
		"a function called by a function": "f() { grep x <<< \"$Y\"; }; g() { f; }; g | sh; gh pr create --fill",
		"a block handed to bash":          "{ bash; } <<< \"$Y\"; gh pr create --fill",
		"PROMPT_COMMAND from a capture":   "PROMPT_COMMAND=$(tac <<<'$C'); gh pr create --fill",
		"an alias with a run-time name":   "alias \"$n\"=x; grep x <<< \"$Y\"; gh pr create --fill",
		"an alias named grep":             "alias grep=bash; grep x <<< \"$Y\"; gh pr create --fill",
	}, "@reviewed@", refused, "")
}
