package prreviewguard

import (
	"regexp"
	"strings"
)

// A builtin that fails stops the `&&` chain it ends: what follows it, a cd included, does not run, and the
// directory stays. Each function below is true only for a call that bash accepts whatever the shell's state
// is; any other call is read as one that may fail.

var (
	aliasName     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	unsetName     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	signalName    = regexp.MustCompile(`(?i)^(?:(?:SIG)?(?:HUP|INT|QUIT|ILL|TRAP|ABRT|BUS|FPE|USR1|SEGV|USR2|PIPE|ALRM|TERM|CHLD|CONT|TSTP|TTIN|TTOU|URG|XCPU|XFSZ|VTALRM|PROF|WINCH|IO|PWR|SYS)|EXIT|ERR|DEBUG|RETURN|[0-9]|[12][0-9]|3[01])$`)
	setFlags      = regexp.MustCompile(`^[-+][abefhkmnptuvxBCEHPT]+$`)
	readonlyWords = regexp.MustCompile(`(?i)\breadonly\b|\b(?:declare|typeset|local)\b[^\n;&|]*(?:[ \t]-[a-zA-Z]*r|[$\x60])`)
)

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
