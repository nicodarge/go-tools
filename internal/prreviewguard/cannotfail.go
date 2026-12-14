package prreviewguard

import (
	"regexp"
	"slices"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// A builtin that fails stops the `&&` chain it ends: what follows it, a cd included, does not run, and the
// directory stays. Each function below is true only for a call that bash accepts whatever the shell's state
// is; any other call is read as one that may fail.

var (
	aliasName     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	unsetName     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	decimalNumber = regexp.MustCompile(`^(?:0|[1-9][0-9]*)$`)
	signalName    = regexp.MustCompile(`(?i)^(?:(?:SIG)?(?:HUP|INT|QUIT|ILL|TRAP|ABRT|BUS|FPE|USR1|SEGV|USR2|PIPE|ALRM|TERM|CHLD|CONT|TSTP|TTIN|TTOU|URG|XCPU|XFSZ|VTALRM|PROF|WINCH|IO|PWR|SYS)|EXIT|ERR|DEBUG|RETURN|[0-9]|[12][0-9]|3[01])$`)
	setFlags      = regexp.MustCompile(`^[-+][abefhkmnptuvxBCEHPT]+$`)
	readonlyWords = mustGated(`(?i)\breadonly\b|\b(?:declare|typeset|local)\b[^\n;&|]*(?:[ \t]-[a-zA-Z]*[rn]|[$\x60])`)

	// declOptions are the options of declare and typeset that cannot make the call fail: an exported
	// variable, a global one. `-a` is not one: it fails for a name declared associative, and for the name
	// of an entry of BASH_ALIASES or BASH_CMDS, which bash does not let become an array.
	declOptions = regexp.MustCompile(`^-[xg]+$`)
)

// readonlyNames are the variables bash sets read-only itself: unset fails on them.
var readonlyNames = setOf("BASHOPTS", "BASH_VERSINFO", "EUID", "PPID", "SHELLOPTS", "UID")

// specialArrays are the arrays bash maintains itself, which every array the manual lists as a shell variable
// is: a compound assignment to one of them (`FUNCNAME=(1 2)`, `GROUPS+=(1)`) is not one that cannot fail.
var specialArrays = setOf("BASH_ALIASES", "BASH_ARGC", "BASH_ARGV", "BASH_CMDS", "BASH_LINENO", "BASH_REMATCH",
	"BASH_SOURCE", "BASH_VERSINFO", "COMPREPLY", "COMP_WORDS", "DIRSTACK", "FUNCNAME", "GROUPS", "PIPESTATUS")

var shoptNames = setOf("autocd", "cdable_vars", "cdspell", "checkhash", "checkjobs", "checkwinsize", "cmdhist",
	"complete_fullquote", "direxpand", "dirspell", "dotglob", "execfail", "expand_aliases", "extdebug", "extglob",
	"extquote", "failglob", "force_fignore", "globstar", "gnu_errfmt", "histappend", "histreedit", "histverify",
	"hostcomplete", "huponexit", "interactive_comments", "lithist", "mailwarn", "no_empty_cmd_completion",
	"nocaseglob", "nocasematch", "nullglob", "progcomp", "promptvars", "shift_verbose", "sourcepath", "xpg_echo")

var setOptionNames = setOf("allexport", "braceexpand", "emacs", "errexit", "errtrace", "functrace", "hashall",
	"histexpand", "history", "ignoreeof", "keyword", "monitor", "noclobber", "noexec", "noglob", "notify",
	"nounset", "onecmd", "physical", "pipefail", "posix", "privileged", "verbose", "vi", "xtrace")

// aliasCannotFail is true for `alias`, `alias -p` and `alias name=value` with a plain name: `alias name`
// fails for a name that is not defined, and a name with a character the shell reads (a slash, a blank, a
// quote) is refused.
func aliasCannotFail(args []string) bool {
	for _, w := range args {
		if w == "-p" {
			continue
		}
		name, _, ok := strings.Cut(w, "=")
		if hasDyn(w) || !ok || !aliasName.MatchString(name) {
			return false
		}
	}
	return true
}

// shoptCannotFail is true for `shopt -s` and `shopt -u` followed by option names every bash has: an
// unknown name, a query (-q), a bundle or a name built at run time may fail.
func shoptCannotFail(args []string) bool {
	if len(args) == 0 {
		return true
	}
	if args[0] != "-s" && args[0] != "-u" {
		return false
	}
	for _, w := range args[1:] {
		if hasDyn(w) || !shoptNames[w] {
			return false
		}
	}
	return true
}

// shoptUnsetsAliases is true for a shopt that may switch expand_aliases off: an option word that holds a
// u (-u, -uq, -qu, -pu), or one built at run time, before or after `--`, with expand_aliases among the
// operands or an operand built at run time or by a glob.
func shoptUnsetsAliases(args []string) bool {
	unsets, operands := false, false
	options := true
	for _, w := range args {
		switch {
		case options && w == "--":
			options = false
		case options && strings.HasPrefix(w, "-") && len(w) > 1:
			if hasDyn(w) || strings.Contains(w, "u") {
				unsets = true
			}
		default:
			options = false
			if w == "expand_aliases" || hasDyn(w) || strings.ContainsAny(w, "*?[") {
				operands = true
			}
		}
	}
	return unsets && operands
}

// setCannotFail is true for `set` with option letters and -o names bash accepts, or with a list of
// positional parameters after them.
func setCannotFail(args []string) bool {
	for index := 0; index < len(args); index++ {
		w := args[index]
		switch {
		case hasDyn(w):
			return false
		case w == "--":
			return true
		case w == "-o" || w == "+o":
			if index+1 < len(args) && setOptionNames[args[index+1]] {
				index++
				continue
			}
			if index+1 < len(args) && !strings.HasPrefix(args[index+1], "-") && !strings.HasPrefix(args[index+1], "+") {
				return false
			}
		case w == "-" || w == "+":
		case setFlags.MatchString(w):
		case strings.HasPrefix(w, "-") || strings.HasPrefix(w, "+"):
			return false
		default:
			return true
		}
	}
	return true
}

// trapCannotFail is true for `trap` with an action and signal names bash knows, `trap -p` and `trap -l`.
func trapCannotFail(args []string) bool {
	var words []string
	for _, w := range args {
		if w != "--" {
			words = append(words, w)
		}
	}
	for _, w := range words {
		if strings.HasPrefix(w, "-") && w != "-p" && w != "-l" {
			return false
		}
	}
	if len(words) == 0 || words[0] == "-l" {
		return true
	}
	signals := words[1:]
	if words[0] == "-p" && len(signals) == 0 {
		return true
	}
	if len(signals) == 0 {
		return false
	}
	for _, w := range signals {
		if hasDyn(w) || !signalName.MatchString(w) {
			return false
		}
	}
	return true
}

// unsetFunctions notes the functions an unset may remove: the names after -f, and without -v or -n the
// names that are no variable (bash then unsets the function), which the guard cannot tell. A call of
// one of them is read as one that may not run (see funcDef.maybe). An option or a name built at run time
// may name any function.
func (k *walker) unsetFunctions(args []string) {
	variables, options := false, true
	for _, w := range args {
		switch {
		case options && w == "--":
			options = false
		case options && strings.HasPrefix(w, "-") && len(w) > 1:
			if hasDyn(w) {
				k.removeFunction("")
				continue
			}
			for _, flag := range w[1:] {
				switch flag {
				case 'f':
					variables = false
				case 'v', 'n':
					variables = true
				}
			}
		default:
			options = false
			if !variables {
				k.removeFunction(w)
			}
		}
	}
}

// removeFunction marks the function name as one that may not exist any more, or every function for a name
// built at run time.
func (k *walker) removeFunction(name string) {
	for known, defs := range k.a.funcs {
		if name == "" || hasDyn(name) || known == name {
			for index := range defs {
				defs[index].maybe = true
			}
		}
	}
}

// unsetCannotFail is true for `unset` of plain names none of which the command makes read-only: unset
// fails on a read-only variable.
func (k *walker) unsetCannotFail(args []string) bool {
	if k.a.readonlyMention {
		return false
	}
	for _, w := range args {
		if w == "-v" {
			continue
		}
		if hasDyn(w) || !unsetName.MatchString(w) || readonlyNames[w] {
			return false
		}
	}
	return true
}

// redirectsMayFail is true for a statement with a redirection that can fail: any but one to /dev/null and a
// here-document or here-string whose text holds no expansion bash may reject, so `: >/nonexistent/x && cd R`
// does not run the cd and neither does `: <<< $((1/0)) && cd R`. A duplication (`2>&1`, `>&3`) fails when
// its descriptor is not open, and the guard does not read which ones are.
func redirectsMayFail(s *syntax.Stmt) bool {
	for _, r := range s.Redirs {
		switch r.Op {
		case syntax.Hdoc, syntax.DashHdoc:
			if r.Hdoc != nil && expansionMayFail(r.Hdoc) {
				return true
			}
			continue
		case syntax.WordHdoc:
			if r.Word != nil && expansionMayFail(r.Word) {
				return true
			}
			continue
		}
		if r.Word == nil || r.Word.Lit() != "/dev/null" {
			return true
		}
	}
	return false
}

// declCannotFail is true for export, declare and typeset given only plain names, valued or not, and for
// declare and typeset the options of declOptions: any other option, a name that is not valid, a name bash
// sets read-only, a subscript, an expansion bash may reject, any name when the command makes something
// read-only, and a call a function or an alias may replace can make them fail. local fails outside a
// function and readonly on a second value.
func (k *walker) declCannotFail(c *syntax.DeclClause) bool {
	switch c.Variant.Value {
	case "export", "declare", "typeset":
	default:
		return false
	}
	if k.a.readonlyMention || k.a.aliasDead || k.a.shadowNames[c.Variant.Value] || k.aliasedAmong([]string{c.Variant.Value}, false) {
		return false
	}
	for _, assign := range c.Assigns {
		if expansionMayFail(assign) {
			return false
		}
	}
	for _, arg := range c.Args {
		if arg.Name == nil {
			if c.Variant.Value != "export" && arg.Value != nil && declOptions.MatchString(arg.Value.Lit()) {
				continue
			}
			return false
		}
		if arg.Array != nil || arg.Index != nil || !unsetName.MatchString(arg.Name.Value) || readonlyNames[arg.Name.Value] || expansionMayFail(arg) {
			return false
		}
	}
	return true
}

// assignsCannotFail is true for assignments with no substitution, whose status the last one gives, and no
// expansion bash may reject, to names that are not read-only. A compound array assignment is not one: its
// elements are globbed, and failglob fails it.
func (k *walker) assignsCannotFail(assigns []*syntax.Assign) bool {
	if k.a.readonlyMention {
		return false
	}
	for _, as := range assigns {
		if as.Name == nil || as.Index != nil || as.Array != nil || readonlyNames[as.Name.Value] || expansionMayFail(as) {
			return false
		}
		sub := false
		syntax.Walk(as, func(n syntax.Node) bool {
			switch n.(type) {
			case *syntax.CmdSubst, *syntax.ProcSubst:
				sub = true
			}
			return !sub
		})
		if sub {
			return false
		}
	}
	return true
}

// plainDecimal is true for an arithmetic expression that is one decimal number, which bash always accepts
// (`$((1))`); `$((09))` is a bad octal number.
func plainDecimal(expr syntax.ArithmExpr) bool {
	w, ok := expr.(*syntax.Word)
	if !ok || len(w.Parts) != 1 {
		return false
	}
	lit, ok := w.Parts[0].(*syntax.Lit)
	return ok && decimalNumber.MatchString(lit.Value)
}

// expansionMayFail is true for a node with an expansion bash may reject, which fails the command: an
// arithmetic expansion (`$((1/0))`, `$[1/0]`, but not a plain decimal number), a subscript or a slice, which
// are arithmetic, an indirect expansion, `${x:?}`, and a default assignment of any name (`${x:=y}`,
// `${x=y}`), which fails on a positional or special parameter and on a read-only name, and the guard does
// not tell them apart. A command substitution is not looked into: it runs in a subshell, and its failure
// is its status.
func expansionMayFail(node syntax.Node) bool {
	fails := false
	syntax.Walk(node, func(n syntax.Node) bool {
		switch x := n.(type) {
		case *syntax.CmdSubst, *syntax.ProcSubst:
			return false
		case *syntax.ArithmExp:
			if !plainDecimal(x.X) {
				fails = true
			}
		case *syntax.ParamExp:
			if x.Index != nil || x.Slice != nil || x.Excl || (x.Exp != nil && failsOnExpand(x.Exp.Op)) {
				fails = true
			}
		}
		return !fails
	})
	return fails
}

// failsOnExpand is true for the parameter expansion operators that can make the expansion itself fail: the
// error operators (`${x:?}`, `${x?}`) and the default assignments (`${x:=y}`, `${x=y}`).
func failsOnExpand(op syntax.ParExpOperator) bool {
	switch op {
	case syntax.ErrorUnset, syntax.ErrorUnsetOrNull, syntax.AssignUnset, syntax.AssignUnsetOrNull:
		return true
	default:
		return false
	}
}

// discardingBuiltins are the builtins that evaluate their words or their input as arithmetic or as an array
// subscript (`read 'a[1/0]'`, `let 'a[1/0]=1'`), or expand a word list as a here-document body does
// (`compgen -W '$((1/0))'`), which abandons the line when it fails.
var discardingBuiltins = setOf("let", "read", "mapfile", "readarray", "getopts", "compgen")

// discardsLine is true for a statement that may make bash abandon the rest of the command line, so a `cd`
// after it on the line, in the same block or in the same function body does not run. It is an allowlist: a
// statement cannot do it only when it is a call, an assignment, a declaration, a `for` or a `case` whose words
// and values hold nothing but literal text and plain parameter expansions (see plainText), with no `let`,
// `read`, `mapfile`, `readarray`, `getopts`, `compgen`, `printf -v`, `[[ ]]`, `(( ))` or subscript in it, and no integer
// attribute or read-only name anywhere in the command for an assignment or declaration; every other
// statement may. The compound commands that only hold statements (a block, a subshell, an `if`, a `while`,
// a pipeline, a list, a function definition) do not, since the statements in them are read one by one. A
// redirection that fails to open does not discard the line, and neither does a statement that runs in a
// child: a background command, and the stages of a pipeline, which binary reads apart.
func (k *walker) discardsLine(s *syntax.Stmt) bool {
	if s.Background || s.Coprocess {
		return false
	}
	for _, r := range s.Redirs {
		if !plainRedirect(r) {
			return true
		}
	}
	switch c := s.Cmd.(type) {
	case nil, *syntax.Block, *syntax.Subshell, *syntax.IfClause, *syntax.WhileClause, *syntax.BinaryCmd,
		*syntax.FuncDecl, *syntax.TimeClause, *syntax.CoprocClause, *syntax.TestDecl:
		return false
	case *syntax.CallExpr:
		return !k.plainCall(c)
	case *syntax.DeclClause:
		return !k.plainDecl(c)
	case *syntax.ForClause:
		return !plainFor(c)
	case *syntax.CaseClause:
		return !plainText(c.Word, true) || !plainPatterns(c)
	case *syntax.ArithmCmd:
		return !plainDecimal(c.X)
	case *syntax.LetClause:
		for _, expr := range c.Exprs {
			if !plainDecimal(expr) {
				return true
			}
		}
		return false
	}
	return true
}

// plainCall is true for a call that cannot make bash abandon its line: its prefix assignments are plain (see
// plainAssigns), and its words are (see plainWords).
func (k *walker) plainCall(c *syntax.CallExpr) bool {
	if !k.plainAssigns(c.Assigns, len(c.Args) == 0) {
		return false
	}
	return len(c.Args) == 0 || plainWords(c.Args)
}

// plainAssigns is true for assignments that bash cannot refuse. An integer variable evaluates what it is
// assigned as an expression (`declare -i x; x=1/0`), so any mention of the `-i` attribute in the command
// makes every assignment one that may fail. An assignment alone, whose failure abandons the line, may also
// meet a read-only name, which a name reference can hide, so any mention of `readonly` or of an option that
// may be `-r` or `-n` makes it one that may fail.
func (k *walker) plainAssigns(assigns []*syntax.Assign, alone bool) bool {
	if len(assigns) == 0 {
		return true
	}
	if k.a.integerMentioned || (alone && k.a.readonlyMention) {
		return false
	}
	for _, as := range assigns {
		if !plainAssign(as) {
			return false
		}
	}
	return true
}

// plainAssign is true for an assignment to a name bash does not set read-only itself, with no subscript on
// the name or in an element, and a value that is plain text; an element of an array is globbed, so it is read
// as a word of a call.
func plainAssign(as *syntax.Assign) bool {
	if as.Name == nil || as.Index != nil || readonlyNames[as.Name.Value] {
		return false
	}
	if as.Array != nil {
		if specialArrays[as.Name.Value] {
			return false
		}
		for _, elem := range as.Array.Elems {
			if elem.Index != nil || elem.Value == nil || !plainText(elem.Value, false) {
				return false
			}
		}
		return true
	}
	return as.Value == nil || plainText(as.Value, true)
}

// optionWord is true for a word that starts with a dash and holds more.
func optionWord(w *syntax.Word) bool {
	text, isLiteral := literalWord(w)
	return !isLiteral || (len(text) > 1 && text[0] == '-')
}

// plainWords is true for the words of a call that cannot make bash abandon its line. The command word is
// written out, so it is known which builtin runs; `builtin` and `command` are read through to the word they
// run. `[` and `test` are plain by plainTest; `printf` when it is not given `-v` or an option built at run time;
// `unset`, and `wait` given an option (`-p` names a variable), when none of their words is built at run time
// or holds a `[`, since a subscript is evaluated as arithmetic (`unset 'a[1/0]'`, `wait -p 'a[1/0]'`).
func plainWords(words []*syntax.Word) bool {
	name, literal := literalWord(words[0])
	if !literal {
		return false
	}
	args := words[1:]
	switch name {
	case "builtin", "command":
		for len(args) > 0 {
			option, isLiteral := literalWord(args[0])
			if !isLiteral || !strings.HasPrefix(option, "-") {
				break
			}
			args = args[1:]
		}
		return len(args) == 0 || plainWords(args)
	case "[", "test":
		return plainTest(name, args)
	case "printf":
		if len(args) > 0 {
			format, isLiteral := literalWord(args[0])
			if !isLiteral || strings.HasPrefix(format, "-") {
				return false
			}
		}
	case "unset", "wait":
		if name == "unset" || slices.ContainsFunc(args, optionWord) {
			for _, w := range args {
				if text, isLiteral := literalWord(w); !isLiteral || strings.Contains(text, "[") {
					return false
				}
			}
		}
	default:
		if discardingBuiltins[name] {
			return false
		}
	}
	for _, w := range args {
		if !plainText(w, false) {
			return false
		}
	}
	return true
}

// testUnary are the unary operators of `[` and `test` that read their operand as a string or a path name
// and never as a variable name or an expression (`-v` and `-R` do).
var testUnary = setOf("-b", "-c", "-d", "-e", "-f", "-g", "-G", "-h", "-k", "-L", "-n", "-N", "-O", "-p", "-r", "-s",
	"-S", "-u", "-w", "-x", "-z")

// plainTest is true for the words of `[` or `test` that cannot make bash abandon its line: every word is
// literal text that is not a glob, holds no `[` and is not `-v` or `-R`; or a unary operator of testUnary
// given one operand that is plain text, a quoted `$name` included (`[ -z "$x" ]`, `[ -d "$d" ]`): bash
// does not evaluate what the operand holds, and an unset one is an error only under `set -u`, which ends a
// non-interactive shell. A parameter is not plain anywhere else, as in `[ "$a" "$b" ]` it may hold `-v`.
func plainTest(name string, args []*syntax.Word) bool {
	if name == "[" && len(args) > 0 {
		if closing, isLiteral := literalWord(args[len(args)-1]); isLiteral && closing == "]" {
			args = args[:len(args)-1]
		}
	}
	if len(args) == 2 {
		operator, isLiteral := literalWord(args[0])
		_, literalOperand := literalWord(args[1])
		if isLiteral && testUnary[operator] && !literalOperand && plainText(args[1], false) {
			return true
		}
	}
	for _, w := range args {
		text, isLiteral := literalWord(w)
		if !isLiteral || globbed(w) || strings.Contains(text, "[") || text == "-v" || text == "-R" {
			return false
		}
	}
	return true
}

// plainDecl is true for a declaration whose plain names and values bash cannot refuse (see plainAssigns); a
// declaration is read as one that may fail when the command mentions an integer or a read-only variable.
func (k *walker) plainDecl(c *syntax.DeclClause) bool {
	if k.a.integerMentioned || k.a.readonlyMention || !k.plainAssigns(c.Assigns, false) {
		return false
	}
	for _, arg := range c.Args {
		switch {
		case arg.Name != nil:
			if !plainAssign(arg) {
				return false
			}
		case arg.Value == nil:
			return false
		default:
			if text, literal := literalWord(arg.Value); !literal || globbed(arg.Value) || strings.Contains(text, "[") {
				return false
			}
		}
	}
	return true
}

// plainFor is true for a `for` whose list is plain, or whose header holds nothing but decimal numbers: a
// variable in an arithmetic header may hold an expression.
func plainFor(c *syntax.ForClause) bool {
	switch loop := c.Loop.(type) {
	case *syntax.WordIter:
		for _, w := range loop.Items {
			if !plainText(w, false) {
				return false
			}
		}
		return true
	case *syntax.CStyleLoop:
		return plainArithmetic(loop.Init) && plainArithmetic(loop.Cond) && plainArithmetic(loop.Post)
	}
	return false
}

// plainArithmetic is true for an omitted arithmetic expression and for a decimal number.
func plainArithmetic(expr syntax.ArithmExpr) bool {
	return expr == nil || plainDecimal(expr)
}

// plainPatterns is true for a `case` whose patterns are plain text.
func plainPatterns(c *syntax.CaseClause) bool {
	for _, item := range c.Items {
		for _, pattern := range item.Patterns {
			if !plainText(pattern, true) {
				return false
			}
		}
	}
	return true
}

// plainRedirect is true for a redirection whose words bash cannot make abandon the line over: a target that
// is plain text (a glob or a field split in it is an error), and a here-document or here-string with no
// expansion that may fail. A redirection that fails to open is not one.
func plainRedirect(r *syntax.Redirect) bool {
	switch r.Op {
	case syntax.Hdoc, syntax.DashHdoc:
		return r.Hdoc == nil || plainText(r.Hdoc, true)
	case syntax.WordHdoc:
		return r.Word == nil || plainText(r.Word, true)
	}
	return r.Word == nil || plainText(r.Word, false)
}

// plainText is true for a word made only of literal text, quotes, a decimal arithmetic expansion
// (`$((1))`) and plain parameter expansions (see plainParam), none of which bash can reject. Where the word
// is expanded as a call word or an element of an array (expanded is false) it is also split and globbed, so
// it holds no unquoted glob character, parameter expansion or command substitution; a value, a here-document
// and a `case` word (expanded is true) are not, so a command substitution is plain there too. A command
// substitution in double quotes is plain anywhere: its failure is its status.
func plainText(w *syntax.Word, expanded bool) bool {
	if !expanded && globbed(w) {
		return false
	}
	for _, part := range w.Parts {
		switch p := part.(type) {
		case *syntax.Lit, *syntax.SglQuoted:
		case *syntax.DblQuoted:
			for _, inner := range p.Parts {
				if !plainPart(inner) {
					return false
				}
			}
		case *syntax.ParamExp, *syntax.CmdSubst:
			if !expanded || !plainPart(p) {
				return false
			}
		case *syntax.ArithmExp:
			if !plainDecimal(p.X) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// plainPart is true for a part of a double-quoted word that cannot fail.
func plainPart(part syntax.WordPart) bool {
	switch p := part.(type) {
	case *syntax.Lit, *syntax.CmdSubst:
		return true
	case *syntax.ParamExp:
		return plainParam(p)
	case *syntax.ArithmExp:
		return plainDecimal(p.X)
	}
	return false
}

// plainParam is true for `$name`, `${name}`, `${#name}` and the default and alternate operators (`${name:-w}`,
// `${name+w}`) whose word is plain: no subscript, slice, replacement, indirection, name list, error operator
// (`${name:?}`), default assignment (`${name:=w}`) or transformation (`${name@Z}`), which bash may reject.
func plainParam(p *syntax.ParamExp) bool {
	if p.Param == nil || p.Flags != nil || p.NestedParam != nil || p.Excl || p.Width || p.IsSet || p.Index != nil ||
		p.Slice != nil || p.Repl != nil || p.Names != 0 {
		return false
	}
	if p.Exp == nil {
		return true
	}
	switch p.Exp.Op {
	case syntax.DefaultUnset, syntax.DefaultUnsetOrNull, syntax.AlternateUnset, syntax.AlternateUnsetOrNull:
		return !p.Length && (p.Exp.Word == nil || plainText(p.Exp.Word, true))
	}
	return false
}
