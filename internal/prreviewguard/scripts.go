package prreviewguard

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// A file the command writes and then runs is a script the guard reads. Every write the command makes
// (a redirection, tee, cp, mv, install, ln, dd, curl -o, wget -O, sed -i) is noted with the text it
// puts there when that text is known (echo, printf, a here-document or here-string, an empty file), and
// every run of a file (a shell given a path, source, a path or a name that PATH may reach as a command,
// a wrapper's arguments, a shell's standard input redirected from a path, `eval "$(cat path)"`) is noted
// with the state it runs in. A run is matched with every write whose path it could be: the same
// literal path once both are resolved against the directory they run in, or any path when either is
// built at run time or is a glob. The text of a matching write is read as the script it may be, in the
// state of the run, and what it holds is judged as if the command held it. A matching write whose text
// is not known is refused when the command spells a pull request to open or a way around the hooks: the
// script that was written cannot be judged, and the command says what it is for.

const (
	maxWrites = 128
	maxRuns   = 256
)

// anyPath is the path of a write or run that may be any file.
const anyPath = string(rune(dynBase))

var (
	echoFlags     = regexp.MustCompile(`^-[neE]+$`)
	dynPathTokens = regexp.MustCompile("[\\s\"'$()<>;&|`]+")
	inPlaceFlag   = regexp.MustCompile(`^-[A-Za-z]*i`)
	cluster       = regexp.MustCompile(`^-[A-Za-z]+$`)
)

// writerNames are the commands whose operands may be written files.
var writerNames = setOf("tee", "cp", "mv", "install", "ln", "dd", "curl", "wget", "sed", "perl")

type fileWrite struct {
	path     string
	cwd      string
	cwdKnown bool
	text     string
	known    bool
}

type scriptRun struct {
	path    string
	opaque  bool
	st      state
	env     envFx
	inPlace bool
	seen    int
	texts   []string
}

func (a *analysis) noteWrite(w fileWrite) {
	key := fmt.Sprintf("%q|%q|%v|%q|%v", w.path, w.cwd, w.cwdKnown, w.text, w.known)
	if a.writeKeys[key] {
		return
	}
	if a.writeKeys == nil {
		a.writeKeys = map[string]bool{}
	}
	a.writeKeys[key] = true
	if len(a.writes) >= maxWrites {
		a.writesOverflow = true
		return
	}
	a.writes = append(a.writes, w)
}

// noteRun notes a run of path in the state st; the run is settled against the writes noted so far, and
// against the later ones when the command has been read.
func (k *walker) noteRun(path string, st *state, env *envFx, inPlace bool) {
	k.noteFileRun(path, st, env, inPlace, false)
}

func (k *walker) noteFileRun(path string, st *state, env *envFx, inPlace, opaque bool) {
	if path == "" || path == "-" || stdinLike(path) {
		return
	}
	run := &scriptRun{path: k.expandUser(path), opaque: opaque, st: *st, inPlace: inPlace}
	run.st.piped = false
	if env != nil {
		run.env = *env
	}
	key := fmt.Sprintf("%q|%+v|%+v|%v|%v", run.path, run.st, run.env, inPlace, opaque)
	if k.a.runKeys[key] {
		return
	}
	if k.a.runKeys == nil {
		k.a.runKeys = map[string]bool{}
	}
	k.a.runKeys[key] = true
	if len(k.a.runs) >= maxRuns {
		k.a.runsOverflow = true
		return
	}
	k.a.runs = append(k.a.runs, run)
	k.settle(run, st)
}

// programRunners are the commands that run a file they are given as a program of their own language,
// which the guard does not read as shell.
var programRunners = setOf("make", "gmake", "ninja", "perl", "ruby", "node", "nodejs", "php", "lua", "awk", "gawk", "mawk", "nawk",
	"deno", "bun", "tclsh", "expect", "pypy", "pypy3")

// noteProgramRuns notes the files an interpreter, awk or make is given: any word that is not an option
// is one, and make's own file names when it is not given one.
func (k *walker) noteProgramRuns(words []string, st *state, env *envFx) {
	name := baseName(words[0])
	if !programRunners[name] && !pythonName.MatchString(name) {
		return
	}
	for _, word := range words[1:] {
		if !strings.HasPrefix(word, "-") && !hasDyn(word) {
			k.noteFileRun(word, st, env, false, true)
		}
	}
	if name == "make" || name == "gmake" {
		for _, file := range []string{"Makefile", "makefile", "GNUmakefile"} {
			k.noteFileRun(file, st, env, false, true)
		}
	}
}

// pathOperandWrappers are the wrappers that take a path of their own before the command they run.
var pathOperandWrappers = setOf("flock", "chroot")

// noteStartFiles notes the files a shell reads at start that its options name.
func (k *walker) noteStartFiles(words []string, env *envFx, st *state) {
	for index, word := range words[:len(words)-1] {
		if word == "--rcfile" || word == "--init-file" {
			k.noteRun(words[index+1], st, env, false)
		}
	}
}

// noteStartupFile notes the file a shell started later reads when BASH_ENV or ENV names it.
func (k *walker) noteStartupFile(name, value string, st *state, env *envFx) {
	if name == "BASH_ENV" || name == "ENV" {
		k.noteRun(value, st, env, false)
	}
}

// chdirOption is true for a word that makes a wrapper change the working directory of what it runs.
func chdirOption(word string) bool {
	return word == "--chdir" || strings.HasPrefix(word, "--chdir=") || envChdirFlag.MatchString(word) || sudoChdirFlag.MatchString(word)
}

// noteWrapped notes the run a wrapper starts: the first word after its options that can be a command,
// and what that command runs (a shell's script, a sourced file, a program's file). A word that is
// neither is the value of an option and is passed over; one that is a command that only reads or writes
// stops the search, since the words after it are its operands.
func (k *walker) noteWrapped(words []string, env *envFx, st *state, s *syntax.Stmt) {
	from := st
	for index := 1; index < len(words); index++ {
		word := words[index]
		name := baseName(word)
		switch {
		case chdirOption(word):
			moved := *st
			moved.cwd, moved.cwdKnown = "", false
			from = &moved
		case strings.HasPrefix(word, "-") || assignment.MatchString(word) || durationWord.MatchString(word) || wrappers[name] || hasDyn(word):
		case shells[name]:
			k.noteShellRun(words[index:], env, from, s)
			return
		case name == "source" || word == ".":
			if operands := withoutDashes(words[index+1:]); len(operands) > 0 {
				k.noteRun(operands[0], from, env, true)
			}
			return
		case programRunners[name] || pythonName.MatchString(name):
			k.noteProgramRuns(words[index:], from, env)
			return
		case strings.Contains(word, "/"):
			k.noteRun(word, from, env, false)
			if !pathOperandWrappers[baseName(words[0])] {
				return
			}
		case printers[name] || readers[name] || writerNames[name] || name == "git" || name == "gh" || name == "hub":
			return
		}
	}
}

// noteDynRuns notes the words of a command text built at run time (`$(cat path)`) as runs: any of them
// may be the file whose text the shell evaluates.
func (k *walker) noteDynRuns(raw string, st *state, env *envFx, inPlace bool) {
	for _, token := range dynPathTokens.Split(raw, -1) {
		if token != "" && !strings.HasPrefix(token, "-") && !hasDyn(token) {
			k.noteRun(token, st, env, inPlace)
		}
	}
}

func resolveFile(path, cwd string, known bool) (string, bool) {
	switch {
	case filepath.IsAbs(path):
		return filepath.Clean(path), true
	case known:
		return joinPath(cwd, path), true
	}
	return "", false
}

// couldBeSame is true when a run of one path may run what a write put in another.
func couldBeSame(w *fileWrite, r *scriptRun) bool {
	for _, path := range []string{w.path, r.path} {
		if hasDyn(path) || strings.ContainsAny(path, "*?[") || strings.Contains(path, "{}") {
			return true
		}
	}
	written, writtenKnown := resolveFile(w.path, w.cwd, w.cwdKnown)
	run, runKnown := resolveFile(r.path, r.st.cwd, r.st.cwdKnown)
	if writtenKnown && runKnown {
		return written == run
	}
	return baseName(filepath.Clean(w.path)) == baseName(filepath.Clean(r.path))
}

// settle reads what the writes noted since the last time say a run may hold. st is the state the run
// changes when it is a source, and nil when the run is settled after the command has been read.
func (k *walker) settle(run *scriptRun, st *state) {
	var fresh []fileWrite
	for ; run.seen < len(k.a.writes); run.seen++ {
		if w := k.a.writes[run.seen]; couldBeSame(&w, run) {
			fresh = append(fresh, w)
		}
	}
	added := 0
	for _, w := range fresh {
		if !w.known || hasDyn(w.text) {
			if k.a.scriptsMentioned {
				giveUp("a file this command writes with a text the hook cannot read is run as a script (%s), and the command mentions "+
					"opening a pull request or a way around the hooks; write the text out with echo, printf or a here-document, "+
					"or run the calls without a script file", run.path)
			}
			if !w.known {
				continue
			}
		}
		if run.opaque {
			if raw := k.a.value(w.text); mentions(raw) || spellsBypass(hintText(raw)) || mentionsProgram(raw) {
				giveUp("a file this command writes and runs with a program of another language than shell (%s) spells a pull request "+
					"or a way around the hooks; run the calls without a script file", run.path)
			}
			continue
		}
		run.texts = append(run.texts, w.text)
		added++
	}
	if added == 0 {
		return
	}
	if len(run.texts) == 1 {
		k.runContent(run.texts[0], run, st)
		return
	}
	for _, text := range run.texts[len(run.texts)-added:] {
		k.runContent(text, run, nil)
	}
	k.runContent(strings.Join(run.texts, ""), run, nil)
}

// settleAll reads the writes noted after a run for the runs noted before them, until nothing is left.
func (k *walker) settleAll() {
	a := k.a
	for round := 0; round < 4; round++ {
		if a.writesOverflow {
			a.writes = append(a.writes, fileWrite{path: anyPath})
			a.writesOverflow = false
		}
		if a.runsOverflow {
			a.runs = append(a.runs, &scriptRun{path: anyPath})
			a.runsOverflow = false
		}
		for pending := true; pending; {
			pending = false
			for index := 0; index < len(a.runs); index++ {
				if run := a.runs[index]; run.seen < len(a.writes) {
					pending = true
					k.settle(run, nil)
				}
			}
		}
		if !a.writesOverflow && !a.runsOverflow {
			return
		}
	}
	giveUp("the command writes and runs too many files to read")
}

// runContent reads text as the script a run may run, in the state of the run; a script that does not
// parse is refused when it mentions what the guard looks for, as bash runs the commands before the
// first it cannot parse.
func (k *walker) runContent(text string, run *scriptRun, st *state) {
	raw := k.a.value(text)
	file, err := parseShell(raw, k.a.deadline)
	if err != nil {
		if mentions(raw) || pushHint(hintText(raw)) {
			giveUp("a file this command writes and runs does not parse (%v) and mentions a pull request or a push", err)
		}
		return
	}
	k.a.depth++
	defer func() { k.a.depth-- }()
	if k.a.depth > maxDepth {
		giveUp("shell strings nested too deeply")
	}
	wasOpening := k.a.prCreateMentioned
	k.a.prCreateMentioned = mentionsOpening(hintText(raw))
	defer func() { k.a.prCreateMentioned = wasOpening }()
	inner := inherit(&run.st, &run.env, false)
	before := inner
	k.nested(raw).stmtList(file.Stmts, &inner)
	if st != nil && run.inPlace {
		carryBack(before, inner, st)
	}
}

// echoPrintText is what an echo or printf call prints, and false when it cannot be told: a flag or a
// conversion that is not read, a backslash escape that echo -e would decode, a glob.
func (k *walker) echoPrintText(call *syntax.CallExpr) (string, bool) {
	if len(call.Assigns) > 0 || len(call.Args) == 0 || k.a.shadowed {
		return "", false
	}
	words := k.words(call.Args)
	if hasDyn(words[0]) || !plainProgram(words[0]) {
		return "", false
	}
	for _, arg := range call.Args[1:] {
		if globbed(arg) {
			return "", false
		}
	}
	switch baseName(words[0]) {
	case "echo":
		return echoText(words[1:])
	case "printf":
		return printfText(words[1:])
	}
	return "", false
}

func echoText(args []string) (string, bool) {
	newline, escapes := true, false
	for len(args) > 0 && echoFlags.MatchString(args[0]) {
		for _, flag := range args[0][1:] {
			switch flag {
			case 'n':
				newline = false
			case 'e':
				escapes = true
			case 'E':
				escapes = false
			}
		}
		args = args[1:]
	}
	text := strings.Join(args, " ")
	if escapes && strings.Contains(text, `\`) {
		return "", false
	}
	if newline {
		text += "\n"
	}
	return text, true
}

// printfText is what printf prints for a format of literal text, `%s`, `%b` and `%%` over arguments
// with no backslash in them.
func printfText(args []string) (string, bool) {
	if len(args) > 0 && args[0] == "--" {
		args = args[1:]
	}
	if len(args) == 0 || hasDyn(args[0]) || strings.HasPrefix(args[0], "-") {
		return "", false
	}
	format, operands := args[0], args[1:]
	type piece struct {
		text       string
		conversion bool
	}
	var pieces []piece
	conversions := 0
	for index := 0; index < len(format); {
		next := strings.IndexByte(format[index:], '%')
		literal := format[index:]
		if next >= 0 {
			literal = format[index : index+next]
		}
		if strings.Contains(literal, `\c`) {
			return "", false
		}
		if literal != "" {
			pieces = append(pieces, piece{text: ansiFull(literal)})
		}
		if next < 0 {
			break
		}
		index += next + 1
		if index >= len(format) {
			return "", false
		}
		switch format[index] {
		case '%':
			pieces = append(pieces, piece{text: "%"})
		case 's', 'b':
			pieces = append(pieces, piece{conversion: true})
			conversions++
		default:
			return "", false
		}
		index++
	}
	for _, operand := range operands {
		if strings.Contains(operand, `\`) {
			return "", false
		}
	}
	rounds := 1
	if conversions > 0 {
		rounds = max(1, (len(operands)+conversions-1)/conversions)
	}
	var sb strings.Builder
	used := 0
	for round := 0; round < rounds; round++ {
		for _, p := range pieces {
			switch {
			case !p.conversion:
				sb.WriteString(p.text)
			case used < len(operands):
				sb.WriteString(operands[used])
				used++
			}
		}
	}
	return sb.String(), true
}

// pipeSource is the stage of a pipeline that feeds the statement, when it is one.
func (k *walker) pipeSource(s *syntax.Stmt) *syntax.Stmt {
	if k.a.file == nil {
		return nil
	}
	var child syntax.Node = s
	for parent := k.a.parentOf(child); parent != nil; child, parent = parent, k.a.parentOf(parent) {
		if _, isStmt := parent.(*syntax.Stmt); isStmt {
			continue
		}
		pipe, isBinary := parent.(*syntax.BinaryCmd)
		if !isBinary || (pipe.Op != syntax.Pipe && pipe.Op != syntax.PipeAll) {
			return nil
		}
		if child == syntax.Node(pipe.Y) {
			stage := pipe.X
			for {
				inner, nested := stage.Cmd.(*syntax.BinaryCmd)
				if !nested || (inner.Op != syntax.Pipe && inner.Op != syntax.PipeAll) {
					return stage
				}
				stage = inner.Y
			}
		}
	}
	return nil
}

// stdinText is the text the statement reads on its standard input when it is known: a here-document, a
// here-string, or what an echo or printf stage of the pipeline prints.
func (k *walker) stdinText(s *syntax.Stmt) (string, bool) {
	for index := len(s.Redirs) - 1; index >= 0; index-- {
		r := s.Redirs[index]
		if r.N != nil && r.N.Value != "0" {
			continue
		}
		switch r.Op {
		case syntax.Hdoc, syntax.DashHdoc:
			return k.heredocText(r), true
		case syntax.WordHdoc:
			return k.word(r.Word) + "\n", true
		case syntax.RdrIn, syntax.DplIn, syntax.RdrInOut:
			return "", false
		}
	}
	source := k.pipeSource(s)
	if source == nil || len(source.Redirs) > 0 {
		return "", false
	}
	call, isCall := source.Cmd.(*syntax.CallExpr)
	if !isCall {
		return "", false
	}
	return k.echoPrintText(call)
}

// printedText is what the statement writes to its standard output, when it is known.
func (k *walker) printedText(s *syntax.Stmt) (string, bool) {
	if s.Cmd == nil {
		return "", true
	}
	call, isCall := s.Cmd.(*syntax.CallExpr)
	if !isCall || len(call.Args) == 0 {
		return "", false
	}
	words := k.staticWords(call.Args)
	switch {
	case hasDyn(words[0]) || !plainProgram(words[0]) || k.a.shadowed || len(call.Assigns) > 0:
		return "", false
	case baseName(words[0]) == "echo" || baseName(words[0]) == "printf":
		return k.echoPrintText(call)
	case baseName(words[0]) == "cat" && len(words) == 1:
		return k.stdinText(s)
	case baseName(words[0]) == ":" || baseName(words[0]) == "true":
		return "", true
	}
	return "", false
}

// noteRedirectWrites notes the files the redirections of a statement write, with what the statement
// prints when that is known.
func (k *walker) noteRedirectWrites(s *syntax.Stmt, st *state) {
	var text string
	var known, told bool
	for _, r := range s.Redirs {
		switch r.Op {
		case syntax.RdrOut, syntax.AppOut, syntax.RdrClob, syntax.RdrAll, syntax.AppAll:
		case syntax.DplOut:
			if target := k.staticWords([]*syntax.Word{r.Word})[0]; target == "-" || strings.Trim(target, "0123456789") == "" {
				continue
			}
		default:
			continue
		}
		path := k.staticWords([]*syntax.Word{r.Word})[0]
		if path == "/dev/null" || strings.HasPrefix(path, "/dev/") {
			continue
		}
		if !told {
			text, known = k.printedText(s)
			told = true
		}
		k.a.noteWrite(fileWrite{path: k.expandUser(path), cwd: st.cwd, cwdKnown: st.cwdKnown, text: text,
			known: known && (r.N == nil || r.N.Value == "1")})
	}
}

// wrappedAt is the index of the first word that is not a wrapper, an option of one or an assignment.
func wrappedAt(words []string) int {
	for index, word := range words {
		switch {
		case assignment.MatchString(word), strings.HasPrefix(word, "-"), durationWord.MatchString(word):
		case wrappers[baseName(word)]:
		case index > 0 && strings.HasPrefix(words[index-1], "-"):
		default:
			return index
		}
	}
	return len(words)
}

// noteCommandWrites notes the files a command other than a redirection writes: tee, cp, mv, install,
// ln, dd, curl -o, wget -O, sed -i and perl -i.
func (k *walker) noteCommandWrites(words []string, st *state, s *syntax.Stmt) {
	index := wrappedAt(words)
	if index >= len(words) || hasDyn(words[index]) || !writerNames[baseName(words[index])] {
		return
	}
	note := func(path, text string, known bool) {
		k.a.noteWrite(fileWrite{path: k.expandUser(path), cwd: st.cwd, cwdKnown: st.cwdKnown, text: text, known: known})
	}
	name, args := baseName(words[index]), words[index+1:]
	var operands []string
	for position, arg := range args {
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			if position == 0 || !valueFlag(name, args[position-1]) {
				operands = append(operands, arg)
			}
		}
	}
	switch name {
	case "tee":
		text, known := "", false
		if s != nil {
			text, known = k.stdinText(s)
		}
		for _, file := range operands {
			note(file, text, known)
		}
	case "cp", "mv", "install", "ln":
		noteCopies(args, operands, note)
	case "dd":
		for _, arg := range args {
			if strings.HasPrefix(arg, "of=") {
				note(arg[3:], "", false)
			}
		}
	case "curl":
		for position, arg := range args {
			switch {
			case cluster.MatchString(arg) && strings.HasSuffix(arg, "o") && position+1 < len(args):
				note(args[position+1], "", false)
			case arg == "--output" && position+1 < len(args):
				note(args[position+1], "", false)
			case strings.HasPrefix(arg, "--output="):
				note(arg[len("--output="):], "", false)
			case strings.HasPrefix(arg, "-o") && !strings.HasPrefix(arg, "--") && len(arg) > 2 && !cluster.MatchString(arg):
				note(arg[2:], "", false)
			case arg == "--remote-name" || arg == "--remote-name-all" || arg == "--remote-header-name" ||
				(cluster.MatchString(arg) && strings.Contains(arg, "O")):
				note(anyPath, "", false)
			}
		}
	case "wget":
		named := false
		for position, arg := range args {
			switch {
			case arg == "-O" || arg == "--output-document":
				named = true
				if position+1 < len(args) && args[position+1] != "-" {
					note(args[position+1], "", false)
				}
			case strings.HasPrefix(arg, "--output-document="):
				named = true
				note(arg[len("--output-document="):], "", false)
			case strings.HasPrefix(arg, "-O") && len(arg) > 2:
				named = true
				note(arg[2:], "", false)
			case arg == "--spider":
				named = true
			}
		}
		if !named {
			note(anyPath, "", false)
		}
	case "sed", "perl":
		if len(operands) > 0 && name == "sed" && !slices.Contains(args, "-e") && !slices.Contains(args, "-f") {
			operands = operands[1:]
		}
		for _, arg := range args {
			if inPlaceFlag.MatchString(arg) || strings.HasPrefix(arg, "--in-place") {
				for _, file := range operands {
					note(file, "", false)
				}
				return
			}
		}
	}
}

// noteCopies notes the files cp, mv, install and ln may create: the target, and the target as a
// directory holding the name of each source.
func noteCopies(args, operands []string, note func(path, text string, known bool)) {
	var sources []string
	target := ""
	for position, arg := range args {
		switch {
		case arg == "-t" && position+1 < len(args):
			target = args[position+1]
		case strings.HasPrefix(arg, "--target-directory="):
			target = arg[len("--target-directory="):]
		case strings.HasPrefix(arg, "-t") && !strings.HasPrefix(arg, "--") && len(arg) > 2:
			target = arg[2:]
		}
	}
	switch {
	case target != "":
		sources = operands
	case len(operands) > 0:
		target, sources = operands[len(operands)-1], operands[:len(operands)-1]
	default:
		return
	}
	note(target, "", false)
	for _, source := range sources {
		note(target+"/"+baseName(source), "", false)
	}
	if len(sources) == 0 {
		note(anyPath, "", false)
	}
}

// valueFlag is true for the option that takes the operand after it as its value.
func valueFlag(command, flag string) bool {
	switch command {
	case "cp", "mv", "install", "ln":
		return flag == "-t" || flag == "-S" || flag == "-m" || flag == "-o" || flag == "-g"
	case "sed":
		return flag == "-e" || flag == "-f"
	case "perl":
		return flag == "-e" || flag == "-E"
	}
	return false
}
