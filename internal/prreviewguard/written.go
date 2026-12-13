package prreviewguard

import (
	"fmt"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// writesSpelledText is true when a file the command writes, or a script it pipes to a shell, has a text
// that spells what the guard looks for once the printed pieces are put together (a printf conversion,
// two appends). A fault of this read never flags; a deadline does, so the full read refuses at it.
func (r *runner) writesSpelledText(command, sessionCwd string) (spelledOut bool) {
	if !strings.ContainsAny(command, ">|") && !strings.Contains(command, "tee") && !strings.Contains(command, "apply") {
		return false
	}
	a := r.newAnalysis(command)
	a.collectOnly = true
	defer func() {
		if recovered := recover(); recovered != nil {
			stuck, ok := recovered.(unreadable)
			if !ok {
				spelledOut = false
				return
			}
			if strings.Contains(stuck.reason, errDeadline.Error()) {
				spelledOut = true
				return
			}
		}
		spelledOut = a.writtenTextSpells(command, r)
	}()
	file, err := parseShell(command, a.deadline)
	if err != nil {
		return false
	}
	a.file = file
	a.shadowed = shadows(file, command, false)
	a.shadowedNames = shadows(file, command, true)
	a.shadowNames = shadowNames(file, command)
	root := &walker{a: a, src: command, root: true}
	a.constVars = root.constants(file)
	st := state{cwd: sessionCwd, cwdKnown: true}
	root.stmtList(file.Stmts, &st)
	return false
}

// shadowsPrinting is false in the collect-only read, which only looks for text the first look would flag.
func (k *walker) shadowsPrinting() bool {
	return k.a.shadowed && !k.a.collectOnly
}

// notePipedText keeps the text a pipe hands a shell before the read gives up on it.
func (k *walker) notePipedText(s *syntax.Stmt) {
	if !k.a.collectOnly {
		return
	}
	if text, known := k.stdinText(s); known {
		k.a.noteWrite(fileWrite{path: fmt.Sprintf("<pipe %d>", k.a.seq), text: text, known: true, by: k.a.seq})
	}
}

// collectStmt loses only the statement the read cannot follow; a deadline is not swallowed.
func (k *walker) collectStmt(s *syntax.Stmt, st *state) {
	defer func() {
		if recovered := recover(); recovered != nil {
			if stuck, ok := recovered.(unreadable); ok && strings.Contains(stuck.reason, errDeadline.Error()) {
				panic(recovered)
			}
		}
	}()
	k.stmt(s, st)
}

// writtenTextSpells is true when a text written to a file, or joined from appends to one, is flagged by the
// first look; a text the command holds verbatim was read with it. It records what the text spells in r.
func (a *analysis) writtenTextSpells(command string, r *runner) bool {
	joined := map[string]string{}
	tested := map[string]bool{}
	flagged := func(text string) bool {
		if tested[text] {
			return false
		}
		tested[text] = true
		if strings.Contains(command, strings.TrimSuffix(text, "\n")) {
			return false
		}
		if !mentions(text) {
			return false
		}
		r.spelled = spellsIn(text)
		return true
	}
	for _, w := range a.writes {
		if !w.known || hasDyn(w.text) {
			continue
		}
		key := w.cwd + "|" + w.path
		before, appended := joined[key]
		joined[key] += w.text
		if flagged(w.text) || appended && before != "" && flagged(joined[key]) {
			return true
		}
	}
	return false
}
