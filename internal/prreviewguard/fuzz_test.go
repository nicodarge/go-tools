package prreviewguard

import (
	"encoding/json"
	"os"
	"regexp"
	"testing"
)

var respelled = []string{"push", "--no-verify", "create", "ready", "git", "gh", "pr", "api", "pulls", "send-pack"}

// respell writes every standalone occurrence of word another way the shell reads as the same word, or
// as a word that is built at run time: a quote pair, a backslash, a one-alternative brace group or an
// ANSI-C quote inside it.
func respell(command, word string, variant int) string {
	pattern := regexp.MustCompile(`(^|[\s;&|(])` + regexp.QuoteMeta(word) + `($|[\s;&|)])`)
	spelled := word[:1] + `""` + word[1:]
	switch variant {
	case 1:
		spelled = word[:1] + `\` + word[1:]
	case 2:
		spelled = word[:1] + "{" + word[1:2] + "," + word[1:2] + "}" + word[2:]
	case 3:
		spelled = word[:1] + "$'" + word[1:2] + "'" + word[2:]
	}
	return pattern.ReplaceAllString(command, "${1}"+spelled+"${2}")
}

// found is true when the hook reads command and it has something to judge or cannot be completed;
// judged is true for the first of those, a call the command makes.
func found(r *runner, command string) (read, judged bool) {
	if !mentions(command) {
		return false, false
	}
	entries, reason, _ := r.analyze(command, os.TempDir())
	return len(entries) > 0 || reason != "", len(entries) > 0
}

// FuzzAnalyze feeds commands to the shell reading alone. It may refuse a command as unreadable but
// must never panic, whatever the text, and a command it finds something in must still be found
// something in once a word of it is spelled another way: a quote pair, a backslash, a brace group or an
// ANSI-C quote must not turn a refusal into an allowance.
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
	f.Fuzz(func(t *testing.T, command string) {
		if _, judged := found(r, command); !judged {
			return
		}
		for _, word := range respelled {
			for variant := range 4 {
				if other := respell(command, word, variant); other != command {
					if read, _ := found(r, other); !read {
						t.Fatalf("%q makes a call to judge, its respelling %q is not read at all", command, other)
					}
				}
			}
		}
	})
}
