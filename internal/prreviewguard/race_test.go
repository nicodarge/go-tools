package prreviewguard

import (
	"runtime/debug"
	"time"
)

// wallBound widens a wall-clock bound under the race detector, which slows this code by an order of magnitude.
func wallBound(d time.Duration) time.Duration {
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, s := range info.Settings {
			if s.Key == "-race" && s.Value == "true" {
				return 3 * d
			}
		}
	}
	return d
}
