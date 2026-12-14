package prreviewguard

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"mvdan.cc/sh/v3/syntax"
)

const (
	maxSteps   = 400000
	maxDepth   = 64
	maxEntries = 128
	maxTraps   = 64
)

// unreadable is the panic value of a command the guard cannot resolve: a refusal, not a crash.
// heredoc marks a reason that is a whole refusal (about a here-document, or a gh option that may hide its
// subcommand), to be told as it is.
type unreadable struct {
	reason  string
	heredoc bool
}

func giveUp(format string, args ...any) {
	panic(unreadable{reason: fmt.Sprintf(format, args...)})
}

type state struct {
	cwd       string
	cwdKnown  bool
	clear     bool
	gitCfg    bool
	gitAlias  bool
	gitDir    bool
	cmdVar    bool
	ghRepo    string
	ghRepoSet bool
	// ghRepoAmbiguous is true when the paths to here disagree on GH_REPO: set on some and not on others,
	// or set to different values.
	ghRepoAmbiguous bool
	// ghRepoReadonly is true when GH_REPO was made readonly on a path to here: a later write fails and
	// leaves the old value.
	ghRepoReadonly bool
	piped          bool
	hidden         string
	cdLost         bool
}

func merge(a, b state) state {
	out := a
	out.cwdKnown = a.cwdKnown && b.cwdKnown && a.cwd == b.cwd
	if !out.cwdKnown {
		out.cwd = ""
	}
	out.clear = a.clear || b.clear
	if out.hidden == "" {
		out.hidden = b.hidden
	}
	out.gitCfg = a.gitCfg || b.gitCfg
	out.gitAlias = a.gitAlias || b.gitAlias
	out.gitDir = a.gitDir || b.gitDir
	out.cmdVar = a.cmdVar || b.cmdVar
	out.cdLost = a.cdLost || b.cdLost
	out.ghRepoAmbiguous = a.ghRepoAmbiguous || b.ghRepoAmbiguous || a.ghRepoSet != b.ghRepoSet ||
		(a.ghRepoSet && a.ghRepo != b.ghRepo)
	out.ghRepoReadonly = a.ghRepoReadonly || b.ghRepoReadonly
	if !a.ghRepoSet && b.ghRepoSet {
		out.ghRepo = b.ghRepo
	}
	out.ghRepoSet = a.ghRepoSet || b.ghRepoSet
	return out
}

type entry struct {
	hit      *hit
	cwd      string
	cwdKnown bool
	trap     bool
	origin   string
}

// funcDef is a function the program defines. maybe is true when the definition may not have run, or may have
// been refused: it follows a statement that may discard its line, is not a statement of the top level of the
// program (a branch, a loop, a block, a text another command runs), or the command makes a function
// read-only, which makes bash keep the definition it has. A call of the function may run any of the
// definitions the program makes of its name, and none when one of them is maybe.
type funcDef struct {
	body  *syntax.Stmt
	src   string
	maybe bool
}

// leave is a return, break or continue the walk met: st is the state where it ran, levels how many
// enclosing bodies it leaves (a function for a return, a loop for a plain break or continue), and next is
// true for a continue, which starts the next iteration of the loop it names.
type leave struct {
	st     state
	levels int
	next   bool
}

// leavesFunction is the levels of a leave that no loop stops: a return, and a break or continue with an
// argument other than 1, read as leaving everything up to the function.
const leavesFunction = 1 << 30

type analysis struct {
	dyn               []string
	ansi              map[int]string
	ansiCut           map[int]bool
	entries           []entry
	keys              map[string]bool
	funcs             map[string][]funcDef
	traps             []trapDef
	trapSeen          map[string]bool
	rerunning         bool
	inTrap            bool
	aliases           map[string]string
	expanding         map[string]bool
	file              *syntax.File
	deadline          time.Time
	pushMentioned     bool
	prCreateMentioned bool
	aliasUnread       bool
	aliasDead         bool
	aliasOff          bool
	topStmt           *syntax.Stmt
	aliasAt           map[string]int
	unit              int
	discards          []state
	discardPending    *state
	leaves            []leave
	quotedWord        bool
	readonlyMention   bool
	inFunc            int
	ghRepoLocal       bool
	wholeMention      bool
	scriptsOpens      bool
	scriptsBypass     bool
	judged            map[string]bool
	collectOnly       bool
	seq               int
	origin            string
	bypassMentioned   bool
	expandsMentioned  bool
	counters          map[string]bool
	openingMentioned  bool // the mention of a pull request in the whole command, dropped for a body no shell runs
	ghRepoMentioned   bool
	callMentioned     bool
	trapMentioned     bool
	trapUnread        bool
	homeWriteText     bool
	homeBare          bool
	textRule          string
	command           string
	wholeKnown        bool
	wholeCall         bool
	arithmeticText    bool
	trapText          bool
	integerMentioned  bool
	namerefs          map[string]bool
	homeNamed         map[string]bool
	hiddenReason      string
	ourMentioned      bool
	cdpath            bool
	physical          bool
	cdLost            bool
	touched           []touchedFile
	touchedAny        bool
	home              string
	steps             int
	depth             int
	prose             int
	dataBody          bool
	storedBody        bool
	shadowed          bool
	shadowedNames     bool
	shadowNames       map[string]bool
	visiting          map[string]bool
	reachedNames      map[string]bool
	sites             map[string][]*syntax.Stmt
	constVars         map[string]string
	known             map[string]string
	parents           map[syntax.Node]syntax.Node
	census            *census
	writes            []fileWrite
	runs              []*scriptRun
	writeKeys         map[string]bool
	runKeys           map[string]bool
	writesOverflow    bool
	runsOverflow      bool
	uses              []cmdUse
	usesOverflow      bool
	links             []fileLink
	generation        int
	parsed            map[string]parsedText
	relevant          map[string]relevance
	subscripted       map[subscriptKey]bool
	subscriptBytes    int
	evaluator         bool
	prompted          bool
	nullglob          bool
	braced            map[rune]bool
	globRunes         map[rune]bool
	vanishing         map[rune]bool
	configPairs       map[string]*configPair
	configExpanded    bool
	globText          map[string]bool
	oneWord           map[string]bool
}

func entryKey(h *hit, cwd string, known bool) string {
	return fmt.Sprintf("%s|%q|%s|%s|%s|%v|%v|%s|%s|%v|%v|%q|%v", h.action, h.argv, h.repo, h.head, h.target, h.headSet, h.api,
		h.reason, h.repoUnreadable, h.envRepo, h.ours, cwd, known)
}

func (a *analysis) add(h *hit, cwd string, known bool) {
	if known && a.touches(cwd, joinPath(cwd, ".git")) {
		known = false
	}
	key := entryKey(h, cwd, known)
	if a.keys[key] {
		return
	}
	a.keys[key] = true
	if len(a.entries) >= maxEntries {
		giveUp("too many calls to judge (more than %d)", maxEntries)
	}
	a.entries = append(a.entries, entry{hit: h, cwd: cwd, cwdKnown: known, trap: a.inTrap, origin: a.origin})
}

type walker struct {
	a    *analysis
	src  string
	root bool
	// timeDash is the command of the last `time` read whose first word is `--`.
	timeDash *syntax.CallExpr
}

// maxNesting bounds the brackets (parentheses, braces and square brackets) open at once in a text the
// parser is given. The parser recurses on each one, and a text that nests them deep enough overflows the
// stack of the program, which no recover catches; some shapes (`$((`) also take a time that grows with the
// square of the depth. The count is made on the raw text, quotes and here-documents included, so it only
// errs towards refusing; no real command comes near the bound, and a text at it parses in well under a
// second whatever the shape.
const maxNesting = 2000

// nesting is the most brackets that are open at once in text.
func nesting(text string) int {
	depth, deepest := 0, 0
	for index := range len(text) {
		switch text[index] {
		case '(', '{', '[':
			depth++
			deepest = max(deepest, depth)
		case ')', '}', ']':
			depth = max(0, depth-1)
		}
	}
	return deepest
}

// misreadHeredoc is the error for a here-document the parser ends where bash does not. One that has no
// closing line is ended at the end of the text, as bash does, but bash matches the delimiter after it
// has joined a backslash and the newline after it, which the parser does not. An unquoted delimiter
// that a join builds out of two lines, or one line and the next, closes the body for bash before the
// line where the parser closes it, so the lines after it run in the shell that reads the here-document,
// and what the text means is not what the parser read.
func misreadHeredoc(file *syntax.File, text string) error {
	var err error
	syntax.Walk(file, func(n syntax.Node) bool {
		r, ok := n.(*syntax.Redirect)
		if !ok || err != nil || (r.Op != syntax.Hdoc && r.Op != syntax.DashHdoc) {
			return err == nil
		}
		switch {
		case !r.ClosePos.IsValid():
			err = fmt.Errorf("%s: unclosed here-document `%s`", r.OpPos, r.Word.Lit())
		case closedByAJoin(r, text):
			err = fmt.Errorf("%s: here-document `%s` is closed by a delimiter that a backslash and a newline join", r.OpPos, r.Word.Lit())
		}
		return err == nil
	})
	return err
}

// closedByAJoin is true for an unquoted here-document whose body, read as bash reads it (a backslash
// that is not itself escaped joins the line to the next, and `<<-` drops the tabs a joined line starts
// with), holds a line equal to the delimiter above the line where the parser closed it. A quoted
// delimiter has no literal text, and bash joins nothing in its body.
func closedByAJoin(r *syntax.Redirect, text string) bool {
	delimiter := r.Word.Lit()
	if r.Hdoc == nil || delimiter == "" {
		return false
	}
	start, end := int(r.Hdoc.Pos().Offset()), int(r.Hdoc.End().Offset())
	if start < 0 || start > end || end > len(text) {
		return true
	}
	lines := strings.Split(text[start:end], "\n")
	var joined strings.Builder
	for _, line := range lines[:len(lines)-1] {
		if backslashes := len(line) - len(strings.TrimRight(line, `\`)); backslashes%2 == 1 {
			joined.WriteString(line[:len(line)-1])
			continue
		}
		joined.WriteString(line)
		body := joined.String()
		joined.Reset()
		if r.Op == syntax.DashHdoc {
			body = strings.TrimLeft(body, "\t")
		}
		if body == delimiter {
			return true
		}
	}
	return false
}

// parseShell parses text as the shell the commands are run by. A text nested past maxNesting is not
// parsed, and a parse that is still running at the deadline is given up on: the hook is killed on its own
// timeout with an exit code that lets the call through, so the guard has to refuse first.
func parseShell(text string, deadline time.Time) (*syntax.File, error) {
	if nesting(text) > maxNesting {
		return nil, fmt.Errorf("more than %d brackets are open at once", maxNesting)
	}
	return parseBefore(deadline, func() (*syntax.File, error) {
		file, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(text), "")
		if err == nil {
			err = misreadHeredoc(file, text)
		}
		if err == nil {
			err = exposeExtGlobs(file)
		}
		return file, err
	})
}

// parseDocument parses text the way a here-document body is: the text of a word whose quotes are literal
// and whose expansions are read, as bash reads the subscript of a name once the word is expanded.
func parseDocument(text string, deadline time.Time) (*syntax.Word, error) {
	if nesting(text) > maxNesting {
		return nil, fmt.Errorf("more than %d brackets are open at once", maxNesting)
	}
	return parseBefore(deadline, func() (*syntax.Word, error) {
		return syntax.NewParser(syntax.Variant(syntax.LangBash)).Document(strings.NewReader(text))
	})
}

// parseBefore runs parse and gives up on it at the deadline.
func parseBefore[T any](deadline time.Time, parse func() (T, error)) (T, error) {
	var none T
	if !time.Now().Before(deadline) {
		giveUp("%s", errDeadline)
	}
	type parsed struct {
		tree T
		err  error
	}
	done := make(chan parsed, 1)
	go func() {
		defer func() {
			if recovered := recover(); recovered != nil {
				done <- parsed{err: fmt.Errorf("the parser failed (%v)", recovered)}
			}
		}()
		tree, err := parse()
		done <- parsed{tree, err}
	}()
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	select {
	case result := <-done:
		return result.tree, result.err
	case <-timer.C:
		giveUp("%s", errDeadline)
	}
	return none, nil
}

// harmlessWhenUnread is true for a script string given to another command that does not parse and holds
// nothing the guard looks for, in a command whose old first look (a pull request, a push or a git or gh
// call, the one production reads) is false: `select 1` given to psql next to a `+=` of a command
// variable. The string's own text decides, so a `+=` or a moved home in it keeps the refusal.
func (a *analysis) harmlessWhenUnread(text string) bool {
	if !a.wholeKnown {
		a.wholeKnown = true
		a.wholeCall = mentionsCall(hintText(a.command), a.command)
	}
	return !a.wholeCall && !pushHint(hintText(text)) && !mentions(text)
}

// parse reads text; a command that does not parse is refused, but a script string given to another
// command (nested) that is harmless when unread is skipped, and the file is nil.
func (a *analysis) parse(text string, nested bool) *syntax.File {
	file, err := parseShell(text, a.deadline)
	if errors.Is(err, errTooManyExtGlobs) {
		giveUp("the extended globs and single quotes of the command would take more than %d bytes of padding to read", maxExtGlobPadding)
	}
	if err != nil {
		if nested && a.harmlessWhenUnread(text) {
			return nil
		}
		giveUp("the command does not parse (%v)", err)
	}
	return file
}

// skipped is the reading of a script string that was not parsed. What it runs may change the directory
// or the repository (`cd`, `git -C`, `GIT_DIR=`): when it runs in the current shell (here), the calls
// after it run at a directory that is not known; and while the state is hidden, it is judged as a call at
// a directory that is not known, refused in every directory.
func (k *walker) skipped(st *state, here bool) {
	if here {
		st.cwdKnown = false
	}
	if st.hidden == "" && k.a.textFallback() == "" {
		return
	}
	unknown := *st
	unknown.cwdKnown = false
	k.hiddenCall(&unknown, &envFx{})
}

// runParsed reads text as the script string it is, or marks it skipped.
func (k *walker) runParsed(text string, st *state, here bool) {
	file := k.a.parse(text, true)
	if file == nil {
		k.skipped(st, here)
		return
	}
	k.nested(text).stmtList(file.Stmts, st)
}

func (k *walker) tick() {
	k.a.steps++
	if k.a.steps > maxSteps {
		giveUp("the command is too large to read")
	}
	if k.a.steps%256 == 0 && time.Now().After(k.a.deadline) {
		giveUp("%s", errDeadline)
	}
}

func (k *walker) nested(text string) *walker {
	return &walker{a: k.a, src: text}
}

// runScript reads text as shell source that runs in the current shell.
func (k *walker) runScript(text string, st *state) {
	k.a.depth++
	defer func() { k.a.depth-- }()
	if k.a.depth > maxDepth {
		giveUp("shell strings nested too deeply")
	}
	raw := k.a.value(text)
	k.runParsed(raw, st, true)
}

// script reads text as a script run by a child shell: nothing it does reaches the caller's state.
func (k *walker) script(text string, st state) {
	k.apart(func() { k.runScript(text, &st) })
}

func (k *walker) stmtList(list []*syntax.Stmt, st *state) {
	for _, s := range list {
		if k.a.collectOnly {
			k.collectStmt(s, st)
			continue
		}
		k.stmt(s, st)
	}
}

// subs walks node for command and process substitutions, which run in a subshell started from st, and
// for the `${name:=word}` and `${name=word}` expansions, which assign in the shell that expands them.
func (k *walker) subs(node syntax.Node, st *state) {
	if node == nil {
		return
	}
	syntax.Walk(node, func(n syntax.Node) bool {
		switch n.(type) {
		case *syntax.CmdSubst, *syntax.ProcSubst, *syntax.Stmt:
		default:
			k.evaluated(n, st)
		}
		switch x := n.(type) {
		case *syntax.CmdSubst:
			inner := *st
			inner.piped = false
			k.apart(func() { k.stmtList(x.Stmts, &inner) })
			return false
		case *syntax.ProcSubst:
			inner := *st
			inner.piped = false
			k.apart(func() { k.stmtList(x.Stmts, &inner) })
			return false
		case *syntax.ParamExp:
			k.expansionAssigns(x, st)
			k.paramAssigns(x)
			if x.Param != nil && x.Exp != nil && (x.Exp.Op == syntax.AssignUnset || x.Exp.Op == syntax.AssignUnsetOrNull) {
				k.homeUnseen(x.Param.Value, st, nil)
			}
			if x.Index != nil {
				k.arithmeticHome(x.Index, st)
			}
			if x.Slice != nil {
				k.arithmeticHome(x.Slice.Offset, st)
				k.arithmeticHome(x.Slice.Length, st)
			}
		case *syntax.Assign:
			if x.Index != nil {
				k.arithmeticHome(x.Index, st)
			}
		case *syntax.ArrayElem:
			if x.Index != nil {
				k.arithmeticHome(x.Index, st)
			}
		case *syntax.UnaryTest:
			if x.Op == syntax.TsVarSet || x.Op == syntax.TsRefVar {
				k.testedSubscript(x.X, st)
			}
		case *syntax.BinaryTest:
			switch x.Op {
			case syntax.TsEql, syntax.TsNeq, syntax.TsLeq, syntax.TsGeq, syntax.TsLss, syntax.TsGtr:
				k.arithmeticHome(x.X, st)
				k.arithmeticHome(x.Y, st)
			}
		case *syntax.ArithmExp, *syntax.ArithmCmd, *syntax.LetClause, *syntax.CStyleLoop:
			k.arithmeticHome(n, st)
			if clause, ok := n.(*syntax.LetClause); ok {
				for _, expr := range clause.Exprs {
					if w, ok := expr.(*syntax.Word); ok {
						k.arithmeticWord(k.word(w), st, true)
					}
				}
			}
		case *syntax.Stmt:
			return false
		}
		return true
	})
}

// expansionAssigns notes the variable a `${name:=word}` or `${name=word}` assigns, as the assignment
// `name=word` would; an indirect one assigns a variable the program names at run time, and so may a
// variable git or gh runs as a command, when its value is built at run time.
func (k *walker) expansionAssigns(x *syntax.ParamExp, st *state) {
	if x.Param == nil || x.Exp == nil || (x.Exp.Op != syntax.AssignUnset && x.Exp.Op != syntax.AssignUnsetOrNull) {
		return
	}
	env := &envFx{}
	if x.Excl {
		env.clear = true
		env.cmdVar = true
		env.ghRepoUnread = true
	} else if x.Param.Value == ghRepoName && (st.ghRepoSet || st.ghRepoAmbiguous) {
		// the default is assigned only when the variable is unset or empty
		env.ghRepoUnread = true
	} else {
		value := k.word(x.Exp.Word)
		env.note(x.Param.Value, value)
		if commandVars[x.Param.Value] && hasDyn(value) {
			env.cmdVar = true
		} else {
			k.commandVar(x.Param.Value, value, st, env)
		}
	}
	fold(env, st)
}

// stmt reads one statement, updating st as the shell would; it reports a command that cannot fail.
func (k *walker) stmt(s *syntax.Stmt, st *state) bool {
	k.tick()
	k.a.confirmDiscard()
	if k.discardsLine(s) {
		pre := *st
		k.a.discardPending = &pre
	}
	if s.Background || s.Coprocess {
		inner := *st
		k.apart(func() { k.inner(s, &inner) })
		return false
	}
	return k.inner(s, st)
}

func (k *walker) inner(s *syntax.Stmt, st *state) bool {
	for _, r := range s.Redirs {
		k.subs(r, st)
	}
	k.stdinBodies(s, st)
	k.noteRedirectWrites(s, st)
	k.noteRedirectReads(s, st)
	if s.Cmd == nil {
		return !redirectsMayFail(s)
	}
	pre := *st
	sure := k.command(s, st)
	if redirectsMayFail(s) {
		*st = merge(pre, *st)
		return false
	}
	return sure && !s.Negated
}

func (k *walker) command(s *syntax.Stmt, st *state) bool {
	switch c := s.Cmd.(type) {
	case *syntax.CallExpr:
		for _, assign := range c.Assigns {
			k.noteEvaluation(assign, st)
		}
		return k.call(c, s, st)
	case *syntax.DeclClause:
		k.decl(c, st)
		k.noteEvaluation(c, st)
		return k.declCannotFail(c)
	case *syntax.Subshell:
		inner := *st
		k.apart(func() { k.stmtList(c.Stmts, &inner) })
	case *syntax.Block:
		k.stmtList(c.Stmts, st)
	case *syntax.BinaryCmd:
		return k.binary(c, st)
	case *syntax.IfClause:
		k.ifClause(c, st)
	case *syntax.WhileClause:
		k.whileClause(c, st)
	case *syntax.ForClause:
		k.forClause(c, st)
	case *syntax.CaseClause:
		k.caseClause(c, st)
	case *syntax.FuncDecl:
		k.funcDecl(c, st)
	case *syntax.TimeClause:
		if c.Stmt != nil {
			k.timeDash = timeDashCall(c)
			return k.stmt(c.Stmt, st)
		}
	case *syntax.CoprocClause:
		if c.Name != nil {
			k.subs(c.Name, st)
		}
		inner := *st
		k.apart(func() { k.stmt(c.Stmt, &inner) })
	case *syntax.TestDecl:
		inner := *st
		k.stmt(c.Body, &inner)
	default:
		k.subs(s.Cmd, st)
		k.noteEvaluation(s.Cmd, st)
	}
	return false
}

func (k *walker) binary(b *syntax.BinaryCmd, st *state) bool {
	switch b.Op {
	case syntax.AndStmt, syntax.OrStmt:
		_, post, sure := k.andOr(b, *st)
		*st = post
		return sure
	default:
		left := *st
		right := *st
		right.piped = true
		k.apart(func() {
			k.stmt(b.X, &left)
			k.stmt(b.Y, &right)
		})
		return false
	}
}

// apart reads statements that run in a child process: one of them that discards its line discards the
// child's, and the statement the child belongs to stays the one that may discard the caller's.
func (k *walker) apart(read func()) {
	kept, pending, left := len(k.a.discards), k.a.discardPending, len(k.a.leaves)
	k.a.discardPending = nil
	read()
	k.a.discards, k.a.discardPending, k.a.leaves = k.a.discards[:kept], pending, k.a.leaves[:left]
}

// noteLeave records a return, break or continue where it runs: what follows it in the body it leaves may
// not run, so the end of that body is merged with the state here (see endLoopLeaves and endFuncLeaves).
func (k *walker) noteLeave(name string, args []string, st *state) {
	levels := 1
	switch name {
	case "return":
		levels = leavesFunction
	case "break", "continue":
		if len(args) > 0 && args[0] != "1" {
			levels = leavesFunction
		}
	default:
		return
	}
	k.a.leaves = append(k.a.leaves, leave{st: *st, levels: levels, next: name == "continue"})
}

// endLoopLeaves ends a loop: a break or continue in it (the leaves recorded after kept) may have left the
// body before its last statements ran, so the state after the loop is merged with the state at each. One
// that leaves more than the loop stays for the loop around it.
func (a *analysis) endLoopLeaves(st *state, kept int) {
	var outer []leave
	for _, l := range a.leaves[kept:] {
		*st = merge(*st, l.st)
		if l.levels > 1 {
			outer = append(outer, leave{st: l.st, levels: l.levels - 1, next: l.next})
		}
	}
	a.leaves = a.leaves[:kept]
	a.leaves = append(a.leaves, outer...)
}

// nextIteration is the state the next iteration of a loop starts from: from, merged with the state at each
// continue the walk met in its body (the leaves recorded after kept), which jumps over the end of the body.
func (a *analysis) nextIteration(from state, kept int) state {
	for _, l := range a.leaves[kept:] {
		if l.next {
			from = merge(from, l.st)
		}
	}
	return from
}

// endFuncLeaves ends a function body: a return, break or continue in it may have left before its last
// statements ran, so the state after it is merged with the state at each.
func (a *analysis) endFuncLeaves(st *state, kept int) {
	for _, l := range a.leaves[kept:] {
		*st = merge(*st, l.st)
	}
	a.leaves = a.leaves[:kept]
}

// confirmDiscard keeps the state a statement that may discard the rest of its line started from, once
// another statement follows it on that line: a statement that ends the line has nothing to discard.
func (a *analysis) confirmDiscard() {
	if a.discardPending == nil {
		return
	}
	if last := len(a.discards) - 1; last < 0 || a.discards[last] != *a.discardPending {
		a.discards = append(a.discards, *a.discardPending)
	}
	a.discardPending = nil
}

// mayHaveDiscarded is true while a statement of the current command line may have made bash abandon the rest
// of the line, the one being read included: what it assigns or defines may never have happened.
func (a *analysis) mayHaveDiscarded() bool {
	return a.discardPending != nil || len(a.discards) > 0
}

// endLine ends a command line: what a statement after one that may discard the rest of the line did to
// st may not have happened, so st is merged with the state each such statement started from.
func (a *analysis) endLine(st *state) {
	a.discardPending = nil
	for _, before := range a.discards {
		*st = merge(*st, before)
	}
	a.discards = nil
}

// operand is a side of && or ||: the state if everything ran, the state after the operand ran or
// stopped early, and whether it cannot fail.
func (k *walker) operand(s *syntax.Stmt, st state) (opt, post state, sure bool) {
	if bin, ok := s.Cmd.(*syntax.BinaryCmd); ok && (bin.Op == syntax.AndStmt || bin.Op == syntax.OrStmt) &&
		!s.Negated && !s.Background && len(s.Redirs) == 0 {
		return k.andOr(bin, st)
	}
	c := st
	sure = k.stmt(s, &c)
	return c, c, sure
}

func (k *walker) andOr(b *syntax.BinaryCmd, st state) (opt, post state, sure bool) {
	optX, postX, sureX := k.operand(b.X, st)
	start := optX
	if b.Op == syntax.OrStmt && !sureX {
		start = merge(st, optX)
	}
	optY, postY, sureY := k.operand(b.Y, start)
	if b.Op == syntax.AndStmt {
		if sureX {
			return optY, postY, sureY
		}
		return optY, merge(postX, postY), false
	}
	if sureX {
		return optX, postX, true
	}
	return merge(optX, optY), merge(postX, postY), false
}

func (k *walker) ifClause(c *syntax.IfClause, st *state) {
	if len(c.Cond) == 0 {
		k.stmtList(c.Then, st)
		return
	}
	start := *st
	cond := start
	k.stmtList(c.Cond, &cond)
	then := cond
	k.stmtList(c.Then, &then)
	rest := merge(start, cond)
	if c.Else != nil {
		other := rest
		k.ifClause(c.Else, &other)
		rest = other
	}
	*st = merge(then, rest)
}

func (k *walker) whileClause(c *syntax.WhileClause, st *state) {
	kept := len(k.a.leaves)
	start := *st
	before := k.a.footprint()
	pass := func(from state) (afterCond, afterBody state) {
		cond := from
		k.stmtList(c.Cond, &cond)
		body := cond
		k.stmtList(c.Do, &body)
		return cond, body
	}
	c1, b1 := pass(start)
	again := k.a.nextIteration(merge(start, b1), kept)
	// a skipped second pass leaves c2 == c1, so the result is merge(c1, c1)
	c2 := c1
	if again != start || k.a.footprint() != before {
		c2, _ = pass(again)
	}
	*st = merge(c1, c2)
	k.a.endLoopLeaves(st, kept)
}

func (k *walker) forClause(c *syntax.ForClause, st *state) {
	if loop, ok := c.Loop.(*syntax.WordIter); ok && loop.Name != nil {
		k.configWritten(loop.Name.Value, st, &envFx{})
	}
	k.subs(c.Loop, st)
	if loop, ok := c.Loop.(*syntax.WordIter); ok && loop.Name != nil {
		st.clear = st.clear || loop.Name.Value == claudeCode
		st.cmdVar = st.cmdVar || commandVars[loop.Name.Value]
		ghRepoWritten(loop.Name.Value, st)
	}
	if loop, ok := c.Loop.(*syntax.WordIter); ok && loop.Name != nil {
		k.homeUnseen(loop.Name.Value, st, nil)
	}
	if loop, ok := c.Loop.(*syntax.WordIter); ok && loop.Name != nil && shellStringVars[loop.Name.Value] {
		k.shellVar(loop.Name.Value, k.a.addDyn("$FOR"), st, &envFx{})
	}
	kept := len(k.a.leaves)
	start := *st
	before := k.a.footprint()
	body := start
	k.stmtList(c.Do, &body)
	again := k.a.nextIteration(merge(start, body), kept)
	second := body
	if again != start || k.a.footprint() != before {
		second = again
		k.stmtList(c.Do, &second)
	}
	*st = merge(again, second)
	k.a.endLoopLeaves(st, kept)
}

func (k *walker) caseClause(c *syntax.CaseClause, st *state) {
	k.subs(c.Word, st)
	start := *st
	out := start
	for _, item := range c.Items {
		for _, p := range item.Patterns {
			k.subs(p, &start)
		}
		branch := start
		k.stmtList(item.Stmts, &branch)
		out = merge(out, branch)
	}
	*st = out
}

func (k *walker) funcDecl(c *syntax.FuncDecl, st *state) {
	name := ""
	if c.Name != nil {
		name = c.Name.Value
	}
	switch name {
	case "cd", "pushd", "popd", "unset", "eval", "exec", "command", "builtin", "env", "source", ".", "export", "declare", "typeset":
		giveUp("a function named %s hides the command the hook reads", name)
	}
	k.a.shadowNames[name] = true
	top := k.a.topStmt
	unconditional := k.root && top != nil && top.Cmd == syntax.Command(c) && !top.Background && !top.Coprocess && !top.Negated
	def := funcDef{body: c.Body, src: k.src, maybe: k.a.mayHaveDiscarded() || !unconditional || k.a.readonlyMention}
	if def.maybe {
		k.a.funcs[name] = appendDef(k.a.funcs[name], def)
	} else {
		k.a.funcs[name] = []funcDef{def}
	}
	inner := *st
	kept, left := len(k.a.discards), len(k.a.leaves)
	k.a.inFunc++
	k.stmt(c.Body, &inner)
	k.a.inFunc--
	k.a.discards, k.a.discardPending, k.a.leaves = k.a.discards[:kept], nil, k.a.leaves[:left]
	k.rerunTraps(st)
}

// callFuncWith calls a function with the assignments in front of the call in effect: they last for the
// call. The flags they set stay on the state afterwards, since they cannot be told from what the function
// set itself; that can refuse a later push the assignment never reached. A prefix assignment of GH_REPO is
// not applied, since the function table cannot tell which definition the shell runs: beside a push or a pull
// request anywhere in the command the call is refused, elsewhere the function is read with the GH_REPO the shell had.
func (k *walker) callFuncWith(defs []funcDef, env *envFx, st *state) {
	if env.ghRepoSet && k.mentionsPushOrPR() {
		giveUp("a prefix assignment of GH_REPO before a function call")
	}
	folded := *env
	folded.ghRepoSet, folded.ghRepoAppend, folded.ghRepoUnread, folded.ghRepoUnset = false, false, false, false
	fold(&folded, st)
	pre := *st
	var after state
	maybe := false
	for index, def := range defs {
		run := pre
		k.callFunc(def, &run)
		if index == 0 {
			after = run
		} else {
			after = merge(after, run)
		}
		maybe = maybe || def.maybe
	}
	if maybe {
		after = merge(pre, after)
	}
	*st = after
}

// appendDef adds a definition that may not have run to the ones a function name already has, unless it is
// one of them: a loop reads its body twice.
func appendDef(defs []funcDef, def funcDef) []funcDef {
	for _, known := range defs {
		if known.body == def.body && known.src == def.src {
			return defs
		}
	}
	return append(defs, def)
}

func (k *walker) callFunc(def funcDef, st *state) {
	k.a.depth++
	defer func() { k.a.depth-- }()
	if k.a.depth > maxDepth {
		giveUp("shell functions nested too deeply")
	}
	nk := k.nested(def.src)
	left := len(k.a.leaves)
	k.a.inFunc++
	declared := k.a.ghRepoLocal
	k.a.ghRepoLocal = false
	nk.stmt(def.body, st)
	if k.a.ghRepoLocal {
		st.ghRepoAmbiguous = true
	}
	k.a.ghRepoLocal = declared
	k.a.inFunc--
	k.a.endFuncLeaves(st, left)
}

const claudeCode = "CLAUDECODE"

type envFx struct {
	clear     bool
	gitCfg    bool
	gitAlias  bool
	gitDir    bool
	cmdVar    bool
	ghRepo    string
	ghRepoSet bool
	// ghRepoAppend is true for GH_REPO+=, which adds to the value the shell holds, and ghRepoUnread for a
	// write whose value the walk does not read: an element, an array, a name built at run time.
	ghRepoAppend bool
	ghRepoUnread bool
	// ghRepoUnset is true for `env -u GH_REPO`, which removes the variable for the command it runs.
	ghRepoUnset bool
	hidden      string
	// pairs are the NAME=value texts noted, kept for the commands that read a file named by a variable
	pairs []string
}

func (e *envFx) note(name, value string) {
	name = strings.TrimSuffix(name, "+")
	e.pairs = append(e.pairs, name+"="+value)
	switch {
	case name == claudeCode:
		if value == "" || hasDyn(value) {
			e.clear = true
		}
	case name == ghRepoName:
		e.ghRepo, e.ghRepoSet = value, true
	case gitConfigEnv.MatchString(name):
		e.gitCfg = true
		if riskyConfigText(value) {
			e.gitAlias = true
		}
	case name == "GIT_DIR" || name == "GIT_WORK_TREE":
		e.gitDir = true
	}
}

func (e *envFx) noteWord(word string) {
	if name, value, ok := splitAssignment(word); ok {
		e.note(name, value)
		e.noteAppend(word)
	}
}

// noteUnset notes a name `env -u` removes: GH_REPO, or a name built at run time that may be it.
func (e *envFx) noteUnset(name string) {
	if base, _, _ := strings.Cut(name, "["); base == ghRepoName || hasDyn(name) {
		e.ghRepoUnset = true
	}
}

// noteAppend notes that a `NAME+=value` word, which the shell takes as an assignment, appends to GH_REPO.
func (e *envFx) noteAppend(word string) {
	if name, _, ok := splitAssignment(word); ok && name == ghRepoName && strings.HasSuffix(assignment.FindString(word), "+=") {
		e.ghRepoAppend = true
	}
}

// noteAssign notes an assignment the parser split into a name and a value.
func (e *envFx) noteAssign(as *syntax.Assign, value string) {
	e.note(as.Name.Value, value)
	if as.Name.Value == ghRepoName {
		e.ghRepoAppend = e.ghRepoAppend || as.Append
		e.ghRepoUnread = e.ghRepoUnread || as.Index != nil || as.Array != nil
	}
}

func splitAssignment(word string) (name, value string, ok bool) {
	loc := assignment.FindStringIndex(word)
	if loc == nil {
		return "", "", false
	}
	text := word[:loc[1]]
	return strings.TrimSuffix(text[:len(text)-1], "+"), word[loc[1]:], true
}

func fold(e *envFx, st *state) {
	st.clear = st.clear || e.clear
	if st.hidden == "" {
		st.hidden = e.hidden
	}
	st.gitCfg = st.gitCfg || e.gitCfg
	st.gitAlias = st.gitAlias || e.gitAlias
	st.gitDir = st.gitDir || e.gitDir
	st.cmdVar = st.cmdVar || e.cmdVar
	if e.ghRepoSet {
		switch {
		case st.ghRepoReadonly || (e.ghRepoAppend && (st.ghRepoSet || st.ghRepoAmbiguous)):
			st.ghRepoSet, st.ghRepoAmbiguous = true, true
		default:
			st.ghRepo, st.ghRepoSet, st.ghRepoAmbiguous = e.ghRepo, true, hasDyn(e.ghRepo)
		}
	}
	if e.ghRepoUnread || (e.ghRepoUnset && (st.ghRepoSet || st.ghRepoAmbiguous)) {
		st.ghRepoAmbiguous = true
	}
}

const ghRepoName = "GH_REPO"

// ghRepoWritten notes a write by name whose value the walk does not read: to GH_REPO, to an element of it
// or to a name built at run time, which may be GH_REPO.
func ghRepoWritten(name string, st *state) {
	if base, _, _ := strings.Cut(name, "["); base == ghRepoName || hasDyn(name) {
		st.ghRepoAmbiguous = true
	}
}

// inherit is the state a shell string or wrapped command starts with: st with env folded in.
func inherit(st *state, e *envFx, chdir bool) state {
	inner := *st
	fold(e, &inner)
	if chdir {
		inner.cwd, inner.cwdKnown = "", false
	}
	return inner
}

func (k *walker) assignEnv(assigns []*syntax.Assign) *envFx {
	e := &envFx{}
	for _, as := range assigns {
		if as.Name == nil {
			continue
		}
		value := ""
		if as.Value != nil && as.Array == nil {
			value = k.word(as.Value)
		}
		e.noteAssign(as, value)
	}
	return e
}

func (k *walker) decl(c *syntax.DeclClause, st *state) {
	for _, as := range c.Assigns {
		k.subs(as, st)
	}
	for _, arg := range c.Args {
		k.subs(arg, st)
	}
	env := k.assignEnv(c.Assigns)
	for _, as := range c.Assigns {
		if as.Name != nil && as.Value != nil && as.Array == nil {
			value := k.word(as.Value)
			k.commandVar(as.Name.Value, value, st, env)
			k.hiddenAssign(as.Name.Value, as.Append, value, as.Value, st, env)
			k.noteStartupFile(as.Name.Value, value, st, env)
		} else if as.Name != nil {
			k.hiddenAssign(as.Name.Value, as.Append, "", nil, st, env)
			k.arrayVar(as.Name.Value, as.Array, st, env)
		}
	}
	scoped := &envFx{}
	var words []string
	for _, arg := range c.Args {
		switch {
		case arg.Name == nil:
			word := k.a.unansi(k.word(arg.Value))
			if evaluatesDeclared[c.Variant.Value] && strings.Contains(word, "=") {
				k.subscript(k.a.opaque(word), false, st)
			}
			if strings.IndexByte(word, '[') > 0 {
				k.homeUnseen(word, st, scoped)
				if base, _, _ := strings.Cut(word, "["); base == ghRepoName {
					scoped.ghRepoUnread = true
				}
			}
			if globbed(arg.Value) {
				word = k.a.addDyn(k.slice(arg.Value))
				scoped.cmdVar = true
			}
			if name, value, ok := splitAssignment(word); ok {
				// the parser keeps a quoted `NAME=value` as a plain word, but the shell assigns it.
				scoped.note(name, value)
				scoped.noteAppend(word)
				k.commandVar(name, value, st, scoped)
				k.hiddenWord(word, st, scoped)
				k.noteStartupFile(name, value, st, scoped)
				k.setKnown(name)
				words = append(words, name+"="+value)
				continue
			}
			if hasDyn(word) && strings.Contains(k.a.raw(word), "=") {
				scoped.clear = true
				scoped.cmdVar = true
				k.dynNamedAssignment(word, st, scoped)
			}
			if hasDyn(word) || (c.Variant.Value != "export" && c.Variant.Value != "readonly" && namerefFlag.MatchString(word)) {
				scoped.cmdVar = true
			}
			scoped.ghRepoUnread = scoped.ghRepoUnread || hasDyn(word)
			words = append(words, word)
		case arg.Naked:
			words = append(words, arg.Name.Value)
		default:
			value := ""
			if arg.Value != nil {
				value = k.word(arg.Value)
			}
			scoped.noteAssign(arg, value)
			k.commandVar(arg.Name.Value, value, st, scoped)
			k.hiddenAssign(arg.Name.Value, arg.Append, value, arg.Value, st, scoped)
			k.noteStartupFile(arg.Name.Value, value, st, scoped)
			k.arrayVar(arg.Name.Value, arg.Array, st, scoped)
			k.setKnown(arg.Name.Value)
			words = append(words, arg.Name.Value+"="+value)
		}
	}
	names := func(flag string) bool {
		flagged, runTime := false, false
		for _, x := range words {
			flagged = flagged || x == flag
			runTime = runTime || x == claudeCode || hasDyn(x)
		}
		return flagged && runTime
	}
	unexport := func(flag string) {
		flagged := false
		for _, x := range words {
			flagged = flagged || x == flag
		}
		if flagged {
			for _, x := range words {
				k.homeUnseen(x, st, scoped)
			}
		}
	}
	switch c.Variant.Value {
	case "export":
		scoped.clear = scoped.clear || names("-n")
		unexport("-n")
	case "declare", "typeset", "local":
		k.namerefHome(words, st, scoped)
		scoped.clear = scoped.clear || names("+x")
		unexport("+x")
	}
	fold(env, st)
	fold(scoped, st)
	if declaresLocal(c.Variant.Value, words, k.a.inFunc > 0) {
		st.ghRepoAmbiguous = true
		k.a.ghRepoLocal = true
	}
	if makesReadonly(c.Variant.Value, words) && declaresName(words, false) {
		st.ghRepoReadonly = true
	}
}

// declaresName is true when a word of a declaration names GH_REPO, or with runTime a name built at run time.
func declaresName(words []string, runTime bool) bool {
	for _, w := range words {
		if strings.HasPrefix(w, "-") || strings.HasPrefix(w, "+") {
			continue
		}
		if name := w[:strings.IndexAny(w+"=", "=+[")]; name == ghRepoName || (runTime && hasDyn(name)) {
			return true
		}
	}
	return false
}

// makesReadonly is true for a declaration that makes its names readonly: `readonly`, or an -r option.
func makesReadonly(variant string, words []string) bool {
	switch variant {
	case "readonly":
		return true
	case "declare", "typeset", "local":
		for _, w := range words {
			if !hasDyn(w) && strings.HasPrefix(w, "-") && !strings.HasPrefix(w, "--") && strings.Contains(w, "r") {
				return true
			}
		}
	}
	return false
}

// declaresLocal is true for a declaration that gives GH_REPO, or a name built at run time, a scope of its own:
// `local`, which is no more global outside a function than in one, and `declare` or `typeset` in a function
// without -g. The value it gives is not the one the shell holds after the function returns.
func declaresLocal(variant string, words []string, inFunc bool) bool {
	switch variant {
	case "local":
	case "declare", "typeset":
		if !inFunc {
			return false
		}
		for _, w := range words {
			if !hasDyn(w) && strings.HasPrefix(w, "-") && !strings.HasPrefix(w, "--") && strings.Contains(w, "g") {
				return false
			}
		}
	default:
		return false
	}
	return declaresName(words, true)
}

// markdownBullet is true for a line of the here-document body of a command that takes it as data that
// starts with a lone `*` and goes on: a list item, read like a `-` item, not a command name made of the
// files the glob expands to. In a body a shell may run, or one a text filter such as cat prints, `*`
// stays a glob.
func (k *walker) markdownBullet(args []*syntax.Word) bool {
	if k.a.prose == 0 || !k.a.storedBody || len(args) < 2 || len(args[0].Parts) != 1 {
		return false
	}
	lit, ok := args[0].Parts[0].(*syntax.Lit)
	return ok && lit.Value == "*"
}

func (k *walker) call(c *syntax.CallExpr, s *syntax.Stmt, st *state) bool {
	for _, as := range c.Assigns {
		k.subs(as, st)
	}
	for _, w := range c.Args {
		k.subs(w, st)
	}
	env := k.assignEnv(c.Assigns)
	for _, as := range c.Assigns {
		if as.Name != nil && as.Value != nil && as.Array == nil {
			value := k.word(as.Value)
			k.commandVar(as.Name.Value, value, st, env)
			k.hiddenAssign(as.Name.Value, as.Append, value, as.Value, st, env)
			k.noteStartupFile(as.Name.Value, value, st, env)
		} else if as.Name != nil {
			k.hiddenAssign(as.Name.Value, as.Append, "", nil, st, env)
			k.arrayVar(as.Name.Value, as.Array, st, env)
		}
	}
	if len(c.Args) == 0 {
		fold(env, st)
		for _, as := range c.Assigns {
			if as.Name != nil {
				k.setKnown(as.Name.Value)
			}
		}
		return k.assignsCannotFail(c.Assigns)
	}
	words := k.words(c.Args)
	k.noteArgs(c.Args, words)
	if globbed(c.Args[0]) && !k.markdownBullet(c.Args) {
		words[0] = k.a.addDyn(k.slice(c.Args[0]))
	}
	if k.markGlobs(c.Args, words) && hasDyn(words[0]) {
		giveUp("a command word built at run time followed by a glob that may spell a gh or git word")
	}
	k.markGlobbed(c.Args, words)
	if globReadBuiltins[baseName(words[0])] {
		for index := 1; index < len(words); index++ {
			if globbed(c.Args[index]) && !hasDyn(words[index]) {
				words[index] = k.a.addDyn(k.slice(c.Args[index]))
			}
		}
	}
	k.builtinSubscripts(words, st)
	k.declThroughAWord(c, words, st)
	quoted := make([]bool, len(c.Args))
	for i, w := range c.Args {
		quoted[i] = quotedNode(w)
	}
	head := 0
	if c == k.timeDash {
		words, quoted, head = words[1:], quoted[1:], 1
		if words[0] == "time" || words[0] == "!" || assignPrefix.MatchString(words[0]) {
			k.runWords("", nextCommand, words, nil, env, st)
		}
	}
	k.a.quotedWord = !plainLiteral(c.Args[head])
	pre := *st
	sure := k.simple(words, quoted, env, st, s)
	if callExpansionMayFail(c) {
		*st = merge(pre, *st)
		return false
	}
	return sure && !callGlobMayFail(c)
}

// callGlobMayFail is true for a call with an unquoted word that may expand to a glob pattern: a glob
// character, or a parameter or command substitution whose text may hold one. With failglob set a pattern
// that matches nothing fails the call, and the guard does not read how that option was switched on.
func callGlobMayFail(c *syntax.CallExpr) bool {
	for _, w := range c.Args {
		if wordGlobMayFail(w) {
			return true
		}
	}
	return false
}

// wordGlobMayFail is true for an unquoted word that may expand to a glob pattern (see callGlobMayFail).
func wordGlobMayFail(w *syntax.Word) bool {
	if globbed(w) {
		return true
	}
	for _, part := range w.Parts {
		switch part.(type) {
		case *syntax.ParamExp, *syntax.CmdSubst:
			return true
		}
	}
	return false
}

// callExpansionMayFail is true for a call whose words or prefix assignments hold an expansion bash may
// reject (see expansionMayFail): the call is not run and fails, whichever builtin it names.
func callExpansionMayFail(c *syntax.CallExpr) bool {
	for _, as := range c.Assigns {
		if expansionMayFail(as) {
			return true
		}
	}
	for _, w := range c.Args {
		if expansionMayFail(w) {
			return true
		}
	}
	return false
}

// globReadBuiltins are the builtins whose options and names the guard reads: an unquoted glob in their
// words may expand to a file name that spells an option or a variable, so it counts as built at run time.
var globReadBuiltins = setOf("builtin", "command", "read", "mapfile", "readarray", "getopts", "printf")

// evaluatesDeclared are the declaration builtins that evaluate the subscript of a name they assign.
var evaluatesDeclared = setOf("declare", "typeset", "local")

// declarationBuiltins are the builtins that assign the variables they are given.
var declarationBuiltins = setOf("export", "declare", "typeset", "local", "readonly")

// declThroughAWord reads a declaration the parser takes for an ordinary call: its name quoted or escaped,
// or behind builtin and command (and command's -p and --). The arguments are read as the declaration they are,
// quoted `NAME=value` words included.
func (k *walker) declThroughAWord(c *syntax.CallExpr, words []string, st *state) {
	k.afterCommandWords(words)
	index := 0
	for index < len(words) && !hasDyn(words[index]) && (words[index] == "builtin" || words[index] == "command") {
		start, ran, _ := behindWrapper(words[index:])
		if !ran {
			return
		}
		index += start
	}
	if index+1 >= len(words) || hasDyn(words[index]) || !declarationBuiltins[words[index]] {
		return
	}
	start, end := int(c.Args[index+1].Pos().Offset()), int(c.Args[len(c.Args)-1].End().Offset())
	if start < 0 || start > end || end > len(k.src) {
		giveUp("a declaration whose arguments cannot be read")
	}
	text := words[index] + " " + k.src[start:end]
	k.runParsed(text, st, false)
}

// endsLine is true when a newline that ends a command line lies between two top-level statements: one a
// backslash does not join to the next line, or a comment's. A newline inside a quote, a bracket or a
// compound command belongs to one statement, so it never separates two.
func endsLine(command string, before, after *syntax.Stmt) bool {
	start, end := int(before.End().Offset()), int(after.Pos().Offset())
	if start < 0 || end > len(command) || start > end {
		return false
	}
	gap := command[start:end]
	for index := 0; index < len(gap); index++ {
		switch gap[index] {
		case '\\':
			index++
		case '#':
			return strings.Contains(gap[index:], "\n")
		case '\n':
			return true
		}
	}
	return false
}

// plainLiteral is true for a word written as unquoted, unescaped text, the only kind of command word bash
// looks up in the alias table.
func plainLiteral(w *syntax.Word) bool {
	for _, part := range w.Parts {
		lit, ok := part.(*syntax.Lit)
		if !ok || strings.Contains(lit.Value, "\\") {
			return false
		}
	}
	return true
}
