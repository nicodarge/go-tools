package prreviewguard

import "strings"

var (
	// shellStringVars are the variables whose value a bash runs as a command: PS4 when it traces a
	// command, PS0, PS1, PS2 and PROMPT_COMMAND when it prints a prompt (an interactive bash, or
	// `${PS1@P}`), the `$(...)` and backquotes of a prompt string included.
	shellStringVars = setOf("PS0", "PS1", "PS2", "PS4", "PROMPT_COMMAND")

	// startupVars name the file a shell runs when it starts: BASH_ENV in any bash, ENV in an interactive
	// shell in POSIX mode.
	startupVars = setOf("BASH_ENV", "ENV")
)

// startupFile refuses a startup file that is a process substitution, whose text the guard cannot read.
func (k *walker) startupFile(name, value string) {
	if startupVars[name] && k.procSubstitution(value) {
		giveUp("%s names a process substitution, a startup file the guard cannot read", name)
	}
}

// rcFile refuses a shell given an `--rcfile` or `--init-file` that is a process substitution.
func (k *walker) rcFile(words []string) {
	for position := 1; position+1 < len(words); position++ {
		if (words[position] == "--rcfile" || words[position] == "--init-file") && k.procSubstitution(words[position+1]) {
			giveUp("a shell that runs a startup file it reads from a process substitution")
		}
	}
}

// builtinStrings reads the string a builtin runs as a command through its -C option: the callback of
// `mapfile` and `readarray`, which the shell runs in place for every quantum of lines, and the command
// of `compgen`, read as run in place too, the worse case. (`complete -C` only registers a command for
// completion, which a shell that reads no terminal never runs.) A `printf -v` that writes one of the
// shellStringVars is read like the assignment it stands for.
func (k *walker) builtinStrings(name string, words []string, env *envFx, st *state) {
	var valued string
	switch name {
	case "mapfile", "readarray":
		valued = "dnOsuCc"
	case "compgen":
		valued = "oAGWFCXPS"
	case "printf":
		if len(words) > 3 && words[1] == "-v" && shellStringVars[words[2]] {
			for _, w := range words[3:] {
				k.commandVar(words[2], w, st, env)
			}
		}
		return
	default:
		return
	}
	commands, opaque := optionValues(words, 'C', valued)
	if opaque && (k.a.pushMentioned || k.a.prCreateMentioned) {
		giveUp("a builtin given an option built at run time, which may be -C, in a command that mentions a push or opening a pull request")
	}
	for _, command := range commands {
		if command != "" {
			k.runInShell(command, env, st)
		}
	}
}

// optionValues returns the values given to the option letter among the options of a builtin that read
// them as getopt does: a cluster of letters, a value attached to the letter that takes one or the next
// word, the options ending at the first word that is not one or at `--`. valued lists the letters that
// take a value. opaque is true when an option word is built at run time, which may be any option.
func optionValues(words []string, letter byte, valued string) (values []string, opaque bool) {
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
			if word[index] == letter {
				values = append(values, value)
			}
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

// xargsReplacement is the replacement string of the xargs that starts words (`-I R`, `-IR`, `-i`, `-iR`,
// `--replace`, `--replace=R`, and `-J` of BSD), "" when it has none.
func xargsReplacement(words []string) string {
	valued := setOf("-a", "-d", "-E", "-L", "-n", "-P", "-s")
	replace := ""
	for position := 1; position < len(words); position++ {
		word := words[position]
		switch {
		case word == "-I" || word == "-J":
			if position+1 < len(words) {
				position++
				replace = words[position]
			}
		case strings.HasPrefix(word, "-I") || strings.HasPrefix(word, "-J"):
			replace = word[2:]
		case word == "-i" || word == "--replace":
			replace = "{}"
		case strings.HasPrefix(word, "--replace="):
			replace = strings.TrimPrefix(word, "--replace=")
		case strings.HasPrefix(word, "-i") && !strings.HasPrefix(word, "--"):
			replace = word[2:]
		case valued[word]:
			position++
		case !strings.HasPrefix(word, "-"), word == "--":
			return replace
		}
	}
	return replace
}
