package prreviewguard

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nicodarge/go-tools/internal/reviewverdict"
)

const (
	transcriptTail       = 2 * 1024 * 1024
	transcriptCandidates = 12
	recordTimeout        = 30 * time.Second
)

func asString(v any) (string, bool) {
	s, ok := v.(string)
	return s, ok
}

func readTail(path string) ([]byte, int64, bool) {
	f, err := os.Open(filepath.Clean(path))
	if err != nil {
		return nil, 0, false
	}
	defer func() { _ = f.Close() }()
	size, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, 0, false
	}
	if _, err = f.Seek(max(0, size-transcriptTail), io.SeekStart); err != nil {
		return nil, 0, false
	}
	data, err := io.ReadAll(io.LimitReader(f, transcriptTail))
	if err != nil {
		return nil, 0, false
	}
	return data, size, true
}

// transcriptMessages are the newest assistant texts and hand-back tool inputs of a JSONL
// transcript, newest first, read from at most the last two MiB.
func transcriptMessages(path any) []string {
	name, ok := asString(path)
	if !ok || !filepath.IsAbs(name) {
		return nil
	}
	data, size, ok := readTail(name)
	if !ok {
		return nil
	}
	lines := strings.Split(lossyUTF8(data), "\n")
	if size > transcriptTail {
		lines = lines[1:]
	}
	var found []string
	for i := len(lines) - 1; i >= 0; i-- {
		var entry map[string]any
		if json.Unmarshal([]byte(lines[i]), &entry) != nil {
			continue
		}
		message, ok := entry["message"].(map[string]any)
		if !ok || message["role"] != "assistant" {
			continue
		}
		switch content := message["content"].(type) {
		case string:
			found = append(found, content)
		case []any:
			var texts []string
			for _, item := range content {
				block, isMap := item.(map[string]any)
				if !isMap {
					continue
				}
				kind, _ := block["type"].(string)
				name, _ := block["name"].(string)
				switch {
				case kind == "text":
					if text, isText := block["text"].(string); isText {
						texts = append(texts, text)
					}
				case kind == "tool_use" && strings.Contains(strings.ToLower(name), "handback"):
					if given, isMap := block["input"].(map[string]any); isMap {
						if text, isText := given["message"].(string); isText {
							found = append(found, text)
						}
					}
				}
			}
			if len(texts) > 0 {
				found = append(found, strings.Join(texts, "\n"))
			}
		}
		if len(found) >= transcriptCandidates {
			break
		}
	}
	return found
}

func (r *runner) defaultBase(clone string) string {
	if code, ref := r.git(clone, "symbolic-ref", "--short", "-q", "refs/remotes/origin/HEAD"); code == 0 && ref != "" {
		return ref
	}
	for _, candidate := range []string{"origin/production", "origin/main", "origin/master"} {
		if r.rev(clone, candidate) != "" {
			return candidate
		}
	}
	return ""
}

func (r *runner) mergeBase(clone, sha string) (ref, base string) {
	ref = r.defaultBase(clone)
	if ref == "" {
		return "", ""
	}
	if code, out := r.git(clone, "merge-base", ref, sha); code == 0 && reviewverdict.FullSHA.MatchString(out) {
		return ref, out
	}
	return ref, ""
}

// recordingNote records the verdict of a finished pr-reviewer run; the message to show, or "".
func (r *runner) recordingNote(payload map[string]any) string {
	var candidates []string
	if last, ok := asString(payload["last_assistant_message"]); ok && strings.TrimSpace(last) != "" {
		candidates = append(candidates, last)
	}
	chosen, found := "", false
	pick := func() {
		for _, text := range candidates {
			if hasClause(text) {
				chosen, found = text, true
				return
			}
		}
	}
	pick()
	if !found {
		candidates = append(candidates, transcriptMessages(payload["agent_transcript_path"])...)
		pick()
	}
	if !found {
		if len(candidates) == 0 {
			return ""
		}
		chosen = candidates[0]
	}
	got, why := reviewOutcome(chosen)
	if why != "" {
		return "pr-reviewer verdict not recorded: " + why + ". Record it yourself with pr-review-record."
	}

	const hand = "Record it yourself with pr-review-record."
	notRecorded := func(format string, args ...any) string {
		return "pr-reviewer verdict not recorded: " + fmt.Sprintf(format, args...)
	}
	clone := got.path
	if clone == "" {
		clone, _ = asString(payload["cwd"])
	}
	switch {
	case clone == "":
		return notRecorded("no clone to record in (no path in the clause, no cwd). %s", hand)
	case !filepath.IsAbs(clone):
		return notRecorded("the clone path %q in the clause is not absolute. %s", clone, hand)
	case !isDir(clone):
		return notRecorded("%s is not a directory. %s", clone, hand)
	}
	if code, inside := r.git(clone, "rev-parse", "--is-inside-work-tree"); code != 0 || inside != "true" {
		return notRecorded("%s is not a git work tree. %s", clone, hand)
	}
	if session, ok := asString(payload["cwd"]); ok && isDir(session) {
		code, sessionTop := r.git(session, "rev-parse", "--show-toplevel")
		_, cloneTop := r.git(clone, "rev-parse", "--show-toplevel")
		if code == 0 && realPath(sessionTop) != realPath(cloneTop) {
			return notRecorded("the reviewer ran in the work tree %s but its report names %s. %s", sessionTop, clone, hand)
		}
	}
	code, branch := r.git(clone, "symbolic-ref", "--short", "-q", "HEAD")
	if code != 0 || branch == "" {
		return notRecorded("%s is on a detached HEAD. %s", clone, hand)
	}
	code, full := r.git(clone, "rev-parse", "--verify", "-q", got.sha+"^{commit}")
	if code != 0 || !reviewverdict.FullSHA.MatchString(full) {
		return notRecorded("%s is not a commit of %s. %s", got.sha, clone, hand)
	}
	tip := r.rev(clone, "HEAD")
	if full != tip {
		shownTip := "?"
		if tip != "" {
			shownTip = reviewverdict.Short(tip)
		}
		return notRecorded("%s is not the tip of %s checked out in %s (%s). %s", reviewverdict.Short(full), branch, clone, shownTip, hand)
	}
	ref, expected := r.mergeBase(clone, full)
	agrees := expected != "" && strings.HasPrefix(expected, got.base)
	if got.base == "-" {
		agrees = expected == ""
	}
	if !agrees {
		shown := "not computable"
		if expected != "" {
			shown = reviewverdict.Short(expected)
		}
		if ref == "" {
			ref = "origin/<default branch>"
		}
		return notRecorded("the report names merge base %s but git merge-base %s %s in %s is %s, so it may have diffed against another base. %s",
			got.base, ref, reviewverdict.Short(full), clone, shown, hand)
	}
	recorder := r.lookPath("pr-review-record")
	if recorder == "" {
		return "pr-reviewer verdict not recorded: pr-review-record is not installed."
	}
	res, err := r.exec(clone, recordTimeout, recorder, got.verdict, full)
	if err != nil {
		return notRecorded("pr-review-record failed (%v).", err)
	}
	if res.code != 0 {
		detail := strings.TrimSpace(res.stderr)
		if detail == "" {
			detail = fmt.Sprint(res.code)
		}
		return notRecorded("pr-review-record failed (%s).", detail)
	}
	return fmt.Sprintf("pr-reviewer verdict recorded: %s for %s on %s (%s)", got.verdict, reviewverdict.Short(full), branch, strings.TrimSpace(res.stdout))
}

func realPath(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return filepath.Clean(path)
}
