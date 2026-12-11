package prreviewguard

import (
	"regexp"
	"strings"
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

// settingRuns reads the value of a configuration key whose value git runs as a command, as the shell
// string it is.
func (k *walker) settingRuns(key, value string, st *state, env *envFx) {
	if commandKeys[strings.ToLower(key)] && value != "" {
		k.script(strings.TrimPrefix(value, "!"), inherit(st, env, false))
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
		if hasDyn(value) {
			return
		}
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
// well-formed list is refused in a command that mentions a push or a pull request, as a word built at
// run time is.
func (k *walker) configParameters(text string, st *state, env *envFx) {
	settings, ok := parameterSettings(text)
	if !ok && !strings.HasPrefix(strings.TrimLeft(text, " \t\n\r\v\f"), "'") {
		key, value, _ := strings.Cut(strings.TrimSpace(text), "=")
		settings = append(settings, [2]string{key, value})
		ok = true
	}
	for _, setting := range settings {
		k.settingRuns(setting[0], setting[1], st, env)
	}
	if !ok && !hasDyn(text) && (k.a.pushMentioned || k.a.prCreateMentioned) {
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
			value, index, quoted = quotedWord(text, index+1)
			if !quoted {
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
