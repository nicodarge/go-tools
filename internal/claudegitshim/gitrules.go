package claudegitshim

import (
	"fmt"
	"strings"
)

var (
	hookedCommands  = setOf("push", "commit", "merge", "am", "rebase", "cherry-pick")
	managedCommands = setOf("push", "commit")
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
	if cmd.info || !hookedCommands[cmd.sub] {
		return "", nil
	}
	if skipsHooks(cmd.sub, cmd.rest) {
		return fmt.Sprintf("git %s --no-verify (or -n, or an abbreviation) skips the managed hooks; commit and push "+
			"without it, and fix what the hooks report", cmd.sub), nil
	}
	if !managedCommands[cmd.sub] {
		return "", nil
	}
	if cmd.execPath {
		return "git --exec-path=<dir> replaces the directory git finds its helper programs in", nil
	}
	for _, name := range []string{"GIT_EXEC_PATH", "GIT_TEMPLATE_DIR"} {
		if _, set := lookupEnv(s.Env, name); set {
			return name + " is set, which replaces the helper programs or the hook templates of git; unset it", nil
		}
	}
	if reason = s.checkHooksPath(gitPath, cmd); reason != "" {
		return reason, nil
	}
	if cmd.sub == "push" && !s.Profile.Sandbox {
		return "", []string{"CLAUDECODE=1"}
	}
	return "", nil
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
		if strings.TrimSpace(value) != s.Profile.HooksPath {
			return fmt.Sprintf("core.hooksPath is %q here, not the hooks directory %s of this image; "+
				"a -c, --config-env, GIT_CONFIG_*, HOME or repository setting replaces the hooks", value, s.Profile.HooksPath)
		}
		return ""
	case !found:
		return "core.hooksPath is not set here, so git would run no managed hook; it must be " + s.hooksDir()
	case strings.TrimSpace(value) != s.hooksDir():
		return fmt.Sprintf("core.hooksPath is %q here, not the managed hooks directory %s; "+
			"a -c, --config-env, GIT_CONFIG_*, HOME or repository setting replaces the hooks", value, s.hooksDir())
	}
	return ""
}
