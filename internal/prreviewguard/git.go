package prreviewguard

import (
	"regexp"
	"strings"
)

var (
	aliasPush        = regexp.MustCompile(`(?i)\b(?:push|send-pack)\b`)
	gitValueOptions  = setOf("--namespace", "--super-prefix", "--attr-source")
	gitRedirectFlags = []string{"--git-dir", "--work-tree"}
	gitConfigValue   = setOf("-f", "--file", "--blob", "--default", "-t", "--type")
	gitConfigUnset   = setOf("--unset", "--unset-all", "--add", "--replace-all", "--remove-section", "--rename-section")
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

// gitHit is the bypass Hit when `git <args>` pushes around the pre-push gate or rewrites
// core.hooksPath, else nil; with it, the directory the command runs in.
func (k *walker) gitHit(args []string, st *state, env *envFx) (h *hit, cwd string, cwdKnown bool) {
	cwd, cwdKnown = st.cwd, st.cwdKnown
	redirected := false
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
		switch {
		case arg == "-C":
			if !cwdKnown || hasDyn(value) || value == "" {
				cwd, cwdKnown = "", false
			} else {
				cwd = joinPath(cwd, k.expandUser(value))
			}
			index += 2
		case arg == "-c" || (strings.HasPrefix(arg, "-c") && len(arg) > 2 && !strings.HasPrefix(arg, "--")):
			setting := value
			if arg != "-c" {
				setting = arg[2:]
			}
			key, settingValue, _ := strings.Cut(setting, "=")
			switch lower := strings.ToLower(key); {
			case lower == "core.hookspath":
				reasons = append(reasons, "`git -c core.hooksPath=...` replaces the hooks of this push")
			case strings.HasPrefix(lower, "alias.") && aliasPush.MatchString(settingValue):
				reasons = append(reasons, "`git -c alias...` defines a git alias that pushes, which hides the push")
			}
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
			if name, _, _ := strings.Cut(setting, "="); strings.ToLower(name) == "core.hookspath" {
				reasons = append(reasons, "`git --config-env core.hooksPath=...` replaces the hooks of this push")
			}
			if arg == "--config-env" {
				index += 2
			} else {
				index++
			}
		case gitValueOptions[arg]:
			index += 2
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
	if redirected || env.gitDir || st.gitDir {
		cwd, cwdKnown = "", false
	}

	if subSet && hasDyn(sub) && k.a.pushMentioned {
		reasons = append(reasons, "the git subcommand is built at run time in a command that mentions push")
	}
	switch sub {
	case "send-pack":
		reasons = append(reasons, "`git send-pack` pushes without running the pre-push review gate")
	case "push":
		for _, arg := range rest {
			if arg == "--" {
				break
			}
			if isNoVerify(arg) {
				reasons = append(reasons, "`git push --no-verify` skips the pre-push review gate")
			}
		}
		if st.clear || env.clear {
			reasons = append(reasons, "CLAUDECODE is cleared for this push, which switches the pre-push review gate off")
		}
		if env.gitCfg || st.gitCfg {
			reasons = append(reasons, "GIT_CONFIG_* replaces the git configuration (and its core.hooksPath) for this push")
		}
	case "config":
		reasons = append(reasons, configReasons(rest)...)
	}
	if len(reasons) == 0 {
		return nil, cwd, cwdKnown
	}
	return &hit{action: actionBypass, argv: args, reason: dedupe(reasons) + ". Push without skipping the hooks."}, cwd, cwdKnown
}

func configReasons(rest []string) []string {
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
	switch {
	case len(positionals) > 0 && strings.EqualFold(positionals[0], "core.hookspath") && (len(positionals) > 1 || unset):
		return []string{"setting core.hooksPath replaces the hooks (and so the pre-push review gate) of every push"}
	case len(positionals) > 1 && strings.HasPrefix(strings.ToLower(positionals[0]), "alias.") &&
		aliasPush.MatchString(strings.Join(positionals[1:], " ")):
		return []string{"a git alias that pushes hides the push from this hook"}
	}
	return nil
}
