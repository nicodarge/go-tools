package prreviewguard

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// TestGlobsInGhAndGitWordsAreRunTimeText pins the unquoted globs that expand to a gh or git word, or to
// the option of a push around the hooks, in a call that would otherwise read as harmless.
func TestGlobsInGhAndGitWordsAreRunTimeText(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"create with a ?":                         "gh pr cr?ate --fill",
		"create with a bracket expression":        "gh pr cr[e]ate --fill",
		"create with a *":                         "gh pr cr*e --fill",
		"create behind a glob subcommand":         "gh p? create --fill",
		"ready with a ?":                          "gh pr rea?y 12",
		"gh pr with a glob verb and a number":     "gh pr c* 12",
		"a glob in the command word":              "g? pr create --fill",
		"a glob in the command word and the verb": "g? p? cr?ate --fill",
		"a variable command word, a glob verb":    "$GH p? create --fill",
		"a glob git command word":                 "g?t push --no-verify origin feat",
		"a glob git command word, a glob push":    "g?t p?sh origin feat",
		"--no-verify with a ?":                    "git push --no-ver?fy origin feat",
		"--no-verify with a *":                    "git push --no-v* origin feat",
		"a glob push subcommand":                  "git pu?h --no-verify origin feat",
		"a glob configuration key":                "git -c core.hooksPa?h=/dev/null push origin feat",
		"a glob configuration key in config":      "git config core.hooksPa?h /dev/null",
		"a glob key in --config-env":              "git --config-env=core.hooksPa?h=X push origin feat",
		"an option glob that may take a value":    "git -? x push --no-verify origin feat",
		"an option glob before gh pr create":      "gh -? x pr create --fill",
		"a glob as the push argument":             "git push origin *",
		"a glob endpoint of an api call":          "gh api -X POST repos/o/r/pu?ls -f head=feat -f base=main",
		"hub with a glob subcommand":              "hub pull-requ?st -m x",
		"a glob wrapped in sudo":                  "sudo gh pr cr?ate --fill",
		"a * as the -C value":                     "git -C * --no-verify",
		"a [ap]* as the -C value":                 "git -C [ap]* --no-verify",
		"a ?* as the -C value":                    "git -C ?* --no-verify",
		"a * as the --git-dir value":              "git --git-dir * --no-verify",
		"a * as the --work-tree value":            "git --work-tree * --no-verify",
		"a * as the --namespace value":            "git --namespace * --no-verify",
		"a * as the -C value behind env":          "env git -C * --no-verify",
		"a * as the -R value after pr":            "gh pr -R * --fill",
		"a * as the -R value":                     "gh -R * pr list",
		"a -* as the -R value":                    "gh -R -* a/b pr create --fill",
		"a -* as the --repo value":                "gh --repo -* a/b pr create --fill",
		"a -* as the -R value after pr":           "gh pr -R -* a/b create --fill",
		"a -* as the --hostname value":            "gh --hostname -* x pr ready 5",
		"a --* as the -R value":                   "gh -R --* a/b pr create --fill",
		"a quoted dash before a glob":             "gh -R '-'* a/b pr create --fill",
		"an escaped dash before a glob":           "gh -R \\-* a/b pr create --fill",
		"a dash and a bracket expression":         "gh -R -[a-z] a/b pr create --fill",
		"an option name before a glob":            "gh -R -R* a/b pr create --fill",
		"a -* as the -H value after pr":           "gh pr -H -* x create --fill",
		"a * as the -H value of api":              "gh api -H * repos/o/r/pulls -X POST",
		"a -* after an earlier -R":                "gh -R x -R -* a/b pr create --fill",
		"a p* as the -R value":                    "gh -R p* a/b pr list",
		"a [p]* as the -R value":                  "gh -R [p]* a/b pr list",
		"an escaped p before a glob":              "gh -R \\p* a/b pr list",
		"a -* as the -C value":                    "git -C -* status",
		"a glob in a subshell":                    "(gh pr cr?ate --fill)",
		"a glob in a substitution":                "echo $(gh pr cr?ate --fill)",
		"a glob after a pipe":                     "echo x | gh pr cr?ate --fill",
	}, "@unreviewed@", refused, "Refused:")
	runCases(t, fx, map[string]string{
		"a glob create in a foreign clone": "gh pr cr?ate --fill",
	}, "@foreign@", refused, "Refused:")
	runCases(t, fx, map[string]string{
		"a POSIX class in the verb":                                    "gh pr cre[[:alpha:]]te --fill",
		"a POSIX class that is the whole verb":                         "gh pr [[:lower:]]reate --fill",
		"a POSIX class in the subcommand":                              "gh p[[:lower:]] create --fill",
		"an equivalence class in the verb":                             "gh pr cre[[=a=]]te --fill",
		"a collating symbol in the verb":                               "gh pr cre[[.a.]]te --fill",
		"a POSIX class in --no-verify":                                 "git push --no-ver[[:lower:]]fy origin feat",
		"a POSIX class in a configuration key":                         "git config core.hooksPat[[:lower:]] /x",
		"a glob send-pack":                                             "git s?nd-pack /x feat",
		"a glob send-pack with a ? at the end":                         "git send-pa?k /x feat",
		"a glob send-pack with a star":                                 "git s*pack /x feat",
		"a glob send-pack, a short prefix":                             "git sen* /x feat",
		"a glob hub command":                                           "h?b pull-request -m x",
		"a glob hub command with a leading ?":                          "?ub pull-request -m x",
		"a glob hub command with a bracket":                            "h[u]b pull-request -m x",
		"a glob hub command behind env":                                "env h?b pull-request -m x",
		"a glob hub command behind sudo":                               "sudo h?b pull-request -m x",
		"a head glued to a variable":                                   "gh pr create -H$X --fill",
		"a head glued to a quoted variable":                            "gh pr create -H\"$X\" --fill",
		"a head glued to a substitution":                               "gh pr create -H$(git branch --show-current) --fill",
		"a head glued to a variable after a flag":                      "gh pr create --fill -H$B",
		"a head glued to a braced variable":                            "gh pr create -H${X} --fill",
		"a head glued to a glob":                                       "gh pr create -t x -H* --fill",
		"an empty -R takes the next word":                              "gh -R$X a/b pr create --fill",
		"an empty -R after pr":                                         "gh pr -R$X a/b create --fill",
		"an empty -H takes the next word":                              "gh -H$X b pr create --fill",
		"an empty -R, a name, then create":                             "gh -R$X x pr create",
		"an empty -H after pr":                                         "gh pr -H$X x create",
		"an empty -R value as a separate word":                         "gh -R $E a/b pr create --fill",
		"an empty -H value as a separate word":                         "gh -H $E b pr create",
		"an empty -R value after pr":                                   "gh pr -R $E a/b create --fill",
		"an empty -R value before pr ready":                            "gh -R $E nicodarge/unrev pr ready 1",
		"an empty -C value in a push":                                  "git -C $E /x push --no-verify origin feat",
		"an empty --git-dir value in a push":                           "git --git-dir $E /x push --no-verify origin feat",
		"an empty -c value in a push":                                  "git -c $E x push --no-verify",
		"a quoted option name in a brace alternative":                  "gh -R {a,'-R'} a/b pr create --fill",
		"a double-quoted option name in a brace alternative":           "gh -R {a,\"-R\"} a/b pr create --fill",
		"an ANSI-C option name in a brace alternative":                 "gh -R {a,$'-R'} a/b pr create --fill",
		"a substitution in a brace alternative":                        "gh -R {a,$(echo -R)} a/b pr create --fill",
		"a variable in a brace alternative":                            "d=-R; gh -R {a,$d} a/b pr create --fill",
		"a variable and a glob after a brace list":                     "d=' -R'; gh -R {a,$d}* a/b pr create --fill",
		"a quoted dash and a glob in a brace alternative":              "gh -R {a,\"-\"*} a/b pr create --fill",
		"a quote inside a brace alternative":                           "gh -R {a,-\"R\"} a/b pr create --fill",
		"a double-quoted option name in a brace alternative of git -C": "git -C {a,\"-C\"} y push --no-verify",
		"a quoted option name in a brace alternative of git -C":        "git -C {a,'-C'} y push --no-verify",
		"a braced variable in a brace alternative of git -C":           "x=; git -C {a,${x}-C} y push --no-verify",
		"a run-time part after the slash, git":                         "d=\" \"; git -C a/$d-* x push --no-verify",
		"a glob and a run-time part after the slash, git":              "d=\" -C\"; git -C a/*$d x push --no-verify",
		"a run-time part after the slash, gh":                          "d=\" \"; gh -R a/$d-* a/b pr create --fill",
		"a glob and a run-time part after the slash, gh":               "d=\" -R\"; gh -R a/*$d a/b pr create --fill",
		"a slash in IFS":                                               "IFS=/; d=/; gh -R a/$d-* a/b pr create --fill",
		"a dash escaped as a hex code":                                 "gh -R $'\\x2d'* a/b pr create --fill",
		"a dash escaped as an octal code":                              "gh -R $'\\055'* a/b pr create --fill",
		"a dash in an ANSI-C word":                                     "gh -R $'-'* a/b pr create --fill",
		"a hex dash in git -C":                                         "git -C $'\\x2d'* a push --no-verify",
		"a dash in a brace alternative":                                "gh -R {a/,-}* a/b pr create --fill",
		"a slash first in a brace alternative":                         "gh -R {/x,-R}* a/b pr create --fill",
		"a slash inside a brace alternative":                           "gh -R {x/a,-R}* a/b pr create --fill",
		"a dash in a brace alternative of git -C":                      "git -C {x/,-}* a push --no-verify",
		"a brace list with no glob that names an option":               "gh -R {a,-R} a/b pr create --fill",
		"a dash before a slash and a glob":                             "gh -R -*/x a/b pr create --fill",
		"an empty -R value from a quoted $@":                           `gh -R "$@" a/b pr create --fill`,
		"an empty -R value from a quoted array":                        `gh -R "${E[@]}" a/b pr create --fill`,
		"an empty -R value from a quoted slice":                        `gh -R "${@:2}" a/b pr create --fill`,
		"an empty -R value from an array slice":                        `gh -R "${E[@]:1}" a/b pr create --fill`,
		"an empty -R value after pr, quoted $@":                        `gh pr -R "$@" a/b create --fill`,
		"an empty -C value from a quoted $@":                           `git -C "$@" /x push --no-verify origin feat`,
		"an empty -C value from a quoted array":                        `git -C "${E[@]}" /x push --no-verify origin feat`,
		"an empty -C value from the array keys":                        `git -C "${!E[@]}" /x push --no-verify origin feat`,
		"an empty -C value from the names":                             `git -C "${!P@}" /x push --no-verify origin feat`,
		"an empty -c value from a quoted $@":                           `git -c "$@" x push --no-verify origin feat`,
		"an extended pattern as the pr verb":                           "shopt -s extglob\ngh pr !(zzz) --fill",
		"an extended pattern as the subcommand":                        "shopt -s extglob\ngh !(zzz) create --fill",
		"an extended pattern naming create":                            "shopt -s extglob\ngh pr @(create|zzz) --fill",
		"an extended pattern as a push argument":                       "shopt -s extglob\ngit push --no-verify !(zzz) feat",
		"an extended pattern as the git command":                       "shopt -s extglob\ngit !(zzz) --no-verify origin feat",
		"an extended pattern after -C":                                 "shopt -s extglob\ngit -C /x !(zzz) origin feat",
		"a -C glob that vanishes under nullglob":                       "shopt -s nullglob\ngit -C /x/*zz a/b push --no-verify origin feat",
		"nullglob spelled with a single-quote pair":                    "shopt -s null''glob\ngh -R zz* a/b pr create --fill",
		"nullglob spelled with a double-quote pair":                    "shopt -s null\"\"glob\ngh -R zz* a/b pr create --fill",
		"nullglob spelled with a backslash":                            "shopt -s null\\glob\ngh -R zz* a/b pr create --fill",
		"nullglob spelled with a backslash inside":                     "shopt -s nullgl\\ob\ngh -R zz* a/b pr create --fill",
		"nullglob with a quote pair after the n":                       "shopt -s n''ullglob\ngh -R zz* a/b pr create --fill",
		"nullglob with a quoted last letter":                           "shopt -s nullglo'b'\ngh -R zz* a/b pr create --fill",
		"nullglob with a variable in it":                               "E=\nshopt -s null$E''glob\ngh -R zz* a/b pr create --fill",
		"nullglob in an ANSI-C word":                                   "shopt -s $'null\\x67lob'\ngh -R zz* a/b pr create --fill",
		"nullglob from bash -O":                                        "bash -O null''glob -c 'gh -R zz* a/b pr create --fill'",
		"nullglob in a bash -c script":                                 "bash -c 'shopt -s null''glob; gh -R zz* a/b pr create --fill'",
		"a brace list with globs after -C":                             "shopt -s nullglob\ngit -C {zz*,y*} /x push --no-verify origin feat",
		"a glob before a brace list after -C":                          "shopt -s nullglob\ngit -C zz*{a,b} /x push --no-verify origin feat",
		"a glob after a brace list after -C":                           "shopt -s nullglob\ngit -C {zz,yy}* /x push --no-verify origin feat",
		"a glob in a brace item after -C":                              "shopt -s nullglob\ngit -C zz{*,?} /x push --no-verify origin feat",
		"a brace list with globs after -R":                             "shopt -s nullglob\ngh -R {zz*,yy*} a/b pr create --fill",
		"a brace list and a ? after -R":                                "shopt -s nullglob\ngh -R {zz,yy}? a/b pr create --fill",
		"nullglob with a glob in the operand":                          "shopt -s nullg*\ngh -R zz* a/b pr create --fill",
		"nullglob with a bracket expression in the operand":            "shopt -s nullg[l]ob\ngh -R zz* a/b pr create --fill",
		"nullglob with a ? in the operand":                             "shopt -s ?ullglob\ngh -R zz* a/b pr create --fill",
		"nullglob with a lone n*":                                      "shopt -s n*\ngh -R zz* a/b pr create --fill",
		"nullglob from bash -O with a glob":                            "bash -O nullg* -c 'gh -R zz* a/b pr create --fill'",
		"nullglob from bash -O with a variable":                        "bash -O \"$O\" -c 'gh -R zz* a/b pr create --fill'",
		"nullglob from BASHOPTS built from a variable":                 "X=null; env BASHOPTS=${X}glob bash -c 'gh -R zz* a/b pr create --fill'",
		"nullglob from BASHOPTS built from two variables":              "X=null; Y=glob; env BASHOPTS=$X$Y bash -c 'gh -R zz* a/b pr create --fill'",
		"a -R glob that vanishes under nullglob":                       "shopt -s nullglob\ngh -R *zz a/b pr create --fill",
	}, "@reviewed@", refused, "Refused:")
	runCases(t, fx, map[string]string{
		"a blind gh option names the quoting":  "gh -R $X a/b pr list",
		"a blind git option names the quoting": "git -C $X /x push origin feat",
	}, "@reviewed@", refused, "quote the value")
}

// TestEverydayGlobsStayAllowed pins the globs that cannot spell a gh or git word, or that follow a
// command whose arguments are text.
func TestEverydayGlobsStayAllowed(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"git add of a source glob":                         "git add *.go",
		"git add of a directory glob":                      "git add src/p*",
		"git diff of a quoted glob":                        "git diff -- '*.md'",
		"git log of a path glob":                           "git log -- src/*",
		"gh pr view":                                       "gh pr view 12",
		"a branch glob in a push":                          "git push origin feat-*",
		"ls of a glob before git status":                   "ls g* && git status",
		"rm of globs before a push":                        "sudo rm -rf * ; git push origin feat",
		"echo of globs":                                    "echo p* r* n*",
		"a loop over a glob":                               "for f in r*; do echo $f; done",
		"a quoted glob":                                    "git log --grep='cr?ate' --oneline",
		"a glob in a commit message":                       "git commit -m 'fix: gh pr cr?ate is read' && git push origin feat",
		"find with a quoted glob":                          "find . -name 'p*' -print",
		"a variable command with a path glob":              "$CC main.c src/*.c",
		"a glob that spells a word, twice":                 "npm *est *",
		"two globs after make":                             "make *est *est",
		"two prefixes after cp":                            "cp pu* ne* /tmp/d",
		"git with an option built at run time":             "git -$X status",
		"a quoted $* is one word":                          `gh -R "$*" pr list`,
		"a quoted array joined is one word":                `git -C "${E[*]}" /x log`,
		"a quoted length is one word":                      `git -C "${#E[@]}" /x log`,
		"a quoted $@ glued to text":                        `git -C ".$@" /x log`,
		"an integer variable":                              "declare -i n=3; git log -n $n",
		"an integer variable with flags":                   "declare -ir n=3; git log -n $n",
		"the names with a prefix":                          "echo ${!prefix*}; git log",
		"the keys of an array":                             `echo "${!arr[@]}"; git log`,
		"an extended pattern in ls":                        "shopt -s extglob\nls !(zzz)",
		"an extended pattern in rm":                        "shopt -s extglob\nrm -f !(keep)",
		"an extended pattern in git add":                   "shopt -s extglob\ngit add !(zzz)",
		"a glob in ls under nullglob":                      "shopt -s nullglob\nls *.zzz",
		"a glob in git add under nullglob":                 "shopt -s nullglob\ngit add *.zzz",
		"a wrapper and a glob under nullglob":              "shopt -s nullglob\nsudo cp *.conf /etc/x/; git push origin feat",
		"sudo chown under nullglob":                        "shopt -s nullglob\nsudo chown x *.go",
		"env and make under nullglob":                      "shopt -s nullglob\nenv FOO=1 make *.o",
		"a brace glob in git add under nullglob":           "shopt -s nullglob\ngit add {a,b}*.go",
		"a glob -C value that cannot spell a word":         "git -C src/* status",
		"a glob -C value with a literal prefix":            "git -C foo* status",
		"a glob -R value after the subcommand":             "gh pr view 3 -R nico*/foo",
		"a glob --repo value with a long literal prefix":   "gh --repo nicodarge/go-* pr list",
		"a glob -R value, a long literal prefix":           "gh -R go-* pr list",
		"a glob -C value after a slash":                    "git -C nicodarge/* status",
		"a glob -C value after a directory":                "git -C proj/c* status",
		"a glob -C value after a variable and a slash":     "git -C \"$d\"/* status",
		"a glob -R value after a variable and a slash":     "gh -R \"$o\"/* pr list",
		"a brace list after a directory":                   "git -C a/{x,y} status",
		"a brace list after a home directory":              "git -C ~/Project/{a,b} status",
		"a brace list after a quoted variable and a slash": "git -C \"$d\"/{a,b} status",
		"a brace list after a repository name":             "git -C nicodarge/{a,b} status",
		"a glob -R value with a literal prefix":            "gh -R foo* pr list",
		"shopt -q before an ls":                            "shopt -q globstar && echo x; ls *.go",
		"shopt of other options with a glob after":         "shopt -s extglob dotglob; git add *.go",
		"a glob -C value without nullglob":                 "git -C /x/*zz a/b log",
	}, "@unreviewed@", allowed, "")
}

// TestSubscriptsAreRunAsShell pins the builtins and tests that run the command substitution of an
// array subscript, even one that is quoted.
func TestSubscriptsAreRunAsShell(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"printf -v":                             "printf -v 'a[$(gh pr create --fill)]' x",
		"printf -v, glued":                      "printf -v'a[$(gh pr create --fill)]' x",
		"printf -v after builtin":               "builtin printf -v 'a[$(gh pr create --fill)]' x",
		"read":                                  "read 'a[$(gh pr create --fill)]' <<< x",
		"let":                                   "let 'a[$(gh pr create --fill)]=1'",
		"let, double quoted":                    "let \"a[\\$(gh pr create --fill)]=1\"",
		"an assignment with a quoted subscript": "declare -a a; a['$(gh pr create --fill)']=1",
		"an appended element":                   "a['$(gh pr create --fill)']+=1",
		"declare":                               "declare 'a[$(gh pr create --fill)]=1'",
		"typeset":                               "typeset 'a[$(gh pr create --fill)]=1'",
		"local":                                 "f() { local 'a[$(gh pr create --fill)]=1'; }; f",
		"declare -i with a value":               "declare -i x='a[$(gh pr create --fill)]'",
		"an array literal":                      "a=(['$(gh pr create --fill)']=1)",
		"an element value evaluated later":      "a=('y[$(gh pr create --fill)]'); (( a[0] ))",
		"[[ -v":                                 "[[ -v 'a[$(gh pr create --fill)]' ]]",
		"[[ -eq":                                "[[ 'a[$(gh pr create --fill)]' -eq 1 ]]",
		"[ -v":                                  "[ -v 'a[$(gh pr create --fill)]' ]",
		"test -v":                               "test -v 'a[$(gh pr create --fill)]'",
		"command test -v":                       "command test -v 'a[$(gh pr create --fill)]'",
		"a parameter expansion subscript":       "echo ${a['$(gh pr create --fill)']}",
		"a variable used in an arithmetic":      "x='a[$(gh pr create --fill)]'; (( x ))",
		"a variable fed to let":                 "x='a[$(gh pr create --fill)]'; let x",
		"a variable fed to printf -v":           "x='a[$(gh pr create --fill)]'; printf -v \"$x\" y",
		"a variable fed to read":                "x='a[$(gh pr create --fill)]'; read \"$x\" <<< y",
		"a variable fed to declare":             "x='a[$(gh pr create --fill)]'; declare \"$x=1\"",
		"a variable fed to [[ -eq":              "x='a[$(gh pr create --fill)]'; [[ $x -eq 1 ]]",
		"a push in a subscript":                 "printf -v 'a[$(git push --no-verify)]' x",
		"a subscript that does not parse":       "printf -v 'a[$(' x; git push origin feat",
	}, "@unreviewed@", refused, "Refused:")
}

// TestArithmeticReadsQuotedSubscripts pins the arithmetic contexts that run the command substitution of
// a quoted name, and the indirect routes to one when the command evaluates arithmetic anywhere.
func TestArithmeticReadsQuotedSubscripts(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"an arithmetic command":                          "(( 'a[$(gh pr create --fill)]' ))",
		"an assignment in an arithmetic":                 "(( x = 'a[$(gh pr create --fill)]' + 1 ))",
		"an arithmetic expansion":                        "echo $(( 1 + 'a[$(gh pr create --fill)]' ))",
		"a bracket arithmetic expansion":                 "echo $['a[$(gh pr create --fill)]']",
		"a slice offset":                                 "x=1; echo ${x:'a[$(gh pr create --fill)]'}",
		"a slice length":                                 "x=1; echo ${x:0:'a[$(gh pr create --fill)]'}",
		"a C-style loop":                                 "for (( i='a[$(gh pr create --fill)]'; i<1; i++ )); do :; done",
		"a loop word evaluated later":                    "for i in 'a[$(gh pr create --fill)]'; do (( i )); done",
		"a positional parameter":                         "set -- 'a[$(gh pr create --fill)]'; (( $1 ))",
		"a function argument":                            "f() { (( $1 )); }; f 'a[$(gh pr create --fill)]'",
		"a value printed to a variable":                  "printf -v x '%s' 'a[$(gh pr create --fill)]'; (( x ))",
		"a value passed through a substitution":          "x=$(echo 'a[$(gh pr create --fill)]'); (( x ))",
		"a select word":                                  "select i in 'a[$(gh pr create --fill)]'; do (( i )); break; done <<< 1",
		"a nameref":                                      "x='a[$(gh pr create --fill)]'; declare -n r=x; (( r ))",
		"an element named by a loop variable":            "for n in 'a[$(gh pr create --fill)]'; do echo ${arr[n]}; done",
		"an element assigned by a variable":              "n='a[$(gh pr create --fill)]'; arr[$n]=1",
		"local -n":                                       "f() { local -n r=$1; r=1; }; f 'a[$(gh pr create --fill)]'",
		"declare -n":                                     "f() { declare -n r=$1; r=1; }; f 'a[$(gh pr create --fill)]'",
		"read of a loop variable":                        "for n in 'a[$(gh pr create --fill)]'; do read \"$n\" <<< 1; done",
		"declare of an argument":                         "f() { declare \"$1=1\"; }; f 'a[$(gh pr create --fill)]'",
		"local of an argument":                           "f() { local \"$1=1\"; }; f 'a[$(gh pr create --fill)]'",
		"an element named by a braced variable":          "for n in 'a[$(gh pr create --fill)]'; do echo ${arr[${n}]}; done",
		"an element named by an argument sum":            "f() { echo ${arr[$1+0]}; }; f 'a[$(gh pr create --fill)]'",
		"an element assigned by an argument and a space": "f() { arr[$1 ]=1; }; f 'a[$(gh pr create --fill)]'",
		"an element named by all arguments":              "f() { echo ${arr[$*]}; }; f 'a[$(gh pr create --fill)]'",
		"an element named by a sum":                      "for n in 'a[$(gh pr create --fill)]'; do echo ${arr[n+0]}; done",
		"an element assigned by a sum":                   "for n in 'a[$(gh pr create --fill)]'; do arr[n+0]=1; done",
		"an integer variable assigned a variable":        "declare -i x; v='a[$(gh pr create --fill)]'; x=$v",
		"an integer variable, typeset, quoted":           "typeset -i y; v='a[$(gh pr create --fill)]'; y=\"$v\"",
		"an integer variable with a value":               "v='a[$(gh pr create --fill)]'; declare -i x=$v",
		"an integer variable appended to":                "v='a[$(gh pr create --fill)]'; declare -i y=1; y+=$v",
		"an integer variable assigned a braced variable": "declare -i y; v='a[$(gh pr create --fill)]'; y=${v}",
		"an integer variable with another flag first":    "declare -x -i y; v='a[$(gh pr create --fill)]'; y=$v",
		"an integer variable local to a function":        "f() { local -i y; y=$1; }; f 'a[$(gh pr create --fill)]'",
		"an integer variable and an eval":                "declare -i y; v='a[$(gh pr create --fill)]'; eval y=$v",
		"an indirect expansion":                          "v='a[$(gh pr create --fill)]'; echo ${!v}",
		"an indirect expansion, quoted":                  "v='a[$(gh pr create --fill)]'; echo \"${!v}\"",
		"the @P transformation":                          "v='$(gh pr create --fill)'; echo ${v@P}",
		"the @P transformation, quoted":                  "v='$(gh pr create --fill)'; echo \"${v@P}\"",
	}, "@unreviewed@", refused, "Refused:")
}

// TestNestedSubscriptsDoNotMultiply pins that a quoted subscript nested in a substitution, sixty levels
// deep around a body, is read in time proportional to its size: the shape that doubled the work at each
// level and ran the hook out of memory and out of its deadline.
func TestNestedSubscriptsDoNotMultiply(t *testing.T) {
	fx := bypassFixture(t)
	command := ": " + strings.Repeat("x ", 20000)
	for range 60 {
		command = `[[ "a[$(` + command + `)]" -eq 1 ]]`
	}
	began := time.Now()
	code, stderr, _ := fx.run(bashPayload(command+"; git push origin feat", fx.repo["unreviewed"]), invocation{entrypoint: cli(), procCwd: fx.tmp})
	if elapsed := time.Since(began); elapsed > wallBound(5*time.Second) {
		t.Errorf("took %s", elapsed)
	}
	if code != allowed {
		t.Errorf("exit %d, want %d (%.200s)", code, allowed, stderr)
	}
}

// TestRepeatedSubscriptsAreReadOnce pins that the same subscript text, repeated far past the limit on the
// text read again, is read once and so does not count against it.
func TestRepeatedSubscriptsAreReadOnce(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"the same subscript twenty-five thousand times": strings.Repeat("printf -v 'a[$(echo hi)]' x; ", 25000) + "git push origin feat",
	}, "@unreviewed@", allowed, "")
}

// TestSubscriptTextIsBounded pins the refusal of a command that holds more text to read again than the
// guard reads.
func TestSubscriptTextIsBounded(t *testing.T) {
	fx := bypassFixture(t)
	var sb strings.Builder
	padding := strings.Repeat("x", 100)
	for index := 0; sb.Len() < 2*maxSubscriptBytes; index++ {
		fmt.Fprintf(&sb, "printf -v 'a[$(echo %d %s)]' x; ", index, padding)
	}
	runCases(t, fx, map[string]string{
		"more subscript text than the limit": sb.String() + "echo 'gh pr create'",
	}, "@unreviewed@", refused, "Refused:")
}

// TestSubscriptsThatAreText pins the commands that name a substitution in a subscript without bash
// running it, and the everyday subscripts and arithmetic.
func TestSubscriptsThatAreText(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"echo of the text":                     "echo 'a[$(gh pr create --fill)]'",
		"export of the text":                   "export 'a[$(gh pr create --fill)]=1'",
		"printf of a value":                    "printf '%d' 'a[$(gh pr create --fill)]'",
		"a commit message":                     "git commit -m 'docs: a[$(git push --no-verify)] in subscripts'",
		"a harmless substitution in printf -v": "printf -v 'a[$(echo hi)]' x",
		"an element named by a command":        "arr[$(date +%s)]=1",
		"a numeric subscript":                  "a[$n]=3",
		"an arithmetic":                        "(( a[i] + 1 ))",
		"an associative array":                 "declare -A a=([k]=v)",
		"a set test":                           "[[ -v m[x] ]]",
		"a quoted key":                         "declare -A m; m['k']=v; echo ${m['k']}",
		"let of plain arithmetic":              "let 'n=n+1'",
		"read of a name":                       "read line <<< x",
		"a loop over a substitution":           "for f in $(ls); do echo $f; done",
		"a nested double-quoted subscript":     "[[ \"a[$([[ \"b[$(date)]\" -eq 1 ]])]\" -eq 1 ]]; git push origin feat",
		"a commit message with a subscript":    "git commit -m 'x a[$(gh pr create --fill)] y'",
		"printf of a subscript":                "printf '%s\\n' 'a[$(gh pr create --fill)]'",
		"a quoted separate -R value":           "gh -R \"$REPO\" pr list",
		"a quoted separate -C value":           "git -C \"$dir\" push origin feat",
		"an unquoted -C value before status":   "git -C $dir status",
		"a prompt without a subscript":         "PS4='$(date) '; set -x; true",
	}, "@unreviewed@", allowed, "")
}

// TestNestedAndRunTimeBraceWordsShiftTheSubcommand pins brace words that bash expands to words which take the next word as an option value: a nested brace whose inner pair is not the first, and a part built at run time inside or after the braces.
func TestNestedAndRunTimeBraceWordsShiftTheSubcommand(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"brace 1":  "gh -R {a,-R,{,}} y pr create",
		"brace 2":  "gh -R {a,{-R,{,}}} y pr create",
		"brace 3":  "gh -R {a,-R,{,}{,}} y pr create",
		"brace 4":  "git -C {a,-C,{,}} y push --no-verify origin feat",
		"brace 5":  "git -C {a,-C,{,}} /x push --no-verify origin feat",
		"brace 6":  "gh -R {a,\"-R\",{,}} y pr create",
		"brace 7":  "d=' push'; git -C a/{$d,x} --no-verify origin feat",
		"brace 8":  "d=' pr create'; gh -R a/{$d,x} --fill",
		"brace 9":  "gh -R a/{$(echo ' pr create'),x} --fill",
		"brace 10": "d=' push'; git -C a/{x,y}$d --no-verify origin feat",
		"brace 11": "set -- a push; git -C a/{\"$@\",x} --no-verify origin feat",
		"brace 12": "d=' push'; git -C ./{$d,x} --no-verify origin feat",
		"brace 13": "IFS=x; d=axpush; git -C a/{$d,x} --no-verify origin feat",
		"brace 14": "d=' push'; git -C a/{{$d,y},x} --no-verify origin feat",
	}, "@unreviewed@", refused, "Refused:")
	runCases(t, fx, map[string]string{
		"brace 15":        "git -C a/{x,{y,z}} push origin feat",
		"brace 16":        "git -C a/{x,y} push origin feat",
		"brace 17":        "git -C ~/Project/{a,b} push origin feat",
		"brace 18":        "d=x; git -C \"$d\"/{a,b} push origin feat",
		"brace 19":        "gh -R a/{x,y} pr list",
		"brace relaxed 1": "git push origin feat-{a,b}",
		"brace relaxed 2": "git -c user.name={a,b} status",
		"brace relaxed 3": "gh --repo={a,-R} y pr create",
	}, "@unreviewed@", allowed, "")
}
