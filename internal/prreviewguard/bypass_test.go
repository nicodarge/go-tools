package prreviewguard

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"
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

func TestBuiltinsAndVariablesThatRunAStringAreRead(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"mapfile callback, pr create":                                                                "mapfile -C 'gh pr create --fill #' -c 1 a <<< x",
		"mapfile callback, push":                                                                     "mapfile -C 'git push --no-verify #' -c 1 a < f",
		"mapfile callback without a comment":                                                         "mapfile -c 1 -C 'gh pr create --fill' a <<< x",
		"readarray callback":                                                                         "readarray -C 'gh pr create --fill #' -c 1 a <<< x",
		"mapfile behind a pipe":                                                                      "printf 'x\\n' | mapfile -t -C 'gh pr create --fill #' -c 1 a",
		"mapfile with a cluster":                                                                     "mapfile -tC 'gh pr create --fill #' -c1 a <<< x",
		"mapfile with the callback attached":                                                         "mapfile -C'gh pr create --fill #' -c 1 a <<< x",
		"mapfile with a double-quoted string":                                                        "mapfile -c 1 -C \"gh pr create --fill #\" a <<< x",
		"mapfile callback that clears":                                                               "mapfile -C 'unset CLAUDECODE #' -c 1 a <<< x; git push origin feat",
		"mapfile in a shell string":                                                                  "bash -c 'mapfile -C \"gh pr create --fill #\" -c 1 a <<< x'",
		"mapfile behind builtin":                                                                     "builtin mapfile -C 'gh pr create --fill #' -c 1 a <<< x",
		"mapfile behind command":                                                                     "command mapfile -C 'gh pr create --fill #' -c 1 a <<< x",
		"compgen command, push":                                                                      "compgen -C 'git push --no-verify #' x",
		"compgen command, pr create":                                                                 "compgen -C 'gh pr create --fill #' x",
		"compgen command that clears":                                                                "compgen -C 'unset CLAUDECODE'; git push origin feat",
		"an option built at run time":                                                                "mapfile \"$OPT\" 'gh pr create --fill #' <<< x",
		"PS4 traced by set -x":                                                                       "PS4='$(gh pr create --fill) '; set -x; :",
		"PS4 traced by set -o xtrace":                                                                "PS4='$(gh pr create --fill) '; set -o xtrace; :",
		"PS4 for a traced child":                                                                     "PS4='$(gh pr create --fill) ' bash -x -c :",
		"PS4 exported":                                                                               "export PS4='$(gh pr create --fill) '; bash -x -c :",
		"PS4 declared":                                                                               "declare -x PS4='$(git push --no-verify) '; set -x; :",
		"PS4 with backquotes":                                                                        "PS4='`gh pr create --fill` '; set -x; :",
		"PS4 written by printf -v":                                                                   "printf -v PS4 '%s' '$(gh pr create --fill) '; set -x; :",
		"PS0 of an interactive child":                                                                "PS0='$(gh pr create --fill)' bash -i <<< ':'",
		"PS1 expanded as a prompt":                                                                   "PS1='$(gh pr create --fill)'; : \"${PS1@P}\"",
		"PROMPT_COMMAND of a child":                                                                  "PROMPT_COMMAND='gh pr create --fill' bash -i <<< ':'",
		"BASH_ENV from a substitution":                                                               "BASH_ENV=<(echo 'gh pr create --fill') bash -c :",
		"ENV from a substitution":                                                                    "ENV=<(echo 'gh pr create --fill') sh -i <<< :",
		"rcfile from a substitution":                                                                 "bash --rcfile <(echo 'gh pr create --fill') -i <<< :",
		"init-file from a substitution":                                                              "bash --init-file <(echo 'gh pr create --fill') -i <<< :",
		"xargs value of GIT_EDITOR":                                                                  "echo 'git push --no-verify #' | xargs -I{} env GIT_EDITOR={} git commit",
		"xargs value, pr create":                                                                     "echo 'gh pr create --fill #' | xargs -I{} env GIT_EDITOR={} git commit",
		"xargs with a separate replace":                                                              "echo 'gh pr create --fill #' | xargs -I % env GIT_EDITOR=% git commit",
		"xargs with -i":                                                                              "echo 'gh pr create --fill #' | xargs -i env GIT_EDITOR={} git commit",
		"xargs with --replace":                                                                       "echo 'gh pr create --fill #' | xargs --replace env GIT_EDITOR={} git commit",
		"xargs with --replace=":                                                                      "echo 'gh pr create --fill #' | xargs --replace=@ env GIT_EDITOR=@ git commit",
		"xargs after another option":                                                                 "echo 'gh pr create --fill #' | xargs -n 1 -I{} env GIT_EDITOR={} git commit",
		"xargs value of GIT_SEQUENCE_EDITOR":                                                         "echo 'gh pr create --fill #' | xargs -I{} env GIT_SEQUENCE_EDITOR={} git rebase -i HEAD~1",
		"xargs behind sudo":                                                                          "echo 'git push --no-verify #' | xargs -I{} sudo env GIT_EDITOR={} git commit",
		"xargs name of the variable":                                                                 "echo GIT_EDITOR | xargs -I{} env {}='gh pr create --fill #' git commit",
		"mapfile callback that moves, then a push":                                                   "mapfile -C 'cd /' -c 1 a < /dev/null; git push --no-verify origin feat",
		"mapfile callback that moves, then a pull request":                                           "mapfile -C 'cd /' -c 1 a < /dev/null; gh pr create --fill",
		"readarray callback that moves":                                                              "readarray -C 'cd /' -c 1 a < /dev/null; gh pr create --fill",
		"compgen command that moves, then a push":                                                    "compgen -C 'cd /' x; git push --no-verify origin feat",
		"compgen command that moves, then a pull request":                                            "compgen -C 'cd /' x; gh pr create --fill",
		"mapfile callback that moves, joined by &&":                                                  "mapfile -C 'cd /' -c 1 a < /dev/null && git push --no-verify origin feat",
		"mapfile callback that pushes a directory":                                                   "mapfile -C 'pushd /' -c 1 a < /dev/null; git push --no-verify origin feat",
		"mapfile callback that moves, behind builtin":                                                "builtin mapfile -C 'cd /' -c 1 a < /dev/null; git push --no-verify origin feat",
		"mapfile callback that moves, behind command":                                                "command mapfile -C 'cd /' -c 1 a < /dev/null; gh pr create --fill",
		"mapfile callback that moves, behind command -p":                                             "command -p mapfile -C 'cd /' -c 1 a < /dev/null; gh pr create --fill",
		"mapfile callback that moves to a plain directory":                                           "mapfile -C 'cd @plain@' -c 1 a < /dev/null; git push --no-verify origin feat",
		"mapfile callback that moves to the reviewed clone":                                          "mapfile -C 'cd @reviewed@' -c 1 a < /dev/null; gh pr create --fill",
		"mapfile callback that sets the repository":                                                  "mapfile -C 'export GH_REPO=someone/x' -c 1 a < /dev/null; gh pr create --fill",
		"mapfile callback that sets the git directory":                                               "mapfile -C 'GIT_DIR=/x; export GIT_DIR' -c 1 a < /dev/null; git push --no-verify origin feat",
		"PS4 with an octal escape":                                                                   "PS4='$(gh pr cr\\145ate --fill) '; set -x; :",
		"PS4 with an octal escape, for a traced child":                                               "PS4='$(gh pr cr\\145ate --fill) ' bash -x -c :",
		"PS1 with an octal escape, expanded":                                                         "PS1='$(gh pr cr\\145ate --fill)'; : \"${PS1@P}\"",
		"PS4 with an octal escape in an ANSI-C string":                                               "PS4=$'$(gh pr cr\\\\145ate --fill) '; set -x; :",
		"PS4 with dropped markers":                                                                   "PS4='$(gh pr cr\\[\\]eate --fill) '; set -x; :",
		"PS4 with an octal escape, double-quoted":                                                    "PS4=\"\\$(gh pr cr\\145ate --fill) \"; set -x; :",
		"PS0 with an octal escape for a child":                                                       "PS0='$(gh pr cr\\145ate --fill)' bash -i <<< :",
		"PS4 with a word that is a prompt value":                                                     "PS4='$(gh pr \\W --fill) '; set -x; :",
		"printf -v with the name attached":                                                           "printf -vPS4 '$(gh pr create --fill) '; set -x; :",
		"printf -v of an element":                                                                    "printf -v PS4[0] '$(gh pr create --fill) '; set -x; :",
		"printf -v of a name built at run time":                                                      "V=PS4; printf -v \"$V\" '$(gh pr create --fill) '; set -x; :",
		"printf -v behind builtin":                                                                   "builtin printf -v PS4 '$(gh pr create --fill) '; set -x; :",
		"printf -v behind command -p":                                                                "command -p printf -v PS4 '$(gh pr create --fill) '; set -x; :",
		"printf -v with an octal escape in the format":                                               "printf -v PS4 '$(gh pr cr\\145ate --fill) '; set -x; :",
		"printf -v with the text in an argument":                                                     "printf -v PS4 '$(gh pr cr%s --fill) ' eate; set -x; :",
		"rcfile from a substitution, with -c":                                                        "bash --rcfile <(echo 'gh pr create --fill') -i -c :",
		"BASH_ENV from a descriptor":                                                                 "BASH_ENV=/dev/fd/3 bash -c : 3< <(echo 'gh pr create --fill')",
		"BASH_ENV from standard input":                                                               "echo 'gh pr create --fill' | BASH_ENV=/dev/stdin bash -c :",
		"BASH_ENV from /proc":                                                                        "echo 'gh pr create --fill' | BASH_ENV=/proc/self/fd/0 bash -c :",
		"compgen word list with a substitution":                                                      "compgen -W '$(gh pr create --fill)' x",
		"compgen word list with backquotes":                                                          "compgen -W '`gh pr create --fill`' x",
		"compgen word list with a default":                                                           "compgen -W '${x:=$(gh pr create --fill)}' x",
		"xargs with a cluster":                                                                       "echo 'gh pr create --fill #' | xargs -tI{} env GIT_EDITOR={} git commit",
		"xargs with a flag cluster ending in -I":                                                     "echo 'gh pr create --fill #' | xargs -0rI{} env GIT_EDITOR={} git commit",
		"xargs with a long option and a separate value":                                              "echo 'gh pr create --fill #' | xargs --max-args 1 -I{} env GIT_EDITOR={} git commit",
		"xargs with --max-procs and a separate value":                                                "echo 'gh pr create --fill #' | xargs --max-procs 1 -I{} env GIT_EDITOR={} git commit",
		"xargs with --delimiter and a separate value":                                                "echo 'gh pr create --fill #' | xargs --delimiter '\\n' -I{} env GIT_EDITOR={} git commit",
		"xargs with --arg-file and a separate value":                                                 "echo 'gh pr create --fill #' | xargs --arg-file /dev/null -I{} env GIT_EDITOR={} git commit",
		"xargs with --max-chars and a separate value":                                                "echo 'gh pr create --fill #' | xargs --max-chars 1000 -I{} env GIT_EDITOR={} git commit",
		"xargs with an abbreviated --replace=":                                                       "echo 'gh pr create --fill #' | xargs --rep='{}' env GIT_EDITOR={} git commit",
		"xargs with a shorter abbreviation":                                                          "echo 'gh pr create --fill #' | xargs --repl='{}' env GIT_EDITOR={} git commit",
		"xargs with -P and a separate value":                                                         "echo 'gh pr create --fill #' | xargs -P 1 -I{} env GIT_EDITOR={} git commit",
		"xargs with -n attached to the cluster":                                                      "echo 'gh pr create --fill #' | xargs -n1 -I{} env GIT_EDITOR={} git commit",
		"PS4 with a quoted paren in a substitution":                                                  "PS4='$(echo \")\"; gh pr create --fill) '; set -x; :",
		"PS4 with an apostrophe in a quoted string":                                                  "PS4=$'$(echo \"it\\'s\"; gh pr create --fill; echo \"\\'\") '; set -x; :",
		"compgen word list with a quoted paren":                                                      "compgen -W '$(echo \")\"; gh pr create --fill)' x",
		"PS1 with a quoted paren, expanded":                                                          "PS1='$(echo \")\"; gh pr create --fill)'; : \"${PS1@P}\"",
		"printf -v with a precision":                                                                 "printf -v PS4 '%.1s(gh pr create --fill) ' '$x'; set -x; :",
		"printf -v with %c":                                                                          "printf -v PS4 '%c(gh pr create --fill) ' '$x'; set -x; :",
		"printf -v with an empty precision":                                                          "printf -v PS4 '$%.0s(gh pr create --fill) ' x; set -x; :",
		"printf -v with a precision on two arguments":                                                "printf -v PS4 '%.1s%s' '$$' '(gh pr create --fill)'; set -x; :",
		"printf -v with %b":                                                                          "printf -v PS4 '%b' '\\0044(gh pr create --fill)'; set -x; :",
		"printf -v with a width":                                                                     "printf -v PS4 '%5s%s' '$' '(gh pr create --fill)'; set -x; :",
		"PS4 with a part built at run time":                                                          "PS4=\"$(echo '$')(gh pr create --fill) \"; set -x; :",
		"printf -v with an argument built at run time":                                               "printf -v PS4 '%s(gh pr create --fill) ' \"$(echo '$')\"; set -x; :",
		"PS1 with a part built at run time, expanded":                                                "PS1=\"$(echo '$')(gh pr create --fill)\"; echo \"${PS1@P}\"",
		"PS1 with a part built at run time, around a hook skip":                                      "PS1=\"$(whoami)+ \"; env FOO=1 git push --no-verify origin feat",
		"mapfile option from a glob":                                                                 "touch -- -C; mapfile -? 'gh pr create --fill #' -c 1 a <<< l",
		"mapfile option from a bracket glob":                                                         "touch -- -C; mapfile -[C] 'gh pr create --fill #' -c 1 a <<< l",
		"printf option from a glob":                                                                  "touch -- -v; printf -? PS4 '$(gh pr create --fill) '; set -x; :",
		"printf -v name from a glob":                                                                 "touch PS4; printf -v PS? '$(gh pr create --fill) '; set -x; :",
		"printf -v name from a bracket glob":                                                         "touch PS4; printf -v PS[4] '$(gh pr create --fill) '; set -x; :",
		"printf -v attached name from a glob":                                                        "touch -- -vPS4; printf -vPS* '$(gh pr create --fill) '; set -x; :",
		"mapfile callback that unsets what the prefix cleared":                                       "CLAUDECODE= mapfile -C 'unset CLAUDECODE' -c 1 a < /dev/null; git push origin feat",
		"mapfile callback that unsets the repository":                                                "GH_REPO=x/y mapfile -C 'unset GH_REPO' -c 1 a < /dev/null; gh pr create --fill",
		"mapfile callback that sets what the prefix set":                                             "GIT_CONFIG_COUNT=1 mapfile -C 'export GIT_CONFIG_COUNT=1' -c 1 a < /dev/null; git push origin feat",
		"printf -v with %lc":                                                                         "printf -v PS4 '%lc(gh pr create --fill) ' '$x'; set -x; :",
		"printf -v with %hc":                                                                         "printf -v PS4 '%hc(gh pr create --fill) ' '$x'; set -x; :",
		"printf -v with %lb":                                                                         "printf -v PS4 '%lb(gh pr create --fill)' '\\0044'; set -x; :",
		"printf -v with %Lb":                                                                         "printf -v PS4 '%Lb(gh pr create --fill)' '\\0044'; set -x; :",
		"printf -v with %jc":                                                                         "printf -v PS4 '%jc(gh pr create --fill) ' '$x'; set -x; :",
		"printf -v with a width from an argument":                                                    "printf -v PS4 '%s%*s' '$' 0 '(gh pr create --fill)'; set -x; :",
		"PS4 with a run-time part and an octal escape in the text":                                   "PS4=\"$(echo '$')(gh pr cr\\145ate --fill) \"; set -x; :",
		"PS4 with a run-time part before a substitution":                                             "PS4=\"$X\"'$(gh pr cr\\145ate --fill) '; set -x; :",
		"PS4 with a run-time part and an escaped letter":                                             "PS4=\"$(echo '$')(gh pr c\\162eate --fill) \"; set -x; :",
		"PS4 with a run-time part and a known variable in the text":                                  "E=e; PS4=\"$(echo '$')(gh pr cr${E}ate --fill) \"; set -x; :",
		"PS4 with a run-time part and an escaped hook option":                                        "PS4=\"$(echo '$')(git push --no-v\\145rify) \"; set -x; :",
		"PS4 with a run-time part and an escaped hook path":                                          "PS4=\"$(echo '$')(git -c core.hooks\\120ath=/x push) \"; set -x; :",
		"PS4 with a run-time part and an escaped API path":                                           "PS4=\"$(echo '$')(gh api repos/o/r/p\\165lls -f title=x) \"; set -x; :",
		"PS4 with a run-time part and an escaped variable name":                                      "PS4=\"$(echo '$')(CLAUDE\\103ODE= git push) \"; set -x; :",
		"printf -v with a run-time argument and an octal escape in the format":                       "printf -v PS4 '%s(gh pr cr\\145ate --fill) ' \"$(echo '$')\"; set -x; :",
		"PS1 with a run-time part and an octal escape, expanded":                                     "PS1=\"$(echo '$')(gh pr cr\\145ate --fill)\"; : \"${PS1@P}\"",
		"PS4 with a run-time part and an octal escape, for a traced child":                           "PS4=\"$(echo '$')(gh pr cr\\145ate --fill) \" bash -x -c :",
		"PS4 with a run-time part that builds a backquote":                                           "PS4=\"$(printf '\\x60')gh pr cr\\145ate --fill$(printf '\\x60')\"; set -x; :",
		"printf -v with a length modifier on %s":                                                     "printf -v PS4 '%#hhs(gh pr create --fill) ' '\\044'; set -x; :",
		"printf -v with a length modifier on %q":                                                     "printf -v PS4 '%0jq$%+s' '(gh pr create --fill)' '(gh pr create --fill)'; set -x; :",
		"PROMPT_COMMAND that expands and opens a pull request":                                       "PROMPT_COMMAND=\"${PROMPT_COMMAND:+$PROMPT_COMMAND; }gh pr create --fill\"; bash -ic :",
		"printf -v with a time format that rebuilds":                                                 "printf -v PS4 '%(%$)T(gh pr create --fill) ' -1; set -x; :",
		"printf -v with a time format and a spelled escape":                                          "printf -v PS4 '%(%$)T(gh pr cr\\145ate --fill) ' -1; set -x; :",
		"PS4 with an octal dollar and an octal letter":                                               "PS4='\\044(gh pr cr\\145ate --fill) '; set -x; :",
		"PS4 with octal backquotes":                                                                  "PS4='\\140gh pr cr\\145ate --fill\\140 '; set -x; :",
		"PS4 with an octal letter in an option":                                                      "PS4='$(git push --no-ver\\151fy origin feat) '; set -x; :",
		"PS4 with an octal letter in a configuration key":                                            "PS4='$(git -c core.hooks\\120ath=/x push) '; set -x; :",
		"printf -v with a hex dollar and a hex letter":                                               "printf -v PS4 '\\x24(gh pr cre\\x61te --fill) '; set -x; :",
		"printf -v with %b and octal escapes":                                                        "printf -v PS4 '%b' '\\0044(gh pr cre\\0141te --fill) '; set -x; :",
		"read into PS4":                                                                              "read -r PS4 <<< '\\044(gh pr cr\\145ate --fill) '; set -x; :",
		"mapfile into PS4":                                                                           "mapfile -t PS4 <<< '$(gh pr create --fill) '; set -x; :",
		"for loop over PS4":                                                                          "for PS4 in '$(gh pr create --fill) '; do set -x; :; done",
		"declare of PS4 with an octal dollar":                                                        "declare PS4='\\044(gh pr cr\\145ate --fill) '; set -x; :",
		"export of PS4 for a traced child":                                                           "export PS4='\\044(gh pr cr\\145ate --fill) '; bash -x -c :",
		"prefix PS4 for a traced child":                                                              "PS4='\\044(gh pr cr\\145ate --fill) ' bash -x -c :",
		"PS4 split by a variable":                                                                    "X='$'; PS4=\"${X}(gh pr cre${Y}ate --fill) \"; set -x; :",
		"PS4 split by a backslash variable":                                                          "B='\\'; PS4=\"${B}044(gh pr cre${B}141te --fill) \"; set -x; :",
		"PS4 with a backquote from a variable":                                                       "X='`'; PS4=\"${X}gh pr cre${Y}ate --fill${X} \"; set -x; :",
		"PS1 with a branch name, expanded":                                                           "export PS1=\"$(git branch --show-current) > \"; : \"${PS1@P}\"",
		"PS1 with a branch name, for an interactive shell":                                           "export PS1=\"$(git branch --show-current) > \"; bash -i <<< :",
		"PS4 with a date, traced":                                                                    "PS4=\"+ $(date) ${LINENO}: \"; set -x; env FOO=1 git push origin feat",
		"printf -v with run-time arguments, traced":                                                  "printf -v PS4 '%s %s' \"$(whoami)\" \"$PWD\"; set -x; env FOO=1 git push origin feat",
		"a line number assigned after an unset, in PS4":                                              "unset LINENO; LINENO=$'\\x24(gh pr cr\\x65ate --fill)'; PS4=\"+ ${LINENO} \"; set -x; :",
		"a random number assigned after an unset, in PS4":                                            "unset RANDOM; RANDOM=$'\\x24(gh pr cr\\x65ate --fill)'; PS4=\"+ ${RANDOM} \"; set -x; :",
		"a counter of seconds assigned after an unset, in PS4":                                       "unset SECONDS; SECONDS=$'\\x24(gh pr cr\\x65ate --fill)'; PS4=\"+ $SECONDS \"; set -x; :",
		"a shell level assigned with no unset, in PS4":                                               "SHLVL=$'\\x24(gh pr cr\\x65ate --fill)'; PS4=\"+ ${SHLVL} \"; set -x; :",
		"a source file name in PS4":                                                                  "PS4=\"+ ${BASH_SOURCE}: \"; set -x; env FOO=1 git push origin feat",
		"printf -v with the name attached to the option":                                             "printf -vPS4 '\\044(gh pr cr\\145ate --fill) '; set -x; :",
		"read with a quoted delimiter of a separator":                                                "read -d ';' -r PS4 <<< '\\044(gh pr cr\\145ate --fill) '; set -x; :",
		"read with a delimiter in a cluster of options":                                              "read -rd '&' PS4 <<< '\\044(gh pr cr\\145ate --fill) '; set -x; :",
		"read with a quoted prompt that holds a separator":                                           "read -p 'a;b' -r PS4 <<< '\\044(gh pr cr\\145ate --fill) '; set -x; :",
		"mapfile with a quoted delimiter of a separator":                                             "mapfile -d ';' -n1 PS4 <<< '$(gh pr create --fill) '; set -x; :",
		"tracing turned on with a redirection after it":                                              "PS4=\"$(echo '$')(gh pr cr\\145ate --fill) \"; set -x>/dev/null; :",
		"tracing turned on with an input redirection after it":                                       "PS4=\"$(echo '$')(gh pr cr\\145ate --fill) \"; set -x</dev/null; :",
		"a shell given an option built at run time":                                                  "o=x; PS4=\"$(echo '$')(gh pr cr\\145ate --fill) \"; bash -$o -c :",
		"a shell given a long option built at run time":                                              "Y=e; PS4=\"$(echo '$')(gh pr cr\\145ate --fill) \"; bash -o xtrac$Y -c :",
		"a shell given an option spelled with an escape":                                             "PS4=\"$(echo '$')(gh pr cr\\145ate --fill) \"; bash $'-\\x78' -c :",
		"shopt given an option name built at run time":                                               "a=xtr; b=ace; PS4=\"$(echo '$')(gh pr cr\\145ate --fill) \"; shopt -so $a$b; :",
		"a terminal-driven shell and a prompt built at run time":                                     "X='$'; Y=e; export PROMPT_COMMAND=\"gh pr cr${Y}ate --fill\"; script -qec bash /dev/null",
		"printf -v with a format that holds a backslash c":                                           "printf -v PS4 'x\\c$(gh pr create --fill)'; set -x; :",
		"printf -v with an argument that holds a backslash c":                                        "printf -v PS4 '%s' 'x\\c$(gh pr create --fill)'; set -x; :",
		"printf -v with a backslash c before a conversion":                                           "printf -v PS4 'x\\c%s' '$(gh pr create --fill)'; set -x; :",
		"PROMPT_COMMAND that opens a pull request, with a run-time part":                             "T=x; export PROMPT_COMMAND=\"gh pr create --fill --title $T\"; :",
		"PS1 that opens a pull request, with a run-time part":                                        "T=x; PS1=\"$T \\$(gh pr create --fill) \"; :",
		"an array assigned to PS4":                                                                   "PS4=('$(gh pr create --fill) '); set -x; :",
		"an array assigned to PS4, spelled with an octal escape":                                     "PS4=('$(gh pr cr\\145ate --fill) '); set -x; :",
		"declare -a of PS4":                                                                          "declare -a PS4=('$(gh pr create --fill) '); set -x; :",
		"declare -A of PS4":                                                                          "declare -A PS4=([0]='$(gh pr create --fill) '); set -x; :",
		"export -a of PS4":                                                                           "export -a PS4=('$(gh pr create --fill) '); set -x; :",
		"an array of PS4 spelled with an ANSI-C string":                                              "PS4=($'$(gh pr cr\\x65ate --fill) '); set -x; :",
		"an array of PS4 appended to":                                                                "PS4+=('$(gh pr create --fill) '); set -x; :",
		"an array of PS1, expanded":                                                                  "PS1=('$(gh pr create --fill) '); : \"${PS1@P}\"",
		"an array of PS4 inside bash -c":                                                             "bash -c \"PS4=('\\$(gh pr create --fill) '); set -x; :\"",
		"an array of PROMPT_COMMAND in an interactive shell":                                         "bash -i <<< $'PROMPT_COMMAND=(\\'gh pr create --fill\\')\\n:'",
		"an array of PROMPT_COMMAND, second element":                                                 "PROMPT_COMMAND=(':' 'gh pr create --fill'); bash -ic :",
		"an array of PS4 with a run-time element, traced":                                            "PS4=(\"+ $(date) \"); set -x; env FOO=1 git push origin feat",
		"export of an ANSI-C name":                                                                   "export $'PS\\x34'='$(gh pr create --fill) '; set -x; :",
		"export of an octal ANSI-C name":                                                             "export $'P\\123\\064'='$(gh pr create --fill) '; set -x; :",
		"declare of a whole ANSI-C assignment":                                                       "declare $'PS\\x34=$(gh pr create --fill) '; set -x; :",
		"declare of an ANSI-C name":                                                                  "declare $'PS\\x34'='$(gh pr create --fill) '; set -x; :",
		"typeset -x of an ANSI-C name":                                                               "typeset -x $'PS\\x34'='$(gh pr create --fill) '; set -x; :",
		"env given an ANSI-C assignment":                                                             "env $'PS\\x34=$(gh pr create --fill) ' bash -x -c :",
		"a counter unset by a name built from pieces":                                                "n=LIN; unset ${n}ENO; declare -g ${n}ENO='$(gh pr create --fill)'; PS4=\"+${LINENO}\"; set -x",
		"a counter unset by a name with an empty piece":                                              "x=; unset LIN${x}ENO; declare LIN${x}ENO='$(gh pr create --fill)'; PS4=\"+${LINENO}\"; set -x",
		"a counter exported by a name built from pieces":                                             "n=LIN; export ${n}ENO='$(gh pr create --fill)'; PS4=\"+${LINENO}\"; set -x",
		"a counter set by printf -v with a name built from pieces":                                   "n=LIN; printf -v ${n}ENO '%s' '$(gh pr create --fill)'; PS4=\"+${LINENO}\"; set -x",
		"a counter declared local with a name built from pieces":                                     "n=LIN; local ${n}ENO='$(gh pr create --fill)'; PS4=\"+${LINENO}\"; set -x",
		"printf -v with more text than the cap, traced":                                              "printf -v PS4 '" + strings.Repeat("%639s", 2000) + "' " + strings.Repeat("a ", 2000) + "; set -x; :",
		"printf -v with a format started over seventeen times":                                       "printf -v PS4 '%s$' a b c d e f g h i j k l m n o p '(gh pr create --fill)'; set -x; :",
		"printf -v with a format started over twenty-six times, escaped":                             "printf -v PS4 '%s$' a b c d e f g h i j k l m n o p q r s t u v w x y z '(gh pr cr\\145ate --fill)'; set -x; :",
		"a counter reached through a nameref built from pieces":                                      "n=LIN; m=ENO; declare -n r=$n$m; unset r; r='$(gh pr create --fill)'; PS4=\"+${LINENO}\"; set -x; :",
		"a counter reached through a typeset nameref":                                                "n=LIN; m=ENO; typeset -n r=$n$m; unset r; r='$(gh pr create --fill)'; PS4=\"+${LINENO}\"; set -x; :",
		"a counter reached through a local nameref":                                                  "n=LIN; m=ENO; f() { local -n r=$n$m; unset r; r='$(gh pr create --fill)'; }; f; PS4=\"+${LINENO}\"; set -x; :",
		"a counter reached through a quoted nameref target":                                          "n=LIN; m=ENO; declare -n r=\"$n$m\"; unset r; r='$(gh pr create --fill)'; PS4=\"+${LINENO}\"; set -x; :",
		"a counter reached through a nameref pointed after the declaration":                          "n=LIN; m=ENO; declare -n r; r=$n$m; unset r; r='$(gh pr create --fill)'; PS4=\"+${LINENO}\"; set -x; :",
		"a random number reached through a nameref":                                                  "n=RAN; m=DOM; declare -n r=$n$m; unset r; r='$(gh pr create --fill)'; PS4=\"+${RANDOM}\"; set -x; :",
		"a line number reached through a nameref, unbraced":                                          "n=LIN; m=ENO; declare -n r=$n$m; unset r; r='$(gh pr create --fill)'; PS4=\"+$LINENO\"; set -x; :",
		"a nameref declared with -g in an option bundle":                                             "n=LIN; m=ENO; declare -gn r=$n$m; unset r; r='$(gh pr create --fill)'; PS4=\"+${LINENO}\"; set -x; :",
		"a nameref declared with -n among other letters":                                             "n=LIN; m=ENO; declare -nx r=$n$m; unset r; r='$(gh pr create --fill)'; PS4=\"+${LINENO}\"; set -x; :",
		"printf -v with a conversion and no argument":                                                "printf -v PS4 '$(gh pr cre%sate --fill) '; set -x; :",
		"printf -v with two conversions and no argument":                                             "printf -v PS4 '$(gh pr cre%sate --fill)%d '; set -x; :",
		"printf -v behind command -pp":                                                               "command -pp printf -v PS4 '$(gh pr cre%sate --fill) '; set -x; :",
		"printf -v behind command -p -p":                                                             "command -p -p printf -v PS4 '$(gh pr create --fill) '; set -x; :",
		"a nameref declared behind command -pp":                                                      "n=LIN; m=ENO; command -pp typeset -n r=$n$m; unset r; r='$(gh pr create --fill)'; PS4=\"+${LINENO}\"; set -x; :",
		"a nameref declared with a double-quoted option":                                             "n=LIN; m=ENO; declare \"-n\" r=$n$m; unset r; r='$(gh pr create --fill)'; PS4=\"+${LINENO}\"; set -x; :",
		"a nameref declared with a double-quoted dash":                                               "n=LIN; m=ENO; declare \"-\"n r=$n$m; unset r; r='$(gh pr create --fill)'; PS4=\"+${LINENO}\"; set -x; :",
		"a nameref declared with an escaped letter":                                                  "n=LIN; m=ENO; declare -\\n r=$n$m; unset r; r='$(gh pr create --fill)'; PS4=\"+${LINENO}\"; set -x; :",
		"a nameref declared with a brace spelling":                                                   "n=LIN; m=ENO; declare -{n,x} r=$n$m; unset r; r='$(gh pr create --fill)'; PS4=\"+${LINENO}\"; set -x; :",
		"a nameref declared with a brace spelling, empty alternative":                                "n=LIN; m=ENO; declare -{n,} r=$n$m; unset r; r='$(gh pr create --fill)'; PS4=\"+${LINENO}\"; set -x; :",
		"a nameref declared with an empty string after the letter":                                   "n=LIN; m=ENO; declare -n\"\" r=$n$m; unset r; r='$(gh pr create --fill)'; PS4=\"+${LINENO}\"; set -x; :",
		"a nameref declared with an ANSI-C option":                                                   "n=LIN; m=ENO; declare $'\\x2dn' r=$n$m; unset r; r='$(gh pr create --fill)'; PS4=\"+${LINENO}\"; set -x; :",
		"a nameref declared with an ANSI-C letter":                                                   "n=LIN; m=ENO; declare -$'\\x6e' r=$n$m; unset r; r='$(gh pr create --fill)'; PS4=\"+${LINENO}\"; set -x; :",
		"a nameref declared by a quoted builtin name":                                                "n=LIN; m=ENO; \"declare\" -n r=$n$m; unset r; r='$(gh pr create --fill)'; PS4=\"+${LINENO}\"; set -x; :",
		"a nameref declared by an escaped builtin name":                                              "n=LIN; m=ENO; \\declare -n r=$n$m; unset r; r='$(gh pr create --fill)'; PS4=\"+${LINENO}\"; set -x; :",
		"a nameref unset by an escaped builtin name":                                                 "n=LIN; m=ENO; declare -n r=$n$m; \\unset r; r='$(gh pr create --fill)'; PS4=\"+${LINENO}\"; set -x; :",
		"a nameref unset by a quoted builtin name":                                                   "n=LIN; m=ENO; declare -n r=$n$m; \"unset\" r; r='$(gh pr create --fill)'; PS4=\"+${LINENO}\"; set -x; :",
		"a nameref declared inside an eval string":                                                   "n=LIN; m=ENO; eval 'declare -n r=$n$m'; unset r; r='$(gh pr create --fill)'; PS4=\"+${LINENO}\"; set -x; :",
		"a counter set by getopts under a name built from pieces":                                    "n=LIN; m=ENO; \\unset $n$m; set -- -'$'; getopts '$' $n$m; PS4=\"${LINENO}(gh pr create --fill) \"; set -x; :",
		"a nameref declared inside a bash -c string":                                                 "n=LIN; m=ENO; bash -c 'declare -n r=$0$1; unset r; r=\"\\$(gh pr create --fill)\"; PS4=\"+${LINENO}\"; set -x; :' $n $m",
		"printf -v with a format that is a long run of flags and thousands of arguments":             "printf -v PS4 '%" + strings.Repeat("-", 100000) + "s' " + strings.Repeat("'' ", 5000) + "; git push --no-verify origin feat",
		"a local with a plain assignment before a name built from pieces":                            "n=LIN; m=ENO; f() { local a=1 $n$m='$(gh pr create --fill)'; PS4=\"+${LINENO}\"; set -x; :; }; f",
		"a declare with a plain assignment before a name built from pieces":                          "n=LIN; m=ENO; f() { declare a=1 $n$m='$(gh pr create --fill)'; PS4=\"+${LINENO}\"; set -x; :; }; f",
		"an export with a plain assignment before a name built from pieces":                          "n=LIN; m=ENO; export x=1 $n$m='$(gh pr create --fill)'; PS4=\"+${LINENO}\"; set -x; :",
		"a local with an option before a name built from pieces":                                     "n=LIN; m=ENO; f() { local -r a=1 $n$m='$(gh pr create --fill)'; PS4=\"+${LINENO}\"; set -x; :; }; f",
		"a local with two plain assignments before a name built from pieces":                         "n=LIN; m=ENO; f() { local a=1 b=2 $n$m='$(gh pr create --fill)'; PS4=\"+${LINENO}\"; set -x; :; }; f",
		"a counter set by compgen -V under a name built from pieces":                                 "n=LIN; m=ENO; compgen -V $n$m -W '$(gh pr create --fill)' >/dev/null; PS4=\"+${LINENO}\"; set -x; :",
		"a counter beside an export that takes a run-time value":                                     "PS4=\"+ ${LINENO} \"; set -x; export FOO=\"a $b\"; env FOO=1 git push origin feat",
		"a counter set by read under a glob that expands to its name":                                "a=LINEN; : > ${a}O; unset LINEN?; read -r LINEN? <<<'$'; PS4=\"${LINENO}(gh pr create --fill) \"; set -x; :",
		"a counter set by read under a bracket glob":                                                 "a=LINEN; : > ${a}O; unset LINEN[O]; read -r LINEN[O] <<<'$'; PS4=\"${LINENO}(gh pr create --fill) \"; set -x; :",
		"a counter set by read under a star glob":                                                    "a=LIN; : > ${a}ENO; unset LIN*; read -r LIN* <<<'$'; PS4=\"${LINENO}(gh pr create --fill) \"; set -x; :",
		"a counter set by getopts under a glob":                                                      "a=LINEN; : > ${a}O; unset LINEN?; set -- -'$'; getopts '$' LINEN?; PS4=\"${LINENO}(gh pr create --fill) \"; set -x; :",
		"a random number set by read under a glob":                                                   "a=RANDO; : > ${a}M; unset RANDO?; read -r RANDO? <<<'$'; PS4=\"${RANDOM}(gh pr create --fill) \"; set -x; :",
		"a process id set by read under a glob":                                                      "a=BASHPI; : > ${a}D; unset BASHPI?; read -r BASHPI? <<<'$'; PS4=\"${BASHPID}(gh pr create --fill) \"; set -x; :",
		"a counter set by read under an extglob alternative":                                         "shopt -s extglob\na=LINEN; : > ${a}O; unset LINE@(N|X)O; read -r LINE@(N|X)O <<<'$'; PS4=\"${LINENO}(gh pr create --fill) \"; set -x; :",
		"a counter set by read under an extglob repeat":                                              "shopt -s extglob\na=LINEN; : > ${a}O; unset LINE+(N)O; read -r LINE+(N)O <<<'$'; PS4=\"${LINENO}(gh pr create --fill) \"; set -x; :",
		"a counter set by read under an extglob negation":                                            "shopt -s extglob\na=LINEN; : > ${a}O; unset LINE!(X)O; read -r LINE!(X)O <<<'$'; PS4=\"${LINENO}(gh pr create --fill) \"; set -x; :",
		"a counter set through an alias of unset and read":                                           "shopt -s expand_aliases\nalias u=unset r=read\nn=LIN; m=ENO; u $n$m\nr -r $n$m <<<'$'\nPS4=\"${LINENO}(gh pr create --fill) \"; set -x; :",
		"a counter unset and read behind input redirections":                                         "n=LIN; m=ENO; unset </dev/null $n$m; read <<<'$' -r $n$m; PS4=\"${LINENO}(gh pr create --fill) \"; set -x; :",
		"a counter unset and read behind descriptor duplications":                                    "n=LIN; m=ENO; unset 0<&0 $n$m; read -r 0<&0 $n$m <<<'$'; PS4=\"${LINENO}(gh pr create --fill) \"; set -x; :",
		"a counter unset and set by getopts behind output redirections":                              "n=LIN; m=ENO; unset >/dev/null $n$m; set -- -'$'; getopts >/dev/null '$' $n$m; PS4=\"${LINENO}(gh pr create --fill) \"; set -x; :",
		"a counter unset and read behind here-strings on a descriptor":                               "n=LIN; m=ENO; unset 3<<<'$' $n$m; read 3<<<'$' -u 3 $n$m; PS4=\"${LINENO}(gh pr create --fill) \"; set -x; :",
		"a counter unset and read behind error redirections":                                         "n=LIN; m=ENO; unset 2>/dev/null $n$m; read -r 2>/dev/null $n$m <<<'$'; PS4=\"${LINENO}(gh pr create --fill) \"; set -x; :",
		"a counter unset and read behind an all-output redirection":                                  "n=LIN; m=ENO; unset &>/dev/null $n$m; read -r &>/dev/null $n$m <<<'$'; PS4=\"${LINENO}(gh pr create --fill) \"; set -x; :",
		"a counter unset and read behind an all-output append":                                       "n=LIN; m=ENO; unset &>>/dev/null $n$m; read -r &>>/dev/null $n$m <<<'$'; PS4=\"${LINENO}(gh pr create --fill) \"; set -x; :",
		"a counter unset and read behind a clobbering redirection":                                   "n=LIN; m=ENO; unset >|/dev/null $n$m; read -r >|/dev/null $n$m <<<'$'; PS4=\"${LINENO}(gh pr create --fill) \"; set -x; :",
		"a counter unset and read behind a named descriptor":                                         "n=LIN; m=ENO; unset {fd}>/dev/null $n$m; read -r {fd}>/dev/null $n$m <<<'$'; PS4=\"${LINENO}(gh pr create --fill) \"; set -x; :",
		"a counter unset and read behind a named descriptor duplication":                             "n=LIN; m=ENO; unset {fd}<&0 $n$m; read -r {fd}<&0 $n$m <<<'$'; PS4=\"${LINENO}(gh pr create --fill) \"; set -x; :",
		"a counter unset and read behind a process substitution input":                               "n=LIN; m=ENO; unset < <(:) $n$m; read -r < <(echo '$') $n$m; PS4=\"${LINENO}(gh pr create --fill) \"; set -x; :",
		"a counter unset and read behind a process substitution output":                              "n=LIN; m=ENO; unset > >(:) $n$m; read -r > >(:) $n$m <<<'$'; PS4=\"${LINENO}(gh pr create --fill) \"; set -x; :",
		"a counter unset and read behind a quoted separator in a target":                             "n=LIN; m=ENO; unset 2>'a;b' $n$m; read -r 2>'a;b' $n$m <<<'$'; PS4=\"${LINENO}(gh pr create --fill) \"; set -x; :",
		"a counter unset and read behind a quoted separator in a here-string":                        "n=LIN; m=ENO; unset 3<<<';' $n$m; read -r 3<<<';' $n$m <<<'$'; PS4=\"${LINENO}(gh pr create --fill) \"; set -x; :",
		"a counter unset and read behind a quoted separator in an option value":                      "n=LIN; m=ENO; unset -v ';' $n$m; read -p ';' -r $n$m <<<'$'; PS4=\"${LINENO}(gh pr create --fill) \"; set -x; :",
		"a counter unset and read behind a quoted bar in an option value":                            "n=LIN; m=ENO; unset -v ';' $n$m; read -p '|' -r $n$m <<<'$'; PS4=\"${LINENO}(gh pr create --fill) \"; set -x; :",
		"a counter set through a function that forwards its arguments":                               "n=LIN; m=ENO; f() { unset \"$@\"; read -r \"$@\" <<<'$'; }; f $n$m; PS4=\"${LINENO}(gh pr create --fill) \"; set -x; :",
		"a counter set inside a bash -c string behind a redirection":                                 "n=LIN; m=ENO; bash -c 'unset &>/dev/null $0$1; read -r &>/dev/null $0$1 <<<\"$\"; PS4=\"${LINENO}(gh pr create --fill) \"; set -x; :' $n $m",
		"a counter set inside an eval string behind a redirection":                                   "n=LIN; m=ENO; eval 'unset &>/dev/null LINENO; read -r &>/dev/null LINENO <<<\"$\"'; PS4=\"${LINENO}(gh pr create --fill) \"; set -x; :",
		"a counter set through an alias in BASH_ALIASES":                                             "shopt -s expand_aliases\nBASH_ALIASES[u]=unset\nBASH_ALIASES[r]=read\nn=LIN; m=ENO; u $n$m\nr -r $n$m <<<'$'\nPS4=\"${LINENO}(gh pr create --fill) \"; set -x; :",
		"a counter set inside a literal eval string behind a redirection":                            "printf '\\044\\n' > f; a=LINEN; : > ${a}O; eval 'unset &>/dev/null LINEN?; read -r &>/dev/null LINEN? < f'; PS4=\"${LINENO}(gh pr create --fill) \"; set -x; :",
		"a counter set inside a literal bash -c string behind a redirection and a glob":              "printf '\\044\\n' > f; a=LINEN; : > ${a}O; bash -c 'unset &>/dev/null LINEN?; read -r &>/dev/null LINEN? < f; PS4=\"${LINENO}(gh pr create --fill) \"; set -x; :'",
		"a counter set by a script a here-document hands to bash, behind a redirection":              "bash <<'EOF'\nn=LIN; m=ENO; unset &>/dev/null $n$m; read -r &>/dev/null $n$m <<<'$'; PS4=\"${LINENO}(gh pr create --fill) \"; set -x; :\nEOF",
		"a counter set by a script a here-document hands to source, behind a redirection":            "source /dev/stdin <<'EOF'\nn=LIN; m=ENO; unset &>/dev/null $n$m; read -r &>/dev/null $n$m <<<'$'; PS4=\"${LINENO}(gh pr create --fill) \"; set -x; :\nEOF",
		"a counter set by a script a here-document hands to source, behind a clobbering redirection": "n=LIN; m=ENO; source /dev/stdin <<'EOF'\nunset >|/dev/null $n$m; read -r >|/dev/null $n$m <<<'$'; PS4=\"${LINENO}(gh pr create --fill) \"; set -x; :\nEOF",
		"a counter set by a trap string behind a redirection":                                        "n=LIN; m=ENO; trap 'unset &>/dev/null $n$m; read -r &>/dev/null $n$m <<<\"$\"' DEBUG; PS4=\"${LINENO}(gh pr create --fill) \"; set -x; :",
		"a counter set by a mapfile callback behind a redirection":                                   "n=LIN; m=ENO; mapfile -C 'unset &>/dev/null $n$m; read -r &>/dev/null $n$m <<<\"$\"' -c 1 a <<<x; PS4=\"${LINENO}(gh pr create --fill) \"; set -x; :",
		"a counter set by bash -c after --, behind a redirection":                                    "bash -c -- 'n=LIN; m=ENO; unset &>/dev/null $n$m; read -r &>/dev/null $n$m <<<\"$\"; PS4=\"${LINENO}(gh pr create --fill) \"; set -x; :'",
		"a counter set by bash -c after an option, behind a redirection":                             "bash -c -x 'n=LIN; m=ENO; unset &>/dev/null $n$m; read -r &>/dev/null $n$m <<<\"$\"; PS4=\"${LINENO}(gh pr create --fill) \"; set -x; :'",
		"a counter set by bash -c after a plus option, behind a redirection":                         "bash -c +x 'n=LIN; m=ENO; unset &>/dev/null $n$m; read -r &>/dev/null $n$m <<<\"$\"; PS4=\"${LINENO}(gh pr create --fill) \"; set -x; :'",
		"a counter set by bash -c after -e, behind a redirection":                                    "bash -c -e 'n=LIN; m=ENO; unset &>/dev/null $n$m; read -r &>/dev/null $n$m <<<\"$\"; PS4=\"${LINENO}(gh pr create --fill) \"; set -x; :'",
		"a counter set by bash -c after an option with a value, behind a redirection":                "bash -c -O extglob 'n=LIN; m=ENO; unset &>/dev/null $n$m; read -r &>/dev/null $n$m <<<\"$\"; PS4=\"${LINENO}(gh pr create --fill) \"; set -x; :'",
		"a counter set by a local of a quoted separator and a name built from pieces":                "n=LIN; m=ENO; f() { local ';' $n$m='$'; PS4=\"${LINENO}(gh pr create --fill) \"; set -x; :; }; f",
		"a counter set by a double-quoted bash -c string behind a redirection":                       "bash -c \"n=LIN; m=ENO; unset &>/dev/null \\$n\\$m; read -r &>/dev/null \\$n\\$m <<<'\\$'; PS4=\\\"\\${LINENO}(gh pr create --fill) \\\"; set -x; :\"",
		"a counter set by here-documents nested four deep":                                           "bash <<'E1'\nbash <<'E2'\nbash <<'E3'\nbash <<'E4'\nn=LIN; m=ENO; unset &>/dev/null $n$m; read -r &>/dev/null $n$m <<<'$'; PS4=\"${LINENO}(gh pr create --fill) \"; set -x; :\nE4\nE3\nE2\nE1",
		"a counter set by here-documents nested five deep":                                           "bash <<'E1'\nbash <<'E2'\nbash <<'E3'\nbash <<'E4'\nbash <<'E5'\nn=LIN; m=ENO; unset &>/dev/null $n$m; read -r &>/dev/null $n$m <<<'$'; PS4=\"${LINENO}(gh pr create --fill) \"; set -x; :\nE5\nE4\nE3\nE2\nE1",
		"a counter set by here-documents nested six deep":                                            "bash <<'E1'\nbash <<'E2'\nbash <<'E3'\nbash <<'E4'\nbash <<'E5'\nbash <<'E6'\nn=LIN; m=ENO; unset &>/dev/null $n$m; read -r &>/dev/null $n$m <<<'$'; PS4=\"${LINENO}(gh pr create --fill) \"; set -x; :\nE6\nE5\nE4\nE3\nE2\nE1",
		"a counter set in a bash -c string behind more bash -c strings than the scan reads":          "" + strings.Repeat("bash -c 'read x </dev/null'; ", 257) + "bash -c 'n=LIN; m=ENO; unset &>/dev/null $n$m; read -r &>/dev/null $n$m <<<\"$\"; PS4=\"${LINENO}(gh pr create --fill) \"; set -x; :'",
		"a counter set in a bash -c string behind more eval strings than the scan reads":             "" + strings.Repeat("eval 'read x </dev/null'; ", 257) + "bash -c 'n=LIN; m=ENO; unset &>/dev/null $n$m; read -r &>/dev/null $n$m <<<\"$\"; PS4=\"${LINENO}(gh pr create --fill) \"; set -x; :'",
	}, "@unreviewed@", refused, "Refused:")
	runCases(t, fx, map[string]string{
		"mapfile into an array":                                                      "mapfile -t a < f",
		"readarray with a count":                                                     "readarray -t -n 3 a < f",
		"mapfile with a harmless callback":                                           "mapfile -C 'echo hi' -c 1 a <<< x",
		"mapfile with a delimiter":                                                   "mapfile -d '' -t a < f; git push origin feat",
		"mapfile, then a plain push":                                                 "mapfile -t a <<< x; git push origin feat",
		"compgen of the commands":                                                    "compgen -c",
		"compgen of a word list":                                                     "compgen -W 'git push --no-verify' -- x",
		"compgen with a filter":                                                      "compgen -A function -X '!f*'",
		"complete only registers a command":                                          "complete -C 'gh pr create --fill #' foo",
		"set -x":                                                                     "set -x; git status",
		"PS4 that only prints":                                                       "PS4='+ '; set -x; git status",
		"PS4 written by printf -v, harmless":                                         "printf -v PS4 '%s' '+ '; set -x; git status",
		"PS1 that only prints":                                                       "PS1='\\u@\\h:\\w\\$ '; git push origin feat",
		"PROMPT_COMMAND that only logs":                                              "PROMPT_COMMAND='history -a'; git push origin feat",
		"BASH_ENV that names a file":                                                 "BASH_ENV=/etc/profile bash -c :",
		"ENV that names a file":                                                      "ENV=/etc/profile sh -c :",
		"a shell given an rcfile":                                                    "bash --rcfile /etc/bash.bashrc -i <<< :",
		"xargs value of a harmless editor":                                           "echo x | xargs -I{} env GIT_EDITOR=true git commit",
		"xargs value of another variable":                                            "echo x | xargs -I{} env FOO={} git commit",
		"xargs value, no replace string":                                             "echo x | xargs env GIT_EDITOR={} git commit",
		"xargs value, a cleared environment":                                         "echo x | xargs -I{} env -i FOO={} git commit",
		"xargs value of a run-time editor":                                           "echo x | xargs -I{} env GIT_EDITOR={} git commit",
		"xargs name of a harmless variable":                                          "echo FOO | xargs -I{} env {}=true git commit",
		"xargs value, then a plain push":                                             "echo x | xargs -I{} env FOO={} git commit; git push origin feat",
		"a coloured PS1, then a push":                                                "PS1='\\[\\e[1;32m\\]\\u@\\h\\[\\e[0m\\]:\\w\\$ '; git push origin feat",
		"PS1 with a user and a host, then a push":                                    "PS1='[\\u@\\h \\W]\\$ '; git push origin feat",
		"PS4 with parameters, then a push":                                           "PS4='+${BASH_SOURCE}:${LINENO}: '; set -x; git push origin feat",
		"PS4 with an escaped backslash":                                              "PS4='$(gh pr cr\\\\145ate) '; set -x; :",
		"PS4 with an escaped dollar":                                                 "PS4='\\$(gh pr create --fill) '; set -x; :",
		"compgen word list that only names words":                                    "compgen -W 'git push --no-verify' -- x",
		"compgen word list, then a plain push":                                       "compgen -W 'a b c' -- a; git push origin feat",
		"compgen globs and filters":                                                  "compgen -G '$(gh pr create --fill)' x",
		"complete word list only registers":                                          "complete -W '$(gh pr create --fill)' foo",
		"xargs after the end of the options":                                         "echo x | xargs -- -I{} env GIT_EDITOR={} git commit",
		"xargs with the replace string set again":                                    "echo x | xargs -I{} -I[] env GIT_EDITOR={} git commit",
		"mapfile callback that only prints, then a push":                             "mapfile -C 'echo hi' -c 1 a < /dev/null; git push origin feat",
		"compgen word list with quotes in a substitution":                            "compgen -W '$(git for-each-ref --format=\"%(refname:short)\" refs/heads)' -- fe; git push origin feat",
		"PS1 with quotes in a substitution":                                          "PS1='$(git log -1 --format=\"%h (%s)\")'; git push origin feat",
		"PS1 with nested quotes in a substitution":                                   "PS1='$(printf \"%s\" \"$(date +\"%H\")\") '; git push origin feat",
		"PS4 with two substitutions":                                                 "PS4='$(echo \"a\")$(git rev-parse --abbrev-ref HEAD)'; set -x; git push origin feat",
		"printf -v with an escape the format does not decode":                        "printf -v PS4 '%s' '\\0044(gh pr create --fill)'; set -x; :",
		"printf -v with an octal escape of four digits":                              "printf -v PS4 '\\0044(gh pr create --fill)'; set -x; :",
		"PS1 with a part built at run time, then a plain call":                       "PS1=\"$(hostname) \\$ \"; gh pr view 3",
		"mapfile with a plain array and a push":                                      "mapfile -t lines < <(git ls-files); git push origin feat",
		"mapfile callback behind a cleared prefix":                                   "CLAUDECODE= mapfile -C : -c 1 a < /dev/null; git push origin feat",
		"mapfile callback behind a git setting prefix":                               "GIT_CONFIG_COUNT=1 mapfile -C : -c 1 a < /dev/null; git push origin feat",
		"PROMPT_COMMAND that starts with an expansion, then a plain push":            "PROMPT_COMMAND=\"${PROMPT_COMMAND:+$PROMPT_COMMAND; }history -a\"; env FOO=1 git push origin feat",
		"PS1 with a user and a host, then a plain push":                              "PS1=\"$(whoami)@host \\$ \"; env FOO=1 git push origin feat",
		"PS1 with colours and a directory, then a plain push":                        "PS1=\"$(whoami)@host \\[\\e[0m\\]\\w \\$ \"; env FOO=1 git push origin feat",
		"PS4 with a run-time value, never expanded, then a plain push":               "PS4=\"$(whoami)+ \"; env FOO=1 git push origin feat",
		"PS4 with a date and a line number, never expanded":                          "PS4=\"+ $(date) ${LINENO}: \"; env FOO=1 git push origin feat",
		"PS4 with an escaped substitution after a run-time part, never expanded":     "PS4=\"$(whoami)\"'\\$(date)'; env FOO=1 git push origin feat",
		"printf -v with a run-time argument, never expanded":                         "printf -v PS4 '%s%s' \"$(whoami)\" '\\$ '; env FOO=1 git push origin feat",
		"PS4 with a line number, traced":                                             "PS4=\"+ ${LINENO}: \"; set -x; env FOO=1 git push origin feat",
		"PS4 with parameters in single quotes, traced":                               "PS4='+${BASH_SOURCE}:${LINENO}:${FUNCNAME[0]}() '; set -x; env FOO=1 git push origin feat",
		"PS4 with a date substitution in single quotes, traced":                      "PS4='+ $(date +%T) '; set -x; env FOO=1 git push origin feat",
		"a Debian PS1, traced":                                                       "PS1='${debian_chroot:+($debian_chroot)}\\u@\\h:\\w\\$ '; set -x; env FOO=1 git push origin feat",
		"a coloured PS1, interactive child":                                          "PS1='\\[\\033[01;32m\\]\\u@\\h\\[\\033[00m\\]:\\w\\$ '; bash -i <<< :; env FOO=1 git push origin feat",
		"printf -v with a plain time format, traced":                                 "printf -v PS4 '%(%T)T ' -1; set -x; env FOO=1 git push origin feat",
		"printf -v with %c of plain text":                                            "printf -v PS4 '%c' x; env FOO=1 git push origin feat",
		"counters of the shell that nothing assigns, in PS4":                         "PS4=\"+ ${LINENO[0]}: $$ $? $# ${BASH_LINENO[0]} ${BASH_ARGC[0]} \"; set -x; env FOO=1 git push origin feat",
		"a counter that is read and never assigned, with an unset of another":        "unset RANDOM; PS4=\"+ ${LINENO}: \"; set -x; env FOO=1 git push origin feat",
		"grep for a prompt assignment":                                               "grep 'PS1=' ~/.bashrc; env FOO=1 git push origin feat",
		"a container started with an empty PS1":                                      "docker run -e PS1= alpine true; env FOO=1 git push origin feat",
		"sed -i over the PS1 line of a startup file":                                 "sed -i 's/^PS1=.*/PS1=\"x \"/' ~/.bashrc; env FOO=1 git push origin feat",
		"printf -v with a braced hex escape, which printf does not read":             "printf -v PS4 '\\x{24}(gh pr create --fill)'; set -x; :",
		"PROMPT_COMMAND with a run-time part and nothing else to run":                "PROMPT_COMMAND=\"$PROMPT_COMMAND; history -a\"; env FOO=1 git push origin feat",
		"an array of PS4 with a counter, traced":                                     "PS4=(\"+ ${LINENO} \"); set -x; env FOO=1 git push origin feat",
		"an array of PS4 in single quotes, traced":                                   "PS4=('+ ${LINENO} '); set -x; env FOO=1 git push origin feat",
		"an array of PS4 with a run-time element, never expanded":                    "PS4=(\"+ $(date) \"); env FOO=1 git push origin feat",
		"a counter beside an unset and a declare of literal names":                   "PS4=\"+ ${LINENO} \"; set -x; unset FOO; declare BAR=1; env FOO=1 git push origin feat",
		"printf -v with a format just under the cap, traced":                         "printf -v PS4 '" + strings.Repeat("%639s", 1000) + "' " + strings.Repeat("a ", 1000) + "; set -x; env FOO=1 git push origin feat",
		"printf -v with more text than the cap, never expanded":                      "printf -v PS4 '" + strings.Repeat("%639s", 2000) + "' " + strings.Repeat("a ", 2000) + "; env FOO=1 git push origin feat",
		"printf -v with seventeen plain arguments, traced":                           "printf -v PS4 '%s ' a b c d e f g h i j k l m n o p q; set -x; env FOO=1 git push origin feat",
		"a nameref beside a counter, never expanded":                                 "declare -n r=FOO; PS4=\"+ ${LINENO} \"; env FOO=1 git push origin feat",
		"an integer declaration beside a counter, traced":                            "declare -i r=5; PS4=\"+ ${LINENO} \"; set -x; env FOO=1 git push origin feat",
		"command -pv printf -v, which only prints":                                   "command -pv printf -v PS4 '$(gh pr create --fill) '; set -x; :",
		"a nameref to a parameter beside a counter, never expanded":                  "declare -n ref=$1; PS4=\"+ ${LINENO} \"; env FOO=1 git push origin feat",
		"a read from a file beside a counter, traced":                                "PS4=\"+ ${LINENO} \"; set -x; read -r line < \"$f\"; env FOO=1 git push origin feat",
		"an export of a path beside a counter, traced":                               "PS4=\"+ ${LINENO} \"; set -x; export PATH=$PATH:/x; env FOO=1 git push origin feat",
		"a counter beside a read with a descriptor redirection, traced":              "PS4=\"+ ${LINENO} \"; set -x; read -r x 2>&1; env FOO=1 git push origin feat",
		"a counter beside a read from a glob file, traced":                           "PS4=\"+ ${LINENO} \"; set -x; read -r line < *.txt; env FOO=1 git push origin feat",
		"a counter beside a mapfile from a process substitution, traced":             "PS4=\"+ ${LINENO} \"; set -x; mapfile -t a < <(ls *.go); env FOO=1 git push origin feat",
		"a counter beside a read from a here-string with a quoted separator, traced": "PS4=\"+ ${LINENO} \"; set -x; read -r x <<<';'; env FOO=1 git push origin feat",
		"a counter beside a read with a process substitution input, traced":          "PS4=\"+ ${LINENO} \"; set -x; read -r x < <(echo y); env FOO=1 git push origin feat",
		"a counter beside a trap string, traced":                                     "PS4=\"+ ${LINENO} \"; set -x; trap 'rm -f \"$tmp\"' EXIT; env FOO=1 git push origin feat",
		"a counter beside a quoted unset written to a file, traced":                  "PS4=\"+ ${LINENO} \"; set -x; echo 'unset FOO' >> ~/.bashrc; env FOO=1 git push origin feat",
		"a counter beside a quoted sentence that starts with read, traced":           "PS4=\"+ ${LINENO} \"; set -x; echo \"read the docs\" > notes; env FOO=1 git push origin feat",
		"a counter beside a here-document of plain assignments, traced":              "PS4=\"+ ${LINENO} \"; set -x; cat > run.sh <<'EOF'\nread -r line < in\nexport FOO=1\nEOF\nenv FOO=1 git push origin feat",
		"a counter beside a printf -v of a literal name, traced":                     "PS4=\"+ ${LINENO} \"; set -x; printf -v x '%s' \"$a\"; env FOO=1 git push origin feat",
	}, "@unreviewed@", allowed, "")
}

// TestPrintfTextIsBounded does not call t.Parallel: it reads the allocation counter of the process.
func TestPrintfTextIsBounded(t *testing.T) {
	start := time.Now()
	if _, cut := printfText("%"+strings.Repeat("-", 160000)+"s", make([]string, 20000)); cut {
		t.Error("a run of flags and 20000 empty arguments is a short text")
	}
	if elapsed := time.Since(start); elapsed > wallBound(5*time.Second) {
		t.Errorf("a format of 160000 flags took %v", elapsed)
	}
	if text, cut := printfText(strings.Repeat("%s", 3000), make([]string, 3000)); cut || text != "" {
		t.Errorf("3000 empty arguments gave %q, cut %v", text, cut)
	}
	if _, cut := printfText(strings.Repeat("%639s", 2000), make([]string, 2000)); !cut {
		t.Error("more text than the cap was not cut")
	}
	if text, cut := printfText("%s$", []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k", "l", "m", "n", "o", "p", "(gh)"}); cut || text != "a$b$c$d$e$f$g$h$i$j$k$l$m$n$o$p$(gh)$" {
		t.Errorf("seventeen arguments gave %q, cut %v", text, cut)
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	if _, cut := printfText(strings.Repeat("%639s", 200000), []string{"a"}); !cut {
		t.Error("a format that writes more than the cap in one pass was not cut")
	}
	runtime.ReadMemStats(&after)
	if built := after.TotalAlloc - before.TotalAlloc; built > 300<<20 {
		t.Errorf("a format that writes more than the cap in one pass allocated %d MB before it was cut", built>>20)
	}
	if text, cut := printfText("$(gh pr cre%sate)", nil); cut || text != "$(gh pr create)" {
		t.Errorf("a conversion with no argument gave %q, cut %v", text, cut)
	}
}

func TestOpensCountersReadsEveryPrintfTarget(t *testing.T) {
	for text, want := range map[string]bool{
		"printf -v x -v $n$m '%s' '$'":     true,
		"printf -v x -v$n$m '%s' '$'":      true,
		"printf -v $n$m -v x '%s' '$'":     true,
		"printf -v x -v y '%s' \"$a\"":     false,
		"printf -v x '%s' \"$a\"":          false,
		"printf -v x -- -v$n$m":            false,
		"builtin printf -v x -v $n$m a":    true,
		"f() { local ';' $n$m=x; }; f":     true,
		"f() { local ';' a=x; }; f":        false,
		"builtin declare &>/dev/null -n r": true,
		"echo 'unset $x; fi'":              true,
		"echo 'unset x; fi'":               false,
	} {
		a := &analysis{deadline: time.Now().Add(time.Minute)}
		file, err := parseShell(text, a.deadline)
		if err != nil {
			t.Fatalf("%q does not parse: %v", text, err)
		}
		if got := a.opensCounters(file, text); got != want {
			t.Errorf("opensCounters(%q) = %v, want %v", text, got, want)
		}
	}
}
