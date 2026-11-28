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
	}, "@unreviewed@", refused, "Refused:")
	runCases(t, fx, map[string]string{
		"a bang that lists files":          hd("psql", `\! ls -l`),
		"a bang with a plain git":          hd("psql", `\! git status`),
		"a bang with a plain push":         hd("psql", `\! git push origin feat`),
		"system with a plain git":          hd("mysql", "system git log --oneline"),
		"sqlite3 .shell with a plain gh":   hd("sqlite3", ".shell gh pr list"),
		"a query that mentions the escape": hd("psql", "-- note: \\! git push --no-verify disabled"),
		"prose with the word system":       hd("cat", "the system uses git push --no-verify in a sentence"),
		"a bang that is a negation":        hd("psql", "select 1;\n! false"),
		"ed bang with a plain command":     hd("ed", "!date"),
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
		"the standard cat form":                  standard(bullets),
		"gh pr edit --body-file - with bullets":  hd("gh pr edit 3 --body-file - ", bullets),
		"gh issue create --body-file - bullets":  hd("gh issue create --title t --body-file - ", bullets),
		"a bullet, then an apostrophe":           hd("git commit -F - ", "fix: it's\n\n* refuse gh pr create"),
		"a bullet in a heredoc fed to cat":       hd("cat ", "* refuse gh pr create"),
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
	}, "@unreviewed@", refused, "Refused:")
}

// A run-time gh subcommand is refused only in a command that spells a pull request or an api call.
func TestRunTimeGhSubcommandNeedsAMention(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"a loop over read-only subcommands": `for c in "pr list" "issue list"; do gh $c; done`,
		"gh $X":                             `gh $X`,
		"gh $X create":                      `gh $X create`,
		"gh $X list, with a flag":           `gh $X list --json number`,
		"a subcommand from a substitution":  `gh $(echo issue) list`,
		"gh $X after a push":                `git push origin feat; gh $X`,
		"gh $X under xargs":                 `echo issue | xargs gh $X`,
		"gh $X in a function":               `f() { gh $1 list; }; f issue`,
		"gh $X in bash -c":                  `bash -c 'gh $X'`,
		"a variable that holds api":         `X=api; gh $X repos/nicodarge/unreviewed/issues -f body=x`,
	}, "@unreviewed@", allowed, "")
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
	}, "@unreviewed@", refused, "Refused:")
}
