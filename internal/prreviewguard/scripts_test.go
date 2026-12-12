package prreviewguard

import "testing"

// TestWrittenScriptsAreRead pins the commands that write a script file and run it: a pull request to
// open or a way around the hooks in the text they write is refused, as it is when it is spelled in the
// command itself, whatever the shell, the wrapper or the spelling of the path that runs it.
func TestWrittenScriptsAreRead(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"echo then bash":                                  "echo 'git push --no-verify origin feat' > s.sh; bash s.sh",
		"echo appended then sh":                           "echo 'git push --no-verify origin feat' >> s.sh; sh s.sh",
		"echo then chmod and run":                         "echo 'git push --no-verify origin feat' > s.sh; chmod +x s.sh && ./s.sh",
		"printf then bash":                                "printf '%s\\n' 'git push --no-verify origin feat' > s.sh; bash s.sh",
		"printf format then bash":                         "printf 'git push %s origin feat\\n' --no-verify > s.sh; bash s.sh",
		"tee here-string then bash":                       "tee s.sh <<< 'git push --no-verify origin feat'; bash s.sh",
		"echo piped to tee then bash":                     "echo 'git push --no-verify origin feat' | tee s.sh; bash s.sh",
		"echo piped to sudo tee then bash":                "echo 'git push --no-verify origin feat' | sudo tee s.sh >/dev/null; bash s.sh",
		"cat here-document then bash":                     "cat > s.sh <<'EOF'\ngit push --no-verify origin feat\nEOF\nbash s.sh",
		"script split over two writes":                    "echo 'git push --no-\\' > s.sh; echo 'verify origin feat' >> s.sh; bash s.sh",
		"CLAUDECODE cleared in the script":                "echo 'CLAUDECODE= git push origin feat' > s.sh; bash s.sh",
		"CLAUDECODE cleared by the run":                   "echo 'git push origin feat' > s.sh; CLAUDECODE= bash s.sh",
		"GIT_CONFIG_PARAMETERS set by the run":            "echo 'git push origin feat' > s.sh; GIT_CONFIG_PARAMETERS=\"'core.hookspath=/dev/null'\" bash s.sh",
		"core.hooksPath in the script":                    "echo 'git -c core.hooksPath=/dev/null push origin feat' > s.sh; bash s.sh",
		"an argument built at run time":                   "echo 'git push $F origin feat' > s.sh; bash s.sh",
		"a run before the write, in a background command": "bash s.sh & echo 'git push --no-verify origin feat' > s.sh; wait",
		"a run in a loop that writes after it":            "for i in 1 2; do bash s.sh; echo 'git push --no-verify origin feat' > s.sh; done",
		"a run behind timeout":                            "echo 'git push --no-verify origin feat' > s.sh; timeout 5 bash s.sh",
		"a run behind env":                                "echo 'git push --no-verify origin feat' > s.sh; env FOO=1 bash s.sh",
		"a run behind sudo":                               "echo 'git push --no-verify origin feat' > s.sh; sudo -u root bash s.sh",
		"a run behind nohup and exec":                     "echo 'git push --no-verify origin feat' > s.sh; exec nohup ./s.sh",
		"a run behind systemd-run":                        "echo 'git push --no-verify origin feat' > s.sh; systemd-run --user --scope -p MemoryMax=2G bash s.sh",
		"a run of a path with a directory":                "mkdir -p d; echo 'git push --no-verify origin feat' > d/s.sh; bash d/s.sh",
		"a run after a cd to the directory":               "mkdir -p d; echo 'git push --no-verify origin feat' > d/s.sh; cd d && bash s.sh",
		"a run of ./ and the bare name":                   "echo 'git push --no-verify origin feat' > ./s.sh; bash s.sh",
		"a run of a quoted name":                          "echo 'git push --no-verify origin feat' > 's.sh'; bash \"s.sh\"",
		"a run of a name built at run time":               "echo 'git push --no-verify origin feat' > s.sh; F=s.sh; bash \"$F\"",
		"a write to a name built at run time":             "echo 'git push --no-verify origin feat' > \"$F\"; bash s.sh",
		"a run of a glob":                                 "echo 'git push --no-verify origin feat' > s.sh; bash s.s*",
		"a run through find -exec":                        "echo 'git push --no-verify origin feat' > s.sh; find . -name s.sh -exec bash {} \\;",
		"a run in a subshell and a condition":             "echo 'git push --no-verify origin feat' > s.sh; true && ( bash s.sh )",
		"a run in bash -c":                                "echo 'git push --no-verify origin feat' > s.sh; bash -c 'bash s.sh'",
		"a run of bash -c of a substituted cat":           "echo 'git push --no-verify origin feat' > s.sh; bash -c \"$(< s.sh)\"",
		"a shell reading the file on its standard input":  "echo 'git push --no-verify origin feat' > s.sh; bash < s.sh",
		"a shell reading the file as /dev/stdin":          "echo 'git push --no-verify origin feat' > s.sh; bash /dev/stdin < s.sh",
		"a busybox shell":                                 "echo 'git push --no-verify origin feat' > s.sh; busybox sh s.sh",
		"a script that does not parse after a bypass":     "printf 'git push --no-verify origin feat\\nif then fi\\n' > s.sh; bash s.sh",
		"a script written inside bash -c":                 "bash -c \"echo 'git push --no-verify origin feat' > s.sh\"; bash s.sh",
		"a script written and run inside bash -c":         "bash -c \"echo 'git push --no-verify origin feat' > s.sh; bash s.sh\"",
		"a script written inside a here-document body":    "bash <<'OUTER'\necho 'git push --no-verify origin feat' > s.sh\nbash s.sh\nOUTER",
		"a script that writes and runs another":           "echo \"echo 'git push --no-verify origin feat' > t.sh; bash t.sh\" > s.sh; bash s.sh",
	}, "@unreviewed@", refused, "Refused:")
	runCases(t, fx, map[string]string{
		"a call to open a pull request":                             "echo 'gh pr create --fill' > s.sh; bash s.sh",
		"an api call that opens a pull request":                     "echo 'gh api repos/nicodarge/unreviewed/pulls -f head=feat -f title=t -f base=production' > s.sh; bash s.sh",
		"a script that opens a pull request in an unreviewed clone": "echo 'gh pr create --fill' > s.sh; bash s.sh",
	}, "@unreviewed@", refused, "no pr-reviewer verdict")
	runCases(t, fx, map[string]string{
		"a bypass in a script, in a reviewed clone":             "echo 'git push --no-verify origin feat' > s.sh; bash s.sh",
		"an unknown text next to a call opening a pull request": "cp a.sh s.sh; bash s.sh; gh pr create --fill",
	}, "@reviewed@", refused, "Refused:")
}

// TestWrittenScriptsWithAnUnknownText pins that a file whose text the hook cannot read (copied, downloaded,
// built from a variable, edited in place, written by dd) is refused when it is run in a command that
// spells a pull request to open or a way around the hooks, and not otherwise.
func TestWrittenScriptsWithAnUnknownText(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"echo then dot":    "echo 'git push --no-verify origin feat' > s.sh; . s.sh",
		"echo then source": "echo 'git push --no-verify origin feat' > s.sh; source s.sh",
		"a script that changes CLAUDECODE, sourced, then a push": "echo 'unset CLAUDECODE' > s.sh; . s.sh; git push origin feat",
		"a script with an argument built at run time, sourced":   "echo 'git push $F origin feat' > s.sh; . s.sh",
		"a run in a function called after the write":             "f() { bash s.sh; }; echo 'git push --no-verify origin feat' > s.sh; f",
		"a write in a function called after the run":             "f() { echo 'git push --no-verify origin feat' > s.sh; }; bash s.sh & f; wait",
		"a run of eval of a substituted cat":                     "echo 'git push --no-verify origin feat' > s.sh; eval \"$(cat s.sh)\"",
		"a sourced /dev/stdin":                                   "echo 'git push --no-verify origin feat' > s.sh; . /dev/stdin < s.sh",
		"a script moved before the run":                          "echo 'git push --no-verify origin feat' > a.sh; mv a.sh s.sh; bash s.sh",
		"a script copied before the run":                         "cp a.sh s.sh; bash s.sh; git push --no-verify origin feat",
		"an unknown text with a bypass in the command":           "cp a.sh s.sh; bash s.sh # git push --no-verify",
		"an unknown text from curl, opening a pull request":      "curl -sS -o s.sh https://example.invalid/s.sh; bash s.sh; gh pr create --fill",
		"an unknown text from a command, opening a pull request": "git show HEAD:s.sh > s.sh; bash s.sh; gh pr create --fill",
		"an unknown text from a variable":                        "C='gh pr create --fill'; echo \"$C\" > s.sh; bash s.sh",
		"an unknown text from sed -i":                            "echo 'true' > s.sh; sed -i 's/true/git push --no-verify/' s.sh; bash s.sh",
		"an unknown text from dd":                                "echo \"$X\" | dd of=s.sh 2>/dev/null; bash s.sh; git push --no-verify",
		"an unknown text with a push argument built at run time": "cp a.sh s.sh; bash s.sh; git push $F origin feat",
		"a script written by exec redirection":                   "exec > s.sh; echo 'git push --no-verify origin feat'; exec >&-; bash s.sh",
	}, "@unreviewed@", refused, "writes with a text the hook cannot read")
	runCases(t, fx, map[string]string{
		"a Makefile with a bypass":      "printf 'all:\\n\\tgit push --no-verify origin feat\\n' > Makefile; make",
		"make -f with a bypass":         "printf 'all:\\n\\tgit push --no-verify origin feat\\n' > m.mk; make -f m.mk",
		"a python script with a bypass": "echo 'import os; os.system(\"git push --no-verify origin feat\")' > s.py; python3 s.py",
	}, "@unreviewed@", refused, "program of another language")
}

// TestWrittenScriptsAreJudgedWhereTheyRun pins that the calls in a script are judged as the same calls in
// the command are: in a clone with a clean verdict a script that opens a pull request passes, and outside
// a nicodarge clone a script that skips the hooks does.
func TestWrittenScriptsAreJudgedWhereTheyRun(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"a script that opens a pull request in a clone with a clean verdict": "echo 'gh pr create --fill' > s.sh; bash s.sh",
	}, "@reviewed@", allowed, "")
	runCases(t, fx, map[string]string{
		"a bypass in a script outside a nicodarge clone":                       "echo 'git push --no-verify origin feat' > s.sh; bash s.sh",
		"a call opening a pull request, in a script outside a nicodarge clone": "echo 'gh pr create --fill' > s.sh; bash s.sh",
	}, "@foreign@", allowed, "")
}

// TestWrittenScriptsKeepEverydayCommands pins the commands that write a file and run another, or read the
// file they wrote, which stay allowed.
func TestWrittenScriptsKeepEverydayCommands(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"a plain push in a script":                                                  "echo 'git push origin feat' > s.sh; bash s.sh",
		"a benign script":                                                           "echo hello > s.sh; bash s.sh",
		"a script that is written and read":                                         "echo 'git push --no-verify' > notes.txt; cat notes.txt",
		"a note about the flag, written and shown":                                  "echo 'use --no-verify sparingly' > notes.md; cat notes.md",
		"a note about opening a pull request, written and committed":                "echo 'run gh pr create later' > notes.md; git add notes.md",
		"a script written and another run":                                          "echo 'git push --no-verify' > notes.txt; bash scripts/test.sh",
		"a run of a script that is not written":                                     "bash scripts/test.sh",
		"configure and make":                                                        "./configure && make",
		"a test run written to a file":                                              "go test ./... > out.txt",
		"a test run written to a file and shown":                                    "go test ./... > out.txt 2>&1; cat out.txt; git push origin feat",
		"a write and a read":                                                        "echo x > f; cat f",
		"a log written, a script run":                                               "go build ./... > build.log 2>&1; bash scripts/check.sh; git push origin feat",
		"an unknown text with nothing to judge":                                     "curl -sS -o s.sh https://example.invalid/s.sh; bash s.sh",
		"a copy with nothing to judge":                                              "cp a.sh s.sh; bash s.sh; git push origin feat",
		"a commit message that mentions the flag, a copy and a run of another path": "git commit -m 'docs: --no-verify' && cp a.txt b.txt && ./run.sh",
		"a script written in another directory":                                     "echo 'git push --no-verify' > a/s.sh; bash b/s.sh",
		"a script written with a bypass, never run":                                 "echo 'git push --no-verify origin feat' > s.sh",
		"a script written with a bypass, then read by grep":                         "echo 'git push --no-verify origin feat' > s.sh; grep verify s.sh",
	}, "@unreviewed@", allowed, "")
}
