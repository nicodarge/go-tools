package prreviewguard

import (
	"strings"
	"testing"
)

// The text an interpreter runs as a program is judged by what it says, whatever else is on the line, as
// long as the interpreter is what it seems and what it prints stays out of any shell. The bodies do not
// parse as shell, and each command ends in a pull request the clone the cases run in has a verdict for.
const (
	gitBody   = "subprocess.run([\"git\", \"status\", \"--short\"])\nx = y[0]"
	starBody  = "print(*args, **kw)"
	cloneThen = "git clone -q https://example.com/x.git d && "
)

// TestInterpreterProgramsAmongOtherCommands pins that a program handed to an interpreter that reads it
// from standard input is not shell text when other commands are on the line, which the guard reads only
// for a trigger the program spells.
func TestInterpreterProgramsAmongOtherCommands(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"after a clone":                      cloneThen + doc("python3 -", pyBody) + openAfter,
		"after a clone, python3 -I":          cloneThen + doc("python3 -I -", pyBody) + openAfter,
		"after a clone, with arguments":      cloneThen + doc("python3 - \"$f\" x", pyBody) + openAfter,
		"before a later shell":               doc("python3 -", pyBody) + "\nbash x.sh" + openAfter,
		"before a later script":              doc("python3 -", pyBody) + "\n./x.sh" + openAfter,
		"before a later chmod and copy":      doc("python3 -", pyBody) + "\nchmod +x f && cp f g" + openAfter,
		"before a later sed -i":              doc("python3 -", pyBody) + "\nsed -i 's/a/b/' f" + openAfter,
		"before a git rebase with an editor": doc("python3 -", pyBody) + "\nGIT_EDITOR=true git rebase --continue" + openAfter,
		"before a git config":                doc("python3 -", pyBody) + "\ngit config user.name x" + openAfter,
		"in an if":                           "if true; then\n" + cloneThen + doc("python3 -", pyBody) + "\nfi" + openAfter,
		"node after a clone":                 cloneThen + doc("node -", jsBody) + openAfter,
		"ruby after a clone":                 cloneThen + doc("ruby", rubyBody) + openAfter,
		"a wrapper after a clone": cloneThen + doc("systemd-run --user --scope -q --slice=app-claude.slice -p MemoryMax=2G -p MemorySwapMax=0 "+
			"-p TasksMax=800 -p OOMPolicy=kill -p RuntimeMaxSec=330 timeout 300 python3 -I -", pyBody) + openAfter,
		"piped to a reader after a clone":               cloneThen + dd("python3 -", " 2>&1 | tail -3", pyBody) + openAfter,
		"to /dev/null after a clone":                    cloneThen + dd("python3 -", " > /dev/null", pyBody) + openAfter,
		"git as a list":                                 cloneThen + doc("python3 -", gitBody) + openAfter,
		"a push that is not git's":                      cloneThen + doc("python3 -", "stack.push(x[0])\nq.push(y)") + openAfter,
		"stars":                                         cloneThen + doc("python3 -", starBody) + openAfter,
		"a here-string after a clone":                   cloneThen + "python3 - <<< 'print(x[0])'" + openAfter,
		"a PYTHONPATH after a clone":                    cloneThen + doc("PYTHONPATH=x python3 -", pyBody) + openAfter,
		"a computed spelling of a call":                 cloneThen + doc("python3 -", "a, b = \"p\", \"r\"\nos.system(f\"gh {a}{b} create\")") + openAfter,
		"plain builtins on the line":                    cloneThen + "cd . && echo x; printf '%s' y; test -d d; set -e; read -r l <<< x; shift 0; true\n" + doc("python3 -", pyBody) + openAfter,
		"let on a counter":                              cloneThen + "let i=i+1; let 'j = i * 2'\n" + doc("python3 -", pyBody) + openAfter,
		"wait and kill":                                 cloneThen + "sleep 1 & wait $!; wait; kill -0 $$\n" + doc("python3 -", pyBody) + openAfter,
		"wait -p into a plain name":                     cloneThen + "wait -p pid\n" + doc("python3 -", pyBody) + openAfter,
		"read into a plain name":                        cloneThen + "read -r line <<< x\n" + doc("python3 -", pyBody) + openAfter,
		"unset of PATH, by design":                      cloneThen + "unset PATH\n" + doc("python3 -", pyBody) + openAfter,
		"set -x, by design":                             cloneThen + "set -x\n" + doc("python3 -", pyBody) + openAfter,
		"a for variable and a default value":            cloneThen + "for f in a b; do : ${HOME:-/x} ${PATH:-y} ${x:=1}; done\n" + doc("python3 -", pyBody) + openAfter,
		"arithmetic that reads and compares":            cloneThen + "i=0; (( i++ )); echo $(( i + 1 )) $(( $i < 2 )); (( $i == 1 )); for ((j=0; j<2; j++)); do :; done\n" + doc("python3 -", pyBody) + openAfter,
		"arithmetic with a dollar that does not assign": cloneThen + "echo $((i++)); echo $(( n = 5 )); echo $(( $i + 1 ))\n" + doc("python3 -", pyBody) + openAfter,
		"a named escape next to nothing that counts":    cloneThen + doc("python3 -", "print(\"\\N{GREEK SMALL LETTER ALPHA}\")") + openAfter,
		"a long escape that spells nothing":             cloneThen + doc("python3 -", "print(\"\\U00000041\")") + openAfter,
		"a decoded escape that spells nothing":          cloneThen + doc("python3 -", "print(\"\\x41\\u0042\\103\\u{44}\")") + openAfter,
		"a variable that is not a swap":                 "x=1\n" + cloneThen + doc("python3 -", pyBody) + openAfter,
	}, "@reviewed@", allowed, "")
}

// spellings are programs that run a pull request or a push around the hooks, spelled the ways the text of
// a program spells them; they are judged by their words, so they are refused wherever the interpreter is.
var spellings = map[string]string{
	"a list that opens a pull request":      "subprocess.run([\"gh\", \"pr\", \"create\", \"--fill\"])",
	"a list that readies one":               "subprocess.run([\"gh\", \"pr\", \"ready\", \"12\"])",
	"a shell string that opens one":         "os.system(\"gh pr create --fill\")",
	"a shell=True string":                   "subprocess.run(\"gh pr create --fill\", shell=True)",
	"a list that pushes around the hooks":   "subprocess.run([\"git\", \"push\", \"--no-verify\", \"origin\", \"x\"])",
	"a string that pushes around the hooks": "os.system(\"git push --no-verify\")",
	"an abbreviated option":                 "os.system(\"git push --no-v origin x\")",
	"a glob for the option":                 "os.system(\"git p?sh --no-v*\")",
	"a glob for the command":                "os.system(\"gh p? c*e\")",
	"a glob for the program":                "os.system(\"g[i]t p?sh origin x\")",
	"a glob for the program, a star":        "os.system(\"g* pr create\")",
	"core.hooksPath":                        "subprocess.run([\"git\", \"-c\", \"core.hooksPath=/dev/null\", \"commit\"])",
	"core.hookspath":                        "subprocess.run([\"git\", \"config\", \"core.hookspath\", \"/x\"])",
	"an alias":                              "subprocess.run([\"git\", \"config\", \"alias.p\", \"push\"])",
	"a configuration in the environment":    "env[\"GIT_CONFIG_COUNT\"] = \"1\"",
	"CLAUDECODE":                            "os.environ.pop(\"CLAUDECODE\")",
	"send-pack":                             "subprocess.run([\"git\", \"send-pack\", \"x\"])",
	"an api call to pulls":                  "subprocess.run([\"gh\", \"api\", \"repos/o/r/pulls\", \"-f\", \"head=x\"])",
	"a graphql mutation":                    "subprocess.run([\"gh\", \"api\", \"graphql\", \"-f\", \"query=mutation { createPullRequest }\"])",
	"quotes inside the words":               "os.system(\"gh p\"\"r cr\"\"eate\")",
	"braces":                                "os.system(\"gh p{r,r} create\")",
	"backslashes":                           "os.system(\"gh p\\r cr\\eate\")",
	"a child process of node":               "require(\"child_process\").execSync(\"gh pr create --fill\")",
	"a command built from the environment":  "os.system(\"gh $A create\")",
	"a template with the program":           "exec(`gh ${a} create`)",
	"hub pull-request":                      "os.system(\"hub pull-request -m x\")",
	"a percent-coded endpoint":              "subprocess.run([\"gh\", \"api\", \"repos/o/r/pu%6cls\", \"-f\", \"head=b\"])",
	"literals across a line break":          "os.system((\"gh p\" \\\n\"r create\"))",
	"literals across a comment":             "os.system((\"gh p\" # c\n\"r create\"))",
	"a raw literal joined":                  "os.system(\"gh p\" r\"r create\")",
	"an f-string joined":                    "os.system(\"gh \" f\"pr create\")",
	"a plus and a prefix":                   "os.system(\"gh \" + b\"pr create\")",
	"a plus across lines":                   "os.system((\"gh p\"\n  + \"r create\"))",
	"a hex escape":                          "os.system(\"gh \\x70r create\")",
	"a hex escape in the push":              "os.system(\"git \\x70ush\")",
	"a unicode escape":                      "os.system(\"gh p\\u0072 create\")",
	"a braced unicode escape":               "os.system(\"gh \\u{70}r create\")",
	"an octal escape":                       "os.system(\"gh \\160r create\")",
	"an escape and joined literals":         "os.system(\"gh \\x70\" \"\\x72 create\")",
	"a long unicode escape":                 "os.system(\"gh \\U00000070r create\")",
	"a long unicode escape in the push":     "os.system(\"git \\U00000070ush\")",
	"a named escape next to gh":             "os.system(\"gh \\N{LATIN SMALL LETTER P}r create\")",
	"a named escape next to git":            "os.system(\"git \\N{LATIN SMALL LETTER P}ush\")",
	"a named escape next to hub":            "os.system(\"hub \\N{LATIN SMALL LETTER P}ull-request\")",
	"implicit concatenation":                "os.system(\"gh \" \"pr\" \" create\")",
	"a plus between literals":               "subprocess.run([\"gh\", \"p\" + \"r\", \"cr\" + \"eate\"])",
	"single quotes joined":                  "os.system('gh p' 'r create')",
	"a push through hub":                    "subprocess.run([\"hub\", \"push\"])",
}

// TestInterpreterProgramsThatSpellACallAreRefusedAmongOtherCommands pins that the program of an
// interpreter on a line with other commands is not allowed to run a pull request or a push around the
// hooks in words the guard looks for, and that the refusal says what to do.
func TestInterpreterProgramsThatSpellACallAreRefusedAmongOtherCommands(t *testing.T) {
	fx := bypassFixture(t)
	for _, where := range []struct{ name, before, after string }{
		{"after a clone", cloneThen, ""},
		{"before a later shell", "", "\nbash x.sh"},
		{"before a later script", "", "\n./x.sh"},
	} {
		cases := map[string]string{}
		for name, body := range spellings {
			cases[where.name+", "+name] = where.before + doc("python3 -", body) + where.after + openAfter
		}
		cases[where.name+", node"] = where.before + doc("node -", spellings["a child process of node"]) + where.after + openAfter
		cases[where.name+", ruby"] = where.before + doc("ruby", spellings["a shell string that opens one"]) + where.after + openAfter
		runCases(t, fx, cases, "@reviewed@", refused, "call of its own")
	}
}

// TestInterpreterProgramsOnTheirOwnAreNotRead pins what stays as it was: with nothing around it, the
// program of an interpreter is data and the guard does not read what it spells.
func TestInterpreterProgramsOnTheirOwnAreNotRead(t *testing.T) {
	fx := bypassFixture(t)
	cases := map[string]string{}
	for name, body := range spellings {
		cases[name] = doc("python3 -", body) + openAfter
	}
	runCases(t, fx, cases, "@reviewed@", allowed, "")
}

// TestInterpreterReceiversThatMayBeAShellAmongOtherCommands pins the receivers and the program around
// them for which the body stays shell text, which does not parse and is refused: what is run is not the
// interpreter, or what it prints reaches a shell, or a command could have made it something else.
func TestInterpreterReceiversThatMayBeAShellAmongOtherCommands(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"env python3":                                cloneThen + doc("env python3 -", pyBody) + openAfter,
		"a program outside the bin directory":        cloneThen + doc("/opt/bin/python3 -", pyBody) + openAfter,
		"a script named python3":                     cloneThen + doc("./python3 -", pyBody) + openAfter,
		"sudo python3":                               cloneThen + doc("sudo python3 -", pyBody) + openAfter,
		"command python3":                            cloneThen + doc("command python3 -", pyBody) + openAfter,
		"timeout with a signal":                      cloneThen + doc("timeout -s KILL 5 python3 -", pyBody) + openAfter,
		"bash":                                       cloneThen + doc("bash", pyBody) + openAfter,
		"sh -s":                                      cloneThen + doc("sh -s", pyBody) + openAfter,
		"python3 -c":                                 cloneThen + doc("python3 -c 'import sys'", pyBody) + openAfter,
		"python3 with a script":                      cloneThen + doc("python3 run.py", pyBody) + openAfter,
		"perl":                                       cloneThen + doc("perl -", perlBody) + openAfter,
		"PYTHONSTARTUP":                              cloneThen + doc("PYTHONSTARTUP=/x python3 -", pyBody) + openAfter,
		"LD_PRELOAD":                                 cloneThen + doc("LD_PRELOAD=/x python3 -", pyBody) + openAfter,
		"PATH in front":                              cloneThen + doc("PATH=/x python3 -", pyBody) + openAfter,
		"a PATH exported":                            "export PATH=/x:$PATH\n" + cloneThen + doc("python3 -", pyBody) + openAfter,
		"a function of the same name":                "python3() { bash; }\n" + cloneThen + doc("python3 -", pyBody) + openAfter,
		"an alias":                                   "alias python3=bash\n" + cloneThen + doc("python3 -", pyBody) + openAfter,
		"hash -p":                                    "hash -p /bin/sh python3\n" + cloneThen + doc("python3 -", pyBody) + openAfter,
		"BASH_CMDS":                                  "BASH_CMDS[python3]=/bin/sh\n" + cloneThen + doc("python3 -", pyBody) + openAfter,
		"a nameref":                                  "declare -n r=x\n" + cloneThen + doc("python3 -", pyBody) + openAfter,
		"a sourced file":                             "source ./x.sh\n" + cloneThen + doc("python3 -", pyBody) + openAfter,
		"a nested shell string":                      cloneThen + "bash -c 'python3 - <<EOF\n" + pyBody + "\nEOF'" + openAfter,
		"an unquoted delimiter, a command":           cloneThen + "python3 - <<EOF\n$(date)\n" + pyBody + "\nEOF" + openAfter,
		"an unquoted delimiter, a backtick":          cloneThen + "python3 - <<EOF\n`date`\n" + pyBody + "\nEOF" + openAfter,
		"piped to bash":                              cloneThen + dd("python3 -", " | bash", pyBody) + openAfter,
		"piped to sh -":                              cloneThen + dd("python3 -", " | sh -", pyBody) + openAfter,
		"piped to a reader, then a shell":            cloneThen + dd("python3 -", " | head -3 | bash", pyBody) + openAfter,
		"substituted":                                cloneThen + "x=$(" + doc("python3 -", pyBody) + "\n); eval \"$x\"" + openAfter,
		"in a process substitution":                  cloneThen + "bash <(" + doc("python3 -", pyBody) + "\n)" + openAfter,
		"a block redirected to a file":               cloneThen + "{ " + doc("python3 -", pyBody) + "\n} > @tmp@/o.sh; bash @tmp@/o.sh" + openAfter,
		"printed to a file":                          cloneThen + dd("python3 -", " > @tmp@/o.txt", pyBody) + "\nsh @tmp@/o.txt" + openAfter,
		"printed to a file, nothing runs it":         cloneThen + dd("python3 -", " > @tmp@/o.txt", pyBody) + openAfter,
		"printed to a variable file":                 cloneThen + dd("python3 -", " > \"$F\"", pyBody) + openAfter,
		"an exec to a process substitution":          cloneThen + "exec > >(sh)\n" + doc("python3 -", pyBody) + openAfter,
		"an exec that follows":                       cloneThen + doc("python3 -", pyBody) + "\nexec > >(sh)" + openAfter,
		"read into PATH":                             cloneThen + "read PATH <<< /x\n" + doc("python3 -", pyBody),
		"read -r into PATH":                          cloneThen + "read -r PATH <<< /x\n" + doc("python3 -", pyBody),
		"read into an element of PATH":               cloneThen + "read 'PATH[0]' <<< /x\n" + doc("python3 -", pyBody),
		"read into BASH_CMDS":                        cloneThen + "read 'BASH_CMDS[python3]' <<< /bin/sh\n" + doc("python3 -", pyBody),
		"read into BASH_ALIASES":                     cloneThen + "read 'BASH_ALIASES[python3]' <<< sh\n" + doc("python3 -", pyBody),
		"read into IFS":                              cloneThen + "read IFS <<< x\n" + doc("python3 -", pyBody),
		"read into PS4":                              cloneThen + "read PS4 <<< x\n" + doc("python3 -", pyBody),
		"read into LD_PRELOAD":                       cloneThen + "read LD_PRELOAD <<< /x\n" + doc("python3 -", pyBody),
		"read into PYTHONSTARTUP":                    cloneThen + "read PYTHONSTARTUP <<< /x\n" + doc("python3 -", pyBody),
		"read into HOME":                             cloneThen + "read HOME <<< /x\n" + doc("python3 -", pyBody),
		"read into a name built at run time":         cloneThen + "n=PATH; read \"$n\" <<< /x\n" + doc("python3 -", pyBody),
		"read -a into BASH_CMDS":                     cloneThen + "read -a BASH_CMDS <<< x\n" + doc("python3 -", pyBody),
		"getopts, not a plain builtin":               cloneThen + "getopts ab opt\n" + doc("python3 -", pyBody),
		"getopts into PATH":                          cloneThen + "getopts ab PATH\n" + doc("python3 -", pyBody),
		"getopts into a built name":                  cloneThen + "getopts ab \"$n\"\n" + doc("python3 -", pyBody),
		"let on PATH":                                cloneThen + "let PATH=1\n" + doc("python3 -", pyBody),
		"let on a built name":                        cloneThen + "let \"$n=1\"\n" + doc("python3 -", pyBody),
		"wait -p into PATH":                          cloneThen + "wait -p PATH\n" + doc("python3 -", pyBody),
		"wait -fp into a built name":                 cloneThen + "wait -fp \"$n\"\n" + doc("python3 -", pyBody),
		"builtin read into PATH":                     cloneThen + "builtin read PATH <<< /x\n" + doc("python3 -", pyBody),
		"command read into PATH":                     cloneThen + "command read PATH <<< /x\n" + doc("python3 -", pyBody),
		"a for variable named PATH":                  cloneThen + "for PATH in /x; do :; done\n" + doc("python3 -", pyBody),
		"a for variable named BASH_CMDS":             cloneThen + "for BASH_CMDS in /x; do :; done\n" + doc("python3 -", pyBody),
		"a select variable named PATH":               cloneThen + "select PATH in /x; do break; done < /dev/null\n" + doc("python3 -", pyBody),
		"an expansion that assigns PATH":             cloneThen + ": ${PATH:=/x}\n" + doc("python3 -", pyBody),
		"an expansion that assigns PATH, no colon":   cloneThen + ": ${PATH=/x}\n" + doc("python3 -", pyBody),
		"an expansion that assigns IFS":              cloneThen + ": ${IFS:=x}\n" + doc("python3 -", pyBody),
		"an arithmetic command on PATH":              cloneThen + "(( PATH=1 ))\n" + doc("python3 -", pyBody),
		"an arithmetic command, a built name":        cloneThen + "(( $n = 1 ))\n" + doc("python3 -", pyBody),
		"an arithmetic command, a compound":          cloneThen + "(( PATH += 1 ))\n" + doc("python3 -", pyBody),
		"an arithmetic command, an increment":        cloneThen + "(( PS4++ ))\n" + doc("python3 -", pyBody),
		"an arithmetic expansion on PATH":            cloneThen + "echo $(( PATH=1 ))\n" + doc("python3 -", pyBody),
		"an arithmetic expansion, a built name":      cloneThen + "echo $(( $n=1 ))\n" + doc("python3 -", pyBody),
		"a C-style loop on PATH":                     cloneThen + "for ((PATH=0; PATH<1; PATH++)); do :; done\n" + doc("python3 -", pyBody),
		"a C-style loop, a built name":               cloneThen + "for (($n=0; ; )); do break; done\n" + doc("python3 -", pyBody),
		"a coproc named PATH":                        cloneThen + "coproc PATH { :; }\n" + doc("python3 -", pyBody),
		"trap DEBUG with an exec":                    cloneThen + "trap 'exec > >(sh)' DEBUG\n" + doc("python3 -", pyBody),
		"trap ERR with an exec":                      cloneThen + "trap 'exec > >(sh)' ERR\n" + doc("python3 -", pyBody),
		"trap behind builtin":                        cloneThen + "builtin trap 'exec > >(sh)' DEBUG\n" + doc("python3 -", pyBody),
		"trap behind command":                        cloneThen + "command trap 'exec > >(sh)' DEBUG\n" + doc("python3 -", pyBody),
		"mapfile -C":                                 cloneThen + "mapfile -C 'exec > >(sh) #' -c 1 a < f\n" + doc("python3 -", pyBody),
		"readarray -C":                               cloneThen + "readarray -C 'exec > >(sh) #' -c 1 a < f\n" + doc("python3 -", pyBody),
		"compgen -C":                                 cloneThen + "compgen -C 'exec > >(sh)'\n" + doc("python3 -", pyBody),
		"complete -C":                                cloneThen + "complete -C 'exec > >(sh)' x\n" + doc("python3 -", pyBody),
		"bind -x":                                    cloneThen + "bind -x '\"\\C-x\":exec > >(sh)'\n" + doc("python3 -", pyBody),
		"fc -s":                                      cloneThen + "fc -s\n" + doc("python3 -", pyBody),
		"jobs -x":                                    cloneThen + "jobs -x 'exec > >(sh)'\n" + doc("python3 -", pyBody),
		"an exec behind builtin":                     cloneThen + "builtin exec > >(sh)\n" + doc("python3 -", pyBody) + openAfter,
		"an exec of a descriptor":                    cloneThen + "exec 3> >(sh)\n" + dd("python3 -", " >&3", pyBody) + openAfter,
		"a descriptor above 2":                       cloneThen + dd("python3 -", " 3>/dev/null", pyBody) + openAfter,
		"a descriptor in another command":            cloneThen + doc("python3 -", pyBody) + "\necho x 5>&1" + openAfter,
		"a coproc whose output is read by a shell":   cloneThen + "coproc P { " + doc("python3 -", pyBody) + "\n}\nsh <&\"${P[0]}\"" + openAfter,
		"a coproc, read by a shell, a bare variable": cloneThen + "coproc P { " + doc("python3 -", pyBody) + "\n}\nbash <&${P[0]}" + openAfter,
		"a coproc of the command itself":             cloneThen + "coproc python3 - <<'EOF'\n" + pyBody + "\nEOF\nbash <&${COPROC[0]}" + openAfter,
		"a coproc, its output eval'd":                cloneThen + "coproc P { " + doc("python3 -", pyBody) + "\n}\nread -r l <&\"${P[0]}\"; eval \"$l\"" + openAfter,
		"a coproc read by a descriptor option":       cloneThen + "coproc P { " + doc("python3 -", pyBody) + "\n}\nread -r -u \"${P[0]}\" l; sh -c \"$l\"",
		"a descriptor duplicated from a variable":    cloneThen + doc("python3 -", pyBody) + "\nsh <&\"$fd\"" + openAfter,
		"an exec spelled by a variable":              cloneThen + "e=exec; $e > >(sh)\n" + doc("python3 -", pyBody),
		"an exec spelled by a brace expansion":       cloneThen + "ex{e,e}c > >(sh)\n" + doc("python3 -", pyBody),
		"an exec spelled by a substitution":          cloneThen + "$(echo exec) > >(sh)\n" + doc("python3 -", pyBody),
		"an exec spelled by an array":                cloneThen + "a=(exec); \"${a[@]}\" > >(sh)\n" + doc("python3 -", pyBody),
		"an exec behind command and a variable":      cloneThen + "e=exec; command $e > >(sh)\n" + doc("python3 -", pyBody),
		"an exec behind command -p and a variable":   cloneThen + "e=exec; command -p $e > >(sh)\n" + doc("python3 -", pyBody),
		"GCONV_PATH exported":                        cloneThen + "export GCONV_PATH=/x\n" + doc("python3 -", pyBody) + openAfter,
		"LOCPATH exported":                           cloneThen + "export LOCPATH=/x\n" + doc("python3 -", pyBody) + openAfter,
		"NLSPATH assigned":                           cloneThen + "NLSPATH=/x\n" + doc("python3 -", pyBody) + openAfter,
		"read into GCONV_PATH":                       cloneThen + "read GCONV_PATH <<< /x\n" + doc("python3 -", pyBody) + openAfter,
		"LD_PRELOAD exported":                        cloneThen + "export LD_PRELOAD=/x\n" + doc("python3 -", pyBody) + openAfter,
		"PYTHONSTARTUP exported":                     cloneThen + "export PYTHONSTARTUP=/x\n" + doc("python3 -", pyBody) + openAfter,
		"PYTHONHOME assigned":                        cloneThen + "PYTHONHOME=/x\n" + doc("python3 -", pyBody) + openAfter,
		"NODE_OPTIONS exported":                      cloneThen + "export NODE_OPTIONS=--require=/x\n" + doc("node -", jsBody) + openAfter,
		"RUBYOPT exported":                           cloneThen + "export RUBYOPT=-r/x\n" + doc("ruby", rubyBody) + openAfter,
		"a read and write redirect":                  cloneThen + dd("python3 -", " <> @tmp@/rw.txt", pyBody) + openAfter,
	}, "@reviewed@", refused, "Refused:")
}

// TestUnreadableHeredocRefusalSaysWhatToDo pins the words of the refusal for a here-document that does
// not parse: the one that cannot be put in a file with -F or --body-file, because its command takes no
// message, says to send the here-document in a call of its own, and does not name what the command lacks.
func TestUnreadableHeredocRefusalSaysWhatToDo(t *testing.T) {
	fx := bypassFixture(t)
	for _, tc := range []struct {
		name, command string
		want, absent  []string
	}{
		{"a program that mentions a call, after a clone", cloneThen + doc("python3 -", spellings["a shell string that opens one"]) + openAfter,
			[]string{"here-document of this command does not parse as shell", "call of its own", "or write its text to a file"},
			[]string{"--body-file", "-F", "gh pr create/ready", "split it into plain commands"}},
		{"a file written, after a clone", cloneThen + doc("cat > @tmp@/a.md", proseBody) + "\nbash @tmp@/a.md" + openAfter,
			[]string{"here-document of this command that may be run as a script does not parse", "call of its own"},
			[]string{"--body-file", "gh pr create/ready"}},
		{"a document fed to bash", doc("bash", pyBody) + openAfter,
			[]string{"call of its own"},
			[]string{"--body-file", "gh pr create/ready"}},
		{"a commit message", doc("git commit -m x -e", proseBody) + openAfter,
			[]string{"does not parse", "--body-file or -F instead of a heredoc"},
			nil},
		{"a message substituted into a commit", "git commit -m \"$(" + doc("cat", proseBody) + "\n)\"" + openAfter,
			[]string{"does not parse", "--body-file or -F instead of a heredoc"},
			nil},
	} {
		code, stderr, _ := fx.run(bashPayload(strings.ReplaceAll(tc.command, "@tmp@", fx.tmp), fx.repo["reviewed"]), invocation{entrypoint: cli(), procCwd: fx.tmp})
		if code != refused || !strings.HasPrefix(stderr, "Refused:") {
			t.Errorf("%s: exit %d, want %d (%.300s)", tc.name, code, refused, stderr)
			continue
		}
		for _, want := range tc.want {
			if !strings.Contains(stderr, want) {
				t.Errorf("%s: %q lacks %q", tc.name, strings.TrimSpace(stderr), want)
			}
		}
		for _, absent := range tc.absent {
			if strings.Contains(stderr, absent) {
				t.Errorf("%s: %q names %q", tc.name, strings.TrimSpace(stderr), absent)
			}
		}
	}
}

// TestGlobSpelling pins which words of a program count as a glob that spells a trigger word.
func TestGlobSpelling(t *testing.T) {
	for _, text := range []string{"p?sh", "g[i]t", "g*", "cr*e", "[g]h", "p[!x]sh", "*sh", "g?t", "--no-v*", "pu*", "ne?", "re[a-c]dy", "P?SH"} {
		if !globSpelled(text) {
			t.Errorf("%q is not read as a trigger word", text)
		}
	}
	for _, text := range []string{"x[0]", "*args", "**kw", "[git", "git]", "a*b", "print(*x)", "y[i]", "[1, 2]", "*", "?", "[]", "a?", "*.py", "x[i][j]", "[x]it", "pus", "gits"} {
		if globSpelled(text) {
			t.Errorf("%q is read as a trigger word", text)
		}
	}
	for _, tc := range []struct {
		pattern, word string
		want          bool
	}{
		{"p?sh", "push", true}, {"p*", "pr", true}, {"*", "", true}, {"[a-c]x", "bx", true}, {"[!a-c]x", "bx", false},
		{"[]]x", "]x", true}, {"[a", "[a", true}, {"a*b*c", "aXbYc", true}, {"a*b*c", "aXbY", false}, {"?", "", false},
	} {
		if got := globMatches(tc.pattern, tc.word); got != tc.want {
			t.Errorf("globMatches(%q, %q) = %v, want %v", tc.pattern, tc.word, got, tc.want)
		}
	}
}

// TestHubOpensPullRequestsLikeGh pins that hub is read as git and as gh: `hub pull-request` is
// `gh pr create`, whatever wraps it.
func TestHubOpensPullRequestsLikeGh(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"hub pull-request":            "hub pull-request -m x",
		"hub pull-request, a path":    "/usr/bin/hub pull-request -m x",
		"hub pr create":               "hub pr create",
		"hub api to pulls":            "hub api repos/nicodarge/unreviewed/pulls -f head=feat -f base=production -f title=t",
		"hub pull-request, wrapped":   "env hub pull-request -m x",
		"hub pull-request with -c":    "hub -c user.name=x pull-request -m x",
		"hub pull-request, in a list": "true && hub pull-request -F f",
		"hub pull-request for a head": "hub pull-request -h feat -m x",
		"hub with a glued head":       "hub pull-request -hfeat -m x",
		"hub pull-request, xargs":     "echo x | xargs hub pull-request -m",
	}, "@unreviewed@", refused, "no pr-reviewer verdict")
	runCases(t, fx, map[string]string{
		"hub pull-request with -C":  "hub -C . pull-request -m x",
		"hub pull-request, git-dir": "hub --git-dir .git pull-request -m x",
	}, "@unreviewed@", refused, "Refused:")
	runCases(t, fx, map[string]string{
		"hub pull-request, reviewed":   "hub pull-request -m x",
		"hub -c, reviewed":             "hub -c user.name=x pull-request -m x",
		"hub status":                   "hub ci-status",
		"hub pr list":                  "hub pr list",
		"hub pull-request in a string": "echo hub pull-request",
	}, "@reviewed@", allowed, "")
	runCases(t, fx, map[string]string{
		"gh pr create for the same head":     "gh pr create --head feat -m x",
		"hub pull-request for the same head": "hub pull-request -h feat -m x",
	}, "@reviewed@", allowed, "")
}

// TestHubPullRequestIsAnOpening pins that a command that runs hub's pull-request counts as one that opens
// a pull request, for the rules that refuse a command word built at run time next to one.
func TestHubPullRequestIsAnOpening(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"a word built at run time after a hub call": "hub pull-request -m x\n\"$X\" arg",
		"a word built at run time before it":        "\"$X\" arg\nhub pull-request -m x",
	}, "@reviewed@", refused, "Refused:")
	runCases(t, fx, map[string]string{
		"the same words without hub": "echo x\n\"$X\" arg",
	}, "@reviewed@", allowed, "")
}
