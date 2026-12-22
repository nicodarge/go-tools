package claudegitshim

import (
	"fmt"
	"path/filepath"
	"strings"
)

var (
	hookedCommands  = setOf("push", "commit", "merge", "pull", "am", "rebase", "cherry-pick")
	managedCommands = setOf("push", "commit")
	// unhookedPushes send refs without running any hook.
	unhookedPushes = setOf("send-pack", "http-push")
)

// decideGit applies the git rules to args (without argv[0]): the refusal, or "" with the environment
// entries the exec'd git needs.
func (s *Shim) decideGit(args []string) (reason string, extra []string) {
	gitPath, err := s.realBinary("git")
	if err != nil {
		return err.Error(), nil
	}
	cmd, err := s.resolveGit(gitPath, args)
	if err != nil {
		return err.Error(), nil
	}
	if !cmd.info && cmd.sub != "" {
		if reason = s.checkSpawners(gitPath, cmd); reason != "" {
			return reason, nil
		}
	}
	if !cmd.info && unhookedPushes[cmd.sub] {
		return fmt.Sprintf("git %s pushes without running any hook; use git push", cmd.sub), nil
	}
	if !cmd.info && cmd.sub == "for-each-repo" {
		if reason = forEachRepoReason(cmd.rest); reason != "" {
			return reason, nil
		}
	}
	// git-subtree is a script whose own `git push` is the real binary, so the call that starts it is judged.
	subtreePush := cmd.sub == "subtree" && subtreeCommand(cmd.rest) == "push"
	if cmd.info || !hookedCommands[cmd.sub] && !subtreePush {
		return "", nil
	}
	if skipsHooks(cmd.sub, cmd.rest) {
		return fmt.Sprintf("git %s --no-verify (or -n, or an abbreviation) skips the managed hooks; commit and push "+
			"without it, and fix what the hooks report", cmd.sub), nil
	}
	if !managedCommands[cmd.sub] && !subtreePush {
		return "", nil
	}
	if reason = s.checkExecPath(gitPath, cmd); reason != "" {
		return reason, nil
	}
	if _, set := lookupEnv(s.Env, "GIT_TEMPLATE_DIR"); set {
		return "GIT_TEMPLATE_DIR is set, which replaces the hook templates of git; unset it", nil
	}
	if reason = s.checkHooksPath(gitPath, cmd); reason != "" {
		return reason, nil
	}
	if (cmd.sub == "push" || subtreePush) && !s.Profile.Sandbox {
		return "", []string{"CLAUDECODE=1"}
	}
	return "", nil
}

// forEachRepoReason refuses a git for-each-repo that runs anything but maintenance: it runs its arguments
// with the real git, in each repository of a configuration list, where no rule sees them.
func forEachRepoReason(args []string) string {
	const reason = "git for-each-repo runs its arguments with the real git, which this shim cannot judge; " +
		"only maintenance passes, so run the command in each repository"
	for index := 0; index < len(args); index++ {
		arg := args[index]
		name, _, glued := strings.Cut(arg, "=")
		switch {
		case arg == "-h" || arg == "--help":
			return ""
		case arg == "--" || arg == "--end-of-options":
			if index+1 < len(args) && args[index+1] != "maintenance" {
				return reason
			}
			return ""
		case len(name) > 2 && strings.HasPrefix("--config", name):
			if !glued {
				index++
			}
		case len(name) > 2 && (strings.HasPrefix("--keep-going", name) || strings.HasPrefix("--no-keep-going", name)):
		case arg == "maintenance":
			return ""
		default:
			return reason
		}
	}
	return ""
}

// subtreeValues are the long options of git subtree that take a value.
var subtreeValues = []string{"prefix", "annotate", "branch", "onto", "message"}

// subtreeCommand is the subcommand of git subtree: the first argument that is neither an option nor an
// option's value, as the `git rev-parse --parseopt` of git-subtree reads them.
func subtreeCommand(args []string) string {
	for index := 0; index < len(args); index++ {
		arg := args[index]
		switch {
		case arg == "--":
			if index+1 < len(args) {
				return args[index+1]
			}
			return ""
		case strings.HasPrefix(arg, "--"):
			name, _, glued := strings.Cut(arg[2:], "=")
			for _, option := range subtreeValues {
				if !glued && strings.HasPrefix(option, name) {
					index++
					break
				}
			}
		case len(arg) > 1 && arg[0] == '-':
			// -S takes its value glued only, so the rest of its cluster is that value.
			cluster, _, _ := strings.Cut(arg[1:], "S")
			if at := strings.IndexAny(cluster, "Pbm"); at >= 0 && at == len(arg)-2 {
				index++
			}
		default:
			return arg
		}
	}
	return ""
}

// checkHooksPath compares the core.hooksPath git itself would read for this command (same global options,
// same environment, same directory) with the managed hooks directory. One comparison covers -c,
// --config-env, GIT_CONFIG_*, GIT_CONFIG_PARAMETERS, HOME, XDG_CONFIG_HOME and a repository's own
// configuration. The sandbox profile compares it with the hooks_path of its profile file instead, which
// is unset unless the file names a directory.
func (s *Shim) checkHooksPath(gitPath string, cmd gitCmd) string {
	value, found, err := s.gitConfigValue(gitPath, cmd, "core.hooksPath")
	switch {
	case err != nil:
		return err.Error()
	case s.Profile.Sandbox && s.Profile.HooksPath == "":
		if found {
			return fmt.Sprintf("core.hooksPath is %q here, but this image sets none; "+
				"a -c, --config-env, GIT_CONFIG_*, HOME or repository setting replaces the hooks", value)
		}
		return ""
	case s.Profile.Sandbox && !found:
		return "core.hooksPath is not set here, so git would run no hook; it must be " + s.Profile.HooksPath + ", the hooks directory of this image"
	case s.Profile.Sandbox:
		if filepath.Clean(strings.TrimSpace(value)) != filepath.Clean(s.Profile.HooksPath) {
			return fmt.Sprintf("core.hooksPath is %q here, not the hooks directory %s of this image; "+
				"a -c, --config-env, GIT_CONFIG_*, HOME or repository setting replaces the hooks", value, s.Profile.HooksPath)
		}
		return ""
	case !found:
		return "core.hooksPath is not set here, so git would run no managed hook; it must be " + s.hooksDir()
	case filepath.Clean(strings.TrimSpace(value)) != filepath.Clean(s.hooksDir()):
		return fmt.Sprintf("core.hooksPath is %q here, not the managed hooks directory %s; "+
			"a -c, --config-env, GIT_CONFIG_*, HOME or repository setting replaces the hooks", value, s.hooksDir())
	}
	return ""
}

// checkExecPath refuses a GIT_EXEC_PATH or --exec-path=<dir> that names another directory than the one
// the real git finds its helper programs in. Git exports GIT_EXEC_PATH to everything it starts, so the
// variable is only a problem when it differs from `git --exec-path` run without it.
func (s *Shim) checkExecPath(gitPath string, cmd gitCmd) string {
	var candidates []struct{ what, value string }
	if cmd.execPath {
		candidates = append(candidates, struct{ what, value string }{"git --exec-path=", cmd.execDir})
	}
	if value, set := lookupEnv(s.Env, "GIT_EXEC_PATH"); set {
		candidates = append(candidates, struct{ what, value string }{"GIT_EXEC_PATH=", value})
	}
	if len(candidates) == 0 {
		return ""
	}
	env := make([]string, 0, len(s.Env))
	for _, kv := range s.Env {
		if key, _, _ := strings.Cut(kv, "="); key != "GIT_EXEC_PATH" {
			env = append(env, kv)
		}
	}
	out, code, err := s.runWith(env, gitTimeout, s.Cwd, gitPath, "--exec-path")
	if err != nil || code != 0 {
		return "could not read the exec path of the real git, so a replaced one cannot be checked"
	}
	actual := strings.TrimSpace(out)
	for _, c := range candidates {
		if c.value == "" || filepath.Clean(c.value) != filepath.Clean(actual) {
			return fmt.Sprintf("%s%q replaces the directory git finds its helper programs in (the real one is %s)", c.what, c.value, actual)
		}
	}
	return ""
}
