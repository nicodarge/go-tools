package prreviewguard

import (
	"regexp"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// maxConfigValues bounds how many values of one GIT_CONFIG_KEY_<n> or GIT_CONFIG_VALUE_<n> a command may
// assign: each new one is paired with every one of the other kind.
const maxConfigValues = 16

var configPairVar = regexp.MustCompile(`^GIT_CONFIG_(KEY|VALUE)_([0-9]+)$`)

// configPair holds what a command assigns to GIT_CONFIG_KEY_<n> and GIT_CONFIG_VALUE_<n> for one n.
type configPair struct {
	keys   []string
	values []string
}

// settingRuns reads the value of a configuration key whose value git runs as a command, or of a key built
// at run time, which may be one, as the shell string it is.
func (k *walker) settingRuns(key, value string, st *state, env *envFx) {
	lower := strings.ToLower(key)
	if (isCommandKey(lower) || hasDyn(key)) && value != "" {
		if hasDyn(key) {
			lower = k.a.raw(lower)
		}
		k.configCommand(lower, value, st, env)
	}
}

// configEnv reads the git configuration that an assignment of GIT_CONFIG_PARAMETERS, GIT_CONFIG_KEY_<n>
// or GIT_CONFIG_VALUE_<n> sets, as it reads one given with -c. A key and a value are paired wherever in the
// command they are assigned and whatever GIT_CONFIG_COUNT is, so a command that sets either one twice, or
// in a branch, is read with each of them.
func (k *walker) configEnv(name, value string, st *state, env *envFx) {
	if name == "GIT_CONFIG_PARAMETERS" {
		k.configParameters(value, st, env)
		return
	}
	match := configPairVar.FindStringSubmatch(name)
	if match == nil {
		return
	}
	if k.a.configPairs == nil {
		k.a.configPairs = map[string]*configPair{}
	}
	pair := k.a.configPairs[match[2]]
	if pair == nil {
		pair = &configPair{}
		k.a.configPairs[match[2]] = pair
	}
	if match[1] == "KEY" {
		pair.keys = addConfigValue(pair.keys, value)
		for _, other := range pair.values {
			k.settingRuns(value, other, st, env)
		}
		return
	}
	pair.values = addConfigValue(pair.values, value)
	for _, key := range pair.keys {
		k.settingRuns(key, value, st, env)
	}
}

// configParameters reads the settings of GIT_CONFIG_PARAMETERS. Text that does not start with a quote is
// not such a list, which git refuses; it is read as one `key=value` setting, since a shell string that
// holds the assignment is read with its quotes taken off. Text that starts with a quote and is not a
// well-formed list, and text built at run time, are refused in a command that mentions a push or a pull
// request, as a word built at run time is.
func (k *walker) configParameters(text string, st *state, env *envFx) {
	settings, ok := parameterSettings(text)
	if !ok && !hasDyn(text) && !strings.HasPrefix(strings.TrimLeft(text, " \t\n\r\v\f"), "'") {
		key, value, _ := strings.Cut(strings.TrimSpace(text), "=")
		settings = append(settings, [2]string{key, value})
		ok = true
	}
	for _, setting := range settings {
		k.settingRuns(setting[0], setting[1], st, env)
	}
	if !ok && k.mentionsPushOrPR() {
		giveUp("GIT_CONFIG_PARAMETERS is not a list of quoted settings, which git reads as configuration")
	}
}

func addConfigValue(values []string, value string) []string {
	for _, v := range values {
		if v == value {
			return values
		}
	}
	if len(values) >= maxConfigValues {
		giveUp("more than %d values assigned to one GIT_CONFIG_KEY_<n> or GIT_CONFIG_VALUE_<n>", maxConfigValues)
	}
	return append(values, value)
}

// parameterSettings are the key and value pairs that git takes from the text of GIT_CONFIG_PARAMETERS: a
// list of single-quoted words separated by white space, each `key=value` or `key`=`value` (the form git
// writes itself), where a quote inside a word is written as a closing quote, a backslash, the quote and
// an opening quote. ok is false when the text is not such a list, which git refuses.
func parameterSettings(text string) (settings [][2]string, ok bool) {
	index := 0
	for {
		for index < len(text) && isSpaceByte(text[index]) {
			index++
		}
		if index >= len(text) {
			return settings, true
		}
		key, next, quoted := quotedWord(text, index)
		if !quoted {
			return settings, false
		}
		index = next
		value := ""
		if index < len(text) && text[index] == '=' {
			if index+1 >= len(text) || isSpaceByte(text[index+1]) {
				index++
			} else if value, index, quoted = quotedWord(text, index+1); !quoted {
				return settings, false
			}
		} else {
			key, value, _ = strings.Cut(key, "=")
		}
		if index < len(text) && !isSpaceByte(text[index]) {
			return settings, false
		}
		settings = append(settings, [2]string{key, value})
	}
}

func isSpaceByte(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\v' || b == '\f'
}

// quotedWord reads the single-quoted word of text that starts at index: what git's sq_dequote reads,
// with a backslash and a quote or a bang between two quotes inside it standing for that character.
func quotedWord(text string, index int) (word string, next int, ok bool) {
	if index >= len(text) || text[index] != '\'' {
		return "", index, false
	}
	var out strings.Builder
	index++
	for index < len(text) {
		c := text[index]
		index++
		if c != '\'' {
			out.WriteByte(c)
			continue
		}
		if index+2 < len(text) && text[index] == '\\' && (text[index+1] == '\'' || text[index+1] == '!') && text[index+2] == '\'' {
			out.WriteByte(text[index+1])
			index += 3
			continue
		}
		return out.String(), index, true
	}
	return "", index, false
}

// paramAssigns notes a ${name:=word} or ${name=word} expansion, wherever the word sits (a command word, a
// test, a case word or pattern, a loop list, a redirect target, an array, a nested expansion). ${!name:=word}
// assigns the variable that name holds, so it counts as built at run time and is refused as unreadable in a
// command that mentions a push around the hooks or a pull request.
func (k *walker) paramAssigns(p *syntax.ParamExp) {
	if p.Param == nil || p.Exp == nil || (p.Exp.Op != syntax.AssignUnset && p.Exp.Op != syntax.AssignUnsetOrNull) {
		return
	}
	if !p.Excl {
		k.configWritten(p.Param.Value, nil, nil)
		return
	}
	k.a.configExpanded = true
	if k.mentionsPushOrPR() {
		giveUp("${!name:=word} assigns the variable that name holds, which may be a GIT_CONFIG_* variable")
	}
}

// configWritten notes a GIT_CONFIG_* variable that a command writes from input or by name (read, mapfile,
// printf -v, a for loop, ${name:=word}). Its value is unknown, so it is read as one built at run time, and
// the git configuration is replaced for the pushes after it. st is nil where the state is not at hand (an
// expansion): every git command of the program is then read as running with a replaced configuration.
func (k *walker) configWritten(name string, st *state, env *envFx) {
	name, _, _ = strings.Cut(name, "[")
	if !gitConfigEnv.MatchString(name) {
		return
	}
	if st == nil {
		k.a.configExpanded = true
		st, env = &state{}, &envFx{}
	} else {
		st.gitCfg = true
	}
	k.configEnv(name, k.a.addDyn("$"+name), st, env)
}

// readValueOptions and mapfileValueOptions are the options of read and of mapfile that take an argument,
// as the next word or attached to the option.
const (
	readValueOptions    = "dinNptu"
	mapfileValueOptions = "dnOsuCc"
)

// noteArgs records, by the text of its word, each argument that has an unquoted glob character (the file
// names it expands to are unknown) and each one that is a quoted word that stays one word.
func (k *walker) noteArgs(args []*syntax.Word, words []string) {
	for index, arg := range args {
		if index >= len(words) {
			return
		}
		switch {
		case globbed(arg):
			if k.a.globText == nil {
				k.a.globText = map[string]bool{}
			}
			k.a.globText[words[index]] = true
		case hasDyn(words[index]) && oneQuotedWord(arg):
			if k.a.oneWord == nil {
				k.a.oneWord = map[string]bool{}
			}
			k.a.oneWord[words[index]] = true
		}
	}
}

// oneQuotedWord is true for a double-quoted word that expands to exactly one word: no "$@", "$*" or
// array expansion in it.
func oneQuotedWord(w *syntax.Word) bool {
	if len(w.Parts) != 1 {
		return false
	}
	quoted, ok := w.Parts[0].(*syntax.DblQuoted)
	if !ok {
		return false
	}
	for _, part := range quoted.Parts {
		switch p := part.(type) {
		case *syntax.Lit, *syntax.CmdSubst, *syntax.ArithmExp:
		case *syntax.ParamExp:
			if p.Param == nil || p.Excl || p.Names != 0 || p.Param.Value == "@" || p.Param.Value == "*" || p.Index != nil {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// runTime is true for a word that is built at run time or has an unquoted glob character.
func (k *walker) runTime(word string) bool {
	return hasDyn(word) || k.a.globText[word]
}

// afterCommandWords is the index of the first word that is not builtin, command or an option of command
// (commandOption). A word right after them that is built at run time may be one of those options or the
// command they run, which the guard cannot tell: it is refused where a push around the hooks or a pull request is mentioned.
func (k *walker) afterCommandWords(words []string) int {
	index := 0
	for index < len(words) && !hasDyn(words[index]) && (words[index] == "builtin" || words[index] == "command") {
		index++
		for index < len(words) && commandOption(words[index]) {
			index++
		}
		if index < len(words) && k.runTime(words[index]) && k.mentionsPushOrPR() {
			giveUp("a word built at run time follows builtin or command, and may be an option or the command it runs")
		}
	}
	return index
}

// configWrites reads the builtins that write the variables they are given the names of.
func (k *walker) configWrites(words []string, st *state, env *envFx) {
	index := k.afterCommandWords(words)
	if index >= len(words) {
		return
	}
	rest := words[index+1:]
	switch words[index] {
	case "read":
		k.configOperands(rest, readValueOptions, st, env)
	case "mapfile", "readarray":
		k.configOperands(rest, mapfileValueOptions, st, env)
	case "getopts":
		if len(rest) > 0 && rest[0] == "--" {
			rest = rest[1:]
		}
		if len(rest) > 1 {
			k.configNamed(rest[1], st, env)
		}
	case "printf":
		k.configPrintf(rest, st, env)
	}
}

// configOperands reads the names read and mapfile write: the words after their options, skipping the
// argument of an option that takes one, clustered (-rp prompt) or attached (-t5).
func (k *walker) configOperands(rest []string, valueOptions string, st *state, env *envFx) {
	options := true
	for index := 0; index < len(rest); index++ {
		word := rest[index]
		if options && word == "--" {
			options = false
			continue
		}
		if !options || len(word) < 2 || word[0] != '-' {
			options = false
			k.configNamed(word, st, env)
			continue
		}
		for pos := 1; pos < len(word); pos++ {
			if word[pos] == 'a' && valueOptions == readValueOptions && pos < len(word)-1 {
				k.configNamed(word[pos+1:], st, env)
				break
			}
			if strings.IndexByte(valueOptions, word[pos]) < 0 {
				continue
			}
			if pos == len(word)-1 {
				index++
			}
			break
		}
	}
}

// configPrintf reads printf -v NAME. A first operand built at run time may be -v and name the variable,
// unless it is one quoted word with nothing after it: -v needs a name and a format.
func (k *walker) configPrintf(rest []string, st *state, env *envFx) {
	if len(rest) == 0 {
		return
	}
	if k.runTime(rest[0]) {
		if (len(rest) > 1 || !k.a.oneWord[rest[0]]) && k.mentionsPushOrPR() {
			giveUp("printf takes a first operand built at run time, which may be -v and name a GIT_CONFIG_* variable")
		}
		return
	}
	if rest[0] == "-v" && len(rest) > 1 {
		k.configNamed(rest[1], st, env)
	} else if strings.HasPrefix(rest[0], "-v") {
		k.configNamed(rest[0][2:], st, env)
	}
}

// configNamed reads a variable name a builtin writes: one built at run time may be a GIT_CONFIG_* name.
func (k *walker) configNamed(name string, st *state, env *envFx) {
	if k.runTime(name) && k.mentionsPushOrPR() {
		giveUp("a variable written by read, mapfile or printf -v is named at run time, and may be a GIT_CONFIG_* variable")
	}
	k.configWritten(name, st, env)
}

func (k *walker) mentionsPushOrPR() bool {
	return k.a.pushMentioned || k.a.prCreateMentioned || (k.a.openingMentioned && !k.a.dataBody)
}

// dynDeclaredName is true for a declaration operand that may name any variable: a word built at run time
// with no `=` in it, or one whose name starts at run time (a name with a literal start, such as the index
// of GIT_CONFIG_KEY_<n>, is read as before).
func (k *walker) dynDeclaredName(word string) bool {
	return hasDyn(word) && (startsDyn(word) || !strings.Contains(k.a.raw(word), "="))
}

// dynNamedAssignment reads the value of a declaration word `name=value` whose name is built at run time:
// the name may be a variable git runs as a command or a GIT_CONFIG_* one, which the guard cannot tell.
func (k *walker) dynNamedAssignment(word string, st *state, env *envFx) {
	if name, value, found := strings.Cut(word, "="); found && hasDyn(name) && value != "" {
		k.script(value, inherit(st, env, false))
	}
}

// commandOption is true for an option of builtin and command that is skipped to reach the command: -p, which
// bash takes repeated (-pp), and --.
func commandOption(word string) bool {
	return word == "--" || (len(word) > 1 && word[0] == '-' && strings.Trim(word[1:], "p") == "")
}
