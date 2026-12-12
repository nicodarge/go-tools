package prreviewguard

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"mvdan.cc/sh/v3/syntax"
)

const (
	maxSteps   = 400000
	maxDepth   = 64
	maxEntries = 128
)

// unreadable is the panic value of a command the guard cannot resolve: a refusal, not a crash.
// heredoc marks a reason that is a whole refusal about a here-document, to be told as it is.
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
	ghRepo    string
	ghRepoSet bool
	piped     bool
	dead      bool
}

const ambiguousRepo = ""

func merge(a, b state) state {
	switch {
	case a.dead:
		return b
	case b.dead:
		return a
	}
	out := a
	out.cwdKnown = a.cwdKnown && b.cwdKnown && a.cwd == b.cwd
	if !out.cwdKnown {
		out.cwd = ""
	}
	out.clear = a.clear || b.clear
	out.gitCfg = a.gitCfg || b.gitCfg
	out.gitAlias = a.gitAlias || b.gitAlias
	out.gitDir = a.gitDir || b.gitDir
	switch {
	case a.ghRepoSet && b.ghRepoSet && a.ghRepo != b.ghRepo:
		out.ghRepo = ambiguousRepo
	case !a.ghRepoSet && b.ghRepoSet:
		out.ghRepo = b.ghRepo
	}
	out.ghRepoSet = a.ghRepoSet || b.ghRepoSet
	return out
}

type entry struct {
	hit      *hit
	cwd      string
	cwdKnown bool
}

type funcDef struct {
	body *syntax.Stmt
	src  string
}

type analysis struct {
	dyn               []string
	ansi              map[int]string
	ansiCut           map[int]bool
	entries           []entry
	keys              map[string]bool
	funcs             map[string]funcDef
	aliases           map[string]string
	expanding         map[string]bool
	file              *syntax.File
	deadline          time.Time
	pushMentioned     bool
	prCreateMentioned bool
	ghRepoMentioned   bool
	cdpath            bool
	physical          bool
	home              string
	steps             int
	depth             int
	prose             int
	dataBody          bool
	shadowed          bool
	constVars         map[string]string
	known             map[string]string
	parents           map[syntax.Node]syntax.Node
	census            *census
	configPairs       map[string]*configPair
	configExpanded    bool
	globText          map[string]bool
	oneWord           map[string]bool
}

func entryKey(h *hit, cwd string, known bool) string {
	return fmt.Sprintf("%s|%q|%s|%s|%s|%v|%v|%s|%v|%v|%q|%v", h.action, h.argv, h.repo, h.head, h.target, h.headSet, h.api,
		h.reason, h.envRepo, h.ours, cwd, known)
}

func (a *analysis) add(h *hit, cwd string, known bool) {
	key := entryKey(h, cwd, known)
	if a.keys[key] {
		return
	}
	a.keys[key] = true
	if len(a.entries) >= maxEntries {
		giveUp("too many calls to judge (more than %d)", maxEntries)
	}
	a.entries = append(a.entries, entry{hit: h, cwd: cwd, cwdKnown: known})
}

type walker struct {
	a    *analysis
	src  string
	root bool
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
	if !time.Now().Before(deadline) {
		giveUp("%s", errDeadline)
	}
	type parsed struct {
		file *syntax.File
		err  error
	}
	done := make(chan parsed, 1)
	go func() {
		defer func() {
			if recovered := recover(); recovered != nil {
				done <- parsed{err: fmt.Errorf("the parser failed (%v)", recovered)}
			}
		}()
		file, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(text), "")
		if err == nil {
			err = misreadHeredoc(file, text)
		}
		done <- parsed{file, err}
	}()
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	select {
	case result := <-done:
		return result.file, result.err
	case <-timer.C:
		giveUp("%s", errDeadline)
	}
	return nil, nil
}

func (a *analysis) parse(text string) *syntax.File {
	file, err := parseShell(text, a.deadline)
	if err != nil {
		giveUp("the command does not parse (%v)", err)
	}
	return file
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
	k.nested(raw).stmtList(k.a.parse(raw).Stmts, st)
}

// script reads text as a script run by a child shell: nothing it does reaches the caller's state.
func (k *walker) script(text string, st state) {
	k.runScript(text, &st)
}

func (k *walker) stmtList(list []*syntax.Stmt, st *state) {
	for _, s := range list {
		k.stmt(s, st)
	}
}

// subs walks node for command and process substitutions, which run in a subshell started from st.
func (k *walker) subs(node syntax.Node, st *state) {
	if node == nil {
		return
	}
	syntax.Walk(node, func(n syntax.Node) bool {
		switch x := n.(type) {
		case *syntax.CmdSubst:
			inner := *st
			inner.piped = false
			k.stmtList(x.Stmts, &inner)
			return false
		case *syntax.ProcSubst:
			inner := *st
			inner.piped = false
			k.stmtList(x.Stmts, &inner)
			return false
		case *syntax.ParamExp:
			k.paramAssigns(x)
		case *syntax.Stmt:
			return false
		}
		return true
	})
}

// stmt reads one statement, updating st as the shell would; it reports a command that cannot fail.
func (k *walker) stmt(s *syntax.Stmt, st *state) bool {
	k.tick()
	if s.Background || s.Coprocess {
		inner := *st
		k.inner(s, &inner)
		return false
	}
	return k.inner(s, st)
}

func (k *walker) inner(s *syntax.Stmt, st *state) bool {
	for _, r := range s.Redirs {
		k.subs(r, st)
	}
	k.stdinBodies(s, st)
	if s.Cmd == nil {
		return true
	}
	sure := k.command(s, st)
	return sure && !s.Negated
}

func (k *walker) command(s *syntax.Stmt, st *state) bool {
	switch c := s.Cmd.(type) {
	case *syntax.CallExpr:
		return k.call(c, s, st)
	case *syntax.DeclClause:
		k.decl(c, st)
		return true
	case *syntax.Subshell:
		inner := *st
		k.stmtList(c.Stmts, &inner)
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
			return k.stmt(c.Stmt, st)
		}
	case *syntax.CoprocClause:
		if c.Name != nil {
			k.subs(c.Name, st)
		}
		inner := *st
		k.stmt(c.Stmt, &inner)
	case *syntax.TestDecl:
		inner := *st
		k.stmt(c.Body, &inner)
	default:
		k.subs(s.Cmd, st)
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
		k.stmt(b.X, &left)
		right := *st
		right.piped = true
		k.stmt(b.Y, &right)
		return false
	}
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
	start := *st
	pass := func(from state) (afterCond, afterBody state) {
		cond := from
		k.stmtList(c.Cond, &cond)
		body := cond
		k.stmtList(c.Do, &body)
		return cond, body
	}
	c1, b1 := pass(start)
	c2, _ := pass(merge(start, b1))
	*st = merge(c1, c2)
}

func (k *walker) forClause(c *syntax.ForClause, st *state) {
	if loop, ok := c.Loop.(*syntax.WordIter); ok && loop.Name != nil {
		k.configWritten(loop.Name.Value, st, &envFx{})
	}
	k.subs(c.Loop, st)
	if loop, ok := c.Loop.(*syntax.WordIter); ok && loop.Name != nil && loop.Name.Value == claudeCode {
		st.clear = true
	}
	start := *st
	body := start
	k.stmtList(c.Do, &body)
	again := merge(start, body)
	second := again
	k.stmtList(c.Do, &second)
	*st = merge(again, second)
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
	k.a.funcs[name] = funcDef{body: c.Body, src: k.src}
	inner := *st
	k.stmt(c.Body, &inner)
}

// callFuncWith calls a function with the assignments in front of the call in effect: they last for the
// call. The flags they set stay on the state afterwards, since they cannot be told from what the function
// set itself; that can refuse a later push the assignment never reached. GH_REPO is restored to its value
// before the call, as bash restores a variable the prefix set, only for a function that cannot do anything
// else to it (ghRepoRestorable); any other function is refused as unreadable beside a pull request.
func (k *walker) callFuncWith(def funcDef, env *envFx, st *state) {
	before := *st
	fold(env, st)
	k.callFunc(def, st)
	if env.ghRepoSet {
		if k.a.prCreateMentioned && !k.ghRepoRestorable(def) {
			giveUp("a function that may leave GH_REPO other than the value it had before a call that sets GH_REPO")
		}
		st.ghRepo, st.ghRepoSet = before.ghRepo, before.ghRepoSet
	}
}

var ghRepoPlain = regexp.MustCompile(`^[A-Za-z0-9_./:@%+,=-]+$`)

// ghRepoLiteral returns the text of a word that is one literal, bare or in quotes, of letters, digits and
// `_ . / : @ % + , = -`, and "" for any other word.
func ghRepoLiteral(w *syntax.Word) string {
	if w == nil || len(w.Parts) != 1 {
		return ""
	}
	text := ""
	switch p := w.Parts[0].(type) {
	case *syntax.Lit:
		text = p.Value
	case *syntax.SglQuoted:
		if !p.Dollar {
			text = p.Value
		}
	case *syntax.DblQuoted:
		if len(p.Parts) == 1 {
			if lit, ok := p.Parts[0].(*syntax.Lit); ok {
				text = lit.Value
			}
		}
	}
	if !ghRepoPlain.MatchString(text) {
		return ""
	}
	return text
}

// ghRepoAssigners are the builtins that may write a variable by name.
var ghRepoAssigners = setOf("unset", "local", "declare", "typeset", "readonly", "read", "mapfile", "readarray", "getopts",
	"printf", "eval", "source", ".", "trap", "builtin", "command", "exec", "let", "alias", "unalias", "set", "shift", "wait",
	"hash", "enable", "export", "coproc")

// ghRepoRestorable is true only for a function whose whole body is a list of statements that cannot leave
// GH_REPO other than bash restores it after a call that set it: `GH_REPO=<literal>`, `export GH_REPO=<literal>`,
// `export GH_REPO`, other plain assignments and exports, and ordinary commands whose every word is a plain
// literal that does not name GH_REPO, is not a function or an alias and is not a builtin that writes a variable.
// Anything else (a call to a function, a compound command, a redirection, a word with a quote, an escape, a
// glob or an expansion in it) is not.
func (k *walker) ghRepoRestorable(def funcDef) bool {
	stmts := []*syntax.Stmt{def.body}
	if block, ok := def.body.Cmd.(*syntax.Block); ok && len(def.body.Redirs) == 0 {
		stmts = block.Stmts
	}
	for _, s := range stmts {
		if s.Negated || s.Background || s.Coprocess || len(s.Redirs) > 0 {
			return false
		}
		switch c := s.Cmd.(type) {
		case *syntax.CallExpr:
			if !ghRepoPlainAssigns(c.Assigns) {
				return false
			}
			for index, arg := range c.Args {
				text := ghRepoLiteral(arg)
				if text == "" || strings.Contains(text, "GH_REPO") {
					return false
				}
				if index > 0 {
					continue
				}
				_, isFunc := k.a.funcs[text]
				_, isAlias := k.a.aliases[text]
				if isFunc || isAlias || ghRepoAssigners[text] {
					return false
				}
			}
		case *syntax.DeclClause:
			if c.Variant.Value != "export" || !ghRepoPlainAssigns(c.Args) {
				return false
			}
			for _, as := range c.Args {
				if as.Name == nil {
					return false
				}
			}
		default:
			return false
		}
	}
	return true
}

func ghRepoPlainAssigns(assigns []*syntax.Assign) bool {
	for _, as := range assigns {
		if as.Array != nil || as.Index != nil || as.Append {
			return false
		}
		if as.Value != nil && ghRepoLiteral(as.Value) == "" {
			return false
		}
	}
	return true
}

func (k *walker) callFunc(def funcDef, st *state) {
	k.a.depth++
	defer func() { k.a.depth-- }()
	if k.a.depth > maxDepth {
		giveUp("shell functions nested too deeply")
	}
	nk := k.nested(def.src)
	nk.stmt(def.body, st)
}

const claudeCode = "CLAUDECODE"

type envFx struct {
	clear     bool
	gitCfg    bool
	gitAlias  bool
	gitDir    bool
	ghRepo    string
	ghRepoSet bool
}

func (e *envFx) note(name, value string) {
	name = strings.TrimSuffix(name, "+")
	switch {
	case name == claudeCode:
		if value == "" || hasDyn(value) {
			e.clear = true
		}
	case name == "GH_REPO":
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
	st.gitCfg = st.gitCfg || e.gitCfg
	st.gitAlias = st.gitAlias || e.gitAlias
	st.gitDir = st.gitDir || e.gitDir
	if e.ghRepoSet {
		st.ghRepo, st.ghRepoSet = e.ghRepo, true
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
		e.note(as.Name.Value, value)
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
			k.commandVar(as.Name.Value, k.word(as.Value), st, env)
		}
	}
	scoped := &envFx{}
	var words []string
	for _, arg := range c.Args {
		switch {
		case arg.Name == nil:
			word := k.word(arg.Value)
			if name, value, ok := splitAssignment(word); ok {
				// the parser keeps a quoted `NAME=value` as a plain word, but the shell assigns it.
				scoped.note(name, value)
				k.commandVar(name, value, st, scoped)
				k.setKnown(name)
				words = append(words, name+"="+value)
				continue
			}
			if (globbed(arg.Value) || k.dynDeclaredName(word)) && k.mentionsPushOrPR() {
				giveUp("a declaration operand built at run time or with a glob, which may name a GIT_CONFIG_* variable")
			}
			if hasDyn(word) && strings.Contains(k.a.raw(word), "=") {
				scoped.clear = true
				k.dynNamedAssignment(word, st, scoped)
			}
			words = append(words, word)
		case arg.Naked:
			words = append(words, arg.Name.Value)
		default:
			value := ""
			if arg.Value != nil {
				value = k.word(arg.Value)
			}
			scoped.note(arg.Name.Value, value)
			k.commandVar(arg.Name.Value, value, st, scoped)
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
	switch c.Variant.Value {
	case "export":
		scoped.clear = scoped.clear || names("-n")
	case "declare", "typeset", "local":
		scoped.clear = scoped.clear || names("+x")
	}
	fold(env, st)
	fold(scoped, st)
}

// markdownBullet is true for a line of the here-document body of a command that takes it as data that
// starts with a lone `*` and goes on: a list item, read like a `-` item, not a command name made of the
// files the glob expands to. In a body a shell may run, `*` stays a glob.
func (k *walker) markdownBullet(args []*syntax.Word) bool {
	if k.a.prose == 0 || !k.a.dataBody || len(args) < 2 || len(args[0].Parts) != 1 {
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
			k.commandVar(as.Name.Value, k.word(as.Value), st, env)
		}
	}
	if len(c.Args) == 0 {
		fold(env, st)
		for _, as := range c.Assigns {
			if as.Name != nil {
				k.setKnown(as.Name.Value)
			}
		}
		return true
	}
	words := k.words(c.Args)
	k.noteArgs(c.Args, words)
	if globbed(c.Args[0]) && !k.markdownBullet(c.Args) {
		words[0] = k.a.addDyn(k.slice(c.Args[0]))
	}
	k.declThroughAWord(c, words, st)
	return k.simple(words, env, st, s)
}

// declarationBuiltins are the builtins that assign the variables they are given.
var declarationBuiltins = setOf("export", "declare", "typeset", "local", "readonly")

// declThroughAWord reads a declaration the parser takes for an ordinary call: its name quoted or escaped,
// or behind builtin and command (and command's -p). The arguments are read as the declaration they are,
// quoted `NAME=value` words included.
func (k *walker) declThroughAWord(c *syntax.CallExpr, words []string, st *state) {
	index := k.afterCommandWords(words)
	if index+1 >= len(words) || hasDyn(words[index]) || !declarationBuiltins[words[index]] {
		return
	}
	start, end := int(c.Args[index+1].Pos().Offset()), int(c.Args[len(c.Args)-1].End().Offset())
	if start < 0 || start > end || end > len(k.src) {
		giveUp("a declaration whose arguments cannot be read")
	}
	text := words[index] + " " + k.src[start:end]
	k.nested(text).stmtList(k.a.parse(text).Stmts, st)
}
