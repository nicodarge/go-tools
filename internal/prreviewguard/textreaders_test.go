package prreviewguard

import (
	"os"
	"path/filepath"
	"testing"
)

// The bodies do not parse as shell, so a case is allowed only when its command takes the body as data.
// Every command ends in a pull request that the clone the cases run in has a verdict for, which is what
// makes the guard read the whole command.
const (
	pyBody    = "print({\"it's\": [1, (2)]})"
	rubyBody  = "puts({\"it's\" => [1, (2)]})"
	perlBody  = "print(\"it's\", [1, (2)]);"
	jsBody    = "console.log({\"it's\": [1, (2)]})"
	jsonBody  = "{\"a\": [(1}"
	proseBody = "it's (x) [y]"
	openAfter = "\ngh pr create --fill"
)

// dd is a here-document with a quoted delimiter whose operator line goes on with tail.
func dd(prefix, tail, body string) string {
	return prefix + " <<'EOF'" + tail + "\n" + body + "\nEOF"
}

func doc(prefix, body string) string { return dd(prefix, "", body) }

// TestInterpretersAndFiltersReadHeredocsAsData pins the commands whose here-document is not shell: an
// interpreter that reads its program from standard input, a filter, cat and tee.
func TestInterpretersAndFiltersReadHeredocsAsData(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"python3 -":                                       doc("python3 -", pyBody) + openAfter,
		"python3 -I -":                                    doc("python3 -I -", pyBody) + openAfter,
		"python3 with no argument":                        doc("python3", pyBody) + openAfter,
		"python3.12 -":                                    doc("python3.12 -", pyBody) + openAfter,
		"python -":                                        doc("python -", pyBody) + openAfter,
		"python3 - with arguments":                        doc("python3 - \"$f\" x", pyBody) + openAfter,
		"a program in a bin directory":                    doc("/usr/bin/python3 -", pyBody) + openAfter,
		"a program in /usr/local/bin":                     doc("/usr/local/bin/python3 -", pyBody) + openAfter,
		"a program in /bin":                               doc("/bin/cat", proseBody) + openAfter,
		"a program in /usr/bin, under timeout":            doc("/usr/bin/timeout 5 /usr/bin/python3 -", pyBody) + openAfter,
		"an interpreter assignment":                       doc("PYTHONDONTWRITEBYTECODE=1 PYTHONUTF8=1 python3 -", pyBody) + openAfter,
		"a file written in the directory the shell is in": doc("cat > c.txt", proseBody) + openAfter,
		"a file written after a cd":                       "cd @tmp@ && " + doc("cat > sub.txt", proseBody) + openAfter,
		"a file written after a later cd":                 "gh pr create --fill\ncd @tmp@\n" + doc("tee x.md", proseBody),
		"a document in a directory built at run time":     "gh pr create --fill\ncd \"$D\" && " + doc("cat > x.md", proseBody),
		"a document after a cd to a variable":             "gh pr create --fill\ncd $D\n" + doc("tee x.txt", proseBody),
		"a file written with a dotted path":               doc("cat > ./x/../y.md", proseBody) + openAfter,
		"two cats":                                        doc("cat > @tmp@/a.md", proseBody) + "\n" + doc("cat > @tmp@/b.md", proseBody) + openAfter,
		"the scratch root":                                doc("cat > @tmp@/.cache/claude-tmp/x/y.md", proseBody) + openAfter,
		"the scratch root in the home":                    doc("tee ~/.cache/claude-tmp/y.md", proseBody) + openAfter,
		"the scratch root under a variable":               "cat > \"$S/.cache/claude-tmp/a/x.md\" <<'EOF'\n" + proseBody + "\nEOF" + openAfter,
		"a file under a name that merely holds dots":      doc("cat > @tmp@/a.b/c..d.md", proseBody) + openAfter,
		"a module of the short list":                      doc("cat > @tmp@/s.py", pyBody) + "\npython3 -m pytest -q s" + openAfter,
		"a descriptor duplicated to stderr":               dd("python3 -", " >&2", pyBody) + openAfter,
		"stderr to stdout":                                dd("python3 -", " 2>&1", pyBody) + openAfter,
		"a dash here-document":                            "python3 - <<-'EOF'\n" + pyBody + "\nEOF" + openAfter,
		"an unquoted delimiter, plain $":                  "python3 - <<EOF\n" + pyBody + " $HOME ${HOME}\nEOF" + openAfter,
		"PYTHONPATH in front":                             doc("PYTHONPATH=x python3 -", pyBody) + openAfter,
		"node -":                                          doc("node -", jsBody) + openAfter,
		"ruby":                                            doc("ruby", rubyBody) + openAfter,
		"timeout":                                         doc("timeout 300 python3 -", pyBody) + openAfter,
		"timeout with a unit":                             doc("timeout 5m python3 -I -", pyBody) + openAfter,
		"python3 piped to a reader":                       dd("python3 -", " | tail -3", pyBody) + openAfter,
		"python3 piped to two readers":                    dd("python3 -", " 2>&1 | grep x | head -2", pyBody) + openAfter,
		"python3 to /dev/null":                            dd("python3 -", " > /dev/null", pyBody) + openAfter,
		"python3 in an if":                                "if true; then\n" + doc("python3 -", pyBody) + "\nfi" + openAfter,
		"jq":                                              doc("jq .a", jsonBody) + openAfter,
		"sed s":                                           doc("sed 's/a/b/g'", proseBody) + openAfter,
		"sed s with another delimiter":                    doc("sed -E 's|a|b|I'", proseBody) + openAfter,
		"sed -n p":                                        doc("sed -n 2p", proseBody) + openAfter,
		"sed -n with a regex address":                     doc("sed -n '/a/,/b/p'", proseBody) + openAfter,
		"awk":                                             doc("awk '{print $1}'", proseBody) + openAfter,
		"awk -F":                                          doc("awk -F: '{print $2}'", proseBody) + openAfter,
		"cat to the terminal":                             doc("cat", proseBody) + openAfter,
		"cat to readers":                                  dd("cat", " | head -3 | wc -l", proseBody) + openAfter,
		"tee to a literal file":                           doc("tee @tmp@/t.md", proseBody) + openAfter,
		"tee -a":                                          doc("tee -a @tmp@/t.md", proseBody) + openAfter,
		"cat to a literal file":                           doc("cat > @tmp@/c.txt", proseBody) + openAfter,
		"cat to a file in a variable":                     "cat > \"$S/note.md\" <<'EOF'\n" + proseBody + "\nEOF" + openAfter,
		"a bullet fed to cat":                             doc("cat", "* gh pr create --fill"),
		"a bullet fed to cat and a reader":                dd("cat", " | head -1", "* gh pr create --fill"),
		"a script written, then python":                   doc("cat > @tmp@/s.py", pyBody) + "\npython3 -I @tmp@/s.py arg" + openAfter,
		"a script written, then python -m":                doc("cat > @tmp@/s.py", pyBody) + "\npython3 -m unittest s" + openAfter,
		"a file written, then cut":                        doc("cat > @tmp@/c.txt", proseBody) + "\ncut -c1-9 @tmp@/c.txt" + openAfter,
		"a file written, then sed":                        doc("cat > @tmp@/c.txt", proseBody) + "\nsed -n 1p @tmp@/c.txt" + openAfter,
		"a file written, then command grep":               doc("cat > @tmp@/c.txt", proseBody) + "\ncommand grep it @tmp@/c.txt" + openAfter,
		"a file written, then node":                       doc("cat > @tmp@/c.js", jsBody) + "\nnode @tmp@/c.js" + openAfter,
		"systemd-run with limits": doc("systemd-run --user --scope -q --slice=app-claude.slice -p MemoryMax=2G -p MemorySwapMax=0 "+
			"-p TasksMax=800 -p OOMPolicy=kill timeout 300 python3 -I -", pyBody) + openAfter,
	}, "@reviewed@", allowed, "")
}

// The documents below are shell, or are handed on to one, so their body stays read as shell: a text that
// does not parse is refused.
func TestHeredocsThatReachAShellAreStillCode(t *testing.T) {
	fx := bypassFixture(t)
	if err := os.MkdirAll(filepath.Join(fx.tmp, ".claude"), 0o750); err != nil {
		t.Fatal(err)
	}
	runCases(t, fx, map[string]string{
		"python3 -c":                                       doc("python3 -c 'import sys'", pyBody) + openAfter,
		"perl":                                             doc("perl", perlBody) + openAfter,
		"perl -":                                           doc("perl -", perlBody) + openAfter,
		"a script written, then perl":                      doc("cat > @tmp@/x.pl", proseBody) + "\nperl @tmp@/x.pl" + openAfter,
		"a program in a virtualenv":                        doc(".venv/bin/python -", pyBody) + openAfter,
		"a program in /opt/bin":                            doc("/opt/bin/python3 -", pyBody) + openAfter,
		"a wrapper that is a script":                       doc("./timeout 5 python3 -", pyBody) + openAfter,
		"a wrapper that is a script, later":                doc("cat > @tmp@/a.md", proseBody) + "\n./timeout 5 python3 x.py" + openAfter,
		"a reader that is a script":                        doc("cat > @tmp@/a.md", proseBody) + "\n./grep x @tmp@/a.md" + openAfter,
		"a module outside the list":                        doc("cat > @tmp@/s.py", pyBody) + "\npython3 -m http.server" + openAfter,
		"a module as the glued flag":                       doc("cat > @tmp@/s.py", pyBody) + "\npython3 -mhttp.server" + openAfter,
		"an interpreter assignment on cat":                 doc("PYTHONPATH=x cat", proseBody) + openAfter,
		"an interpreter assignment on jq":                  doc("PYTHONPATH=x jq .a", jsonBody) + openAfter,
		"an interpreter assignment on tee":                 doc("PYTHONPATH=x tee @tmp@/t.md", proseBody) + openAfter,
		"a PYTHON name outside the list":                   doc("PYTHONSTARTUP=x python3 -", pyBody) + openAfter,
		"python3 -m":                                       doc("python3 -m json.tool", pyBody) + openAfter,
		"python3 with a script":                            doc("python3 run.py", pyBody) + openAfter,
		"python3 with another flag":                        doc("python3 --version", pyBody) + openAfter,
		"sudo python3":                                     doc("sudo python3 -", pyBody) + openAfter,
		"env python3":                                      doc("env python3 -", pyBody) + openAfter,
		"command python3":                                  doc("command python3 -", pyBody) + openAfter,
		"a script named python3":                           doc("./python3 -", pyBody) + openAfter,
		"a path outside a bin directory":                   doc("/tmp/python3 -", pyBody) + openAfter,
		"python3 under ssh":                                doc("ssh host python3 -", pyBody) + openAfter,
		"bash":                                             doc("bash", pyBody) + openAfter,
		"sh -s":                                            doc("sh -s", pyBody) + openAfter,
		"xargs":                                            doc("xargs -I{} echo {}", pyBody) + openAfter,
		"timeout with a signal":                            doc("timeout -s KILL 5 python3 -", pyBody) + openAfter,
		"systemd-run with a setting":                       doc("systemd-run --user -p ExecStartPre=/bin/sh python3 -", pyBody) + openAfter,
		"systemd-run with an environment":                  doc("systemd-run --user --setenv=PATH=/x python3 -", pyBody) + openAfter,
		"node -e":                                          doc("node -e 'x'", jsBody) + openAfter,
		"ruby -e":                                          doc("ruby -e 'x'", rubyBody) + openAfter,
		"perl -e":                                          doc("perl -e 'x'", perlBody) + openAfter,
		"perl -n":                                          doc("perl -ne 'x'", perlBody) + openAfter,
		"sed with the e flag":                              doc("sed 's/a/b/e'", proseBody) + openAfter,
		"sed -e":                                           doc("sed -e 'e'", proseBody) + openAfter,
		"sed with the w flag":                              doc("sed 's/a/b/w out'", proseBody) + openAfter,
		"sed with two commands":                            doc("sed 's/a/b/;e'", proseBody) + openAfter,
		"sed -i":                                           doc("sed -i 's/a/b/'", proseBody) + openAfter,
		"sed e command":                                    doc("sed e", proseBody) + openAfter,
		"sed with a file":                                  doc("sed -n 1p f", proseBody) + openAfter,
		"awk system":                                       doc("awk '{system($0)}'", proseBody) + openAfter,
		"awk pipe":                                         doc("awk '{print | \"sh\"}'", proseBody) + openAfter,
		"awk getline":                                      doc("awk 'BEGIN{\"sh\" | getline}'", proseBody) + openAfter,
		"awk redirect":                                     doc("awk '{print > \"f\"}'", proseBody) + openAfter,
		"awk program file":                                 doc("awk -f prog.awk", proseBody) + openAfter,
		"awk with a file":                                  doc("awk '{print}' f", proseBody) + openAfter,
		"python3 piped to bash":                            dd("python3 -", " | bash", pyBody) + openAfter,
		"python3 piped to sh -":                            dd("python3 -", " | sh -", pyBody) + openAfter,
		"python3 piped to a reader, then a shell":          dd("python3 -", " | head -3 | bash", pyBody) + openAfter,
		"python3 piped to tee":                             dd("python3 -", " | tee @tmp@/o.sh", pyBody) + openAfter,
		"python3 piped to a redirect":                      dd("python3 -", " | cat > @tmp@/o.sh", pyBody) + openAfter,
		"python3 piped to xargs":                           dd("python3 -", " | xargs -I{} sh -c {}", pyBody) + openAfter,
		"cat piped to bash":                                dd("cat", " | bash", proseBody) + openAfter,
		"cat piped to sh in a block":                       dd("cat", " | { sh; }", proseBody) + openAfter,
		"python3 substituted":                              "x=$(" + doc("python3 -", pyBody) + "\n); eval \"$x\"" + openAfter,
		"python3 in a process substitution":                "bash <(" + doc("python3 -", pyBody) + "\n)" + openAfter,
		"cat substituted":                                  "echo \"$(" + doc("cat", proseBody) + "\n)\"" + openAfter,
		"a block redirected to a file":                     "{ " + doc("python3 -", pyBody) + "\n} > @tmp@/o.sh; bash @tmp@/o.sh" + openAfter,
		"a subshell redirected to a file":                  "( " + doc("cat", proseBody) + "\n) > @tmp@/o.txt" + openAfter,
		"python3 output to a file run":                     dd("python3 -", " > @tmp@/o.sh", pyBody) + "\nbash @tmp@/o.sh" + openAfter,
		"python3 output to a file":                         dd("python3 -", " > @tmp@/o.txt", pyBody) + "\nsh @tmp@/o.txt" + openAfter,
		"python3 output to a variable file":                dd("python3 -", " > \"$F\"", pyBody) + openAfter,
		"python3 output to a hook":                         dd("python3 -", " > .git/hooks/pre-push", pyBody) + openAfter,
		"python3 output to a glob":                         dd("python3 -", " > @tmp@/o*", pyBody) + openAfter,
		"an unquoted delimiter with a substitution":        "python3 - <<EOF\n$(date)\n" + pyBody + "\nEOF" + openAfter,
		"an unquoted delimiter with a backtick":            "python3 - <<EOF\n`date`\n" + pyBody + "\nEOF" + openAfter,
		"an unquoted delimiter with arithmetic":            "python3 - <<EOF\n$((1+1))\n" + pyBody + "\nEOF" + openAfter,
		"an unquoted delimiter with a default value":       "python3 - <<EOF\n${x:-y}\n" + pyBody + "\nEOF" + openAfter,
		"an unquoted delimiter with a nested substitution": "python3 - <<EOF\n${x:-$(date)}\n" + pyBody + "\nEOF" + openAfter,
		"a function of the same name":                      "python3() { bash; }\n" + doc("python3 -", pyBody) + openAfter,
		"a function defined later":                         doc("python3 -", pyBody) + "\npython3() { bash; }" + openAfter,
		"an alias":                                         "alias python3=bash\n" + doc("python3 -", pyBody) + openAfter,
		"a PATH in front":                                  doc("PATH=/x python3 -", pyBody) + openAfter,
		"a PATH exported":                                  "export PATH=/x:$PATH\n" + doc("python3 -", pyBody) + openAfter,
		"LD_PRELOAD in front":                              doc("LD_PRELOAD=/x python3 -", pyBody) + openAfter,
		"PYTHONSTARTUP in front":                           doc("PYTHONSTARTUP=/x python3 -", pyBody) + openAfter,
		"a nested shell string":                            "bash -c 'python3 - <<EOF\n" + pyBody + "\nEOF'" + openAfter,
		"a script written, then bash":                      doc("cat > @tmp@/a.txt", proseBody) + "\nbash @tmp@/a.txt" + openAfter,
		"a script written, then source":                    doc("tee @tmp@/a.txt", proseBody) + "\nsource @tmp@/a.txt" + openAfter,
		"a script written, then run":                       doc("cat > @tmp@/a.txt", proseBody) + "\nchmod +x @tmp@/a.txt && @tmp@/a.txt" + openAfter,
		"a script written, then copied":                    doc("cat > @tmp@/a.txt", proseBody) + "\ncp @tmp@/a.txt .git/hooks/pre-push" + openAfter,
		"a script written, then linked":                    doc("cat > @tmp@/a.txt", proseBody) + "\nln -s @tmp@/a.txt .git/hooks/pre-push" + openAfter,
		"a script written, then python -c":                 doc("cat > @tmp@/a.md", proseBody) + "\npython3 -c 'x'" + openAfter,
		"a script written, then env python":                doc("cat > @tmp@/a.md", proseBody) + "\nenv python3 x.py" + openAfter,
		"a script written, then ssh":                       doc("cat > @tmp@/a.md", proseBody) + "\nssh host < @tmp@/a.md" + openAfter,
		"a script written, then xargs":                     doc("cat > @tmp@/a.md", proseBody) + "\ncat @tmp@/a.md | xargs sh -c" + openAfter,
		"a script written, then sed -i":                    doc("cat > @tmp@/a.md", proseBody) + "\nsed -i 's/a/b/' @tmp@/a.md" + openAfter,
		"a script written, then sed -e":                    doc("cat > @tmp@/a.md", proseBody) + "\nsed -e 'e' @tmp@/a.md" + openAfter,
		"a script written, then a wrapped shell":           doc("cat > @tmp@/a.md", proseBody) + "\ntimeout 5 bash @tmp@/a.md" + openAfter,
		"a script written, then a command shell":           doc("cat > @tmp@/a.md", proseBody) + "\ncommand bash @tmp@/a.md" + openAfter,
		"a script written, then a program from a variable": doc("cat > @tmp@/a.md", proseBody) + "\n$X @tmp@/a.md" + openAfter,
		"a hook written":                                   doc("cat > .git/hooks/pre-push", proseBody) + openAfter,
		"a hook written in hooks":                          doc("cat > hooks/pre-push", proseBody) + openAfter,
		"a hook by variable and name":                      "cat > \"$S/pre-push\" <<'EOF'\n" + proseBody + "\nEOF" + openAfter,
		"a script by variable and name":                    "cat > \"$S/run.sh\" <<'EOF'\n" + proseBody + "\nEOF" + openAfter,
		"a file in a variable":                             "cat > \"$F\" <<'EOF'\n" + proseBody + "\nEOF" + openAfter,
		"a dot file":                                       doc("cat > @tmp@/.envrc", proseBody) + openAfter,
		"a file named by a glob":                           doc("cat > @tmp@/a*", proseBody) + openAfter,
		"tee to a hook":                                    doc("tee .git/hooks/pre-push", proseBody) + openAfter,
		"tee with an option":                               doc("tee -p @tmp@/a.md", proseBody) + openAfter,
		"tee of a variable":                                doc("tee \"$F\"", proseBody) + openAfter,
		"cat with an argument":                             doc("cat f", proseBody) + openAfter,
		"a bullet fed to cat and a shell":                  dd("cat", " | bash", "* gh pr create --fill"),
		"python3 and a later shell":                        doc("python3 -", pyBody) + "\nbash x.sh" + openAfter,
		"python3 and a later script":                       doc("python3 -", pyBody) + "\n./x.sh" + openAfter,
		"cat and a later copy":                             doc("cat", proseBody) + "\ncp a b" + openAfter,
		"jq and a later chmod":                             doc("jq .a", jsonBody) + "\nchmod +x f" + openAfter,
		"exec to a process substitution":                   "exec > >(sh)\n" + doc("python3 -", pyBody) + openAfter,
		"exec of a descriptor":                             "exec 3> >(sh)\n" + dd("python3 -", " >&3", pyBody) + openAfter,
		"a block with a descriptor":                        "{ " + dd("python3 -", " >&3", pyBody) + "\n} 3> >(sh)" + openAfter,
		"a descriptor above 2":                             dd("python3 -", " 3>/dev/null", pyBody) + openAfter,
		"a duplicate of descriptor 3":                      dd("python3 -", " >&3", pyBody) + openAfter,
		"a named descriptor":                               "exec {fd}> >(sh)\n" + dd("python3 -", " >&$fd", pyBody) + openAfter,
		"a read and write redirect":                        dd("python3 -", " <> @tmp@/rw.txt", pyBody) + openAfter,
		"a descriptor in an unrelated command":             doc("python3 -", pyBody) + "\necho x 5>&1" + openAfter,
		"hash -p":                                          "hash -p /bin/sh python3\n" + doc("python3 -", pyBody) + openAfter,
		"builtin hash -p":                                  "builtin hash -p /bin/sh python3\n" + doc("python3 -", pyBody) + openAfter,
		"command hash -p":                                  "command hash -p /bin/sh python3\n" + doc("python3 -", pyBody) + openAfter,
		"a backslash hash -p":                              "\\hash -p /bin/sh python3\n" + doc("python3 -", pyBody) + openAfter,
		"enable -n":                                        "enable -n cat\n" + doc("cat", proseBody) + openAfter,
		"BASH_CMDS assigned":                               "BASH_CMDS[python3]=/bin/sh\n" + doc("python3 -", pyBody) + openAfter,
		"BASH_ALIASES assigned":                            "BASH_ALIASES[python3]=sh\n" + doc("python3 -", pyBody) + openAfter,
		"BASH_CMDS declared":                               "declare -A BASH_CMDS=([python3]=/bin/sh)\n" + doc("python3 -", pyBody) + openAfter,
		"BASH_CMDS by printf -v":                           "printf -v 'BASH_CMDS[python3]' %s /bin/sh\n" + doc("python3 -", pyBody) + openAfter,
		"BASH_CMDS by printf -v, quoted in pieces":         "printf -v \"BA\"\"SH_CMDS[python3]\" %s /bin/sh\n" + doc("python3 -", pyBody) + openAfter,
		"BASH_CMDS by printf -v, a variable name":          "n=BASH_CMDS; printf -v \"$n[python3]\" %s /bin/sh\n" + doc("python3 -", pyBody) + openAfter,
		"printf -v behind builtin":                         "builtin printf -v x %s y\n" + doc("python3 -", pyBody) + openAfter,
		"BASH_CMDS by an ANSI-C name":                      "printf -v $'BASH\\x5fCMDS[python3]' %s /bin/sh\n" + doc("python3 -", pyBody) + openAfter,
		"BASH_CMDS by a default":                           "echo ${BASH_CMDS[python3]:=/bin/sh}\n" + doc("python3 -", pyBody) + openAfter,
		"a nameref":                                        "declare -n r=x\n" + doc("python3 -", pyBody) + openAfter,
		"BASH_ENV in front of a command":                   "BASH_ENV=/x env true\n" + doc("python3 -", pyBody) + openAfter,
		"a declaration of a dynamic name":                  "declare \"$n\"=x\n" + doc("python3 -", pyBody) + openAfter,
		"a read of a name":                                 "read BASH_CMDS\n" + doc("python3 -", pyBody) + openAfter,
		"a hook name in the directory the shell is in":     "cd @reviewed@/.git/hooks && " + doc("cat > pre-push", proseBody) + openAfter,
		"a hook name written by a relative path":           "cd @reviewed@ && " + doc("cat > .git/hooks/x.md", proseBody) + openAfter,
		"a relative file without an extension, in a directory built at run time": "gh pr create --fill\ncd \"$D\" && " + doc("cat > x", proseBody),
		"a hook name, relative, after a cd to a variable":                        "gh pr create --fill\ncd $D\n" + doc("tee pre-push", proseBody),
		"a hook directory, relative, after a cd to a variable":                   "gh pr create --fill\ncd $D\n" + doc("tee hooks/x.md", proseBody),
		"a configuration name, relative, after a cd to a variable":               "gh pr create --fill\ncd $D\n" + doc("tee config", proseBody),
		"a word that spells a BASH_ name":                                        "echo BASH_CMDS\n" + doc("python3 -", pyBody) + openAfter,
		"a BASH_ name in pieces":                                                 "echo BA\"\"SH_CMDS\n" + doc("python3 -", pyBody) + openAfter,
		"a BASH_ name in an ANSI-C string":                                       "echo $'BASH\\x5fCMDS'\n" + doc("python3 -", pyBody) + openAfter,
		"a hook name in any directory":                                           doc("cat > @tmp@/pre-push", proseBody) + openAfter,
		"a hook name, tee":                                                       doc("tee @tmp@/commit-msg", proseBody) + openAfter,
		"a husky directory":                                                      doc("cat > @tmp@/.husky/pre-commit", proseBody) + openAfter,
		"another cache":                                                          doc("cat > @tmp@/.cache/pre-commit/x.md", proseBody) + openAfter,
		"another dot directory with the scratch root below it":                   doc("cat > @tmp@/.ssh/claude-tmp/x.md", proseBody) + openAfter,
		"the cache itself":                                                       doc("cat > @tmp@/.cache/x.md", proseBody) + openAfter,
		"a name that starts like the scratch root":                               doc("cat > @tmp@/.cache/claude-tmpx/x.md", proseBody) + openAfter,
		"out of the scratch root by a parent":                                    doc("cat > @tmp@/.cache/claude-tmp/../x.md", proseBody) + openAfter,
		"out of the scratch root by a parent, under a variable":                  "cat > \"$H/.cache/claude-tmp/../x.md\" <<'EOF'\n" + proseBody + "\nEOF" + openAfter,
		"another cache under a variable":                                         "cat > \"$H/.cache/pre-commit/x.md\" <<'EOF'\n" + proseBody + "\nEOF" + openAfter,
		"a hook directory under the scratch root":                                doc("cat > @tmp@/.cache/claude-tmp/.git/hooks/pre-push", proseBody) + openAfter,
		"a dot directory under the scratch root":                                 doc("cat > @tmp@/.cache/claude-tmp/.ssh/x.md", proseBody) + openAfter,
		"a hook name under the scratch root":                                     doc("cat > @tmp@/.cache/claude-tmp/x/pre-push", proseBody) + openAfter,
		"a configuration name under the scratch root":                            doc("tee @tmp@/.cache/claude-tmp/x/package.json", proseBody) + openAfter,
		"a hooks directory under the scratch root":                               doc("cat > @tmp@/.cache/claude-tmp/hooks/x.md", proseBody) + openAfter,
		"two tees":                                         doc("tee @tmp@/a.md", proseBody) + "\n" + doc("tee @tmp@/b.md", proseBody) + openAfter,
		"an ssh configuration directory":                   doc("cat > @tmp@/.ssh/config.d/x.md", proseBody) + openAfter,
		"an ssh configuration directory in the home":       doc("cat > ~/.ssh/x.md", proseBody) + openAfter,
		"an ssh configuration directory under a variable":  "cat > \"$HOME/.ssh/x.md\" <<'EOF'\n" + proseBody + "\nEOF" + openAfter,
		"a .claude directory":                              doc("cat > @tmp@/.claude/settings.json", proseBody) + openAfter,
		"a .vscode directory":                              doc("tee @tmp@/.vscode/tasks.json", proseBody) + openAfter,
		"a .devcontainer directory":                        doc("cat > @tmp@/.devcontainer/devcontainer.json", proseBody) + openAfter,
		"a .local/bin directory":                           doc("cat > @tmp@/.local/bin/x.py", proseBody) + openAfter,
		"a dot directory of the directory the shell is in": doc("cat > .claude/settings.json", proseBody) + openAfter,
		"a dot directory, tee, relative":                   doc("tee .vscode/tasks.json", proseBody) + openAfter,
		"a dot directory behind a cd":                      "gh pr create --fill\ncd @tmp@/.claude && " + doc("cat > x.md", proseBody),
		"a dot directory behind a parent":                  doc("cat > @tmp@/a/../.ssh/x.md", proseBody) + openAfter,
		"under /etc":                                       doc("cat > /etc/x.md", proseBody) + openAfter,
		"under /etc, a directory of drop-ins":              doc("tee /etc/cron.d/job", proseBody) + openAfter,
		"under /etc by a parent":                           doc("cat > /tmp/../etc/x.md", proseBody) + openAfter,
		"a package.json":                                   doc("cat > @tmp@/package.json", proseBody) + openAfter,
		"a package.json in the directory the shell is in":  doc("cat > package.json", proseBody) + openAfter,
		"a package.json in an unknown directory":           "gh pr create --fill\ncd $D\n" + doc("tee package.json", proseBody),
		"tee to the current directory":                     doc("tee ./", proseBody) + openAfter,
		"cat to a directory":                               doc("cat > ./", proseBody) + openAfter,
		"tee to a dot":                                     doc("tee .", proseBody) + openAfter,
		"tee to a parent":                                  doc("tee ..", proseBody) + openAfter,
		"cat to a trailing slash":                          doc("cat > @tmp@/sub/", proseBody) + openAfter,
		"a .config directory":                              doc("cat > @tmp@/.config/git/x.md", proseBody) + openAfter,
		"a githooks directory":                             doc("cat > @tmp@/githooks/x.md", proseBody) + openAfter,
		"a .githooks directory":                            doc("cat > @tmp@/.githooks/x.md", proseBody) + openAfter,
		"a git config file":                                doc("cat > @tmp@/config", proseBody) + openAfter,
		"a git attributes file":                            doc("cat > @tmp@/attributes", proseBody) + openAfter,
		"a hook path with a variable":                      "cat > \"$S/hooks/x.md\" <<'EOF'\n" + proseBody + "\nEOF" + openAfter,
		"a config file with a variable":                    "cat > \"$S/config\" <<'EOF'\n" + proseBody + "\nEOF" + openAfter,
	}, "@reviewed@", refused, "Refused:")
}

// TestInterpreterBodiesAreRead pins that the body of a document that is data, when it parses as shell, is
// still read: a call or a push in it is judged where it runs.
func TestInterpreterBodiesAreRead(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"python3 with a call line":       doc("python3 -", "gh pr create --fill"),
		"cat with a call line":           doc("cat", "gh pr create --fill"),
		"python3 with a push line":       doc("python3 -", "git push --no-verify"),
		"python3 with a push after text": doc("python3 -", "x = 1\ngit push --no-verify"),
		"cat with a push line":           doc("cat", "git push --no-verify"),
		"cat to a file with a push line": doc("cat > @tmp@/c.txt", "git push --no-verify"),
		"tee with a push line":           doc("tee @tmp@/c.txt", "git push --no-verify"),
		"jq with a push line":            doc("jq .", "git push --no-verify"),
		"python3 with a substitution":    "python3 - <<EOF\n$(git push --no-verify)\nEOF",
		"cat with a substitution":        "cat <<EOF\n$(git push --no-verify)\nEOF",
	}, "@reviewed@", refused, "Refused:")
	runCases(t, fx, map[string]string{
		"python3 then a call, unreviewed": doc("python3 -", pyBody) + openAfter,
		"cat then a call, unreviewed":     doc("cat", proseBody) + openAfter,
	}, "@unreviewed@", refused, "no pr-reviewer verdict")
}

// TestInterpreterProgramsAreNotRead pins what the guard does not read, as the text-based hook does not: a
// program that an interpreter is given and that itself starts a call or a push.
func TestInterpreterProgramsAreNotRead(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"os.system of a call":       doc("python3 -", "import os\nos.system(\"gh pr create --fill\")"),
		"subprocess of a push":      "python3 - <<EOF\nsubprocess.run([\"git\", \"push\", \"--no-verify\"])\nEOF",
		"a script that is run":      doc("cat > @tmp@/p.py", "os.system([\"git push --no-verify\"])") + "\npython3 @tmp@/p.py",
		"node with a child process": doc("node -", "require(\"child_process\").execSync([\"gh pr create --fill\"])"),
		"a configuration name with a document extension, in an unknown directory": "echo gh pr create\ncd \"$D\"\n" + doc("tee settings.json", proseBody),
	}, "@unreviewed@", allowed, "")
}
