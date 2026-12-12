package prreviewguard

import (
	"regexp"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

var (
	// promptVars are the variables whose value a bash expands as a prompt string, which runs the `$(...)`
	// and backquotes of the string: PS4 for each command it traces, PS0, PS1 and PS2 when it prints a
	// prompt (an interactive bash, or `${PS1@P}`).
	promptVars = setOf("PS0", "PS1", "PS2", "PS4")

	// shellStringVars are the promptVars and PROMPT_COMMAND, whose value an interactive bash runs as a
	// command.
	shellStringVars = setOf("PS0", "PS1", "PS2", "PS4", "PROMPT_COMMAND")

	// startupVars name the file a shell runs when it starts: BASH_ENV in any bash, ENV in an interactive
	// shell in POSIX mode.
	startupVars = setOf("BASH_ENV", "ENV")

	// promptEscapes are the backslash escapes of a prompt string that stand for a value the guard cannot
	// know (a user, a host, a directory, a time, a counter), the `D{format}` one apart.
	promptEscapes = "dhHjlstTuvVwW!#@A"
)

// spelled is true when the command spells a pull request to open or a push bypass word: the commands a
// value built at run time could turn into one.
func (k *walker) spelled() bool {
	return k.a.prCreateMentioned || k.a.bypassMentioned
}

// runTime is true for a word with a part built at run time (a `$'...'` with its text known is not, and
// neither is a number the shell sets, `$$` or `${LINENO}`, while nothing in the command can assign it).
func (k *walker) runTime(word string) bool {
	for _, r := range word {
		if !isDynRune(r) {
			continue
		}
		if _, known := k.a.ansi[dynIndex(r)]; !known && !k.a.safeRunTime(k.a.dyn[dynIndex(r)]) {
			return true
		}
	}
	return false
}

// literal is word with each part built at run time replaced by a placeholder and each `$'...'` whose
// text is known decoded: the text the word holds whatever the run-time parts are.
func (k *walker) literal(word string) string {
	var sb strings.Builder
	for _, r := range word {
		switch {
		case !isDynRune(r):
			sb.WriteRune(r)
		default:
			if known, ok := k.a.ansi[dynIndex(r)]; ok {
				sb.WriteString(known)
			} else {
				sb.WriteByte(1)
			}
		}
	}
	return sb.String()
}

var (
	// promptAssigned matches a command that names a prompt variable or PROMPT_COMMAND anywhere but as a
	// `$NAME` expansion, in whatever form it sets it (an assignment, `declare`, `export`, `printf -v`,
	// `read`, `mapfile`, `for`, with a separator inside a quoted option value): such a command is read
	// whatever else it holds, since a value written with escapes or built from pieces spells no word that
	// gives it away.
	promptAssigned = regexp.MustCompile(`(?:^|[^A-Za-z0-9_$])(?:PS[0124]|PROMPT_COMMAND)\b|-v\s*(?:PS[0124]|PROMPT_COMMAND)\b`)

	// promptExpansion matches what makes a shell expand a prompt: tracing (`set -x`, `set -o xtrace`,
	// `bash -x`, `SHELLOPTS`), an interactive shell (`bash -i`), `${...@P}`, a short option cluster with an
	// `x` or an `i` in it, a `set` given a word built at run time, and a shell or `shopt` given one (the
	// word may be `-x`), and a program that runs a shell on a terminal (`script`, `expect`, `tmux`, `screen`, `unbuffer`).
	promptExpansion = regexp.MustCompile(`xtrace|SHELLOPTS|@P|--interactive|(?:^|[^\w-])-[A-Za-z]*[xi]` +
		`|\bset\b[^;&|\n]*[$\x60]` +
		`|(?:^|[\s;&|(])(?:[\w./-]*/)?(?:bash|sh|dash|zsh|ksh|script|shopt)(?:\s[^;&|\n]*)?[$\x60]` +
		`|(?:^|[\s;&|(])(?:[\w./-]*/)?(?:script|expect|tmux|screen|unbuffer)(?:\s|$)`)

	// plainExpansion matches an expansion that is a number the shell sets or a parameter of the shell no
	// command can assign; counterExpansion one of the names of counters, with its name in a group.
	plainExpansion   = regexp.MustCompile(`^\$(?:\{[?#$]\}|[?#$])$`)
	counterExpansion = regexp.MustCompile(`^\$(?:([A-Za-z_]+)|\{([A-Za-z_]+)(?:\[(?:[0-9]+|@|\*)\])?\})$`)
)

// counterNames are the variables the shell sets to a number, which hold arbitrary text only once the
// command has unset them: bash lets `unset LINENO; LINENO=text` assign. BASH_LINENO and BASH_ARGC cannot
// be unset or assigned. FUNCNAME can be unset and assigned, and BASH_SOURCE and BASH_ARGV hold a file
// name and arguments that a command can name `$(...)`, so none of these three is one.
var counterNames = []string{"LINENO", "RANDOM", "SECONDS", "HISTCMD", "BASHPID", "EPOCHSECONDS", "EPOCHREALTIME", "BASH_LINENO", "BASH_ARGC"}

// counterPatterns are, for each of the counterNames, the pattern of the name and that of its expansions.
var counterPatterns = func() map[string][2]*regexp.Regexp {
	patterns := map[string][2]*regexp.Regexp{}
	for _, name := range counterNames {
		patterns[name] = [2]*regexp.Regexp{
			regexp.MustCompile(`\b` + name + `\b`),
			regexp.MustCompile(`\$` + name + `\b|\$\{` + name + `(?:\[(?:[0-9]+|@|\*)\])?\}`),
		}
	}
	return patterns
}()

// unassignedCounters are the counterNames the text names only as `$NAME`, `${NAME}` and `${NAME[i]}`
// (`i` a number, `@` or `*`): a name that appears any other way (`unset`, an assignment, `read`,
// `printf -v`, `declare`) may hold text. When the command gives a builtin that takes variable names one
// built at run time (`unset ${n}ENO`), no name is safe.
func unassignedCounters(text string, file *syntax.File) map[string]bool {
	open := file != nil && runTimeNames(file)
	safe := map[string]bool{}
	for name, patterns := range counterPatterns {
		safe[name] = !open && len(patterns[0].FindAllStringIndex(text, -1)) == len(patterns[1].FindAllStringIndex(text, -1))
	}
	return safe
}

// nameBuiltins are the builtins whose arguments are variable names or assignments.
var nameBuiltins = setOf("unset", "declare", "typeset", "local", "export", "readonly", "read", "mapfile", "readarray", "eval")

// runTimeNames is true when a declaration or one of nameBuiltins is given a variable name with a part
// built at run time, or `printf -v` one, or when `declare`, `typeset` or `local` makes a nameref, so the
// variable an assignment sets is not known.
func runTimeNames(file *syntax.File) bool {
	found := false
	syntax.Walk(file, func(node syntax.Node) bool {
		switch n := node.(type) {
		case *syntax.DeclClause:
			for _, arg := range n.Args {
				if arg.Name == nil && arg.Value != nil && (builtName(arg.Value) || (n.Variant.Value != "export" && n.Variant.Value != "readonly" && namerefOption(arg.Value))) {
					found = true
				}
			}
		case *syntax.CallExpr:
			found = found || namesBuilt(n.Args)
		}
		return !found
	})
	return found
}

func literalWord(word *syntax.Word) string {
	var sb strings.Builder
	for _, part := range word.Parts {
		switch part := part.(type) {
		case *syntax.Lit:
			sb.WriteString(part.Value)
		case *syntax.SglQuoted:
			sb.WriteString(part.Value)
		default:
			return "\x00"
		}
	}
	return sb.String()
}

// namesBuilt is true for a call to a builtin that takes variable names, one of which has a part built at
// run time.
func namesBuilt(args []*syntax.Word) bool {
	for len(args) > 0 {
		head := literalWord(args[0])
		if head != "builtin" && head != "command" {
			break
		}
		args = args[1:]
		for len(args) > 0 && (literalWord(args[0]) == "-p" || literalWord(args[0]) == "--") {
			args = args[1:]
		}
	}
	if len(args) == 0 {
		return false
	}
	head := literalWord(args[0])
	switch {
	case head == "eval":
		for _, word := range args[1:] {
			if strings.Contains(literalWord(word), "\x00") {
				return true
			}
		}
	case nameBuiltins[head]:
		for _, word := range args[1:] {
			if builtName(word) || (declaresNames[head] && namerefOption(word)) {
				return true
			}
		}
	case head == "printf":
		for index := 1; index < len(args); index++ {
			option := literalWord(args[index])
			if strings.HasPrefix(option, "-v") {
				if option == "-v" && index+1 < len(args) {
					return builtName(args[index+1])
				}
				return strings.Contains(option, "\x00")
			}
			if !strings.HasPrefix(option, "-") {
				break
			}
		}
	}
	return false
}

// declaresNames are the builtins whose `-n` option makes a variable a nameref.
var declaresNames = setOf("declare", "typeset", "local")

// namerefOption is true for an option word with `n` in its bundle (`-n`, `-gn`, `-nx`): the variable it
// declares names another one, so an assignment to it may assign any variable.
func namerefOption(word *syntax.Word) bool {
	option := literalWord(word)
	if len(option) < 2 || option[0] != '-' || option[1] == '-' {
		return false
	}
	for _, letter := range option[1:] {
		if (letter < 'a' || letter > 'z') && (letter < 'A' || letter > 'Z') {
			return false
		}
	}
	return strings.Contains(option, "n")
}

// builtName is true for a word with a part built at run time before its first `=`: the name it assigns.
func builtName(word *syntax.Word) bool {
	built, _ := builtBefore(word.Parts)
	return built
}

func builtBefore(parts []syntax.WordPart) (built, ended bool) {
	for _, part := range parts {
		switch part := part.(type) {
		case *syntax.Lit:
			if strings.Contains(part.Value, "=") {
				return false, true
			}
		case *syntax.SglQuoted:
			if strings.Contains(part.Value, "=") {
				return false, true
			}
		case *syntax.DblQuoted:
			if inner, done := builtBefore(part.Parts); inner || done {
				return inner, done
			}
		default:
			return true, false
		}
	}
	return false, false
}

// safeRunTime is true for an expansion that is a number or a counter the shell sets and nothing in the
// command assigns, so it cannot hold a substitution.
func (a *analysis) safeRunTime(raw string) bool {
	if plainExpansion.MatchString(raw) {
		return true
	}
	match := counterExpansion.FindStringSubmatch(raw)
	if match == nil {
		return false
	}
	return a.counters[match[1]+match[2]]
}

// shellVar reads the value of a variable that a shell runs as a command, and refuses a startup file the
// guard cannot read. A value with a part built at run time is refused when the command can make a shell
// expand it (promptExpansion), since the part may hold a substitution, however the rest of the command is
// spelled; otherwise the text it does hold is read, the parts built at run time standing as a placeholder.
// A value that is all literal is read as the shell would expand it.
func (k *walker) shellVar(name, value string, st *state, env *envFx) {
	switch {
	case (name == "PROMPT_COMMAND" || promptVars[name]) && value != "":
		if k.runTime(value) {
			if k.a.expandsMentioned {
				giveUp("a prompt or command string with a part built at run time, in a command that can make a shell expand it (tracing, an interactive shell or ${...@P})")
			}
			value = k.literal(value)
		} else {
			value = k.a.value(value)
		}
		if name == "PROMPT_COMMAND" {
			k.script(value, inherit(st, env, false))
		} else {
			k.expanded(promptBody(value), st, env)
		}
	case startupVars[name]:
		k.startupPath(value)
	}
}

// arrayVar reads the elements of an array assigned to a variable of shellStringVars: bash expands the
// first element of a prompt and runs every element of PROMPT_COMMAND, so each is read as the value.
func (k *walker) arrayVar(name string, array *syntax.ArrayExpr, st *state, env *envFx) {
	if array == nil || !shellStringVars[name] {
		return
	}
	for _, elem := range array.Elems {
		if elem.Value != nil {
			k.shellVar(name, k.word(elem.Value), st, env)
		}
	}
}

// expanded reads text that a shell expands as the body of an unquoted here-document: each `$(...)`,
// backquote pair and parameter or arithmetic expansion in it runs as a command of its own, whatever
// quotes it holds, and a `"` outside them is a plain character. The text is parsed as such a body, with
// a delimiter it cannot contain, and each expansion is read on its own, as `: "<expansion>"`.
func (k *walker) expanded(text string, st *state, env *envFx) {
	delimiter := "GSEOF"
	for strings.Contains(text, delimiter) {
		delimiter += "X"
	}
	source := ": <<" + delimiter + "\n" + pairEnd(text) + "\n" + delimiter + "\n"
	file, err := parseShell(source, k.a.deadline)
	if err != nil || len(file.Stmts) != 1 || len(file.Stmts[0].Redirs) != 1 || file.Stmts[0].Redirs[0].Hdoc == nil {
		if k.spelled() {
			giveUp("a prompt or word list that does not parse as the body of a here-document, in a command that spells a pull request to open or a push bypass word")
		}
		return
	}
	var script strings.Builder
	script.WriteString(":")
	for _, part := range file.Stmts[0].Redirs[0].Hdoc.Parts {
		if _, plain := part.(*syntax.Lit); plain {
			continue
		}
		start, end := int(part.Pos().Offset()), int(part.End().Offset())
		if start < 0 || start > end || end > len(source) {
			giveUp("a prompt or word list with an expansion whose text cannot be read")
		}
		script.WriteString(` "` + source[start:end] + `"`)
	}
	k.script(script.String(), inherit(st, env, false))
}

// pairEnd is text with a lone `\` at its end doubled, so it cannot join the delimiter line to its own.
func pairEnd(text string) string {
	trailing := len(text) - len(strings.TrimRight(text, `\`))
	if trailing%2 == 1 {
		return text + `\`
	}
	return text
}

// promptBody is the text a bash expands for a prompt string, with the backslash escapes decoded as bash
// decodes them: `\nnn` (up to three characters, all octal digits), `\\`, `\e`, `\a`, `\n`, `\r`, `\$`, and `\[` and `\]`
// (dropped) are known text; a value the guard cannot know (`\u`, `\h`, `\w`, `\D{...}`) becomes the
// parameter expansion `${PROMPT_VALUE}`; any other escape stays as it is.
func promptBody(prompt string) string {
	var sb strings.Builder
	octal := func(c byte) bool { return c >= '0' && c <= '7' }
	octalDigits := func(text string) bool {
		for index := 0; index < len(text) && index < 3; index++ {
			if !octal(text[index]) {
				return false
			}
		}
		return true
	}
	for index := 0; index < len(prompt); index++ {
		c := prompt[index]
		if c != '\\' || index+1 == len(prompt) {
			sb.WriteByte(c)
			continue
		}
		next := prompt[index+1]
		switch {
		case octal(next) && octalDigits(prompt[index+1:]):
			digits := min(3, len(prompt)-index-1)
			code := byte(0)
			for _, digit := range []byte(prompt[index+1 : index+1+digits]) {
				code = code<<3 | (digit - '0')
			}
			if code != 0 {
				sb.WriteByte(code)
			}
			index += digits
		case next == '\\':
			sb.WriteByte('\\')
			index++
		case next == 'e':
			sb.WriteByte(0x1b)
			index++
		case next == 'a':
			sb.WriteByte(0x07)
			index++
		case next == 'n':
			sb.WriteByte('\n')
			index++
		case next == 'r':
			sb.WriteByte('\r')
			index++
		case next == '$':
			sb.WriteString(`\$`)
			index++
		case next == '[' || next == ']':
			index++
		case strings.IndexByte(promptEscapes, next) >= 0:
			sb.WriteString("${PROMPT_VALUE}")
			index++
		case next == 'D' && index+2 < len(prompt) && prompt[index+2] == '{':
			sb.WriteString("${PROMPT_VALUE}")
			if end := strings.IndexByte(prompt[index:], '}'); end >= 0 {
				index += end
			} else {
				index = len(prompt)
			}
		default:
			sb.WriteByte(c)
		}
	}
	return sb.String()
}

// startupPath refuses a startup file that is a process substitution, whose text the guard cannot read,
// and, in a command that mentions a push or opening a pull request, one that names a stream the command
// feeds (`/dev/fd/N`, `/dev/stdin`, `/proc/...`).
func (k *walker) startupPath(path string) {
	if k.procSubstitution(path) {
		giveUp("a startup file that is a process substitution, which the guard cannot read")
	}
	text := k.a.value(path)
	stream := text == "/dev/stdin" || strings.HasPrefix(text, "/dev/fd/") || strings.HasPrefix(text, "/proc/")
	if stream && k.spelled() {
		giveUp("a startup file that is a stream the command feeds, in a command that spells a pull request to open or a push bypass word")
	}
}

// rcFile reads the startup file given to a shell with `--rcfile` or `--init-file`.
func (k *walker) rcFile(words []string) {
	for position := 1; position+1 < len(words); position++ {
		if words[position] == "--rcfile" || words[position] == "--init-file" {
			k.startupPath(words[position+1])
		}
	}
}

// bareBuiltin is words without the `builtin` and `command` (and `command -p`, `--`) in front of the
// builtin, nil when `command` is given `-v` or `-V`, which runs nothing.
func bareBuiltin(words []string) []string {
	for len(words) > 0 && !hasDyn(words[0]) && (baseName(words[0]) == "builtin" || baseName(words[0]) == "command") {
		words = words[1:]
		for len(words) > 0 && (words[0] == "-p" || words[0] == "--") {
			words = words[1:]
		}
		if len(words) > 0 && (words[0] == "-v" || words[0] == "-V") {
			return nil
		}
	}
	return words
}

// builtinStrings reads the strings a builtin runs as a command: the -C callback of `mapfile` and
// `readarray` (run in place, for each quantum of lines, so only when a line is read), the -C command of
// `compgen` (run in a subshell in the bash checked) and its -W word list, which the shell expands as a
// double-quoted string. A callback may not run, so what it changes in the working directory, the
// environment and the git and gh settings is merged with what was there, as for the arms of an `if`.
// (`complete -C` only registers a command for completion, which a shell that reads no terminal never
// runs.) A `printf -v` that writes a variable of shellStringVars is read like the assignment it stands for.
func (k *walker) builtinStrings(words []string, env *envFx, st *state) {
	words = bareBuiltin(words)
	if len(words) == 0 {
		return
	}
	var valued string
	switch baseName(words[0]) {
	case "mapfile", "readarray":
		valued = "dnOsuCc"
		k.readVars(words, st, env)
	case "compgen":
		valued = "oAGWFCXPS"
	case "printf":
		k.printfVar(words, st, env)
		return
	case "read":
		k.readVars(words, st, env)
		return
	default:
		return
	}
	values, opaque := optionValues(words, valued)
	if opaque && k.spelled() {
		giveUp("a builtin given an option built at run time, which may name a command, in a command that spells a pull request to open or a push bypass word")
	}
	for _, command := range values['C'] {
		if command != "" {
			before := inherit(st, env, false)
			inner := before
			k.runScript(command, &inner)
			carry(st, before, inner)
			if before != *st {
				own := *st
				k.runScript(command, &own)
				carry(st, *st, own)
			}
		}
	}
	for _, list := range values['W'] {
		k.expanded(k.a.value(list), st, env)
	}
}

// readVars reads the variables of shellStringVars that `read`, `mapfile` and `readarray` name as their
// targets: their value comes from a file or a stream, so it is one built at run time.
func (k *walker) readVars(words []string, st *state, env *envFx) {
	for _, word := range words[1:] {
		word = k.a.unansi(word)
		if hasDyn(word) || strings.HasPrefix(word, "-") {
			continue
		}
		if base, _, _ := strings.Cut(word, "["); shellStringVars[base] {
			k.shellVar(base, k.a.addDyn("$READ"), st, env)
		}
	}
}

// printfVar reads `printf -v NAME ...` that writes a variable of shellStringVars (NAME[i] included, a
// name or an option built at run time being any of them): the format and each argument, with the escapes
// `printf` decodes, and the words together, are read as the value. A format that cuts, picks or decodes
// its arguments (a precision, `%c`, `%b`) or a word built at run time can build text the guard does not
// read: refused in a command that spells a pull request to open or a push bypass word.
func (k *walker) printfVar(words []string, st *state, env *envFx) {
	var names []string
	all := func() {
		// the four prompt variables are read alike, so PS4 stands for them
		names = append(names[:0], "PS4", "PROMPT_COMMAND")
	}
	position := 1
	for position < len(words) {
		word := words[position]
		if word == "--" {
			position++
			break
		}
		if hasDyn(word) {
			all()
			break
		}
		if !strings.HasPrefix(word, "-v") {
			break
		}
		name := word[2:]
		if name == "" {
			position++
			if position == len(words) {
				return
			}
			name = words[position]
		}
		position++
		names = nil
		if hasDyn(name) {
			all()
		} else if base, _, _ := strings.Cut(name, "["); shellStringVars[base] {
			names = append(names, base)
		}
	}
	if len(names) == 0 {
		return
	}
	var raw, decoded []string
	runTime := false
	for index, word := range words[position:] {
		part := k.a.value(word)
		if k.runTime(word) {
			runTime = true
			part = k.literal(word)
		}
		if index == 0 {
			part = untilNUL(printfFormat(part))
			raw = append(raw, part)
			decoded = append(decoded, part)
			continue
		}
		raw = append(raw, untilNUL(part))
		decoded = append(decoded, untilNUL(ansiFull(part)))
	}
	var values []string
	seen := map[string]bool{}
	add := func(value string) {
		if !seen[value] {
			seen[value] = true
			values = append(values, value)
		}
	}
	for _, list := range [][]string{raw, decoded} {
		if len(list) > 1 {
			if built, cut := printfText(list[0], list[1:]); cut {
				runTime = true
			} else {
				list = append(list[:len(list):len(list)], built)
			}
		}
		for _, value := range list {
			add(value)
		}
		add(strings.Join(list, ""))
		add(strings.Join(list, " "))
	}
	rebuilds := len(raw) > 0 && rebuildsText(raw[0])
	if (runTime || rebuilds) && k.a.expandsMentioned {
		giveUp("a printf -v of a prompt or command string with a part built at run time, or with a format that cuts, picks, sizes or decodes its arguments, in a command that can make a shell expand it (tracing, an interactive shell or ${...@P})")
	}
	for _, name := range names {
		for _, value := range values {
			k.shellVar(name, value, st, env)
		}
	}
}

// printfRebuilds matches a `printf` conversion that can write other text than its argument: one with a
// precision or a `*` (a width or a precision taken from an argument), `%c`, which writes the first
// character, `%b`, which decodes the escapes of the argument, with or without a length modifier, and a
// time format that is not plain.
var printfRebuilds = regexp.MustCompile(`%[-+ #0-9.]*\*|%[-+ #0-9*]*\.|%[-+ #0-9*.]*[hlLjzt]*[bc]|%[-+ #0-9.]*[hlLjzt]*\(`)

// plainTime matches `%(...)T` with a format that holds only literal text and plain `strftime` directives:
// the time it writes cannot hold a `$`, a backquote or a backslash (a precision would cut it).
var plainTime = regexp.MustCompile(`%[-+ #0-9]*[hlLjzt]*\(((?:[^%$\x60\\()]|%[_\-0^#]*[0-9]*[EO]?[a-zA-Z%])*)\)T`)

// rebuildsText is true for a printf format with a conversion that can write other text than its argument.
func rebuildsText(format string) bool {
	return printfRebuilds.MatchString(plainTime.ReplaceAllString(format, "\x01"))
}

// carry merges into st what a callback run in the copy before changed in the copy after, as for the arms
// of an `if`, and nothing of what the copy started with from the environment of the builtin. When that
// environment changed the copy, the callback is read a second time from st itself, so what it sets that
// the environment had set too (`unset CLAUDECODE` after `CLAUDECODE=`) is not taken for the environment's.
func carry(st *state, before, after state) {
	changed := *st
	if after.cwd != before.cwd || after.cwdKnown != before.cwdKnown {
		changed.cwd, changed.cwdKnown = after.cwd, after.cwdKnown
	}
	changed.clear = st.clear || (after.clear && !before.clear)
	changed.gitCfg = st.gitCfg || (after.gitCfg && !before.gitCfg)
	changed.gitAlias = st.gitAlias || (after.gitAlias && !before.gitAlias)
	changed.gitDir = st.gitDir || (after.gitDir && !before.gitDir)
	if after.ghRepo != before.ghRepo || after.ghRepoSet != before.ghRepoSet {
		changed.ghRepo, changed.ghRepoSet = after.ghRepo, after.ghRepoSet
	}
	*st = merge(*st, changed)
}

// stringsBuiltins are the builtins builtinStrings reads the options and variable names of.
var stringsBuiltins = setOf("mapfile", "readarray", "compgen", "printf")

// markGlobbed makes the globbed arguments of a call to one of stringsBuiltins words built at run time: a
// file name the pattern matches may be an option or the name of a variable.
func (k *walker) markGlobbed(args []*syntax.Word, words []string) {
	bare := bareBuiltin(words)
	if len(bare) == 0 || hasDyn(bare[0]) || !stringsBuiltins[baseName(bare[0])] {
		return
	}
	for index := len(words) - len(bare) + 1; index < len(words); index++ {
		if globbed(args[index]) {
			words[index] = k.a.addDyn(k.slice(args[index]))
		}
	}
}

// printfText is the text `printf format args...` writes when each conversion takes the next argument as
// its text (the format starts over until the arguments are used); it is true when the text is longer than
// maxPrintfText.
func printfText(format string, args []string) (string, bool) {
	var sb strings.Builder
	next := 0
	for {
		used := false
		for index := 0; index < len(format); index++ {
			c := format[index]
			switch {
			case c != '%':
				sb.WriteByte(c)
			case index+1 < len(format) && format[index+1] == '%':
				sb.WriteByte('%')
				index++
			default:
				end := index + 1
				for end < len(format) && strings.IndexByte("-+ #0123456789.*hlLjzt", format[end]) >= 0 {
					end++
				}
				var written string
				switch {
				case end >= len(format):
				case format[end] == '(' && strings.Contains(format[end:], ")T"):
					written = "\x01"
					if next < len(args) {
						next++
						used = true
					}
					end += strings.Index(format[end:], ")T") + 1
				default:
					if next < len(args) {
						written = args[next]
						next++
						used = true
					}
					if strings.IndexByte("diouxXeEfFgGaA", format[end]) >= 0 {
						written = "0"
					}
				}
				sb.WriteString(padded(written, format[index+1:min(end, len(format))]))
				index = end
				if sb.Len() > maxPrintfText {
					return "", true
				}
			}
		}
		if sb.Len() > maxPrintfText {
			return "", true
		}
		if next >= len(args) || !used {
			break
		}
	}
	return sb.String(), false
}

// maxPrintfText is the most text printfText builds; a value that would be longer is taken for one built
// at run time.
const maxPrintfText = 1 << 20

// padded is text padded to the width a conversion spec asks for, on the left unless it has a `-`.
func padded(text, spec string) string {
	left, position := false, 0
	for position < len(spec) && strings.IndexByte("-+ #0", spec[position]) >= 0 {
		left = left || spec[position] == '-'
		position++
	}
	width := 0
	for position < len(spec) && spec[position] >= '0' && spec[position] <= '9' && width < 64 {
		width = width*10 + int(spec[position]-'0')
		position++
	}
	if gap := width - len(text); gap > 0 {
		if left {
			return text + strings.Repeat(" ", gap)
		}
		return strings.Repeat(" ", gap) + text
	}
	return text
}

// optionValues returns the values given to each option letter of a builtin that reads its options as
// getopt does: a cluster of letters, a value attached to the letter that takes one or the next word, the
// options ending at the first word that is not one or at `--`. valued lists the letters that take a
// value. opaque is true when an option word is built at run time, which may be any option.
func optionValues(words []string, valued string) (values map[byte][]string, opaque bool) {
	values = map[byte][]string{}
	for position := 1; position < len(words); position++ {
		word := words[position]
		if word == "--" {
			break
		}
		if hasDyn(word) {
			opaque = true
			continue
		}
		if len(word) < 2 || word[0] != '-' {
			break
		}
		for index := 1; index < len(word); index++ {
			if !strings.ContainsRune(valued, rune(word[index])) {
				continue
			}
			value := word[index+1:]
			if value == "" && position+1 < len(words) {
				position++
				value = words[position]
			}
			values[word[index]] = append(values[word[index]], value)
			break
		}
	}
	return values, opaque
}

// xargsAssignment reads a word of `env` that holds the replacement string of the xargs in front of it:
// xargs puts a value built at run time there, which `GIT_EDITOR={}` makes the value of a variable that
// git runs, or the name of the variable.
func (k *walker) xargsAssignment(word, replace string, st *state, env *envFx) {
	if replace == "" || !strings.Contains(word, replace) {
		return
	}
	name, value, ok := strings.Cut(word, "=")
	if !ok {
		return
	}
	named := strings.Contains(name, replace)
	if !named && !commandVars[name] && !shellStringVars[name] {
		return
	}
	value = strings.ReplaceAll(value, replace, k.a.addDyn("$XARGS"))
	if named {
		k.script(value, inherit(st, env, false))
		return
	}
	k.commandVar(name, value, st, env)
}

// xargsLong are the long options of xargs; xargsValued take an argument given with `=` or as the next
// word, and xargsShortArg are the short ones that take one.
var (
	xargsLong     = []string{"arg-file", "null", "delimiter", "eof", "replace", "max-lines", "max-args", "interactive", "max-procs", "max-chars", "verbose", "exit", "no-run-if-empty", "open-tty", "process-slot-var", "show-limits", "help", "version"}
	xargsValued   = setOf("arg-file", "delimiter", "max-args", "max-procs", "max-chars", "process-slot-var")
	xargsShortArg = "adELnPsSIJ"
)

// xargsReplacement is the replacement string of the xargs that starts words, read as getopt_long does:
// `-I R`, `-IR`, `-i`, `-iR` (also in a cluster, `-tI{}`), `-J` of BSD, and `--replace`, `--replace=R`
// under any unambiguous abbreviation; "" when it has none.
func xargsReplacement(words []string) string {
	replace := ""
	for position := 1; position < len(words); position++ {
		word := words[position]
		switch {
		case word == "--":
			return replace
		case strings.HasPrefix(word, "--"):
			name, value, hasValue := strings.Cut(word[2:], "=")
			option := xargsLongOption(name)
			switch {
			case option == "replace" && hasValue:
				replace = value
			case option == "replace":
				replace = "{}"
			case xargsValued[option] && !hasValue:
				position++
			}
		case strings.HasPrefix(word, "-") && len(word) > 1:
			for index := 1; index < len(word); index++ {
				letter := word[index]
				if letter == 'i' || letter == 'e' || letter == 'l' {
					if letter == 'i' {
						replace = "{}"
						if rest := word[index+1:]; rest != "" {
							replace = rest
						}
					}
					break
				}
				if strings.IndexByte(xargsShortArg, letter) < 0 {
					continue
				}
				value := word[index+1:]
				if value == "" && position+1 < len(words) {
					position++
					value = words[position]
				}
				if letter == 'I' || letter == 'J' {
					replace = value
				}
				break
			}
		default:
			return replace
		}
	}
	return replace
}

// xargsLongOption is the long option of xargs that name abbreviates, "" when none or more than one.
func xargsLongOption(name string) string {
	found := ""
	for _, option := range xargsLong {
		if option == name {
			return option
		}
		if name != "" && strings.HasPrefix(option, name) {
			if found != "" {
				return ""
			}
			found = option
		}
	}
	return found
}
