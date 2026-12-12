package prreviewguard

import (
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"
)

// A file that spells a pull request to open or a way around the hooks is a script the guard cannot read
// as one unless a shell runs it: any other command may run a file (an interpreter, make, npm, a tool
// that takes a program or a hook as an option), and the list of them is not one the guard can hold. So
// such a write is refused when any other command of the command may run it, and the commands that are
// known not to (readers, the commands that only move or change a file, git and gh, which are judged on
// their own) and the shells (read as the script they run) are the ones that do not count.

const maxUses = 512

type useKind int

const (
	useOther useKind = iota
	useSlash
)

// cmdUse is a command that may run a file: its words, the state it runs in and the name of its command.
type cmdUse struct {
	words []string
	st    state
	name  string
	kind  useKind
}

// inertCommands are the commands that cannot run a file given to them as an operand or as an option.
var inertCommands = setOf("cat", "head", "tail", "less", "more", "tac", "nl", "grep", "egrep", "fgrep", "rg", "ls", "stat",
	"file", "wc", "diff", "cmp", "sha1sum", "sha256sum", "sha512sum", "md5sum", "cksum", "chmod", "chown", "chgrp", "rm",
	"rmdir", "mkdir", "touch", "mktemp", "cp", "mv", "ln", "install", "tee", "dd", "curl", "wget", "echo", "printf", "true",
	"false", ":", "test", "[", "[[", "cd", "pushd", "popd", "pwd", "export", "unset", "set", "shopt", "read", "readonly",
	"local", "declare", "typeset", "let", "sleep", "date", "basename", "dirname", "realpath", "readlink", "which", "type",
	"git", "gh", "hub", "sed", "cut", "tr", "uniq", "jq", "id", "whoami", "uname", "hostname", "exit", "return", "wait", "kill",
	"mkfifo", "sync", "umask", "ulimit", "hash", "trap", "alias", "unalias", "source", ".")

// wellKnownRuns are the files that something runs on its own, or that a tool takes as its program.
var wellKnownRuns = setOf(".bashrc", ".bash_profile", ".bash_login", ".bash_logout", ".profile", ".zshenv", ".zshrc",
	".zprofile", ".zlogin", ".envrc", ".gitconfig", ".pre-commit-config.yaml", "Makefile", "makefile", "GNUmakefile",
	"package.json", "conftest.py", "sitecustomize.py", "usercustomize.py", "setup.py", "Rakefile", "justfile", "Justfile",
	"build.rs", "pom.xml", "git", "gh", "hub")

func wellKnownRun(path string) bool {
	clean := filepath.ToSlash(filepath.Clean(path))
	if wellKnownRuns[baseName(clean)] {
		return true
	}
	return strings.HasPrefix(clean, ".git/hooks/") || strings.Contains(clean, "/.git/hooks/") ||
		strings.HasSuffix(clean, "/.git/config") || clean == ".git/config"
}

// noteUse notes a command that may run a file.
func (k *walker) noteUse(words []string, st *state) {
	index := wrappedAt(words)
	if index >= len(words) {
		return
	}
	word := words[index]
	name := baseName(word)
	use := cmdUse{words: words[index:], st: *st, name: name, kind: useOther}
	switch {
	case hasDyn(word):
	case shells[name] || name == "source" || name == ".":
		return
	case strings.Contains(word, "/"):
		use.kind = useSlash
	case inertCommands[name] && !k.a.shadowed:
		return
	}
	if len(k.a.uses) >= maxUses {
		k.a.usesOverflow = true
		return
	}
	k.a.uses = append(k.a.uses, use)
}

// scriptSpells is true for a text that spells a pull request to open or a way around the hooks: what
// the guard refuses in a script, not a plain push, which is judged where it is run.
func scriptSpells(text string) bool {
	flat := hintText(text)
	if mentionsPullRequest(flat) || wordSendPack.MatchString(flat) || spellsBypass(flat) ||
		(wordGit.MatchString(flat) && configHint.MatchString(flat)) ||
		(wordAlias.MatchString(flat) && (wordGH.MatchString(flat) || pushHint(flat))) {
		return true
	}
	return mentionsProgram(text) && !plainPushOnly(text)
}

// plainPushOnly is true for a text whose only mention is a push with no way around the hooks in it.
func plainPushOnly(text string) bool {
	flat := hintText(text)
	return wordPush.MatchString(flat) && !spellsBypass(flat) && !mentionsPullRequest(flat) && !globSpelled(flat)
}

// couldRun is true when the use may run the file the write puts there. A write whose text is known to
// spell what the guard refuses is run by any use but a shell and a command that cannot run a file; one
// whose text is not known only by a use with a word that could name it.
func couldRun(w *fileWrite, u *cmdUse, known bool) bool {
	if u.kind == useSlash && couldBeSame(w, &scriptRun{path: u.words[0], st: u.st}) {
		return false
	}
	for _, word := range u.words {
		candidates := []string{word}
		if _, value, found := strings.Cut(word, "="); found {
			candidates = append(candidates, value)
		}
		for _, candidate := range candidates {
			if candidate != "" && !strings.HasPrefix(candidate, "-") &&
				couldBeSame(w, &scriptRun{path: candidate, st: u.st}) {
				return true
			}
		}
	}
	return known
}

// checkScripts refuses a file the command writes that spells a pull request to open or a way around the
// hooks and that another command may run.
func (k *walker) checkScripts() {
	a := k.a
	for index := range a.writes {
		w := &a.writes[index]
		known := w.known && !hasDyn(w.text)
		if known {
			if !scriptSpells(a.value(w.text)) {
				continue
			}
		} else if !a.scriptsMentioned {
			continue
		}
		if wellKnownRun(w.path) {
			giveUp("a file this command writes (%s) is one that is run on its own or taken as a program, and the command spells a pull "+
				"request to open or a way around the hooks; run the calls without a script file", w.path)
		}
		if a.usesOverflow {
			giveUp("the command runs too many commands to tell whether one runs a file it writes (%s), and it spells a pull request to "+
				"open or a way around the hooks", w.path)
		}
		for position := range a.uses {
			if use := &a.uses[position]; couldRun(w, use, known) {
				giveUp("a file this command writes (%s) may be run by %s, which the guard does not read as a shell, and the command spells a "+
					"pull request to open or a way around the hooks; run the calls without a script file", w.path, use.name)
			}
		}
	}
}

type printMode int

const (
	echoEscapes printMode = iota
	formatEscapes
	operandEscapes
)

// decodePrinted is the text echo -e, a printf format or a printf %b operand makes of its escapes, as
// bash prints them. It reports false when a `\c` ends the output there.
func decodePrinted(text string, mode printMode) (string, bool) {
	var sb strings.Builder
	digits := func(from, most, base int) (value uint64, count int) {
		for count < most && from+count < len(text) {
			digit := strings.IndexByte("0123456789abcdef0123456789ABCDEF", text[from+count])
			if digit < 0 || digit%16 >= base {
				break
			}
			value = value*uint64(base) + uint64(digit%16)
			count++
		}
		return value, count
	}
	for index := 0; index < len(text); index++ {
		if text[index] != '\\' || index+1 >= len(text) {
			sb.WriteByte(text[index])
			continue
		}
		index++
		switch escape := text[index]; escape {
		case 'a':
			sb.WriteByte('\a')
		case 'b':
			sb.WriteByte('\b')
		case 'e', 'E':
			sb.WriteByte(0x1b)
		case 'f':
			sb.WriteByte('\f')
		case 'n':
			sb.WriteByte('\n')
		case 'r':
			sb.WriteByte('\r')
		case 't':
			sb.WriteByte('\t')
		case 'v':
			sb.WriteByte('\v')
		case '\\':
			sb.WriteByte('\\')
		case 'c':
			return sb.String(), false
		case 'x':
			value, count := digits(index+1, 2, 16)
			if count == 0 {
				sb.WriteString(`\x`)
				continue
			}
			sb.WriteByte(byte(value))
			index += count
		case 'u', 'U':
			most := 4
			if escape == 'U' {
				most = 8
			}
			value, count := digits(index+1, most, 16)
			if count == 0 || value > utf8.MaxRune {
				sb.WriteByte('\\')
				sb.WriteByte(escape)
				continue
			}
			sb.WriteRune(rune(value))
			index += count
		case '0', '1', '2', '3', '4', '5', '6', '7':
			start := index
			switch {
			case mode == formatEscapes:
			case escape == '0':
				start = index + 1
			case mode == operandEscapes:
			default:
				sb.WriteByte('\\')
				sb.WriteByte(escape)
				continue
			}
			value, count := digits(start, 3, 8)
			sb.WriteByte(byte(value))
			index = start + count - 1
		default:
			sb.WriteByte('\\')
			sb.WriteByte(escape)
		}
	}
	return sb.String(), true
}

// printedVariants are the texts a command makes when echo -e, a printf format and a printf %b operand
// decode the backslash escapes in it, for a command that has echo or printf in it and a backslash.
func printedVariants(command string) []string {
	if !strings.Contains(command, `\`) || !printsText.MatchString(command) {
		return nil
	}
	var out []string
	for _, mode := range []printMode{echoEscapes, formatEscapes, operandEscapes} {
		text, _ := decodePrinted(command, mode)
		if text != command && !slices.Contains(out, text) {
			out = append(out, text)
		}
	}
	if decoded := ansiFull(command); decoded != command && !slices.Contains(out, decoded) {
		out = append(out, decoded)
	}
	return out
}
