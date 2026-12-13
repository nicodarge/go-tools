package prreviewguard

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A hook that is killed on its own timeout exits with a code that lets the call through, so the guard
// has to give up first.
func TestOverallDeadlineRefuses(t *testing.T) {
	fx := behaviourFixture(t)
	previous := hookDeadline
	hookDeadline = time.Nanosecond
	t.Cleanup(func() { hookDeadline = previous })
	code, stderr, _ := fx.run(bashPayload("gh pr create --fill", fx.repo["reviewed"]), invocation{entrypoint: cli(), procCwd: fx.tmp})
	if code != refused || !strings.Contains(stderr, "deadline") {
		t.Errorf("exit %d, want %d naming the deadline (%s)", code, refused, strings.TrimSpace(stderr))
	}
}

// The deadline bounds the whole run, not only the phases that check it: a run that is stuck before any
// of them (here, reading the payload) is refused when the deadline passes, and what it writes once it
// is released is never copied out.
func TestARunStuckInAnyPhaseIsRefusedAtTheDeadline(t *testing.T) {
	previous := hookDeadline
	hookDeadline = 100 * time.Millisecond
	t.Cleanup(func() { hookDeadline = previous })
	stuck, release := io.Pipe()
	t.Cleanup(func() { _ = release.Close() })
	var stdout, stderr bytes.Buffer
	returned := make(chan int, 1)
	go func() {
		returned <- Run(stuck, &stdout, &stderr, []string{"CLAUDE_CODE_ENTRYPOINT=cli"}, t.TempDir())
	}()
	var code int
	select {
	case code = <-returned:
	case <-time.After(wallBound(5 * time.Second)):
		t.Fatal("Run was still waiting for the stuck run past a deadline of 100ms")
	}
	if code != refused || !strings.HasPrefix(stderr.String(), "Refused:") || !strings.Contains(stderr.String(), "deadline") || stdout.Len() != 0 {
		t.Errorf("exit %d, want %d naming the deadline (stdout %q, stderr %q)", code, refused, stdout.String(), stderr.String())
	}
	refusal := stderr.String()
	_ = release.Close()
	time.Sleep(100 * time.Millisecond)
	if stdout.Len() != 0 || stderr.String() != refusal {
		t.Errorf("the abandoned run wrote after the deadline (stdout %q, stderr %q)", stdout.String(), stderr.String())
	}
}

// A pr-reviewer verdict that is being recorded when the deadline passes is let through, as every failure
// of that path is: a SubagentStop hook never blocks. The git of the recording hangs and leaves a child
// holding its output pipes, so the run stays stuck past the deadline and Run answers for it.
func TestARecordingThatRunsOutOfTimeIsLetThrough(t *testing.T) {
	fx := newFixture(t)
	sf := &stopFixture{fixture: fx}
	rec := fx.build("rec")
	tip := fx.git(rec, "rev-parse", "HEAD")
	base := fx.git(rec, "merge-base", "HEAD", "origin/production")
	data, err := json.Marshal(map[string]any{"hook_event_name": "SubagentStop", "agent_type": "pr-reviewer", "agent_id": "a1", "cwd": rec,
		"last_assistant_message": sf.report(tip, "ready to merge", base, "")})
	if err != nil {
		t.Fatal(err)
	}
	fx.stubBinary(filepath.Join(fx.tmp, "stubs", "held"), "git")
	previous := hookDeadline
	hookDeadline = 500 * time.Millisecond
	t.Cleanup(func() { hookDeadline = previous })
	began := time.Now()
	code, stderr, stdout := fx.run(string(data), invocation{entrypoint: cli(), pathOnly: filepath.Join(fx.tmp, "stubs", "held") + ":" + os.Getenv("PATH"), procCwd: rec})
	if elapsed := time.Since(began); elapsed > wallBound(2500*time.Millisecond) {
		t.Errorf("the run was waited for %s past a deadline of 500ms", elapsed)
	}
	if code != allowed || strings.Contains(stderr, "Refused:") || !strings.Contains(stderr, "deadline") || stdout != "" {
		t.Errorf("exit %d, want %d without a refusal (stdout %q, stderr %q)", code, allowed, stdout, stderr)
	}
}

// Many lines of nested arithmetic expansions are read in time that does not grow with the square of the
// nesting: a nested expansion is part of the text of the one around it and is not read again.
func TestNestedArithmeticExpansionsAreReadQuickly(t *testing.T) {
	fx := behaviourFixture(t)
	line := `: "` + strings.Repeat("$((", 900) + " 1 " + strings.Repeat("))", 900) + `"`
	command := "echo --no-verify\n" + strings.Repeat(line+"\n", 60)
	if len(command) > maxCommandBytes {
		t.Fatalf("the command is %d bytes, over the cap of %d", len(command), maxCommandBytes)
	}
	began := time.Now()
	code, stderr, _ := fx.run(bashPayload(command, fx.repo["reviewed"]), invocation{entrypoint: cli(), procCwd: fx.tmp})
	if elapsed := time.Since(began); elapsed > wallBound(5*time.Second) {
		t.Errorf("took %s", elapsed)
	}
	if code != allowed {
		t.Errorf("exit %d, want %d (%.200s)", code, allowed, stderr)
	}
}

// An arithmetic expansion is skipped only when it lies inside the text of one already read: the walk
// visits the command of a statement before its redirections, which are written first, so an expansion
// that merely ends earlier is not nested and still changes what a variable holds.
func TestArithmeticInARedirectionStillChangesWhatAVariableHolds(t *testing.T) {
	fx := behaviourFixture(t)
	fx.runBehaviour(t, []behaviour{
		{"an assignment in an output redirection written before the command", "@unreviewed@",
			"D=@reviewed@; >$((D=1)) echo $((2)); cd $D; gh pr create --fill", refused, "cannot determine"},
		{"an assignment in an input redirection written before the command", "@unreviewed@",
			"D=@reviewed@; <$((D=1)) cat $((22)); cd $D; gh pr create --fill", refused, "cannot determine"},
		{"an assignment in an error redirection written before the command", "@unreviewed@",
			"D=@reviewed@; 2>$((D=1)) cat $((22)); cd $D; gh pr create --fill", refused, "cannot determine"},
		{"an assignment nested in another expansion", "@unreviewed@",
			"D=@reviewed@; : $(( $((D=1)) )); cd $D; gh pr create --fill", refused, "cannot determine"},
		{"an expansion that assigns nothing leaves the variable known", "@unreviewed@",
			"D=@reviewed@; : $((1)); cd $D; gh pr create --fill", allowed, ""},
		{"an assignment in a redirection before a push of the variable", "@unreviewed@",
			`B=main; >$((B=feat)) echo $((1)); git push origin "$B"`, refused, "built at run time"},
		{"an assignment nested in another expansion before a push of the variable", "@unreviewed@",
			`B=main; : $(( $((B=feat)) )); git push origin "$B"`, refused, "built at run time"},
	})
}

func TestTooManyCallsAreRefused(t *testing.T) {
	fx := behaviourFixture(t)
	var calls []string
	for index := range 3 * maxEntries {
		calls = append(calls, fmt.Sprintf("gh pr create --fill --title t%d", index))
	}
	code, stderr, _ := fx.run(bashPayload(strings.Join(calls, "\n"), fx.repo["reviewed"]), invocation{entrypoint: cli(), procCwd: fx.tmp})
	if code != refused || !strings.Contains(stderr, "too many") {
		t.Errorf("exit %d, want %d naming the cap (%.200s)", code, refused, stderr)
	}
	code, stderr, _ = fx.run(bashPayload(strings.Join(calls[:maxEntries/2], "\n"), fx.repo["reviewed"]), invocation{entrypoint: cli(), procCwd: fx.tmp})
	if code != allowed {
		t.Errorf("half the cap: exit %d, want %d (%.200s)", code, allowed, stderr)
	}
}

func TestOversizedCommandIsRefused(t *testing.T) {
	fx := behaviourFixture(t)
	run := func(command string) (int, string) {
		code, stderr, _ := fx.run(bashPayload(command, fx.tmp), invocation{entrypoint: cli(), procCwd: fx.tmp})
		return code, stderr
	}
	if code, stderr := run("echo " + strings.Repeat("a", maxCommandBytes)); code != refused || !strings.HasPrefix(stderr, "Refused:") || !strings.Contains(stderr, fmt.Sprintf("exceeds the %d bytes the guard reads", maxCommandBytes)) {
		t.Errorf("a command over the cap: exit %d, want %d naming the size (%.200s)", code, refused, stderr)
	}
	if code, stderr := run("echo " + strings.Repeat("a", maxCommandBytes-len("echo "))); code != allowed {
		t.Errorf("a command of exactly the cap: exit %d, want %d (%.200s)", code, allowed, stderr)
	}
}

func TestOversizedPayloadIsRefused(t *testing.T) {
	fx := behaviourFixture(t)
	pad := strings.Repeat("a", maxPayloadBytes)
	code, stderr, _ := fx.run(`{"tool_name":"Bash","tool_input":{"command":"echo"},"pad":"`+pad+`"}`, invocation{entrypoint: cli(), procCwd: fx.tmp})
	if code != refused || !strings.HasPrefix(stderr, "Refused:") || !strings.Contains(stderr, "payload") {
		t.Errorf("a payload over the cap: exit %d, want %d naming the payload (%.200s)", code, refused, stderr)
	}
	code, stderr, _ = fx.run(`{"hook_event_name":"SubagentStop","agent_type":"pr-reviewer","pad":"`+pad+`"}`, invocation{entrypoint: cli(), procCwd: fx.tmp})
	if code != allowed {
		t.Errorf("a SubagentStop payload over the cap: exit %d, want %d (%.200s)", code, allowed, stderr)
	}
}

// Only a top-level hook_event_name that names SubagentStop, in a payload with no top-level tool_name, exempts
// a payload the guard cannot read whole: a command never is exempt, whatever its text or its nested keys say.
func TestOnlyATopLevelSubagentStopIsExemptWhenUnreadable(t *testing.T) {
	fx := behaviourFixture(t)
	pad := strings.Repeat("a", maxPayloadBytes)
	for name, payload := range map[string]string{
		"a nested key in a Bash command, over the cap":    `{"tool_name":"Bash","tool_input":{"command":"gh pr create --fill","hook_event_name":"SubagentStop"},"pad":"` + pad + `"}`,
		"a nested key in a Monitor command, over the cap": `{"tool_name":"Monitor","tool_input":{"command":"gh pr create --fill","hook_event_name":"SubagentStop"},"pad":"` + pad + `"}`,
		"a nested key before the pad, over the cap":       `{"x":{"hook_event_name":"SubagentStop"},"agent_type":"pr-reviewer","pad":"` + pad + `"}`,
		"the event after the pad, over the cap":           `{"pad":"` + pad + `","hook_event_name":"SubagentStop"}`,
		"the event with a tool_name, over the cap":        `{"hook_event_name":"SubagentStop","tool_name":"Bash","tool_input":{"command":"gh pr create --fill"},"pad":"` + pad + `"}`,
		"a nested key in a truncated payload":             `{"tool_name":"Bash","tool_input":{"command":"gh pr create --fill","hook_event_name":"SubagentStop"}`,
		"the event with a tool_name in a truncated one":   `{"hook_event_name":"SubagentStop","tool_name":"Bash","tool_input":{"command":"gh pr create --fill"}`,
	} {
		code, stderr, _ := fx.run(payload, invocation{entrypoint: cli(), procCwd: fx.tmp})
		if code != refused || !strings.HasPrefix(stderr, "Refused:") {
			t.Errorf("%s: exit %d, want %d (%.200s)", name, code, refused, stderr)
		}
	}
	for name, payload := range map[string]string{
		"the event before the pad, over the cap":     `{"session_id":"s","hook_event_name":"SubagentStop","pad":"` + pad + `"}`,
		"the event after a nested object, truncated": `{"x":{"a":[1,{"b":2}]},"hook_event_name":"SubagentStop","agent_type":"pr-rev`,
	} {
		if code, stderr, _ := fx.run(payload, invocation{entrypoint: cli(), procCwd: fx.tmp}); code != allowed {
			t.Errorf("%s: exit %d, want %d (%.200s)", name, code, allowed, stderr)
		}
	}
}

// TestARunTimeNameOrFormatBesideAPullRequestIsRefused pins the over-refusals kept on purpose: a builtin
// that may name a GIT_CONFIG_* variable through a word built at run time cannot be told from one that
// does not, so a command that opens a pull request and holds one is refused, whatever the clone.
func TestARunTimeNameOrFormatBesideAPullRequestIsRefused(t *testing.T) {
	fx := behaviourFixture(t)
	runCases(t, fx, map[string]string{
		"a format built at run time and an argument": "printf \"$FMT\" \"$x\" > b.md; gh pr create --body-file b.md",
		"printf \"$@\"":                              "printf \"$@\" > b.md; gh pr create --body-file b.md",
		"an unquoted format":                         "printf $BODY > b.md; gh pr create --body-file b.md",
		"read, a name built at run time":             "read -r \"$v\"; gh pr create --fill",
		"read, an unquoted word":                     "read $opts x; gh pr create --fill",
		"mapfile, a name built at run time":          "mapfile -t \"$n\" < f; gh pr create --fill",
		"printf -v, a name built at run time":        "printf -v \"$n\" x; gh pr create --fill",
		"read -a, a name built at run time":          "read -a \"${arr[0]}\" <<< x; gh pr create --fill",
		"command, a word built at run time after it": "command \"$o\" ls; gh pr create --fill",
		"read, a glob name":                          "read file*; gh pr create --fill",
		"printf, an indirect format":                 "printf \"${!F}\"; gh pr create --fill",
		"getopts, a variable built at run time":      "getopts ab: \"$name\"; gh pr create --fill",
		"getopts, the arguments after it":            "getopts ab: \"$o\" \"$@\"; gh pr create --fill",
		"command, a glob":                            "command *; gh pr create --fill",
		"command -v, a name built at run time":       "command -v \"$t\"; gh pr create --fill",
		"export, the positional parameters":          "export \"$@\"; gh pr create --fill",
		"export, a variable":                         "export $VARS; gh pr create --fill",
		"export, a quoted variable":                  "export \"$VARS\"; gh pr create --fill",
		"declare -x, a name built at run time":       "declare -x \"$name\"; gh pr create --fill",
		"local, a name built at run time":            "local \"$v\"; gh pr create --fill",
		"readonly, a name built at run time":         "readonly \"$v\"; gh pr create --fill",
		"export, a glob":                             "export *.env; gh pr create --fill",
		"export, a glob beside a bare push word":     "export *.env; git push origin HEAD",
		"export, a substitution":                     "export $(cat .env | xargs); gh pr create --fill",
		"export, an assignment named at run time":    "export \"$name=$value\"; gh pr create --fill",
		"env, a glob":                                "env *.x gh pr create --fill",
	}, "@reviewed@", refused, "cannot be read reliably")
	runCases(t, fx, map[string]string{
		"export, a glob, an echoed push word":                   "export *.env; echo push",
		"export, a name built at run time, no call after it":    "export \"$name=vim\"; echo push",
		"export, a name built at run time, a pull request only": ": gh pr create --fill; export \"$name=vim\"",
	}, "@reviewed@", allowed, "")
}

// TestAGitConfigNameOrFunctionPrefixBesideAPushIsRefused pins what is refused though the real command does no
// harm: a name with a variable in it that starts GIT_CONFIG_, and a prefix assignment that stays on the state
// after a function call.
func TestAGitConfigNameOrFunctionPrefixBesideAPushIsRefused(t *testing.T) {
	fx := behaviourFixture(t)
	runCases(t, fx, map[string]string{
		"a prefix of GIT_CONFIG_COUNT before a function, then a push":      "f() { :; }; GIT_CONFIG_COUNT=0 f; git push origin feat_x",
		"a for variable that starts GIT_CONFIG_":                           "for GIT_CONFIG_$X in a; do :; done; git push origin feat_x",
		"a quoted declaration that starts GIT_CONFIG_":                     "export \"GIT_CONFIG_$X=1\"; git push origin feat_x",
		"a prefix of GIT_WORK_TREE before a function, then a pull request": "f() { echo; }; GIT_WORK_TREE=. f; gh pr create --fill",
		"an indirect default assignment beside a push":                     "n=FOO; : ${!n:=x}; git push origin feat_x",
		"an indirect default assignment beside an echoed push word":        "n=FOO; : ${!n:=x}; echo push",
	}, "@reviewed@", refused, "")
}

// TestAPrefixOfGHRepoBeforeAFunctionBesideAPushOrPullRequestIsRefused pins what is refused though bash does
// no harm: the prefix is restored once the function returns, and the guard does not apply it.
func TestAPrefixOfGHRepoBeforeAFunctionBesideAPushOrPullRequestIsRefused(t *testing.T) {
	fx := behaviourFixture(t)
	earlier := "export GH_REPO=nicodarge/reviewed; "
	runCases(t, fx, map[string]string{
		"a function that exports another repository":                  earlier + "f() { export GH_REPO=nicodarge/other; }; GH_REPO=nicodarge/zzz f; gh pr create --fill",
		"a function that assigns another repository, the clone's own": earlier + "f() { GH_REPO=nicodarge/other; }; GH_REPO=nicodarge/reviewed f; gh pr create --fill",
		"a function that does nothing, the clone's own prefix":        "f() { echo; }; GH_REPO=nicodarge/reviewed f; gh pr create --fill",
		"a function that does nothing, beside a push":                 "f() { echo; }; GH_REPO=nicodarge/other f; git push origin feat_x",
		"a function that pushes":                                      "f() { git push origin feat_x; }; GH_REPO=nicodarge/other f",
		"a prefix naming the clone's own repository":                  "f() { gh pr create --fill; }; GH_REPO=nicodarge/reviewed f",
		"an empty prefix":            "f() { gh pr create --fill; }; GH_REPO= f",
		"a prefix built at run time": "f() { gh pr create --fill; }; GH_REPO=$X f",
	}, "@reviewed@", refused, "")
}

// TestATextFilterTheGuardCannotPlaceInTheProgramIsRefusedBesideAPullRequest pins what is refused though the
// filter runs nothing: the program changes what a name runs as a whole (a PATH with the old one behind, a
// file sourced), or the statement belongs to a shell string, which has no place in the program the guard
// follows from the output to the shell.
func TestATextFilterTheGuardCannotPlaceInTheProgramIsRefusedBesideAPullRequest(t *testing.T) {
	fx := behaviourFixture(t)
	runCases(t, fx, map[string]string{
		"a PATH put in front":        "export PATH=~/bin:$PATH; grep x <<< \"$Y\"; gh pr create --fill",
		"a library sourced":          "source ~/.nvm/nvm.sh; grep x <<< \"$Y\"; gh pr create --fill",
		"a filter in a shell string": "sh -c 'grep x <<< \"$Y\"'; gh pr create --fill",
		"env in front of cat":        "env FOO=1 cat <<< \"$Y\"; gh pr create --fill",
		"sudo in front of tee":       "sudo tee /etc/x <<< \"$Y\"; gh pr create --fill",
	}, "@reviewed@", refused, "")
}
