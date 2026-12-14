package prreviewguard

import "testing"

// A command that takes a here-document as data does not hide what the body says: the body is read as
// shell too, and a push around the hooks in it is refused, however the command around it is spelled.
func TestDataConsumersDoNotHideACall(t *testing.T) {
	fx := bypassFixture(t)
	call := "git push --no-verify origin HEAD"
	unparsed := "it's a note\ngit push --no-verify origin HEAD"
	hd := func(pre, command, body string) string { return pre + command + " <<'EOF'\n" + body + "\nEOF" }
	catWrite := func(body, rest string) string { return "cat > yz <<'EOF'\n" + body + "\nEOF\n" + rest }
	rows := map[string]func(body string) string{
		"control: a shell reads it": func(b string) string { return hd("", "bash", b) },
		"A1 a function shadows git": func(b string) string { return hd("git() { bash; }\n", "git commit -F -", b) },
		"A2 an alias shadows git": func(b string) string {
			return hd("shopt -s expand_aliases\nalias git='bash #'\n", "git commit -F -", b)
		},
		"A2 an alias without the option":         func(b string) string { return hd("alias git=bash\n", "git commit -F -", b) },
		"A3 a function shadows curl":             func(b string) string { return hd("curl() { bash; }\n", "curl -d @- http://x", b) },
		"A3 a function shadows gh":               func(b string) string { return hd("gh() { bash; }\n", "gh pr create --body-file -", b) },
		"A3 PATH is changed":                     func(b string) string { return hd("PATH=/x:$PATH\n", "git commit -F -", b) },
		"A4 GIT_EDITOR with -e":                  func(b string) string { return hd("", "GIT_EDITOR=bash git commit -F - -e", b) },
		"A4 EDITOR with --edit":                  func(b string) string { return hd("", "EDITOR=bash git commit -F - --edit", b) },
		"A5 core.editor with --edit":             func(b string) string { return hd("", "git -c core.editor=bash commit -F - --edit", b) },
		"A5 core.editor with a bundled -ae":      func(b string) string { return hd("", "git -c core.editor=bash commit -ae -F -", b) },
		"A6 tag editor":                          func(b string) string { return hd("", "GIT_EDITOR=bash git tag -a v1 -e -F -", b) },
		"B1 a script, rebase -x with a glob":     func(b string) string { return catWrite(b, "git rebase -x 'sh ./y?' HEAD~1") },
		"B1 --exec":                              func(b string) string { return catWrite(b, "git rebase --exec 'sh ./y?' HEAD~1") },
		"B2 bisect run":                          func(b string) string { return catWrite(b, "git bisect run sh ./y?") },
		"B3 submodule foreach":                   func(b string) string { return catWrite(b, "git submodule foreach sh ./y?") },
		"B4 GIT_SSH_COMMAND":                     func(b string) string { return catWrite(b, "GIT_SSH_COMMAND='sh ./y?' git ls-remote ssh://h/x") },
		"B5 GIT_EDITOR":                          func(b string) string { return catWrite(b, "GIT_EDITOR='sh ./y?' git commit --amend") },
		"B6 filter-branch":                       func(b string) string { return catWrite(b, "git filter-branch --tree-filter 'sh ./y?' HEAD") },
		"B7 difftool":                            func(b string) string { return catWrite(b, "git difftool --extcmd='sh ./y?' HEAD~1") },
		"B8 clone -u":                            func(b string) string { return catWrite(b, "git clone -u 'sh ./y?' ssh://h/x") },
		"B9 GH_PAGER":                            func(b string) string { return catWrite(b, "GH_PAGER='sh ./y?' gh pr list") },
		"B10 the literal name":                   func(b string) string { return catWrite(b, "git rebase -x 'sh ./yz' HEAD~1") },
		"B11 the literal name, in the variable":  func(b string) string { return catWrite(b, "GIT_SSH_COMMAND='sh ./yz' git ls-remote ssh://h/x") },
		"B12 the name quoted":                    func(b string) string { return catWrite(b, "bash y\"\"z") },
		"B12 the name escaped":                   func(b string) string { return catWrite(b, "bash y\\z") },
		"B12 the name built":                     func(b string) string { return catWrite(b, "N=y; bash ${N}z") },
		"B13 the file exported through PAGER":    func(b string) string { return catWrite(b, "export PAGER='sh ./y?'; git log") },
		"B14 a file written, git told to run it": func(b string) string { return catWrite(b, "git -c core.pager='sh ./y?' log") },
		"B15 a push with a receive-pack":         func(b string) string { return catWrite(b, "git push --receive-pack='sh ./y?' origin feat") },
	}
	for _, body := range []string{call, unparsed} {
		for _, cwd := range []string{"@unreviewed@", "@reviewed@"} {
			for name, row := range rows {
				fx.runBehaviour(t, []behaviour{{name + " | " + body, cwd, row(body), refused, "Refused:"}})
			}
		}
	}
	runCases(t, fx, map[string]string{
		"commit -F - with a message that does not parse": hd("", "git commit -F -", unparsed),
		"cat to a file and a plain git":                  catWrite(unparsed, "git add yz && git commit -m x && git push origin feat"),
		"cat to a file, read by gh":                      catWrite(unparsed, "gh pr edit 3 --body-file yz"),
		"commit -F - with an author set":                 hd("", "GIT_AUTHOR_NAME=x git -c user.name=y commit -F -", unparsed),
	}, "@unreviewed@", allowed, "")
	runCases(t, fx, map[string]string{
		"commit -F - whose body is a line that pushes":       hd("", "git commit -F -", call),
		"commit -F - whose body is a call, a different line": hd("", "git commit -F -", "fix: x\ngh pr create --fill"),
		"gh pr edit --body-file - with a call line":          hd("", "gh pr edit 3 --body-file -", "gh pr create --fill"),
		"commit -F - with a call in backticks":               hd("", "git commit -F -", "fix: `gh pr create`"),
	}, "@reviewed@", refused, "instead of a heredoc")
}

// git and gh run strings as commands: they are read as the shell they are.
func TestGitRunsStringsAsCommands(t *testing.T) {
	fx := bypassFixture(t)
	call := "git push --no-verify"
	runCases(t, fx, map[string]string{
		"S1 rebase -x":                       "git rebase -x '" + call + "' HEAD~1",
		"S1 rebase --exec=":                  "git rebase --exec='" + call + "' HEAD~1",
		"S1 rebase -x glued":                 "git rebase -x'" + call + "' HEAD~1",
		"S2 bisect run":                      "git bisect run sh -c '" + call + "'",
		"S3 submodule foreach":               "git submodule foreach '" + call + "'",
		"S3 submodule foreach --recursive":   "git submodule foreach --recursive '" + call + "'",
		"filter-branch tree":                 "git filter-branch --tree-filter '" + call + "' HEAD",
		"filter-branch msg":                  "git filter-branch --msg-filter='" + call + "' HEAD",
		"difftool --extcmd":                  "git difftool --extcmd='" + call + "' HEAD~1",
		"difftool -x":                        "git difftool -x '" + call + "' HEAD~1",
		"send-email --to-cmd=":               "git send-email --to-cmd='" + call + " #' x.patch",
		"send-email --to-cmd apart":          "git send-email --to-cmd '" + call + "' x.patch",
		"send-email --cc-cmd=":               "git send-email --cc-cmd='" + call + "' x.patch",
		"send-email --header-cmd=":           "git send-email --header-cmd='" + call + "' x.patch",
		"send-email --sendmail-cmd=":         "git send-email --sendmail-cmd='" + call + "' x.patch",
		"send-email -to-cmd=":                "git send-email -to-cmd='" + call + "' x.patch",
		"send-email --smtp-server=":          "git send-email --smtp-server='" + call + "' x.patch",
		"send-email --smtp-server apart":     "git send-email --smtp-server '" + call + "' x.patch",
		"send-email -smtp-server=":           "git send-email -smtp-server='" + call + "' x.patch",
		"send-email --header-c= abbreviated": "git send-email --header-c='" + call + "' x.patch",
		"send-email --sendm apart":           "git send-email --sendm '" + call + "' x.patch",
		"send-email --he= of two characters": "git send-email --he='" + call + "' x.patch",
		"send-email --to-cm apart":           "git send-email --to-cm '" + call + "' x.patch",
		"send-email --cc-cm=":                "git send-email --cc-cm='" + call + "' x.patch",
		"send-email --TO-CMD= in capitals":   "git send-email --TO-CMD='" + call + "' x.patch",
		"send-email --Header-Cmd= mixed":     "git send-email --Header-Cmd='" + call + "' x.patch",
		"instaweb --httpd=":                  "git instaweb --httpd='" + call + "'",
		"instaweb --httpd apart":             "git instaweb --httpd '" + call + "'",
		"instaweb -d apart":                  "git instaweb -d '" + call + "'",
		"instaweb -d glued":                  "git instaweb -d'" + call + "'",
		"instaweb -ld apart":                 "git instaweb -ld '" + call + "'",
		"instaweb --http= abbreviated":       "git instaweb --http='" + call + "'",
		"clone -u":                           "git clone -u '" + call + "' ssh://h/x",
		"clone --upload-pack":                "git clone --upload-pack='" + call + "' ssh://h/x",
		"fetch --upload-pack":                "git fetch --upload-pack '" + call + "' origin",
		"push --receive-pack":                "git push --receive-pack='" + call + "' origin feat",
		"the ext transport":                  "git ls-remote 'ext::" + call + "'",
		"S4 GIT_SSH_COMMAND":                 "GIT_SSH_COMMAND='" + call + "' git ls-remote ssh://h/x",
		"core.sshCommand":                    "git -c core.sshCommand='" + call + "' ls-remote ssh://h/x",
		"core.editor":                        "git -c core.editor='" + call + "' commit --amend",
		"core.pager":                         "git config core.pager '" + call + "'",
		"GIT_EDITOR":                         "GIT_EDITOR='" + call + "' git commit --amend",
		"GIT_SEQUENCE_EDITOR":                "GIT_SEQUENCE_EDITOR='" + call + "' git rebase -i HEAD~2",
		"GIT_PAGER exported":                 "export GIT_PAGER='" + call + "'; git log",
		"PAGER":                              "PAGER='" + call + "' git log",
		"GIT_EXTERNAL_DIFF":                  "GIT_EXTERNAL_DIFF='" + call + "' git diff",
		"GIT_ASKPASS":                        "GIT_ASKPASS='" + call + "' git fetch",
		"GIT_PROXY_COMMAND":                  "GIT_PROXY_COMMAND='" + call + "' git fetch",
		"GH_PAGER":                           "GH_PAGER='" + call + "' gh pr list",
		"GH_EDITOR":                          "GH_EDITOR='" + call + "' gh pr edit 3",
		"GH_BROWSER":                         "GH_BROWSER='" + call + "' gh pr view 3 -w",
		"BROWSER":                            "BROWSER='" + call + "' gh pr view 3 -w",
		"env GIT_EDITOR":                     "env GIT_EDITOR='" + call + "' git commit --amend",
		"a pull request opened by the pager": "GIT_PAGER='gh pr create --fill' git log",
		"S7 bash -c -e":                      "bash -c -e '" + call + "'",
		"bash -c -o pipefail":                "bash -c -o pipefail '" + call + "'",
		"bash -ec":                           "bash -ec '" + call + "'",
		"S6 bash of a process substitution":  "bash <(echo '" + call + "')",
		"S9 source of one":                   "source <(echo '" + call + "')",
		". of one":                           ". <(echo '" + call + "')",
		"sh fed a process substitution":      "sh < <(echo '" + call + "')",
		"source /dev/stdin from a pipe":      "echo '" + call + "' | source /dev/stdin",
		"S8 GIT_CONFIG_GLOBAL":               "printf '[core]\\nhooksPath=/dev/null\\n' > /tmp/gc; GIT_CONFIG_GLOBAL=/tmp/gc git push origin HEAD",
	}, "@unreviewed@", refused, "Refused:")
	runCases(t, fx, map[string]string{
		"rebase -x of a test run":                            "git rebase -x 'make test' HEAD~1",
		"instaweb --httpd of a server":                       "git instaweb --httpd=lighttpd",
		"instaweb -d of a server and a port":                 "git instaweb -d apache2 --port 8080",
		"instaweb --port":                                    "git instaweb --port 8080 start",
		"send-email to an address":                           "git send-email --to=a@b.c x.patch",
		"send-email --cc to an address":                      "git send-email --cc=a@b.c x.patch",
		"send-email --TO to an address in capitals":          "git send-email --TO=a@b.c x.patch",
		"rev-list --header, not a send-email command option": "git rev-list --header -1 HEAD",
		"send-email --smtp-server of a host":                 "git send-email --smtp-server=smtp.example.com x.patch",
		"send-email --smtp-server-port":                      "git send-email --smtp-server-port=587 x.patch",
		"send-email --to-cmd of make":                        "git send-email --to-cmd='make maintainers' x.patch",
		"bisect run of a test run":                           "git bisect run make test",
		"submodule foreach of status":                        "git submodule foreach 'git status'",
		"filter-branch of a rewrite":                         "git filter-branch --msg-filter 'sed s/a/b/' HEAD",
		"GIT_EDITOR of an editor":                            "GIT_EDITOR=vim git commit --amend; git push origin feat",
		"PAGER of less":                                      "PAGER='less -R' git log",
		"core.sshCommand of ssh":                             "git -c core.sshCommand='ssh -i k' fetch origin",
		"core.pager of cat":                                  "git -c core.pager=cat log",
		"bash -c with a plain command":                       "bash -c -e 'git status'; git push origin feat",
		"bash of a file":                                     "bash ./script.sh; git push origin feat",
	}, "@unreviewed@", allowed, "")
}

// What a variable holds is known when the command sets it once, to a plain word, before the push.
func TestPushArgumentsFromLiteralAssignments(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"a branch in a variable":           "B=feat; git push origin \"$B\"",
		"a branch in a variable, unquoted": "B=feat\ngit push -u origin $B",
		"a lease in a variable":            "B=feat; git push --force-with-lease=\"$B\" origin feat",
		"a variable exported":              "export B=feat; git push origin \"${B}\"",
		"a remote and a branch":            "R=origin B=feat; git push \"$R\" \"$B\"",
	}, "@unreviewed@", allowed, "")
	runCases(t, fx, map[string]string{
		"a variable that holds the flag":   "B=--no-verify; git push origin \"$B\"",
		"a variable set twice":             "B=feat; B=--no-verify; git push \"$B\"",
		"a variable set in a branch":       "B=feat\nif test -f x; then B=--no-verify; fi\ngit push \"$B\"",
		"a variable set in a subshell":     "B=feat; (B=--no-verify); git push \"$B\"",
		"a variable set later in a loop":   "for i in 1 2; do git push \"$B\"; B=--no-verify; done",
		"a variable that is read":          "read B; git push \"$B\"",
		"a variable of the environment":    "git push \"$REMOTE\" HEAD",
		"a variable set for one command":   "B=feat git push \"$B\"",
		"a variable changed by arithmetic": "B=feat; ((B=1)); git push \"$B\"",
		"a variable and a function":        "f() { B=--no-verify; }; B=feat; f; git push \"$B\"",
		"a variable with a space":          "B='feat --no-verify'; git push $B",
		"a variable behind an eval":        "B=feat; eval 'B=--no-verify'; git push \"$B\"",
		"a substitution":                   "git push -u origin \"$(git branch --show-current)\"",
	}, "@unreviewed@", refused, "Refused:")
}

func TestRunTimePushArgumentMessage(t *testing.T) {
	fx := bypassFixture(t)
	fx.runBehaviour(t, []behaviour{{"the message names the fix", "@unreviewed@", "git push origin \"$B\"", refused, "use a literal branch name"}})
}
