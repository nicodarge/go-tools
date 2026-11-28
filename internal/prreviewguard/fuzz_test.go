package prreviewguard

import (
	"encoding/json"
	"os"
	"testing"
)

// FuzzAnalyze feeds commands to the shell reading alone: it may refuse a command as unreadable but
// must never panic, whatever the text.
func FuzzAnalyze(f *testing.F) {
	data, err := os.ReadFile("testdata/parity.json")
	if err != nil {
		f.Fatal(err)
	}
	var c corpus
	if err = json.Unmarshal(data, &c); err != nil {
		f.Fatal(err)
	}
	for _, tc := range c.Cases {
		var payload struct {
			ToolInput struct {
				Command string `json:"command"`
			} `json:"tool_input"`
		}
		if json.Unmarshal([]byte(tc.Payload), &payload) == nil && payload.ToolInput.Command != "" && len(payload.ToolInput.Command) < 2000 {
			f.Add(payload.ToolInput.Command)
		}
	}
	r := &runner{env: []string{"HOME=" + os.TempDir()}}
	f.Fuzz(func(_ *testing.T, command string) {
		r.analyze(command, os.TempDir())
	})
}
