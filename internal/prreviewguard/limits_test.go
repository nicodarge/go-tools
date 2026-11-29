package prreviewguard

import (
	"fmt"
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
