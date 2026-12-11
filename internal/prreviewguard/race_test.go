package prreviewguard

import (
	"runtime/debug"
	"time"
)

// wallBound widens a wall-clock bound when the race detector is on, which runs this code about twenty times slower.
func wallBound(d time.Duration) time.Duration {
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, s := range info.Settings {
			if s.Key == "-race" && s.Value == "true" {
				return 4 * d
			}
		}
	}
	return d
}
