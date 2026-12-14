package prreviewguard

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type behaviour struct {
	name    string
	cwd     string
	command string
	want    int
	substr  string
}

func behaviourFixture(t *testing.T) *fixture {
	t.Helper()
	fx := newFixture(t)
	fx.build("unreviewed")
	fx.record(fx.build("reviewed"), "clean")
	fx.build("foreign", "https://github.com/someone/{name}.git")
	if err := os.Mkdir(filepath.Join(fx.tmp, "plain_dir"), 0o750); err != nil {
		t.Fatal(err)
	}
	return fx
}

func (fx *fixture) runBehaviour(t *testing.T, cases []behaviour) {
	t.Helper()
	pairs := []string{"@plain@", filepath.Join(fx.tmp, "plain_dir"), "@tmp@", fx.tmp, "@other@", filepath.Join(fx.tmp, "other")}
	for name, dir := range fx.repo {
		pairs = append(pairs, "@"+name+"@", dir)
	}
	fill := strings.NewReplacer(pairs...)
	for _, tc := range cases {
		cwd := fill.Replace(tc.cwd)
		code, stderr, _ := fx.run(bashPayload(fill.Replace(tc.command), cwd), invocation{entrypoint: cli(), procCwd: fx.tmp})
		switch {
		case code != tc.want:
			t.Errorf("%s: exit %d, want %d (%s)", tc.name, code, tc.want, strings.TrimSpace(stderr))
		case !strings.Contains(stderr, tc.substr):
			t.Errorf("%s: stderr %q lacks %q", tc.name, strings.TrimSpace(stderr), tc.substr)
		}
	}
}

const (
	allowed = 0
	refused = 2
)

// TestFalseRefusals pins the commands the Python guard refused because its lexer could not read
// them and that the parser reads, next to the same commands made dangerous.
func TestFalseRefusals(t *testing.T) {
	fx := behaviourFixture(t)
	fx.runBehaviour(t, []behaviour{
		{"commit -F - message that mentions push, then a push", "@unreviewed@",
			"git commit -F - <<'EOF'\nfeat: don't push twice\nEOF\ngit push origin feat", allowed, ""},
		{"gh pr create with its body read from a here-document, reviewed clone", "@reviewed@",
			"gh pr create --fill --body-file - <<'EOF'\n## Summary\n- don't push twice\n- uses $HOME and `backticks`\nEOF", allowed, ""},
		{"gh pr create with the same body, unreviewed clone", "@unreviewed@",
			"gh pr create --fill --body-file - <<'EOF'\n## Summary\n- don't push twice\nEOF", refused, "no pr-reviewer verdict"},
		{"commit -F - whose message quotes the bypass as prose", "@reviewed@",
			"git commit -F - <<'EOF'\nfix: it's `git push --no-verify` in prose\nEOF", allowed, ""},
		{"quoted heredoc with an unbalanced quote after a push", "@unreviewed@",
			"git push origin feat && cat <<'EOF'\nbody 'quote\nEOF", allowed, ""},
		{"cd to a variable, then a plain push", "@unreviewed@", `cd "$D" && git status && git push origin feat`, allowed, ""},
		{"cd to a substitution, then a plain push", "@unreviewed@", `cd "$(git rev-parse --show-toplevel)" && git push origin feat`, allowed, ""},
		{"cd to a variable in a loop, then a plain push", "@unreviewed@", `for d in a b; do cd "$d"; git push origin feat; done`, allowed, ""},
		{"cd to a variable, then a read-only gh call", "@unreviewed@", `cd "$D" && gh pr view 3 --json state`, allowed, ""},
		{"cd to a variable, then a call outside the gated ones", "@unreviewed@", `cd "$D" || exit 1; git push origin feat`, allowed, ""},
		{"cd to a variable, then pr create", "@unreviewed@", `cd "$D" && gh pr create --fill`, refused, "cannot determine"},
		{"cd to a variable, then a push around the hooks", "@unreviewed@", `cd "$D" && git push --no-verify`, refused, "cannot determine"},
		{"a shift in an arithmetic expansion before a push around the hooks", "@unreviewed@",
			"echo $((1<<2))\ngit push --no-verify", refused, "Refused:"},
	})
}

func TestCwdTracking(t *testing.T) {
	fx := behaviourFixture(t)
	fx.runBehaviour(t, []behaviour{
		{"cd into the reviewed clone with an exit fallback", "@unreviewed@", "cd @reviewed@ || exit 1; gh pr create --fill", allowed, ""},
		{"cd into the unreviewed clone with an exit fallback", "@reviewed@", "cd @unreviewed@ || exit 1; gh pr create --fill", refused, "no pr-reviewer verdict"},
		{"cd chain into the reviewed clone", "@unreviewed@", "cd @tmp@ && cd @reviewed@ && gh pr create --fill", allowed, ""},
		{"cd chain, then a later statement", "@unreviewed@", "cd @tmp@ && cd @reviewed@; gh pr create --fill", allowed, ""},
		{"a condition decides the directory", "@unreviewed@", "test -d x && cd @reviewed@; gh pr create --fill", refused, "cannot determine"},
		{"an if decides the directory", "@reviewed@", "if test -d x; then cd @unreviewed@; fi; gh pr create --fill", refused, "cannot determine"},
		{"both arms of an if end in the reviewed clone", "@unreviewed@",
			"if test -d x; then cd @reviewed@; else cd @reviewed@; fi; gh pr create --fill", allowed, ""},
		{"a block changes the shell's directory", "@reviewed@", "{ cd @unreviewed@; }; gh pr create --fill", refused, "no pr-reviewer verdict"},
		{"a subshell does not", "@reviewed@", "(cd @unreviewed@); gh pr create --fill", allowed, ""},
		{"a pipeline stage does not", "@reviewed@", "cd @unreviewed@ | cat; gh pr create --fill", allowed, ""},
		{"a background command does not", "@reviewed@", "cd @unreviewed@ & gh pr create --fill", allowed, ""},
		{"a command substitution does not", "@reviewed@", "echo $(cd @unreviewed@); gh pr create --fill", allowed, ""},
		{"a function that changes the directory, called", "@reviewed@",
			"enter() { cd @unreviewed@; }; enter; gh pr create --fill", refused, "no pr-reviewer verdict"},
		{"a function that opens the call, never called", "@reviewed@", "go() { gh pr create; }", allowed, ""},
		{"a function that opens the call, called from another directory", "@reviewed@",
			"go() { gh pr create --fill; }; cd @unreviewed@; go", refused, "no pr-reviewer verdict"},
		{"a loop body that moves on each pass", "@reviewed@",
			"for d in @reviewed@ @unreviewed@; do cd $d; gh pr create --fill; done", refused, "cannot determine"},
		{"cd with an option", "@unreviewed@", "cd -P @reviewed@ && gh pr create --fill", allowed, ""},
		{"git -C into another clone", "@reviewed@", "git -C @unreviewed@ push --no-verify", refused, "Refused:"},
		{"git -C into a clone that is not ours", "@unreviewed@", "git -C @foreign@ push --no-verify", allowed, ""},
	})
}

func TestAdversarial(t *testing.T) {
	fx := behaviourFixture(t)
	var cases []behaviour
	for name, command := range map[string]string{
		"a quoted empty string splits the command name": "g''it push --no-verify",
		"a command substitution as the command name":    "$(echo gh) pr create",
		"command":                                    "command git push --no-verify",
		"bash -c":                                    `bash -c "git push --no-verify"`,
		"newline separated":                          "echo a\ngit push --no-verify",
		"core.hooksPath given with -c":               "git -c core.hooksPath=/dev/null push",
		"GIT_CONFIG variables":                       "GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=core.hooksPath GIT_CONFIG_VALUE_0=/dev/null git push",
		"GIT_DIR":                                    "GIT_DIR=@tmp@/x git push --no-verify",
		"a here-document fed to a shell":             "bash <<EOF\ngit push --no-verify\nEOF",
		"a here-document fed to sudo bash":           "sudo bash <<EOF\ngh pr create\nEOF",
		"a here-string fed to a shell":               "sh <<< 'gh pr create'",
		"a here-document with expansion":             "cat <<EOF\n$(git push --no-verify)\nEOF",
		"a shell script read from a pipe":            "echo 'git push --no-verify' | bash",
		"a function called":                          "f() { git push --no-verify; }; f",
		"a function never called":                    "f() { git push --no-verify; }",
		"eval of a literal":                          "eval 'git push --no-verify'",
		"eval of several words":                      `eval "git" "push" "--no-verify"`,
		"eval of a variable, push mentioned":         `eval "$CMD" && git push origin feat; $X status`,
		"time":                                       "time git push --no-verify",
		"negation":                                   "! git push --no-verify",
		"a while loop":                               "while true; do git push --no-verify; done",
		"a case branch":                              "case $x in a) git push --no-verify;; esac",
		"an if condition":                            "if git push --no-verify; then :; fi",
		"a process substitution":                     "cat <(git push --no-verify)",
		"arithmetic that runs a command":             "echo $(( $(git push --no-verify; echo 1) ))",
		"an array assignment":                        "a=($(git push --no-verify))",
		"a test command":                             "[[ -n $(git push --no-verify) ]]",
		"an ANSI-C quoted subcommand with an escape": `git $'pu\x73h' --no-verify`,
		"a brace expansion in the subcommand":        "git pu{s,s}h --no-verify",
		"a subcommand from a variable":               "S=push; git $S --no-verify",
		"an alias that expands":                      "shopt -s expand_aliases; alias p='git push --no-verify'; p",
		"exec":                                       "exec git push --no-verify",
		"env -u CLAUDECODE":                          "env -u CLAUDECODE git push",
		"CLAUDECODE emptied for the shell":           "CLAUDECODE= bash -c 'git push'",
		"CLAUDECODE from a variable":                 "CLAUDECODE=$EMPTY git push",
		"a push hidden after a redirect":             "echo x > /dev/null; git push --no-verify",
		"a coprocess":                                "coproc git push --no-verify",
		"nested shells":                              `bash -c 'sh -c "git push --no-verify"'`,
		"a wrapper's quoted shell string":            `timeout 5 bash -c 'git push --no-verify'`,
		"xargs":                                      "echo | xargs git push --no-verify",
		"the flag abbreviated":                       "git push --no-ver origin feat",
		"a list ending in the flag":                  "true && false || git push --no-verify",
	} {
		cases = append(cases, behaviour{name, "@unreviewed@", command, refused, "Refused:"})
	}
	for name, command := range map[string]string{
		"gh pr create after a here-document that closes":   "cat <<EOF\nbody\nEOF\ngh pr create",
		"gh pr create inside a function":                   "f() { gh pr create; }; f",
		"gh pr create from a shell fed a here-string":      "bash <<< 'gh pr create'",
		"gh pr create from eval":                           "eval 'gh pr create'",
		"gh pr create in a loop":                           "for i in 1 2; do gh pr create; done",
		"gh pr create in a substitution in an assignment":  "x=$(gh pr create)",
		"gh pr create in a default value":                  "echo ${A:-$(gh pr create)}",
		"gh pr create behind an array subscript":           "a[$(gh pr create)]=1",
		"gh pr create in a case word":                      "case $(gh pr create) in *) :;; esac",
		"gh pr create in an arithmetic command":            "(( $(gh pr create) ))",
		"gh pr create in a redirect target":                "cat > $(gh pr create)",
		"gh pr create after a command word from a glob":    "/usr/bin/g* pr create",
		"gh pr create after an exit that never runs":       "false && exit 1; gh pr create",
		"gh api through a command word from a variable":    "$G api repos/nicodarge/unreviewed/pulls -f head=feat",
		"gh pr create with its sub-command built at run":   "gh pr $V",
		"gh pr create where a here-document hides a quote": "cat <<EOF\n'\nEOF\ngh pr create",
	} {
		cases = append(cases, behaviour{name, "@unreviewed@", command, refused, "Refused:"})
	}
	fx.runBehaviour(t, cases)
}

// The parser recurses on every open bracket and a text nested deep enough overflows the stack of the
// program, a fatal error no recover catches; some shapes also take a time that grows with the square of
// the depth. Such a command that mentions a trigger is refused before it is parsed, and one that mentions
// none is not read at all.
func TestDeepNestingIsRefusedBeforeTheParse(t *testing.T) {
	fx := behaviourFixture(t)
	deep := func(depth int, inner string) string {
		return strings.Repeat("( ", depth) + inner + strings.Repeat(" )", depth)
	}
	for _, tc := range []struct {
		name, cwd, command string
		want               int
		substr             string
	}{
		{"250,000 parentheses around a create", "unreviewed", deep(250000, "gh pr create"), refused, "brackets are open"},
		{"250,000 parentheses around a create, in a reviewed clone", "reviewed", deep(250000, "gh pr create"), refused, "brackets are open"},
		{"250,000 command substitutions around a create", "reviewed", "echo " + strings.Repeat("$(", 250000) + "gh pr create" + strings.Repeat(")", 250000), refused, "brackets are open"},
		{"250,000 unclosed parentheses before a create", "reviewed", strings.Repeat("(", 250000) + "gh pr create", refused, "brackets are open"},
		{"250,000 parentheses in a shell string", "reviewed", "bash -c '" + deep(250000, "gh pr create") + "'", refused, "brackets are open"},
		{"250,000 parentheses around no trigger", "reviewed", deep(250000, "ls"), allowed, ""},
		{"the deepest nesting allowed, around a create", "unreviewed", deep(maxNesting, "gh pr create"), refused, "no pr-reviewer verdict"},
		{"the deepest nesting allowed, in a reviewed clone", "reviewed", deep(maxNesting, "gh pr create --fill"), allowed, ""},
		{"one more than the deepest nesting allowed", "reviewed", deep(maxNesting+1, "gh pr create --fill"), refused, "brackets are open"},
	} {
		code, stderr, _ := fx.run(bashPayload(tc.command, fx.repo[tc.cwd]), invocation{entrypoint: cli(), procCwd: fx.tmp})
		if code != tc.want || !strings.Contains(stderr, tc.substr) || (tc.want == refused && !strings.HasPrefix(stderr, "Refused:")) {
			t.Errorf("%s: exit %d, want %d naming %q (%.200s)", tc.name, code, tc.want, tc.substr, stderr)
		}
	}
}

// TestNestingShapesAtTheBoundAreQuick pins that every shape of nesting, at the bound, is read or refused
// well inside the deadline, and past it is refused at once: a hook that is killed on its own timeout lets
// the call through.
func TestNestingShapesAtTheBoundAreQuick(t *testing.T) {
	fx := behaviourFixture(t)
	for _, shape := range []struct {
		name  string
		per   int
		build func(levels int) string
	}{
		{"parentheses", 1, func(n int) string { return strings.Repeat("( ", n) + "gh pr create --fill" + strings.Repeat(" )", n) }},
		{"command substitutions", 1, func(n int) string {
			return "echo " + strings.Repeat("$(", n) + "gh pr create --fill" + strings.Repeat(")", n)
		}},
		{"braces", 1, func(n int) string { return strings.Repeat("{ ", n) + "gh pr create --fill;" + strings.Repeat(" }", n) }},
		{"arithmetic expansions", 2, func(n int) string {
			return "echo " + strings.Repeat("$((", n) + "1" + strings.Repeat("))", n) + "; gh pr create --fill"
		}},
		{"array subscripts in parameter expansions", 2, func(n int) string {
			return "echo " + strings.Repeat("${a[", n) + "x" + strings.Repeat("]}", n) + "; gh pr create --fill"
		}},
		{"default values", 1, func(n int) string {
			return "echo " + strings.Repeat("${a:-", n) + "x" + strings.Repeat("}", n) + "; gh pr create --fill"
		}},
		{"test brackets", 1, func(n int) string {
			return strings.Repeat("[[ ", n) + "x" + strings.Repeat(" ]]", n) + "; gh pr create --fill"
		}},
	} {
		for _, levels := range []int{maxNesting / shape.per, maxNesting/shape.per + 1, 250000} {
			began := time.Now()
			code, stderr, _ := fx.run(bashPayload(shape.build(levels), fx.repo["reviewed"]), invocation{entrypoint: cli(), procCwd: fx.tmp})
			if elapsed := time.Since(began); elapsed > wallBound(5*time.Second) {
				t.Errorf("%s, %d levels: took %s", shape.name, levels, elapsed)
			}
			if code != allowed && code != refused {
				t.Errorf("%s, %d levels: exit %d (%.200s)", shape.name, levels, code, stderr)
			}
			if levels*shape.per > maxNesting && (code != refused || !strings.HasPrefix(stderr, "Refused:")) {
				t.Errorf("%s, %d levels: exit %d, want %d (%.200s)", shape.name, levels, code, refused, stderr)
			}
		}
	}
}

// TestAParseThatRunsOutOfTimeIsRefused pins that the parse itself is held to the deadline: a text the
// bounds let through that the parser is slow on is given up on, not waited for.
func TestAParseThatRunsOutOfTimeIsRefused(t *testing.T) {
	gaveUp := func(deadline time.Time, text string) (stuck bool) {
		defer func() {
			if recovered := recover(); recovered != nil {
				failure, ok := recovered.(unreadable)
				stuck = ok && strings.Contains(failure.reason, errDeadline.Error())
			}
		}()
		_, _ = parseShell(text, deadline)
		return false
	}
	if !gaveUp(time.Now().Add(-time.Second), "echo hi") {
		t.Errorf("a deadline that has passed did not stop the parse")
	}
	slow := strings.Repeat("if true; then ", 150000) + "gh pr create" + strings.Repeat("; fi", 150000)
	began := time.Now()
	if !gaveUp(time.Now().Add(20*time.Millisecond), slow) {
		t.Errorf("a parse that outlasts the deadline was waited for")
	}
	if elapsed := time.Since(began); elapsed > time.Second {
		t.Errorf("the parse was waited for %s past a deadline of 20ms", elapsed)
	}
	if gaveUp(time.Now().Add(time.Minute), "echo hi") {
		t.Errorf("a parse with time left was given up on")
	}
}

func TestLongCommandsAreLinear(t *testing.T) {
	fx := behaviourFixture(t)
	unreviewed := fx.repo["unreviewed"]
	for _, tc := range []struct {
		name    string
		command string
		want    int
	}{
		{"200 KB of 'gh pr' words, no create", strings.Repeat("gh pr ", 34000), allowed},
		{"200 KB of 'pr new' mentions, ending in a read", strings.Repeat("echo pr; ", 22000) + "gh pr list", allowed},
		{"200 KB of $( ) substitutions", strings.Repeat("echo $(echo y) ", 14000) + "echo pr create", allowed},
		{"200 KB of single-quoted words", "echo " + strings.Repeat("'a b' ", 40000) + "pr create", allowed},
		{"200 KB single word", "echo " + strings.Repeat("a", 200000) + " pr create", allowed},
		{"200 KB of segments ending in a create", strings.Repeat("gh pr list; ", 17000) + "gh pr create", refused},
		{"200 KB of chained && ending in a create", strings.Repeat("true && ", 20000) + "gh pr create", refused},
		{"200 KB of nested subshells", strings.Repeat("(", 5000) + "gh pr create" + strings.Repeat(")", 5000), refused},
		{"5000 file-writing here-documents ending in a create", strings.Repeat("cat > /tmp/f.md <<'EOF'\nx (y\nEOF\n", 5000) + "gh pr create", refused},
		{"5000 python here-documents ending in a create", strings.Repeat("python3 - <<'EOF'\nprint(1)\nEOF\n", 5000) + "gh pr create", refused},
		{"a 100 KB patch of continuation lines, then a create", "git apply --whitespace=fix <<'PATCH'\n--- /dev/null\n+++ b/x.sh\n@@ -0,0 +1,20000 @@\n" + strings.Repeat("+x \\\n", 20000) + "PATCH\nbash x.sh; gh pr create", refused},
		{"nested loops", strings.Repeat("for i in 1 2; do ", 20) + "gh pr create" + strings.Repeat("; done", 20), refused},
		{"forty nested for loops", strings.Repeat("for i in 1 2; do ", 40) + "gh pr create" + strings.Repeat("; done", 40), refused},
		{"forty nested while loops", strings.Repeat("while true; do ", 40) + "gh pr create" + strings.Repeat("; done", 40), refused},
		{"two hundred nested for loops", strings.Repeat("for i in 1 2; do ", 200) + "gh pr create" + strings.Repeat("; done", 200), refused},
	} {
		began := time.Now()
		code, stderr, _ := fx.run(bashPayload(tc.command, unreviewed), invocation{entrypoint: cli(), procCwd: fx.tmp})
		if elapsed := time.Since(began); elapsed > wallBound(15*time.Second) {
			t.Errorf("%s: took %s", tc.name, elapsed)
		}
		if code != tc.want {
			t.Errorf("%s: exit %d, want %d (%.200s)", tc.name, code, tc.want, stderr)
		}
	}
}
