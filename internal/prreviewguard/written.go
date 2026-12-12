package prreviewguard

import "strings"

// writesSpelledText is true for a command the first look does not flag but that writes a file with a text
// that spells what the guard looks for once the pieces the command prints are put together (a printf
// conversion, a text written in two appends). The command is read as far as it goes for that; a command
// that cannot be read this way is not flagged, as before, and a fault of the read never refuses it, but a
// deadline that passes during it is flagged, so the full read that follows refuses at the deadline.
func (r *runner) writesSpelledText(command, sessionCwd string) (spelledOut bool) {
	if !(strings.Contains(command, ">") || strings.Contains(command, "tee")) {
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
		spelledOut = a.writtenTextSpells(command)
	}()
	file, err := parseShell(command, a.deadline)
	if err != nil {
		return false
	}
	a.file = file
	a.shadowed = shadows(file, command)
	root := &walker{a: a, src: command, root: true}
	a.constVars = root.constants(file)
	st := state{cwd: sessionCwd, cwdKnown: true}
	root.stmtList(file.Stmts, &st)
	return false
}

// writtenTextSpells is true when the text written to a file, or to the same file by several writes, is one
// the first look flags. A text that the command holds verbatim was read with it, and each other text is read once.
func (a *analysis) writtenTextSpells(command string) bool {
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
		return mentions(text)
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
