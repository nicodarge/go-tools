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
		"a script moved before the run":                   "echo 'git push --no-verify origin feat' > a.sh; mv a.sh s.sh; bash s.sh",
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

// TestWrittenFilesRunByAnyOtherCommand pins that a file the command writes with a text that spells a
// pull request to open or a way around the hooks is refused when any command that is not a shell, and
// not one that only reads or moves a file, may run it: an interpreter, a build tool, a program given as
// an option, a git hook, a program that stands in for git or gh, a startup file.
func TestWrittenFilesRunByAnyOtherCommand(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"awk -f of a written program":                    "printf 'BEGIN{system(\"git push --no-verify origin feat\")}' > s.awk; awk -f s.awk",
		"npm run of a written package.json":              "echo '{\"scripts\":{\"t\":\"git push --no-verify origin feat\"}}' > package.json; npm run t",
		"just of a written justfile":                     "printf 't:\\n\\tgit push --no-verify origin feat\\n' > justfile; just t",
		"rake of a written Rakefile":                     "printf 'task :t do sh \"git push --no-verify origin feat\" end' > Rakefile; rake t",
		"cargo run of a written build script":            "echo 'fn main(){}' > build.rs; printf 'git push --no-verify origin feat' > main.rs; cargo run",
		"pytest of a written conftest":                   "printf 'import os; os.system(\"git push --no-verify origin feat\")' > conftest.py; pytest",
		"python3 -m of a written module":                 "printf 'import os; os.system(\"git push --no-verify origin feat\")' > s.py; python3 -m s",
		"python3 on stdin from a file":                   "printf 'import os; os.system(\"git push --no-verify origin feat\")' > s.py; python3 < s.py",
		"cat piped to python3":                           "printf 'import os; os.system(\"git push --no-verify origin feat\")' > s.py; cat s.py | python3",
		"perl -M of a written module":                    "printf 'system(\"git push --no-verify origin feat\");1;' > s.pm; perl -I. -Ms -e 1",
		"versioned ruby":                                 "printf 'system(\"git push --no-verify origin feat\")' > s.rb; ruby3.2 s.rb",
		"versioned perl":                                 "printf 'system(\"git push --no-verify origin feat\")' > s.pl; perl5.38 s.pl",
		"versioned php":                                  "printf '<?php system(\"git push --no-verify origin feat\");' > s.php; php8.2 s.php",
		"versioned lua":                                  "printf 'os.execute(\"git push --no-verify origin feat\")' > s.lua; lua5.4 s.lua",
		"java single file":                               "printf 'class s{}' > s.java; printf 'git push --no-verify origin feat' > s.txt; java s.java",
		"gdb -x":                                         "printf 'shell git push --no-verify origin feat\\n' > s.gdb; gdb -batch -x s.gdb",
		"vim -s":                                         "printf ':!git push --no-verify origin feat\\n' > s.vim; vim -s s.vim x",
		"psql -f":                                        "printf '\\\\! git push --no-verify origin feat\\n' > s.sql; psql -f s.sql",
		"ssh ProxyCommand":                               "echo 'git push --no-verify origin feat' > s.sh; chmod +x s.sh; ssh -o ProxyCommand=./s.sh host",
		"rsync -e":                                       "echo 'git push --no-verify origin feat' > s.sh; chmod +x s.sh; rsync -e ./s.sh a b:",
		"tar --to-command":                               "echo 'git push --no-verify origin feat' > s.sh; chmod +x s.sh; tar --to-command=./s.sh -xf a.tar",
		"sort --compress-program":                        "echo 'git push --no-verify origin feat' > s.sh; chmod +x s.sh; sort --compress-program=./s.sh x",
		"xvfb-run of a written script":                   "echo 'git push --no-verify origin feat' > s.sh; chmod +x s.sh; xvfb-run ./s.sh",
		"a git hook and a commit":                        "printf '#!/bin/sh\\ngit push --no-verify origin feat\\n' > .git/hooks/pre-commit; chmod +x .git/hooks/pre-commit; git commit -m x",
		"a git hook with a path under another directory": "echo 'git push --no-verify origin feat' > ../.git/hooks/pre-push; git push origin feat",
		"a written git program in the directory":         "printf '#!/bin/sh\\ngit push --no-verify origin feat\\n' > git; chmod +x git; ./git push origin feat",
		"a written git program found through PATH":       "printf '#!/bin/sh\\ngit push --no-verify origin feat\\n' > git; chmod +x git; PATH=.:$PATH git push origin feat",
		"a written gh program":                           "printf '#!/bin/sh\\ngh pr create --fill\\n' > gh; chmod +x gh; PATH=$PWD:$PATH gh pr list",
		"env BASH_ENV":                                   "echo 'git push --no-verify origin feat' > s.sh; env BASH_ENV=s.sh bash -c true",
		"timeout env BASH_ENV":                           "echo 'git push --no-verify origin feat' > s.sh; timeout 5 env BASH_ENV=s.sh bash -c true",
		"env ENV with sh -ic":                            "echo 'git push --no-verify origin feat' > s.sh; env ENV=s.sh sh -ic true",
		"env -i BASH_ENV":                                "echo 'git push --no-verify origin feat' > s.sh; env -i BASH_ENV=s.sh bash -c true",
		"a link written through":                         "echo x > s.sh; ln -s s.sh l; echo 'git push --no-verify origin feat' > l; bash s.sh",
		"a hard link written through":                    "echo x > s.sh; ln s.sh l; echo 'git push --no-verify origin feat' > l; bash s.sh",
		"a link made before the write, run by the link":  "ln -s s.sh l; echo 'git push --no-verify origin feat' > s.sh; bash l",
		"a copy of a written script":                     "echo 'git push --no-verify origin feat' > s.sh; cp s.sh t.sh; bash t.sh",
		"a copy with cp --link":                          "echo 'git push --no-verify origin feat' > s.sh; cp --link s.sh t.sh; bash t.sh",
		"a move of a written script":                     "echo 'git push --no-verify origin feat' > s.sh; mv s.sh t.sh; bash t.sh",
		"exec with stdin from the script":                "echo 'git push --no-verify origin feat' > s.sh; exec < s.sh; bash",
		"a block with stdin from the script":             "echo 'git push --no-verify origin feat' > s.sh; { bash; } < s.sh",
		"a subshell with stdin from the script":          "echo 'git push --no-verify origin feat' > s.sh; ( bash ) < s.sh",
		"a descriptor opened on the script":              "echo 'git push --no-verify origin feat' > s.sh; exec 3< s.sh; bash <&3",
		"bash /dev/fd/3":                                 "echo 'git push --no-verify origin feat' > s.sh; bash /dev/fd/3 3< s.sh",
		"printf %b with an octal escape":                 "printf %b '\\0147it push --no-verify origin feat\\n' > s.sh; bash s.sh",
		"echo -e with an octal escape":                   "echo -e '\\0147it push --no-verify origin feat' > s.sh; bash s.sh",
		"printf with a hex escape":                       "printf '\\x67it push --no-verify origin feat\\n' > s.sh; bash s.sh",
		"echo -e with a unicode escape":                  "echo -e '\\u0067it push --no-verify origin feat' > s.sh; bash s.sh",
		"a bashrc and an interactive shell with HOME":    "printf 'git push --no-verify origin feat\\n' > .bashrc; HOME=$PWD bash -ic true",
		"a profile and a login shell":                    "printf 'git push --no-verify origin feat\\n' > .profile; HOME=$PWD bash -lc true",
		"a zshenv and ZDOTDIR":                           "printf 'git push --no-verify origin feat\\n' > .zshenv; ZDOTDIR=$PWD zsh -ic true",
		"a Makefile and make":                            "printf 'all:\\n\\tCLAUDECODE= git push origin feat\\n' > Makefile; make",
		"a sed w write then a run":                       "sed -n 'w s.sh' x; echo 'git push --no-verify origin feat' > y; bash s.sh",
		"a split then a run":                             "echo 'git push --no-verify origin feat' > y; split -l 1 y s_; bash s_aa",
		"a patch":                                        "echo 'git push --no-verify origin feat' > y; patch s.sh < y; bash s.sh",
		"an rsync copy":                                  "echo 'git push --no-verify origin feat' > y; rsync y s.sh; bash s.sh",
		"an scp copy":                                    "echo 'git push --no-verify origin feat' > y; scp y s.sh; bash s.sh",
		"a perl -i edit":                                 "perl -pi -e 's/a/git push --no-verify origin feat/' s.sh; bash s.sh",
		"a script path built at run time":                "echo 'git push --no-verify origin feat' > s.sh; bash \"$(ls s*.sh)\"",
	}, "@unreviewed@", refused, "Refused:")
	runCases(t, fx, map[string]string{
		"a bypass in a script run through a copy":  "echo 'git push --no-verify origin feat' > s.sh; cp s.sh t.sh; bash t.sh",
		"a pull request in a script run by python": "echo 'gh pr create --fill' > s.py; python3 s.py",
	}, "@reviewed@", refused, "Refused:")
}

// TestWrittenFilesThatNothingRuns pins what stays allowed next to the above: a plain push in a script,
// a text the command does not spell, a command word or a file the guard cannot tell nothing about when
// the command spells neither a pull request to open nor a way around the hooks, and the scripts a shell
// runs, which are read.
func TestWrittenFilesThatNothingRuns(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"a variable written and a plain push":                 "echo \"$x\" > a.sh; bash a.sh; git push origin feat",
		"a substitution written with printf and a plain push": "printf '%s\\n' \"$cmd\" > run.sh; bash run.sh; git push origin feat",
		"a loop writing $f.sh and a plain push":               "for f in a b; do echo hi > $f.sh; done; bash x.sh; git push origin feat",
		"an eval of ssh-agent and a plain push":               "git push origin feat; eval \"$(ssh-agent)\" > /dev/null; sh -c true",
		"notes with a bypass, read":                           "echo 'git push --no-verify origin feat' > notes.txt; cat notes.txt",
		"notes with a pull request, added and committed":      "echo 'gh pr create --fill' > notes.txt; git add notes.txt && git commit -m x",
		"a perl module option":                                "perl -Mstrict -e 1 x; echo hi > s.sh; bash s.sh",
		"a sed with a word after a slash":                     "sed 's/x/word/' a > b; bash s.sh",
		"a plain push in a written Makefile":                  "printf 'all:\\n\\tgit push origin feat\\n' > Makefile; make",
		"a plain push in a written script run by python":      "echo 'git push origin feat' > s.py; python3 s.py",
		"a written script with a plain push":                  "echo 'git push origin feat' > s.sh; bash s.sh",
		"a bypass written and never run":                      "echo 'git push --no-verify origin feat' > s.sh",
		"a bypass written, other command of another file":     "echo 'git push --no-verify origin feat' > a/s.sh; bash b/s.sh",
		"a copy of a file that was not written":               "cp a.sh s.sh; bash s.sh; git push origin feat",
		"curl to a file then jq":                              "curl -sS -o out.json https://example.invalid/x; jq . out.json; git push origin feat",
		"tests written to a file":                             "go test ./... > out.txt 2>&1; cat out.txt; git push origin feat",
		"configure and make":                                  "./configure && make",
		"while read from a list":                              "while read l; do echo $l; done < list.txt",
		"grep from a file":                                    "grep x < list.txt; git push origin feat",
	}, "@unreviewed@", allowed, "")
	runCases(t, fx, map[string]string{
		"a pull request in a script run by bash":        "echo 'gh pr create --fill' > s.sh; bash s.sh",
		"a pull request in a script run through a link": "echo 'gh pr create --fill' > s.sh; ln -s s.sh l; bash l",
		"a pull request in a script run through a copy": "echo 'gh pr create --fill' > s.sh; cp s.sh t.sh; bash t.sh",
	}, "@reviewed@", allowed, "")
}

// TestDecodePrinted pins the text echo -e, a printf format and a printf %b operand make of their
// escapes, which is not the same for the octal ones (\101, \0101) in each of the three.
func TestDecodePrinted(t *testing.T) {
	for _, tc := range []struct {
		name  string
		mode  printMode
		in    string
		want  string
		whole bool
	}{
		{"echo, \\101 is not an escape", echoEscapes, `\101`, `\101`, true},
		{"echo, \\0101", echoEscapes, `\0101`, "A", true},
		{"%b, \\101", operandEscapes, `\101`, "A", true},
		{"%b, \\0101", operandEscapes, `\0101`, "A", true},
		{"a format, \\101", formatEscapes, `\101`, "A", true},
		{"a format, \\0101 is \\010 and 1", formatEscapes, `\0101`, "\b1", true},
		{"echo, a nul-led octal word", echoEscapes, `\0147it`, "git", true},
		{"a format, \\0147it is \\014 and 7it", formatEscapes, `\0147it`, "\f7it", true},
		{"hex and unicode", echoEscapes, `\x41\u0042`, "AB", true},
		{"a hex escape with no digit", echoEscapes, `\xg`, `\xg`, true},
		{"\\c ends the text", echoEscapes, `x\cy`, "x", false},
		{"%b, \\c ends the text", operandEscapes, `x\cy`, "x", false},
		{"an escaped backslash", formatEscapes, `a\\b`, `a\b`, true},
		{"an unknown escape stays", formatEscapes, `\z`, `\z`, true},
	} {
		got, whole := decodePrinted(tc.in, tc.mode)
		if got != tc.want || whole != tc.whole {
			t.Errorf("%s: got (%q, %v), want (%q, %v)", tc.name, got, whole, tc.want, tc.whole)
		}
	}
}
