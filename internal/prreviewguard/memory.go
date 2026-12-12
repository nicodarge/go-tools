package prreviewguard

import (
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime/debug"
	"runtime/metrics"
	"strconv"
	"strings"
	"time"
)

const (
	// maxCommandBytes bounds the command text the guard reads; maxPayloadBytes bounds the hook payload,
	// which carries the command with up to six bytes of JSON escape for each of its own.
	maxCommandBytes = 1 << 20
	maxPayloadBytes = 8 << 20

	// The budget is the share of the memory cap of the guard's own cgroup that it may hold, up to
	// memoryCeiling; the soft limit is the share of the budget at which the collector works harder.
	cgroupShare = 70
	limitShare  = 75
	memoryPoll  = 5 * time.Millisecond
	cgroupRoot  = "/sys/fs/cgroup"
	selfCgroup  = "/proc/self/cgroup"
)

// memoryCeiling is the budget when the cgroup holds no tighter cap.
var memoryCeiling uint64 = 512 << 20

// WatchMemory makes the guard refuse when the memory it holds passes its budget. The hook runs behind
// claude-hook-fail-open, which lets through a process the kernel killed for its memory (exit 137), and in a
// cgroup that Claude Code caps at a share of the machine's memory, so the guard stops itself with the
// refusal before that cap. exit is os.Exit. The returned function stops the sampling.
func WatchMemory(stderr io.Writer, exit func(int)) (stop func()) {
	budget := memoryBudget(os.ReadFile)
	debug.SetMemoryLimit(clampInt64(budget / 100 * limitShare))
	return watchMemory(budget, stderr, exit)
}

func clampInt64(v uint64) int64 {
	if v > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(v)
}

// memoryBudget is the smaller of memoryCeiling and a share of the tightest memory.max on the path from the
// cgroup this process is in up to the root. An unreadable cgroup leaves the ceiling.
func memoryBudget(read func(string) ([]byte, error)) uint64 {
	budget := memoryCeiling
	if capBytes, found := cgroupMemoryCap(read); found {
		budget = min(budget, capBytes/100*cgroupShare)
	}
	return budget
}

func cgroupMemoryCap(read func(string) ([]byte, error)) (tightest uint64, found bool) {
	own, err := read(selfCgroup)
	if err != nil {
		return 0, false
	}
	var path string
	for _, line := range strings.Split(string(own), "\n") {
		if rest, ok := strings.CutPrefix(line, "0::"); ok {
			path = rest
			break
		}
	}
	if !strings.HasPrefix(path, "/") {
		return 0, false
	}
	for dir := path; ; dir = filepath.Dir(dir) {
		if text, readErr := read(filepath.Join(cgroupRoot, dir, "memory.max")); readErr == nil {
			if value, parseErr := strconv.ParseUint(strings.TrimSpace(string(text)), 10, 64); parseErr == nil && (!found || value < tightest) {
				tightest, found = value, true
			}
		}
		if dir == "/" {
			return tightest, found
		}
	}
}

// heldBytes is the memory the Go runtime holds from the system and has not given back, the figure
// debug.SetMemoryLimit bounds.
func heldBytes() uint64 {
	samples := []metrics.Sample{{Name: "/memory/classes/total:bytes"}, {Name: "/memory/classes/heap/released:bytes"}}
	metrics.Read(samples)
	return samples[0].Value.Uint64() - samples[1].Value.Uint64()
}

// watchMemory refuses and exits when heldBytes is above budget. The returned function stops the sampling.
func watchMemory(budget uint64, stderr io.Writer, exit func(int)) (stop func()) {
	done := make(chan struct{})
	go func() {
		ticker := time.NewTicker(memoryPoll)
		defer ticker.Stop()
		for {
			if heldBytes() > budget {
				_, _ = fmt.Fprintf(stderr, "Refused: claude-pr-review-guard exceeded %d MiB of memory reading this call; "+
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
