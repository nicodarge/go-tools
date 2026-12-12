package main

import (
	"io"
	"math"
	"runtime/debug"
	"testing"
)

type limitProbe struct{ called, started bool }

func (p *limitProbe) Read([]byte) (int, error) {
	limit := debug.SetMemoryLimit(math.MaxInt64)
	debug.SetMemoryLimit(limit)
	p.called = true
	p.started = limit != math.MaxInt64
	return 0, io.EOF
}

func TestRunStartsTheMemoryWatchdogBeforeReadingThePayload(t *testing.T) {
	t.Cleanup(func() { debug.SetMemoryLimit(math.MaxInt64) })
	debug.SetMemoryLimit(math.MaxInt64)
	probe := &limitProbe{}
	if code := run(probe, io.Discard, io.Discard, []string{"CLAUDE_CODE_ENTRYPOINT=cli"}, func(int) {}); code != 2 {
		t.Fatalf("exit %d, want 2 for an empty payload read inside the cli", code)
	}
	if !probe.called {
		t.Fatal("run never read the payload")
	}
	if !probe.started {
		t.Error("the soft memory limit was unset while the payload was read: the watchdog was not started first")
	}
}
