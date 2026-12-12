package prreviewguard

import (
	"regexp"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// substitutedSubscript is a text with a command substitution after a `[`: the subscript of an array
// name. Bash evaluates a subscript as an arithmetic expression, and runs the `$(...)` or backticks in
// it even when the text came from a single-quoted word.
var substitutedSubscript = regexp.MustCompile("(?s)\\[.*(?:\\$\\(|`)")

// promptTransform is the `@P` transformation, which expands the prompt escapes and the substitutions of
// the value it is applied to.
var promptTransform = regexp.MustCompile(`\$\{[^}]*@P\}`)

// maxSubscriptBytes bounds the text of subscripts one command has read again.
const maxSubscriptBytes = 256 << 10

type subscriptKey struct {
	text  string
	named bool
	st    state
}

// evaluators are the spellings of an arithmetic evaluation, which resolves a name with a subscript and so
// runs the substitution a variable, an argument or a quoted word carries into it: an arithmetic command or
// expansion, `let`, a comparison, `-v`, a slice, an array element named by a variable (`${arr[n]}`,
// `arr[$n]=1`), `read` and a declaration that takes its name from an argument (`declare "$1=1"`,
// `local -n`, `export "$n=1"`), an integer variable (`declare -i x; x=$v`), an indirect expansion
// (`${!v}`) and the `@P` transformation, which runs the substitutions in the text of any word, with or
// without a subscript (promptTransform).
var evaluators = regexp.MustCompile(`\(\(|\$\[|\blet\b|\s-(?:eq|ne|lt|le|gt|ge)\b|\s-v\b|\$\{[^}]*:[^-=?+}]|\$\{[!#]?\w+\[|(?:^|[\s;&|(])\w+\[[^\]\n]*\]\+?=|\bread\b|\b(?:declare|local|typeset)\s+(?:-\S+\s+)*-\w*[in]|\$\{![^}*@]*\}|\$\{[^}]*@P\}|\b(?:declare|local|typeset|export)\s+(?:-\S+\s+)*"?\$`)

// subscript reads text that bash evaluates as an arithmetic expression when it is a name with a
// subscript (`a[$(cmd)]`): the substitutions in it run in a subshell started from st. named is true
// when text is the subscript itself, without the name and the brackets. The text is what only a
// re-reading can see (opaque): the expansions the walk of the syntax tree reaches are not in it.
func (k *walker) subscript(text string, named bool, st *state) {
	if !strings.Contains(text, "$(") && !strings.Contains(text, "`") {
		return
	}
	if !named && !substitutedSubscript.MatchString(text) {
		return
	}
	key := subscriptKey{text, named, *st}
	if k.a.subscripted[key] {
		return
	}
	if k.a.subscripted == nil {
		k.a.subscripted = map[subscriptKey]bool{}
	}
	k.a.subscripted[key] = true
	k.a.subscriptBytes += len(text)
	if k.a.subscriptBytes > maxSubscriptBytes {
		giveUp("more than %d bytes of subscripts to read again", maxSubscriptBytes)
	}
	k.a.depth++
	defer func() { k.a.depth-- }()
	if k.a.depth > maxDepth {
		giveUp("subscripts nested too deeply")
	}
	word, err := parseDocument(text, k.a.deadline)
	if err != nil {
		giveUp("a subscript that bash evaluates does not parse (%v)", err)
	}
	k.nested(text).subs(word, st)
}

// arithmeticTests are the test operators whose operands bash evaluates as arithmetic expressions.
var arithmeticTests = map[syntax.BinTestOperator]bool{syntax.TsEql: true, syntax.TsNeq: true, syntax.TsLeq: true,
	syntax.TsGeq: true, syntax.TsLss: true, syntax.TsGtr: true}

// evaluated reads a node that holds text bash evaluates as an arithmetic expression: the subscript of an
// assignment, of an array element and of a parameter expansion, the operand of `[[ -v ]]` and of its
// arithmetic comparisons, the value an assignment gives a name with a subscript in it, and, when the
// command evaluates arithmetic anywhere, each word that may reach the evaluation.
func (k *walker) evaluated(n syntax.Node, st *state) {
	switch x := n.(type) {
	case *syntax.Assign:
		if x.Name == nil {
			return
		}
		k.subscriptOf(x.Index, st)
		k.subscriptWord(x.Value, st)
	case *syntax.LetClause:
		for _, expr := range x.Exprs {
			if w, ok := expr.(*syntax.Word); ok {
				k.subscriptWord(w, st)
			}
		}
	case *syntax.ArrayElem:
		k.subscriptOf(x.Index, st)
		k.subscriptWord(x.Value, st)
	case *syntax.ParamExp:
		k.subscriptOf(x.Index, st)
	case *syntax.Word:
		if k.a.evaluator {
			k.subscriptWord(x, st)
		}
	case *syntax.UnaryTest:
		if x.Op == syntax.TsVarSet {
			k.testOperand(x.X, st)
		}
	case *syntax.BinaryTest:
		if arithmeticTests[x.Op] {
			k.testOperand(x.X, st)
			k.testOperand(x.Y, st)
		}
	}
}

// subscriptOf reads the words of an index expression.
func (k *walker) subscriptOf(index syntax.ArithmExpr, st *state) {
	if index == nil {
		return
	}
	syntax.Walk(index, func(n syntax.Node) bool {
		switch x := n.(type) {
		case *syntax.CmdSubst, *syntax.ProcSubst:
			return false
		case *syntax.Word:
			k.subscript(k.a.opaque(k.word(x)), true, st)
			return false
		}
		return true
	})
}

// testOperand reads an operand of `[[ ]]` the way the shell hands it to the arithmetic evaluator.
func (k *walker) testOperand(expr syntax.TestExpr, st *state) {
	if w, ok := expr.(*syntax.Word); ok {
		k.subscriptWord(w, st)
	}
}

// subscriptWord reads a word that may hold a name with a subscript, as the shell resolves it.
func (k *walker) subscriptWord(w *syntax.Word, st *state) {
	if w == nil {
		return
	}
	source := k.slice(w)
	if !strings.Contains(source, "$(") && !strings.ContainsAny(source, "`\\") && !strings.Contains(source, "$'") {
		return
	}
	switch {
	case k.a.prompted:
		k.subscript(k.a.opaque(k.word(w)), true, st)
	case strings.Contains(source, "["):
		k.subscript(k.a.opaque(k.word(w)), false, st)
	}
}

// builtinSubscripts reads the words of a call to a builtin that evaluates a name with a subscript as an
// arithmetic expression: the name `printf -v` and `read` assign, the arguments of `let`, the name of
// `-v` in `test` and `[`, and what `unset` removes. builtin and command in front of it are looked through.
func (k *walker) builtinSubscripts(words []string, st *state) {
	index := 0
	for index < len(words) && (words[index] == "builtin" || words[index] == "command") {
		index++
		for index < len(words) && (words[index] == "-p" || words[index] == "--") {
			index++
		}
	}
	if index >= len(words) {
		return
	}
	args := words[index+1:]
	read := func(text string) { k.subscript(k.a.opaque(text), false, st) }
	switch words[index] {
	case "printf":
		for position := 0; position < len(args) && strings.HasPrefix(args[position], "-") && args[position] != "--"; position++ {
			switch {
			case args[position] == "-v" && position+1 < len(args):
				read(args[position+1])
				return
			case strings.HasPrefix(args[position], "-v"):
				read(args[position][2:])
				return
			}
		}
	case "read":
		skip := false
		for _, arg := range args {
			switch {
			case skip:
				skip = false
			case strings.HasPrefix(arg, "-") && !strings.HasPrefix(arg, "--"):
				skip = strings.ContainsRune("adinNptu", rune(arg[len(arg)-1]))
			default:
				read(arg)
			}
		}
	case "let":
		for _, arg := range args {
			read(arg)
		}
	case "test", "[":
		for position, arg := range args {
			if arg == "-v" && position+1 < len(args) {
				read(args[position+1])
			}
		}
	case "unset":
		functions := false
		for _, arg := range args {
			functions = functions || arg == "-f"
			if !functions && !strings.HasPrefix(arg, "-") {
				read(arg)
			}
		}
	}
}
