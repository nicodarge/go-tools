package claudegitshim

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// spawnEnv are the environment variables whose value git runs as a program or a shell command.
var spawnEnv = []string{"GIT_EDITOR", "GIT_SEQUENCE_EDITOR", "GIT_PAGER", "GIT_SSH_COMMAND", "GIT_SSH", "GIT_ASKPASS",
	"SSH_ASKPASS", "GIT_EXTERNAL_DIFF", "GIT_PROXY_COMMAND", "EDITOR", "VISUAL", "PAGER"}

// helperKeyPattern is the configuration key of a credential helper; the subsection may be empty
// (`[credential ""]`), which git reads as the key `credential..helper`.
const helperKeyPattern = `credential\.(.*\.)?helper`

// spawnConfig matches, in lower case, the configuration keys whose value git runs as a program or a
// shell command: the flat ones and the ones named by a section, a name the user picks and a variable.
// A subsection may be empty, so `.*` and not `.+` stands for it. It is the extended regular expression
// `git config --get-regexp` reads, so it holds no `(?:`.
const spawnConfig = `^(core\.(editor|pager|sshcommand|askpass|fsmonitor|gitproxy|alternaterefscommand)|sequence\.editor|pager\..+|` +
	helperKeyPattern + `|gpg\.(.*\.)?program|diff\.external|.+\.textconv|diff\..*\.command|` +
	`filter\..*\.(clean|smudge|process)|merge\..*\.driver|trailer\..*\.(cmd|command)|tar\..*\.command|` +
	`remote\..*\.(receivepack|uploadpack)|submodule\..*\.update|hook\..*\.command|(difftool|mergetool|browser|man)\..*\.(cmd|path)|` +
	`guitool\..*\.cmd|instaweb\.httpd|gpg\.ssh\.defaultkeycommand|uploadpack\.packobjectshook|gc\.recentobjectshook|` +
	`interactive\.difffilter|imap\.tunnel|sendemail\.(.*\.)?(smtpserver|tocmd|cccmd|headercmd|sendmailcmd))$`

var credentialHelperKey = regexp.MustCompile(`^` + helperKeyPattern + `$`)

// isGhCredentialHelper reports whether a configuration entry is the credential helper `gh auth setup-git`
// writes: a credential helper key whose value is exactly `!`, the absolute path of the real gh and
// `auth git-credential`. That helper only answers git's credential protocol, and its absolute path is the
// real gh, which no PATH entry can replace. Any other word, path, blank or shell character keeps the
// value refused; git trims an unquoted value of a configuration file, and a value from -c or the
// environment is compared as written.
func isGhCredentialHelper(key, value string) bool {
	if !credentialHelperKey.MatchString(key) {
		return false
	}
	for _, path := range compiledIn["gh"] {
		if value == "!"+path+" auth git-credential" {
			return true
		}
	}
	return false
}

// checkSpawners refuses a call that makes git start a shell command or a program that names git or gh,
// at the points where the shim can read it: the environment, the configuration git reads for this call
// (-c included), and the options of the subcommands that take a command. Git puts its own exec path,
// which holds the real git, first in the PATH of what it starts, so a git named there is not the shim.
func (s *Shim) checkSpawners(gitPath string, cmd gitCmd) string {
	for _, name := range spawnEnv {
		if value, set := lookupEnv(s.Env, name); set && value != "" {
			if reason := shellBodyReason(name, value); reason != "" {
				return reason
			}
		}
	}
	args := append(append([]string{}, cmd.globals...), "config", "-z", "--get-regexp", spawnConfig)
	out, code, err := s.run(gitTimeout, s.Cwd, gitPath, args...)
	switch {
	case err != nil:
		return "could not run git to read the commands it would start: " + err.Error()
	case code == 1:
	case code != 0:
		return fmt.Sprintf("git could not read the commands it would start (exit %d)", code)
	default:
		for _, entry := range strings.Split(out, "\x00") {
			key, value, _ := strings.Cut(entry, "\n")
			if key == "" || strings.TrimSpace(value) == "" || isGhCredentialHelper(key, value) {
				continue
			}
			if reason := shellBodyReason("the configuration "+key, strings.TrimPrefix(value, "!")); reason != "" {
				return reason
			}
		}
	}
	switch cmd.sub {
	case "rebase":
		for _, command := range optionValues("rebase", cmd.rest, "exec", 'x') {
			if reason := shellBodyReason("git rebase --exec", command); reason != "" {
				return reason
			}
		}
	case "bisect":
		if len(cmd.rest) > 0 && cmd.rest[0] == "run" {
			for _, arg := range cmd.rest[1:] {
				if namesGitOrGh(arg) {
					return fmt.Sprintf("git bisect run names git or gh (%q), which runs the real binary and not this shim", arg)
				}
			}
		}
	case "submodule":
		if len(cmd.rest) > 0 && cmd.rest[0] == "foreach" {
			var words []string
			options := true
			for _, arg := range cmd.rest[1:] {
				switch {
				case options && arg == "--":
					options = false
				case options && strings.HasPrefix(arg, "-"):
				default:
					options = false
					words = append(words, arg)
				}
			}
			if reason := shellBodyReason("git submodule foreach", strings.Join(words, " ")); reason != "" {
				return reason
			}
		}
	case "send-email":
		for _, command := range sendEmailCommands(cmd.rest) {
			if reason := shellBodyReason("git send-email", command); reason != "" {
				return reason
			}
		}
	case "filter-branch", "difftool":
		if reason := shellBodyReason("git "+cmd.sub, strings.Join(cmd.rest, " ")); reason != "" {
			return reason
		}
	}
	return ""
}

// sendEmailCommandOptions are the options of git send-email whose value it runs: through a shell for the
// commands (to, cc, header, sendmail), as a program for the mail server (--smtp-server takes a host or the path of a sendmail-like
// program, the twin of sendemail.smtpServer).
var sendEmailCommandOptions = []string{"to-cmd", "cc-cmd", "header-cmd", "sendmail-cmd", "smtp-server"}

// sendEmailOtherOptions are the send-email options that a name which starts one of sendEmailCommandOptions
// can equal: Getopt::Long takes the option a name spells in full over any it abbreviates.
var sendEmailOtherOptions = []string{"to", "cc"}

// sendEmailCommands are the values of the send-email options that name a command, with one or two dashes
// as Getopt::Long reads them, in any letter case, glued or apart. A name of two characters or more that starts
// one of them and is not another option counts as an abbreviation of it: send-email's own option table is
// longer than sendEmailCommandOptions, so a name that is ambiguous there is read as a command here, which
// only refuses more.
func sendEmailCommands(args []string) []string {
	var values []string
	for index := 0; index < len(args); index++ {
		arg := args[index]
		if arg == "--" {
			break
		}
		if !strings.HasPrefix(arg, "-") {
			continue
		}
		name, value, glued := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(arg, "-"), "-"), "=")
		if !namesSendEmailCommand(name) {
			continue
		}
		switch {
		case glued:
			values = append(values, value)
		case index+1 < len(args):
			index++
			values = append(values, args[index])
		}
	}
	return values
}

func namesSendEmailCommand(name string) bool {
	name = strings.ToLower(name)
	if (len(name) < 2 && name != "h") || slices.Contains(sendEmailOtherOptions, name) {
		return false
	}
	for _, option := range sendEmailCommandOptions {
		if strings.HasPrefix(option, name) {
			return true
		}
	}
	return false
}

// matchLong is the option of the subcommand a long option name stands for, spelled in full or as the one
// option it abbreviates; "" when it is none of them or an ambiguous prefix.
func matchLong(spec subSpec, name string) string {
	if _, ok := spec.long[name]; ok {
		return name
	}
	found := ""
	for option := range spec.long {
		if strings.HasPrefix(option, name) {
			if found != "" {
				return ""
			}
			found = option
		}
	}
	return found
}

// optionValues are the values the subcommand's long option (in full, glued or as an abbreviation) and its
// short option take in args, read the way skipsHooks reads them.
func optionValues(sub string, args []string, long string, short byte) []string {
	spec, ok := gitSpecs[sub]
	if !ok {
		return nil
	}
	var values []string
	index := 0
	for index < len(args) {
		arg := args[index]
		index++
		switch {
		case arg == "--":
			return values
		case strings.HasPrefix(arg, "--"):
			name, value, glued := strings.Cut(arg[2:], "=")
			option := matchLong(spec, name)
			switch {
			case option == long && glued:
				values = append(values, value)
			case option == long && index < len(args):
				values = append(values, args[index])
				index++
			case !glued && resolveLong(spec, name) == kindRequired:
				index++
			}
		case strings.HasPrefix(arg, "-") && len(arg) > 1:
			cluster := arg[1:]
			for position := 0; position < len(cluster); position++ {
				char := cluster[position]
				kind := spec.short[char]
				if kind == kindOptional {
					break
				}
				if kind != kindRequired {
					continue
				}
				switch {
				case position < len(cluster)-1:
					if char == short {
						values = append(values, cluster[position+1:])
					}
				case index < len(args):
					if char == short {
						values = append(values, args[index])
					}
					index++
				}
				break
			}
		}
	}
	return values
}
