// Package prreviewguard is the Claude Code hook that stands between a session and `gh pr create` /
// `gh pr ready`, and between a session and a `git push` that goes around the pre-push review gate.
//
// It is one program behind two hooks. As a PreToolUse hook on Bash it parses the command as shell
// (mvdan.cc/sh) and refuses, in a clone of a nicodarge repository, a pull request that is opened or
// readied without a clean recorded verdict for the pushed tip, and a push that skips the hooks. As a
// SubagentStop hook on pr-reviewer it records the verdict the reviewer's report states.
package prreviewguard

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

const (
	exitAllowed = 0
	exitRefused = 2
	toolName    = "Bash"
)

var subagentStop = regexp.MustCompile(`"hook_event_name"\s*:\s*"SubagentStop"`)

func refuse(stderr io.Writer, message string) int {
	_, _ = fmt.Fprintln(stderr, "Refused: "+message)
	return exitRefused
}

// Run reads one hook payload from stdin and returns the hook's exit code: 0 lets the call through
// and 2 refuses it (exit 1 would let a call through). The hook acts only when CLAUDE_CODE_ENTRYPOINT
// is cli, because managed settings reach unattended runs that follow no verdict flow. cwd is the
// directory a payload without one is judged in.
func Run(stdin io.Reader, stdout, stderr io.Writer, env []string, cwd string) (code int) {
	r := &runner{env: env}
	if r.getenv("CLAUDE_CODE_ENTRYPOINT") != "cli" {
		return exitAllowed
	}
	defer func() {
		if recovered := recover(); recovered != nil {
			code = refuse(stderr, fmt.Sprintf("claude-pr-review-guard failed (%v); the call is refused rather than let through.", recovered))
		}
	}()
	data, err := io.ReadAll(stdin)
	if err != nil {
		return refuse(stderr, fmt.Sprintf("claude-pr-review-guard failed (%v); the call is refused rather than let through.", err))
	}
	raw := lossyUTF8(data)
	var payload any
	if err = json.Unmarshal([]byte(raw), &payload); err != nil {
		if subagentStop.MatchString(raw) {
			return exitAllowed
		}
		return refuse(stderr, fmt.Sprintf("claude-pr-review-guard failed (%v); the call is refused rather than let through.", err))
	}
	object, isObject := payload.(map[string]any)
	if isObject && object["hook_event_name"] == "SubagentStop" {
		return r.recordReview(object, stdout, stderr)
	}
	if !isObject {
		return refuse(stderr, "hook payload is not a JSON object.")
	}
	if object["tool_name"] != toolName {
		return exitAllowed
	}
	input, _ := object["tool_input"].(map[string]any)
	command, isString := input["command"].(string)
	if !isString {
		return refuse(stderr, "Bash call carries no command.")
	}
	if !mentions(command) {
		return exitAllowed
	}
	sessionCwd, _ := object["cwd"].(string)
	if sessionCwd == "" || !isDir(sessionCwd) {
		sessionCwd = cwd
	}
	if message := r.judge(command, sessionCwd); message != "" {
		return refuse(stderr, message)
	}
	return exitAllowed
}

func (r *runner) recordReview(payload map[string]any, stdout, stderr io.Writer) (code int) {
	defer func() {
		if recovered := recover(); recovered != nil {
			_, _ = fmt.Fprintf(stderr, "claude-pr-review-guard: recording the pr-reviewer verdict failed (%v)\n", recovered)
			code = exitAllowed
		}
	}()
	if agent, _ := payload["agent_type"].(string); agent != "pr-reviewer" {
		return exitAllowed
	}
	if note := r.recordingNote(payload); note != "" {
		encoder := json.NewEncoder(stdout)
		encoder.SetEscapeHTML(false)
		if err := encoder.Encode(map[string]string{"systemMessage": note}); err != nil {
			_, _ = fmt.Fprintf(stderr, "claude-pr-review-guard: recording the pr-reviewer verdict failed (%v)\n", err)
		}
	}
	return exitAllowed
}

func (r *runner) home() string {
	if home := r.getenv("HOME"); home != "" {
		return home
	}
	home, _ := os.UserHomeDir()
	return home
}

// heredocMasked is the command with the literal text of its here-documents blanked, so what a
// here-document merely says does not count as the command mentioning a push.
func heredocMasked(command string, file *syntax.File) string {
	masked := []byte(command)
	syntax.Walk(file, func(n syntax.Node) bool {
		redirect, ok := n.(*syntax.Redirect)
		if !ok || redirect.Hdoc == nil {
			return true
		}
		for _, part := range redirect.Hdoc.Parts {
			if lit, isLit := part.(*syntax.Lit); isLit {
				start, end := int(lit.Pos().Offset()), int(lit.End().Offset())
				if start >= 0 && end <= len(masked) && start <= end {
					for i := start; i < end; i++ {
						masked[i] = ' '
					}
				}
			}
		}
		return true
	})
	return string(masked)
}

// analyze reads the command and returns every pull-request call and push bypass it makes with the
// directory each runs in; the reason is set instead when the command cannot be resolved.
func (r *runner) analyze(command, sessionCwd string) (entries []entry, reason string) {
	a := &analysis{keys: map[string]bool{}, funcs: map[string]funcDef{}, home: r.home(),
		ghRepoMentioned: strings.Contains(command, "GH_REPO")}
	defer func() {
		if recovered := recover(); recovered != nil {
			give, ok := recovered.(unreadable)
			if !ok {
				panic(recovered)
			}
			entries, reason = nil, give.reason
		}
	}()
	file := a.parse(command)
	a.pushMentioned = pushHint(quoteChars.Replace(heredocMasked(command, file)))
	st := state{cwd: sessionCwd, cwdKnown: true}
	(&walker{a: a, src: command}).stmtList(file.Stmts, &st)
	return a.entries, ""
}

// judge checks every pull-request call and push bypass the command makes; it returns the refusal,
// or "" to let the call through.
func (r *runner) judge(command, sessionCwd string) string {
	entries, reason := r.analyze(command, sessionCwd)
	if reason != "" {
		return fmt.Sprintf("this command mentions gh pr create/ready, a git push around the hooks or core.hooksPath but "+
			"cannot be read reliably (%s); split it into plain commands.", reason)
	}
	for _, e := range entries {
		if refusal := r.check(e.hit, e.cwd, e.cwdKnown); refusal != "" {
			return refusal
		}
	}
	return ""
}
