// Package prreviewguard is the Claude Code hook that stands between a session and `gh pr create` /
// `gh pr ready`, and between a session and a `git push` that goes around the pre-push review gate.
//
// It is one program behind two hooks. As a PreToolUse hook on Bash it parses the command as shell
// (mvdan.cc/sh) and refuses, in a clone of a nicodarge repository, a pull request that is opened or
// readied without a clean recorded verdict for the pushed tip, and a push that skips the hooks. As a
// SubagentStop hook on pr-reviewer it records the verdict the reviewer's report states.
package prreviewguard

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"mvdan.cc/sh/v3/syntax"
)

const (
	exitAllowed = 0
	exitRefused = 2
)

// hookDeadline bounds one run: a hook Claude Code kills on its own timeout exits with a code that
// lets the call through, so the guard gives up and refuses first.
var hookDeadline = 20 * time.Second

// guardedTool is true for the tools whose input carries a shell command in tool_input.command.
func guardedTool(name any) bool { return name == "Bash" || name == "Monitor" }

// namesSubagentStop is true when the top-level keys of a payload that is truncated, malformed or over the cap, read
// as far as they go, say it is a SubagentStop event and carry no tool_name. A key of a nested object never counts.
func namesSubagentStop(data []byte) bool {
	decoder := json.NewDecoder(bytes.NewReader(data))
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return false
	}
	var stop, tool bool
	for decoder.More() {
		token, err := decoder.Token()
		key, isKey := token.(string)
		if err != nil || !isKey {
			break
		}
		if key == "tool_name" {
			tool = true
		}
		if key == "hook_event_name" {
			var event any
			if decoder.Decode(&event) != nil {
				break
			}
			stop = event == "SubagentStop"
			continue
		}
		var skipped json.RawMessage
		if decoder.Decode(&skipped) != nil {
			break
		}
	}
	return stop && !tool
}

// describe is what a panic value says: a guard failure carries the error it stopped on.
func describe(recovered any) any {
	if stopped, ok := recovered.(failure); ok {
		return stopped.err
	}
	return recovered
}

func refuse(stderr io.Writer, message string) int {
	_, _ = fmt.Fprintln(stderr, "Refused: "+message)
	return exitRefused
}

// Run reads one hook payload from stdin and returns the hook's exit code: 0 lets the call through
// and 2 refuses it (exit 1 would let a call through). The hook acts only when CLAUDE_CODE_ENTRYPOINT
// is cli, because managed settings reach unattended runs that follow no verdict flow. cwd is the
// directory a payload without one is judged in.
//
// The whole run is held to hookDeadline: the work is done on a goroutine and Run answers when the
// deadline passes whatever that goroutine is still doing, so no phase needs a check of its own for the
// bound to hold. The goroutine writes to buffers that are copied out once, when it has finished; one
// that is still running at the deadline is abandoned and the process ends with Run's answer.
func Run(stdin io.Reader, stdout, stderr io.Writer, env []string, cwd string) int {
	r := &runner{env: env, deadline: time.Now().Add(hookDeadline)}
	if r.getenv("CLAUDE_CODE_ENTRYPOINT") != "cli" {
		return exitAllowed
	}
	type outcome struct {
		code           int
		stdout, stderr bytes.Buffer
	}
	var recording atomic.Bool
	done := make(chan *outcome, 1)
	go func() {
		out := &outcome{}
		out.code = r.run(stdin, &out.stdout, &out.stderr, cwd, &recording)
		done <- out
	}()
	timer := time.NewTimer(time.Until(r.deadline))
	defer timer.Stop()
	select {
	case out := <-done:
		_, _ = out.stdout.WriteTo(stdout)
		_, _ = out.stderr.WriteTo(stderr)
		return out.code
	case <-timer.C:
		if recording.Load() {
			_, _ = fmt.Fprintf(stderr, "claude-pr-review-guard: recording the pr-reviewer verdict failed (%s)\n", errDeadline)
			return exitAllowed
		}
		return refuse(stderr, fmt.Sprintf("the command could not be read before the hook's deadline of %s; split it into smaller commands.", hookDeadline))
	}
}

// run is one hook run, on the goroutine Run starts. recording is set once the payload is a SubagentStop,
// which a deadline lets through instead of refusing.
func (r *runner) run(stdin io.Reader, stdout, stderr io.Writer, cwd string, recording *atomic.Bool) (code int) {
	defer func() {
		if recovered := recover(); recovered != nil {
			code = refuse(stderr, fmt.Sprintf("claude-pr-review-guard failed (%v); the call is refused rather than let through.", describe(recovered)))
		}
	}()
	data, err := io.ReadAll(io.LimitReader(stdin, maxPayloadBytes+1))
	if err != nil {
		return refuse(stderr, fmt.Sprintf("claude-pr-review-guard failed (%v); the call is refused rather than let through.", err))
	}
	raw := lossyUTF8(data)
	if len(data) > maxPayloadBytes {
		if namesSubagentStop(data) {
			recording.Store(true)
			return exitAllowed
		}
		return refuse(stderr, fmt.Sprintf("the hook payload exceeds the %d bytes the guard reads; split the command into smaller commands.", maxPayloadBytes))
	}
	var payload any
	if err = json.Unmarshal([]byte(raw), &payload); err != nil {
		if namesSubagentStop(data) {
			recording.Store(true)
			return exitAllowed
		}
		return refuse(stderr, fmt.Sprintf("claude-pr-review-guard failed (%v); the call is refused rather than let through.", err))
	}
	object, isObject := payload.(map[string]any)
	if isObject && object["hook_event_name"] == "SubagentStop" {
		recording.Store(true)
		return r.recordReview(object, stdout, stderr)
	}
	if !isObject {
		return refuse(stderr, "hook payload is not a JSON object.")
	}
	if !guardedTool(object["tool_name"]) {
		return exitAllowed
	}
	input, _ := object["tool_input"].(map[string]any)
	command, isString := input["command"].(string)
	if !isString {
		return refuse(stderr, "the call carries no command.")
	}
	if len(command) > maxCommandBytes {
		return refuse(stderr, fmt.Sprintf("the command is %d bytes, which exceeds the %d bytes the guard reads; split it into smaller commands or write its text to a file.", len(command), maxCommandBytes))
	}
	sessionCwd, _ := object["cwd"].(string)
	if sessionCwd == "" || !isDir(sessionCwd) {
		sessionCwd = cwd
	}
	if flagged := r.writesSpelledText(command, sessionCwd); !flagged && !mentions(command) {
		return exitAllowed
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

// heredocMasked is the command with the literal text of the here-documents that are data blanked, so
// what such a here-document merely says does not count as the command mentioning a push.
func (k *walker) heredocMasked(command string, file *syntax.File) string {
	masked := []byte(command)
	syntax.Walk(file, func(n syntax.Node) bool {
		stmt, ok := n.(*syntax.Stmt)
		if !ok || len(stmt.Redirs) == 0 || !k.readsAsData(stmt, nil) {
			return true
		}
		for _, redirect := range stmt.Redirs {
			if redirect.Hdoc == nil {
				continue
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
		}
		return true
	})
	return string(masked)
}

var (
	messageOption   = regexp.MustCompile(`^(?:-[a-zA-Z]*m|--message|--title|-t|--body|-b)$`)
	messageAssigned = regexp.MustCompile(`^--(?:message|title|body)=`)
	messageCommands = setOf("commit", "tag", "notes", "stash", "pr", "issue")
)

// messageMasked is the text with the quoted message of a git or gh call blanked: it says what a commit or a
// pull request is about and runs nothing. Only a literal quoted message is blanked, and only in the argv of
// the call, so a writer that carries the same words elsewhere stays read.
func messageMasked(text string, file *syntax.File) string {
	masked := []byte(text)
	blank := func(word *syntax.Word, skip int) {
		for _, part := range word.Parts {
			switch part := part.(type) {
			case *syntax.Lit, *syntax.SglQuoted:
			case *syntax.DblQuoted:
				for _, inner := range part.Parts {
					if _, isLit := inner.(*syntax.Lit); !isLit {
						return
					}
				}
			default:
				return
			}
		}
		for i, end := int(word.Pos().Offset())+skip, int(word.End().Offset()); i >= 0 && i < end && i < len(masked); i++ {
			masked[i] = ' '
		}
	}
	syntax.Walk(file, func(n syntax.Node) bool {
		call, ok := n.(*syntax.CallExpr)
		if !ok || len(call.Args) < 3 {
			return true
		}
		if tool := call.Args[0].Lit(); tool != "git" && tool != "gh" && tool != "hub" {
			return true
		}
		known := false
		for _, arg := range call.Args[1:min(len(call.Args), 5)] {
			known = known || messageCommands[arg.Lit()]
		}
		if !known {
			return true
		}
		for index, arg := range call.Args[1:] {
			literal := arg.Lit()
			switch {
			case messageAssigned.MatchString(literal):
				blank(arg, strings.Index(literal, "=")+1)
			case messageOption.MatchString(literal) && index+2 < len(call.Args):
				blank(call.Args[index+2], 0)
			}
		}
		return true
	})
	return string(masked)
}

func (r *runner) newAnalysis(command string) *analysis {
	return &analysis{keys: map[string]bool{}, funcs: map[string]funcDef{}, aliases: map[string]string{}, aliasAt: map[string]int{},
		expanding: map[string]bool{}, known: map[string]string{}, home: r.home(), deadline: r.deadline,
		closedStreams:   closedStreams(command),
		ghRepoMentioned: strings.Contains(command, "GH_REPO"),
		cdpath:          r.getenv("CDPATH") != "" || strings.Contains(command, "CDPATH"),
		physical:        strings.Contains(command, "SHELLOPTS")}
}

// analyze reads the command and returns every pull-request call and push bypass it makes with the
// directory each runs in; the reason is set instead when the command cannot be resolved.
func (r *runner) analyze(command, sessionCwd string) (entries []entry, reason string, heredoc bool) {
	a := r.newAnalysis(command)
	defer func() {
		if recovered := recover(); recovered != nil {
			give, ok := recovered.(unreadable)
			if !ok {
				panic(recovered)
			}
			entries, reason, heredoc = nil, give.reason, give.heredoc
		}
	}()
	noMarkers(command)
	a.command = command
	file := a.parse(command, false)
	a.file = file
	a.shadowed = shadows(file, command, false)
	a.shadowedNames = shadows(file, command, true)
	a.shadowNames = shadowNames(file, command)
	root := &walker{a: a, src: command, root: true}
	a.constVars = root.constants(file)
	masked := hintText(root.heredocMasked(command, file))
	a.evaluator = evaluators.MatchString(command)
	a.prompted = promptTransform.MatchString(command)
	a.nullglob = wordNullglob.MatchString(masked)
	extGlob := extGlobSpelling.MatchString(command)
	a.pushMentioned = pushHint(masked) || globSpelledAmong(masked, pushWords, true) || extGlob
	a.prCreateMentioned = mentionsOpening(masked) || globSpelledAmong(masked, openingWords, true) ||
		(wordPullReq.MatchString(masked) && globSpelledNarrow(masked)) || extGlob
	a.openingMentioned = a.prCreateMentioned
	flatText := hintText(command)
	a.callMentioned = wordPush.MatchString(flatText) || wordSendPack.MatchString(flatText) || mentionsOpening(flatText)
	a.ourMentioned = a.ghRepoMentioned || strings.Contains(strings.ToLower(flatText), "nicodarge")
	a.trapText = trapWord.MatchString(flatText)
	a.homeWriteText = writesHome(flatText)
	a.integerMentioned = integerDecl.MatchString(flatText)
	a.aliasUnread = wordAliasTab.MatchString(masked)
	a.wholeMention = pushHint(flatText) || mentionsOpening(flatText)
	a.readonlyMention = readonlyWords.MatchString(flatText)
	if (a.pushMentioned || a.prCreateMentioned) && bareCarriageReturn(file, command) {
		giveUp("a carriage return outside quotes, a here-document and a comment, which the parser reads as a blank and bash reads as part of the word (`cd dir\\r` does not change directory); use a line feed")
	}
	scriptText := messageMasked(root.heredocMasked(command, file), file)
	for _, text := range append([]string{scriptText}, printedVariants(scriptText)...) {
		flat := hintText(text)
		a.scriptsOpens = a.scriptsOpens || mentionsOpening(flat)
		a.scriptsBypass = a.scriptsBypass || spellsBypass(flat)
	}
	a.scriptsOpens = a.scriptsOpens || r.spelled.opens
	a.scriptsBypass = a.scriptsBypass || r.spelled.bypass
	a.bypassMentioned = bypassHint.MatchString(masked)
	a.expandsMentioned = promptExpansion.MatchString(masked)
	a.counters = unassignedCounters(flatText, a.opensCounters(file, command))
	st := state{cwd: sessionCwd, cwdKnown: true}
	a.arithmeticText = arithmeticContext.MatchString(flatText) || a.integerMentioned
	a.homeBare = homeWord.MatchString(flatText) || homeWord.MatchString(command)
	if a.callMentioned && a.homeWriteText && a.arithmeticText {
		a.textRule = textReason
	}
	for index, s := range file.Stmts {
		if index > 0 && endsLine(command, file.Stmts[index-1], s) {
			a.unit++
			a.endLine(&st)
		}
		a.topStmt = s
		root.stmt(s, &st)
	}
	a.endLine(&st)
	root.rerunAllTraps(&st)
	root.trapped()
	root.settleAll()
	root.checkScripts()
	return a.entries, "", false
}

// judge checks every pull-request call and push bypass the command makes; it returns the refusal,
// or "" to let the call through.
func (r *runner) judge(command, sessionCwd string) string {
	entries, reason, heredoc := r.analyze(command, sessionCwd)
	if heredoc {
		return reason
	}
	if reason != "" {
		return fmt.Sprintf("this command mentions gh pr create/ready, a git push around the hooks or core.hooksPath but "+
			"cannot be read reliably (%s); split it into plain commands.", reason)
	}
	for _, e := range entries {
		if refusal := r.check(e.hit, e.cwd, e.cwdKnown); refusal != "" {
			if e.trap {
				refusal += " The call is in the action of a trap, read again where the shell may run it: before a later git or gh, " +
					"or where the command ends."
			}
			if e.origin != "" {
				refusal += " This is judged because " + e.origin + "."
			}
			return refusal
		}
	}
	return ""
}

// bareCarriageReturn is true for a carriage return outside every quoted text, here-document and comment.
func bareCarriageReturn(file *syntax.File, command string) bool {
	if !strings.Contains(command, "\r") {
		return false
	}
	var spans [][2]int
	syntax.Walk(file, func(n syntax.Node) bool {
		switch x := n.(type) {
		case *syntax.SglQuoted, *syntax.DblQuoted, *syntax.Comment:
			spans = append(spans, [2]int{int(x.Pos().Offset()), int(x.End().Offset())})
		case *syntax.Redirect:
			if x.Hdoc != nil {
				spans = append(spans, [2]int{int(x.Hdoc.Pos().Offset()), int(x.Hdoc.End().Offset())})
			}
		}
		return true
	})
	for index := 0; index < len(command); index++ {
		if command[index] != '\r' {
			continue
		}
		covered := false
		for _, span := range spans {
			if index >= span[0] && index < span[1] {
				covered = true
				break
			}
		}
		if !covered {
			return true
		}
	}
	return false
}
