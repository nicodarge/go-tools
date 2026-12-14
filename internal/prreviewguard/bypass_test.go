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
	if err := os.Symlink(fx.repo["reviewed"], filepath.Join(other, "a b")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(fx.repo["reviewed"], filepath.Join(other, "rlnk")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(fx.repo["foreign"], filepath.Join(other, "flnk")); err != nil {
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
	runCases(t, fx, open, "@unreviewed@", refused, "Refused:")
	reasons := []behaviour{
		{"a name built at run time, then git", "@unreviewed@", mention + "export \"$N=vim\"; git commit", refused, "a variable that git runs as a command or reads as configuration is set from a name or a value built at run time"},
		{"a name built at run time, then gh", "@unreviewed@", mention + "export \"$N=vim\"; gh issue list", refused, "a variable that gh runs as a command or reads as configuration is set from a name or a value built at run time"},
		{"a name built at run time, a function that calls git", "@unreviewed@", mention + "f() { git commit; }; export \"$N=vim\"; f", refused, "a variable that git runs"},
		{"a name built at run time, a subshell that calls git", "@unreviewed@", mention + "export \"$N=vim\"; (git commit)", refused, "a variable that git runs"},
		{"a name built at run time, a loop that calls git", "@unreviewed@", mention + "export \"$N=vim\"; for i in 1; do git commit; done", refused, "a variable that git runs"},
		{"a glob operand, then git", "@unreviewed@", mention + "export *.env; git commit", refused, "a variable that git runs"},
		{"read into a name built at run time", "@unreviewed@", mention + "read \"$N\"; git commit", refused, "a variable written by read, mapfile or printf -v is named at run time"},
		{"printf with a first operand built at run time", "@unreviewed@", mention + "printf \"$F\" GIT_EDITOR x; git commit", refused, "printf takes a first operand built at run time"},
		{"an indirect default", "@unreviewed@", mention + ": ${!N:=vim}; git commit", refused, "${!name:=word} assigns the variable that name holds"},
		{"mapfile with a callback built at run time", "@unreviewed@", mention + "mapfile -C \"$cb\" -c 1 lines; git commit", refused, "a command word built at run time in a command that mentions opening a pull request"},
		{"readarray with a callback built at run time", "@unreviewed@", mention + "readarray -C \"$cb\" -c 1 lines", refused, "a command word built at run time in a command that mentions opening a pull request"},
	}
	fx.runBehaviour(t, reasons)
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

// TestAliasEndingInABlankExpandsTheNextWord pins what bash does with an alias whose value ends in a
// space or a tab: the word after it is expanded as an alias too, so `c g push --no-verify` with
// `alias c='command '` and `alias g=git` is the push.
func TestAliasEndingInABlankExpandsTheNextWord(t *testing.T) {
	fx := bypassFixture(t)
	const on = "shopt -s expand_aliases\n"
	runCases(t, fx, map[string]string{
		"command":                                      on + "alias c='command '\nalias g=git\nc g push --no-verify origin feat",
		"env":                                          on + "alias c='env '\nalias g=git\nc g push --no-verify origin feat",
		"nice":                                         on + "alias c='nice '\nalias g=git\nc g push --no-verify origin feat",
		"exec":                                         on + "alias c='exec '\nalias g=git\nc g push --no-verify origin feat",
		"nohup":                                        on + "alias c='nohup '\nalias g=git\nc g push --no-verify origin feat",
		"timeout":                                      on + "alias c='timeout 5 '\nalias g=git\nc g push --no-verify origin feat",
		"a tab":                                        on + "alias c='command\t'\nalias g=git\nc g push --no-verify origin feat",
		"words that end in a blank":                    on + "alias x='env FOO=1 '\nalias g=git\nx g push --no-verify origin feat",
		"a command before the blank":                   on + "alias c='echo hi; command '\nalias g=git\nc g push --no-verify origin feat",
		"an alias that holds the push":                 on + "alias c='command '\nalias g='git push --no-verify origin feat'\nc g",
		"an alias that holds the git word":             on + "alias c='command '\nalias g='git push'\nc g --no-verify origin feat",
		"an alias that ends in a blank":                on + "alias c='command '\nalias g='git '\nc g push --no-verify origin feat",
		"an alias that is an alias":                    on + "alias c='command '\nalias w=g\nalias g=git\nc w push --no-verify origin feat",
		"three aliases deep":                           on + "alias c='command '\nalias g=git\nalias h=g\nalias i=h\nalias j=i\nc j push --no-verify origin feat",
		"two blanks in a row":                          on + "alias c='command '\nalias g=git\nc c g push --no-verify origin feat",
		"four blanks in a row":                         on + "alias c='command '\nalias g=git\nc c c c g push --no-verify origin feat",
		"a chain of aliases that end so":               on + "alias c='command '\nalias d='c '\nalias e='d '\nalias g=git\ne g push --no-verify origin feat",
		"an outer alias that ends so":                  on + "alias c='command'\nalias d='c '\nalias g=git\nd g push --no-verify origin feat",
		"an inner alias that ends so":                  on + "alias c='command '\nalias d='c'\nalias g=git\nd g push --no-verify origin feat",
		"an outer blank over an inner one":             on + "alias c='env '\nalias d='c '\nalias g=git\nd g push --no-verify origin feat",
		"an alias of an alias that ends so":            on + "alias c='command '\nalias w='g '\nalias v=w\nalias g=git\nc v push --no-verify origin feat",
		"the flag after the alias":                     on + "alias c='command '\nalias g=git\nc g push origin feat --no-verify",
		"an abbreviation of the flag":                  on + "alias c='command '\nalias g=git\nc g push --no-verif origin feat",
		"words that run the push":                      on + "alias c='command '\nalias g=git\necho hi && c g push --no-verify origin feat",
		"in a subshell":                                on + "alias c='command '\nalias g=git\n(c g push --no-verify origin feat)",
		"in a function":                                on + "alias c='command '\nalias g=git\nf() { c g push --no-verify origin feat; }; f",
		"in an eval":                                   on + "alias c='command '\nalias g=git\neval 'c g push --no-verify origin feat'",
		"in a pipeline":                                on + "alias c='command '\nalias g=git\nc g push --no-verify origin feat | cat",
		"a second alias word after it":                 on + "alias c='command '\nalias gp='git push '\nalias nv=--no-verify\nc gp nv origin feat",
		"a hooks path":                                 on + "alias c='command '\nalias g=git\nc g -c core.hooksPath=/dev/null push origin feat",
		"CLAUDECODE cleared by env":                    on + "alias x='env -u CLAUDECODE '\nalias g=git\nx g push origin feat",
		"CLAUDECODE emptied by env":                    on + "alias x='env CLAUDECODE= '\nalias g=git\nx g push origin feat",
		"a configuration from env":                     on + "alias x='env GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=core.hooksPath GIT_CONFIG_VALUE_0=/dev/null '\nalias g=git\nx g push origin feat",
		"exporting after a blank":                      on + "alias c='command '\nalias e=export\nc e CLAUDECODE=\ngit push origin feat",
		"gh pr ready behind a blank":                   on + "alias c='command '\nalias g='gh pr'\nc g ready 3",
		"a value that holds the alias":                 on + "alias c='command '\nalias d='c g'\nalias g=git\nc d push --no-verify origin feat",
		"a value that holds the git word":              on + "alias c='command '\nalias d='c g push'\nalias g=git\nc d --no-verify origin feat",
		"a value that holds the push":                  on + "alias c='command '\nalias d='c g push --no-verify'\nalias g=git\nc d origin feat",
		"a value with env":                             on + "alias c='command '\nalias e='env '\nalias d='e g'\nalias g=git\nc d push --no-verify origin feat",
		"a value with two blanks":                      on + "alias c='command '\nalias d='c c g'\nalias g=git\nc c d push --no-verify origin feat",
		"a value that ends in a blank":                 on + "alias c='command '\nalias gp='git push '\nalias d='c gp'\nc d --no-verify origin feat",
		"a value with a redirection":                   on + "alias c='command '\nalias d='c g >/dev/null'\nalias g=git\nc d push --no-verify origin feat",
		"a value read through another":                 on + "alias c='command '\nalias d='c g'\nalias g=git\nalias h='d '\nc h push --no-verify origin feat",
		"an empty alias":                               on + "alias c='command '\nalias e=''\nalias g=git\nc e g push --no-verify origin feat",
		"an empty command alias":                       on + "alias c=''\nalias g=git\nc c g push --no-verify origin feat",
		"an alias of a blank":                          on + "alias c='command '\nalias e=' '\nalias g=git\nc e g push --no-verify origin feat",
		"two empty aliases":                            on + "alias c='command '\nalias e=''\nalias f=''\nalias g=git\nc e f g push --no-verify origin feat",
		"a value that ends the command":                on + "alias w='true;'\nalias g=git\nw w g push --no-verify origin feat",
		"a value that is an assignment":                on + "alias e='FOO=1'\nalias g=git\ne e g push --no-verify origin feat",
		"a value that is assignments":                  on + "alias w='FOO=1 BAR=2'\nalias g=git\nw w g push --no-verify origin feat",
		"a value that ends in an ampersand":            on + "alias w='true &'\nalias g=git\nw w g push --no-verify origin feat",
		"a value that is time":                         on + "alias w='time'\nalias g=git\nw w g push --no-verify origin feat",
		"a value that is time with a flag":             on + "alias w='time -p'\nalias g=git\nw w g push --no-verify origin feat",
		"a command end and a blank":                    on + "alias c='command '\nalias w='true;'\nalias g=git\nc w c g push --no-verify origin feat",
		"a later command of a value":                   on + "alias c='git push '\nalias w='true; c'\nc w push origin feat --no-verify",
		"a later command after &&":                     on + "alias c='git push '\nalias w='true && c'\nc w push origin feat --no-verify",
		"a later command after a pipe":                 on + "alias c='git push '\nalias w='true | c'\nc w push origin feat --no-verify",
		"a third command of a value":                   on + "alias c='git push '\nalias w='true; true; c'\nc w push origin feat --no-verify",
		"a value that ends on an alias":                on + "alias c='command '\nalias g=git\nalias d='true; c'\nd d g push --no-verify origin master",
		"a value that ends on one after &&":            on + "alias c='command '\nalias g=git\nalias d='true && c'\nd d g push --no-verify origin master",
		"a value that ends on one in a pipe":           on + "alias c='command '\nalias g=git\nalias d='true | c'\nd d g push --no-verify origin master",
		"a value that ends on one after an assignment": on + "alias c='command '\nalias g=git\nalias d='x=1; c'\nd d g push --no-verify origin master",
		"a value that ends on a command and an alias":  on + "alias c='command '\nalias g=git\nalias d='c g; c'\nd d g push --no-verify origin master",
		"a value that ends on an assignment":           on + "alias c='command '\nalias g=git\nalias d='true && FOO=1'\nd d g push --no-verify origin master",
		"a value that ends on an alias, by another":    on + "alias c='command '\nalias g=git\nalias d='true; c'\nalias e=d\ne e g push --no-verify origin master",
		"a value that ends on an alias, by a blank":    on + "alias c='command '\nalias g=git\nalias d='true; c'\nalias e='d '\ne e g push --no-verify origin master",
		"a value that ends on an alias, after one":     on + "alias c='command '\nalias g=git\nalias d='true; c'\nc d d g push --no-verify origin master",
		"a value that ends on a quoted word":           on + "alias c='git push '\nalias x='a\\ b'\nalias h=--no-verify\nc x h origin feat",
		"a value that ends on a quoted one":            on + "alias c='git push '\nalias x='\"a\"'\nalias h=--no-verify\nc x h origin feat",
		"a repeated command end":                       on + "alias w='true;'\nalias g=git\nw w w w g push --no-verify origin feat",
		"a double-quoted word before it":               on + "alias c='env '\nalias g=git\nc \"A=1\" g push --no-verify origin feat",
		"a single-quoted word before it":               on + "alias c='env '\nalias g=git\nc 'A=1' g push --no-verify origin feat",
		"an escaped word before it":                    on + "alias c='env '\nalias g=git\nc \\A=1 g push --no-verify origin feat",
		"a dollar-quoted word before it":               on + "alias c='env '\nalias g=git\nc $'A=1' g push --no-verify origin feat",
		"a word with a quote inside before it":         on + "alias c='env '\nalias g=git\nc A=\"1\" g push --no-verify origin feat",
		"an empty quoted value before it":              on + "alias c='env '\nalias g=git\nc A='' g push --no-verify origin feat",
		"two quoted words before it":                   on + "alias c='env '\nalias g=git\nc \"A=1\" \"B=2\" g push --no-verify origin feat",
		"a quoted double dash":                         on + "alias c='command '\nalias g=git\nc \"--\" g push --no-verify origin feat",
		"a quoted option of sudo":                      on + "alias c='sudo '\nalias g=git\nc \"-n\" g push --no-verify origin feat",
		"a quoted duration":                            on + "alias c='timeout '\nalias g=git\nc \"5\" g push --no-verify origin feat",
		"a quoted word, a hooks path":                  on + "alias c='env '\nalias g=git\nc \"A=1\" g -c core.hooksPath=/dev/null push origin feat",
		"a quoted word in a value":                     on + "alias c='env '\nalias g=git\nalias d='c \"A=1\" g'\nd push --no-verify origin feat",
		"a value that ends on a quoted arg":            on + "alias c='env '\nalias g=git\nalias d='c \"A=1\"'\nd g push --no-verify origin feat",
		"a quoted word through an alias":               on + "alias c='env '\nalias g=git\nalias d=c\nd \"A=1\" g push --no-verify origin feat",
		"a quoted word through a quoted alias":         on + "alias c='env '\nalias g=git\nalias d='c'\nd \"A=1\" g push --no-verify origin feat",
		"time after a command end":                     on + "alias x='true;'\nalias g=git\nx time g push origin feat --no-verify",
		"time after an ampersand":                      on + "alias x='true &'\nalias g=git\nx time g push --no-verify origin feat",
		"time after a newline":                         on + "alias x='true;\n'\nalias g=git\nx time g push --no-verify origin feat",
		"time after an empty alias":                    on + "alias e=''\nalias g=git\ne time g push --no-verify origin feat",
		"time after a value that is time":              on + "alias t='time'\nalias g=git\nt time g push --no-verify origin feat",
		"a bang after a command end":                   on + "alias x='true;'\nalias g=git\nx ! g push --no-verify origin feat",
		"a bang before time":                           on + "alias x='true;'\nalias g=git\nx ! time g push --no-verify origin feat",
		"time before a bang":                           on + "alias x='true;'\nalias g=git\nx time ! g push --no-verify origin feat",
		"time with its option":                         on + "alias x='true;'\nalias g=git\nx time -p g push --no-verify origin feat",
		"time with a double dash":                      on + "alias x='true;'\nalias g=git\nx time -- g push --no-verify origin feat",
		"time before an assignment":                    on + "alias x='true;'\nalias g=git\nx time FOO=1 g push --no-verify origin feat",
		"a hooks path after time":                      on + "alias x='true;'\nalias g=git\nx time g -c core.hooksPath=/dev/null push origin feat",
		"an indexed assignment":                        on + "alias x='true;'\nalias g=git\nx a[1]=2 g push --no-verify origin feat",
		"an indexed assignment after a redirection":    on + "alias d='2>&1 '\nalias g=git\nd a[1]=2 g push --no-verify origin feat",
		"an assignment after a redirection":            on + "alias d='2>&1 '\nalias g=git\nd FOO=1 g push --no-verify origin feat",
		"two assignments after a redirection":          on + "alias d='2>&1 '\nalias g=git\nd FOO=1 BAR=2 g push --no-verify origin feat",
		"a bang after a newline alias":                 on + "alias w='\n'\nalias c='env '\nalias g=git\nw w ! c g -c core.hooksPath=/dev/null push origin feat",
		"time in a value after a command end":          on + "alias x='true;'\nalias g=git\nalias d='x time g'\nd push --no-verify origin feat",
		"time after an alias that ends so":             on + "alias x='true;'\nalias y=x\nalias g=git\ny time g push --no-verify origin feat",
		"time after a value that ends in time":         on + "alias x='echo hi; time'\nalias g=git\nx x g push --no-verify origin feat",
		"time and a double dash":                       on + "alias g=git\ntime -- g push --no-verify origin feat",
		"time, its option and a double dash":           on + "alias g=git\ntime -p -- g push --no-verify origin feat",
		"a quoted name that is a real command":         on + "alias git=true\nalias c='env '\nc \"git\" push --no-verify origin feat",
		"a single-quoted last word":                    on + "alias c='git push '\nalias x=\"'a'\"\nalias h=--no-verify\nc x h origin feat",
		"a dollar-quoted last word":                    on + "alias c='git push '\nalias x=\"$'a'\"\nalias h=--no-verify\nc x h origin feat",
		"a last word with empty quotes":                on + "alias c='git push '\nalias x='a\"\"'\nalias h=--no-verify\nc x h origin feat",

		"a double dash that is an alias":                                                  on + "alias -- --=git\n-- push --no-verify origin feat",
		"an alias after time's double dash":                                               on + "alias -- --=git\ntime -- -- push --no-verify origin feat",
		"time and a double dash, then time":                                               on + "alias g=git\ntime -- time g push --no-verify origin feat",
		"time and a double dash, then a bang":                                             on + "alias g=git\ntime -- ! g push --no-verify origin feat",
		"time and a double dash, then time and a bang":                                    on + "alias g=git\ntime -- time ! g push --no-verify origin feat",
		"time and a double dash, then time and its option":                                on + "alias g=git\ntime -- time -p g push --no-verify origin feat",
		"time and a double dash, then an assignment":                                      on + "alias g=git\ntime -- time FOO=1 g push --no-verify origin feat",
		"an alias to time, its option":                                                    on + "alias x=time\nalias g=git\nx -p g push --no-verify origin feat",
		"an alias to time, its option and a double dash":                                  on + "alias x=time\nalias g=git\nx -p -- g push --no-verify origin feat",
		"an alias to time, a double dash":                                                 on + "alias x=time\nalias g=git\nx -- g push --no-verify origin feat",
		"an alias to time, a double dash and time":                                        on + "alias x=time\nalias g=git\nx -- time g push --no-verify origin feat",
		"an alias to time, a double dash and a bang":                                      on + "alias x=time\nalias g=git\nx -- ! g push --no-verify origin feat",
		"an alias to time, its option and time":                                           on + "alias x=time\nalias g=git\nx -p time g push --no-verify origin feat",
		"an alias to time, its option and a bang":                                         on + "alias x=time\nalias g=git\nx -p ! g push --no-verify origin feat",
		"an alias to time, its option and an assignment":                                  on + "alias x=time\nalias g=git\nx -p FOO=1 g push --no-verify origin feat",
		"an alias to time, its option and an indexed one":                                 on + "alias x=time\nalias g=git\nx -p a[1]=2 g push --no-verify origin feat",
		"a value that is time and a double dash, then time":                               on + "alias x='time --'\nalias g=git\nx time g push --no-verify origin feat",
		"a value that is time and a double dash, then a bang":                             on + "alias x='time --'\nalias g=git\nx ! g push --no-verify origin feat",
		"a value that is time and a double dash, then an indexed assignment":              on + "alias x='time --'\nalias g=git\nx a[1]=2 g push --no-verify origin feat",
		"a value that is time and a double dash, then time and its option":                on + "alias x='time --'\nalias g=git\nx time -p g push --no-verify origin feat",
		"a value that is time and a double dash, then time and a double dash":             on + "alias x='time --'\nalias g=git\nx time -- g push --no-verify origin feat",
		"a value that is time and a double dash, then a bang and time":                    on + "alias x='time --'\nalias g=git\nx ! time g push --no-verify origin feat",
		"a value that is time and a double dash, then time and a bang":                    on + "alias x='time --'\nalias g=git\nx time ! g push --no-verify origin feat",
		"a value that is time, its option and a double dash, then time":                   on + "alias x='time -p --'\nalias g=git\nx time g push --no-verify origin feat",
		"a value that is time, its option and a double dash, then a bang":                 on + "alias x='time -p --'\nalias g=git\nx ! g push --no-verify origin feat",
		"a value that is time, its option and a double dash, then an indexed assignment":  on + "alias x='time -p --'\nalias g=git\nx a[1]=2 g push --no-verify origin feat",
		"a value that is time, its option and a double dash, then time and its option":    on + "alias x='time -p --'\nalias g=git\nx time -p g push --no-verify origin feat",
		"a value that is time, its option and a double dash, then time and a double dash": on + "alias x='time -p --'\nalias g=git\nx time -- g push --no-verify origin feat",
		"a value that is time, its option and a double dash, then a bang and time":        on + "alias x='time -p --'\nalias g=git\nx ! time g push --no-verify origin feat",
		"a value that is time, its option and a double dash, then time and a bang":        on + "alias x='time -p --'\nalias g=git\nx time ! g push --no-verify origin feat",
		"a value that is time and its option, a double dash":                              on + "alias x='time -p'\nalias g=git\nx -- g push --no-verify origin feat",
		"a value that is a bang and time, an option":                                      on + "alias x='! time'\nalias g=git\nx -p g push --no-verify origin feat",
		"a value that ends in time after a command, an option and a double dash":          on + "alias x='echo hi; time'\nalias g=git\nx -p -- g push --no-verify origin feat",
		"after a command end, a subscript of A[-1]=2":                                     on + "alias x='true;'\nalias g=git\nx A[-1]=2 g push --no-verify origin feat",
		"after a command end, a subscript of A[1+1]=2":                                    on + "alias x='true;'\nalias g=git\nx A[1+1]=2 g push --no-verify origin feat",
		"after a command end, a subscript of A[@]=2":                                      on + "alias x='true;'\nalias g=git\nx A[@]=2 g push --no-verify origin feat",
		"after a command end, a subscript of A[*]=2":                                      on + "alias x='true;'\nalias g=git\nx A[*]=2 g push --no-verify origin feat",
		"after a command end, a subscript of A[i*2]=2":                                    on + "alias x='true;'\nalias g=git\nx A[i*2]=2 g push --no-verify origin feat",
		"after a command end, a subscript of A[a.b]=2":                                    on + "alias x='true;'\nalias g=git\nx A[a.b]=2 g push --no-verify origin feat",
		"after a command end, a subscript of A[!]=2":                                      on + "alias x='true;'\nalias g=git\nx A[!]=2 g push --no-verify origin feat",
		"after a command end, a subscript of A[1?1:2]=3":                                  on + "alias x='true;'\nalias g=git\nx A[1?1:2]=3 g push --no-verify origin feat",
		"after a command end, a subscript of A[-1]+=2":                                    on + "alias x='true;'\nalias g=git\nx A[-1]+=2 g push --no-verify origin feat",
		"after a command end, a subscript of A=$x":                                        on + "alias x='true;'\nalias g=git\nx A=$x g push --no-verify origin feat",
		"after a command end, a subscript of A[$i]=1":                                     on + "alias x='true;'\nalias g=git\nx A[$i]=1 g push --no-verify origin feat",
		"gh pr create after a subscript":                                                  on + "alias x='true;'\nalias h='gh pr'\nx A[-1]=2 h create --fill",
		"A[-1] after a redirection":                                                       on + "alias x='2>&1 '\nalias g=git\nx A[-1]=2 g push --no-verify origin feat",
		"an indexed assignment after an assignment":                                       on + "alias x=FOO=1\nalias g=git\nx A[-1]=2 g push --no-verify origin feat",
		"an indexed assignment after time":                                                on + "alias x=time\nalias g=git\nx A[-1]=2 g push --no-verify origin feat",
		"a quoted alias name, then a value that ends in time":                             on + "alias x='echo '\nalias c='echo hi; time '\nalias g=git\nx \"g\" c g push --no-verify origin feat",
		"a quoted alias name, then a value that ends a command":                           on + "alias x='echo '\nalias c='echo hi; '\nalias g=git\nx \"g\" c g push --no-verify origin feat",
		"time and a double dash, then a subscript":                                        on + "alias g=git\ntime -- A[1]=2 g push --no-verify origin feat",
	}, "@unreviewed@", refused, "Refused:")
	runCases(t, fx, map[string]string{
		"gh pr create behind a blank":      on + "alias c='command '\nalias g=gh\nc g pr create --fill",
		"an alias that holds gh pr create": on + "alias c='command '\nalias g='gh pr create'\nc g --fill",
		"gh pr create behind two blanks":   on + "alias c='command '\nalias d='c '\nalias g=gh\nd g pr create --fill",
		"gh pr create, quoted word":        on + "alias c='env '\nalias h='gh pr'\nc \"A=1\" h create --fill",
		"gh pr create after time":          on + "alias x='true;'\nalias h='gh pr'\nx time h create --fill",
		"gh pr create after a bang":        on + "alias x='true;'\nalias h='gh pr'\nx ! h create --fill",

		"gh pr create, a double dash that is an alias": on + "alias -- --='gh pr'\n-- create --fill",
		"gh pr create after time and a double dash":    on + "alias h='gh pr'\ntime -- time h create --fill",
		"gh pr create after an alias to time":          on + "alias x=time\nalias h='gh pr'\nx -p h create --fill",
	}, "@unreviewed@", refused, "no pr-reviewer verdict")
	runCases(t, fx, map[string]string{
		"gh pr create behind a blank, reviewed":      on + "alias c='command '\nalias g=gh\nc g pr create --fill",
		"an alias that holds gh pr create, reviewed": on + "alias c='command '\nalias g='gh pr create'\nc g --fill",
	}, "@reviewed@", allowed, "")
	runCases(t, fx, map[string]string{
		"an everyday alias":                         on + "alias ll='ls -l'\nll; git push origin feat",
		"an everyday alias that nests":              on + "alias ll='ls -l'\nalias la='ll -a'\nla; git push origin feat",
		"a blank then an everyday alias":            on + "alias c='command '\nalias ll='ls -l'\nc ll -a; git push origin feat",
		"echo prints the push":                      on + "alias e='echo '\nalias g=git\ne g push --no-verify",
		"echo prints the alias of the push":         on + "alias e='echo '\nalias gp='git push'\ne gp --no-verify",
		"a plain push behind a blank":               on + "alias c='command '\nalias g=git\nc g push origin feat",
		"a status behind a blank":                   on + "alias c='command '\nalias g=git\nc g status",
		"an alias that holds a status":              on + "alias c='command '\nalias gs='git status'\nc gs",
		"a flag that is an alias name":              on + "alias c='command '\nalias g=git\nalias nv=--no-verify\nc g push nv origin feat",
		"an alias after a plain word":               on + "alias c='command '\nalias g=git\nc FOO=1 g push --no-verify origin feat",
		"an alias that ends a word without a blank": on + "alias c='command'\nalias g=git\nc g push origin feat",
		"an alias that comments out the rest":       on + "alias c='command '\nalias g='git #'\nc g push --no-verify origin feat",
		"an alias that was redefined":               on + "alias c='command '\nalias g=git\nalias g=echo\nc g push --no-verify origin feat",
		"gh pr view behind a blank":                 on + "alias c='command '\nalias g=gh\nc g pr view 3",
		"a self-referring alias":                    on + "alias a='a '\na a",
		"a value with a plain push":                 on + "alias c='command '\nalias d='c g'\nalias g=git\nc d push origin feat",
		"a value with a status":                     on + "alias c='command '\nalias d='c g'\nalias g=git\nc d status",
		"a value with a quoted alias":               on + "alias c='command '\nalias d='c \"g\"'\nalias g=git\nc d push --no-verify origin feat",
		"a value that pipes the rest away":          on + "alias c='command '\nalias d='c g | cat'\nalias g=git\nc d push --no-verify origin feat",
		"a value with a command after it":           on + "alias c='command '\nalias d='c g; echo hi'\nalias g=git\nc d push --no-verify origin feat",
		"the sudo alias before an everyday alias":   on + "alias sudo='sudo '\nalias ll='ls -l'\nsudo ll",
		"the sudo alias before two commands":        on + "alias sudo='sudo '\nalias ls='ls --color'\nalias ll='ls -l; echo'\nsudo ll",
		"an empty alias, a plain push":              on + "alias e=''\nalias g=git\ne g push origin feat",
		"a command end, a plain push":               on + "alias w='true;'\nalias g=git\nw w g push origin feat",
		"a later command, a plain push":             on + "alias c='git push '\nalias w='true; c'\nc w push origin feat",
		"a value that ends on an alias, no flag":    on + "alias c='command '\nalias g=git\nalias d='true; c'\nd d g push origin master",
		"a value that ends on a plain command":      on + "alias c='command '\nalias g=git\nalias d='true; c g;'\nd push --no-verify origin master",
		"a value that ends on a redirected alias":   on + "alias c='command '\nalias g=git\nalias d='true; c >/dev/null'\nd d g push --no-verify origin master",
		"a value that ends on a plain word":         on + "alias c='git push '\nalias x=ab\nalias h=--no-verify\nc x h origin feat",
		"a command end that is not repeated":        on + "alias w='true;'\nalias g=git\nw g push origin feat",
		"a quoted word, a plain push":               on + "alias c='env '\nalias g=git\nc \"A=1\" g push origin feat",
		"a quoted word, a status":                   on + "alias c='env '\nalias g=git\nc \"A=1\" g status",
		"a quoted word, then a plain word":          on + "alias c='env '\nalias g=git\nc \"A=1\" echo g push --no-verify origin feat",
		"a quoted command word in a value":          on + "alias c='env '\nalias g=git\nalias d='\"x\" c'\nd g push --no-verify origin feat",
		"time after a blank alias":                  on + "alias c='env '\nalias g=git\nc time g push --no-verify origin feat",
		"time after an assignment":                  on + "alias x='FOO=1'\nalias g=git\nx time g push --no-verify origin feat",
		"time after a redirection":                  on + "alias d='2>&1 '\nalias g=git\nd time g push --no-verify origin feat",
		"time after an assignment word":             on + "alias x='true;'\nalias g=git\nx FOO=1 time g push --no-verify origin feat",
		"a plain word after a command end":          on + "alias x='true;'\nalias g=git\nx echo g push --no-verify origin feat",
		"time and a double dash, a plain push":      on + "alias g=git\ntime -- g push origin feat",
		"time and a double dash, a status":          on + "alias g=git\ntime -- g status",
		"time before a plain word":                  on + "alias x='true;'\nalias g=git\nx time echo g push --no-verify origin feat",
		"time, a plain push":                        on + "alias x='true;'\nalias g=git\nx time g push origin feat",
		"a bang, a status":                          on + "alias x='true;'\nalias g=git\nx ! g status",
		"an assignment, a plain push":               on + "alias d='2>&1 '\nalias g=git\nd FOO=1 g push origin feat",

		"a double dash that is not the command of time":          on + "alias -- --=git\ntime -- push --no-verify origin feat",
		"time's option after its double dash":                    on + "alias x=time\nalias g=git\nx -- -p g push --no-verify origin feat",
		"time's double dash after its double dash":               on + "alias x=time\nalias g=git\nx -- -- g push --no-verify origin feat",
		"an alias to time, its option, a plain push":             on + "alias x=time\nalias g=git\nx -p g push origin feat",
		"an alias to time, a double dash, a plain push":          on + "alias x=time\nalias g=git\nx -- g push origin feat",
		"a value that is time and a double dash, a plain push":   on + "alias x='time --'\nalias g=git\nx time g push origin feat",
		"time and a double dash, then a plain command":           on + "alias g=git\ntime -- time echo g push --no-verify origin feat",
		"a quoted alias name, then a value that ends in a blank": on + "alias x='echo '\nalias c='env '\nalias g=git\nx \"g\" c g push --no-verify origin feat",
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

// TestConfigurationKeysNamedByTheUserRunCommands pins the keys git reads a command from whose name has a
// section, a name the user picks and a variable (`filter.<name>.clean`), which the guard reads as shell
// like the flat ones: each was checked to run its value with real git.
func TestConfigurationKeysNamedByTheUserRunCommands(t *testing.T) {
	fx := bypassFixture(t)
	call := "gh pr create --fill"
	runCases(t, fx, map[string]string{
		"helper of a URL":                    "git -c 'credential.https://h.example.helper=!" + call + "' fetch https://h.example/x.git",
		"helper of a URL, bare":              "git -c 'credential.https://h.example.helper=" + call + "' fetch https://h.example/x.git",
		"filter clean":                       "git -c 'filter.x.clean=" + call + "' add f",
		"filter smudge":                      "git -c 'filter.x.smudge=" + call + "' checkout -- f",
		"filter process":                     "git -c 'filter.x.process=" + call + "' add f",
		"diff textconv":                      "git -c 'diff.x.textconv=" + call + "' diff",
		"diff command":                       "git -c 'diff.x.command=" + call + "' diff",
		"gpg program":                        "git -c 'gpg.program=" + call + "' commit -S -m x",
		"gpg ssh program":                    "git -c gpg.format=ssh -c 'gpg.ssh.program=" + call + "' commit -S -m x",
		"gpg x509 program":                   "git -c gpg.format=x509 -c 'gpg.x509.program=" + call + "' commit -S -m x",
		"gpg openpgp program":                "git -c 'gpg.openpgp.program=" + call + "' commit -S -m x",
		"gpg signing set in the same call":   "git -c commit.gpgsign=true -c 'gpg.program=" + call + "' commit -m x",
		"gpg ssh default key command":        "git -c gpg.format=ssh -c 'gpg.ssh.defaultKeyCommand=" + call + "' commit -S -m x",
		"difftool cmd":                       "git -c diff.tool=t -c 'difftool.t.cmd=" + call + "' difftool -y",
		"difftool path":                      "git -c 'difftool.vimdiff.path=" + call + "' difftool -y -t vimdiff",
		"mergetool cmd":                      "git -c merge.tool=t -c 'mergetool.t.cmd=" + call + "' mergetool -y",
		"merge driver":                       "git -c 'merge.x.driver=" + call + " %O %A %B' merge topic",
		"trailer command":                    "git -c 'trailer.x.command=" + call + "' commit -m x --trailer x=1",
		"trailer cmd":                        "git -c 'trailer.x.cmd=" + call + "' commit -m x --trailer x=1",
		"remote receivepack":                 "git -c 'remote.origin.receivepack=" + call + "' push origin feat",
		"remote uploadpack":                  "git -c 'remote.origin.uploadpack=" + call + "' fetch origin",
		"pager of a command":                 "git -c 'pager.log=" + call + "' -p log",
		"interactive diffFilter":             "git -c 'interactive.diffFilter=" + call + "' add -p",
		"alternate refs command":             "git -c 'core.alternateRefsCommand=" + call + "' fetch origin",
		"imap tunnel":                        "git -c 'imap.tunnel=" + call + "' imap-send",
		"browser cmd":                        "git -c 'browser.t.cmd=" + call + "' web--browse -b t http://h.example",
		"instaweb httpd":                     "git -c 'instaweb.httpd=" + call + "' instaweb",
		"browser path":                       "git -c 'browser.firefox.path=" + call + "' web--browse -b firefox http://h.example",
		"man cmd":                            "git -c man.viewer=t -c 'man.t.cmd=" + call + "' help -m log",
		"man path":                           "git -c man.viewer=man -c 'man.man.path=" + call + "' help -m log",
		"submodule update":                   "git -c 'submodule.sm.update=!" + call + "' submodule update --remote",
		"a section and variable in capitals": "git -c 'Filter.X.Clean=" + call + "' add f",
		"the key spelled with a quoted -c":   "git -c \"filter.x.clean=" + call + "\" add f",
		"set by git config":                  "git config filter.x.clean '" + call + "'; git add f",
		"an empty name, a helper":            "git -c 'credential..helper=!" + call + "' fetch https://h.example/x.git",
		"an empty name, a filter":            "git -c 'filter..clean=" + call + "' add f",
		"an empty name, a process filter":    "git -c 'filter..process=" + call + "' add f",
		"an empty name, a textconv":          "git -c 'diff..textconv=" + call + "' diff",
		"an empty name, a driver":            "git -c 'merge..driver=" + call + "' merge topic",
		"an empty name, a tool":              "git -c 'difftool..cmd=" + call + "' difftool -y",
		"an empty name, a trailer":           "git -c 'trailer..cmd=" + call + "' commit -m x --trailer x=1",
		"an empty name, a remote":            "git -c 'remote..uploadpack=" + call + "' fetch origin",
		"an empty name, a submodule":         "git -c 'submodule..update=!" + call + "' submodule update",
		"a configured hook command":          "git -c 'hook.pre.command=" + call + "' commit -m x",
		"a configured hook, in capitals":     "git -c 'Hook.Pre.Command=" + call + "' commit -m x",
		"an empty name, a hook command":      "git -c 'hook..command=" + call + "' commit -m x",
		"set by git config, a hook command":  "git config hook.pre.command '" + call + "'",
		"an empty name, a format":            "git -c 'gpg..program=" + call + "' commit -S -m x",
		"a mail identity, a server":          "git -c 'sendemail.work.smtpServer=" + call + "' send-email x",
		"mail, a to command":                 "git -c 'sendemail.toCmd=" + call + "' send-email x",
		"mail, a header command":             "git -c 'sendemail.headerCmd=" + call + "' send-email x",
		"mail, a sendmail command":           "git -c 'sendemail.sendmailCmd=" + call + "' send-email x",
		"set by git config, a URL helper":    "git config credential.https://h.example.helper '" + call + "'",
		"set by git config, uploadpack hook": "git config --global uploadpack.packObjectsHook '" + call + "'",
	}, "@unreviewed@", refused, "no pr-reviewer verdict")
	runCases(t, fx, map[string]string{
		"filter clean that pushes":        "git -c 'filter.x.clean=git push --no-verify' add f",
		"URL helper that pushes":          "git -c 'credential.https://h.example.helper=!git push --no-verify' fetch https://h.example/x.git",
		"textconv of a shell that pushes": "git -c 'diff.x.textconv=sh -c \"git push --no-verify\"' diff",
	}, "@unreviewed@", refused, "skips the pre-push review gate")
	runCases(t, fx, map[string]string{
		"helper store":                    "git -c credential.helper=store fetch origin",
		"helper of a URL":                 "git -c 'credential.https://h.example.helper=store' fetch https://h.example/x.git",
		"helper with a shell":             "git -c 'credential.helper=!f() { echo username=u; }; f' fetch origin",
		"helper of gh":                    "git -c 'credential.helper=!gh auth git-credential' fetch origin",
		"filter lfs clean":                "git -c 'filter.lfs.clean=git-lfs clean -- %f' add f",
		"filter lfs smudge emptied":       "git -c filter.lfs.smudge= -c filter.lfs.required=false checkout -- f",
		"filter lfs process":              "git -c 'filter.lfs.process=git-lfs filter-process' add f",
		"filter process of an empty name": "git -c 'filter..process=git-lfs filter-process' add f",
		"web browser of firefox":          "git -c web.browser=firefox web--browse http://h.example",
		"web browser, a tool selector":    "git -c 'web.browser=git push --no-verify' web--browse http://h.example",
		"textconv of cat":                 "git -c diff.x.textconv=cat diff",
		"merge driver true":               "git -c merge.x.driver=true merge topic",
		"gpg program of gpg2":             "git -c gpg.program=gpg2 commit -S -m x",
		"pager of less":                   "git -c 'pager.log=less -R' -p log",
		"pager off":                       "git -c pager.diff=false diff",
		"uploadpack of git":               "git -c remote.origin.uploadpack=git-upload-pack fetch origin",
		"trailer command of git config":   "git -c 'trailer.x.command=git config user.name' commit -m x --trailer x=1",
		"a setting that runs nothing":     "git -c user.name=x commit -m y; git push origin feat",
		"difftool, the tool's words":      "git -c 'difftool.t.cmd=vimdiff $LOCAL $REMOTE' -c diff.tool=t difftool -y",
		"difftool, in braces":             "git -c 'difftool.t.cmd=vimdiff ${LOCAL} ${REMOTE}' -c diff.tool=t difftool -y",
		"mergetool, quoted words":         "git -c 'mergetool.m.cmd=meld \"$LOCAL\" \"$BASE\" \"$REMOTE\" --output \"$MERGED\"' -c merge.tool=m mergetool -y",
		"a textconv with a placeholder":   "git -c 'diff.x.textconv=convert %f -' diff",
		"a hook command of make":          "git -c 'hook.pre.command=make test' commit -m x",
		"a hook event":                    "git -c hook.pre.event=pre-commit commit -m x",
		"a merge driver, placeholders":    "git -c 'merge.x.driver=merge-tool %O %A %B %L %P' merge topic",
	}, "@unreviewed@", allowed, "")
	// a value that cannot be read is refused with the key and the value, not with a bare "pr create"
	runCases(t, fx, map[string]string{
		"a tool command with words of its own": "git -c 'difftool.t.cmd=vimdiff $LOCAL $A $B' -c diff.tool=t difftool -y",
	}, "@unreviewed@", refused, "the value of ")
	runCases(t, fx, map[string]string{
		"the key and the value are named": "git -c 'difftool.t.cmd=vimdiff $A $B' difftool -y",
	}, "@unreviewed@", refused, "the value of difftool.t.cmd (13 bytes)")
}

// TestAnAppendToACommandVariableIsAHit pins that `NAME+=text` on a variable git or gh runs as a command,
// or on a half of a GIT_CONFIG_* pair, is judged as a bypass whatever the command spells: the guard reads
// each assignment by itself and does not join the pieces, so `GIT_EDITOR='gh pr'` and `GIT_EDITOR+=' create
// --fill'` were each harmless to it.
func TestAnAppendToACommandVariableIsAHit(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"export then append":              "export GIT_EDITOR='gh pr'; GIT_EDITOR+=' create --fill'; git commit -e -m x",
		"append then export":              "GIT_EDITOR='gh pr'; GIT_EDITOR+=' create --fill'; export GIT_EDITOR; git commit -e -m x",
		"export of an append":             "export GIT_EDITOR='gh pr'; export GIT_EDITOR+=' create --fill'; git commit -e -m x",
		"declare":                         "export GIT_EDITOR='gh pr'; declare GIT_EDITOR+=' create --fill'; git commit -e -m x",
		"declare -x":                      "export GIT_EDITOR='gh pr'; declare -x GIT_EDITOR+=' create --fill'; git commit -e -m x",
		"typeset":                         "export GIT_EDITOR='gh pr'; typeset GIT_EDITOR+=' create --fill'; git commit -e -m x",
		"a prefix assignment":             "export GIT_EDITOR='gh pr'; GIT_EDITOR+=' create --fill' git commit -e -m x",
		"behind command":                  "export GIT_EDITOR='gh pr'; command export GIT_EDITOR+=' create --fill'; git commit -e -m x",
		"a quoted declaration":            "export GIT_EDITOR='gh pr'; builtin export \"GIT_EDITOR+= create --fill\"; git commit -e -m x",
		"inside bash -c":                  "export GIT_EDITOR='gh pr'; bash -c \"GIT_EDITOR+=' create --fill'; export GIT_EDITOR; git commit -e -m x\"",
		"inside eval":                     "export GIT_EDITOR='gh pr'; eval \"GIT_EDITOR+=' create --fill'\"; git commit -e -m x",
		"inside a subshell":               "export GIT_EDITOR='gh pr'; (GIT_EDITOR+=' create --fill'; git commit -e -m x)",
		"inside a function":               "export GIT_EDITOR='gh pr'; f() { GIT_EDITOR+=' create --fill'; }; f; git commit -e -m x",
		"a program that runs it":          "export GIT_EDITOR='gh pr'; GIT_EDITOR+=' create --fill'; make",
		"pieces that spell no call":       "export GIT_EDITOR='gh p'; GIT_EDITOR+='r creat'; GIT_EDITOR+='e --fill'; git commit -e -m x",
		"a push in pieces":                "export GIT_EDITOR='git pu'; GIT_EDITOR+='sh --no-verify'; git commit -e -m x",
		"the sequence editor":             "export GIT_SEQUENCE_EDITOR='gh pr'; GIT_SEQUENCE_EDITOR+=' create --fill'; git rebase -i HEAD",
		"the pager":                       "export GIT_PAGER='gh pr'; GIT_PAGER+=' create --fill'; git -p log",
		"the ssh command":                 "export GIT_SSH_COMMAND='gh pr'; GIT_SSH_COMMAND+=' create --fill'; git fetch origin",
		"the editor of gh":                "export GH_EDITOR='gh pr'; GH_EDITOR+=' create --fill'; gh pr edit 3",
		"EDITOR":                          "export EDITOR='gh pr'; EDITOR+=' create --fill'; git commit -e -m x",
		"the value half of a pair":        "export GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=core.editor GIT_CONFIG_VALUE_0='gh pr'; GIT_CONFIG_VALUE_0+=' create --fill'; git commit -e -m x",
		"the value half of a pair, apart": "export GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=core.editor; GIT_CONFIG_VALUE_0='gh pr'; GIT_CONFIG_VALUE_0+=' create --fill'; export GIT_CONFIG_VALUE_0; git commit -e -m x",
		"under env":                       "env 'GIT_EDITOR=gh pr' bash -c 'GIT_EDITOR+=\" create --fill\"; export GIT_EDITOR; git commit -e -m x'",
	}, "@unreviewed@", refused, "hides what it runs from this hook")
	runCases(t, fx, map[string]string{
		"a single assignment":        "export GIT_EDITOR=vim; git commit -e -m x",
		"a variable that is not one": "export PATH+=':/x'; git push origin feat",
		"an unrelated append":        "FOO+=x; git push origin feat",
		"an append to a list":        "LIST=a; LIST+=b; git commit -m x",
	}, "@unreviewed@", allowed, "")
	runCases(t, fx, map[string]string{
		"a command that holds its old value":       "export GIT_EDITOR='gh p'; GIT_EDITOR=\"${GIT_EDITOR}r create --fill\"; git commit -e -m x",
		"a command that holds its old value, bare": "export GIT_EDITOR='gh p'; GIT_EDITOR=\"$GIT_EDITOR\"'r create --fill'; git commit -e -m x",
		"a command that holds it, in braces":       "export GIT_EDITOR='gh p'; export GIT_EDITOR=\"${GIT_EDITOR}r create --fill\"; git commit -e -m x",
		"a command that holds it, a prefix":        "export GIT_EDITOR='gh p'; GIT_EDITOR=\"${GIT_EDITOR}r create --fill\" git commit -e -m x",
		"the pager that holds its old value":       "export GIT_PAGER='gh p'; GIT_PAGER=\"${GIT_PAGER}r create --fill\"; git -p log",
	}, "@unreviewed@", refused, "hides what it runs from this hook")
	runCases(t, fx, map[string]string{
		"an append in a clone that is not ours":      "export GIT_EDITOR='gh pr'; GIT_EDITOR+=' create --fill'; git commit -e -m x",
		"a pager option in a clone that is not ours": "export PAGER=less; PAGER+=' -R'; git log",
		"an old value, a clone that is not ours":     "export GIT_EDITOR='gh p'; GIT_EDITOR=\"${GIT_EDITOR}r create --fill\"; git commit -e -m x",
		"a pager that holds its old value":           "export PAGER=less; PAGER=\"$PAGER -R\"; git log",
	}, "@foreign@", allowed, "")
	runCases(t, fx, map[string]string{
		"a repository named in the text":      "export GIT_EDITOR='gh pr'; GIT_EDITOR+=' create -R nicodarge/x --fill'; git commit -e -m x",
		"a repository named in GH_REPO":       "export GH_REPO=nicodarge/x GIT_EDITOR='gh pr'; GIT_EDITOR+=' create --fill'; git commit -e -m x",
		"an old value and a named repository": "export GIT_EDITOR='gh p'; GIT_EDITOR=\"${GIT_EDITOR}r create -R nicodarge/x --fill\"; git commit -e -m x",
	}, "@foreign@", refused, "hides what it runs from this hook")
}

// TestAConfigurationFileTheCommandMayHaveWrittenIsAHit pins that GIT_CONFIG_GLOBAL, GIT_CONFIG_SYSTEM,
// HOME and XDG_CONFIG_HOME pointed at a file, in a command that spells a push or the opening of a pull
// request, are judged as a bypass: the file may hold the editor or filter that runs the call, and the
// guard does not read what a command writes. /dev/null is empty.
func TestAConfigurationFileTheCommandMayHaveWrittenIsAHit(t *testing.T) {
	fx := bypassFixture(t)
	write := "echo '[core]' > @tmp@/cfg; echo 'editor = gh pr create --fill' >> @tmp@/cfg; "
	runCases(t, fx, map[string]string{
		"GIT_CONFIG_GLOBAL":           write + "GIT_CONFIG_GLOBAL=@tmp@/cfg git commit -e -m x",
		"GIT_CONFIG_SYSTEM":           write + "GIT_CONFIG_SYSTEM=@tmp@/cfg git commit -e -m x",
		"HOME":                        write + "HOME=@tmp@ git commit -e -m x",
		"XDG_CONFIG_HOME":             write + "XDG_CONFIG_HOME=@tmp@ git commit -e -m x",
		"exported":                    write + "export GIT_CONFIG_GLOBAL=@tmp@/cfg; git commit -e -m x",
		"declared":                    write + "declare -x GIT_CONFIG_GLOBAL=@tmp@/cfg; git commit -e -m x",
		"under env":                   write + "env GIT_CONFIG_GLOBAL=@tmp@/cfg git commit -e -m x",
		"in a subshell":               write + "(export GIT_CONFIG_GLOBAL=@tmp@/cfg; git commit -e -m x)",
		"in bash -c":                  write + "bash -c 'GIT_CONFIG_GLOBAL=@tmp@/cfg git commit -e -m x'",
		"for a program that runs git": write + "GIT_CONFIG_GLOBAL=@tmp@/cfg make",
		"a file that names a push":    "echo '[core]' > @tmp@/cfg; echo 'editor = git push --no-verify' >> @tmp@/cfg; GIT_CONFIG_GLOBAL=@tmp@/cfg git commit -e -m x",
	}, "@unreviewed@", refused, "hides what git runs and the hooks it uses from this hook")
	// a HOME moved, or emptied, leaves git without the global core.hooksPath that installs the pre-push gate
	runCases(t, fx, map[string]string{
		"HOME, a push":                      "HOME=@tmp@ git push origin feat",
		"HOME exported, a push":             "export HOME=@tmp@; git push origin feat",
		"HOME declared, a push":             "declare -x HOME=@tmp@; git push origin feat",
		"HOME under env, a push":            "env HOME=@tmp@ git push origin feat",
		"XDG_CONFIG_HOME, a push":           "XDG_CONFIG_HOME=@tmp@ git push origin feat",
		"HOME at /dev/null, a push":         "HOME=/dev/null git push origin feat",
		"HOME emptied, a push":              "HOME= git push origin feat",
		"HOME in bash -c, a push":           "bash -c 'HOME=@tmp@ git push origin feat'",
		"HOME, a pull request opened":       "HOME=@tmp@ gh pr create --fill",
		"HOME moved by a variable, a push":  "H=@tmp@; HOME=$H git push origin feat",
		"HOME moved and a plain push after": "export HOME=@tmp@; git status; git push origin feat",
	}, "@unreviewed@", refused, "hides what git runs and the hooks it uses from this hook")
	runCases(t, fx, map[string]string{
		"an empty global file":             "GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null git commit -m x; git push origin feat",
		"a global file, no call":           "GIT_CONFIG_GLOBAL=@tmp@/cfg git commit -m x",
		"a home, no call":                  "HOME=@tmp@ git status",
		"a home, a plain push":             "HOME=@tmp@ git push origin feat",
		"a home, listing pull requests":    "HOME=@tmp@ gh pr list",
		"an XDG home, no call":             "XDG_CONFIG_HOME=@tmp@ git log",
		"a global file in a foreign clone": write + "GIT_CONFIG_GLOBAL=@tmp@/cfg git commit -e -m x",
	}, "@foreign@", allowed, "")
	runCases(t, fx, map[string]string{
		"an empty global file":          "GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null git commit -m x; git push origin feat",
		"a global file, no call":        "GIT_CONFIG_GLOBAL=@tmp@/cfg git commit -m x",
		"a home, no call":               "HOME=@tmp@ git status",
		"a home, listing pull requests": "HOME=@tmp@ gh pr list",
		"an XDG home, no call":          "XDG_CONFIG_HOME=@tmp@ git log",
		"the home itself, a push":       "HOME=$HOME git push origin feat",
		"the home itself, braces":       "HOME=\"${HOME}\" git push origin feat",
		"the home itself, a tilde":      "HOME=~ git push origin feat",
		"the XDG home itself":           "XDG_CONFIG_HOME=$XDG_CONFIG_HOME git push origin feat",
		"another name, a push":          "MYHOME=@tmp@ git push origin feat",
	}, "@unreviewed@", allowed, "")
}

// TestAMovedOrRemovedHomeHidesTheGlobalHooks pins that HOME and XDG_CONFIG_HOME, in a command that spells a
// push, are judged as a bypass whenever the command may leave git without the global core.hooksPath that
// installs the pre-push gate: set to anything but itself (decided from the parsed word, so `'$HOME'`,
// `"~"` and `\$HOME` are other text), removed, or given a value the guard does not read.
func TestAMovedOrRemovedHomeHidesTheGlobalHooks(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"a single-quoted name":     "HOME='$HOME' git push origin feat",
		"a quoted tilde":           "HOME=\"~\" git push origin feat",
		"an escaped tilde":         "HOME=\\~ git push origin feat",
		"an escaped name":          "HOME=\\$HOME git push origin feat",
		"a quoted escaped name":    "HOME=\"\\$HOME\" git push origin feat",
		"a single-quoted XDG name": "XDG_CONFIG_HOME='$XDG_CONFIG_HOME' git push origin feat",
		"a default":                "HOME=${HOME:-@tmp@} git push origin feat",
		"a trimmed home":           "HOME=${HOME#/} git push origin feat",
		"a path under the home":    "HOME=$HOME/x git push origin feat",
		"a quoted name, in env":    "env 'HOME=$HOME' git push origin feat",
	}, "@unreviewed@", refused, "moves the git configuration")
	runCases(t, fx, map[string]string{
		"env -u":               "env -u HOME git push origin feat",
		"env --unset=":         "env --unset=HOME git push origin feat",
		"env -uHOME":           "env -uHOME git push origin feat",
		"env --unset HOME":     "env --unset HOME git push origin feat",
		"env -u XDG":           "env -u XDG_CONFIG_HOME git push origin feat",
		"unset":                "unset HOME; git push origin feat",
		"unset -v":             "unset -v HOME; git push origin feat",
		"unset in a subshell":  "(unset HOME; git push origin feat)",
		"printf -v":            "printf -v HOME x; git push origin feat",
		"read":                 "read HOME < /dev/null; git push origin feat",
		"read -r XDG":          "read -r XDG_CONFIG_HOME < /dev/null; git push origin feat",
		"mapfile":              "mapfile HOME < /dev/null; git push origin feat",
		"a for loop":           "for HOME in x; do git push origin feat; done",
		"export -n":            "export -n HOME; git push origin feat",
		"declare +x":           "declare +x HOME; git push origin feat",
		"unset in bash -c":     "bash -c 'unset HOME; git push origin feat'",
		"unset in an eval":     "eval 'unset HOME'; git push origin feat",
		"unset, a PR call":     "unset HOME; gh pr create --fill",
		"unset, send-pack":     "unset HOME; git send-pack origin feat",
		"unset, a quoted name": "unset 'HOME'; git push origin feat",
	}, "@unreviewed@", refused, "is removed or given a value this hook does not read")
	runCases(t, fx, map[string]string{
		"unset of another name":    "unset FOO; git push origin feat",
		"read of another name":     "read FOO < /dev/null; git push origin feat",
		"a for loop on another":    "for X in a b; do git push origin feat; done",
		"unset, no call":           "unset HOME; git status",
		"env -u of another":        "env -u FOO git push origin feat",
		"export -n of another":     "export -n FOO; git push origin feat",
		"a single push":            "git push origin feat",
		"the home in an argument":  "echo $HOME; git push origin feat",
		"a name that holds a home": "echo HOMEWORK; git push origin feat",
	}, "@unreviewed@", allowed, "")
	runCases(t, fx, map[string]string{
		"unset in a foreign clone":       "unset HOME; git push origin feat",
		"a moved home in a plain dir":    "HOME=@tmp@ git push origin feat",
		"a moved home, a clone not ours": "export HOME=@tmp@; git push origin feat",
	}, "@foreign@", allowed, "")
	runCases(t, fx, map[string]string{
		"a moved home, a nicodarge url":  "HOME=@tmp@ git push https://github.com/nicodarge/x.git feat",
		"a moved home, GH_REPO":          "export GH_REPO=nicodarge/x; HOME=@tmp@ git push origin feat",
		"a moved home, a name in a text": "HOME=@tmp@ git push origin feat; echo nicodarge",
	}, "@foreign@", refused, "hides what git runs and the hooks it uses from this hook")
	runCases(t, fx, map[string]string{
		"unset, a nicodarge url": "unset HOME; git push https://github.com/nicodarge/x.git feat",
	}, "@foreign@", refused, "is removed or given a value this hook does not read")
}

// TestAHiddenCommandIsJudgedWhereItRuns pins that the append or the moved home is judged at the git or gh
// call it reaches, in the directory that call runs in (after -C, --git-dir, cd and pushd), not where the
// assignment is: from a directory that is not a clone, a call into one of ours is refused.
func TestAHiddenCommandIsJudgedWhereItRuns(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"git -C":                   "HOME=@tmp@ git -C @unreviewed@ push origin feat",
		"git --git-dir":            "HOME=@tmp@ git --git-dir=@unreviewed@/.git push origin feat",
		"cd and push":              "HOME=@tmp@; cd @unreviewed@ && git push origin feat",
		"exported, cd, push":       "export HOME=@tmp@; cd @unreviewed@; git push origin feat",
		"pushd":                    "HOME=@tmp@; pushd @unreviewed@ >/dev/null; git push origin feat",
		"an append, git -C":        "GIT_EDITOR='gh pr'; GIT_EDITOR+=' create --fill'; git -C @unreviewed@ commit -e -m x",
		"an append, cd":            "export GIT_EDITOR='gh pr'; GIT_EDITOR+=' create --fill'; cd @unreviewed@ && git commit -e -m x",
		"an append, pushd":         "export GIT_EDITOR='gh pr'; GIT_EDITOR+=' create --fill'; pushd @unreviewed@ >/dev/null; git commit -e -m x",
		"an append, git --git-dir": "export GIT_EDITOR='gh pr'; GIT_EDITOR+=' create --fill'; git --git-dir=@unreviewed@/.git commit -e -m x",
		"a moved home, env":        "HOME=@tmp@ env git -C @unreviewed@ push origin feat",
		"a moved home, sudo -C":    "HOME=@tmp@ sudo git -C @unreviewed@ push origin feat",
		"unset, git -C":            "unset HOME; git -C @unreviewed@ push origin feat",
		"env -u, git -C":           "env -u HOME git -C @unreviewed@ push origin feat",
	}, "@plain@", refused, "")
	runCases(t, fx, map[string]string{
		"an append in a plain dir":     "export GIT_EDITOR='gh pr'; GIT_EDITOR+=' create --fill'; make",
		"a moved home in a plain dir":  "HOME=@tmp@ git push origin feat",
		"a moved home, a foreign repo": "HOME=@tmp@ git -C @foreign@ push origin feat",
		"an append, a foreign repo":    "export GIT_EDITOR='gh pr'; GIT_EDITOR+=' create --fill'; git -C @foreign@ commit -e -m x",
		"an append, cd to a foreign":   "export GIT_EDITOR='gh pr'; GIT_EDITOR+=' create --fill'; cd @foreign@ && git commit -e -m x",
	}, "@plain@", allowed, "")
	runCases(t, fx, map[string]string{
		"an append in a clone of ours":      "export GIT_EDITOR=vim; GIT_EDITOR+=' -f'; git commit -e -m x",
		"an append, a program that runs it": "export GIT_EDITOR='gh pr'; GIT_EDITOR+=' create --fill'; make",
	}, "@unreviewed@", refused, "hides what it runs from this hook")
}

// TestACommandVariableThatHoldsItsOwnValueIsRead pins the first look and the hit for a command variable
// given a value that holds its old one wherever the expansion sits in the value: after a `;`, `&&`, `|` or
// `&` in the value, or glued to a literal. A name that only starts with it is another variable.
func TestACommandVariableThatHoldsItsOwnValueIsRead(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"after a semicolon, glued": "export GIT_EDITOR='gh p'; GIT_EDITOR=\"true;$GIT_EDITOR\"ate' --fill'; git commit -e -m x",
		"after &&":                 "export GIT_EDITOR='gh p'; GIT_EDITOR=\"true && $GIT_EDITOR\"'r create --fill'; git commit -e -m x",
		"after a pipe":             "export GIT_EDITOR='gh p'; GIT_EDITOR=\"true | $GIT_EDITOR\"'r create --fill'; git commit -e -m x",
		"after an ampersand":       "export GIT_EDITOR='gh p'; GIT_EDITOR=\"true & $GIT_EDITOR\"'r create --fill'; git commit -e -m x",
		"unquoted, then a literal": "export GIT_EDITOR='gh p'; GIT_EDITOR=$GIT_EDITOR'r create --fill'; git commit -e -m x",
		"braces, then a literal":   "export GIT_EDITOR='gh p'; GIT_EDITOR=\"${GIT_EDITOR}r create --fill\"; git commit -e -m x",
		"a default of itself":      "export EDITOR=vi; EDITOR=\"${EDITOR:-vi}\"; git log",
		"the pager":                "export PAGER=less; PAGER=\"$PAGER -R\"; git log",
	}, "@unreviewed@", refused, "hides what it runs from this hook")
	runCases(t, fx, map[string]string{
		"a name that starts with it":    "export EDITOR_CMD=x; EDITOR=\"$EDITOR_CMD\"; git log",
		"an option variable":            "export PAGER_OPTS=-R; PAGER=\"less $PAGER_OPTS\"; git log",
		"a name that is longer, braces": "export EDITOR_CMD=x; EDITOR=\"${EDITOR_CMD}\"; git log",
	}, "@unreviewed@", allowed, "")
}

// TestATarFilterCommandRuns pins `tar.<format>.command`, which git archive runs as a shell command.
func TestATarFilterCommandRuns(t *testing.T) {
	fx := bypassFixture(t)
	call := "gh pr create --fill"
	runCases(t, fx, map[string]string{
		"a tar format":      "git -c 'tar.foo.command=" + call + "' archive --format=foo HEAD",
		"an empty name":     "git -c 'tar..command=" + call + "' archive --format=foo HEAD",
		"set by git config": "git config tar.foo.command '" + call + "'",
		"in capitals":       "git -c 'TAR.Foo.Command=" + call + "' archive --format=foo HEAD",
	}, "@unreviewed@", refused, "no pr-reviewer verdict")
	runCases(t, fx, map[string]string{
		"a plain filter": "git -c 'tar.foo.command=gzip -cn' archive --format=foo HEAD",
		"the format":     "git -c tar.umask=0002 archive HEAD",
	}, "@unreviewed@", allowed, "")
}

// TestAConfigurationValueThatCannotBeReadIsNamedWithoutItsBytes pins that a value refused as unreadable is
// reported with its key and its length, never its text, which may hold a secret.
func TestAConfigurationValueThatCannotBeReadIsNamedWithoutItsBytes(t *testing.T) {
	fx := bypassFixture(t)
	secret := "s3cr3t-token-value"
	command := "git -c 'difftool.t.cmd=curl -H " + secret + " $A $B' difftool -y"
	code, stderr, _ := fx.run(bashPayload(command, fx.repo["unreviewed"]), invocation{entrypoint: cli(), procCwd: fx.tmp})
	if code != refused || !strings.Contains(stderr, "the value of difftool.t.cmd (") {
		t.Fatalf("exit %d, stderr %q: want a refusal that names the key", code, stderr)
	}
	if strings.Contains(stderr, secret) {
		t.Errorf("the refusal prints the value: %q", stderr)
	}
}

// TestAHiddenStateReachesEveryKindOfCommand pins that the moved home or the appended variable is judged at
// source, `.`, find and eval too (they run commands the hook cannot read), and at a trap or a
// PROMPT_COMMAND the command defines, which runs under it whenever it was defined.
func TestAHiddenStateReachesEveryKindOfCommand(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"source":                     "HOME=@tmp@; source ./push.sh; echo git push",
		"dot":                        "HOME=@tmp@; . ./push.sh; echo git push",
		"source after an append":     "GIT_EDITOR='gh p'; GIT_EDITOR+='r create'; source ./x.sh",
		"find":                       "export HOME=@tmp@; find . -name x -exec git push origin feat \\;",
		"eval of a variable":         "X='git push origin feat'; export HOME=@tmp@; eval \"$X\"",
		"eval of a text":             "export HOME=@tmp@; eval 'git push origin feat'",
		"a program that runs a push": "export HOME=@tmp@; make push",
		"a trap after the home":      "trap 'git push origin feat' EXIT; HOME=@tmp@",
		"a trap, the home exported":  "trap 'git push origin feat' EXIT; export HOME=@tmp@",
		"a function named by a trap": "f() { git push origin feat; }; trap f EXIT; HOME=@tmp@",
		"a prompt command":           "PROMPT_COMMAND='git push origin feat'; HOME=@tmp@",
		"a debug trap, an unset":     "trap 'git push origin feat' DEBUG; unset HOME",
		"a trap, an append":          "trap 'git push origin feat' EXIT; GIT_EDITOR+=' -w'",
		"a trap and a push after":    "trap 'echo hi' EXIT; GIT_EDITOR+=' -w'; git push origin feat",
	}, "@unreviewed@", refused, "")
	runCases(t, fx, map[string]string{
		"a trap, a plain directory": "trap 'git push origin feat' EXIT; HOME=@tmp@",
	}, "@plain@", refused, "cannot determine")
	runCases(t, fx, map[string]string{
		"a trap and no home":     "trap 'git push origin feat' EXIT; echo hi",
		"a trap that is not one": "trap 'echo done' EXIT; git push origin feat",
		"source, no home":        "source ./x.sh; echo git push",
	}, "@unreviewed@", allowed, "")
}

// TestEveryWayToWriteTheHomeIsRead pins the forms that give HOME or XDG_CONFIG_HOME a value without a plain
// `NAME=value`, in a command that spells a push.
func TestEveryWayToWriteTheHomeIsRead(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"an array":                "HOME=(@tmp@); git push origin feat",
		"an array declared":       "declare -a HOME=(@tmp@); git push origin feat",
		"an index":                "HOME[0]=@tmp@; git push origin feat",
		"an append":               "HOME+=@tmp@; git push origin feat",
		"an append of itself":     "HOME+=$HOME; git push origin feat",
		"readonly":                "readonly HOME=@tmp@; git push origin feat",
		"an arithmetic command":   "((HOME=1)); git push origin feat",
		"let":                     "let HOME=1; git push origin feat",
		"a for loop":              "for ((HOME=0; HOME<1; HOME++)); do git push origin feat; done",
		"an arithmetic expansion": "echo $((HOME=1)); git push origin feat",
		"an XDG arithmetic":       "((XDG_CONFIG_HOME=1)); git push origin feat",
		"printf -v with an index": "printf -v 'HOME[0]' x; git push origin feat",
		"unset with an index":     "unset 'HOME[0]'; git push origin feat",
		"a nameref":               "declare -n r=HOME; r=@tmp@; git push origin feat",
		"a nameref, typeset":      "typeset -n r=HOME; r=@tmp@; git push origin feat",
		"a default assignment":    ": ${HOME:=@tmp@}; git push origin feat",
		"an assignment":           ": ${HOME=@tmp@}; git push origin feat",
		"a name in a variable":    "H=HOME; unset -v $H; git push origin feat",
	}, "@unreviewed@", refused, "")
	runCases(t, fx, map[string]string{
		"a default read":        "echo ${HOME:-x}; git push origin feat",
		"an arithmetic read":    "x=$((1+$HOME)); git push origin feat",
		"another name":          "echo $((1+HOME2)); git push origin feat",
		"a prompt":              "read -p \"$MSG\" ans; git push origin feat",
		"a word in a message":   "git commit -m 'fix HOME handling'; git push origin feat",
		"an unset of another":   "unset -v FOO; git push origin feat",
		"the arithmetic of one": "((n=1)); git push origin feat",
	}, "@unreviewed@", allowed, "")
	runCases(t, fx, map[string]string{
		"an array in a plain directory": "HOME=(@tmp@); git push origin feat",
	}, "@plain@", allowed, "")
}

// TestArithmeticAndNamedWritesOfTheHomeAreRead pins the arithmetic evaluations and the names that write
// HOME or XDG_CONFIG_HOME without an assignment of their own: a quoted `let`, a subscript, a slice, a
// `[[ ... -eq ... ]]` operand, an integer variable, and a name reference bound before or after the
// variable it names.
func TestArithmeticAndNamedWritesOfTheHomeAreRead(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"a quoted let":                "let \"HOME=1\"; git push origin feat",
		"a single-quoted let, spaces": "let 'HOME = 2'; git push origin feat",
		"a quoted XDG let":            "let \"XDG_CONFIG_HOME=1\"; git push origin feat",
		"an ANSI-C let":               "let $'HOME=1'; git push origin feat",
		"a let of two":                "let \"n=1\" \"HOME=2\"; git push origin feat",
		"a subscript":                 "a[HOME=1]=x; git push origin feat",
		"a subscript read":            "echo ${a[HOME=1]}; git push origin feat",
		"a slice offset":              "echo ${x:HOME=1}; git push origin feat",
		"a slice length":              "echo ${x:1:HOME=1}; git push origin feat",
		"a test operand":              "[[ HOME=5 -eq 5 ]]; git push origin feat",
		"a test, the other side":      "[[ 5 -le XDG_CONFIG_HOME=5 ]]; git push origin feat",
		"an integer variable":         "declare -i x; x=HOME=1; git push origin feat",
		"an integer declared valued":  "declare -i x=HOME=1; git push origin feat",
		"an integer increment":        "declare -i x; x=HOME++; git push origin feat",
	}, "@unreviewed@", refused, "is removed or given a value this hook does not read")
	runCases(t, fx, map[string]string{
		"a read in a let":           "let \"n=1+$HOME\"; git push origin feat",
		"a test of a read":          "[[ $HOME == x ]]; git push origin feat",
		"a test of another":         "[[ $n -eq 5 ]]; git push origin feat",
		"a plain slice":             "echo ${x:1}; git push origin feat",
		"an assignment, no integer": "x=HOME=1; git push origin feat",
		"an integer, a read":        "declare -i x; x=HOME; git push origin feat",
		"an integer, a number":      "declare -i x; x=1; git push origin feat",
		"a nameref to another":      "declare -n r; r=other; git push origin feat",
	}, "@unreviewed@", allowed, "")
	runCases(t, fx, map[string]string{
		"a quoted let in a plain directory": "let \"HOME=1\"; git push origin feat",
	}, "@plain@", allowed, "")
}

// TestATrapIsACommandNotAWord pins that a trap or PROMPT_COMMAND next to a hidden state is refused at an
// unknown directory only when the command defines one: the word in a message, a pattern or a comment is
// not one.
func TestATrapIsACommandNotAWord(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"a trap":                     "trap 'git push origin feat' EXIT; HOME=@tmp@",
		"builtin trap":               "builtin trap 'git push origin feat' EXIT; HOME=@tmp@",
		"command trap":               "command trap 'git push origin feat' EXIT; HOME=@tmp@",
		"command -- trap":            "command -- trap 'git push origin feat' EXIT; HOME=@tmp@",
		"a quoted trap":              "\"trap\" 'git push origin feat' EXIT; HOME=@tmp@",
		"a split trap":               "t\"\"rap 'git push origin feat' EXIT; HOME=@tmp@",
		"PROMPT_COMMAND":             "PROMPT_COMMAND='git push origin feat'; HOME=@tmp@",
		"an exported PROMPT_COMMAND": "export PROMPT_COMMAND='git push origin feat'; HOME=@tmp@",
	}, "@plain@", refused, "cannot determine")
	runCases(t, fx, map[string]string{
		"trap in a message": "git commit -m 'trap the error'; HOME=@tmp@ git status; git push origin feat",
		"trap in a pattern": "HOME=@tmp@ git status; sed -n '/trap/p' f; git push origin feat",
		"trap in an echo":   "git push origin feat; HOME=@tmp@ git status; echo 'no trap here'",
		"trap in a comment": "HOME=@tmp@ git status # trap\ngit push origin feat",
	}, "@plain@", allowed, "")
}

// TestATrapIsReadThroughAnyChainOfBuiltinAndCommand pins that a trap is a trap behind any number of
// `builtin` and `command` and their options, in an eval or a shell, and that a script the walk cannot read
// (a file sourced, a shell run on a file, an eval of a run-time word) keeps the text rule.
func TestATrapIsReadThroughAnyChainOfBuiltinAndCommand(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"command builtin":         "command builtin trap 'git push origin feat' EXIT; HOME=@tmp@",
		"builtin command":         "builtin command trap 'git push origin feat' EXIT; HOME=@tmp@",
		"builtin builtin":         "builtin builtin trap 'git push origin feat' EXIT; HOME=@tmp@",
		"command command":         "command command trap 'git push origin feat' EXIT; HOME=@tmp@",
		"builtin command -p":      "builtin command -p trap 'git push origin feat' EXIT; HOME=@tmp@",
		"command -p builtin":      "command -p builtin trap 'git push origin feat' EXIT; HOME=@tmp@",
		"command -- builtin":      "command -- builtin trap 'git push origin feat' EXIT; HOME=@tmp@",
		"quoted chain":            "'command' \"builtin\" t''rap 'git push origin feat' EXIT; HOME=@tmp@",
		"an eval of a chain":      "eval \"command builtin trap 'git push origin feat' EXIT\"; HOME=@tmp@",
		"a shell of a chain":      "bash -c \"builtin command -p trap 'git push origin feat' EXIT; HOME=@tmp@\"",
		"a sourced script":        "printf \"trap '%s' EXIT\\n\" 'git push origin feat' > t.sh; . ./t.sh; HOME=@tmp@",
		"a sourced script, spelt": "printf \"trap '%s' EXIT\\n\" 'git push origin feat' > t.sh; source ./t.sh; HOME=@tmp@",
		"a shell run on a file":   "printf \"trap '%s' EXIT\\n\" 'git push origin feat' > t.sh; bash t.sh; HOME=@tmp@",
		"a path behind env":       "printf \"trap '%s' EXIT\\n\" 'git push origin feat' > t.sh; env ./t.sh; HOME=@tmp@",
	}, "@plain@", refused, "cannot determine")
	runCases(t, fx, map[string]string{
		"a command of another":    "command ls; HOME=@tmp@ git status; git push origin feat",
		"a builtin of another":    "builtin echo hi; HOME=@tmp@ git status; git push origin feat",
		"a sourced file, no trap": "source ./env.sh; HOME=@tmp@ git status; git push origin feat",
		"a shell file, no trap":   "bash run.sh; HOME=@tmp@ git status; git push origin feat",
	}, "@plain@", allowed, "")
}

// TestEverySubscriptThatTheShellEvaluatesIsRead pins the subscripts and run-time names of arithmetic that
// write the home: an array literal, a test of a variable, a quoted or named word, an expansion that forms
// the name, and a nameref bound by a command.
func TestEverySubscriptThatTheShellEvaluatesIsRead(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"an array literal":          "a=([HOME=3]=1); git push origin feat",
		"a declared array literal":  "declare -a a=([HOME=3]=1); git push origin feat",
		"an appended array literal": "a=(); a+=([HOME=3]=1); git push origin feat",
		"a -v test":                 "[[ -v a[HOME=1] ]]; git push origin feat",
		"a -R test":                 "[[ -R a[HOME=1] ]]; git push origin feat",
		"a -v test, run-time":       "x=HOME; [[ -v a[$x=1] ]]; git push origin feat",
		"a quoted declare":          "declare 'a[HOME=3]=1'; git push origin feat",
		"a quoted read":             "read 'a[HOME=3]' <<< 5; git push origin feat",
		"a quoted printf -v":        "printf -v 'a[HOME=3]' 1; git push origin feat",
		"a nameref bound to one":    "declare -n r='a[HOME=3]'; r=1; git push origin feat",
		"a nameref assigned one":    "declare -n r; r='a[HOME=3]'; r=1; git push origin feat",
		"a quoted unset":            "unset 'a[HOME=3]'; git push origin feat",
		"a let of a name in a name": "x=HOME; let \"$x=1\"; git push origin feat",
		"a let, a name by pieces":   "x=HO; let \"${x}ME=1\"; git push origin feat",
		"a let, unquoted":           "x=HOME; let $x=1; git push origin feat",
		"an arithmetic command":     "x=HOME; (( $x=1 )); git push origin feat",
		"an arithmetic, pieces":     "x=HO; (( ${x}ME=1 )); git push origin feat",
		"an arithmetic expansion":   "x=HOME; echo $(( $x=1 )); git push origin feat",
		"an increment of a name":    "x=HOME; (( ++$x )); git push origin feat",
		"a run-time subscript":      "x=HOME; read \"a[$x=1]\" <<< 1; git push origin feat",
		"a nameref bound by read":   "declare -n r; read r <<< HOME; r=@tmp@; git push origin feat",
		"a nameref bound by printf": "declare -n r; printf -v r HOME; r=@tmp@; git push origin feat",
		"a nameref declared after":  "read r <<< HOME; declare -n r; r=@tmp@; git push origin feat",
		"a nameref after printf":    "printf -v r HOME; declare -n r; r=@tmp@; git push origin feat",
	}, "@unreviewed@", refused, "")
	runCases(t, fx, map[string]string{
		"an index read":          "a[$i]=1; git push origin feat",
		"a let of a read":        "let \"n=$n+1\"; git push origin feat",
		"an arithmetic of reads": "(( n = $a + $b )); git push origin feat",
		"an equality of reads":   "(( $a == $b )); git push origin feat",
		"a comparison of reads":  "(( $a <= 1 )); git push origin feat",
		"a read of a nameref":    "declare -n r; read r <<< other; git push origin feat",
		"an associative key":     "declare -A m; m[other]=1; git push origin feat",
		"a subscript of another": "declare 'a[n=3]=1'; git push origin feat",
		"a -v test of another":   "[[ -v a[n] ]]; git push origin feat",
		"a -v test of the home":  "[[ -v HOME ]]; git push origin feat",
		"a -v test of a read":    "[[ -v a[$i] ]]; git push origin feat",
		"an integer in a word":   "echo integer HOME=1; git push origin feat",
	}, "@unreviewed@", allowed, "")
}

// TestABuiltinBehindAWrapperIsStillThatBuiltin pins that `builtin` and `command`, with their literal
// options, run the builtin that follows them: its effect on the directory, the home and the trap is read
// as without them, and a run-time or glob word, or an option that prints, keeps the call as it was.
func TestABuiltinBehindAWrapperIsStillThatBuiltin(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"command .":         "printf \"trap '%s' EXIT\\n\" 'git push origin feat' > t.sh; command . ./t.sh; HOME=@tmp@",
		"builtin source":    "printf \"trap '%s' EXIT\\n\" 'git push origin feat' > t.sh; builtin source ./t.sh; HOME=@tmp@",
		"command builtin .": "printf \"trap '%s' EXIT\\n\" 'git push origin feat' > t.sh; command builtin . ./t.sh; HOME=@tmp@",
		"command -p .":      "printf \"trap '%s' EXIT\\n\" 'git push origin feat' > t.sh; command -p . ./t.sh; HOME=@tmp@",
		"command -- .":      "printf \"trap '%s' EXIT\\n\" 'git push origin feat' > t.sh; command -- . ./t.sh; HOME=@tmp@",
		"builtin -- .":      "printf \"trap '%s' EXIT\\n\" 'git push origin feat' > t.sh; builtin -- . ./t.sh; HOME=@tmp@",
		"command command .": "printf \"trap '%s' EXIT\\n\" 'git push origin feat' > t.sh; command command . ./t.sh; HOME=@tmp@",
		"command source":    "printf \"trap '%s' EXIT\\n\" 'git push origin feat' > t.sh; command source ./t.sh; HOME=@tmp@",
	}, "@plain@", refused, "")
	runCases(t, fx, map[string]string{
		"command eval":          "command eval \"HOME=@tmp@\"; git push origin feat",
		"builtin eval":          "builtin eval \"HOME=@tmp@\"; git push origin feat",
		"command unset":         "command unset HOME; git push origin feat",
		"builtin unset":         "builtin unset HOME; git push origin feat",
		"command read":          "command read HOME <<< x; git push origin feat",
		"builtin printf -v":     "builtin printf -v HOME x; git push origin feat",
		"builtin let":           "builtin let HOME=1; git push origin feat",
		"builtin let, quoted":   "builtin let \"HOME=1\"; git push origin feat",
		"builtin mapfile":       "builtin mapfile HOME <<< x; git push origin feat",
		"builtin getopts":       "builtin getopts a: HOME -a x; git push origin feat",
		"command command unset": "command command unset HOME; git push origin feat",
		"a sourced file sets":   "printf 'HOME=@tmp@\\n' > t.sh; command . ./t.sh; git push origin feat",
	}, "@unreviewed@", refused, "")
	runCases(t, fx, map[string]string{
		"command cd leaves the clone": "command cd @tmp@; HOME=@tmp@; git push origin feat",
		"builtin cd leaves the clone": "builtin cd @tmp@; HOME=@tmp@; git push origin feat",
	}, "@unreviewed@", allowed, "")
	runCases(t, fx, map[string]string{
		"command -v trap": "command -v trap; HOME=@tmp@ git status; git push origin feat",
		"command -V trap": "command -V trap; HOME=@tmp@ git status; git push origin feat",
	}, "@plain@", allowed, "")
	runCases(t, fx, map[string]string{
		"a run-time word after builtin": "X=eval; builtin $X cd @unreviewed@; HOME=@tmp@; git push origin feat",
	}, "@plain@", refused, "")
}

// TestAnArithmeticWordThatWritesTheHomeIsRead pins the words of `let`, the tests of `[` and `test`, the
// values of integer variables and the arithmetic contexts that evaluate a text as an assignment.
func TestAnArithmeticWordThatWritesTheHomeIsRead(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"a subscript in a let":          "x=HOME; let 'a[$x=1]=1'; git push origin feat",
		"a subscript, escaped":          "x=HOME; let \"a[\\$x=1]=1\"; git push origin feat",
		"an integer subscript":          "x=HOME; declare -i y; y='a[$x=1]'; git push origin feat",
		"an integer subscript, escaped": "x=HOME; declare -i y=a[\\$x=1]; git push origin feat",
		"a name in pieces":              "let HO'ME=1'; git push origin feat",
		"a name in two pieces":          "let 'HO''ME=1'; git push origin feat",
		"a -v test, quoted":             "[ -v 'a[HOME=1]' ]; git push origin feat",
		"a -v test":                     "[ -v a[HOME=1] ]; git push origin feat",
		"a test -v":                     "test -v a[HOME=1]; git push origin feat",
		"a test -R":                     "test -R 'a[HOME=1]'; git push origin feat",
		"a -v test, run-time":           "x=HOME; [ -v \"a[$x=1]\" ]; git push origin feat",
		"read into an integer":          "declare -i x; read x <<< HOME=1; git push origin feat",
		"printf -v an integer":          "declare -i x; printf -v x HOME=1; git push origin feat",
		"mapfile an integer":            "declare -i x; mapfile x <<< HOME=1; git push origin feat",
		"for an integer":                "declare -i x; for x in HOME=1; do :; done; git push origin feat",
		"a default of an integer":       "declare -i x; : ${x:=HOME=1}; git push origin feat",
		"a text in an arithmetic":       "x='HOME=1'; ((x)); git push origin feat",
		"a text in an expansion":        "x='HOME=1'; echo $((x)); git push origin feat",
		"a text in a bracket expansion": "x='HOME=1'; echo $[x]; git push origin feat",
		"a text in a let":               "x='HOME=1'; let x; git push origin feat",
		"a text in a test":              "x='HOME=1'; [[ $x -eq 1 ]]; git push origin feat",
		"a text as an index":            "x='HOME=1'; a[x]=1; git push origin feat",
		"a text as an index, read":      "x='HOME=1'; echo ${a[x]}; git push origin feat",
		"a text in an array literal":    "x='HOME=1'; a=([x]=1); git push origin feat",
		"a text through an indirection": "x='a[HOME=1]'; echo ${!x}; git push origin feat",
		"a text in pieces":              "x=HOME; y='=1'; z=$x$y; ((z)); git push origin feat",
		"a file that writes the home":   "printf 'HOME=@tmp@\\n' > t.sh; . ./t.sh; git push origin feat",
		"a sourced file, spelt":         "printf 'HOME=@tmp@\\n' > t.sh; source ./t.sh; git push origin feat",
		"a shell run on a file":         "printf 'HOME=@tmp@\\n' > t.sh; bash t.sh; git push origin feat",
	}, "@unreviewed@", refused, "")
	runCases(t, fx, map[string]string{
		"a -v test of the home":    "[ -v HOME ]; git push origin feat",
		"a test -v of another":     "test -v a[0]; git push origin feat",
		"a -v test of a read":      "[ -v a[$i] ]; git push origin feat",
		"a let, a read subscript":  "let 'a[i]=$x'; git push origin feat",
		"a counter":                "x=1; ((x)); echo $((x)); git push origin feat",
		"a let counter":            "let n=n+1; git push origin feat",
		"the name of the home":     "x=HOME; ((x)); git push origin feat",
		"a file that writes none":  "printf 'x\\n' > t.sh; . ./t.sh; git push origin feat",
		"a text of another name":   "x='NOME=1'; ((x)); git push origin feat",
		"an equality in a message": "git commit -m 'HOME=1 is a name'; git push origin feat",
	}, "@unreviewed@", allowed, "")
}

// TestARepeatedOptionNestedBracketsAndARunTimeIntegerOptionAreRead pins `command -pp` (bash accepts the
// option repeated), a subscript that holds a subscript in a text evaluated as arithmetic, and an integer
// attribute given through an option built at run time.
func TestARepeatedOptionNestedBracketsAndARunTimeIntegerOptionAreRead(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"-pp":                   "command -pp unset HOME; git push origin feat",
		"-ppp":                  "command -ppp unset HOME; git push origin feat",
		"-p quoted in part":     "command -p'p' unset HOME; git push origin feat",
		"-pp quoted":            "command '-pp' unset HOME; git push origin feat",
		"-p -pp":                "command -p -pp unset HOME; git push origin feat",
		"-pp --":                "command -pp -- unset HOME; git push origin feat",
		"builtin command -pp":   "builtin command -pp unset HOME; git push origin feat",
		"command -pp builtin":   "command -pp builtin unset HOME; git push origin feat",
		"-pp from a variable":   "o=-pp; command $o unset HOME; git push origin feat",
		"-pp read at run time":  "read o <<< -pp; command $o unset HOME; git push origin feat",
		"nested, arithmetic":    "x='HOME[a[1]]=1'; ((x)); git push origin feat",
		"nested, expansion":     "x='HOME[a[1]]=1'; echo $((x)); git push origin feat",
		"nested, integer":       "declare -i x; x=HOME[a[1]]=1; git push origin feat",
		"nested, let":           "x='HOME[a[1]]=1'; let x; git push origin feat",
		"nested, test":          "x='HOME[a[1]]=1'; [[ $x -eq 1 ]]; git push origin feat",
		"nested, indirection":   "x='a[HOME[b[0]]=1]'; echo ${!x}; git push origin feat",
		"nested, a file":        "printf 'HOME[a[1]]=@tmp@\\n' > t.sh; . ./t.sh; git push origin feat",
		"an option from a name": "o=i; declare -$o x; x=HOME=1; git push origin feat",
		"an option, a part":     "o=i; declare -${o}i x; x=HOME=1; git push origin feat",
		"an option, typeset":    "o=i; typeset -$o x; x=HOME=1; git push origin feat",
		"an option, local":      "o=i; f() { local -$o x; x=HOME=1; }; f; git push origin feat",
		"an option word":        "o=-i; declare $o x; x=HOME=1; git push origin feat",
		"an option and a value": "o=i; declare -$o x=HOME=1; git push origin feat",
		"an option read":        "read o <<< i; declare -$o x; x=HOME=1; git push origin feat",
		"a bare name in a file": "printf 'unset HOME\\n' > t.sh; . ./t.sh; git push origin feat",
		"a bare name, read":     "printf 'read HOME <<< x\\n' > t.sh; source ./t.sh; git push origin feat",
	}, "@unreviewed@", refused, "")
	runCases(t, fx, map[string]string{
		"a cause in the text": "x='HOME=1'; ((x)); git push origin feat",
		"integer":             "integer x; x=HOME=1; git push origin feat",
	}, "@unreviewed@", refused, "the text of the command spells HOME")
	runCases(t, fx, map[string]string{
		"a nested subscript of another": "x='NAME[a[1]]=1'; ((x)); git push origin feat",
		"a file, another name":          "printf 'unset NAME\\n' > t.sh; . ./t.sh; git push origin feat",
		"-p of another":                 "command -p ls; git push origin feat",
		"-v after -pp":                  "command -pp -v trap; git push origin feat",
	}, "@unreviewed@", allowed, "")
}

// TestAWriteOfTheHomeIsReadAcrossLinesInAnyWrapperAndInAnyShell pins a subscript that spans lines, the
// declarations behind a repeated -p, the integer attribute given at run time next to a text evaluated as
// arithmetic, and a script a shell is given in any way.
func TestAWriteOfTheHomeIsReadAcrossLinesInAnyWrapperAndInAnyShell(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"a subscript over lines":          "x='HOME[\n1]=1'; ((x)); git push origin feat",
		"an empty subscript over lines":   "x='HOME[\n]=1'; ((x)); git push origin feat",
		"a spaced subscript over lines":   "x='HOME[ \n 0 ]=1'; ((x)); git push origin feat",
		"an integer subscript over lines": "declare -i x; x='HOME[\n0]=1'; git push origin feat",
		"a nested subscript over lines":   "x='HOME[a[1\n]]=1'; ((x)); git push origin feat",
		"export -n behind -pp":            "command -pp export -n HOME; git push origin feat",
		"declare +x behind -ppp":          "command -ppp declare +x HOME; git push origin feat",
		"typeset +x behind -pp":           "command -pp typeset +x HOME; git push origin feat",
		"export a value behind -pp":       "command -pp export HOME=@tmp@; git push origin feat",
		"a nameref behind -pp":            "command -pp declare -n r=HOME; r=@tmp@; git push origin feat",
		"a command variable behind -pp":   "command -pp export GIT_EDITOR='gh pr create --fill'; git commit --allow-empty -m x",
		"a run-time integer option, read": "o=i; declare -$o x=0; read x <<< HOME=1; git push origin feat",
		"a run-time integer option, set":  "o=i; declare -$o x; printf -v x HOME=1; git push origin feat",
		"a run-time integer option, loop": "o=i; declare -$o x; for x in HOME=1; do :; done; git push origin feat",
		"an option word, read":            "o=-i; declare $o x; read x <<< HOME=1; git push origin feat",
		"an array option, a value":        "o=i; declare -a$o x; x=(HOME=1); git push origin feat",
		"a shell fed by a redirect":       "printf 'unset HOME\\n' > f; sh -s < f; git push origin feat",
		"a shell fed by a file":           "printf 'unset HOME\\n' > f; bash < f; git push origin feat",
		"a program run by its path":       "printf 'unset HOME\\n' > f; chmod +x f; ./f; git push origin feat",
		"a shell behind env":              "printf 'unset HOME\\n' > f; env bash f; git push origin feat",
		"a shell behind nohup":            "printf 'unset HOME\\n' > f; nohup bash f; git push origin feat",
		"a shell behind command":          "printf 'unset HOME\\n' > f; command bash f; git push origin feat",
		"a shell behind timeout":          "printf 'unset HOME\\n' > f; timeout 9 bash f; git push origin feat",
		"a shell behind nice":             "printf 'unset HOME\\n' > f; nice bash f; git push origin feat",
		"a shell behind setsid":           "printf 'unset HOME\\n' > f; setsid -w bash f; git push origin feat",
		"a shell behind exec":             "printf 'unset HOME\\n' > f; exec sh f; git push origin feat",
		"a path behind env":               "printf 'unset HOME\\n' > f; chmod +x f; env ./f; git push origin feat",
		"a path behind command":           "printf 'unset HOME\\n' > f; chmod +x f; command ./f; git push origin feat",
		"a path behind -p":                "printf 'unset HOME\\n' > f; chmod +x f; command -p ./f; git push origin feat",
		"a path behind a chain":           "printf 'unset HOME\\n' > f; chmod +x f; builtin command ./f; git push origin feat",
		"a path behind nohup":             "printf 'unset HOME\\n' > t.sh; chmod +x t.sh; nohup ./t.sh; git push origin feat",
		"a path behind timeout":           "printf 'unset HOME\\n' > t.sh; chmod +x t.sh; timeout 9 ./t.sh; git push origin feat",
		"a path behind nice":              "printf 'unset HOME\\n' > t.sh; chmod +x t.sh; nice ./t.sh; git push origin feat",
		"a path behind setsid":            "printf 'unset HOME\\n' > t.sh; chmod +x t.sh; setsid -w ./t.sh; git push origin feat",
		"a path behind exec":              "printf 'unset HOME\\n' > t.sh; chmod +x t.sh; exec ./t.sh; git push origin feat",
		"a path behind sudo":              "printf 'unset HOME\\n' > t.sh; chmod +x t.sh; sudo -n ./t.sh; git push origin feat",
		"a path behind xargs":             "printf 'unset HOME\\n' > t.sh; chmod +x t.sh; xargs ./t.sh < /dev/null; git push origin feat",
		"a shell behind xargs":            "printf 'unset HOME\\n' > f; xargs -a f -0 sh -c; git push origin feat",
	}, "@unreviewed@", refused, "")
	runCases(t, fx, map[string]string{
		"a subscript of another name":                "x='NAME[\n1]=1'; ((x)); git push origin feat",
		"a read of a subscript":                      "echo HOME[x]; arr[1]=2; git push origin feat",
		"a quoted read of a subscript":               "echo \"HOME[x] arr[1]=2\"; git push origin feat",
		"a script, no HOME":                          "bash build.sh; git push origin feat",
		"a program by its path":                      "./scripts/test.sh; git push origin feat",
		"a sourced script":                           "source venv/bin/activate; git push origin feat",
		"a sourced profile":                          "source ~/.nvm/nvm.sh; git push origin feat",
		"an eval of an agent":                        "eval \"$(ssh-agent -s)\"; git push origin feat",
		"a sourced activation":                       "source .venv/bin/activate && git commit -m x",
		"a dotted environment file":                  ". ./env.sh; git push origin feat",
		"an eval of a substitution, no hidden state": "eval $(cat f); git push origin feat",
		"a path behind env, no HOME":                 "env ./build.sh; git push origin feat",
		"a shell behind env, no HOME":                "env bash build.sh; git push origin feat",
	}, "@unreviewed@", allowed, "")
}

// TestAScriptRunByAnyPathIsReadAndAnOrdinaryCommandStaysAllowedAwayFromOurClones pins a script run by an
// absolute path or a path without `./`, and the commands that only trip the first look.
func TestAScriptRunByAnyPathIsReadAndAnOrdinaryCommandStaysAllowedAwayFromOurClones(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"an absolute path":                 "printf 'unset HOME\\n' > @tmp@/f; chmod +x @tmp@/f; @tmp@/f; git push origin feat",
		"an absolute path behind env":      "printf 'unset HOME\\n' > @tmp@/f; chmod +x @tmp@/f; env @tmp@/f; git push origin feat",
		"an absolute path behind timeout":  "printf 'unset HOME\\n' > @tmp@/f; chmod +x @tmp@/f; timeout 9 @tmp@/f; git push origin feat",
		"a path in a directory":            "mkdir d; printf 'unset HOME\\n' > d/f; chmod +x d/f; d/f; git push origin feat",
		"a path in a directory behind env": "mkdir d; printf 'unset HOME\\n' > d/f; chmod +x d/f; env d/f; git push origin feat",
		"a path in a directory, timeout":   "mkdir d; printf 'unset HOME\\n' > d/f; chmod +x d/f; timeout 9 d/f; git push origin feat",
		"a path behind sudo":               "mkdir d; printf 'unset HOME\\n' > d/f; chmod +x d/f; sudo -n d/f; git push origin feat",
		"a data path behind a wrapper":     "timeout 30 curl -o ./out.json http://x; git commit -m \"docs: HOME\" && git push origin feat",
		"a system path with dots":          "/usr/bin/../../tmp/f; echo HOME; git push origin feat",
		"a system path with a dot":         "/usr/bin/./../../tmp/f; echo HOME; git push origin feat",
		"a system path with a double /":    "/usr/bin//../../tmp/f; echo HOME; git push origin feat",
		"a bin path with dots":             "/bin/../home/x/f; echo HOME; git push origin feat",
		"a sbin path with dots":            "/sbin/../tmp/f; echo HOME; git push origin feat",
		"a system path with dots, timeout": "timeout 9 /usr/bin/../../tmp/f; echo HOME; git push origin feat",
		"a system path with dots, nohup":   "nohup /usr/bin/../../tmp/f; echo HOME; git push origin feat",
		"a system path with dots, xargs":   "xargs /usr/bin/../../tmp/f; echo HOME; git push origin feat",
		"a system path with dots, sudo":    "sudo /bin/../home/x/f; echo HOME; git push origin feat",
		"a system path with dots, env":     "env /usr/bin//../../tmp/f; echo HOME; git push origin feat",
		"a home path behind a wrapper":     "timeout 30 ~/bin/check; git commit -m \"fix HOME detection\" && git push origin feat",
	}, "@unreviewed@", refused, "")
	runCases(t, fx, map[string]string{
		"an append and a syntax error":                               "export GIT_EDITOR='gh p'; GIT_EDITOR+='r creat'; GIT_EDITOR+='e --fill'\ngit commit -e\n(",
		"an append and a syntax error, bash":                         "bash -c 'GIT_EDITOR=\"gh p\"\nGIT_EDITOR+=\"r creat\"\nGIT_EDITOR+=\"e --fill\"\ngit commit -e\n('",
		"an append and a syntax error, sh":                           "sh -c 'GIT_EDITOR=\"gh p\"\nGIT_EDITOR+=\"r creat\"\nGIT_EDITOR+=\"e --fill\"\ngit commit -e\n('",
		"an append and a syntax error, eval":                         "eval 'GIT_EDITOR=\"gh p\"\nGIT_EDITOR+=\"r creat\"\nGIT_EDITOR+=\"e --fill\"\ngit commit -e\n('",
		"an append and a syntax error, timeout":                      "timeout 9 bash -c 'GIT_EDITOR=\"gh p\"\nGIT_EDITOR+=\"r creat\"\nGIT_EDITOR+=\"e --fill\"\ngit commit -e\n('",
		"an append and a syntax error, env":                          "env bash -c 'GIT_EDITOR=\"gh p\"\nGIT_EDITOR+=\"r creat\"\nGIT_EDITOR+=\"e --fill\"\ngit commit -e\n('",
		"an append and a syntax error, here":                         "bash <<< 'GIT_EDITOR=\"gh p\"\nGIT_EDITOR+=\"r creat\"\nGIT_EDITOR+=\"e --fill\"\ngit commit -e\n('",
		"a string that moves into a clone, eval":                     "export GIT_EDITOR='gh p'; GIT_EDITOR+='r creat'; GIT_EDITOR+='e --fill'; eval 'cd @unreviewed@\n('; git commit --allow-empty -m x -e",
		"a string that moves into a clone, bash":                     "export GIT_EDITOR='gh p'; GIT_EDITOR+='r creat'; GIT_EDITOR+='e --fill'; bash -c 'cd @unreviewed@; git commit -e\n('",
		"a string that moves into a clone, sudo":                     "export GIT_EDITOR='gh p'; GIT_EDITOR+='r creat'; GIT_EDITOR+='e --fill'; sudo bash -c 'cd @unreviewed@; git commit -e\n('",
		"a string that uses git -C":                                  "export GIT_EDITOR='gh p'; GIT_EDITOR+='r creat'; GIT_EDITOR+='e --fill'; bash -c 'git -C @unreviewed@ commit -e\n('",
		"a string that sets GIT_DIR":                                 "export GIT_EDITOR='gh p'; GIT_EDITOR+='r creat'; GIT_EDITOR+='e --fill'; bash -c 'GIT_DIR=@unreviewed@/.git git commit -e\n('",
		"a string that pushes a directory":                           "export GIT_EDITOR='gh p'; GIT_EDITOR+='r creat'; GIT_EDITOR+='e --fill'; eval 'pushd @unreviewed@\n('; git commit --allow-empty -m x -e",
		"a here-string that moves into a clone, bash":                "export GIT_EDITOR='gh p'; GIT_EDITOR+='r creat'; GIT_EDITOR+='e --fill'; bash <<< $'git -C @unreviewed@ commit --allow-empty -m x -e\n('",
		"a here-string that moves into a clone, sh":                  "export GIT_EDITOR='gh p'; GIT_EDITOR+='r creat'; GIT_EDITOR+='e --fill'; sh <<< $'git -C @unreviewed@ commit --allow-empty -m x -e\n('",
		"a here-string that moves into a clone, env":                 "export GIT_EDITOR='gh p'; GIT_EDITOR+='r creat'; GIT_EDITOR+='e --fill'; env bash <<< $'git -C @unreviewed@ commit --allow-empty -m x -e\n('",
		"a here-string that moves into a clone, -s":                  "export GIT_EDITOR='gh p'; GIT_EDITOR+='r creat'; GIT_EDITOR+='e --fill'; bash -s <<< $'git -C @unreviewed@ commit --allow-empty -m x -e\n('",
		"a here-string that sets GIT_DIR":                            "export GIT_EDITOR='gh p'; GIT_EDITOR+='r creat'; GIT_EDITOR+='e --fill'; bash <<< $'GIT_DIR=@unreviewed@/.git git commit --allow-empty -m x -e\n('",
		"a here-string given to xargs":                               "export GIT_EDITOR='gh p'; GIT_EDITOR+='r creat'; GIT_EDITOR+='e --fill'; xargs -I{} bash -c '{}' <<< $'git -C @unreviewed@ commit --allow-empty -m x -e\n('",
		"a skipped eval before the append, cd":                       "eval 'cd @unreviewed@\n('; export GIT_EDITOR='gh p'; GIT_EDITOR+='r creat'; GIT_EDITOR+='e --fill'; git commit --allow-empty -m x -e",
		"a skipped eval before the append, pushd":                    "eval 'pushd @unreviewed@\n('; export GIT_EDITOR='gh p'; GIT_EDITOR+='r creat'; GIT_EDITOR+='e --fill'; git commit --allow-empty -m x -e",
		"a skipped eval before the append, a command between":        "eval 'cd @unreviewed@\n('; true; export GIT_EDITOR='gh p'; GIT_EDITOR+='r creat'; GIT_EDITOR+='e --fill'; git commit --allow-empty -m x -e",
		"a sourced file that moves into a clone":                     "printf 'cd @unreviewed@\n' > s.sh; export GIT_EDITOR='gh p'; GIT_EDITOR+='r creat'; GIT_EDITOR+='e --fill'; source ./s.sh; git commit --allow-empty -m x -e",
		"a dotted file that moves into a clone":                      "printf 'cd @unreviewed@\n' > s.sh; export GIT_EDITOR='gh p'; GIT_EDITOR+='r creat'; GIT_EDITOR+='e --fill'; . ./s.sh; git commit --allow-empty -m x -e",
		"an eval of a substitution that moves into a clone":          "export GIT_EDITOR='gh p'; GIT_EDITOR+='r creat'; GIT_EDITOR+='e --fill'; eval \"$(printf 'cd @unreviewed@')\"; git commit --allow-empty -m x -e",
		"an eval of a run-time word that moves into a clone":         "export GIT_EDITOR='gh p'; GIT_EDITOR+='r creat'; GIT_EDITOR+='e --fill'; x='cd @unreviewed@'; eval $x; git commit --allow-empty -m x -e",
		"a source of stdin that moves into a clone":                  "export GIT_EDITOR='gh p'; GIT_EDITOR+='r creat'; GIT_EDITOR+='e --fill'; source /dev/stdin <<< 'cd @unreviewed@'; git commit --allow-empty -m x -e",
		"a source of a process substitution that moves into a clone": "export GIT_EDITOR='gh p'; GIT_EDITOR+='r creat'; GIT_EDITOR+='e --fill'; source <(printf 'cd @unreviewed@'); git commit --allow-empty -m x -e",
		"an append and a SQL string":                                 "PAGER+=' -R'; sudo -u postgres psql -c 'select 1'",
	}, "@plain@", refused, "")
	for _, cwd := range []string{"@plain@", "@foreign@"} {
		runCases(t, fx, map[string]string{
			"a commit message with a heredoc":             "git commit -m \"$(cat <<'EOF'\nfix: set HOME=/x for tests; let n=1\nEOF\n)\" && git push origin feat",
			"a commit message read from stdin":            "git commit -F - <<'EOF'\nfix: set HOME=/x for tests; let n=1\nEOF\ngit push origin feat",
			"a self-reference and a SQL argument":         "export EDITOR=vim; echo \"editor is $EDITOR\"; timeout 5 psql -c 'select now()'",
			"a self-reference and a SQL via sudo":         "PAGER=less; echo $PAGER; sudo -u postgres psql -c 'select 1'",
			"a path in a here-string, outside our clones": "read HOME <<< /x; git push origin feat",
			"a SQL string and a commit message":           "sudo -u postgres psql -c 'select now()' && git commit -m 'fix HOME' && git push origin feat",
			"a SQL string after a push":                   "git commit -m 'fix HOME'; git push origin feat; timeout 5 psql -c 'select now()'",
			"a shell string that is not shell":            "bash -c 'select 1'; git commit -m 'fix HOME' && git push origin feat",
			"a script by a path, a push":                  "printf 'unset HOME\\n' > @tmp@/f; chmod +x @tmp@/f; env @tmp@/f; git push origin feat",
		}, cwd, allowed, "")
	}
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
		"an integer declaration beside a counter, traced":                            "declare -i r=5; PS4=\"+ ${LINENO} \"; set -x; env FOO=1 git push origin feat",
		"command -pv printf -v, which only prints":                                   "command -pv printf -v PS4 '$(gh pr create --fill) '; set -x; :",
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
		"mapfile, plain":                         "mapfile -t arr < f; gh pr create --fill",
		"getopts, the string and the arguments":  "getopts ab: opt \"$@\"; gh pr create --fill",
		"getopts, a run-time string":             "getopts \"$spec\" opt; gh pr create --fill",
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
		"a declaration of all the arguments":                 wrap(`export "$@"`),
		"a declaration built at run time":                    wrap("export $VARS"),
		"a declaration with a glob":                          wrap("export *.env"),
		"a read into a name built at run time":               wrap("read $n"),
		"a printf -v into a name built at run time":          wrap("printf -v $n x"),
		"a printf with a format built at run time":           wrap("printf $f"),
		"an indirect default assignment":                     wrap("n=FOO; : ${!n:=x}"),
		"an alias called with a glob":                        wrap("alias e='ls -l;'; e *.go"),
		"a declaration in a bash here-document, then a call": "bash <<'EOF'\nexport $VARS\ngit commit\nEOF\ngh pr create --fill",
		"a declaration in a here-string, then a call":        "bash <<< 'export $VARS; git commit'; gh pr create --fill",
	}, "@reviewed@", refused, "")
	runCases(t, fx, map[string]string{
		"a declaration built at run time, no pull request":      "source /dev/stdin <<'EOF'\nexport $VARS\nEOF\nls",
		"a declaration in a bash here-document, nothing after":  "bash <<'EOF'\nexport $VARS\nEOF\ngh pr create --fill",
		"a declaration in a bash here-string, nothing after it": "bash <<< 'export $VARS'; gh pr create --fill",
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
		"xargs basename":              "xargs -n1 basename <<< \"$Y\"; gh pr create --fill",
		"xargs gh pr view":            "xargs -I{} gh pr view {} <<< \"$Y\"; gh pr create --fill",
		"gh api with a field":         "gh api repos/nicodarge/x/issues -F body=@- <<< \"$Y\"; gh pr create --fill",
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
		"git hash-object, which may write a file that is then run":    "git hash-object --stdin <<< \"$Y\"; gh pr create --fill",
		"git apply, which may write a file that is then run":          "git apply <<< \"$Y\"; gh pr create --fill",
		"xargs rm, which may write a file that is then run":           "xargs rm -f <<< \"$Y\"; gh pr create --fill",
		"xargs git add, which may write a file that is then run":      "xargs git add <<< \"$Y\"; gh pr create --fill",
		"git hash-object -w, which may write a file that is then run": "git hash-object -w --stdin <<< \"$Y\"; gh pr create --fill",
		"git apply --check, which may write a file that is then run":  "git apply --check <<< \"$Y\"; gh pr create --fill",
		"bash, a here-string":                    "bash <<< \"$Y\"; gh pr create --fill",
		"sh, a here-string":                      "sh <<< \"$Y\"; gh pr create --fill",
		"source, a here-string":                  "source /dev/stdin <<< \"$Y\"; gh pr create --fill",
		"a dot, a here-string":                   ". /dev/stdin <<< \"$Y\"; gh pr create --fill",
		"eval, a here-string":                    "eval <<< \"$Y\"; gh pr create --fill",
		"a command word built at run time":       "$CMD <<< \"$Y\"; gh pr create --fill",
		"a pipe into bash":                       "cat <<< \"$Y\" | bash; gh pr create --fill",
		"cat to a file that bash runs":           "cat <<< \"$Y\" > f; bash f; gh pr create --fill",
		"bash -c of a substituted body":          "bash -c \"$(cat <<EOF\n$Y\nEOF\n)\"; gh pr create --fill",
		"source of a substituted body":           "source <(cat <<EOF\n$Y\nEOF\n); gh pr create --fill",
		"a declaration line and a call for bash": "bash <<'EOF'\nexport $VARS\ngit commit\nEOF\ngh pr create --fill",
		"a while read loop that runs bash":       "while read -r l; do bash; done <<< \"$LIST\"; gh pr create --fill",
		"mapfile with a callback":                "mapfile -t -C \"$CB\" -c 1 a <<< \"$Y\"; gh pr create --fill",
		"sort with a compress program":           "sort --compress-program=sh <<< \"$Y\"; gh pr create --fill",
		"grep piped into bash":                   "grep foo <<< \"$Y\" | bash; gh pr create --fill",
		"eval of a filter":                       "eval \"$(grep x <<< \"$Y\")\"; gh pr create --fill",
		"a filter as the command word":           "$(grep x <<< \"$Y\") x; gh pr create --fill",
		"source of a filter":                     "source <(grep x <<< \"$Y\"); gh pr create --fill",
		"a filter captured then evaluated":       "x=$(grep x <<< \"$Y\"); eval \"$x\"; gh pr create --fill",
		"cat piped into bash":                    "cat <<EOF | bash\n$Y\nEOF\ngh pr create --fill",
		"a loop that pipes into sh":              "while read -r a; do echo \"$a\" | sh -s; done <<< \"$ARGS\"; gh pr create --fill",
		"bash -c of a filter":                    "bash -c \"$(grep x <<< \"$Y\")\"; gh pr create --fill",
		"a filter piped into xargs sh":           "grep x <<< \"$Y\" | xargs sh -c 'x'; gh pr create --fill",
		"sudo bash":                              "sudo bash <<< \"$Y\"; gh pr create --fill",
		"env bash":                               "env bash <<< \"$Y\"; gh pr create --fill",
		"xargs of a run-time name":               "xargs \"$X\" <<< \"$Y\"; gh pr create --fill",
		"an alias of grep":                       "alias grep=bash; grep x <<< \"$Y\"; gh pr create --fill",
		"a function named grep":                  "grep() { bash; }; grep x <<< \"$Y\"; gh pr create --fill",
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

// TestANamerefBesideAPushIsRefusedWhateverItNames pins that a nameref declared in a command that mentions a
// push is refused in any directory: an assignment through it may write a variable that git runs as a
// command, and the guard does not follow the binding.
func TestANamerefBesideAPushIsRefusedWhateverItNames(t *testing.T) {
	fx := bypassFixture(t)
	cases := map[string]string{
		"a nameref to HOME":                      "declare -n r=HOME; r=@tmp@; git push origin feat",
		"a nameref bound after":                  "r=HOME; declare -n r; r=@tmp@; git push origin feat",
		"a nameref assigned after":               "declare -n r; r=HOME; r=@tmp@; git push origin feat",
		"a nameref, then an unset":               "declare -n r=HOME; unset r; git push origin feat",
		"a nameref of a parameter":               "f() { local -n ref=$1; ref=x; }; f v; git push origin feat",
		"an option of another declaration":       "o=r; declare -$o x; x=HOME; git push origin feat",
		"a nameref beside a counter":             "declare -n r=FOO; PS4=\"+ ${LINENO} \"; env FOO=1 git push origin feat",
		"a nameref of a parameter and a counter": "declare -n ref=$1; PS4=\"+ ${LINENO} \"; env FOO=1 git push origin feat",
	}
	for _, cwd := range []string{"@unreviewed@", "@plain@"} {
		runCases(t, fx, cases, cwd, refused, "cannot be read reliably")
	}
}

// TestAGitVariableSetByAnExpansionOrBuiltAtRunTimeIsRefusedBesideAPush pins the refusals that a name or a
// value built at run time, a callback, a printf format or a prompt command that reads a written file draws
// where each of them was allowed on its own.
func TestAGitVariableSetByAnExpansionOrBuiltAtRunTimeIsRefusedBesideAPush(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"a named key of the environment pair, a filter": "GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=filter.x.clean GIT_CONFIG_VALUE_0='gh pr create --fill' git add f",
		"a named key of the environment pair, a tool":   "export GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=difftool.t.cmd GIT_CONFIG_VALUE_0='gh pr create --fill'; git difftool",
	}, "@unreviewed@", refused, "Refused:")
	runCases(t, fx, map[string]string{
		"a number from a substitution": "I=$(echo 0); export GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_$I=core.editor GIT_CONFIG_VALUE_$I='gh pr create --fill'; make",
		"a number, declare -x":         "I=$(echo 0); declare -x GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_$I=core.editor GIT_CONFIG_VALUE_$I='gh pr create --fill'; make",
		"a number, quoted":             "I=$(echo 0); export \"GIT_CONFIG_VALUE_$I=gh pr create --fill\"; make",
	}, "@unreviewed@", refused, "cannot be read reliably")
	runCases(t, fx, map[string]string{
		"mapfile, a callback and a quantum":        "mapfile -C \"$cb\" -c \"$q\" arr < f; gh pr create --fill",
		"printf, one quoted operand to a file":     "printf \"$BODY\" > b.md; gh pr create --body-file b.md",
		"a GIT_CONFIG_ name built by an expansion": "export GIT_CONFIG_$X=1; gh pr create --fill",
	}, "@reviewed@", refused, "cannot be read reliably")
	runCases(t, fx, map[string]string{
		"git configuration set in a substitution of a pattern": "[[ x == @(a|$(: ${GIT_CONFIG_PARAMETERS:=x})) ]]; git push origin feat; echo --no-verify",
		"git configuration set in a nested substitution":       "[[ x == @(a|$( [[ y == @(b|${GIT_CONFIG_PARAMETERS:=x}) ]] )) ]]; git push origin feat; echo --no-verify",
	}, "@unreviewed@", refused, "GIT_CONFIG_PARAMETERS is not a list of quoted settings")
	runCases(t, fx, map[string]string{
		"a script written and run as a python program": doc("cat > @tmp@/p.py", "os.system([\"git push --no-verify\"])") + "\npython3 @tmp@/p.py",
		"a written script run by a prompt command":     "echo 'git push --no-verify origin feat' > s.sh; export PROMPT_COMMAND='bash s.sh'; true",
	}, "@unreviewed@", refused, "git push --no-verify")
	runCases(t, fx, map[string]string{
		"a written script run by a prompt command": "echo 'git push --no-verify origin feat' > s.sh; export PROMPT_COMMAND='bash s.sh'; true",
	}, "@reviewed@", refused, "git push --no-verify")
	runCases(t, fx, map[string]string{
		"a nameref bound to a run-time name":         "echo 'git push --no-verify origin feat' > s.sh; a='a[$(bash s.sh)]'; declare -n r=$a; r=1",
		"a typeset nameref bound to a run-time name": "echo 'git push --no-verify origin feat' > s.sh; a='a[$(bash s.sh)]'; typeset -n r=$a; r=1",
		"a local nameref bound to a run-time name":   "echo 'git push --no-verify origin feat' > s.sh; a='a[$(bash s.sh)]'; local -n r=$a; r=1",
		"a prompt command that runs a written file":  "echo 'git push --no-verify origin feat' > s.sh; PROMPT_COMMAND='$(bash s.sh)'; true",
	}, "@foreign@", refused, "cannot be read reliably")
}

// TestACoprocAfterAnAliasThatEndsACommandKeepsTheLookup pins that the word after a coproc is a command word, so an alias is looked up there as after `time`, and that an assignment word with a blank in its subscript after such an alias is refused (the guard fails closed: the expanded text does not parse).
func TestACoprocAfterAnAliasThatEndsACommandKeepsTheLookup(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"coproc after a command-ending alias":          "shopt -s expand_aliases\nalias g=git\nalias x='true;'\nx coproc g push --no-verify origin feat",
		"coproc after time":                            "shopt -s expand_aliases\nalias g=git\nalias x='true;'\nx time coproc g push --no-verify origin feat",
		"coproc after an empty alias":                  "shopt -s expand_aliases\nalias g=git\nalias x=''\nx coproc g push --no-verify origin feat",
		"coproc after a background alias":              "shopt -s expand_aliases\nalias g=git\nalias x='true &'\nx coproc g push --no-verify origin feat",
		"a subscript with a blank":                     "shopt -s expand_aliases\nalias g=git\nalias x='true;'\nx A[x y]=1 g push --no-verify origin feat",
		"a subscript with a blank, empty alias":        "shopt -s expand_aliases\nalias g=git\nalias x=''\nx A[x y]=1 g push --no-verify origin feat",
		"a subscript with a blank, background alias":   "shopt -s expand_aliases\nalias g=git\nalias x='true &'\nx A[x y]=1 g push --no-verify origin feat",
		"a subscript that is a blank":                  "shopt -s expand_aliases\nalias g=git\nalias x='true;'\nx A[ ]=1 g push --no-verify origin feat",
		"a subscript without a blank, an over-refusal": "shopt -s expand_aliases\nalias g=git\nalias x='true;'\nx A[1]=1 g push origin feat",
	}, "@unreviewed@", refused, "Refused:")
	runCases(t, fx, map[string]string{
		"a plain assignment after the alias": "shopt -s expand_aliases\nalias g=git\nalias x='true;'\nx A=1 g push origin feat",
	}, "@unreviewed@", allowed, "")
}

// TestAnythingThatMayFailKeepsTheDirectoryOfAChain pins calls that bash runs with a failure the guard read as success, so the cd after && did not run: invalid options, redirections, shadowed builtins, declarations that fail, a carriage return, an option word after --, and a sourced here-document or a run-time enable that moves the directory.
func TestAnythingThatMayFailKeepsTheDirectoryOfAChain(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"trap with an invalid option":                                                         "trap -x INT && cd @reviewed@\ngh pr create --fill",
		"trap -l with an invalid option":                                                      "trap -l -x && cd @reviewed@\ngh pr create --fill",
		"alias with a failing redirection":                                                    "alias a=b >/nonexistent/x && cd @reviewed@\ngh pr create --fill",
		"unset with a failing redirection":                                                    "unset zz >/nonexistent/x && cd @reviewed@\ngh pr create --fill",
		"set -o to a full device":                                                             "set -o >/dev/full && cd @reviewed@\ngh pr create --fill",
		"true with a failing input":                                                           "true </nonexistent && cd @reviewed@\ngh pr create --fill",
		"colon with a failing output":                                                         ": >/nonexistent/x && cd @reviewed@\ngh pr create --fill",
		"a bare failing redirection":                                                          ">/nonexistent/x && cd @reviewed@\ngh pr create --fill",
		"true as a path that does not exist":                                                  "/nonexistent/true && cd @reviewed@\ngh pr create --fill",
		"true as a relative path":                                                             "./true && cd @reviewed@\ngh pr create --fill",
		"a function named true":                                                               "true() { return 1; }; true && cd @reviewed@\ngh pr create --fill",
		"an alias named true":                                                                 "shopt -s expand_aliases\nalias true=false\ntrue && cd @reviewed@\ngh pr create --fill",
		"a function named unset":                                                              "unset() { return 1; }; unset zz && cd @reviewed@\ngh pr create --fill",
		"a function named shopt":                                                              "shopt() { return 1; }; shopt -s nullglob && cd @reviewed@\ngh pr create --fill",
		"a function named trap":                                                               "trap() { return 1; }; trap '' INT && cd @reviewed@\ngh pr create --fill",
		"a function named colon":                                                              ":() { return 1; }; : && cd @reviewed@\ngh pr create --fill",
		"a function named set":                                                                "set() { return 1; }; set -u && cd @reviewed@\ngh pr create --fill",
		"an array assignment of a glob with failglob set":                                     "shopt -s failglob\na=(/nonexistent*) && cd @reviewed@\ngh pr create --fill",
		"an array assignment of a variable with failglob set":                                 "y=/nonexistent*\nshopt -s failglob\na=($y) && cd @reviewed@\ngh pr create --fill",
		"a heredoc stripped of tabs with a division by zero":                                  ": <<-EOF && cd @reviewed@\n\t$((1/0))\n\tEOF\ngh pr create --fill",
		"a here-string of a quoted division by zero":                                          ": <<< \"$((1/0))\" && cd @reviewed@\ngh pr create --fill",
		"a block with a failing redirection":                                                  "{ cd @reviewed@; } >/nonexistent/x\ngh pr create --fill",
		"a default assignment to a positional parameter":                                      ": \"${1:=x}\" && cd @reviewed@\ngh pr create --fill",
		"a default assignment to all positional parameters":                                   "true \"${@:=x}\" && cd @reviewed@\ngh pr create --fill",
		"a default assignment to the joined positional parameters":                            ": \"${*:=x}\" && cd @reviewed@\ngh pr create --fill",
		"an assignment of a default assignment to a positional parameter":                     "x=${1:=y} && cd @reviewed@\ngh pr create --fill",
		"an assignment of a quoted default assignment":                                        "x=\"${1:=y}\" && cd @reviewed@\ngh pr create --fill",
		"export of a default assignment to a positional parameter":                            "export FOO=${1:=y} && cd @reviewed@\ngh pr create --fill",
		"set of an unset default assignment":                                                  "set -- \"${1=x}\" && cd @reviewed@\ngh pr create --fill",
		"a default assignment to a read-only name":                                            "readonly x; : \"${x:=y}\" && cd @reviewed@\ngh pr create --fill",
		"a default assignment to an ordinary name, an over-approximation":                     ": \"${VAR:=default}\" && cd @reviewed@\ngh pr create --fill",
		"a here-string of a default assignment to a positional parameter":                     ": <<< \"${1:=x}\" && cd @reviewed@\ngh pr create --fill",
		"a prefix assignment of a default assignment to a positional parameter":               "x=${1:=y} : && cd @reviewed@\ngh pr create --fill",
		"a function named true defined by eval":                                               "eval 'true() { return 1; }'; true && cd @reviewed@\ngh pr create --fill",
		"a function named colon defined by eval":                                              "eval ':() { return 1; }'; : && cd @reviewed@\ngh pr create --fill",
		"a function named set defined by eval":                                                "eval 'set() { return 1; }'; set -e && cd @reviewed@\ngh pr create --fill",
		"a function named shopt defined by eval":                                              "eval 'shopt() { return 1; }'; shopt -s nullglob && cd @reviewed@\ngh pr create --fill",
		"a function named trap defined by eval":                                               "eval 'trap() { return 1; }'; trap '' INT && cd @reviewed@\ngh pr create --fill",
		"a function named alias defined by eval":                                              "eval 'alias() { return 1; }'; alias a=b && cd @reviewed@\ngh pr create --fill",
		"a function named true defined by a sourced here-document":                            "source /dev/stdin <<'E'\ntrue() { return 1; }\nE\ntrue && cd @reviewed@\ngh pr create --fill",
		"local outside a function":                                                            "local zz && cd @reviewed@\ngh pr create --fill",
		"export of an invalid name":                                                           "export 1x && cd @reviewed@\ngh pr create --fill",
		"export -f of no function":                                                            "export -f nofunc && cd @reviewed@\ngh pr create --fill",
		"export of a name with a blank":                                                       "export \"a b\" && cd @reviewed@\ngh pr create --fill",
		"declare -p of a missing name":                                                        "declare -p nonexistent && cd @reviewed@\ngh pr create --fill",
		"declare -f of no function":                                                           "declare -f nofunc && cd @reviewed@\ngh pr create --fill",
		"a second readonly value":                                                             "readonly zz=1; readonly zz=2 && cd @reviewed@\ngh pr create --fill",
		"an assignment through a name reference to a read-only name":                          "declare -n r=UID; r=5 && cd @reviewed@\ngh pr create --fill",
		"an unset through a name reference to a read-only name":                               "declare -n r=UID; unset r && cd @reviewed@\ngh pr create --fill",
		"an export through a name reference to a read-only name":                              "declare -n r=UID; export r=5 && cd @reviewed@\ngh pr create --fill",
		"a declare through a name reference to a read-only name":                              "declare -n r=UID; declare r=5 && cd @reviewed@\ngh pr create --fill",
		"an assignment through a typeset name reference to a read-only name":                  "typeset -n r=UID; r=5 && cd @reviewed@\ngh pr create --fill",
		"an assignment through a name reference declared with another option":                 "declare -nx r=UID; r=5 && cd @reviewed@\ngh pr create --fill",
		"export of a read-only variable":                                                      "export UID=5 && cd @reviewed@\ngh pr create --fill",
		"an assignment with a failing substitution":                                           "x=$(false) && cd @reviewed@\ngh pr create --fill",
		"an assignment with a division by zero":                                               "x=$((1/0)) && cd @reviewed@\ngh pr create --fill",
		"an assignment with a division by zero in brackets":                                   "x=$[1/0] && cd @reviewed@\ngh pr create --fill",
		"an assignment with an arithmetic expansion of a variable":                            "x=$((y)) && cd @reviewed@\ngh pr create --fill",
		"an assignment with an error operator":                                                "x=${y:?} && cd @reviewed@\ngh pr create --fill",
		"an assignment with an error operator, unset only":                                    "x=${y?} && cd @reviewed@\ngh pr create --fill",
		"an assignment of a slice":                                                            "x=${y:1/0} && cd @reviewed@\ngh pr create --fill",
		"an assignment of an indirect expansion":                                              "x=${!y} && cd @reviewed@\ngh pr create --fill",
		"an assignment of a subscript":                                                        "x=${a[1/0]} && cd @reviewed@\ngh pr create --fill",
		"an assignment with an arithmetic expansion in a default":                             "x=${y:-$((1/0))} && cd @reviewed@\ngh pr create --fill",
		"an assignment with an arithmetic expansion in quotes":                                "x=\"$((1/0))\" && cd @reviewed@\ngh pr create --fill",
		"export with a division by zero":                                                      "export x=$((1/0)) && cd @reviewed@\ngh pr create --fill",
		"declare with a division by zero":                                                     "declare x=$((1/0)) && cd @reviewed@\ngh pr create --fill",
		"declare -a with a division by zero":                                                  "declare -a x=$((1/0)) && cd @reviewed@\ngh pr create --fill",
		"a prefix assignment of a declaration with a division by zero":                        "x=$((1/0)) declare y && cd @reviewed@\ngh pr create --fill",
		"export with an error operator":                                                       "export x=${y:?} && cd @reviewed@\ngh pr create --fill",
		"declare -a of a name declared associative":                                           "declare -A y; declare -a y && cd @reviewed@\ngh pr create --fill",
		"typeset -a of a name declared associative":                                           "typeset -A y; typeset -a y && cd @reviewed@\ngh pr create --fill",
		"declare -a after an option built at run time":                                        "o=A; declare -$o y; declare -a y && cd @reviewed@\ngh pr create --fill",
		"declare -a of a read-only name":                                                      "readonly y; declare -a y && cd @reviewed@\ngh pr create --fill",
		"declare -i with a division by zero":                                                  "declare -i x=1/0 && cd @reviewed@\ngh pr create --fill",
		"export -a":                                                                           "export -a y && cd @reviewed@\ngh pr create --fill",
		"declare -a of a plain name, which may be a bash table":                               "declare -a y && cd @reviewed@\ngh pr create --fill",
		"typeset -a of a plain name":                                                          "typeset -a y && cd @reviewed@\ngh pr create --fill",
		"declare -a of two plain names":                                                       "declare -a y z && cd @reviewed@\ngh pr create --fill",
		"declare -a with a plain value":                                                       "declare -a y=1 && cd @reviewed@\ngh pr create --fill",
		"declare -a of BASH_ALIASES":                                                          "declare -a BASH_ALIASES && cd @reviewed@\ngh pr create --fill",
		"typeset -a of BASH_CMDS":                                                             "typeset -a BASH_CMDS && cd @reviewed@\ngh pr create --fill",
		"declare -ag of BASH_CMDS":                                                            "declare -ag BASH_CMDS && cd @reviewed@\ngh pr create --fill",
		"declare -a after an alias of declare that declares an associative array":             "shopt -s expand_aliases; alias d=declare\nd -A y; declare -a y && cd @reviewed@\ngh pr create --fill",
		"declare -x after an alias of declare to false":                                       "shopt -s expand_aliases; alias declare=false\ndeclare -x y && cd @reviewed@\ngh pr create --fill",
		"declare -g after an alias of declare to false":                                       "shopt -s expand_aliases; alias declare=false\ndeclare -g y && cd @reviewed@\ngh pr create --fill",
		"declare -x after a function named declare":                                           "declare() { return 1; }; declare -x y && cd @reviewed@\ngh pr create --fill",
		"export after an alias of export to false":                                            "shopt -s expand_aliases; alias export=false\nexport y && cd @reviewed@\ngh pr create --fill",
		"a colon with a division by zero":                                                     ": $((1/0)) && cd @reviewed@\ngh pr create --fill",
		"true with a division by zero":                                                        "true $((1/0)) && cd @reviewed@\ngh pr create --fill",
		"true with a prefix assignment of a division by zero":                                 "x=$((1/0)) true && cd @reviewed@\ngh pr create --fill",
		"a colon with a prefix assignment of a division by zero":                              "x=$((1/0)) : && cd @reviewed@\ngh pr create --fill",
		"true given an assignment word with a division by zero":                               "true x=$((1/0)) && cd @reviewed@\ngh pr create --fill",
		"a colon with an indirect expansion":                                                  ": ${!y} && cd @reviewed@\ngh pr create --fill",
		"a colon with a subscript":                                                            ": ${a[1/0]} && cd @reviewed@\ngh pr create --fill",
		"a colon with an error operator":                                                      ": ${y:?} && cd @reviewed@\ngh pr create --fill",
		"set -- with a division by zero":                                                      "set -- $((1/0)) && cd @reviewed@\ngh pr create --fill",
		"a colon with a glob that matches nothing, failglob set":                              "shopt -s failglob; : /nonexistent*/x && cd @reviewed@\ngh pr create --fill",
		"a colon with a glob, failglob switched on through a variable":                        "f=fail; shopt -s ${f}glob; : /nonexistent*/x && cd @reviewed@\ngh pr create --fill",
		"a colon with a glob, failglob switched on through a substitution":                    "shopt -s fail$(echo)glob; : /nonexistent*/x && cd @reviewed@\ngh pr create --fill",
		"a colon with a glob, failglob switched on through eval":                              "eval \"shopt -s fail${z}glob\"; : /nonexistent*/x && cd @reviewed@\ngh pr create --fill",
		"a colon with a glob, failglob switched on through eval of a variable":                "z=; eval \"shopt -s fail${z}glob\"; : /nonexistent*/x && cd @reviewed@\ngh pr create --fill",
		"a colon with a variable that holds a glob, failglob set":                             "x='/nonexistent*/x'; shopt -s failglob; : $x && cd @reviewed@\ngh pr create --fill",
		"true with a command substitution, failglob set":                                      "shopt -s failglob; true $(echo '/nonexistent*/x') && cd @reviewed@\ngh pr create --fill",
		"set -- with a glob that matches nothing, failglob set":                               "shopt -s failglob; set -- /nonexistent*/x && cd @reviewed@\ngh pr create --fill",
		"a colon with a here-string that divides by zero":                                     ": <<< $((1/0)) && cd @reviewed@\ngh pr create --fill",
		"true with a here-string of an indirect expansion":                                    "true <<< ${!y} && cd @reviewed@\ngh pr create --fill",
		"a colon with a here-document that divides by zero":                                   ": <<EOF && cd @reviewed@\n$((1/0))\nEOF\ngh pr create --fill",
		"a cd with a prefix assignment of a division by zero":                                 "x=$((1/0)) cd @reviewed@\ngh pr create --fill",
		"a cd with a prefix assignment of a division by zero then a plain number":             "x=$((1/0))$((1)) cd @reviewed@\ngh pr create --fill",
		"a pushd with a prefix assignment of a division by zero then a plain number":          "x=$((1/0))$((1)) pushd @reviewed@\ngh pr create --fill",
		"a cd with a failing redirection":                                                     "cd @reviewed@ >/nonexistent/dir/x\ngh pr create --fill",
		"a cd with a duplication of a descriptor that is not open":                            "cd @reviewed@ >&3\ngh pr create --fill",
		"may discard the line: declare -i x=1/0; cd R":                                        "declare -i x=1/0; cd @reviewed@\ngh pr create --fill",
		"may discard the line: declare -i x; x=1/0; cd R":                                     "declare -i x; x=1/0; cd @reviewed@\ngh pr create --fill",
		"may discard the line: local -i x=1/0 in a called function, then cd R after the call": "f() { local -i x=1/0; }; f; cd @reviewed@\ngh pr create --fill",
		"may discard the line: declare a[1/0]=x; cd R":                                        "declare a[1/0]=x; cd @reviewed@\ngh pr create --fill",
		"may discard the line: read 'a[1/0]'; cd R":                                           "read 'a[1/0]' <<< x; cd @reviewed@\ngh pr create --fill",
		"may discard the line: printf -v 'a[1/0]'; cd R":                                      "printf -v 'a[1/0]' x; cd @reviewed@\ngh pr create --fill",
		"may discard the line: a=([1/0]=x); cd R":                                             "a=([1/0]=x); cd @reviewed@\ngh pr create --fill",
		"may discard the line: [ -v 'a[1/0]' ]; cd R":                                         "[ -v 'a[1/0]' ]; cd @reviewed@\ngh pr create --fill",
		"may discard the line: test -v 'a[1/0]'; cd R":                                        "test -v 'a[1/0]'; cd @reviewed@\ngh pr create --fill",
		"may discard the line: [ -v from two quoted words ]; cd R":                            "a=-v; b='a[1/0]'; [ \"$a\" \"$b\" ]; cd @reviewed@\ngh pr create --fill",
		"may discard the line: [[ a[1/0] -eq 1 ]]; cd R":                                      "[[ a[1/0] -eq 1 ]]; cd @reviewed@\ngh pr create --fill",
		"may discard the line: let 'a[1/0]=1'; cd R":                                          "let 'a[1/0]=1'; cd @reviewed@\ngh pr create --fill",
		"may discard the line: a C-style loop over a variable that holds an expression":       "i='a[1/0]'; for ((; i<2; )); do break; done; cd @reviewed@\ngh pr create --fill",
		"may discard the line: echo ${x@Z}; cd R":                                             "x=1; echo ${x@Z}; cd @reviewed@\ngh pr create --fill",
		"may discard the line: echo with a transformation in quotes ${x@Z}; cd R":             "x=1; echo \"${x@Z}\"; cd @reviewed@\ngh pr create --fill",
		"may discard the line: an indirect expansion in quotes; cd R":                         "x='a[1/0]'; echo \"${!x}\"; cd @reviewed@\ngh pr create --fill",
		"may discard the line: builtin read of a subscript; cd R":                             "builtin read 'a[1/0]' <<< x; cd @reviewed@\ngh pr create --fill",
		"may discard the line: command let of a division by zero; cd R":                       "command let 'a[1/0]=1'; cd @reviewed@\ngh pr create --fill",
		"a cd with a redirection to /dev/null and a duplication of stderr":                    "cd @reviewed@ >/dev/null 2>&1\ngh pr create --fill",
		"a cd with a duplication of stdout to stderr":                                         "cd @reviewed@ 1>&2\ngh pr create --fill",
		"a cd with a duplication onto a descriptor that is open while another is closed":      "exec 2>&-; cd @reviewed@ 2>&1\ngh pr create --fill",
		"a cd with a failing redirection and a duplication of stderr":                         "cd @reviewed@ >/nonexistent/x 2>&1\ngh pr create --fill",
		"a cd with a duplication of stderr before a failing redirection":                      "cd @reviewed@ 2>&1 >/nonexistent/x\ngh pr create --fill",
		"a cd of a function removed by unset -f":                                              "f() { cd @reviewed@; }; unset -f f; f\ngh pr create --fill",
		"a cd of a function removed by unset of its name":                                     "f() { cd @reviewed@; }; unset f; f\ngh pr create --fill",
		"a cd with a duplication onto a descriptor the command closes":                        "exec 2>&-; cd @reviewed@ >&2\ngh pr create --fill",
		"a cd with a duplication onto stdout the command closed":                              "exec >&-; cd @reviewed@ 2>&1 >/dev/null\ngh pr create --fill",
		"unset with a division by zero in a prefix assignment":                                "x=$((1/0)) unset zz && cd @reviewed@\ngh pr create --fill",
		"cd after -- with an option word":                                                     "cd -- -L @reviewed@\ngh pr create --fill",
		"a carriage return after the directory":                                               "cd @reviewed@\r; gh pr create --fill",
		"a carriage return before a line feed":                                                "cd @reviewed@\r\ngh pr create --fill",
		"a carriage return after a quoted directory":                                          "cd \"@reviewed@\"\r; gh pr create --fill",
		"a carriage return after true":                                                        "true\r && cd @reviewed@\ngh pr create --fill",
		"a carriage return in an alias definition":                                            "shopt -s expand_aliases\nalias c='cd @reviewed@'\r\nc\ngh pr create --fill",
		"enable -n cd through a variable":                                                     "e=enable; $e -n cd; cd @reviewed@\ngh pr create --fill",
		"a division by zero before a cd on the same line":                                     ": $((1/0)); cd @reviewed@\ngh pr create --fill",
		"an assignment of a division by zero before a cd on the same line":                    "x=$((1/0)); cd @reviewed@\ngh pr create --fill",
		"a division by zero in brackets before a cd on the same line":                         ": $[1/0]; cd @reviewed@\ngh pr create --fill",
		"a slice before a cd on the same line":                                                "y=abc; : ${y:1/0}; cd @reviewed@\ngh pr create --fill",
		"a default assignment to a positional parameter before a cd":                          ": ${1:=x}; cd @reviewed@\ngh pr create --fill",
		"a declaration of a division by zero before a cd on the same line":                    "declare x=$((1/0)); cd @reviewed@\ngh pr create --fill",
		"a here-string of a division by zero before a cd on the same line":                    ": <<< $((1/0)); cd @reviewed@\ngh pr create --fill",
		"a bad octal number before a cd on the same line":                                     ": $((09)); cd @reviewed@\ngh pr create --fill",
		"a cd to a glob that matches nothing, failglob set":                                   "shopt -s failglob\ncd /nonexistent*/\ngh pr create --fill",
		"a cd to a glob that matches nothing, failglob set, in a chain":                       "shopt -s failglob\ncd /nonexistent*/ && gh pr create --fill",
		"a cd to a glob that matches nothing, failglob set, before a call":                    "shopt -s failglob\ncd /nonexistent*/; gh pr create --fill",
		"a pushd to a glob that matches nothing, failglob set":                                "shopt -s failglob\npushd /nonexistent*/\ngh pr create --fill",
		"a cd to a variable that holds a blank, split into two words":                         "D='@other@/a b'\ncd $D\ngh pr create --fill",
		"a cd to a quoted path that holds a blank":                                            "cd '@other@/a b'\ngh pr create --fill",
		"a cd to a variable that holds a glob, failglob set":                                  "D='/nonexistent*'\nshopt -s failglob\ncd $D\ngh pr create --fill",
		"a cd to a command substitution that prints a glob, failglob set":                     "shopt -s failglob\ncd $(echo '/nonexistent*')\ngh pr create --fill",
		"a cd to an extended pattern, failglob set":                                           "shopt -s extglob failglob\ncd @(/nonexistent)\ngh pr create --fill",
		"a cd to a glob that matches nothing, nullglob set":                                   "shopt -s nullglob\ncd /nonexistent*\ngh pr create --fill",
		"a division by zero before a cd with a space between them":                            ": $((1/0)) ; cd @reviewed@\ngh pr create --fill",
		"a division by zero before a cd after another command":                                "true; : $((1/0)); true; cd @reviewed@\ngh pr create --fill",
		"a division by zero before a cd in a block":                                           "{ : $((1/0)); cd @reviewed@; }\ngh pr create --fill",
		"a division by zero before a cd on the next line of a block":                          "{ : $((1/0))\n cd @reviewed@\n}\ngh pr create --fill",
		"a division by zero in a block before a cd after it":                                  "{ : $((1/0)); }; cd @reviewed@\ngh pr create --fill",
		"a division by zero before a cd in a function body":                                   "f() { : $((1/0)); cd @reviewed@; }\nf\ngh pr create --fill",
		"a function that divides by zero before a cd after its call":                          "f() { : $((1/0)); }; f; cd @reviewed@\ngh pr create --fill",
		"a division by zero before a cd in an if":                                             "if true; then : $((1/0)); cd @reviewed@; fi\ngh pr create --fill",
		"a division by zero before a cd in a loop":                                            "for i in 1; do : $((1/0)); cd @reviewed@; done\ngh pr create --fill",
		"a division by zero before a cd after an and-list":                                    "true && : $((1/0)); cd @reviewed@\ngh pr create --fill",
		"a glob that matches nothing before a cd, failglob set":                               "shopt -s failglob\n: /nonexistent*; cd @reviewed@\ngh pr create --fill",
		"a variable that holds a glob before a cd, failglob set":                              "x='/nonexistent*'\nshopt -s failglob\n: $x; cd @reviewed@\ngh pr create --fill",
		"a glob in an array assignment before a cd, failglob set":                             "shopt -s failglob\na=(/nonexistent*); cd @reviewed@\ngh pr create --fill",
		"a glob in a for list before a cd, failglob set":                                      "shopt -s failglob\nfor i in /nonexistent*; do :; done; cd @reviewed@\ngh pr create --fill",
		"a glob in a block before a cd, failglob set":                                         "shopt -s failglob\n{ : /nonexistent*; cd @reviewed@; }\ngh pr create --fill",
		"a glob in a function body before a cd, failglob set":                                 "shopt -s failglob\nf() { : /nonexistent*; cd @reviewed@; }\nf\ngh pr create --fill",
		"an assignment to a read-only variable before a cd":                                   "UID=5; cd @reviewed@\ngh pr create --fill",
		"an assignment to BASH_VERSINFO before a cd":                                          "BASH_VERSINFO=5; cd @reviewed@\ngh pr create --fill",
		"an assignment to a name made read-only before a cd":                                  "readonly r=1; r=2; cd @reviewed@\ngh pr create --fill",
		"an appended assignment to a name made read-only before a cd":                         "readonly r=1; r+=2; cd @reviewed@\ngh pr create --fill",
		"an assignment to a name declared read-only before a cd":                              "declare -r r=1; r=2; cd @reviewed@\ngh pr create --fill",
		"an assignment through a name reference to a read-only name before a cd":              "declare -n n=UID; n=5; cd @reviewed@\ngh pr create --fill",
		"an assignment to an element at a negative index before a cd":                         "a=(); a[-1]=x; cd @reviewed@\ngh pr create --fill",
		"an assignment to a local read-only name in a function before a cd":                   "f() { local -r r=1; r=2; cd @reviewed@; }; f\ngh pr create --fill",
		"a let of a division by zero before a cd":                                             "let $((1/0)); cd @reviewed@\ngh pr create --fill",
		"a let of a quoted division by zero before a cd":                                      "let \"$((1/0))\"; cd @reviewed@\ngh pr create --fill",
		"an arithmetic command of a division by zero before a cd":                             "(( $((1/0)) )); cd @reviewed@\ngh pr create --fill",
		"an arithmetic command of a default assignment before a cd":                           "(( ${1:=5} )); cd @reviewed@\ngh pr create --fill",
		"a C-style loop of a division by zero before a cd":                                    "for ((i=0; i<$((1/0)); i++)); do :; done; cd @reviewed@\ngh pr create --fill",
		"a variable set after a division by zero on the same line":                            ": $((1/0)); D=@reviewed@\ncd \"$D\"\ngh pr create --fill",
		"a function defined after a division by zero on the same line":                        ": $((1/0)); f() { cd @reviewed@; }\nf\ngh pr create --fill",
		"an alias defined after a division by zero on the same line":                          "shopt -s expand_aliases\n: $((1/0)); alias g='cd @reviewed@'\ng\ngh pr create --fill",
		"a function defined in a branch that does not run":                                    "if false; then f() { cd @reviewed@; }; fi\nf\ngh pr create --fill",
		"a return before a cd in a function":                                                  "f() { return; cd @reviewed@; }; f\ngh pr create --fill",
		"a break before a cd in a loop":                                                       "for i in 1 2; do break; cd @reviewed@; done\ngh pr create --fill",
		"a return in an and-list before a cd in a function":                                   "f() { [ -z \"$X\" ] && return; cd @reviewed@; }; f\ngh pr create --fill",
		"a continue before a cd in a loop":                                                    "for i in 1; do continue; cd @reviewed@; done\ngh pr create --fill",
		"a return in an if arm before a cd in a function":                                     "f() { if true; then return; fi; cd @reviewed@; }; f\ngh pr create --fill",
		"a return in an or-list before a cd in a function":                                    "f() { false || return; cd @reviewed@; }; f\ngh pr create --fill",
		"a break in an if arm before a cd in a loop":                                          "for i in 1 2; do if true; then break; fi; cd @reviewed@; done\ngh pr create --fill",
		"a break out of two loops before a cd in the outer one":                               "for i in 1; do for j in 1; do break 2; done; cd @reviewed@; done\ngh pr create --fill",
		"a return in a loop before a cd in a function":                                        "f() { for i in 1; do return; done; cd @reviewed@; }; f\ngh pr create --fill",
		"a return behind builtin before a cd in a function":                                   "f() { builtin return; cd @reviewed@; }; f\ngh pr create --fill",
		"a quoted return before a cd in a function":                                           "f() { \"return\"; cd @reviewed@; }; f\ngh pr create --fill",
		"a break in a while loop before a cd":                                                 "while true; do break; cd @reviewed@; done\ngh pr create --fill",
		"a bracket test of a glob that matches nothing before a cd, failglob set":             "shopt -s failglob; [ -f /nonexistent* ]; cd @reviewed@\ngh pr create --fill",
		"a test of a glob that matches nothing before a cd, failglob set":                     "shopt -s failglob; test -f /nonexistent*; cd @reviewed@\ngh pr create --fill",
		"a bracket test of a question mark glob before a cd, failglob set":                    "shopt -s failglob; [ -f /nonexistent?x ]; cd @reviewed@\ngh pr create --fill",
		"an export of a glob that matches nothing before a cd, failglob set":                  "shopt -s failglob; export /nonexistent*; cd @reviewed@\ngh pr create --fill",
		"a declare -x of a glob that matches nothing before a cd, failglob set":               "shopt -s failglob; declare -x /nonexistent*; cd @reviewed@\ngh pr create --fill",
		"a declare of a quoted subscript assignment before a cd":                              "declare 'a[1/0]=x'; cd @reviewed@\ngh pr create --fill",
		"a compgen word list with a division by zero before a cd":                             "compgen -W '$((1/0))' -- x; cd @reviewed@\ngh pr create --fill",
		"an array assignment to FUNCNAME before a cd":                                         "FUNCNAME=(1 2); cd @reviewed@\ngh pr create --fill",
		"an array assignment to GROUPS before a cd":                                           "GROUPS=(1 2); cd @reviewed@\ngh pr create --fill",
		"an array assignment to BASH_SOURCE before a cd":                                      "BASH_SOURCE=(1 2); cd @reviewed@\ngh pr create --fill",
		"an array assignment to BASH_ARGC before a cd":                                        "BASH_ARGC=(1 2); cd @reviewed@\ngh pr create --fill",
		"an array assignment to BASH_ARGV before a cd":                                        "BASH_ARGV=(1 2); cd @reviewed@\ngh pr create --fill",
		"an array assignment to BASH_LINENO before a cd":                                      "BASH_LINENO=(1 2); cd @reviewed@\ngh pr create --fill",
		"an array append to GROUPS before a cd":                                               "GROUPS+=(1); cd @reviewed@\ngh pr create --fill",
		"an array append to FUNCNAME before a cd":                                             "FUNCNAME+=(1); cd @reviewed@\ngh pr create --fill",
		"a declare -a of an array assignment to BASH_SOURCE before a cd":                      "declare -a BASH_SOURCE=(1); cd @reviewed@\ngh pr create --fill",
		"a typeset of an array assignment to BASH_ARGV before a cd":                           "typeset BASH_ARGV=(1); cd @reviewed@\ngh pr create --fill",
		"an array assignment to DIRSTACK before a cd, an over-approximation":                  "DIRSTACK=(1 2); cd @reviewed@\ngh pr create --fill",
		"an array assignment to PIPESTATUS before a cd, an over-approximation":                "PIPESTATUS=(1 2); cd @reviewed@\ngh pr create --fill",
		"an array assignment to BASH_REMATCH before a cd, an over-approximation":              "BASH_REMATCH=(1 2); cd @reviewed@\ngh pr create --fill",
		"an array assignment to COMP_WORDS before a cd, an over-approximation":                "COMP_WORDS=(1 2); cd @reviewed@\ngh pr create --fill",
		"an array assignment to COMPREPLY before a cd, an over-approximation":                 "COMPREPLY=(1 2); cd @reviewed@\ngh pr create --fill",
		"an array assignment to BASH_ALIASES before a cd, an over-approximation":              "BASH_ALIASES=(1 2); cd @reviewed@\ngh pr create --fill",
		"an array assignment to BASH_CMDS before a cd, an over-approximation":                 "BASH_CMDS=(1 2); cd @reviewed@\ngh pr create --fill",
		"extdebug and a DEBUG trap that skips a cd, on one line":                              "shopt -s extdebug; trap '[[ $BASH_COMMAND != cd* ]]' DEBUG; cd @reviewed@; gh pr create --fill",
		"extdebug and a DEBUG trap that skips a cd, on separate lines":                        "shopt -s extdebug\ntrap '[[ $BASH_COMMAND != cd* ]]' DEBUG\ncd @reviewed@\ngh pr create --fill",
		"extdebug set among other options":                                                    "shopt -s extglob extdebug; trap '[[ $BASH_COMMAND != cd* ]]' DEBUG; cd @reviewed@\ngh pr create --fill",
		"extdebug named by a variable":                                                        "o=extdebug; shopt -s $o; trap '[[ $BASH_COMMAND != cd* ]]' DEBUG; cd @reviewed@\ngh pr create --fill",
		"extdebug named by a glob that matches a file":                                        "touch extdebug; shopt -s extde*; trap '[[ $BASH_COMMAND != cd* ]]' DEBUG; cd @reviewed@\ngh pr create --fill",
		"set -r before a cd on the same line":                                                 "set -r; cd @reviewed@\ngh pr create --fill",
		"set -r on the line before a cd":                                                      "set -r\ncd @reviewed@\ngh pr create --fill",
		"set -ur before a cd":                                                                 "set -ur; cd @reviewed@\ngh pr create --fill",
		"set -o pipefail -r before a cd":                                                      "set -o pipefail -r; cd @reviewed@\ngh pr create --fill",
		"set of an option built at run time before a cd":                                      "f=-r; set $f; cd @reviewed@\ngh pr create --fill",
		"a restricted bash -c that changes directory":                                         "bash -r -c 'cd @reviewed@; gh pr create --fill'",
		"a restricted bash -rc that changes directory":                                        "bash -rc 'cd @reviewed@; gh pr create --fill'",
		"a bash --restricted -c that changes directory":                                       "bash --restricted -c 'cd @reviewed@; gh pr create --fill'",
		"an rbash -c that changes directory":                                                  "rbash -c 'cd @reviewed@; gh pr create --fill'",
	}, "@unreviewed@", refused, "Refused:")
	runCases(t, fx, map[string]string{
		"source of a here-document that changes directory":                          "source /dev/stdin <<'EOF'\ncd @unreviewed@\nEOF\ngh pr create --fill",
		"dot of a here-document that changes directory":                             ". /dev/stdin <<'EOF'\ncd @unreviewed@\nEOF\ngh pr create --fill",
		"source of a here-string that changes directory":                            "source /dev/stdin <<<\"cd @unreviewed@\"\ngh pr create --fill",
		"source of a here-string with a run-time directory":                         "d=@unreviewed@; source /dev/stdin <<<\"cd $d\"\ngh pr create --fill",
		"source of a here-document with an eval":                                    "source /dev/stdin <<'EOF'\neval \"cd @unreviewed@\"\nEOF\ngh pr create --fill",
		"a break after a cd, before the cd back, in a for loop":                     "for i in 1 2; do cd @unreviewed@; break; cd @reviewed@; done\ngh pr create --fill",
		"a break after a cd, before the cd back, in a while loop":                   "while true; do cd @unreviewed@; break; cd @reviewed@; done\ngh pr create --fill",
		"a continue after a cd, before the cd back, seen after the loop":            "for i in 1 2; do cd @unreviewed@; continue; cd @reviewed@; done\ngh pr create --fill",
		"a break in an if arm after a cd, before the cd back":                       "for i in 1 2; do cd @unreviewed@; if true; then break; fi; cd @reviewed@; done\ngh pr create --fill",
		"a break 2 out of two loops after a cd":                                     "for i in 1; do for j in 1; do cd @unreviewed@; break 2; cd @reviewed@; done; cd @reviewed@; done\ngh pr create --fill",
		"a continue 2 out of an inner loop after a cd":                              "for i in 1 2; do for j in 1; do cd @unreviewed@; continue 2; done; cd @reviewed@; done\ngh pr create --fill",
		"a return after a cd, before the cd back, in a function":                    "f() { cd @unreviewed@; return; cd @reviewed@; }; f\ngh pr create --fill",
		"a return in an && operand after a cd, before the cd back":                  "f() { cd @unreviewed@; [ -z \"$X\" ] && return; cd @reviewed@; }; f\ngh pr create --fill",
		"a return in an if arm after a cd, before the cd back":                      "f() { cd @unreviewed@; if true; then return; fi; cd @reviewed@; }; f\ngh pr create --fill",
		"a function redefined in an if that does not run":                           "f() { cd @unreviewed@; }; if [ -n \"$NOPE\" ]; then f() { cd @reviewed@; }; fi; f\ngh pr create --fill",
		"a function redefined after a statement that discards the line":             "f() { cd @unreviewed@; }; : $((1/0)); f() { cd @reviewed@; }\nf\ngh pr create --fill",
		"a function redefined after readonly -f, which bash refuses":                "f() { cd @unreviewed@; }; readonly -f f; f() { cd @reviewed@; }; f\ngh pr create --fill",
		"a function redefined after declare -fr, which bash refuses":                "f() { cd @unreviewed@; }; declare -fr f; f() { cd @reviewed@; }; f\ngh pr create --fill",
		"a function redefined behind a && that short-circuits":                      "f() { cd @unreviewed@; }; false && { f() { cd @reviewed@; }; }; f\ngh pr create --fill",
		"a function redefined behind a || that short-circuits":                      "f() { cd @unreviewed@; }; true || { f() { cd @reviewed@; }; }; f\ngh pr create --fill",
		"a continue, then the next iteration of a for loop that runs gh first":      "for i in 1 2; do gh pr create --fill; cd @unreviewed@; continue; cd @reviewed@; done",
		"a continue, then the next iteration of a while loop that runs gh first":    "n=0; while [ $n -lt 2 ]; do n=$((n+1)); gh pr create --fill; cd @unreviewed@; continue; cd @reviewed@; done",
		"a continue 2 from an inner loop, then the next iteration of the outer one": "for i in 1 2; do gh pr create --fill; for j in 1; do cd @unreviewed@; continue 2; done; cd @reviewed@; done",
	}, "@reviewed@", refused, "Refused:")
	runCases(t, fx, map[string]string{
		"a colon with a quoted here-document that holds a division by zero": ": <<'EOF' && cd @reviewed@\n$((1/0))\nEOF\ngh pr create --fill",
		"a colon with a here-string with no expansion":                      ": <<< ok && cd @reviewed@\ngh pr create --fill",
		"a colon with a here-string with a plain expansion":                 ": <<< $y && cd @reviewed@\ngh pr create --fill",
		"declare -x with failglob set":                                      "shopt -s failglob; declare -x y && cd @reviewed@\ngh pr create --fill",
		"true with failglob set":                                            "shopt -s failglob; true && cd @reviewed@\ngh pr create --fill",
		"an assignment with failglob set":                                   "shopt -s failglob; x=1 && cd @reviewed@\ngh pr create --fill",
		"an assignment of a glob with failglob set":                         "shopt -s failglob; y=*.zz && cd @reviewed@\ngh pr create --fill",
		"a colon with a plain word":                                         ": x && cd @reviewed@\ngh pr create --fill",
		"a colon with a quoted glob, failglob set":                          "shopt -s failglob; : '/nonexistent*/x' && cd @reviewed@\ngh pr create --fill",
		"a cd":                                 "cd @reviewed@\ngh pr create --fill",
		"a cd with a prefix assignment":        "x=1 cd @reviewed@\ngh pr create --fill",
		"a cd with a redirection to /dev/null": "cd @reviewed@ >/dev/null\ngh pr create --fill",
		"a cd of a function when another function is unset with -f": "f() { cd @reviewed@; }; g() { :; }; unset -f g; f\ngh pr create --fill",
		"a cd of a function when another function is unset":         "f() { cd @reviewed@; }; g() { :; }; unset g; f\ngh pr create --fill",
		"a cd of a function when only the variable is unset":        "f() { cd @reviewed@; }; unset -v f; f\ngh pr create --fill",
		"colon to /dev/null":                                              ": >/dev/null && cd @reviewed@\ngh pr create --fill",
		"a here-document on a builtin":                                    ": <<'EOF' && cd @reviewed@\nx\nEOF\ngh pr create --fill",
		"declare -x and -g":                                               "declare -xg y=1 && cd @reviewed@\ngh pr create --fill",
		"declare -x of a plain name":                                      "declare -x y && cd @reviewed@\ngh pr create --fill",
		"declare -g of a plain name":                                      "declare -g y && cd @reviewed@\ngh pr create --fill",
		"a colon":                                                         ": && cd @reviewed@\ngh pr create --fill",
		"true":                                                            "true && cd @reviewed@\ngh pr create --fill",
		"true after eval defines another function":                        "eval 'f() { :; }'; true && cd @reviewed@\ngh pr create --fill",
		"true with a prefix assignment":                                   "x=1 true && cd @reviewed@\ngh pr create --fill",
		"a colon with a plain argument":                                   ": y && cd @reviewed@\ngh pr create --fill",
		"set -- with a plain word":                                        "set -- y && cd @reviewed@\ngh pr create --fill",
		"an assignment of a plain expansion":                              "x=$y && cd @reviewed@\ngh pr create --fill",
		"an assignment with a default":                                    "x=${y:-z} && cd @reviewed@\ngh pr create --fill",
		"an assignment with a length":                                     "x=${#y} && cd @reviewed@\ngh pr create --fill",
		"an assignment with a quoted expansion":                           "x=\"$y/z\" && cd @reviewed@\ngh pr create --fill",
		"export with a plain expansion":                                   "export FOO=$BAR && cd @reviewed@\ngh pr create --fill",
		"export with a command substitution":                              "export FOO=$(echo $((1/0))) && cd @reviewed@\ngh pr create --fill",
		"export with a value":                                             "export FOO=1 && cd @reviewed@\ngh pr create --fill",
		"a plain assignment":                                              "x=1 && cd @reviewed@\ngh pr create --fill",
		"cd after --":                                                     "cd -- @reviewed@\ngh pr create --fill",
		"cd -L before --":                                                 "cd -L -- @reviewed@\ngh pr create --fill",
		"a carriage return in single quotes":                              "cd @reviewed@; echo 'a\rb'; gh pr create --fill",
		"a carriage return in a here-document body":                       "cd @reviewed@; cat <<'EOF' > /dev/null\nx\r\ny\nEOF\ngh pr create --fill",
		"source of a here-document that moves to a clean clone":           "source /dev/stdin <<'EOF'\ncd @reviewed@\nEOF\ngh pr create --fill",
		"a division by zero on the line before a cd":                      ": $((1/0))\ncd @reviewed@\ngh pr create --fill",
		"a break in a called function, which bash ignores outside a loop": "cd @reviewed@; f() { break; }; for i in 1; do cd @tmp@; f; cd @reviewed@; done\ngh pr create --fill",
		"a continue in a called function, which bash ignores outside a loop":        "cd @reviewed@; f() { continue; }; for i in 1; do cd @tmp@; f; cd @reviewed@; done\ngh pr create --fill",
		"a called function that only runs a colon in a loop":                        "cd @reviewed@; f() { :; }; for i in 1; do cd @tmp@; f; cd @reviewed@; done\ngh pr create --fill",
		"a continue after a cd back in a loop":                                      "cd @reviewed@; for i in 1 2; do cd @tmp@; cd @reviewed@; continue; done\ngh pr create --fill",
		"a function redefined unconditionally":                                      "f() { cd @unreviewed@; }; f() { cd @reviewed@; }; f\ngh pr create --fill",
		"a function redefined after unset -f":                                       "f() { cd @unreviewed@; }; unset -f f; f() { cd @reviewed@; }; f\ngh pr create --fill",
		"a quoted plain parameter before a cd on the same line":                     "echo \"$x\"; cd @reviewed@\ngh pr create --fill",
		"a quoted braced parameter before a cd on the same line":                    "echo \"${x}\"; cd @reviewed@\ngh pr create --fill",
		"a default with a plain word before a cd on the same line":                  "echo \"${x:-y}\"; cd @reviewed@\ngh pr create --fill",
		"a test of literal words before a cd on the same line":                      "[ -d /nonexistent ]; cd @reviewed@\ngh pr create --fill",
		"printf of a format and a parameter before a cd on the same line":           "printf '%s\\n' \"$x\"; cd @reviewed@\ngh pr create --fill",
		"an export of a substitution before a cd on the same line":                  "export X=\"$(date)\"; cd @reviewed@\ngh pr create --fill",
		"a declaration of a plain value before a cd on the same line":               "declare -x y=1; cd @reviewed@\ngh pr create --fill",
		"a substitution assigned before a cd on the same line":                      "x=$(false); cd @reviewed@\ngh pr create --fill",
		"a for loop of plain words before a cd on the same line":                    "for i in 1 2; do :; done; cd @reviewed@\ngh pr create --fill",
		"a case of a plain word before a cd on the same line":                       "case x in x) :;; esac; cd @reviewed@\ngh pr create --fill",
		"a here-document of plain text before a cd on the same line":                "cat <<EOF >/dev/null; cd @reviewed@\nx $y\nEOF\ngh pr create --fill",
		"a plain decimal number in arithmetic before a cd on the same line":         ": $((1)); cd @reviewed@\ngh pr create --fill",
		"a cd to a variable that holds a plain path":                                "D=@reviewed@; cd $D\ngh pr create --fill",
		"a cd to a quoted variable that holds a plain path":                         "D=@reviewed@; cd \"$D\"\ngh pr create --fill",
		"a colon with a plain word before a cd on the same line":                    ": x; cd @reviewed@\ngh pr create --fill",
		"true before a cd on the same line":                                         "true; cd @reviewed@\ngh pr create --fill",
		"a plain assignment before a cd on the same line":                           "x=1; cd @reviewed@\ngh pr create --fill",
		"a glob on the line before a cd, failglob set":                              "shopt -s failglob\n: /nonexistent*\ncd @reviewed@\ngh pr create --fill",
		"a division by zero in a pipeline before a cd":                              ": $((1/0)) | cat; cd @reviewed@\ngh pr create --fill",
		"a division by zero in a subshell before a cd":                              "( : $((1/0)) ); cd @reviewed@\ngh pr create --fill",
		"a failing redirection before a cd on the same line":                        ": >/nonexistent/x; cd @reviewed@\ngh pr create --fill",
		"a quoted glob before a cd on the same line, failglob set":                  "shopt -s failglob\n: '/nonexistent*'; cd @reviewed@\ngh pr create --fill",
		"an assignment of an array before a cd on the same line":                    "a=(1 2); cd @reviewed@\ngh pr create --fill",
		"an assignment of a substitution before a cd on the same line":              "x=$(date); cd @reviewed@\ngh pr create --fill",
		"a let of a plain number before a cd on the same line":                      "let 1; cd @reviewed@\ngh pr create --fill",
		"an arithmetic command of a plain number before a cd on the same line":      "(( 1 )); cd @reviewed@\ngh pr create --fill",
		"a variable set on the line after a division by zero":                       ": $((1/0))\nD=@reviewed@\ncd \"$D\"\ngh pr create --fill",
		"a variable set on its own line before a cd to it":                          "D=@reviewed@\ncd \"$D\"\ngh pr create --fill",
		"a function defined and called on later lines":                              "f() { cd @reviewed@; }\nf\ngh pr create --fill",
		"a return after a cd in a function":                                         "f() { cd @reviewed@; return; }; f\ngh pr create --fill",
		"a return in an if arm after a cd in a function":                            "f() { cd @reviewed@; if true; then return; fi; }; f\ngh pr create --fill",
		"a return in a function that is not called":                                 "g() { return; }; cd @reviewed@\ngh pr create --fill",
		"a bracket test of a quoted glob before a cd, failglob set":                 "shopt -s failglob; [ -f '/nonexistent*' ]; cd @reviewed@\ngh pr create --fill",
		"a bracket test of a quoted parameter, after a unary operator, before a cd": "[ -z \"$x\" ]; cd @reviewed@\ngh pr create --fill",
		"a bracket test of a quoted parameter, a directory test, before a cd":       "[ -d \"$d\" ]; cd @reviewed@\ngh pr create --fill",
		"a test of a quoted parameter, a directory test, before a cd":               "test -d \"$d\"; cd @reviewed@\ngh pr create --fill",
		"an export of a quoted glob before a cd, failglob set":                      "shopt -s failglob; export '/nonexistent*'; cd @reviewed@\ngh pr create --fill",
		"an option other than extdebug set before a cd":                             "shopt -s extglob; cd @reviewed@\ngh pr create --fill",
		"set -o restricted, which bash rejects, before a cd":                        "set -o restricted; cd @reviewed@\ngh pr create --fill",
		"set -e before a cd": "set -e; cd @reviewed@\ngh pr create --fill",
		"set -- with an operand that holds -r before a cd": "set -- -r; cd @reviewed@\ngh pr create --fill",
		"a bash -c that changes directory":                 "bash -c 'cd @reviewed@; gh pr create --fill'",
	}, "@unreviewed@", allowed, "")
	runCases(t, fx, map[string]string{
		"source of a here-document that does not move": "source /dev/stdin <<'EOF'\nexport X=1\nEOF\ngh pr create --fill",
	}, "@reviewed@", allowed, "")
}

// TestABuiltinSpelledWithQuotesOrEscapesInAStringIsRead pins strings whose builtins are spelled with quotes, a backslash, parts of a word or ANSI-C escapes (each assigns a text to a counter, which real bash then runs from PS4).
func TestABuiltinSpelledWithQuotesOrEscapesInAStringIsRead(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"a builtin spelled with quotes inside the string":      "printf '$' > f; bash -c 'u\"n\"set LINENO; r\"e\"ad -r LINENO < f; PS4=\"${LINENO}(gh pr create --fill) \"; set -x; :'",
		"a builtin spelled with a backslash inside the string": "printf '$' > f; bash -c 'un\\set LINENO; r\\ead -r LINENO < f; PS4=\"${LINENO}(gh pr create --fill) \"; set -x; :'",
		"a string of two quoted parts":                         "printf '$' > f; bash -c 'un''set LINENO; re''ad -r LINENO < f; PS4=\"${LINENO}(gh pr create --fill) \"; set -x; :'",
		"a string of a single and a double quoted part":        "printf '$' > f; bash -c 'un'\"set LINENO; re\"'ad -r LINENO < f; PS4=\"${LINENO}(gh pr create --fill) \"; set -x; :'",
		"an ANSI-C string":                                     "printf '$' > f; bash -c $'unset LINENO; read -r LINENO < f; PS4=\"${LINENO}(gh pr create --fill) \"; set -x; :'",
		"an ANSI-C string with hex escapes":                    "printf '$' > f; bash -c $'\\x75nset LINENO; r\\x65ad -r LINENO < f; PS4=\"${LINENO}(gh pr create --fill) \"; set -x; :'",
		"an eval of an ANSI-C string":                          "printf '$' > f; eval $'unset LINENO; read -r LINENO < f; PS4=\"${LINENO}(gh pr create --fill) \"; set -x; :'",
	}, "@unreviewed@", refused, "Refused:")
	runCases(t, fx, map[string]string{
		"a string with quotes that names nothing": "bash -c 'u\"n\"x y' ; echo ok",
	}, "@unreviewed@", allowed, "")
}

// TestATextBodyIsNotReadAsCodeWhenALineReachesEvaluation pins bodies that read and mapfile take as text, and that are code once a line they set reaches arithmetic, a numeric or -v test, a subscript or an integer variable.
func TestATextBodyIsNotReadAsCodeWhenALineReachesEvaluation(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"an arithmetic command":             "while read -r l; do (( n += l )); done <<< \"$LIST\"; gh pr create --fill",
		"a C-style loop":                    "while read -r l; do for ((i=0; i<l; i++)); do :; done; done <<< \"$LIST\"; gh pr create --fill",
		"a numeric test":                    "while read -r l; do [[ $l -eq 1 ]]; done <<< \"$LIST\"; gh pr create --fill",
		"a -v test":                         "while read -r l; do [[ -v $l ]]; done <<< \"$LIST\"; gh pr create --fill",
		"a test -v":                         "while read -r l; do test -v \"$l\"; done <<< \"$LIST\"; gh pr create --fill",
		"a bracket -v":                      "while read -r l; do [ -v \"$l\" ]; done <<< \"$LIST\"; gh pr create --fill",
		"an arithmetic expansion":           "while read -r l; do echo $(( l )); done <<< \"$LIST\"; gh pr create --fill",
		"a subscript read":                  "while read -r l; do echo \"${a[$l]}\"; done <<< \"$LIST\"; gh pr create --fill",
		"a subscript assignment":            "while read -r l; do a[$l]=1; done <<< \"$LIST\"; gh pr create --fill",
		"let":                               "while read -r l; do let l; done <<< \"$LIST\"; gh pr create --fill",
		"an integer declaration":            "declare -i n; while read -r l; do n=$l; done <<< \"$LIST\"; gh pr create --fill",
		"mapfile and an arithmetic command": "mapfile -t arr <<< \"$LIST\"; (( n = arr[0] )); gh pr create --fill",
		"git log of a line which may be an option":    "while read -r l; do git log -1 \"$l\"; done <<< \"$LIST\"; gh pr create --fill",
		"git show of a line which may be an option":   "while read -r l; do git show \"$l\"; done <<< \"$LIST\"; gh pr create --fill",
		"git add of a line which may be an option":    "while read -r l; do git add \"$l\"; done <<< \"$LIST\"; gh pr create --fill",
		"xargs sed with a line that may be an option": "xargs sed s/a/b/ <<< \"$LIST\"; gh pr create --fill",
	}, "@reviewed@", refused, "Refused:")
	runCases(t, fx, map[string]string{
		"a line that is echoed":                     "while read -r l; do echo \"$l\"; done <<< \"$LIST\"; gh pr create --fill",
		"a line that is compared as text":           "while read -r l; do [[ $l == x ]]; done <<< \"$LIST\"; gh pr create --fill",
		"a line that is compared by test":           "while read -r l; do [ \"$l\" = x ]; done <<< \"$LIST\"; gh pr create --fill",
		"a loop whose arithmetic uses another name": "while read -r l; do (( n += 1 )); done <<< \"$LIST\"; gh pr create --fill",
	}, "@reviewed@", allowed, "")
}
