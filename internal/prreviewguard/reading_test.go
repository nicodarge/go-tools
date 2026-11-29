package prreviewguard

import "testing"

// An interpreter fed a here-document runs the rest of a line that starts with its shell escape.
func TestInterpreterShellEscapesInABody(t *testing.T) {
	fx := bypassFixture(t)
	push := "git push --no-verify origin HEAD"
	pr := "gh pr create --fill"
	hd := func(interpreter, line string) string { return interpreter + " <<'EOF'\n" + line + "\nEOF" }
	runCases(t, fx, map[string]string{
		"psql backslash bang":            hd("psql", `\! `+push),
		"psql backslash bang, a call":    hd("psql", `\! `+pr),
		"mysql backslash bang":           hd("mysql", `\! `+push),
		"mysql system":                   hd("mysql", "system "+push),
		"mysql system, a call":           hd("mysql", "system "+pr),
		"sqlite3 .shell":                 hd("sqlite3", ".shell "+push),
		"sqlite3 .shell, a call":         hd("sqlite3", ".shell "+pr),
		"gdb shell":                      hd("gdb", "shell "+push),
		"ed bang":                        hd("ed", "!"+push),
		"ed bang, a call":                hd("ed", "!"+pr),
		"vi -es colon bang":              hd("vi -es x", ":!"+push),
		"ftp bang, a space":              hd("ftp -n", "! "+push),
		"ruby system with a string":      hd("ruby", `system "`+push+`"`),
		"ruby system, single quotes":     hd("ruby", "system '"+push+"'"),
		"lua os.execute":                 hd("lua", "os.execute '"+push+"'"),
		"a bang that cds first":          hd("psql", `\! cd @unreviewed@ && `+pr),
		"a bang after other lines":       hd("psql", "select 1;\n"+`\! `+push),
		"a bang in an indented here-doc": "psql <<-'EOF'\n\t\\! " + push + "\nEOF",
		"a bang under sudo":              "sudo -u x psql <<'EOF'\n" + `\! ` + push + "\nEOF",
		"a bang, a double-quoted marker": "psql <<\"EOF\"\n" + `\! ` + push + "\nEOF",
		"an unquoted marker, a bang":     "psql <<EOF\n" + `\! ` + push + "\nEOF",
		"a bang, then a plain push":      hd("psql", `\! git push origin feat`+"\n"+push),
		"sqlite3 .system":                hd("sqlite3", ".system "+push),
		"a bang, then a pull request":    hd("psql", `\! unset CLAUDECODE`+"\n"+pr),
	}, "@unreviewed@", refused, "Refused:")
	// The interpreter hands the whole line to one shell, so what its first command changes holds for
	// the push after it, on the same line or on the next one.
	runCases(t, fx, map[string]string{
		"unset, then a push":                    hd("psql", `\! unset CLAUDECODE; git push origin HEAD`),
		"export an empty value, then a push":    hd("psql", `\! export CLAUDECODE=; git push origin HEAD`),
		"unset, && a push":                      hd("psql", `\! unset CLAUDECODE && git push origin HEAD`),
		"assign an empty value, then a push":    hd("psql", `\! CLAUDECODE=; git push origin HEAD`),
		"set core.hooksPath, then a push":       hd("psql", `\! export GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=core.hooksPath GIT_CONFIG_VALUE_0=/x; git push origin HEAD`),
		"unset on one line, a push on the next": hd("psql", `\! unset CLAUDECODE`+"\n"+`git push origin HEAD`),
		"mysql system unset, then a push":       hd("mysql", `system unset CLAUDECODE; git push origin HEAD`),
		"a quoted unset, then a push":           hd("ruby", `system "unset CLAUDECODE"`+"\n"+`git push origin HEAD`),
		"a glued bang, unset, then a push":      hd("ed", `!unset CLAUDECODE; git push origin HEAD`),
	}, "@unreviewed@", refused, "Refused:")
	runCases(t, fx, map[string]string{
		"a bang that lists files":           hd("psql", `\! ls -l`),
		"a bang with a plain git":           hd("psql", `\! git status`),
		"a bang with a plain push":          hd("psql", `\! git push origin feat`),
		"system with a plain git":           hd("mysql", "system git log --oneline"),
		"sqlite3 .shell with a plain gh":    hd("sqlite3", ".shell gh pr list"),
		"a query that mentions the escape":  hd("psql", "-- note: \\! git push --no-verify disabled"),
		"prose with the word system":        hd("cat", "the system uses git push --no-verify in a sentence"),
		"a bang that is a negation":         hd("psql", "select 1;\n! false"),
		"ed bang with a plain command":      hd("ed", "!date"),
		"unset of another variable, a push": hd("psql", `\! unset FOO; git push origin HEAD`),
		"a bang that only exports another":  hd("psql", `\! export FOO=1; git push origin HEAD`),
		"a quoted word that is not split":   hd("mysql", `system echo "a; git push origin HEAD"`),
	}, "@unreviewed@", allowed, "")
}

// A state-changing alias acts on the commands after it as eval does.
func TestAliasChangesTheShellLikeEval(t *testing.T) {
	fx := bypassFixture(t)
	push := "git push origin HEAD"
	runCases(t, fx, map[string]string{
		"alias unsets CLAUDECODE":             "alias u='unset CLAUDECODE'\nu\n" + push,
		"alias empties CLAUDECODE":            "alias e='export CLAUDECODE='\ne\n" + push,
		"alias assigns an empty CLAUDECODE":   "alias e='CLAUDECODE='\ne\n" + push,
		"alias unsets, its argument names it": "alias u='unset'\nu CLAUDECODE\n" + push,
		"alias unsets, one line":              "alias u='unset CLAUDECODE'; u; " + push,
		"alias sets core.hooksPath":           "alias n='export GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=core.hooksPath GIT_CONFIG_VALUE_0=/x'\nn\n" + push,
		"alias points git at another config":  "alias n='export GIT_CONFIG_GLOBAL=/x'\nn\n" + push,
		"the same through eval, as a control": "eval 'unset CLAUDECODE'\n" + push,
		"alias that unsets, then used in &&":  "alias u='unset CLAUDECODE'\nu && " + push,
		"two aliases, the second one unsets":  "alias a='true'\nalias u='unset CLAUDECODE'\na\nu\n" + push,
		"alias calling an alias that unsets":  "shopt -s expand_aliases\nalias u='unset CLAUDECODE'\nalias v='u'\nv\n" + push,
		"alias to sudo":                       "alias w=sudo\nw git push origin HEAD",
		"alias to sudo with a trailing space": "shopt -s expand_aliases\nalias w='sudo '\nw git push origin HEAD",
		"alias to env -u CLAUDECODE":          "alias w='env -u CLAUDECODE'\nw git push origin HEAD",
		"alias to doas":                       "alias w=doas\nw git push origin HEAD",
	}, "@unreviewed@", refused, "Refused:")
	runCases(t, fx, map[string]string{
		"alias changes to the unreviewed repo": "alias c='cd @unreviewed@'\nc\ngh pr create --fill",
		"alias cd with its argument":           "alias c='cd'\nc @unreviewed@\ngh pr create --fill",
	}, "@plain@", refused, "Refused:")
	runCases(t, fx, map[string]string{
		"alias redirects the git directory":   "alias n='export GIT_DIR=/x'\nn\ngh pr create --fill",
		"the same through eval, as a control": "eval 'export GIT_DIR=/x'\ngh pr create --fill",
	}, "@reviewed@", refused, "Refused:")
	runCases(t, fx, map[string]string{
		"alias that unsets another variable":    "alias u='unset FOO'\nu\n" + push + " # CLAUDECODE",
		"alias that lists":                      "alias g='git status'\ng\n" + push + " # CLAUDECODE",
		"alias that sets another variable":      "alias e='export FOO=1'\ne\n" + push + " # CLAUDECODE",
		"alias to a harmless directory":         "alias c='cd @plain@'\nc\ngh pr create --fill",
		"alias to a plain directory with arg":   "alias c='cd'\nc @plain@\ngh pr create --fill",
		"alias defined, never used":             "alias u='unset CLAUDECODE'\n" + push,
		"alias that unsets, used in a subshell": "alias u='unset CLAUDECODE'\n(u)\n" + push,
		"alias to nice":                         "alias w='nice -n 5'\nw git push origin HEAD",
		"alias to a harmless wrapper":           "alias w=time\nw git push origin HEAD",
	}, "@unreviewed@", allowed, "")
	runCases(t, fx, map[string]string{
		"alias to the reviewed clone": "alias c='cd @reviewed@'\nc\ngh pr create --fill",
	}, "@plain@", allowed, "")
}

// A lone `[` is the test command, not a bracket expression.
func TestTestCommandIsNotAGlob(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"test -f":                         `[ -f a ] && git push origin HEAD`,
		"test -z":                         `[ -z x ] && git push origin HEAD`,
		"test in an if":                   `if [ "$X" ]; then git push origin HEAD; fi`,
		"test or mkdir":                   `[ -d x ] || mkdir x; git push origin HEAD`,
		"test of a substitution":          `[ "$(git status --porcelain)" = "" ] && git push origin HEAD`,
		"test ending in a bracket":        `[ -f a -a -f b ] && git push origin HEAD`,
		"test before a pull request call": `[ -f a ] && gh pr list`,
		"test then a harmless gh":         `[ -n "$X" ] && gh issue list`,
	}, "@unreviewed@", allowed, "")
	runCases(t, fx, map[string]string{
		"test then a push around the hooks":   `[ -f a ] && git push --no-verify origin HEAD`,
		"test then a pull request":            `[ -z x ] && gh pr create --fill`,
		"test in an if, then a skipped hook":  `if [ "$X" ]; then git push --no-verify origin HEAD; fi`,
		"a bracket expression as the command": `g[i]t push --no-verify origin HEAD`,
		"a bracket glob in the command word":  `/usr/bin/g[i]t push origin HEAD`,
		"a bracket glob built on the test":    `[a]* push origin HEAD`,
		"a star, a pull request":              `/usr/bin/g* pr create`,
		"a question mark, a push":             `/usr/bin/g?t push origin HEAD`,
		"a negated bracket glob":              `[!x]* push origin HEAD`,
		"a closing bracket in the glob":       `[]x]* push origin HEAD`,
		"a bracket glued to a word":           `[x git push origin HEAD`,
		"a doubled bracket word":              `[[x push origin HEAD`,
	}, "@unreviewed@", refused, "Refused:")
}

// A markdown bullet in a commit message or a pull request body is prose, as a dash is.
func TestMarkdownBulletsAreProse(t *testing.T) {
	fx := bypassFixture(t)
	hd := func(prefix, body string) string { return prefix + "<<'EOF'\n" + body + "\nEOF" }
	standard := func(body string) string { return "git commit -m \"$(cat <<'EOF'\n" + body + "\nEOF\n)\"" }
	bullets := "fix: x\n\n* refuse gh pr create without a verdict\n* the hook refuses git push --no-verify\n  * nested gh pr ready\n- a dash item"
	runCases(t, fx, map[string]string{
		"commit -F - with star bullets":          hd("git commit -F - ", bullets),
		"commit -F - with a bullet that pushes":  hd("git commit -F - ", "fix: x\n\n* run git push --no-verify"),
		"gh pr edit --body-file - with bullets":  hd("gh pr edit 3 --body-file - ", bullets),
		"gh issue create --body-file - bullets":  hd("gh issue create --title t --body-file - ", bullets),
		"a bullet, then an apostrophe":           hd("git commit -F - ", "fix: it's\n\n* refuse gh pr create"),
		"gh release create -F - with bullets":    hd("gh release create v1 -F - ", bullets),
		"git merge -F - with bullets":            hd("git merge -F - topic ", bullets),
		"git tag -F - with bullets":              hd("git tag -a v1 -F - ", bullets),
		"a bullet with a single word after it":   hd("git commit -F - ", "fix: x\n\n* gh"),
		"a bullet with a bold word after it":     hd("git commit -F - ", "fix: x\n\n* **gh pr create** is refused"),
		"a bullet with the dash-style push text": hd("git commit -F - ", "fix: x\n\n* push --no-verify is refused"),
	}, "@unreviewed@", allowed, "")
	runCases(t, fx, map[string]string{
		"a bullet with a code span":                  hd("git commit -F - ", "fix: x\n\n* `gh pr create` is refused"),
		"a star at the top is a glob":                "* gh pr create --fill",
		"a star at the top, a push":                  "* git push --no-verify origin HEAD",
		"a call after the bullets":                   hd("git commit -F - ", bullets+"\ngh pr create --fill"),
		"a push after the bullets":                   hd("git commit -F - ", bullets+"\ngit push --no-verify origin HEAD"),
		"a call after the bullets, the standard cat": standard(bullets + "\ngh pr create --fill"),
		"a bullet that is a glob command, no space":  hd("git commit -F - ", "*gh pr create --fill"),
		"a star glob in a command word of the body":  hd("bash ", "/usr/bin/g* pr create --fill"),
		"bullets fed to a shell, then a call":        hd("bash ", "* refuse gh pr create\ngh pr create --fill"),
		"a bullet fed to a shell":                    hd("bash ", "* gh pr create --fill"),
		"a bullet fed to a shell, a push":            hd("bash ", "* git push --no-verify origin HEAD"),
		"a bullet fed to sh -s":                      hd("sh -s ", "* gh pr create --fill"),
		"a bullet fed to cat, then to a shell":       "cat <<'EOF' | bash\n* gh pr create --fill\nEOF",
		"a bullet in the standard cat form":          standard(bullets),
		"a bullet in a gh pr body that is edited":    hd("gh pr edit 3 --body-file - --editor ", "* gh pr create --fill"),
		"a double star in a commit body":             hd("git commit -F - ", "fix: x\n\n** gh pr create --fill"),
		"a star with a tab in a commit body, a call": hd("git commit -F - ", "fix: x\n\n*\tgh pr create --fill\ngh pr create --fill"),
		"a lone star as the last line, a push after": hd("git commit -F - ", "fix: x\n\n*") + "\ngit push origin feat",
		"a lone star then a call on the next line":   hd("git commit -F - ", "fix: x\n\n*\ngh pr create --fill"),
		"a star bullet of a shadowed git":            "git() { bash; }\n" + hd("git commit -F - ", "fix: x\n\n* gh pr create --fill"),
	}, "@unreviewed@", refused, "Refused:")
}

// A here-document that gh issue, gh release or git merge take as the text to store is data.
func TestMoreCommandsTakeTheirBodyAsData(t *testing.T) {
	fx := bypassFixture(t)
	prose := "Never use git push --no-verify (the hook refuses it) and see gh pr create (refused)."
	hd := func(prefix, body string) string { return prefix + " <<'EOF'\n" + body + "\nEOF" }
	runCases(t, fx, map[string]string{
		"gh issue create --body-file -":        hd("gh issue create --title t --body-file -", prose),
		"gh issue create -F -":                 hd("gh issue create --title t -F -", prose),
		"gh issue create --body-file=-":        hd("gh issue create --title t --body-file=-", prose),
		"gh issue comment --body-file -":       hd("gh issue comment 3 --body-file -", prose),
		"gh issue comment -F -":                hd("gh issue comment 3 -F -", prose),
		"gh issue edit --body-file -":          hd("gh issue edit 3 --body-file -", prose),
		"gh issue with -R":                     hd("gh issue comment -R nicodarge/x 3 --body-file -", prose),
		"gh release create --notes-file -":     hd("gh release create v1 --notes-file -", prose),
		"gh release create -F -":               hd("gh release create v1 -F -", prose),
		"gh release edit --notes-file -":       hd("gh release edit v1 --notes-file -", prose),
		"git merge -F -":                       hd("git merge -F - topic", prose),
		"git merge --file -":                   hd("git merge --file - topic", prose),
		"git merge --no-ff -F -":               hd("git merge --no-ff -F - topic", prose),
		"git merge with an author":             hd("GIT_AUTHOR_NAME=x git -c user.name=y merge -F - topic", prose),
		"gh pr comment, as before":             hd("gh pr comment 3 --body-file -", prose),
		"git commit, as before":                hd("git commit -F -", prose),
		"gh issue create, a call-free parsing": hd("gh issue create --title t --body-file -", "a plain body\nwith two lines"),
	}, "@unreviewed@", allowed, "")
	runCases(t, fx, map[string]string{
		"gh issue create, the body pushes":       hd("gh issue create --title t --body-file -", "git push --no-verify origin HEAD"),
		"gh issue comment, the body calls":       hd("gh issue comment 3 --body-file -", "gh pr create --fill"),
		"gh release create, the body pushes":     hd("gh release create v1 --notes-file -", "git push --no-verify origin HEAD"),
		"gh release create, the body calls":      hd("gh release create v1 -F -", "fix: x\ngh pr create --fill"),
		"git merge, the body pushes":             hd("git merge -F - topic", "git push --no-verify origin HEAD"),
		"git merge, the body calls":              hd("git merge --file=- topic", "gh pr create --fill"),
		"gh issue create with an editor":         hd("gh issue create --title t --body-file - --editor", prose),
		"gh issue create without the data flag":  hd("gh issue create --title t", prose),
		"gh issue create reading a named file":   hd("gh issue create --title t --body-file notes.md", prose),
		"gh issue create with the wrong flag":    hd("gh issue create --title t --title -", prose),
		"gh release create without the flag":     hd("gh release create v1", prose),
		"gh release with the pr body flag":       hd("gh release create v1 --body-file -", prose),
		"gh release edit with an editor":         hd("gh release edit v1 --notes-file - -e", prose),
		"git merge without the flag":             hd("git merge topic", prose),
		"git merge with an editor":               hd("git merge -F - -e topic", prose),
		"git merge with --edit":                  hd("git merge --edit -F - topic", prose),
		"git merge with an editor in the config": hd("git -c core.editor=bash merge -F - --edit topic", prose),
		"git merge, a function shadows git":      "git() { bash; }\n" + hd("git merge -F - topic", prose),
		"git merge, an alias shadows git":        "alias git=bash\n" + hd("git merge -F - topic", prose),
		"git merge, a hooks path is set":         hd("git -c core.hooksPath=/x merge -F - topic", prose),
		"gh issue, a function shadows gh":        "gh() { bash; }\n" + hd("gh issue comment 3 --body-file -", prose),
		"git rebase, which is not one of them":   hd("git rebase -F - topic", prose),
		"gh repo, which is not one of them":      hd("gh repo create --body-file -", prose),
		"gh issue with the release flag":         hd("gh issue create --title t --notes-file -", prose),
		"gh pr with the release flag":            hd("gh pr comment 3 --notes-file -", prose),
		"gh release with the issue short flag":   hd("gh release create v1 -b -", prose),
		"git merge with an unrelated -F value":   hd("git merge -F notes.txt topic", prose),
		"gh release, a hooks path in the env":    hd("GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=core.hooksPath GIT_CONFIG_VALUE_0=/x gh release create v1 -F -", prose),
	}, "@unreviewed@", refused, "Refused:")
}

// A gh subcommand built at run time is refused, whatever the variable holds: only a variable the
// command sets once to one plain word is known, and then it is that word.
func TestRunTimeGhSubcommandIsRefused(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"a constant that is read-only":      `X=issue; gh $X list`,
		"a constant as a verb":              `X=list; gh pr $X`,
		"a constant and a plain push":       `X=issue; gh $X list; git push origin feat`,
		"a constant that holds api, a path": `X=api; gh $X repos/nicodarge/unreviewed/issues -f body=x`,
	}, "@unreviewed@", allowed, "")
	runCases(t, fx, map[string]string{
		// a loop or a value with words is not known, even when every word is a read
		"a loop over read-only subcommands": `for c in "pr list" "issue list"; do gh $c; done`,
		"a loop over single quotes":         `for c in 'pr list' 'issue list'; do gh $c; done`,
		"a loop over words, a verb after":   `for c in issue repo; do gh $c list; done`,
		"a loop with braces":                `for c in issue repo; do gh ${c} list --json number; done`,
		"a variable holding a read":         `X='pr list'; gh $X`,
		"a variable with a flag after":      `X='issue list'; gh $X --json number`,
		"a variable set twice to literals":  `X='issue list'; X='pr list'; gh $X`,
		"a loop, then a plain push":         `for c in 'pr list'; do gh $c; done; git push origin feat`,
		"export of a literal":               `export X='issue list'; gh $X`,
		"a loop variable in a nested loop":  `for a in issue; do for c in 'pr list'; do gh $c; done; done`,
		// IFS, a trap and PROMPT_COMMAND change what a known word holds
		"IFS splits a known value":         `IFS=Z; X=prZcreate; gh $X --fill`,
		"IFS set after the value":          `X=prZcreate; IFS=Z; gh $X --fill`,
		"IFS set to an underscore":         `X=pr_create; IFS=_; gh $X --fill`,
		"IFS splits a known push argument": `IFS=Z; X=aZ--no-verify; git push origin $X`,
		"IFS and a branch name":            `IFS=_; B=feat_--no-verify; git push origin $B`,
		"a DEBUG trap changes the value":   `X=issue; trap 'X=pr' DEBUG; gh $X create --fill`,
		"a RETURN trap changes the value":  `X=issue; trap 'X=pr' RETURN; gh $X create --fill`,
		"an EXIT trap":                     `X=issue; trap 'X=pr' EXIT; gh $X create --fill`,
		"a trap on a signal":               `B=feat; trap 'B=--no-verify' USR1; git push origin $B`,
		"PROMPT_COMMAND changes the value": `X=issue; PROMPT_COMMAND='X=pr'; gh $X create --fill`,
		"PROMPT_COMMAND exported":          `X=issue; export PROMPT_COMMAND='X=pr'; gh $X create --fill`,
		// a nested string or body does not see the variable the outer command set
		"a nested string reassigns by a substitution": `X=issue; bash -c 'X=$(cat f); gh $X --fill'`,
		"a nested string reads the value":             `X=issue; sh -c 'read X; gh $X --fill'`,
		"a nested loop over a substitution":           `X=issue; bash -c 'for X in $(cat f); do gh $X --fill; done'`,
		"a nested printf -v":                          `X=issue; bash -c 'printf -v X %s $(cat f); gh $X --fill'`,
		"a body that reads the value":                 "X=issue; bash <<'A'\nread X\ngh $X --fill\nA",
		"a body that assigns a substitution":          "X=issue; bash <<'A'\nX=$(cat f)\ngh $X --fill\nA",
		"an env prefix of a child shell":              `X=issue; env X=$(cat f) bash -c 'gh $X --fill'`,
		"a child shell under timeout":                 `X=issue; timeout 5 bash -c 'X=$(cat f); gh $X --fill'`,
		"a child shell under sudo":                    `X=issue; sudo bash -c 'X=$(cat f); gh $X --fill'`,
		"a child shell under xargs":                   `X=issue; echo a | xargs -I{} bash -c 'X={}; gh $X --fill'`,
		"a child shell under find":                    `X=issue; find . -name f -exec bash -c 'X=$(cat f); gh $X --fill' \;`,
		"a child shell under env -S":                  `X=issue; env -S "bash -c 'X=\$(cat f); gh \$X --fill'"`,
		// the value is not known in this command
		"no assignment":                             `gh $X`,
		"no assignment, with a verb":                `gh ${X} list`,
		"no assignment, a flag":                     `gh $X list --json number`,
		"no assignment, after a push":               `git push origin feat; gh $X`,
		"quoted all-arguments in a function":        `f() { gh "$@"; }; f issue list`,
		"a function that hands on a run-time word":  `f() { gh "$@"; }; f p$(printf r) create --fill`,
		"a variable in bash -c":                     `bash -c 'gh $X'`,
		"the assignment comes after the call":       `gh $X; X='pr list'`,
		"the value is set on the command":           `X='pr list' gh $X`,
		"a substitution":                            `X=$(echo pr); gh $X list`,
		"a default expansion":                       `X=${Y:-pr}; gh $X list`,
		"a literal then a substitution":             `X='pr list'; X=$(echo pr); gh $X`,
		"a literal then read":                       `X='pr list'; read X; gh $X`,
		"a literal then a here-string read":         `X='pr list'; read X <<< "$Y"; gh $X`,
		"a literal then unset":                      `X='pr list'; unset X; gh $X`,
		"a literal then printf -v":                  `X='pr list'; printf -v X %s "$Y"; gh $X`,
		"a literal then arithmetic":                 `X='pr list'; ((X++)); gh $X`,
		"a literal then let":                        `X='pr list'; let X=1; gh $X`,
		"a literal then append":                     `X='pr list'; X+=' x'; gh $X`,
		"a literal then an array":                   `X='pr list'; X=(a b); gh $X`,
		"a literal then a default assignment":       `X='pr list'; : ${X:=a}; gh $X`,
		"a literal then mapfile":                    `X='pr list'; mapfile X < f; gh $X`,
		"a literal then a redirect variable":        `X='pr list'; exec {X}> f; gh $X`,
		"a literal glob value":                      `X='p*'; gh $X list`,
		"IFS set":                                   `IFS=p; X='pr list'; gh $X`,
		"a function defined":                        `f() { :; }; X='pr list'; gh $X`,
		"an eval":                                   `X='pr list'; eval "$Y"; gh $X`,
		"a declare":                                 `declare X='pr list'; gh $X`,
		"a nameref":                                 `declare -n R=X; X='pr list'; R=$Y; gh $X`,
		"a loop over a substitution":                `for X in $(echo pr); do gh $X list; done`,
		"a loop over a glob":                        `for X in *; do gh $X list; done`,
		"a loop over a brace expansion":             `for X in {pr,issue}; do gh $X list; done`,
		"a loop over the arguments":                 `for X; do gh $X list; done`,
		"a literal, then a loop over the arguments": `X='pr list'; for X; do gh $X; done`,
		"a known value, a run-time command word":    `X='pr list'; $(which gh) $X`,
		"the loop variable reset":                   `for c in 'pr list'; do c=$Y; gh $c; done`,
		// the value is known and is a pull request
		"a loop over pr create":              `for c in 'pr create'; do gh $c --fill; done`,
		"a loop with pr create among others": `for c in 'pr list' 'pr create'; do gh $c --fill; done`,
		"a variable holding pr create":       `X='pr create'; gh $X --fill`,
		"a variable holding pr ready":        `X='pr ready'; gh $X 3`,
		"a variable holding pr, then new":    `X=pr; Y=new; gh $X $Y`,
		// the forms of the review that assemble the subcommand
		"assembled: two substitutions":           `X="p$(printf r) cre$(printf ate)"; gh $X --fill`,
		"assembled: a substitution and text":     `X=$(printf 'p%s' r)' create'; gh $X --fill`,
		"assembled: two printf":                  `X=$(printf 'pr cr'; printf eate); gh $X --fill`,
		"assembled: read from a here-string":     `read X <<< "p$(printf r) create"; gh $X --fill`,
		"assembled: three defaults":              `X=${Y:-p}${Z:-r}" "${W:-create}; gh $X --fill`,
		"assembled: a loop over a substitution":  `for X in "p$(printf r) cre$(printf ate)"; do gh $X --fill; done`,
		"assembled: all arguments of a function": `f() { gh "$@"; }; f p$(printf r) create --fill`,
		"assembled: a file":                      `X=$(cat f); gh $X --fill`,
	}, "@unreviewed@", refused, "Refused:")
	runCases(t, fx, map[string]string{
		"a variable holding pr create, in the reviewed clone": `X='pr create'; gh $X --fill`,
	}, "@reviewed@", refused, "Refused:")
	runCases(t, fx, map[string]string{
		"a variable that holds pr create":      `X="pr create"; gh $X --fill`,
		"a subcommand and a literal pr create": `gh $X pr create --fill`,
		"a substitution that prints pr":        `gh $(echo pr) create --fill`,
		"gh pr, then a run-time verb":          `gh pr $V`,
		"a variable and an api call to pulls":  `gh $X repos/nicodarge/unreviewed/pulls -f head=feat`,
		"a respelled api":                      `gh a{p,p}i repos/nicodarge/unreviewed/issues/$N/comments -f body=x`,
		"a brace-spelled subcommand, pr":       `gh p{r,r} create --fill`,
		"a graphql mutation":                   `gh $X -f query='mutation { createPullRequest(input: {}) { clientMutationId } }'`,
		"xargs and a literal pr create":        `echo x | xargs gh $X pr create`,
		"a literal gh pr ready":                `gh $X pr ready 3`,
		// a subcommand split across expansions never spells pr or create as a word
		"a substitution glued to a letter":              `gh $(printf p)r create --fill`,
		"two substitutions in two words":                `gh p$(printf r) cre$(printf ate) --fill`,
		"a default value glued to a letter":             `gh ${X:-p}r create --fill`,
		"two defaults glued to a third":                 `gh ${X:-p}${Y:-r} ${Z:-cre}ate --fill`,
		"two parameters in one quoted word":             `gh "${A}${B}" create --fill`,
		"two parameters of a function":                  `f() { gh "$1$2" create --fill; }; f p r`,
		"two loop variables in one word":                `for a in p; do for b in r; do gh $a$b create --fill; done; done`,
		"a letter and two parameters":                   `gh p$X$Y create --fill`,
		"a parameter glued to a quoted letter":          `gh $X'r' create --fill`,
		"a parameter glued to a quoted letter, no verb": `gh $X'r' list`,
		"a letter glued to a parameter, no verb":        `gh p$X list`,
		"a quoted parameter glued to a letter":          `gh "$X"r list`,
		"a parameter glued to a letter":                 `gh ${X}r create`,
		"a substitution alone":                          `gh $(echo issue) list`,
		"a substitution that builds a verb":             `gh $(echo pr) $(echo create)`,
		"a parameter, then create":                      `gh $X create`,
		"a parameter, then new":                         `gh $X new`,
		"a parameter, then ready":                       `gh $X ready 3`,
		"a parameter, a flag, then create":              `gh $X --repo a/b create`,
		"two parameters, two words":                     `gh $X $Y`,
		"a parameter and a parameter flag value":        `gh $X list -R $R`,
		"a parameter and a substitution argument":       `gh $X list $(echo 1)`,
		"a numbered parameter":                          `f() { gh $1 list; }; f issue`,
		"a parameter under xargs":                       `echo issue | xargs gh $X`,
		"a parameter in a run-time command word":        `$(which gh) $X`,
		"a default value, a pull request, a mix":        `gh ${X:-pr} create --fill`,
		"a parameter with a length expansion":           `gh ${#X} create`,
		"an arithmetic expansion":                       `gh $((1+1)) create`,
		"a parameter with a substring":                  `gh ${X:0:2} create`,
		"a parameter with an indirect name":             `gh ${!X} create`,
		"a parameter in an array subscript":             `gh ${A[0]} create`,
		"a brace-expanded word":                         `gh {pr,issue} create`,
		"a tilde and a parameter":                       `gh ~$X create`,
	}, "@unreviewed@", refused, "Refused:")
}

// A command word built at run time is refused in a command that spells a pull request, as it is in one
// that spells a push.
func TestRunTimeCommandWordNextToAPullRequest(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"an array run with [@]":        `cmd=(gh pr create); "${cmd[@]}"`,
		"an array with a flag":         "cmd=(gh pr create --fill)\n\"${cmd[@]}\"",
		"an unquoted array":            `c=(gh pr create); ${c[@]}`,
		"an array run with [*]":        `c=(gh pr create); "${c[*]}"`,
		"a declared array":             `declare -a c=(gh pr create); "${c[@]}"`,
		"a string variable":            `c='gh pr create'; $c`,
		"a string variable, eval":      `c='gh pr create'; eval $c`,
		"set then all arguments":       `set -- gh pr create; "$@"`,
		"an array of a plain push":     `cmd=(git push origin feat); "${cmd[@]}"`,
		"an array of a push":           `cmd=(git push --no-verify); "${cmd[@]}"`,
		"a run-time word, an api path": `c=(gh api repos/nicodarge/unreviewed/pulls -f head=feat); "${c[@]}"`,
		"a run-time word, a mutation":  `c=(gh api graphql -f query='mutation { createPullRequest(input: {}) { clientMutationId } }'); "${c[@]}"`,
	}, "@unreviewed@", refused, "Refused:")
	runCases(t, fx, map[string]string{
		"an array in a body a shell runs, a call": "bash <<'X'\nc=(gh pr create); \"${c[@]}\"\nX",
		"an array in a body a shell runs, an api": "bash <<'X'\nc=(gh api repos/nicodarge/unreviewed/pulls -f head=feat)\n\"${c[@]}\"\nX",
		"an array of a push in a body":            "bash <<'X'\nc=(git push --no-verify); \"${c[@]}\"\nX",
	}, "@unreviewed@", refused, "Refused:")
	runCases(t, fx, map[string]string{
		"a parameter in a here-string body, the call outside": `gh pr create --fill --body-file - <<< "$B"`,
		"a substitution command word in a body":               "cat <<EOF\n`gh pr create`\nEOF",
		"an api word and a pulls word on other lines":         "echo repos/x/pulls\n$G api repos/x/issues",
	}, "@reviewed@", allowed, "")
	runCases(t, fx, map[string]string{
		"an array of a read":               `cmd=(gh issue list); "${cmd[@]}"`,
		"a string variable of a read":      `c='gh issue list'; $c`,
		"a run-time word, no pull request": `$HOME/bin/tool --flag`,
	}, "@unreviewed@", allowed, "")
}

// A word the command sets is known only while nothing can split or change it: the name IFS or
// PROMPT_COMMAND anywhere in the text, whatever the form, takes every known word away.
func TestKnownWordsStopAtIFS(t *testing.T) {
	fx := bypassFixture(t)
	forms := map[string]string{
		"read":                  `read -r IFS <<< Z`,
		"for":                   `for IFS in Z; do :; done`,
		"printf -v":             `printf -v IFS Z`,
		"mapfile":               `mapfile IFS <<< Z`,
		"let":                   `let IFS=1`,
		"arithmetic command":    `((IFS=1))`,
		"select":                `select IFS in Z; do break; done`,
		"coproc":                `coproc IFS { :; }`,
		"an assignment":         `IFS=Z`,
		"an env prefix":         `IFS=Z true`,
		"a quoted word":         `echo "IFS"`,
		"export":                `export IFS=Z`,
		"PROMPT_COMMAND":        `PROMPT_COMMAND=:`,
		"PROMPT_COMMAND export": `export PROMPT_COMMAND=:`,
		"a name in two parts":   `a=IF; b=S; printf -v $a$b Z`,
		"read of a built name":  `a=IF; b=S; read $a$b <<< Z`,
	}
	cases := map[string]string{}
	for name, form := range forms {
		cases[name+", a pull request"] = "X=prZcreate; " + form + "; gh $X --fill"
		cases[name+", a push"] = "X=aZ--no-verify; " + form + "; git push origin $X"
		cases[name+", a branch"] = "B=feat_--no-verify; " + form + "; git push origin $B"
		cases[name+", a nested string"] = "X=aZ--no-verify; bash -c '" + form + "; git push origin $X'"
	}
	cases["a comment, a pull request"] = "X=prZcreate\n: # IFS\ngh $X --fill"
	cases["a comment, a push"] = "X=aZ--no-verify\n: # IFS\ngit push origin $X"
	runCases(t, fx, cases, "@unreviewed@", refused, "Refused:")
	runCases(t, fx, map[string]string{
		"unset IFS, then a constant branch":     `unset IFS; B=feat; git push origin "$B"`,
		"unset -v IFS":                          `unset -v IFS; B=feat; git push origin "$B"`,
		"unset PROMPT_COMMAND":                  `unset PROMPT_COMMAND; B=feat; git push origin "$B"`,
		"no IFS at all":                         `B=feat; git push origin "$B"`,
		"a word that only holds the letters":    `B=feat; echo IFSX; git push origin "$B"`,
		"a constant read-only subcommand":       `X=issue; gh $X list`,
		"unset IFS, then a constant subcommand": `X=issue; unset IFS; gh $X list`,
	}, "@unreviewed@", allowed, "")
}

// An assignment counts as a constant only when it runs in the shell the command runs in, once.
func TestKnownWordsNeedAStraightLine(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"a subshell":                  `(B=feat); git push origin "$B"`,
		"the background":              `B=feat & git push origin "$B"`,
		"a group in the background":   `{ B=feat; } & git push origin "$B"`,
		"the right side of &&":        `true && B=feat; git push origin "$B"`,
		"the right side of ||":        `false || B=feat; git push origin "$B"`,
		"a condition":                 `[ -n "$Z" ] && B=feat; git push origin "$B"`,
		"an if":                       `if [ -n "$Z" ]; then B=feat; fi; git push origin "$B"`,
		"an else":                     `if [ -n "$Z" ]; then :; else B=feat; fi; git push origin "$B"`,
		"a loop":                      `for i in 1; do B=feat; done; git push origin "$B"`,
		"a while":                     `while false; do B=feat; done; git push origin "$B"`,
		"a case":                      `case $Z in a) B=feat;; esac; git push origin "$B"`,
		"a pipeline stage":            `B=feat | cat; git push origin "$B"`,
		"a substitution":              `echo $(B=feat); git push origin "$B"`,
		"a process substitution":      `cat <(B=feat); git push origin "$B"`,
		"a coprocess":                 `coproc B=feat; git push origin "$B"`,
		"an assignment used in an if": `if [ -n "$Z" ]; then B=feat; git push origin "$B"; fi`,
	}, "@unreviewed@", refused, "Refused:")
	runCases(t, fx, map[string]string{
		"a plain line":             `B=feat; git push origin "$B"`,
		"two lines":                "B=feat\ngit push origin \"$B\"",
		"the left side of &&":      `B=feat && git push origin "$B"`,
		"a group":                  `{ B=feat; }; git push origin "$B"`,
		"a negated assignment":     `! B=feat; git push origin "$B"`,
		"an assignment before if":  `B=feat; if [ -n "$Z" ]; then git push origin "$B"; fi`,
		"an assignment before for": `B=feat; for i in 1; do git push origin "$B"; done`,
	}, "@unreviewed@", allowed, "")
}

// A word that holds `::` can name a transport that runs a program, so a written script followed by it
// is not a plain git call.
func TestWrittenFileThenAnExtTransport(t *testing.T) {
	fx := bypassFixture(t)
	written := "cat > s <<'EOF'\ngh pr create (\nEOF\n"
	runCases(t, fx, map[string]string{
		"fetch a quoted transport":      written + `git fetch 'ext::sh s'`,
		"pull a transport":              written + `git pull ext::sh s`,
		"push a quoted transport":       written + `git push 'ext::sh s'`,
		"add a remote with a transport": written + `git remote add o 'ext::sh s'`,
		"a transport after the options": written + `git fetch --prune 'ext::sh s'`,
		"a transport in the middle":     written + `git add s && git fetch 'ext::sh s'`,
	}, "@unreviewed@", refused, "Refused:")
	runCases(t, fx, map[string]string{
		"fetch":               written + `git fetch origin`,
		"pull":                written + `git pull origin feat`,
		"push":                written + `git push origin feat`,
		"remote add":          written + `git remote add o https://example.com/x.git`,
		"a colon in a branch": written + `git fetch origin refs/heads/feat:refs/remotes/o/feat`,
	}, "@unreviewed@", allowed, "")
}
