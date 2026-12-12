package prreviewguard

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

// A hook that the kernel kills for its memory exits with a code that lets the call through, so the guard
// has to refuse first.
func TestMemoryWatchdogRefusesAndExits(t *testing.T) {
	var stderr bytes.Buffer
	exited := make(chan int, 1)
	stop := watchMemory(1, &stderr, func(code int) { exited <- code })
	defer stop()
	select {
	case code := <-exited:
		if code != exitRefused || !strings.HasPrefix(stderr.String(), "Refused: ") {
			t.Errorf("exit %d, want %d with a Refused: line (%q)", code, exitRefused, stderr.String())
		}
	case <-time.After(wallBound(10 * time.Second)):
		t.Fatal("the watchdog did not stop a process above its budget")
	}
}

func TestMemoryWatchdogLeavesAProcessWithinBudget(t *testing.T) {
	var stderr bytes.Buffer
	exited := make(chan int, 1)
	stop := watchMemory(1<<60, &stderr, func(code int) { exited <- code })
	defer stop()
	select {
	case code := <-exited:
		t.Errorf("the watchdog stopped a process within its budget with exit %d", code)
	case <-time.After(20 * memoryPoll):
	}
}
