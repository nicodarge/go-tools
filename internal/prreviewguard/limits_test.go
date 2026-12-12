package prreviewguard

import (
	"bytes"
	"fmt"
	"io"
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
// of them (here, reading the payload) is refused when the deadline passes, and what it writes later is
// never copied out.
func TestARunStuckInAnyPhaseIsRefusedAtTheDeadline(t *testing.T) {
	previous := hookDeadline
	hookDeadline = 100 * time.Millisecond
	t.Cleanup(func() { hookDeadline = previous })
	stuck, release := io.Pipe()
	t.Cleanup(func() { _ = release.Close() })
	var stdout, stderr bytes.Buffer
	began := time.Now()
	code := Run(stuck, &stdout, &stderr, []string{"CLAUDE_CODE_ENTRYPOINT=cli"}, t.TempDir())
	if elapsed := time.Since(began); elapsed > wallBound(5*time.Second) {
		t.Errorf("the run was waited for %s past a deadline of 100ms", elapsed)
	}
	if code != refused || !strings.HasPrefix(stderr.String(), "Refused:") || !strings.Contains(stderr.String(), "deadline") || stdout.Len() != 0 {
		t.Errorf("exit %d, want %d naming the deadline (stdout %q, stderr %q)", code, refused, stdout.String(), stderr.String())
	}
}

// Many lines of nested arithmetic expansions, none of which assigns, are read in time that does not
// grow with the square of the nesting: a nested expansion is read inside the text of the one around it.
func TestNestedArithmeticExpansionsAreReadQuickly(t *testing.T) {
	fx := behaviourFixture(t)
	line := `: "` + strings.Repeat("$((", 660) + " 1 " + strings.Repeat("))", 660) + `"`
	command := "echo --no-verify\n" + strings.Repeat(line+"\n", 60)
	began := time.Now()
	code, stderr, _ := fx.run(bashPayload(command, fx.repo["reviewed"]), invocation{entrypoint: cli(), procCwd: fx.tmp})
	if elapsed := time.Since(began); elapsed > wallBound(5*time.Second) {
		t.Errorf("took %s", elapsed)
	}
	if code != allowed {
		t.Errorf("exit %d, want %d (%.200s)", code, allowed, stderr)
	}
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
