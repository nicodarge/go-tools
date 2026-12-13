package prreviewguard

import (
	"regexp"
	"slices"
	"strings"

	"github.com/nicodarge/go-tools/internal/reviewverdict"
)

var (
	aliasPush        = regexp.MustCompile(`(?i)\b(?:push|send-pack)\b`)
	gitValueOptions  = setOf("--namespace", "--super-prefix", "--attr-source")
	gitRedirectFlags = []string{"--git-dir", "--work-tree"}
	gitConfigValue   = setOf("-f", "--file", "--blob", "--default", "-t", "--type")
	gitConfigUnset   = setOf("--unset", "--unset-all", "--add", "--replace-all", "--remove-section", "--rename-section")
	gitConfigVerbs   = setOf("set", "unset", "get", "list", "edit", "rename-section", "remove-section")
	riskyConfigKeys  = []string{"alias.", "include.", "includeif.", "init.templatedir"}

	// commandKeys are the configuration keys whose value git runs as a command.
	commandKeys = setOf("core.sshcommand", "core.editor", "core.pager", "core.askpass", "core.fsmonitor", "core.gitproxy",
		"sequence.editor", "diff.external", "gpg.program", "credential.helper", "instaweb.httpd")
	filterFlag = regexp.MustCompile(`^--(?:tree|index|env|msg|commit|parent|tag-name)-filter(?:=|$)`)
)

func isNoVerify(arg string) bool {
	return len(arg) >= 6 && strings.HasPrefix(arg, "--no-v") && strings.HasPrefix("--no-verify", arg)
}

func isRedirectFlag(arg string) bool {
	for _, option := range gitRedirectFlags {
		if arg == option {
			return true
		}
	}
	return false
}

func hasRedirectPrefix(arg string) bool {
	for _, option := range gitRedirectFlags {
		if strings.HasPrefix(arg, option+"=") {
			return true
		}
	}
	return false
}

// riskyConfigText is true for text that names a configuration key through which git runs a command
// the guard does not read (an alias), or reads another configuration file (include, includeIf) or the
// templates a new clone takes its hooks from, or that is built at run time.
func riskyConfigText(text string) bool {
	if hasDyn(text) {
		return true
	}
	lower := strings.ToLower(text)
	for _, key := range riskyConfigKeys {
		if strings.Contains(lower, key) {
			return true
		}
	}
	return false
}

// optionLike is true for a word that may be taken as an option: it starts with a dash or with a
// run-time expansion that may spell one.
func optionLike(arg string) bool {
	return strings.HasPrefix(arg, "-") || startsDyn(arg)
}

// settingReasons are the reasons a git configuration setting, given with -c, --config-env or `git
// config`, makes the push or the hooks the guard protects unreadable. from names how it was given.
func (k *walker) settingReasons(key, value, from string, st *state, env *envFx) []string {
	lower := strings.ToLower(key)
	k.settingRuns(key, value, st, env)
	switch {
	case hasDyn(key):
		return []string{"a git configuration key built at run time may set core.hooksPath or an alias that pushes"}
	case lower == "core.hookspath":
		switch from {
		case "config":
			return []string{"setting core.hooksPath replaces the hooks (and so the pre-push review gate) of every push"}
		case "--config-env":
			return []string{"`git --config-env core.hooksPath=...` replaces the hooks of this push"}
		}
		return []string{"`git -c core.hooksPath=...` replaces the hooks of this push"}
	case strings.HasPrefix(lower, "alias."):
		switch {
		case strings.HasPrefix(value, "!"):
			k.script(value[1:], inherit(st, env, false))
			return []string{"a git alias that runs a shell command hides what it runs from this hook"}
		case hasDyn(value) || aliasPush.MatchString(value):
			if from == "config" {
				return []string{"a git alias that pushes hides the push from this hook"}
			}
			return []string{"`git -c alias...` defines a git alias that pushes, which hides the push"}
		}
	case strings.HasPrefix(lower, "include.") || strings.HasPrefix(lower, "includeif.") || lower == "init.templatedir":
		return []string{"a git configuration that includes another file or sets the template directory can replace core.hooksPath"}
	}
	return nil
}

// gitHit is the bypass Hit when `git <args>` pushes around the pre-push gate or rewrites
// core.hooksPath, else nil; with it, the directory the command runs in.
func (k *walker) gitHit(args []string, st *state, env *envFx) (h *hit, cwd string, cwdKnown bool) {
	cwd, cwdKnown = st.cwd, st.cwdKnown
	redirected := false
	blindAt := -1
	var reasons []string
	sub := ""
	subSet := false
	index := 0
	for index < len(args) && !subSet {
		arg := args[index]
		value := ""
		if index+1 < len(args) {
			value = args[index+1]
		}
		if blindAt < 0 && (arg == "-C" || arg == "-c" || arg == "--config-env" || gitValueOptions[arg] || isRedirectFlag(arg)) {
			switch {
			case k.a.mayShift(value) && k.a.globOpens(value, slices.Values(globTriggers)):
				blindAt = index // the value is itself in args[blindAt+1:]: it may be several words
			case k.a.mayVanish(value):
				blindAt = index + 1
			}
		}
		switch {
		case arg == "-C":
			moved := ""
			ok := cwdKnown && !hasDyn(value) && value != ""
			if ok {
				moved, ok = physicalPath(cwd, k.expandUser(value))
			}
			if ok {
				cwd = moved
			} else {
				cwd, cwdKnown = "", false
			}
			index += 2
		case arg == "-c" || (strings.HasPrefix(arg, "-c") && len(arg) > 2 && !strings.HasPrefix(arg, "--")):
			setting := value
			if arg != "-c" {
				setting = arg[2:]
			}
			key, settingValue, _ := strings.Cut(setting, "=")
			reasons = append(reasons, k.settingReasons(key, settingValue, "-c", st, env)...)
			if arg == "-c" {
				index += 2
			} else {
				index++
			}
		case isRedirectFlag(arg) || hasRedirectPrefix(arg):
			redirected = true
			if isRedirectFlag(arg) {
				index += 2
			} else {
				index++
			}
		case arg == "--config-env" || strings.HasPrefix(arg, "--config-env="):
			setting := value
			if arg != "--config-env" {
				_, setting, _ = strings.Cut(arg, "=")
			}
			name, _, _ := strings.Cut(setting, "=")
			reasons = append(reasons, k.settingReasons(name, k.a.addDyn("$ENV"), "--config-env", st, env)...)
			if arg == "--config-env" {
				index += 2
			} else {
				index++
			}
		case gitValueOptions[arg]:
			index += 2
		case strings.HasPrefix(arg, "-") && hasDyn(cutAt(arg, "=")):
			if blindAt < 0 {
				blindAt = index
			}
			redirected = true
			if index+1 < len(args) {
				key, settingValue, _ := strings.Cut(args[index+1], "=")
				reasons = append(reasons, k.settingReasons(key, settingValue, "-c", st, env)...)
			}
			index++
		case strings.HasPrefix(arg, "-"):
			index++
		default:
			sub, subSet = arg, true
			index++
		}
	}
	var rest []string
	if index < len(args) {
		rest = args[index:]
	}
	if blindAt >= 0 && slices.ContainsFunc(args[blindAt+1:], func(word string) bool {
		return word == "push" || word == "send-pack" || word == "config" || hasDyn(word)
	}) {
		reasons = append(reasons, "a git option built at run time may take the next word as its value, which hides a push; "+
			"quote the value (`-C \"$dir\"`) so it stays one word")
	}
	if redirected || env.gitDir || st.gitDir {
		cwd, cwdKnown = "", false
	}

	if subSet && hasDyn(sub) && k.a.pushMentioned {
		reasons = append(reasons, "the git subcommand is built at run time in a command that mentions push")
	}
	hiddenReason := env.hidden
	if hiddenReason == "" {
		hiddenReason = st.hidden
	}
	if hiddenReason == "" {
		hiddenReason = k.a.textFallback()
	}
	if hiddenReason != "" {
		reasons = append(reasons, hiddenReason)
	}
	if k.a.configExpanded {
		env.gitCfg = true
	}
	if env.gitAlias || st.gitAlias {
		reasons = append(reasons, "GIT_CONFIG_* defines a git alias, an include or a run-time key, which can hide a push")
	}
	k.gitRuns(sub, rest, st, env)
	ours := false
	switch {
	case sub == "send-pack" || sub == "push" || (subSet && hasDyn(sub)):
		var pushReasons []string
		pushReasons, ours = pushReasonsOf(sub, rest, st, env)
		reasons = append(reasons, pushReasons...)
	case sub == "config":
		reasons = append(reasons, k.configReasons(rest, st, env)...)
	}
	if len(reasons) == 0 {
		return nil, cwd, cwdKnown
	}
	return &hit{action: actionBypass, argv: args, ours: ours || (hiddenReason != "" && k.a.ourMentioned), reason: dedupe(reasons) + ". Push without skipping the hooks."}, cwd, cwdKnown
}

// gitRuns reads the strings that git itself runs as commands: the commands of rebase --exec, bisect run,
// submodule foreach, the filters of filter-branch, difftool --extcmd, the commands of send-email
// (--to-cmd, --cc-cmd, --header-cmd, --sendmail-cmd, --smtp-server), and the programs that fetch, clone and push run on
// the other side (--upload-pack, --receive-pack, --exec, clone -u).
func (k *walker) gitRuns(sub string, rest []string, st *state, env *envFx) {
	run := func(text string) {
		if text != "" {
			k.script(text, inherit(st, env, false))
		}
	}
	for index, arg := range rest {
		if arg == "--" {
			break
		}
		value := ""
		if index+1 < len(rest) {
			value = rest[index+1]
		}
		name, glued, hasGlued := strings.Cut(arg, "=")
		switch {
		case strings.HasPrefix(arg, "ext::"):
			run(strings.TrimPrefix(arg, "ext::"))
		case hasGlued && (name == "--exec" || name == "--upload-pack" || name == "--receive-pack" || name == "--extcmd" ||
			filterFlag.MatchString(arg) || (sub == "send-email" && isMailCmdFlag(arg))):
			run(glued)
		case arg == "--exec" || arg == "--upload-pack" || arg == "--receive-pack" || arg == "--extcmd" || filterFlag.MatchString(arg) || (sub == "send-email" && isMailCmdFlag(arg)):
			run(value)
		case sub == "rebase" && arg == "-x", sub == "difftool" && arg == "-x", sub == "clone" && arg == "-u":
			run(value)
		case sub == "rebase" && strings.HasPrefix(arg, "-x") && !strings.HasPrefix(arg, "--"):
			run(arg[2:])
		}
	}
	switch {
	case sub == "bisect" && len(rest) > 1 && rest[0] == "run":
		inner := *st
		k.simple(rest[1:], nil, &envFx{}, &inner, nil)
	case sub == "submodule":
		for index, arg := range rest {
			if arg == "foreach" {
				var command []string
				for _, w := range rest[index+1:] {
					if !strings.HasPrefix(w, "-") || len(command) > 0 {
						command = append(command, w)
					}
				}
				run(strings.Join(command, " "))
			}
		}
	}
}

// pushReasonsOf are the reasons a `git push`, a `git send-pack` or a git command whose subcommand is
// built at run time (which may be either) goes around the pre-push gate, and whether it names a nicodarge
// repository as its destination.
func pushReasonsOf(sub string, rest []string, st *state, env *envFx) (reasons []string, ours bool) {
	if sub == "send-pack" {
		reasons = append(reasons, "`git send-pack` pushes without running the pre-push review gate")
	}
	for _, arg := range rest {
		if arg == "--" {
			break
		}
		if isNoVerify(arg) {
			reasons = append(reasons, "`git push --no-verify` skips the pre-push review gate")
		}
		if hasDyn(arg) && optionLike(arg) {
			reasons = append(reasons, "a push argument is built at run time and may be --no-verify; use a literal branch name")
		}
	}
	for _, arg := range rest {
		_, url, hasValue := strings.Cut(arg, "=")
		if reviewverdict.OriginPattern.MatchString(arg) || (hasValue && strings.HasPrefix(arg, "--repo=") && reviewverdict.OriginPattern.MatchString(url)) {
			ours = true
		}
	}
	if sub != "send-pack" {
		if st.clear || env.clear {
			reasons = append(reasons, "CLAUDECODE is cleared for this push, which switches the pre-push review gate off")
		}
		if env.gitCfg || st.gitCfg {
			reasons = append(reasons, "GIT_CONFIG_* replaces the git configuration (and its core.hooksPath) for this push")
		}
	}
	return reasons, ours
}

// configReasons are the reasons `git config <rest>` rewrites core.hooksPath, an alias, an include or the
// template directory.
func (k *walker) configReasons(rest []string, st *state, env *envFx) []string {
	var positionals []string
	unset, skip := false, false
	for _, arg := range rest {
		switch {
		case skip:
			skip = false
		case gitConfigValue[arg]:
			skip = true
		case gitConfigUnset[arg]:
			unset = true
		case !strings.HasPrefix(arg, "-"):
			positionals = append(positionals, arg)
		}
	}
	writes := false
	if len(positionals) > 0 && gitConfigVerbs[positionals[0]] {
		writes = positionals[0] == "set" || positionals[0] == "unset"
		unset = unset || positionals[0] == "unset"
		positionals = positionals[1:]
	}
	if len(positionals) == 0 || (!writes && !unset && len(positionals) <= 1) {
		return nil
	}
	return k.settingReasons(positionals[0], strings.Join(positionals[1:], " "), "config", st, env)
}

// mailCmdOptions are the options of git send-email whose value it runs: through a shell for the commands
// (to, cc, header, sendmail), as a program for the mail server (--smtp-server takes a host or the path of a sendmail-like
// program, the twin of sendemail.smtpServer).
var mailCmdOptions = []string{"to-cmd", "cc-cmd", "header-cmd", "sendmail-cmd", "smtp-server"}

// mailOtherOptions are the send-email options that a name which starts one of mailCmdOptions can equal:
// Getopt::Long takes the option a name spells in full over any it abbreviates.
var mailOtherOptions = []string{"to", "cc"}

// isMailCmdFlag is true for one of mailCmdOptions with one or two dashes, glued to its value or not, in any
// letter case, or for a name of two characters or more (or `h`, which only --header-cmd starts) that starts one and is not another option: Getopt::Long
// ignores case and takes an abbreviation. The shortest abbreviation that names one is longer for most of them
// (`--to-c` is ambiguous with `--to-cover`), so this refuses more than send-email runs.
func isMailCmdFlag(arg string) bool {
	if !strings.HasPrefix(arg, "-") {
		return false
	}
	name, _, _ := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(arg, "-"), "-"), "=")
	name = strings.ToLower(name)
	if (len(name) < 2 && name != "h") || slices.Contains(mailOtherOptions, name) {
		return false
	}
	for _, option := range mailCmdOptions {
		if strings.HasPrefix(option, name) {
			return true
		}
	}
	return false
}
