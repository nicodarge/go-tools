package prreviewguard

import (
	"fmt"
	"io"
	"runtime/debug"
	"runtime/metrics"
	"time"
)

const (
	// maxCommandBytes bounds the command text the guard reads; maxPayloadBytes bounds the hook payload,
	// which carries the command with up to six bytes of JSON escape for each of its own.
	maxCommandBytes = 1 << 20
	maxPayloadBytes = 8 << 20

	memoryBudget = 512 << 20
	memoryLimit  = 384 << 20
	memoryPoll   = 5 * time.Millisecond
)

// WatchMemory makes the guard refuse when the memory it holds passes the budget. The hook runs behind
// claude-hook-fail-open, which lets through a process the kernel killed for its memory (exit 137), so the
// guard stops itself with the refusal first. The soft limit sits below the budget so that the collector
// works harder before the guard gives up. exit is os.Exit.
func WatchMemory(stderr io.Writer, exit func(int)) {
	debug.SetMemoryLimit(memoryLimit)
	_ = watchMemory(memoryBudget, stderr, exit)
}

// watchMemory samples the memory the Go runtime holds from the system and has not given back, the figure
// debug.SetMemoryLimit bounds, and refuses and exits when it is above budget. The returned function
// stops the sampling.
func watchMemory(budget uint64, stderr io.Writer, exit func(int)) (stop func()) {
	done := make(chan struct{})
	go func() {
		ticker := time.NewTicker(memoryPoll)
		defer ticker.Stop()
		samples := []metrics.Sample{{Name: "/memory/classes/total:bytes"}, {Name: "/memory/classes/heap/released:bytes"}}
		for {
			metrics.Read(samples)
			if samples[0].Value.Uint64()-samples[1].Value.Uint64() > budget {
				_, _ = fmt.Fprintf(stderr, "Refused: claude-pr-review-guard used more than %d MiB of memory reading this call; "+
					"the call is refused rather than let through. Split the command into smaller commands.\n", budget>>20)
				exit(exitRefused)
				return
			}
			select {
			case <-ticker.C:
			case <-done:
				return
			}
		}
	}()
	return func() { close(done) }
}
