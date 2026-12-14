package prreviewguard

import (
	"os"
	"path/filepath"
	"testing"
)

// A restricted shell started behind a wrapper cannot cd, so a cd in what it runs does not move the call.
func TestARestrictedShellBehindAWrapperLosesItsCd(t *testing.T) {
	fx := bypassFixture(t)
	call := "'cd @reviewed@; gh pr create --fill'"
	runCases(t, fx, map[string]string{
		"env bash -r":                   "env bash -r -c " + call,
		"command bash -r":               "command bash -r -c " + call,
		"exec bash -r":                  "exec bash -r -c " + call,
		"timeout bash -r":               "timeout 5 bash -r -c " + call,
		"nohup bash -r":                 "nohup bash -r -c " + call,
		"sudo bash -r":                  "sudo bash -r -c " + call,
		"env -i bash -r":                "env -i bash -r -c " + call,
		"timeout, env, bash -r":         "timeout 5 env bash -r -c " + call,
		"a cluster with r":              "env bash -rc " + call,
		"bash --restricted":             "env bash --restricted -c " + call,
		"env rbash":                     "env rbash -c " + call,
		"command rbash":                 "command rbash -c " + call,
		"exec -a rbash bash":            "exec -a rbash bash -c " + call,
		"exec -a a path to rbash, bash": "exec -a /usr/bin/rbash bash -c " + call,
		"env --argv0=rbash bash":        "env --argv0=rbash bash -c " + call,
	}, "@unreviewed@", refused, "cannot determine")
	runCases(t, fx, map[string]string{
		"env bash":                "env bash -c " + call,
		"timeout bash":            "timeout 5 bash -c " + call,
		"exec -a another name":    "exec -a mybash bash -c " + call,
		"env with an assignment":  "env FOO=1 bash -c " + call,
		"a cd after a restricted": "env bash -r -c 'echo hi'; cd @reviewed@\ngh pr create --fill",
	}, "@unreviewed@", allowed, "")
}

// pushd moves the shell only for one operand that names a directory: with none it swaps with the stack, a
// number selects an entry, -n does not move, and an option may change how the operand is read.
func TestPushdIsReadOnlyForOneDirectory(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"pushd to a clone, then pushd": "pushd @reviewed@ >/dev/null; pushd\ngh pr create --fill",
		"pushd with no operand":        "pushd\ngh pr create --fill",
		"pushd +1":                     "pushd +1\ngh pr create --fill",
		"pushd -1":                     "pushd -1\ngh pr create --fill",
		"pushd -n":                     "pushd -n @reviewed@\ngh pr create --fill",
		"pushd -P":                     "pushd -P @reviewed@\ngh pr create --fill",
		"pushd of two directories":     "pushd @reviewed@ @tmp@\ngh pr create --fill",
		"pushd +0 after a pushd":       "pushd @reviewed@; pushd +0\ngh pr create --fill",
	}, "@reviewed@", refused, "cannot determine")
	runCases(t, fx, map[string]string{
		"pushd to a clone":                 "pushd @reviewed@ >/dev/null\ngh pr create --fill",
		"pushd -- to a clone":              "pushd -- @reviewed@\ngh pr create --fill",
		"pushd to a clone with a dot":      "pushd @reviewed@/. >/dev/null && gh pr create --fill",
		"pushd to a clone, a second pushd": "pushd @tmp@ >/dev/null; pushd @reviewed@ >/dev/null\ngh pr create --fill",
	}, "@unreviewed@", allowed, "")
}

// A glob among the options of set may spell -r or -P, so the cd after it is not read.
func TestAGlobAmongTheOptionsOfSetMaySpellARestriction(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"a bracket that spells no trigger":   "set -[Pr]; cd @reviewed@\ngh pr create --fill",
		"a question mark after r":            "set -r?; cd @reviewed@\ngh pr create --fill",
		"a question mark before a range":     "set -?[a-z]; cd @reviewed@\ngh pr create --fill",
		"a plus and a bracket":               "set +[r]; cd @reviewed@\ngh pr create --fill",
		"-o and a glob of physical":          "set -o phys*; cd @reviewed@\ngh pr create --fill",
		"-o and a bare star":                 "set -o *; cd @reviewed@\ngh pr create --fill",
		"a glob after -- given to the shell": "set -- *; cd @reviewed@\ngh pr create --fill",
	}, "@unreviewed@", refused, "cannot determine")
	runCases(t, fx, map[string]string{
		"set -e":              "set -e; cd @reviewed@\ngh pr create --fill",
		"set -e -u":           "set -e -u; cd @reviewed@\ngh pr create --fill",
		"set -o pipefail":     "set -o pipefail; cd @reviewed@\ngh pr create --fill",
		"positional operands": "set a b; cd @reviewed@\ngh pr create --fill",
	}, "@unreviewed@", allowed, "")
}

// unset and wait evaluate a quoted subscript as arithmetic, which can fail the statement or not run the rest.
func TestAQuotedSubscriptGivenToUnsetOrWaitMayDiscardTheLine(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"unset of a subscript":                   "unset 'PATH[1/0]'; cd @reviewed@\ngh pr create --fill",
		"unset of an array subscript":            "a=(x); unset 'a[1/0]'; cd @reviewed@\ngh pr create --fill",
		"unset -v of a subscript":                "unset -v 'a[1/0]'; cd @reviewed@\ngh pr create --fill",
		"wait -p of a subscript":                 "wait -p 'a[1/0]'; cd @reviewed@\ngh pr create --fill",
		"wait -p with the subscript glued":       "wait -p'a[1/0]'; cd @reviewed@\ngh pr create --fill",
		"wait of a run-time word":                "wait $!; cd @reviewed@\ngh pr create --fill",
		"eval of an assignment to a subscript":   "eval 'a[1/0]=x'; cd @reviewed@\ngh pr create --fill",
		"source of stdin that fails a subscript": "source /dev/stdin <<'EOF'\n: $((1/0)); cd @reviewed@\nEOF\ngh pr create --fill",
	}, "@unreviewed@", refused, "cannot determine")
	runCases(t, fx, map[string]string{
		"unset of a name":       "unset zz; cd @reviewed@\ngh pr create --fill",
		"unset -v of two names": "unset -v zz yy; cd @reviewed@\ngh pr create --fill",
		"unset -f":              "unset -f f; cd @reviewed@\ngh pr create --fill",
		"wait with no operand":  "wait; cd @reviewed@\ngh pr create --fill",
		"wait for a number":     "wait 1234; cd @reviewed@\ngh pr create --fill",
	}, "@unreviewed@", allowed, "")
}

// source /dev/stdin reads the here-document of the statement that reaches it; when a function call or a
// group hands it the here-document, the body is not found and the directory is not known.
func TestSourceOfStdinFedByAFunctionOrAGroupLosesTheDirectory(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"a function":             "f() { source /dev/stdin; }; f <<'EOF'\ncd @unreviewed@\nEOF\ngh pr create --fill",
		"a group":                "{ source /dev/stdin; } <<'EOF'\ncd @unreviewed@\nEOF\ngh pr create --fill",
		"a group and a dot":      "{ . /dev/stdin; } <<'EOF'\ncd @unreviewed@\nEOF\ngh pr create --fill",
		"a redirect from a file": "source /dev/stdin < x.sh\ngh pr create --fill",
	}, "@reviewed@", refused, "cannot determine")
	runCases(t, fx, map[string]string{
		"a here-document read directly": "source /dev/stdin <<'EOF'\nexport X=1\nEOF\ngh pr create --fill",
	}, "@reviewed@", allowed, "")
}

// A command that renames, removes, replaces or changes the mode of a directory the cd or the git -C that
// follows names, holds or is held by, leaves that directory unknown.
func TestAFilesystemChangeBeforeACdLeavesTheDirectoryUnknown(t *testing.T) {
	fx := bypassFixture(t)
	dashed := filepath.Join(fx.tmp, "-X")
	if err := os.Mkdir(dashed, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(fx.repo["reviewed"], filepath.Join(dashed, "rlnk")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(fx.repo["reviewed"], "sub"), 0o750); err != nil {
		t.Fatal(err)
	}
	runCases(t, fx, map[string]string{
		"mv --t, the shortest abbreviation, apart":             "cd @tmp@; ln -s @unreviewed@ @tmp@/rlnk; mv --t -X @tmp@/rlnk; cd ./-X/rlnk\ngh pr create --fill",
		"the .git of the clone replaced, cd to a subdirectory": "rm -rf @reviewed@/.git; ln -s @unreviewed@/.git @reviewed@/.git; cd @reviewed@/sub\ngh pr create --fill",
		"the .git above replaced from a subdirectory":          "cd @reviewed@/sub; rm -rf ../.git; ln -s @unreviewed@/.git ../.git\ngh pr create --fill",
		"mv -t with a directory that starts with -":            "cd @tmp@; ln -s @unreviewed@ @tmp@/rlnk; mv -t -X @tmp@/rlnk; cd ./-X/rlnk\ngh pr create --fill",
		"mv --target-directory apart, a - directory":           "cd @tmp@; ln -s @unreviewed@ @tmp@/rlnk; mv --target-directory -X @tmp@/rlnk; cd ./-X/rlnk\ngh pr create --fill",
		"mv of the clone":                               "mv @reviewed@ @reviewed@.x; cd @reviewed@\ngh pr create --fill",
		"mv of the clone elsewhere":                     "mv @reviewed@ @tmp@/zzz; cd @reviewed@\ngh pr create --fill",
		"chmod of the clone":                            "chmod 000 @reviewed@; cd @reviewed@\ngh pr create --fill",
		"rm of the clone":                               "rm -rf @reviewed@; cd @reviewed@\ngh pr create --fill",
		"rm of the clone after --":                      "rm -rf -- @reviewed@; cd @reviewed@\ngh pr create --fill",
		"rmdir of the clone":                            "rmdir @reviewed@; cd @reviewed@\ngh pr create --fill",
		"ln over a link":                                "ln -sfn @unreviewed@ @other@/rlnk; cd @other@/rlnk\ngh pr create --fill",
		"ln over a link, &&":                            "ln -sfn @unreviewed@ @other@/rlnk && cd @other@/rlnk && gh pr create --fill",
		"chmod of a link":                               "chmod 000 @other@/rlnk; cd @other@/rlnk\ngh pr create --fill",
		"chmod of a directory above it":                 "chmod 000 @tmp@; cd @reviewed@\ngh pr create --fill",
		"rm of the .git of the clone":                   "rm -rf @reviewed@/.git; cd @reviewed@\ngh pr create --fill",
		"mv of the .git of the clone":                   "mv @reviewed@/.git @reviewed@/.git.x; cd @reviewed@\ngh pr create --fill",
		"rm behind sudo":                                "sudo rm -rf @reviewed@; cd @reviewed@\ngh pr create --fill",
		"rm of a run-time word":                         "rm -rf $X; cd @reviewed@\ngh pr create --fill",
		"rm of a glob":                                  "rm -rf *.log; cd @reviewed@\ngh pr create --fill",
		"mv by a relative path, cd to it":               "cd @tmp@; mv reviewed reviewed.x; cd reviewed\ngh pr create --fill",
		"mv by a relative path, cd by an absolute path": "cd @tmp@; mv reviewed reviewed.x; cd @reviewed@\ngh pr create --fill",
		"mv --target-directory=":                        "ln -s @unreviewed@ @tmp@/rlnk; mv --target-directory=@other@ @tmp@/rlnk; cd @other@/rlnk\ngh pr create --fill",
		"mv --target-dir=, an abbreviation":             "ln -s @unreviewed@ @tmp@/rlnk; mv --target-dir=@other@ @tmp@/rlnk; cd @other@/rlnk\ngh pr create --fill",
		"mv -t with the directory glued":                "ln -s @unreviewed@ @tmp@/rlnk; mv -t@other@ @tmp@/rlnk; cd @other@/rlnk\ngh pr create --fill",
		"mv -t with the directory apart":                "ln -s @unreviewed@ @tmp@/rlnk; mv -t @other@ @tmp@/rlnk; cd @other@/rlnk\ngh pr create --fill",
		"ln -sf --target-directory=":                    "ln -sf --target-directory=@other@ @tmp@/rlnk; cd @other@/rlnk\ngh pr create --fill",
		"ln -sft with the directory glued":              "ln -sft@other@ @tmp@/rlnk; cd @other@/rlnk\ngh pr create --fill",
		"mv --target-directory= a run-time word":        "mv --target-directory=$X @tmp@/rlnk; cd @reviewed@\ngh pr create --fill",
	}, "@unreviewed@", refused, "cannot determine")
	runCases(t, fx, map[string]string{
		"git -C after ln over a link": "ln -sfn @unreviewed@ @other@/flnk; HOME=@tmp@ git -C @other@/flnk push origin feat",
		"git -C after mv of the repo": "mv @foreign@ @foreign@.x; HOME=@tmp@ git -C @foreign@ push origin feat",
	}, "@plain@", refused, "cannot determine")
	runCases(t, fx, map[string]string{
		"rm of a file":                        "rm -f x; cd @reviewed@\ngh pr create --fill",
		"rm of a directory inside the clone":  "rm -rf @reviewed@/build; cd @reviewed@\ngh pr create --fill",
		"rm of a directory beside it":         "rm -rf @tmp@/other_thing; cd @reviewed@\ngh pr create --fill",
		"mkdir":                               "mkdir -p @tmp@/new; cd @reviewed@\ngh pr create --fill",
		"mv --suffix=":                        "mv --suffix=.bak x y; cd @reviewed@\ngh pr create --fill",
		"mv -t into an unrelated directory":   "mv -t@tmp@/other_thing x; cd @reviewed@\ngh pr create --fill",
		"ln -sft into an unrelated directory": "ln -sft@tmp@/other_thing @tmp@/y; cd @reviewed@\ngh pr create --fill",
		"a word that is only text":            "echo mv @reviewed@ x; cd @reviewed@\ngh pr create --fill",
	}, "@unreviewed@", allowed, "")
	runCases(t, fx, map[string]string{
		"git -C through a link nothing changed": "HOME=@tmp@ git -C @other@/flnk push origin feat",
		"git -C after an unrelated rm":          "rm -f x; HOME=@tmp@ git -C @other@/flnk push origin feat",
	}, "@plain@", allowed, "")
}

// A command that replaces the .git of the directory a pull request or a push runs in, or the directory, or one
// above it, leaves that directory unknown even with no cd or git -C after it.
func TestAFilesystemChangeUnderTheDirectoryACallRunsInLeavesItUnknown(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"rm and ln of the .git":              "rm -rf .git; ln -s @unreviewed@/.git .git\ngh pr create --fill",
		"mv and ln of the .git":              "mv .git .git.x; ln -s @unreviewed@/.git .git\ngh pr create --fill",
		"rm and ln of the .git after a cd":   "cd @reviewed@; rm -rf .git; ln -s @unreviewed@/.git .git\ngh pr create --fill",
		"rm and ln of the .git by its path":  "rm -rf @reviewed@/.git; ln -s @unreviewed@/.git @reviewed@/.git\ngh pr create --fill",
		"ln -sfn over the .git":              "ln -sfn @unreviewed@/.git .git\ngh pr create --fill",
		"chmod of the directory":             "chmod 000 .\ngh pr create --fill",
		"mv of the directory":                "mv @reviewed@ @reviewed@.x\ngh pr create --fill",
		"rm of a directory above it":         "rm -rf @tmp@\ngh pr create --fill",
		"rm of a run-time word":              "rm -rf $X\ngh pr create --fill",
		"a replaced .git, a call in a group": "rm -rf .git; ln -s @unreviewed@/.git .git; { gh pr create --fill; }",
	}, "@reviewed@", refused, "cannot determine")
	runCases(t, fx, map[string]string{
		"rm of a directory inside the clone": "rm -rf build\ngh pr create --fill",
		"rm of a file":                       "rm -f x\ngh pr create --fill",
		"rm of a directory beside it":        "rm -rf @tmp@/other_thing\ngh pr create --fill",
		"mv of a file inside the clone":      "mv a b\ngh pr create --fill",
		"chmod of a file":                    "chmod +x run.sh\ngh pr create --fill",
	}, "@reviewed@", allowed, "")
}

// A body that the first walk of a loop wrote to, a function or an alias it defines, or a change of
// directory it makes, is read by the next iteration even when the walk of the second is skipped for a body that
// wrote nothing.
func TestALoopBodyThatWritesWhatTheNextIterationReadsIsStillRead(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"a call before the definition":             "for i in 1 2; do f; f() { gh pr create --fill; }; done",
		"a call before the definition, while":      "while true; do f; f() { gh pr create --fill; }; done",
		"an alias used before it is defined":       "shopt -s expand_aliases; alias a=true; for i in 1 2; do a; alias a='gh pr create --fill'; done",
		"an alias used, expand_aliases not yet on": "alias a=true; for i in 1 2; do a; alias a='gh pr create --fill'; done",
		"a script run before it is written":        "for i in 1 2; do bash x.sh; echo 'gh pr create --fill' > x.sh; done",
		"a script run before it is written, while": "while true; do bash x.sh; echo 'gh pr create --fill' > x.sh; done",
		"a function that calls one defined late":   "for i in 1 2; do g() { f; }; f() { gh pr create --fill; }; done",
	}, "@unreviewed@", refused, "no pr-reviewer verdict")
	runCases(t, fx, map[string]string{
		"a create before a cd out of the clone":         "for i in 1 2; do gh pr create --fill; cd @unreviewed@; done",
		"a function that moves, defined late":           "for i in 1 2; do g; g() { cd @unreviewed@; }; done\ngh pr create --fill",
		"a function that moves a function defined late": "for i in 1 2; do cd @reviewed@; g; g() { f; }; f() { cd @unreviewed@; }; done; gh pr create --fill",
		"an alias that moves, defined late":             "shopt -s expand_aliases; for i in 1 2; do c; alias c='cd @unreviewed@'; done; gh pr create --fill",
	}, "@reviewed@", refused, "cannot determine")
	runCases(t, fx, map[string]string{
		"a loop that only echoes":      "for i in 1 2; do echo hi; done\ngh pr create --fill",
		"a loop that cds to the clone": "for i in 1 2; do cd @reviewed@; done\ngh pr create --fill",
		"a loop that breaks":           "for i in 1 2; do echo hi; break; done\ngh pr create --fill",
	}, "@reviewed@", allowed, "")
}

// GH_REPO that differs between the paths to a call is not the clone's repository: a path that leaves it
// unset and a path that sets it, or two paths that set different values, refuse the call.
func TestAGHRepoThatDiffersBetweenPathsIsRefused(t *testing.T) {
	fx := bypassFixture(t)
	ifOther := "if [ -f /nonexistent ]; then export GH_REPO=nicodarge/unreviewed; else export GH_REPO=nicodarge/reviewed; fi; "
	runCases(t, fx, map[string]string{
		"two values, then the call":          ifOther + "gh pr create --fill",
		"two values, then gh pr ready":       ifOther + "gh pr ready",
		"a value, then another on one path":  "export GH_REPO=nicodarge/reviewed; if [ -f /x ]; then export GH_REPO=nicodarge/unreviewed; fi; gh pr create --fill",
		"a value, then an assignment":        "export GH_REPO=nicodarge/reviewed; if [ -f /x ]; then GH_REPO=nicodarge/unreviewed; fi; gh pr create --fill",
		"a value on one path only":           "if [ -f /nonexistent ]; then export GH_REPO=nicodarge/reviewed; fi; gh pr create --fill",
		"a value, then an unset on one path": "export GH_REPO=nicodarge/reviewed; if [ -f /x ]; then unset GH_REPO; fi; gh pr create --fill",
		"a value in a loop that may not run": "for i in $L; do export GH_REPO=nicodarge/reviewed; done; gh pr create --fill",
	}, "@reviewed@", refused, "GH_REPO is set on some paths")
	runCases(t, fx, map[string]string{
		"a value on one path only":           "if [ -f /nonexistent ]; then export GH_REPO=nicodarge/reviewed; fi; gh pr create --fill",
		"a value, then an unset on one path": "export GH_REPO=nicodarge/reviewed; if [ -f /x ]; then unset GH_REPO; fi; gh pr create --fill",
	}, "@unreviewed@", refused, "GH_REPO is set on some paths")
	runCases(t, fx, map[string]string{
		"a case whose arms all export the same value": "case $x in a) export GH_REPO=nicodarge/reviewed;; *) export GH_REPO=nicodarge/reviewed;; esac; gh pr create --fill",
	}, "@reviewed@", refused, "GH_REPO is set on some paths")
	runCases(t, fx, map[string]string{
		"one value":                     "export GH_REPO=nicodarge/reviewed; gh pr create --fill",
		"the same value on both paths":  "if [ -f /x ]; then export GH_REPO=nicodarge/reviewed; else export GH_REPO=nicodarge/reviewed; fi; gh pr create --fill",
		"a prefix after two values":     ifOther + "GH_REPO=nicodarge/reviewed gh pr create --fill",
		"-R after two values":           ifOther + "gh pr create --fill -R nicodarge/reviewed",
		"an overwrite after one path":   "if [ -f /x ]; then export GH_REPO=nicodarge/unreviewed; fi; export GH_REPO=nicodarge/reviewed; gh pr create --fill",
		"an unset of an unset variable": "unset GH_REPO; gh pr create --fill",
		"an unset of another variable":  "export GH_REPO=nicodarge/reviewed; unset OTHER; gh pr create --fill",
		"a prefix and a repository":     "GH_REPO=nicodarge/other gh pr create --fill -R nicodarge/reviewed",
		"no GH_REPO at all":             "if [ -f /x ]; then echo a; else echo b; fi; gh pr create --fill",
	}, "@reviewed@", allowed, "")
}

// An unset naming GH_REPO never clears it: bash keeps the variable for `unset -f`, for `unset -n`, when it
// is readonly, when an alias or `enable -n` replaced the builtin, when a temporary assignment is restored
// after the command and when a function declared it local. When GH_REPO was set, an unset leaves it
// unreadable; when it was not, there is nothing to leave.
func TestAnUnsetOfGHRepoNeverClearsIt(t *testing.T) {
	fx := bypassFixture(t)
	earlier := "export GH_REPO=nicodarge/unreviewed; "
	runCases(t, fx, map[string]string{
		"a plain unset":                          earlier + "unset GH_REPO; gh pr create --fill",
		"unset -v":                               earlier + "unset -v GH_REPO; gh pr create --fill",
		"unset -f":                               earlier + "unset -f GH_REPO; gh pr create --fill",
		"unset -fv":                              earlier + "unset -fv GH_REPO; gh pr create --fill",
		"unset -vf":                              earlier + "unset -vf GH_REPO; gh pr create --fill",
		"unset -v -f":                            earlier + "unset -v -f GH_REPO; gh pr create --fill",
		"unset -f -v":                            earlier + "unset -f -v GH_REPO; gh pr create --fill",
		"unset -n":                               earlier + "unset -n GH_REPO; gh pr create --fill",
		"an unset of an element":                 earlier + "unset 'GH_REPO[0]'; gh pr create --fill",
		"readonly":                               earlier + "readonly GH_REPO; unset GH_REPO; gh pr create --fill",
		"declare -r":                             earlier + "declare -r GH_REPO; unset GH_REPO; gh pr create --fill",
		"declare -rx":                            earlier + "declare -rx GH_REPO; unset GH_REPO; gh pr create --fill",
		"typeset -r":                             earlier + "typeset -r GH_REPO; unset GH_REPO; gh pr create --fill",
		"local -rx":                              earlier + "f() { local -rx GH_REPO; unset GH_REPO; }; f; gh pr create --fill",
		"local -rx outside a function":           earlier + "local -rx GH_REPO; unset GH_REPO; gh pr create --fill",
		"env -u":                                 "export GH_REPO=nicodarge/reviewed; env -u GH_REPO gh pr create --fill",
		"env -uGH_REPO":                          "export GH_REPO=nicodarge/reviewed; env -uGH_REPO gh pr create --fill",
		"env --unset":                            "export GH_REPO=nicodarge/reviewed; env --unset GH_REPO gh pr create --fill",
		"env --unset=":                           "export GH_REPO=nicodarge/reviewed; env --unset=GH_REPO gh pr create --fill",
		"env -u after one path set it":           "if [ -f /x ]; then export GH_REPO=nicodarge/reviewed; fi; env -u GH_REPO gh pr create --fill",
		"an alias of unset":                      earlier + "shopt -s expand_aliases; alias unset=true; unset GH_REPO; gh pr create --fill",
		"a temporary assignment":                 earlier + "GH_REPO=nicodarge/reviewed unset GH_REPO; gh pr create --fill",
		"a local variable of a function":         earlier + "f() { local GH_REPO; unset GH_REPO; }; f; gh pr create --fill",
		"an unset after one path set it":         "if [ -f /x ]; then export GH_REPO=nicodarge/unreviewed; fi; unset GH_REPO; gh pr create --fill",
		"an unset after a value read from input": "read GH_REPO <<< nicodarge/unreviewed; unset GH_REPO; gh pr create --fill",
		"builtin unset":                          earlier + "builtin unset -f GH_REPO; gh pr create --fill",
		"command unset":                          earlier + "command unset -n GH_REPO; gh pr create --fill",
		"an unset of a name with an escape":      earlier + "unset -f G\\H_REPO; gh pr create --fill",
		"an unset, a command, a call":            earlier + "unset -f GH_REPO; echo x; gh pr create --fill",
		"an unset, a loop that may not run":      earlier + "unset -f GH_REPO; for i in $L; do :; done; gh pr create --fill",
	}, "@reviewed@", refused, "GH_REPO is set on some paths")
	runCases(t, fx, map[string]string{
		"an unset of a name built at run time": earlier + "unset $n; gh pr create --fill",
		"unset disabled":                       earlier + "enable -n unset; unset GH_REPO; gh pr create --fill",
	}, "@reviewed@", refused, "Refused")
	runCases(t, fx, map[string]string{
		"an unset of a variable that was never set":    "unset GH_REPO; gh pr create --fill",
		"an unset -f of a variable that was never set": "unset -f GH_REPO; gh pr create --fill",
		"env -u of a variable that was never set":      "env -u GH_REPO gh pr create --fill",
		"env -u of another variable":                   "export GH_REPO=nicodarge/reviewed; env -u OTHER gh pr create --fill",
		"env -u, then -R naming the clone":             "export GH_REPO=nicodarge/unreviewed; env -u GH_REPO gh pr create --fill -R nicodarge/reviewed",
		"an unset of another variable":                 "export GH_REPO=nicodarge/reviewed; unset OTHER; gh pr create --fill",
		"an unset, then the clone's own value":         earlier + "unset GH_REPO; export GH_REPO=nicodarge/reviewed; gh pr create --fill",
		"an unset, then -R naming the clone":           earlier + "unset -f GH_REPO; gh pr create --fill -R nicodarge/reviewed",
		"an unset, then a prefix naming the clone":     earlier + "unset -n GH_REPO; GH_REPO=nicodarge/reviewed gh pr create --fill",
	}, "@reviewed@", allowed, "")
}

// A write to GH_REPO the guard cannot read the value of leaves it unreadable, whether or not it was set:
// a variable a builtin writes by name from input, a loop variable, an arithmetic assignment, an element or
// an array, and a name built at run time that may be GH_REPO.
func TestAWriteToGHRepoTheGuardCannotReadIsRefused(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"read":                           "read GH_REPO <<< nicodarge/unreviewed; gh pr create --fill",
		"read -r":                        "read -r GH_REPO <<< nicodarge/unreviewed; gh pr create --fill",
		"read -a":                        "read -a GH_REPO <<< nicodarge/unreviewed; gh pr create --fill",
		"read of an element":             "read 'GH_REPO[0]' <<< nicodarge/unreviewed; gh pr create --fill",
		"read, a value before":           "export GH_REPO=nicodarge/reviewed; read GH_REPO <<< nicodarge/unreviewed; gh pr create --fill",
		"mapfile -t":                     "mapfile -t GH_REPO <<< nicodarge/unreviewed; gh pr create --fill",
		"readarray":                      "readarray GH_REPO <<< nicodarge/unreviewed; gh pr create --fill",
		"getopts":                        "getopts 'U:' GH_REPO -U nicodarge/unreviewed; gh pr create --fill",
		"printf -v":                      "printf -v GH_REPO %s nicodarge/unreviewed; gh pr create --fill",
		"printf -vGH_REPO":               "printf -vGH_REPO %s nicodarge/unreviewed; gh pr create --fill",
		"builtin read":                   "builtin read GH_REPO <<< nicodarge/unreviewed; gh pr create --fill",
		"a for loop":                     "for GH_REPO in nicodarge/unreviewed; do gh pr create --fill; done",
		"a for loop, then the call":      "for GH_REPO in nicodarge/unreviewed; do :; done; gh pr create --fill",
		"a select loop":                  "select GH_REPO in nicodarge/unreviewed; do break; done; gh pr create --fill",
		"let":                            "let GH_REPO=1; gh pr create --fill",
		"an arithmetic command":          "((GH_REPO=1)); gh pr create --fill",
		"an arithmetic loop":             "for ((GH_REPO=0; GH_REPO<1; GH_REPO++)); do :; done; gh pr create --fill",
		"an element assigned":            "GH_REPO[0]=nicodarge/unreviewed; gh pr create --fill",
		"an array assigned":              "GH_REPO=(nicodarge/unreviewed); gh pr create --fill",
		"a default on a set variable":    "export GH_REPO=nicodarge/unreviewed; : ${GH_REPO:=nicodarge/reviewed}; gh pr create --fill",
		"a default on an unreadable one": "if [ -f /x ]; then export GH_REPO=nicodarge/unreviewed; fi; : ${GH_REPO:=nicodarge/reviewed}; gh pr create --fill",
	}, "@reviewed@", refused, "GH_REPO is set on some paths")
	runCases(t, fx, map[string]string{
		"printf -v of a run-time name": "printf -v \"$n\" %s nicodarge/unreviewed; gh pr create --fill",
		"read of a run-time name":      "read \"$n\" <<< nicodarge/unreviewed; gh pr create --fill",
		"declare of a run-time name":   "declare \"$n=nicodarge/unreviewed\"; gh pr create --fill",
		"export of a run-time name":    "export \"$n=nicodarge/unreviewed\"; gh pr create --fill",
		"a name built from a variable": "n=GH_REP; printf -v \"${n}O\" %s nicodarge/unreviewed; gh pr create --fill",
		"a name from a substitution":   "mapfile -t \"$(echo GH_REPO)\" <<< nicodarge/unreviewed; gh pr create --fill",
		"an indirect assignment":       "n=GH_REPO; : ${!n:=nicodarge/unreviewed}; gh pr create --fill",
	}, "@reviewed@", refused, "Refused")
	runCases(t, fx, map[string]string{
		"read of another name":                "read x <<< nicodarge/unreviewed; gh pr create --fill",
		"read of another name, a value kept":  "export GH_REPO=nicodarge/reviewed; read x <<< nicodarge/unreviewed; gh pr create --fill",
		"mapfile of another name":             "mapfile -t lines <<< a; gh pr create --fill",
		"getopts of another name":             "getopts 'U:' opt -U a; gh pr create --fill",
		"printf to the output":                "printf '%s\\n' nicodarge/unreviewed; gh pr create --fill",
		"printf -v of another name":           "printf -v x %s nicodarge/unreviewed; gh pr create --fill",
		"a loop over another name":            "for x in a b; do :; done; gh pr create --fill",
		"let of another name":                 "let x=1; gh pr create --fill",
		"an arithmetic command, another name": "((x=1)); gh pr create --fill",
		"an element of another name":          "x[0]=a; gh pr create --fill",
		"a default on another name":           ": ${x:=a}; gh pr create --fill",
		"a default on an unset GH_REPO":       ": ${GH_REPO:=nicodarge/reviewed}; gh pr create --fill",
		"a read after the clone's value":      "read x <<< y; export GH_REPO=nicodarge/reviewed; gh pr create --fill",
		"a value after a read of GH_REPO":     "read GH_REPO <<< nicodarge/unreviewed; export GH_REPO=nicodarge/reviewed; gh pr create --fill",
		"-R after a read of GH_REPO":          "read GH_REPO <<< nicodarge/unreviewed; gh pr create --fill -R nicodarge/reviewed",
	}, "@reviewed@", allowed, "")
}

// The repository a call names is read as written: one built at run time, in -R, in --repo, in a GH_REPO
// prefix or in a GH_REPO the shell exported, cannot be checked against a verdict.
func TestARepositoryBuiltAtRunTimeIsRefused(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"a prefix from a variable":                  "GH_REPO=$X gh pr create --fill",
		"a prefix from a substitution":              "GH_REPO=$(echo nicodarge/unreviewed) gh pr create --fill",
		"a prefix from a quoted substitution":       "GH_REPO=\"$(echo nicodarge/unreviewed)\" gh pr create --fill",
		"a prefix with a run-time tail":             "GH_REPO=nicodarge/$X gh pr create --fill",
		"an export from a variable":                 "export GH_REPO=$x; gh pr create --fill",
		"an export from a quoted substitution":      "export GH_REPO=\"$(echo nicodarge/unreviewed)\"; gh pr create --fill",
		"an assignment from a variable":             "GH_REPO=$x; gh pr create --fill",
		"a declare from a variable":                 "declare -x GH_REPO=$x; gh pr create --fill",
		"-R from a variable":                        "gh pr create --fill -R $X",
		"-R from a substitution":                    "gh pr create --fill -R $(echo nicodarge/unreviewed)",
		"-R from a quoted variable":                 "gh pr create --fill -R \"$X\"",
		"-R glued to a variable":                    "gh pr create --fill -R$X",
		"--repo from a variable":                    "gh pr create --fill --repo=$X",
		"--repo from a variable, apart":             "gh pr create --fill --repo $X",
		"gh pr ready, -R from a variable":           "gh pr ready 5 -R $X",
		"a prefix of an env wrapper":                "env GH_REPO=$X gh pr create --fill",
		"a prefix from a variable, a value before":  "export GH_REPO=nicodarge/reviewed; GH_REPO=$X gh pr create --fill",
		"a value from a variable, then another one": "export GH_REPO=$x; export GH_REPO=nicodarge/reviewed$y; gh pr create --fill",
	}, "@reviewed@", refused, "built at run time")
	runCases(t, fx, map[string]string{
		"a value from a variable, then the clone's own": "export GH_REPO=$x; export GH_REPO=nicodarge/reviewed; gh pr create --fill",
		"a variable, then -R naming the clone":          "export GH_REPO=$x; gh pr create --fill -R nicodarge/reviewed",
		"a prefix from a variable, then -R":             "GH_REPO=$X gh pr create --fill -R nicodarge/reviewed",
		"-R naming the clone":                           "gh pr create --fill -R nicodarge/reviewed",
		"-R from a variable the walk knows":             "X=nicodarge/reviewed; gh pr create --fill -R $X",
		"--repo naming the clone":                       "gh pr create --fill --repo=nicodarge/reviewed",
		"a prefix naming the clone":                     "GH_REPO=nicodarge/reviewed gh pr create --fill",
		"a prefix naming the clone, a variable beside":  "GH_REPO=nicodarge/reviewed X=$y gh pr create --fill",
		"the title from a variable":                     "gh pr create --fill --title $T",
		"a body from a substitution":                    "gh pr create --fill --body \"$(date)\"",
	}, "@reviewed@", allowed, "")
}

// A function that declares GH_REPO local changes it for its own body: the guard cannot tell which of the
// two values a call after it reads, so GH_REPO is unreadable after the call.
func TestAFunctionThatDeclaresGHRepoLocalLeavesItUnreadable(t *testing.T) {
	fx := bypassFixture(t)
	earlier := "export GH_REPO=nicodarge/unreviewed; "
	runCases(t, fx, map[string]string{
		"local":                                    earlier + "f() { local GH_REPO=nicodarge/reviewed; }; f; gh pr create --fill",
		"local, no value":                          earlier + "f() { local GH_REPO; }; f; gh pr create --fill",
		"local -x":                                 earlier + "f() { local -x GH_REPO=nicodarge/reviewed; }; f; gh pr create --fill",
		"declare":                                  earlier + "f() { declare GH_REPO=nicodarge/reviewed; }; f; gh pr create --fill",
		"declare -x":                               earlier + "f() { declare -x GH_REPO=nicodarge/reviewed; }; f; gh pr create --fill",
		"typeset":                                  earlier + "f() { typeset GH_REPO=nicodarge/reviewed; }; f; gh pr create --fill",
		"local, nothing set before":                "f() { local GH_REPO=nicodarge/reviewed; }; f; gh pr create --fill",
		"local, called by a function":              earlier + "g() { local GH_REPO=nicodarge/reviewed; }; f() { g; }; f; gh pr create --fill",
		"local, a loop calls it":                   earlier + "f() { local GH_REPO=nicodarge/reviewed; }; for i in 1 2; do f; done; gh pr create --fill",
		"local, the call inside":                   "f() { local GH_REPO=nicodarge/reviewed; gh pr create --fill; }; f",
		"local outside a function":                 earlier + "local GH_REPO=nicodarge/reviewed; gh pr create --fill",
		"local, then an assignment":                earlier + "f() { local GH_REPO; GH_REPO=nicodarge/reviewed; }; f; gh pr create --fill",
		"local with a value, then an export":       earlier + "f() { local GH_REPO=nicodarge/x; export GH_REPO=nicodarge/reviewed; }; f; gh pr create --fill",
		"declare, then an assignment":              earlier + "f() { declare GH_REPO; GH_REPO=nicodarge/reviewed; }; f; gh pr create --fill",
		"typeset, then an assignment":              earlier + "f() { typeset GH_REPO; GH_REPO=nicodarge/reviewed; }; f; gh pr create --fill",
		"local -x, then an export":                 earlier + "f() { local -x GH_REPO; export GH_REPO=nicodarge/reviewed; }; f; gh pr create --fill",
		"local, an unset, then an assignment":      earlier + "f() { local GH_REPO; unset GH_REPO; GH_REPO=nicodarge/reviewed; }; f; gh pr create --fill",
		"local, then a call that assigns":          earlier + "g() { GH_REPO=nicodarge/reviewed; }; f() { local GH_REPO; g; }; f; gh pr create --fill",
		"local, a call that declares, then return": earlier + "g() { local GH_REPO; }; f() { g; GH_REPO=nicodarge/reviewed; }; h() { local GH_REPO; f; }; h; gh pr create --fill",
	}, "@reviewed@", refused, "GH_REPO is set on some paths")
	runCases(t, fx, map[string]string{
		"declare with a run-time option": earlier + "f() { declare $o GH_REPO=nicodarge/reviewed; }; f; gh pr create --fill",
	}, "@reviewed@", refused, "Refused")
	runCases(t, fx, map[string]string{
		"a function that does not touch GH_REPO":      "export GH_REPO=nicodarge/reviewed; f() { echo; }; f; gh pr create --fill",
		"a function that declares another name local": "export GH_REPO=nicodarge/reviewed; f() { local x=1; declare y=2; }; f; gh pr create --fill",
		"a function that exports the clone's value":   earlier + "f() { export GH_REPO=nicodarge/reviewed; }; f; gh pr create --fill",
		"a function that declares it global":          earlier + "f() { declare -g GH_REPO=nicodarge/reviewed; }; f; gh pr create --fill",
		"a function that declares it global, -gx":     earlier + "f() { declare -gx GH_REPO=nicodarge/reviewed; }; f; gh pr create --fill",
		"a local variable, then -R":                   earlier + "f() { local GH_REPO=nicodarge/other; }; f; gh pr create --fill -R nicodarge/reviewed",
		"declare outside a function":                  "declare GH_REPO=nicodarge/reviewed; gh pr create --fill",
		"a function defined and not called":           "export GH_REPO=nicodarge/reviewed; f() { local GH_REPO=nicodarge/other; }; gh pr create --fill",
		"a local from an argument":                    "f() { local x=\"$1\"; }; f a; gh pr create --fill",
		"a local from a substitution":                 "f() { local x=$(date); }; f; gh pr create --fill",
		"a readonly local from an argument":           "f() { declare -r x=\"$1\"; }; f a; gh pr create --fill",
		"a local that reads GH_REPO":                  "export GH_REPO=nicodarge/reviewed; f() { local r=$GH_REPO; }; f; gh pr create --fill",
		"a call inside that reads the local value":    "f() { local GH_REPO; GH_REPO=nicodarge/reviewed; gh pr create --fill; }; f",
	}, "@reviewed@", allowed, "")
}

// GH_REPO+= appends to the value the shell holds: the guard reads the appended text as the whole value only
// when nothing was set before.
func TestAnAppendToGHRepoIsNotReadAsTheWholeValue(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"an assignment":                 "export GH_REPO=nicodarge; GH_REPO+=/unreviewed; gh pr create --fill",
		"an assignment, a clone's tail": "export GH_REPO=nicodarge/unreviewed; GH_REPO+=nicodarge/reviewed; gh pr create --fill",
		"an export":                     "export GH_REPO=nicodarge/; export GH_REPO+=unreviewed; gh pr create --fill",
		"a declare":                     "export GH_REPO=nicodarge/; declare GH_REPO+=unreviewed; gh pr create --fill",
		"a declare -x":                  "export GH_REPO=nicodarge/; declare -x GH_REPO+=unreviewed; gh pr create --fill",
		"a quoted export":               "export GH_REPO=nicodarge/; export \"GH_REPO+=unreviewed\"; gh pr create --fill",
		"a prefix":                      "export GH_REPO=nicodarge; GH_REPO+=/unreviewed gh pr create --fill",
		"after an unreadable value":     "if [ -f /x ]; then export GH_REPO=nicodarge; fi; GH_REPO+=/unreviewed; gh pr create --fill",
		"an append in a function":       "export GH_REPO=nicodarge; f() { GH_REPO+=/unreviewed; }; f; gh pr create --fill",
		"an append, then the call":      "export GH_REPO=nicodarge/; GH_REPO+=reviewed; gh pr create --fill",
	}, "@reviewed@", refused, "GH_REPO is set on some paths")
	runCases(t, fx, map[string]string{
		"an append to an unset variable":        "GH_REPO+=nicodarge/reviewed; gh pr create --fill",
		"an append prefix to an unset variable": "GH_REPO+=nicodarge/reviewed gh pr create --fill",
		"an append, then the clone's own value": "export GH_REPO=nicodarge; GH_REPO+=/unreviewed; export GH_REPO=nicodarge/reviewed; gh pr create --fill",
		"an append, then -R naming the clone":   "export GH_REPO=nicodarge; GH_REPO+=/unreviewed; gh pr create --fill -R nicodarge/reviewed",
		"an append to another variable":         "export GH_REPO=nicodarge/reviewed; X+=a; gh pr create --fill",
	}, "@reviewed@", allowed, "")
}

// A readonly GH_REPO keeps its value when it is written again: the later write fails.
func TestAWriteToAReadonlyGHRepoIsNotReadAsAWrite(t *testing.T) {
	fx := bypassFixture(t)
	runCases(t, fx, map[string]string{
		"readonly, an assignment on the next line": "readonly GH_REPO=nicodarge/unreviewed\nGH_REPO=nicodarge/reviewed\ngh pr create --fill",
		"readonly, an assignment":                  "readonly GH_REPO=nicodarge/unreviewed; GH_REPO=nicodarge/reviewed; gh pr create --fill",
		"readonly, an export":                      "readonly GH_REPO=nicodarge/unreviewed; export GH_REPO=nicodarge/reviewed; gh pr create --fill",
		"readonly, an append":                      "readonly GH_REPO=nicodarge/unreviewed; GH_REPO+=x; gh pr create --fill",
		"readonly, a second readonly":              "readonly GH_REPO=nicodarge/unreviewed; readonly GH_REPO=nicodarge/reviewed; gh pr create --fill",
		"declare -r":                               "declare -r GH_REPO=nicodarge/unreviewed; GH_REPO=nicodarge/reviewed; gh pr create --fill",
		"declare -rx":                              "declare -rx GH_REPO=nicodarge/unreviewed; GH_REPO=nicodarge/reviewed; gh pr create --fill",
		"typeset -r":                               "typeset -r GH_REPO=nicodarge/unreviewed; GH_REPO=nicodarge/reviewed; gh pr create --fill",
		"readonly of a set variable":               "export GH_REPO=nicodarge/unreviewed; readonly GH_REPO; export GH_REPO=nicodarge/reviewed; gh pr create --fill",
		"readonly of an unset variable":            "readonly GH_REPO; GH_REPO=nicodarge/reviewed; gh pr create --fill",
		"readonly on one path":                     "if [ -f /x ]; then readonly GH_REPO=nicodarge/unreviewed; fi; export GH_REPO=nicodarge/reviewed; gh pr create --fill",
		"readonly in a group":                      "{ readonly GH_REPO=nicodarge/unreviewed; }; export GH_REPO=nicodarge/reviewed; gh pr create --fill",
		"readonly in a function":                   "f() { readonly GH_REPO=nicodarge/unreviewed; }; f; export GH_REPO=nicodarge/reviewed; gh pr create --fill",
	}, "@reviewed@", refused, "GH_REPO is set on some paths")
	runCases(t, fx, map[string]string{
		"readonly of the clone's value":        "readonly GH_REPO=nicodarge/reviewed; gh pr create --fill",
		"readonly of another variable":         "readonly OTHER=1; export GH_REPO=nicodarge/reviewed; gh pr create --fill",
		"declare -r of another variable":       "declare -r OTHER=1; GH_REPO=nicodarge/reviewed; gh pr create --fill",
		"readonly, then -R naming the clone":   "readonly GH_REPO=nicodarge/unreviewed; gh pr create --fill -R nicodarge/reviewed",
		"readonly, then a prefix of the clone": "readonly GH_REPO=nicodarge/unreviewed; GH_REPO=nicodarge/reviewed gh pr create --fill",
	}, "@reviewed@", allowed, "")
}
