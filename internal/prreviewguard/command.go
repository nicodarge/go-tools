package prreviewguard

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	assignment     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*\+?=`)
	gitConfigEnv   = regexp.MustCompile(`^GIT_CONFIG_(?:GLOBAL|SYSTEM|PARAMETERS|COUNT|KEY_\d+|VALUE_\d+)$`)
	shellCFlag     = regexp.MustCompile(`^-[A-Za-z]*c[A-Za-z]*$`)
	shellStdinFlag = regexp.MustCompile(`^-[A-Za-z]*s[A-Za-z]*$`)
	envChdirFlag   = regexp.MustCompile(`^-[i0v]*C`)
	envSplitFlag   = regexp.MustCompile(`^(?:-[A-Za-z]*S|--split-string=)`)
	sudoChdirFlag  = regexp.MustCompile(`^-[AbEHhKklnPSsv]*D`)
	physicalFlag   = regexp.MustCompile(`^[-+][A-Za-z]*P[A-Za-z]*$`)
	hasSpace       = regexp.MustCompile(`\s`)
	plainWord      = regexp.MustCompile(`^[A-Za-z0-9_./=:@%+,-]+$`)
	sendingWord    = regexp.MustCompile(`^(?:-[A-Za-z]*[fFX]|--(?:field|raw-field|method|input)(?:=|$))`)
)

var wrappers = setOf("env", "command", "exec", "sudo", "doas", "nohup", "nice", "ionice", "timeout", "builtin", "xargs",
	"stdbuf", "setsid", "chronic", "su", "sg", "runuser", "flock", "watch", "script", "parallel", "setpriv", "numactl",
	"taskset", "chrt", "systemd-run", "unshare", "nsenter", "chroot", "fakeroot", "proxychains", "tsocks", "strace", "ltrace")

// resetters start the command in an environment of their own, without the variables of the session.
var resetters = setOf("sudo", "doas", "su", "runuser")

var shells = setOf("bash", "sh", "zsh", "dash", "ksh", "ash", "fish", "busybox", "csh", "tcsh", "rbash", "ksh93", "mksh",
	"yash", "posh", "sash")

// printers take their arguments as text, so a git or gh among them is not a command.
var printers = setOf("echo", "printf", "grep", "egrep", "fgrep", "rg", "which", "type", "whereis", "man", "help",
	"apropos", "test", "[", "read", "ssh", "scp", "rsync", "cat", "head", "tail", "wc", "ls", "stat", "file", "diff", "cmp",
	"less", "more", "sed", "awk", "tee", "jq", "mkdir", "rm", "touch", "sleep", "date")

func baseName(word string) string {
	return word[strings.LastIndex(word, "/")+1:]
}

func (k *walker) expandUser(path string) string {
	switch {
	case path == "~":
		return k.a.home
	case strings.HasPrefix(path, "~/") && k.a.home != "":
		return filepath.Join(k.a.home, path[2:])
	}
	return path
}

func joinPath(base, path string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Clean(filepath.Join(base, path))
}

// physicalPath is where the kernel takes path from base: symbolic links resolved before each `..`,
// which is how git -C and cd -P read it and not how joinPath does.
func physicalPath(base, path string) (string, bool) {
	target := path
	if !filepath.IsAbs(path) {
		resolved, err := filepath.EvalSymlinks(base)
		if err != nil {
			return "", false
		}
		target = resolved + string(filepath.Separator) + path
	}
	out, err := filepath.EvalSymlinks(target)
	return out, err == nil
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// relativeToCDPATH is true for a cd target that CDPATH may redirect: a relative one not spelled
// with a leading `.` or `..`.
func relativeToCDPATH(target string) bool {
	return !filepath.IsAbs(target) && target != "." && target != ".." &&
		!strings.HasPrefix(target, "./") && !strings.HasPrefix(target, "../")
}

func (k *walker) changeDir(args []string, st *state) bool {
	if k.a.cdLost || st.cdLost {
		st.cwd, st.cwdKnown = "", false
		return false
	}
	rest := args
	physical, explicit := false, false
options:
	for len(rest) > 0 {
		switch rest[0] {
		case "-L":
			physical, explicit = false, true
		case "-P":
			physical, explicit = true, true
		case "-e":
		case "--":
			rest = rest[1:]
			break options
		default:
			break options
		}
		rest = rest[1:]
	}
	switch {
	case len(rest) == 0:
		st.cwd, st.cwdKnown = k.a.home, k.a.home != "" && !k.a.touches(k.a.home)
		if !st.cwdKnown {
			st.cwd = ""
		}
	case len(rest) == 1 && !strings.HasPrefix(rest[0], "-") && !hasDyn(rest[0]) && !strings.ContainsAny(rest[0], "$`*?[{ \t\n"):
		target := k.expandUser(rest[0])
		if (k.a.cdpath && relativeToCDPATH(target)) || (k.a.physical && !explicit) {
			st.cwd, st.cwdKnown = "", false
			return false
		}
		switch {
		case st.cwdKnown && physical:
			resolved, ok := physicalPath(st.cwd, target)
			if !ok {
				st.cwd, st.cwdKnown = "", false
				return false
			}
			target = resolved
		case st.cwdKnown:
			target = joinPath(st.cwd, target)
		case filepath.IsAbs(target) && !physical:
			target = filepath.Clean(target)
		case filepath.IsAbs(target):
			resolved, ok := physicalPath("/", target)
			if !ok {
				st.cwd, st.cwdKnown = "", false
				return false
			}
			target = resolved
		default:
			st.cwd, st.cwdKnown = "", false
			return false
		}
		if isDir(target) && !k.a.touches(target) {
			st.cwd, st.cwdKnown = target, true
		} else {
			st.cwd, st.cwdKnown = "", false
		}
	default:
		st.cwd, st.cwdKnown = "", false
	}
	return st.cwdKnown
}
