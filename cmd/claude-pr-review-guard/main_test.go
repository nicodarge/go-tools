package main

import (
	"io"
	"math"
	"runtime/debug"
	"testing"
)

type limitProbe struct{ started bool }

func (p *limitProbe) Read([]byte) (int, error) {
	limit := debug.SetMemoryLimit(math.MaxInt64)
	debug.SetMemoryLimit(limit)
	p.started = limit != math.MaxInt64
	return 0, io.EOF
}

func TestRunStartsTheMemoryWatchdogBeforeReadingThePayload(t *testing.T) {
	t.Cleanup(func() { debug.SetMemoryLimit(math.MaxInt64) })
	debug.SetMemoryLimit(math.MaxInt64)
	probe := &limitProbe{}
	if code := run(probe, io.Discard, io.Discard, nil, func(int) {}); code != 0 {
		t.Fatalf("exit %d, want 0 for a run outside the cli", code)
	}
	if !probe.started {
		t.Error("the soft memory limit was unset while the payload was read: the watchdog was not started first")
	}
}
