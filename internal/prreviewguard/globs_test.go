package prreviewguard

import "testing"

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
		"a glob in a subshell":                    "(gh pr cr?ate --fill)",
		"a glob in a substitution":                "echo $(gh pr cr?ate --fill)",
		"a glob after a pipe":                     "echo x | gh pr cr?ate --fill",
	}, "@unreviewed@", refused, "Refused:")
	runCases(t, fx, map[string]string{
		"a glob create in a foreign clone": "gh pr cr?ate --fill",
	}, "@foreign@", refused, "Refused:")
}

// TestEverydayGlobsStayAllowed pins the globs that cannot spell a gh or git word, or that follow a
// command whose arguments are text.
func TestEverydayGlobsStayAllowed(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"git add of a source glob":            "git add *.go",
		"git add of a directory glob":         "git add src/p*",
		"git diff of a quoted glob":           "git diff -- '*.md'",
		"git log of a path glob":              "git log -- src/*",
		"gh pr view":                          "gh pr view 12",
		"a branch glob in a push":             "git push origin feat-*",
		"ls of a glob before git status":      "ls g* && git status",
		"rm of globs before a push":           "sudo rm -rf * ; git push origin feat",
		"echo of globs":                       "echo p* r* n*",
		"a loop over a glob":                  "for f in r*; do echo $f; done",
		"a quoted glob":                       "git log --grep='cr?ate' --oneline",
		"a glob in a commit message":          "git commit -m 'fix: gh pr cr?ate is read' && git push origin feat",
		"find with a quoted glob":             "find . -name 'p*' -print",
		"a variable command with a path glob": "$CC main.c src/*.c",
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
		"a prompt that bash expands":            "PS4='$[$(gh pr create --fill)] '; set -x; :",
		"a push in a subscript":                 "printf -v 'a[$(git push --no-verify)]' x",
		"a subscript that does not parse":       "printf -v 'a[$(' x; gh pr create --fill",
	}, "@unreviewed@", refused, "Refused:")
}

// TestSubscriptsThatAreText pins the commands that name a substitution in a subscript without bash
// running it, and the everyday subscripts and arithmetic.
func TestSubscriptsThatAreText(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"echo of the text":                     "echo 'a[$(gh pr create --fill)]'",
		"export of the text":                   "export 'a[$(gh pr create --fill)]=1'",
		"read -a":                              "read -a 'a[$(gh pr create --fill)]' <<< x",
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
	}, "@unreviewed@", allowed, "")
}
