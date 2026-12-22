package claudegitshim

import (
	"errors"
	"fmt"
	"strings"
)

// gitCmd is a git command line split at its subcommand.
type gitCmd struct {
	globals  []string // the global options as typed, with their values
	sub      string
	rest     []string
	execPath bool   // --exec-path=<path> was given
	execDir  string // its value
	info     bool   // an informational option (--version, --help, ...) ended the global options
}

var (
	gitValueGlobals = map[string]bool{"-C": true, "-c": true, "--git-dir": true, "--work-tree": true, "--namespace": true,
		"--super-prefix": true, "--attr-source": true, "--config-env": true, "--shallow-file": true}
	gitGluedGlobals = map[string]bool{"--git-dir": true, "--work-tree": true, "--namespace": true, "--super-prefix": true,
		"--attr-source": true, "--config-env": true}
	gitFlagGlobals = map[string]bool{"--bare": true, "--no-replace-objects": true, "--literal-pathspecs": true,
		"--no-literal-pathspecs": true, "--glob-pathspecs": true, "--noglob-pathspecs": true, "--icase-pathspecs": true,
		"--no-optional-locks": true, "--no-lazy-fetch": true, "--no-advice": true}
	gitPagerGlobals = map[string]bool{"-p": true, "--paginate": true, "-P": true, "--no-pager": true}
	gitInfoGlobals  = map[string]bool{"--version": true, "-v": true, "--help": true, "-h": true, "--html-path": true,
		"--man-path": true, "--info-path": true, "--exec-path": true}
)

// parseGitGlobals reads git's global options as handle_options does. An option it does not know is an
// error: git would refuse it, and guessing whether it takes a value could hide the subcommand.
func parseGitGlobals(args []string) (gitCmd, error) {
	var cmd gitCmd
	index := 0
	for index < len(args) {
		arg := args[index]
		name, _, glued := strings.Cut(arg, "=")
		switch {
		case !strings.HasPrefix(arg, "-"):
			cmd.sub = arg
			cmd.rest = args[index+1:]
			return cmd, nil
		case gitInfoGlobals[arg]:
			cmd.info = true
			return cmd, nil
		case gitValueGlobals[arg]:
			if index+1 >= len(args) {
				return cmd, fmt.Errorf("git option %s is missing its value", arg)
			}
			cmd.globals = append(cmd.globals, arg, args[index+1])
			index += 2
		case glued && gitGluedGlobals[name]:
			cmd.globals = append(cmd.globals, arg)
			index++
		case glued && name == "--exec-path":
			cmd.execPath = true
			cmd.execDir = strings.TrimPrefix(arg, "--exec-path=")
			cmd.globals = append(cmd.globals, arg)
			index++
		case glued && name == "--list-cmds":
			cmd.info = true
			return cmd, nil
		case gitPagerGlobals[arg]:
			index++
		case gitFlagGlobals[arg]:
			cmd.globals = append(cmd.globals, arg)
			index++
		default:
			return cmd, fmt.Errorf("git option %s is not one this shim knows how to read", arg)
		}
	}
	return cmd, nil
}

// splitCmdline splits an alias the way git's split_cmdline does.
func splitCmdline(text string) ([]string, error) {
	var words []string
	var word strings.Builder
	inWord := false
	var quote rune
	escaped := false
	for _, c := range text {
		switch {
		case escaped:
			word.WriteRune(c)
			escaped = false
		case c == '\\' && quote != '\'':
			escaped, inWord = true, true
		case quote != 0:
			if c == quote {
				quote = 0
			} else {
				word.WriteRune(c)
			}
		case c == '\'' || c == '"':
			quote, inWord = c, true
		case c == ' ' || c == '\t' || c == '\n':
			if inWord {
				words = append(words, word.String())
				word.Reset()
				inWord = false
			}
		default:
			word.WriteRune(c)
			inWord = true
		}
	}
	if quote != 0 || escaped {
		return nil, errors.New("an alias has an unclosed quote")
	}
	if inWord {
		words = append(words, word.String())
	}
	return words, nil
}

func setOf(items ...string) map[string]bool {
	out := make(map[string]bool, len(items))
	for _, item := range items {
		out[item] = true
	}
	return out
}

const maxAliasDepth = 10

// resolveGit parses args and expands the aliases of the subcommand (git expands them itself when it
// runs), so that the rules judge the command that really runs. A shell alias (`!cmd`) is left alone: the
// git it runs goes through the shim again.
func (s *Shim) resolveGit(gitPath string, args []string) (gitCmd, error) {
	seen := map[string]bool{}
	for depth := 0; ; depth++ {
		cmd, err := parseGitGlobals(args)
		if err != nil {
			return cmd, err
		}
		if cmd.info || cmd.sub == "" || seen[cmd.sub] {
			return cmd, nil
		}
		builtin, listErr := s.isBuiltin(gitPath, cmd.sub)
		if listErr != nil || builtin {
			return cmd, listErr
		}
		external, listErr := s.isExternal(gitPath, cmd)
		if listErr != nil || external {
			return cmd, listErr
		}
		if depth >= maxAliasDepth {
			return cmd, errors.New("git aliases nest too deep to read")
		}
		seen[cmd.sub] = true
		value, found, err := s.gitConfigValue(gitPath, cmd, "alias."+cmd.sub)
		if err != nil {
			return cmd, err
		}
		if !found {
			return cmd, s.checkAutocorrect(gitPath, cmd)
		}
		if body, shell := strings.CutPrefix(value, "!"); shell {
			if reason := shellBodyReason("the git alias "+cmd.sub, body); reason != "" {
				return cmd, errors.New(reason)
			}
			return cmd, nil
		}
		words, err := splitCmdline(value)
		if err != nil {
			return cmd, err
		}
		if len(words) == 0 {
			return cmd, fmt.Errorf("the git alias %s is empty", cmd.sub)
		}
		args = append(append(append([]string{}, cmd.globals...), words...), cmd.rest...)
	}
}

// listCommands is `git <globals> --list-cmds=groups` of the git the call runs: one command name per line.
func (s *Shim) listCommands(gitPath, groups string, globals ...string) (map[string]bool, error) {
	args := append(append([]string{}, globals...), "--list-cmds="+groups)
	key := strings.Join(args, "\x00")
	if known, ok := s.listed[key]; ok {
		return known, nil
	}
	out, code, err := s.run(gitTimeout, s.Cwd, gitPath, args...)
	switch {
	case err != nil:
		return nil, fmt.Errorf("could not run git to list its commands: %w", err)
	case code != 0:
		return nil, fmt.Errorf("git could not list its commands (exit %d)", code)
	}
	known := setOf(strings.Fields(out)...)
	if s.listed == nil {
		s.listed = map[string]map[string]bool{}
	}
	s.listed[key] = known
	return known, nil
}

// isBuiltin reports whether name is a built-in command of git. Git runs one before it looks at an
// alias, the deprecated built-ins apart. The commands the rules judge are built in for certain and need
// no list.
func (s *Shim) isBuiltin(gitPath, name string) (bool, error) {
	if hookedCommands[name] {
		return true, nil
	}
	builtins, err := s.listCommands(gitPath, "builtins")
	return builtins[name], err
}

// isExternal reports whether git finds a git-<name> program, in its exec path or in PATH, which it also
// runs before it looks at an alias of that name.
func (s *Shim) isExternal(gitPath string, cmd gitCmd) (bool, error) {
	var globals []string
	if cmd.execPath {
		globals = []string{"--exec-path=" + cmd.execDir}
	}
	known, err := s.listCommands(gitPath, "main,others", globals...)
	return known[cmd.sub], err
}

// checkAutocorrect refuses a subcommand git does not know when help.autocorrect would run a command
// it guesses, which may be a push.
func (s *Shim) checkAutocorrect(gitPath string, cmd gitCmd) error {
	value, _, err := s.gitConfigValue(gitPath, cmd, "help.autocorrect")
	if err != nil {
		return err
	}
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "never", "show", "prompt", "0", "false", "no", "off":
		return nil
	}
	return fmt.Errorf("git %s is not a command and help.autocorrect would run the one it guesses", cmd.sub)
}

// gitConfigValue is `git <globals> config --get key` as git itself reads the configuration.
func (s *Shim) gitConfigValue(gitPath string, cmd gitCmd, key string) (value string, found bool, err error) {
	args := append(append([]string{}, cmd.globals...), "config", "--get", key)
	out, code, runErr := s.run(gitTimeout, s.Cwd, gitPath, args...)
	switch {
	case runErr != nil:
		return "", false, fmt.Errorf("could not run git to read %s: %w", key, runErr)
	case code == 0:
		return strings.TrimRight(out, "\n"), true, nil
	case code == 1:
		return "", false, nil
	}
	return "", false, fmt.Errorf("git could not read %s (exit %d)", key, code)
}
