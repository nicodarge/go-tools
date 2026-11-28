package prreviewguard

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

var (
	assignment    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*\+?=`)
	gitConfigEnv  = regexp.MustCompile(`^GIT_CONFIG_(?:GLOBAL|SYSTEM|PARAMETERS|COUNT|KEY_\d+|VALUE_\d+)$`)
	shellCFlag    = regexp.MustCompile(`^-[A-Za-z]*c[A-Za-z]*$`)
	envChdirFlag  = regexp.MustCompile(`^-[i0v]*C`)
	sudoChdirFlag = regexp.MustCompile(`^-[AbEHhKklnPSsv]*D`)
	hasSpace      = regexp.MustCompile(`\s`)
	sendingWord   = regexp.MustCompile(`^(?:-[A-Za-z]*[fFX]|--(?:field|raw-field|method|input)(?:=|$))`)
)

var wrappers = map[string]bool{
	"env": true, "command": true, "exec": true, "sudo": true, "doas": true, "nohup": true, "nice": true,
	"ionice": true, "timeout": true, "builtin": true, "xargs": true, "stdbuf": true, "setsid": true, "chronic": true,
}

var shells = map[string]bool{
	"bash": true, "sh": true, "zsh": true, "dash": true, "ksh": true, "ash": true, "fish": true, "busybox": true,
}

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

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func (k *walker) changeDir(args []string, st *state) bool {
	var rest []string
	for _, w := range args {
		if w != "--" {
			rest = append(rest, w)
		}
	}
	for len(rest) > 0 && (rest[0] == "-L" || rest[0] == "-P" || rest[0] == "-e" || rest[0] == "-@") {
		rest = rest[1:]
	}
	switch {
	case len(rest) == 0:
		st.cwd, st.cwdKnown = k.a.home, k.a.home != ""
	case len(rest) == 1 && !strings.HasPrefix(rest[0], "-") && !hasDyn(rest[0]) && !strings.ContainsAny(rest[0], "$`*?[{"):
		target := k.expandUser(rest[0])
		switch {
		case st.cwdKnown:
			target = joinPath(st.cwd, target)
		case filepath.IsAbs(target):
			target = filepath.Clean(target)
		default:
			st.cwd, st.cwdKnown = "", false
			return false
		}
		if isDir(target) {
			st.cwd, st.cwdKnown = target, true
		} else {
			st.cwd, st.cwdKnown = "", false
		}
	default:
		st.cwd, st.cwdKnown = "", false
	}
	return st.cwdKnown
}

// simple reads one command whose words are resolved; it reports a command that cannot fail.
func (k *walker) simple(words []string, env *envFx, st *state, s *syntax.Stmt) bool {
	first := baseName(words[0])
	if def, ok := k.a.funcs[words[0]]; ok {
		k.callFunc(def, st)
	}
	switch first {
	case "cd", "pushd":
		return k.changeDir(words[1:], st)
	case "popd":
		st.cwd, st.cwdKnown = "", false
		return false
	case "unset":
		for _, w := range words[1:] {
			if w == "CLAUDECODE" || hasDyn(w) {
				st.clear = true
			}
		}
		return true
	case "shopt":
		for _, w := range words[1:] {
			if strings.Contains(w, "lastpipe") || strings.Contains(w, "expand_aliases") {
				giveUp("shopt %s changes how the shell runs the next commands", w)
			}
		}
		return true
	case "eval":
		k.eval(words, env, st)
		return false
	case ":", "true":
		return true
	}
	switch {
	case shells[first]:
		k.shell(words, env, st, s)
	case wrappers[first]:
		k.wrapper(words, env, st, s)
	case first == "gh" || first == "git":
		k.emit(words[1:], st, env, first)
	case hasDyn(words[0]):
		k.dynamicWord(words)
	}
	return false
}

func (k *walker) eval(words []string, env *envFx, st *state) {
	inner := inherit(st, env, false)
	before := inner
	k.runScript(strings.Join(words[1:], " "), &inner)
	if inner.cwdKnown != before.cwdKnown || inner.cwd != before.cwd {
		st.cwd, st.cwdKnown = inner.cwd, inner.cwdKnown
	}
	if inner.clear != before.clear {
		st.clear = inner.clear
	}
	if inner.gitCfg != before.gitCfg {
		st.gitCfg = inner.gitCfg
	}
	if inner.gitDir != before.gitDir {
		st.gitDir = inner.gitDir
	}
	if inner.ghRepo != before.ghRepo || inner.ghRepoSet != before.ghRepoSet {
		st.ghRepo, st.ghRepoSet = inner.ghRepo, inner.ghRepoSet
	}
}

// stdinScripts are the texts a statement feeds its command on standard input from a here-document
// or a here-string.
func (k *walker) stdinScripts(s *syntax.Stmt) []string {
	var out []string
	for _, r := range s.Redirs {
		switch r.Op {
		case syntax.Hdoc, syntax.DashHdoc:
			out = append(out, k.heredocText(r))
		case syntax.WordHdoc:
			out = append(out, k.word(r.Word))
		}
	}
	return out
}

func (k *walker) shell(words []string, env *envFx, st *state, s *syntax.Stmt) {
	for position := 1; position+1 < len(words); position++ {
		if shellCFlag.MatchString(words[position]) {
			k.script(words[position+1], inherit(st, env, false))
			return
		}
	}
	for _, w := range words[1:] {
		if !strings.HasPrefix(w, "-") {
			return
		}
	}
	scripts := k.stdinScripts(s)
	if len(scripts) == 0 && st.piped {
		giveUp("a shell that runs a script it reads from a pipe")
	}
	for _, text := range scripts {
		k.script(text, inherit(st, env, false))
	}
}

func (k *walker) wrapper(words []string, env *envFx, st *state, s *syntax.Stmt) {
	first := baseName(words[0])
	inEnv, inExec, inSudo := first == "env", first == "exec", first == "sudo"
	chdir, skip, sawShell := false, false, false
	for position := 1; position < len(words); position++ {
		word := words[position]
		if skip {
			skip = false
			continue
		}
		tool := baseName(word)
		if tool == "gh" || tool == "git" {
			from := st
			if chdir {
				moved := *st
				moved.cwd, moved.cwdKnown = "", false
				from = &moved
			}
			k.emit(words[position+1:], from, env, tool)
			return
		}
		if shells[tool] {
			sawShell = true
		}
		switch {
		case tool == "env":
			inEnv = true
		case tool == "sudo":
			inSudo = true
		case tool == "exec":
			inExec = true
		case inExec && word == "-a":
			skip = true
		case inExec && shellCFlag.MatchString(word):
			env.clear = true
		case inEnv && (word == "--chdir" || strings.HasPrefix(word, "--chdir=") || envChdirFlag.MatchString(word)):
			chdir = true
		case inSudo && (word == "--chdir" || strings.HasPrefix(word, "--chdir=") || sudoChdirFlag.MatchString(word)):
			chdir = true
		case inEnv:
			switch word {
			case "-i", "--ignore-environment", "-":
				env.clear = true
			case "-u", "--unset":
				if position+1 < len(words) && words[position+1] == "CLAUDECODE" {
					env.clear = true
				}
				skip = true
			case "-uCLAUDECODE", "--unset=CLAUDECODE":
				env.clear = true
			default:
				env.noteWord(word)
			}
		}
		if text := k.a.raw(word); hasSpace.MatchString(text) {
			k.script(text, inherit(st, env, chdir))
		}
	}
	if sawShell {
		for _, text := range k.stdinScripts(s) {
			k.script(text, inherit(st, env, chdir))
		}
	}
	if k.a.pushMentioned {
		for _, w := range words[1:] {
			if hasDyn(w) {
				giveUp("a wrapped command word built at run time in a command that mentions push")
			}
		}
	}
}

func (k *walker) dynamicWord(words []string) {
	if k.a.pushMentioned {
		giveUp("a command word built at run time in a command that mentions push")
	}
	rest := words[1:]
	for i := 0; i+1 < len(rest); i++ {
		if rest[i] == "pr" && (rest[i+1] == "create" || rest[i+1] == "new" || rest[i+1] == "ready") {
			giveUp("a command word built at run time followed by `pr create`")
		}
	}
	hasAPI := false
	for _, w := range rest {
		if w == "api" {
			hasAPI = true
		}
	}
	if !hasAPI {
		return
	}
	for _, w := range rest {
		text := k.a.raw(w)
		if apiGraphQL.MatchString(text) || apiPullsPath.MatchString(k.apiPath(w)) || sendingWord.MatchString(text) {
			giveUp("a command word built at run time followed by an API call that may open a pull request")
		}
	}
}

func (k *walker) emit(args []string, st *state, env *envFx, tool string) {
	if tool == "gh" {
		h := k.ghHit(args)
		if h == nil {
			return
		}
		if h.repo == "" {
			switch {
			case env.ghRepoSet && env.ghRepo != "":
				h.repo = env.ghRepo
			case st.ghRepoSet:
				h.repo = st.ghRepo
			}
		}
		h.envRepo = k.a.ghRepoMentioned || env.ghRepoSet
		h.repo, h.head, h.target = k.a.raw(h.repo), k.a.raw(h.head), k.a.raw(h.target)
		k.a.add(h, st.cwd, st.cwdKnown && !env.gitDir && !st.gitDir)
		return
	}
	if h, cwd, known := k.gitHit(args, st, env); h != nil {
		k.a.add(h, cwd, known)
	}
}
