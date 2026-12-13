package prreviewguard

import (
	"testing"
	"time"
)

// A deadline that passes while the first look reads a command that writes a file is flagged, so the full
// read that follows refuses at the deadline instead of letting the command through.
func TestFirstLookOfWrittenTextFlagsADeadline(t *testing.T) {
	past := &runner{deadline: time.Now().Add(-time.Second)}
	if !past.writesSpelledText("echo x > f", t.TempDir()) {
		t.Error("a deadline that has passed was not flagged")
	}
	live := &runner{deadline: time.Now().Add(time.Minute)}
	if live.writesSpelledText("echo x > f", t.TempDir()) {
		t.Error("a plain write was flagged")
	}
}
