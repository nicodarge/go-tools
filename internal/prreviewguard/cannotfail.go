package prreviewguard

import (
	"regexp"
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

// standardStreams are the descriptors a duplication can name and always succeed: the three the hook's shell
// starts with, unless the command closes one (see closedStreams).
var standardStreams = setOf("0", "1", "2")

// closeRedirect is a redirection that closes a descriptor (`2>&-`, `<&-`, `$fd>&-`) or moves one (`1>&3-`,
// which closes 3).
var closeRedirect = regexp.MustCompile(`([0-9]*|\{[^}]*\}|\$[A-Za-z_{][A-Za-z0-9_}]*)([<>])&([0-9]*)-`)

// closedStreams are the descriptors the text of the command closes anywhere, `*` standing for one named at
// run time. A duplication onto a closed descriptor (`exec 2>&-; cd R >&2`) fails, whatever closes it.
func closedStreams(text string) map[string]bool {
	closed := map[string]bool{}
	if !strings.Contains(text, "&") {
		return closed
	}
	for _, m := range closeRedirect.FindAllStringSubmatch(text, -1) {
		fd := m[1]
		switch {
		case fd == "" && m[2] == "<":
			fd = "0"
		case fd == "":
			fd = "1"
		case fd[0] == '{' || fd[0] == '$':
			fd = "*"
		}
		closed[fd] = true
		if m[3] != "" {
			closed[m[3]] = true
		}
	}
	return closed
}

// readonlyNames are the variables bash sets read-only itself: unset fails on them.
var readonlyNames = setOf("BASHOPTS", "BASH_VERSINFO", "EUID", "PPID", "SHELLOPTS", "UID")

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
	for known, def := range k.a.funcs {
		if name == "" || hasDyn(name) || known == name {
			def.maybe = true
			k.a.funcs[known] = def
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

// redirectsMayFail is true for a statement with a redirection that can fail: any but one to /dev/null, a
// duplication of a standard stream (`2>&1`, `1>&2`) and a here-document or here-string whose text holds no
// expansion bash may reject, so `: >/nonexistent/x && cd R` does not run the cd and neither does
// `: <<< $((1/0)) && cd R`. A duplication of another descriptor (`>&3`) fails when it is not open, and so
// does one of a standard stream the command closes (`exec 2>&-; cd R >&2`).
func (k *walker) redirectsMayFail(s *syntax.Stmt) bool {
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
		if r.Word != nil && (r.Op == syntax.DplOut || r.Op == syntax.DplIn) {
			if fd := r.Word.Lit(); standardStreams[fd] && !k.a.closedStreams[fd] && !k.a.closedStreams["*"] {
				continue
			}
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
			fails = !plainDecimal(x.X)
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

// discardsLine is true for a statement whose own words or redirections hold an expansion bash may reject
// (see expansionMayFail), or a glob that may match nothing with failglob set, or an assignment bash refuses
// (see assignsMayDiscard): bash then abandons the rest of the command line, so a `cd` after it on the line,
// in the same block or in the same function body does not run. A redirection that fails to open does not do
// it, and neither does a statement that runs in a child: a background command, and the stages of a
// pipeline, which binary reads apart.
func (k *walker) discardsLine(s *syntax.Stmt) bool {
	if s.Background || s.Coprocess {
		return false
	}
	for _, r := range s.Redirs {
		heredoc := r.Op == syntax.Hdoc || r.Op == syntax.DashHdoc || r.Op == syntax.WordHdoc
		if r.Word != nil && (expansionMayFail(r.Word) || !heredoc && wordGlobMayFail(r.Word)) {
			return true
		}
		if r.Hdoc != nil && expansionMayFail(r.Hdoc) {
			return true
		}
	}
	switch c := s.Cmd.(type) {
	case *syntax.CallExpr:
		if len(c.Args) == 0 && k.assignsMayDiscard(c.Assigns) {
			return true
		}
		return callExpansionMayFail(c) || callGlobMayFail(c) || assignsGlobMayFail(c.Assigns)
	case *syntax.DeclClause:
		return expansionMayFail(c) || assignsGlobMayFail(c.Assigns) || assignsGlobMayFail(c.Args)
	case *syntax.LetClause, *syntax.ArithmCmd:
		return expansionMayFail(c)
	case *syntax.ForClause:
		switch loop := c.Loop.(type) {
		case *syntax.WordIter:
			for _, w := range loop.Items {
				if expansionMayFail(w) || wordGlobMayFail(w) {
					return true
				}
			}
		case *syntax.CStyleLoop:
			return expansionMayFail(loop)
		}
	case *syntax.CaseClause:
		if expansionMayFail(c.Word) {
			return true
		}
		for _, item := range c.Items {
			for _, pattern := range item.Patterns {
				if expansionMayFail(pattern) {
					return true
				}
			}
		}
	case *syntax.TestClause:
		return expansionMayFail(c.X)
	}
	return false
}

// assignsMayDiscard is true for a statement of assignments alone that bash may refuse, which abandons the
// line: any assignment when the command makes something read-only (a name reference may point at a
// read-only name, `declare -n n=UID; n=5`), an assignment to a name bash sets read-only itself, and an
// assignment to an element, whose subscript is arithmetic (`a[-1]=x` on an empty array). This is not
// assignsCannotFail: an assignment with a substitution (`x=$(cmd); cd R`) does not discard the line.
func (k *walker) assignsMayDiscard(assigns []*syntax.Assign) bool {
	if k.a.readonlyMention {
		return true
	}
	for _, as := range assigns {
		if as.Index != nil || (as.Name != nil && readonlyNames[as.Name.Value]) {
			return true
		}
	}
	return false
}

// assignsGlobMayFail is true for a compound array assignment whose elements may expand to a glob pattern:
// they are globbed, and failglob fails the assignment.
func assignsGlobMayFail(assigns []*syntax.Assign) bool {
	for _, as := range assigns {
		if as.Array == nil {
			continue
		}
		for _, elem := range as.Array.Elems {
			if elem.Value != nil && wordGlobMayFail(elem.Value) {
				return true
			}
		}
	}
	return false
}
