package prreviewguard

import (
	"bytes"
	"errors"
	"io/fs"
	"math"
	"runtime"
	"runtime/debug"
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

// WatchMemory is what main calls: a process that allocates and touches memory past the budget is refused
// with exit 2 and a Refused: line.
func TestWatchMemoryRefusesAProcessThatGrowsPastItsBudget(t *testing.T) {
	const growth = 96 << 20
	savedCeiling := memoryCeiling
	t.Cleanup(func() {
		memoryCeiling = savedCeiling
		debug.SetMemoryLimit(math.MaxInt64)
	})
	memoryCeiling = heldBytes() + growth/2
	var stderr bytes.Buffer
	exited := make(chan int, 1)
	stop := WatchMemory(&stderr, func(code int) {
		select {
		case exited <- code:
		default:
		}
	})
	defer stop()
	select {
	case code := <-exited:
		t.Fatalf("exit %d before the process grew (%q)", code, stderr.String())
	case <-time.After(20 * memoryPoll):
	}
	block := make([]byte, growth)
	for index := 0; index < len(block); index += 4096 {
		block[index] = 1
	}
	select {
	case code := <-exited:
		if code != exitRefused {
			t.Errorf("exit %d, want %d", code, exitRefused)
		}
	case <-time.After(wallBound(10 * time.Second)):
		t.Error("WatchMemory did not stop a process that grew past its budget")
	}
	runtime.KeepAlive(block)
	if !strings.HasPrefix(stderr.String(), "Refused: ") {
		t.Errorf("standard error %q does not start with Refused:", stderr.String())
	}
}

func TestMemoryBudgetFollowsTheTightestCgroupCap(t *testing.T) {
	savedCeiling := memoryCeiling
	t.Cleanup(func() { memoryCeiling = savedCeiling })
	memoryCeiling = 512 << 20
	reader := func(files map[string]string) func(string) ([]byte, error) {
		return func(path string) ([]byte, error) {
			if text, ok := files[path]; ok {
				return []byte(text), nil
			}
			return nil, fs.ErrNotExist
		}
	}
	const scope = "/sys/fs/cgroup/user.slice/user-1000.slice/claude-cmd-1.scope/memory.max"
	const parent = "/sys/fs/cgroup/user.slice/user-1000.slice/memory.max"
	const root = "/sys/fs/cgroup/memory.max"
	const self = "/proc/self/cgroup"
	const own = "0::/user.slice/user-1000.slice/claude-cmd-1.scope\n"
	for _, tc := range []struct {
		name  string
		files map[string]string
		want  uint64
	}{
		{"no cgroup file", map[string]string{}, 512 << 20},
		{"a cgroup v1 listing only", map[string]string{self: "12:memory:/x\n1:name=systemd:/x\n"}, 512 << 20},
		{"no memory.max on the path", map[string]string{self: own}, 512 << 20},
		{"every cap is max", map[string]string{self: own, scope: "max\n", parent: "max\n"}, 512 << 20},
		{"a cap above the ceiling", map[string]string{self: own, scope: "4000000000\n"}, 512 << 20},
		{"the scope's cap", map[string]string{self: own, scope: "300000000\n"}, 210000000},
		{"the scope's cap, a looser parent", map[string]string{self: own, scope: "300000000\n", parent: "900000000\n"}, 210000000},
		{"a parent's cap, the scope uncapped", map[string]string{self: own, scope: "max\n", parent: "200000000\n"}, 140000000},
		{"the root's cap", map[string]string{self: own, root: "100000000\n"}, 70000000},
		{"the root cgroup", map[string]string{self: "0::/\n", root: "100000000\n"}, 70000000},
		{"an unreadable value is skipped", map[string]string{self: own, scope: "garbage\n", parent: "200000000\n"}, 140000000},
		{"another hierarchy first", map[string]string{self: "5:cpu:/y\n0::/user.slice/user-1000.slice/claude-cmd-1.scope\n", scope: "300000000\n"}, 210000000},
	} {
		if got := memoryBudget(reader(tc.files)); got != tc.want {
			t.Errorf("%s: budget %d, want %d", tc.name, got, tc.want)
		}
	}
	failing := func(string) ([]byte, error) { return nil, errors.New("denied") }
	if got := memoryBudget(failing); got != 512<<20 {
		t.Errorf("an unreadable cgroup: budget %d, want the ceiling", got)
	}
}
