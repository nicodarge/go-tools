package claudegitshim

import (
	"fmt"
	"regexp"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// gitNamed matches git or gh as a word of a command text: a path to one, an argument that names one,
// or one inside a longer quoted command. git-core helpers (git-upload-pack) and gh-* are not them.
var gitNamed = regexp.MustCompile(`(?:^|[^A-Za-z0-9_.-])(?:git|gh)(?:[^A-Za-z0-9_.-]|$)`)

// shellRunners are the commands that run text they are given, so a word of theirs built at run time
// may be a call to git.
var shellRunners = setOf("eval", "source", ".", "sh", "bash", "dash", "zsh", "ksh", "env", "xargs", "command", "exec",
	"nohup", "nice", "timeout", "time", "sudo", "doas", "busybox", "setsid", "stdbuf", "ionice", "chronic", "script")

func namesGitOrGh(text string) bool { return gitNamed.MatchString(text) }

// staticWord is the text a word has once the shell has removed its quotes, and whether that text is known
// before the shell runs: a parameter, command, arithmetic or process substitution, a brace expansion, an
// ANSI-C string or a glob character make it unknown.
func staticWord(word *syntax.Word) (string, bool) {
	var out strings.Builder
	static := true
	var parts func(list []syntax.WordPart)
	parts = func(list []syntax.WordPart) {
		for _, part := range list {
			switch p := part.(type) {
			case *syntax.Lit:
				out.WriteString(strings.ReplaceAll(p.Value, `\`, ""))
				if strings.ContainsAny(p.Value, "*?[") {
					static = false
				}
			case *syntax.SglQuoted:
				out.WriteString(p.Value)
				if p.Dollar {
					static = false
				}
			case *syntax.DblQuoted:
				parts(p.Parts)
			default:
				static = false
			}
		}
	}
	parts(word.Parts)
	return out.String(), static
}

// shellBodyReason judges a command text that git runs through a shell, or that it runs as a program
// (an editor, a pager, an --exec command): git starts it with its own exec path first in PATH, so a
// git or gh it names is the real binary and not the shim. It returns the refusal, or "". A text that
// cannot be parsed, a command word built at run time, and a word built at run time handed to a
// command that runs its arguments are refused too.
func shellBodyReason(what, body string) string {
	file, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(body), "")
	if err != nil {
		return fmt.Sprintf("%s cannot be read as shell text (%v), so it cannot be checked for a call to git or gh", what, err)
	}
	reason := ""
	refuse := func(format string, args ...any) {
		if reason == "" {
			reason = what + " " + fmt.Sprintf(format, args...)
		}
	}
	syntax.Walk(file, func(node syntax.Node) bool {
		switch n := node.(type) {
		case *syntax.Word:
			if text, _ := staticWord(n); namesGitOrGh(text) {
				refuse("names git or gh (%q), which git starts with its own exec path first in PATH, so the real binary runs and not this shim", text)
			}
		case *syntax.CallExpr:
			if len(n.Args) == 0 {
				return true
			}
			name, static := staticWord(n.Args[0])
			if !static {
				refuse("runs a command word built at run time, which may be git or gh")
				return true
			}
			if shellRunners[name] || shellRunners[name[strings.LastIndex(name, "/")+1:]] {
				for _, arg := range n.Args[1:] {
					if _, known := staticWord(arg); !known {
						refuse("hands %s a word built at run time, which may be a call to git or gh", name)
					}
				}
			}
		}
		return true
	})
	return reason
}
