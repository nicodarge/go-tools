package main

import (
	"io"
	"math"
	"runtime/debug"
	"strings"
	"testing"
)

func TestRunStartsTheMemoryWatchdog(t *testing.T) {
	t.Cleanup(func() { debug.SetMemoryLimit(math.MaxInt64) })
	debug.SetMemoryLimit(math.MaxInt64)
	if code := run(strings.NewReader(""), io.Discard, io.Discard, nil, func(int) {}); code != 0 {
		t.Fatalf("exit %d, want 0 for a run outside the cli", code)
	}
	if limit := debug.SetMemoryLimit(math.MaxInt64); limit == math.MaxInt64 {
		t.Error("run left the soft memory limit unset: the watchdog was not started")
	}
}
