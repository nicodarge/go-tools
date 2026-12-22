package claudegitshim

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestDecideGit(t *testing.T) {
	w := newWorld(t)
	work := w.repo("clone", "https://github.com/other/clone.git")
	other := w.mkdir(w.tmp + "/other-home")
	w.write(other+"/.gitconfig", "[user]\n\tname = T\n")
	configured := w.repo("configured", "https://github.com/other/configured.git")
	w.run(configured, "config", "core.hooksPath", "/nonexistent-hooks")
	aliased := w.repo("aliased", "https://github.com/other/aliased.git")
	w.run(aliased, "config", "alias.p", "push --no-verify")
	w.run(aliased, "config", "alias.q", "!git push --no-verify")
	w.run(aliased, "config", "alias.ship", "!git push")
	w.run(aliased, "config", "alias.fn", "!f() { git push; }; f")
	w.run(aliased, "config", "alias.ghm", "!gh pr merge 5")
	w.run(aliased, "config", "alias.abs", "!/usr/bin/git push")
	w.run(aliased, "config", "alias.split", "!g''it push")
	w.run(aliased, "config", "alias.sub", "!echo $(git push)")
	w.run(aliased, "config", "alias.dyn", "!$X push")
	w.run(aliased, "config", "alias.ansi", "!$'g\\x69t' push")
	w.run(aliased, "config", "alias.glob", "!/usr/bin/g?t push")
	w.run(aliased, "config", "alias.shc", "!sh -c \"$1\"")
	w.run(aliased, "config", "alias.evl", "!eval \"$@\"")
	w.run(aliased, "config", "alias.bad", "!echo (")
	w.run(aliased, "config", "alias.hi", "!echo hi")
	w.run(aliased, "config", "alias.make", "!make test && echo done")
	w.run(aliased, "config", "alias.chain", "ship")
	w.run(aliased, "config", "core.pager", "less -R")
	pager := w.repo("pager", "https://github.com/other/pager.git")
	w.run(pager, "config", "core.pager", "git push --no-verify")
	filtered := w.repo("filtered", "https://github.com/other/filtered.git")
	w.run(filtered, "config", "filter.lfs.clean", "git-lfs clean -- %f")
	w.run(filtered, "config", "filter.evil.smudge", "sh -c 'git push'")
	w.run(aliased, "config", "alias.pp", "-c core.hooksPath=/dev/null push")
	w.run(aliased, "config", "alias.ok", "push -u")
	w.run(aliased, "config", "alias.loop", "loop")
	w.run(aliased, "config", "alias.a", "b")
	w.run(aliased, "config", "alias.b", "p")
	w.run(aliased, "config", "alias.fix", "commit -v")
	w.run(aliased, "config", "alias.broken", "commit -m 'x")
	autocorrect := w.repo("autocorrect", "https://github.com/other/autocorrect.git")
	w.run(autocorrect, "config", "help.autocorrect", "immediate")
	showing := w.repo("showing", "https://github.com/other/showing.git")
	w.run(showing, "config", "help.autocorrect", "show")

	ghHelperConfig := w.mkdir(w.tmp+"/gh-helper") + "/gitconfig"
	w.write(ghHelperConfig, "[credential \"https://github.com\"]\n\thelper =\n\thelper = !/usr/bin/gh auth git-credential\n"+
		"[credential \"https://gist.github.com\"]\n\thelper =\n\thelper = !/usr/bin/gh auth git-credential\n")

	execPath := w.run(work, "--exec-path")
	noPrograms := w.mkdir(w.tmp + "/no-programs")
	tests := []struct {
		name    string
		cwd     string
		args    string
		env     []string
		refused string // a substring of the refusal; "" lets the call through
		wantEnv []string
	}{
		{name: "GIT_EXEC_PATH of the real git, as git exports it", cwd: work, args: "push", env: []string{"GIT_EXEC_PATH=" + execPath},
			wantEnv: []string{"CLAUDECODE=1"}},
		{name: "GIT_EXEC_PATH of the real git with a trailing slash", cwd: work, args: "commit -m x", env: []string{"GIT_EXEC_PATH=" + execPath + "/"}},
		{name: "--exec-path= of the real git", cwd: work, args: "--exec-path=" + execPath + " push"},
		{name: "--exec-path= of another directory", cwd: work, args: "--exec-path=" + execPath + "/x push", refused: "git --exec-path="},
		{name: "an empty --exec-path=", cwd: work, args: "--exec-path= push", refused: "git --exec-path="},
		{name: "GIT_EXEC_PATH of the real git next to a wrong --exec-path=", cwd: work, args: "--exec-path=/x push",
			env: []string{"GIT_EXEC_PATH=" + execPath}, refused: "git --exec-path="},
		{name: "--shallow-file takes a value", cwd: work, args: "--shallow-file /tmp/s status"},
		{name: "--shallow-file before a push", cwd: work, args: "--shallow-file /tmp/s push --no-verify", refused: "skips the managed hooks"},
		{name: "--no-global-excludes is not a git option", cwd: work, args: "--no-global-excludes status", refused: "not one this shim knows"},
		{name: "a command in the exec path under autocorrect", cwd: autocorrect, args: "credential-store --help"},
		{name: "a built-in plumbing command under autocorrect", cwd: autocorrect, args: "diff-tree HEAD"},
		{name: "a command that git has built in but the shim never listed", cwd: autocorrect, args: "rev-list HEAD"},
		{name: "a command of PATH under autocorrect", cwd: autocorrect, args: "frobnicate-me", env: []string{"PATH=" + os.Getenv("PATH")}, refused: "help.autocorrect"},
		{name: "a plain push goes through with CLAUDECODE set", cwd: work, args: "push origin feat",
			wantEnv: []string{"CLAUDECODE=1", "CLAUDE_GIT_SHIM_HOPS=1"}},
		{name: "an empty CLAUDECODE is replaced", cwd: work, args: "push", env: []string{"CLAUDECODE="}, wantEnv: []string{"CLAUDECODE=1"}},
		{name: "a cleared CLAUDECODE is set again", cwd: work, args: "push", env: []string{"CLAUDECODE=0"}, wantEnv: []string{"CLAUDECODE=1"}},
		{name: "send-pack runs no hook", cwd: work, args: "send-pack ../clone.git feat",
			refused: "git send-pack pushes without running any hook"},
		{name: "http-push runs no hook", cwd: work, args: "http-push origin",
			refused: "git http-push pushes without running any hook"},
		{name: "subtree push gets CLAUDECODE", cwd: work, args: "subtree push --prefix=d origin b",
			env: []string{"CLAUDECODE="}, wantEnv: []string{"CLAUDECODE=1"}},
		{name: "subtree push with another hooks directory", cwd: work,
			args: "-c core.hooksPath=/dev/null subtree push --prefix=d origin b", refused: "not the managed hooks directory"},
		{name: "subtree split pushes nothing", cwd: work, args: "-c core.hooksPath=/dev/null subtree split --prefix=d"},
		{name: "push as the value of -P", cwd: work, args: "-c core.hooksPath=/dev/null subtree split -P push"},
		{name: "push as a ref of subtree add", cwd: work, args: "-c core.hooksPath=/dev/null subtree add --prefix=x . push"},
		{name: "subtree push after options and their values", cwd: work,
			args: "-c core.hooksPath=/dev/null subtree -qP d --mess m push origin b", refused: "not the managed hooks directory"},
		{name: "an alias does not hide the git-subtree program", cwd: work,
			args:    "-c alias.subtree=version -c core.hooksPath=/dev/null subtree push --prefix=d origin b",
			refused: "not the managed hooks directory"},
		{name: "an alias does not hide the git-http-push program", cwd: work, args: "-c alias.http-push=version http-push origin",
			refused: "git http-push pushes without running any hook"},
		{name: "an alias is expanded when another exec path lacks the program", cwd: work,
			args: "--exec-path=" + noPrograms + " -c alias.subtree=send-pack subtree x", refused: "git send-pack pushes"},
		{name: "for-each-repo push", cwd: work, args: "for-each-repo --config=maintenance.repo push --no-verify",
			refused: "git for-each-repo"},
		{name: "for-each-repo commit", cwd: work, args: "for-each-repo --config=maintenance.repo commit --no-verify -m x",
			refused: "git for-each-repo"},
		{name: "for-each-repo push after its options", cwd: work,
			args: "for-each-repo --config maintenance.repo --keep-going -- push", refused: "git for-each-repo"},
		{name: "for-each-repo global options before the command", cwd: work,
			args: "for-each-repo --conf r.p -c core.hooksPath=/dev/null push", refused: "git for-each-repo"},
		{name: "for-each-repo maintenance", cwd: work, args: "for-each-repo --config=maintenance.repo maintenance run"},
		{name: "for-each-repo maintenance after its options", cwd: work,
			args: "for-each-repo --config maintenance.repo --keep-going maintenance run --schedule=hourly"},
		{name: "for-each-repo maintenance after abbreviations and --", cwd: work,
			args: "for-each-repo --keep --config=r.p -- maintenance run"},
		{name: "for-each-repo usage", cwd: work, args: "for-each-repo -h"},
		{name: "push --no-verify", cwd: work, args: "push --no-verify", refused: "skips the managed hooks"},
		{name: "push --no-verif", cwd: work, args: "push origin feat --no-verif", refused: "skips the managed hooks"},
		{name: "push --no-verify behind global options", cwd: work, args: "-C . -c color.ui=never push --no-verify", refused: "skips the managed hooks"},
		{name: "commit --no-verify", cwd: work, args: "commit --no-verify -m x", refused: "skips the managed hooks"},
		{name: "commit -n", cwd: work, args: "commit -nm x", refused: "skips the managed hooks"},
		{name: "merge --no-verify", cwd: work, args: "merge --no-verify x", refused: "skips the managed hooks"},
		{name: "am -n", cwd: work, args: "am -n", refused: "skips the managed hooks"},
		{name: "rebase --no-verify", cwd: work, args: "rebase --no-verify main", refused: "skips the managed hooks"},
		{name: "cherry-pick --no-verify", cwd: work, args: "cherry-pick --no-verify abc", refused: "skips the managed hooks"},
		{name: "pull --no-verify", cwd: work, args: "pull --no-verify", refused: "skips the managed hooks"},
		{name: "pull --no-verif", cwd: work, args: "pull origin feat --no-verif", refused: "skips the managed hooks"},
		{name: "pull --rebase --no-verify", cwd: work, args: "pull --rebase --no-verify", refused: "skips the managed hooks"},
		{name: "pull --verify after --no-verify", cwd: work, args: "pull --no-verify --verify"},
		{name: "pull -n is --no-stat", cwd: work, args: "pull -n"},
		{name: "pull --depth takes a value", cwd: work, args: "pull --depth --no-verify origin"},
		{name: "pull is not held to the hooks directory", cwd: work, args: "-c core.hooksPath=/dev/null pull"},
		{name: "the managed directory with a trailing slash", cwd: work, args: "-c core.hooksPath=" + w.hooks + "/ push"},
		{name: "the managed directory spelled with ..", cwd: work, args: "-c core.hooksPath=" + w.hooks + "/../" + filepath.Base(w.hooks) + " commit -m x"},
		{name: "another directory that looks alike", cwd: work, args: "-c core.hooksPath=" + w.hooks + "2 push", refused: "core.hooksPath"},
		{name: "a husky-style relative path", cwd: work, args: "-c core.hooksPath=.husky push", refused: "core.hooksPath"},
		{name: "push -n is a dry run", cwd: work, args: "push -n", wantEnv: []string{"CLAUDECODE=1"}},
		{name: "merge -n is --no-stat", cwd: work, args: "merge -n topic"},
		{name: "commit --verify after --no-verify", cwd: work, args: "commit --no-verify --verify -m x"},
		{name: "-c core.hooksPath", cwd: work, args: "-c core.hooksPath=/dev/null push", refused: "core.hooksPath"},
		{name: "-c core.hookspath in another case", cwd: work, args: "-c core.hookspath=/dev/null commit -m x", refused: "core.hooksPath"},
		{name: "-c core.hooksPath to the managed directory", cwd: work, args: "-c core.hooksPath=" + w.hooks + " push", wantEnv: []string{"CLAUDECODE=1"}},
		{name: "--config-env", cwd: work, args: "--config-env=core.hooksPath=EVIL push", env: []string{"EVIL=/dev/null"}, refused: "core.hooksPath"},
		{name: "--config-env value form", cwd: work, args: "--config-env core.hooksPath=EVIL push", env: []string{"EVIL=/dev/null"}, refused: "core.hooksPath"},
		{name: "GIT_CONFIG_COUNT", cwd: work, args: "push", env: []string{"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=core.hooksPath", "GIT_CONFIG_VALUE_0=/x"},
			refused: "core.hooksPath"},
		{name: "GIT_CONFIG_PARAMETERS", cwd: work, args: "commit -m x", env: []string{"GIT_CONFIG_PARAMETERS='core.hookspath'='/x'"}, refused: "core.hooksPath"},
		{name: "GIT_CONFIG_GLOBAL", cwd: work, args: "push", env: []string{"GIT_CONFIG_GLOBAL=/dev/null"}, refused: "not set"},
		{name: "another HOME", cwd: work, args: "push", env: []string{"HOME=" + other}, refused: "not set"},
		{name: "a HOME that does not exist", cwd: work, args: "push", env: []string{"HOME=/nonexistent"}, refused: "not set"},
		{name: "the repository's own core.hooksPath", cwd: configured, args: "push", refused: "/nonexistent-hooks"},
		{name: "GIT_EXEC_PATH", cwd: work, args: "push", env: []string{"GIT_EXEC_PATH=/x"}, refused: "GIT_EXEC_PATH"},
		{name: "an empty GIT_EXEC_PATH", cwd: work, args: "push", env: []string{"GIT_EXEC_PATH="}, refused: "GIT_EXEC_PATH"},
		{name: "GIT_TEMPLATE_DIR", cwd: work, args: "commit -m x", env: []string{"GIT_TEMPLATE_DIR=/x"}, refused: "GIT_TEMPLATE_DIR"},
		{name: "--exec-path=", cwd: work, args: "--exec-path=/x push", refused: "--exec-path"},
		{name: "a directory that does not exist", cwd: work, args: "-C /nonexistent push", refused: "git could not read the commands it would start"},
		{name: "an unknown global option", cwd: work, args: "--frobnicate push", refused: "not one this shim knows"},
		{name: "merge is not held to the hooks directory", cwd: work, args: "-c core.hooksPath=/dev/null merge topic"},
		{name: "status", cwd: work, args: "status"},
		{name: "-c core.hooksPath on a command that runs no hook", cwd: work, args: "-c core.hooksPath=/dev/null log"},
		{name: "--version", cwd: work, args: "--version"},
		{name: "--help push --no-verify prints help", cwd: work, args: "--help push --no-verify"},
		{name: "no arguments", cwd: work, args: ""},
		{name: "an alias that skips the hooks", cwd: aliased, args: "p", refused: "skips the managed hooks"},
		{name: "an alias that skips the hooks, with arguments", cwd: aliased, args: "p origin feat", refused: "skips the managed hooks"},
		{name: "an alias chain that skips the hooks", cwd: aliased, args: "a", refused: "skips the managed hooks"},
		{name: "an alias that replaces the hooks path", cwd: aliased, args: "pp", refused: "core.hooksPath"},
		{name: "an alias of a harmless push", cwd: aliased, args: "ok", wantEnv: []string{"CLAUDE_GIT_SHIM_HOPS=1"}},
		{name: "a shell alias that runs git with --no-verify", cwd: aliased, args: "q", refused: "names git or gh"},
		{name: "a shell alias that runs git", cwd: aliased, args: "ship", refused: "the git alias ship names git or gh"},
		{name: "a shell alias that runs git in a function", cwd: aliased, args: "fn", refused: "names git or gh"},
		{name: "a shell alias that runs gh", cwd: aliased, args: "ghm", refused: "names git or gh"},
		{name: "a shell alias that runs git by path", cwd: aliased, args: "abs", refused: "names git or gh"},
		{name: "a shell alias that spells git in pieces", cwd: aliased, args: "split", refused: "names git or gh"},
		{name: "a shell alias that runs git in a substitution", cwd: aliased, args: "sub", refused: "names git or gh"},
		{name: "a shell alias whose command word is a parameter", cwd: aliased, args: "dyn", refused: "built at run time"},
		{name: "a shell alias whose command word is an ANSI-C string", cwd: aliased, args: "ansi", refused: "built at run time"},
		{name: "a shell alias whose command word is a glob", cwd: aliased, args: "glob", refused: "built at run time"},
		{name: "a shell alias that runs sh -c of a parameter", cwd: aliased, args: "shc", refused: "built at run time"},
		{name: "a shell alias that runs eval", cwd: aliased, args: "evl", refused: "built at run time"},
		{name: "a shell alias that cannot be parsed", cwd: aliased, args: "bad", refused: "cannot be read as shell text"},
		{name: "a shell alias that names neither", cwd: aliased, args: "hi"},
		{name: "a shell alias of another program", cwd: aliased, args: "make"},
		{name: "an alias of a shell alias that runs git", cwd: aliased, args: "chain", refused: "the git alias ship names git or gh"},
		{name: "a shell alias that runs git, set by -c", cwd: work, args: "-c alias.x=!git~push x", refused: "names git or gh"},
		{name: "a pager that is harmless", cwd: aliased, args: "status"},
		{name: "a pager that runs git", cwd: pager, args: "log", refused: "the configuration core.pager names git or gh"},
		{name: "a pager that runs git, set by -c", cwd: work, args: "-c core.pager=git~push~--no-verify log", refused: "the configuration core.pager names git or gh"},
		{name: "a pager of another case", cwd: work, args: "-c core.PAGER=git~push log", refused: "the configuration core.pager names git or gh"},
		{name: "a git-lfs filter", cwd: filtered, args: "status", refused: "filter.evil.smudge"},
		{name: "an editor that runs git, set by -c", cwd: work, args: "-c core.editor=git~commit commit", refused: "the configuration core.editor"},
		{name: "a sequence editor that runs gh", cwd: work, args: "-c sequence.editor=gh~x rebase -i main", refused: "the configuration sequence.editor"},
		{name: "a credential helper that is a program", cwd: work, args: "-c credential.helper=store push"},
		{name: "a credential helper that runs git", cwd: work, args: "-c credential.https://github.com.helper=!git~x push", refused: "credential"},
		{name: "the gh credential helper", cwd: work, args: "-c credential.helper=!/usr/bin/gh~auth~git-credential status"},
		{name: "the gh credential helper at /bin/gh", cwd: work, args: "-c credential.helper=!/bin/gh~auth~git-credential status"},
		{name: "the gh credential helper of a host", cwd: work, args: "-c credential.https://github.com.helper=!/usr/bin/gh~auth~git-credential push"},
		{name: "the gh credential helper of a host, after an empty reset", cwd: work,
			args: "-c credential.https://github.com.helper= -c credential.https://github.com.helper=!/usr/bin/gh~auth~git-credential status"},
		{name: "the gh credential helper as the managed configuration writes it", cwd: work, args: "status", env: []string{"GIT_CONFIG_GLOBAL=" + ghHelperConfig}},
		{name: "the gh credential helper as the managed configuration writes it, on a fetch", cwd: work, args: "fetch origin",
			env: []string{"GIT_CONFIG_GLOBAL=" + ghHelperConfig}},
		{name: "a bare gh credential helper", cwd: work, args: "-c credential.helper=!gh~auth~git-credential status", refused: "names git or gh"},
		{name: "a gh credential helper that is not a shell command", cwd: work, args: "-c credential.helper=/usr/bin/gh~auth~git-credential status",
			refused: "names git or gh"},
		{name: "a gh credential helper at another absolute path", cwd: work, args: "-c credential.helper=!/usr/local/bin/gh~auth~git-credential status",
			refused: "names git or gh"},
		{name: "a gh credential helper at a relative path", cwd: work, args: "-c credential.helper=!./gh~auth~git-credential status", refused: "names git or gh"},
		{name: "a gh credential helper at a path with a dot segment", cwd: work, args: "-c credential.helper=!/usr/bin/../bin/gh~auth~git-credential status",
			refused: "names git or gh"},
		{name: "a gh credential helper with a command after a semicolon", cwd: work,
			args: "-c credential.helper=!/usr/bin/gh~auth~git-credential;~git~push status", refused: "names git or gh"},
		{name: "a gh credential helper with a command after &&", cwd: work,
			args: "-c credential.helper=!/usr/bin/gh~auth~git-credential~&&~git~push status", refused: "names git or gh"},
		{name: "a gh credential helper with a command after ||", cwd: work,
			args: "-c credential.helper=!/usr/bin/gh~auth~git-credential~||~git~push status", refused: "names git or gh"},
		{name: "a gh credential helper piped", cwd: work, args: "-c credential.helper=!/usr/bin/gh~auth~git-credential~|~cat status", refused: "names git or gh"},
		{name: "a gh credential helper with a substitution", cwd: work, args: "-c credential.helper=!/usr/bin/gh~auth~git-credential~$(id) status",
			refused: "names git or gh"},
		{name: "a gh credential helper with an extra argument", cwd: work, args: "-c credential.helper=!/usr/bin/gh~auth~git-credential~--x status",
			refused: "names git or gh"},
		{name: "a gh credential helper with a leading blank", cwd: work, args: "-c credential.helper=~!/usr/bin/gh~auth~git-credential status",
			refused: "names git or gh"},
		{name: "a gh credential helper with a trailing blank", cwd: work, args: "-c credential.helper=!/usr/bin/gh~auth~git-credential~ status",
			refused: "names git or gh"},
		{name: "a gh credential helper with another subcommand", cwd: work, args: "-c credential.helper=!/usr/bin/gh~auth~token status", refused: "names git or gh"},
		{name: "a gh credential helper that is gh api", cwd: work, args: "-c credential.helper=!/usr/bin/gh~api~user status", refused: "names git or gh"},
		{name: "a gh credential helper that is gh pr merge", cwd: work, args: "-c credential.helper=!/usr/bin/gh~pr~merge~5 status", refused: "names git or gh"},
		{name: "a git credential helper", cwd: work, args: "-c credential.helper=!git~credential-store status", refused: "names git or gh"},
		{name: "a git credential helper by path", cwd: work, args: "-c credential.helper=!/usr/bin/git~push status", refused: "names git or gh"},
		{name: "the gh credential helper value under another key", cwd: work, args: "-c core.pager=!/usr/bin/gh~auth~git-credential status",
			refused: "the configuration core.pager names git or gh"},
		{name: "a credential helper of an empty subsection", cwd: work, args: "-c credential..helper=!git~x status", refused: "credential..helper names git or gh"},
		{name: "the gh credential helper of an empty subsection", cwd: work, args: "-c credential..helper=!/usr/bin/gh~auth~git-credential status"},
		{name: "a gh credential helper of an empty subsection that runs more", cwd: work,
			args: "-c credential..helper=!/usr/bin/gh~auth~git-credential;~git~push status", refused: "names git or gh"},
		{name: "a clean filter of an empty subsection", cwd: work, args: "-c filter..clean=git~x status", refused: "filter..clean names git or gh"},
		{name: "a smudge filter of an empty subsection", cwd: work, args: "-c filter..smudge=git~x status", refused: "filter..smudge names git or gh"},
		{name: "a process filter of an empty subsection", cwd: work, args: "-c filter..process=git~x status", refused: "filter..process names git or gh"},
		{name: "a diff command driver", cwd: work, args: "-c diff.x.command=git~x status", refused: "the configuration diff.x.command names git or gh"},
		{name: "a diff command driver of an empty subsection", cwd: work, args: "-c diff..command=git~x status", refused: "diff..command names git or gh"},
		{name: "a trailer cmd", cwd: work, args: "-c trailer.t.cmd=git~x status", refused: "the configuration trailer.t.cmd names git or gh"},
		{name: "a trailer command", cwd: work, args: "-c trailer.t.command=gh~x status", refused: "the configuration trailer.t.command names git or gh"},
		{name: "an uploadpack of a remote", cwd: work, args: "-c remote.origin.uploadpack=git~x status", refused: "the configuration remote.origin.uploadpack names git or gh"},
		{name: "a receivepack of a remote", cwd: work, args: "-c remote.origin.receivepack=git~x status", refused: "the configuration remote.origin.receivepack names git or gh"},
		{name: "an uploadpack of an empty remote name", cwd: work, args: "-c remote..uploadpack=git~x status", refused: "remote..uploadpack names git or gh"},
		{name: "core.gitProxy", cwd: work, args: "-c core.gitProxy=git~x status", refused: "the configuration core.gitproxy names git or gh"},
		{name: "core.alternateRefsCommand", cwd: work, args: "-c core.alternateRefsCommand=git~x status", refused: "the configuration core.alternaterefscommand names git or gh"},
		{name: "uploadpack.packObjectsHook", cwd: work, args: "-c uploadpack.packObjectsHook=git~x status", refused: "the configuration uploadpack.packobjectshook names git or gh"},
		{name: "gc.recentObjectsHook", cwd: work, args: "-c gc.recentObjectsHook=git~x status", refused: "the configuration gc.recentobjectshook names git or gh"},
		{name: "gpg.ssh.defaultKeyCommand", cwd: work, args: "-c gpg.ssh.defaultKeyCommand=git~x status", refused: "the configuration gpg.ssh.defaultkeycommand names git or gh"},
		{name: "interactive.diffFilter", cwd: work, args: "-c interactive.diffFilter=git~x status", refused: "the configuration interactive.difffilter names git or gh"},
		{name: "imap.tunnel", cwd: work, args: "-c imap.tunnel=git~x status", refused: "the configuration imap.tunnel names git or gh"},
		{name: "hook.<name>.command", cwd: work, args: "-c hook.pre.command=git~x status", refused: "the configuration hook.pre.command names git or gh"},
		{name: "sendemail.toCmd", cwd: work, args: "-c sendemail.toCmd=git~x status", refused: "the configuration sendemail.tocmd names git or gh"},
		{name: "sendemail.ccCmd of an identity", cwd: work, args: "-c sendemail.work.ccCmd=git~x status", refused: "the configuration sendemail.work.cccmd names git or gh"},
		{name: "sendemail.smtpServer", cwd: work, args: "-c sendemail.smtpServer=git~x status", refused: "the configuration sendemail.smtpserver names git or gh"},
		{name: "sendemail.headerCmd", cwd: work, args: "-c sendemail.headerCmd=git~x status", refused: "the configuration sendemail.headercmd names git or gh"},
		{name: "sendemail.sendmailCmd", cwd: work, args: "-c sendemail.sendmailCmd=git~x status", refused: "the configuration sendemail.sendmailcmd names git or gh"},
		{name: "a difftool cmd", cwd: work, args: "-c difftool.t.cmd=git~x status", refused: "the configuration difftool.t.cmd names git or gh"},
		{name: "a difftool path", cwd: work, args: "-c difftool.t.path=git~x status", refused: "the configuration difftool.t.path names git or gh"},
		{name: "a mergetool cmd", cwd: work, args: "-c mergetool.t.cmd=git~x status", refused: "the configuration mergetool.t.cmd names git or gh"},
		{name: "a mergetool path", cwd: work, args: "-c mergetool.t.path=git~x status", refused: "the configuration mergetool.t.path names git or gh"},
		{name: "a browser cmd", cwd: work, args: "-c browser.t.cmd=git~x status", refused: "the configuration browser.t.cmd names git or gh"},
		{name: "a browser path", cwd: work, args: "-c browser.t.path=git~x status", refused: "the configuration browser.t.path names git or gh"},
		{name: "a man viewer cmd", cwd: work, args: "-c man.t.cmd=git~x status", refused: "the configuration man.t.cmd names git or gh"},
		{name: "a man viewer path", cwd: work, args: "-c man.t.path=git~x status", refused: "the configuration man.t.path names git or gh"},
		{name: "instaweb.httpd", cwd: work, args: "-c instaweb.httpd=git~x status", refused: "the configuration instaweb.httpd names git or gh"},
		{name: "web.browser, a tool selector", cwd: work, args: "-c web.browser=git~x status"},
		{name: "a guitool cmd", cwd: work, args: "-c guitool.g.cmd=git~x status", refused: "the configuration guitool.g.cmd names git or gh"},
		{name: "a tar filter command", cwd: work, args: "-c tar.x.command=git~x status", refused: "the configuration tar.x.command names git or gh"},
		{name: "a submodule update command", cwd: work, args: "-c submodule.s.update=!git~x status", refused: "the configuration submodule.s.update names git or gh"},
		{name: "an uploadpack that is the git-core helper", cwd: work, args: "-c remote.origin.uploadpack=git-upload-pack status"},
		{name: "a receivepack that is the git-core helper", cwd: work, args: "-c remote.origin.receivepack=/usr/lib/git-core/git-receive-pack status"},
		{name: "a trailer command that names neither", cwd: work, args: "-c trailer.t.command=make~trailer status"},
		{name: "a diff command driver that names neither", cwd: work, args: "-c diff.x.command=vimdiff status"},
		{name: "a submodule update that is a built-in mode", cwd: work, args: "-c submodule.s.update=rebase status"},
		{name: "a submodule update that is none", cwd: work, args: "-c submodule.s.update=none status"},
		{name: "a web browser that is firefox", cwd: work, args: "-c web.browser=firefox status"},
		{name: "an instaweb server that is lighttpd", cwd: work, args: "-c instaweb.httpd=lighttpd status"},
		{name: "a browser path that is firefox", cwd: work, args: "-c browser.firefox.path=/usr/bin/firefox status"},
		{name: "a hook command that names neither", cwd: work, args: "-c hook.pre.command=make~test status"},
		{name: "a mail server that is a host", cwd: work, args: "-c sendemail.smtpServer=smtp.example.com status"},
		{name: "a mail header command that names neither", cwd: work, args: "-c sendemail.headerCmd=/usr/bin/true status"},
		{name: "a sendmail command that names neither", cwd: work, args: "-c sendemail.sendmailCmd=/usr/sbin/sendmail status"},
		{name: "a proxy command that names neither", cwd: work, args: "-c core.gitProxy=proxy-cmd status"},
		{name: "a packObjectsHook that names neither", cwd: work, args: "-c uploadpack.packObjectsHook=my-hook status"},
		{name: "an empty remote uploadpack, git's reset", cwd: work, args: "-c remote.origin.uploadpack= status"},
		{name: "a merge driver of an empty subsection", cwd: work, args: "-c merge..driver=git~x status", refused: "merge..driver names git or gh"},
		{name: "a gpg program of an empty subsection", cwd: work, args: "-c gpg..program=git~x status", refused: "gpg..program names git or gh"},
		{name: "the gh credential helper next to a refused one", cwd: work,
			args:    "-c credential.https://github.com.helper=!/usr/bin/gh~auth~git-credential -c credential.https://gist.github.com.helper=!git~x status",
			refused: "names git or gh"},
		{name: "an editor that does not name git", cwd: work, args: "-c core.editor=vim commit"},
		{name: "GIT_EDITOR that names git", cwd: work, args: "commit", env: []string{"GIT_EDITOR=git commit"}, refused: "GIT_EDITOR names git or gh"},
		{name: "GIT_SSH_COMMAND that names gh", cwd: work, args: "fetch", env: []string{"GIT_SSH_COMMAND=sh -c 'gh x'"}, refused: "GIT_SSH_COMMAND names git or gh"},
		{name: "EDITOR that is vim", cwd: work, args: "commit", env: []string{"EDITOR=vim"}},
		{name: "PAGER that is built at run time", cwd: work, args: "log", env: []string{"PAGER=$X"}, refused: "PAGER runs a command word built at run time"},
		{name: "rebase --exec that runs git", cwd: work, args: "rebase --exec=git~push main", refused: "git rebase --exec names git or gh"},
		{name: "rebase --exec, value apart", cwd: work, args: "rebase --exec git~push main", refused: "git rebase --exec names git or gh"},
		{name: "rebase -x", cwd: work, args: "rebase -x git~push main", refused: "git rebase --exec names git or gh"},
		{name: "rebase -ix, value apart", cwd: work, args: "rebase -ix git~push main", refused: "git rebase --exec names git or gh"},
		{name: "rebase -xgit glued", cwd: work, args: "rebase -xgit main", refused: "git rebase --exec names git or gh"},
		{name: "rebase --exe abbreviation", cwd: work, args: "rebase --exe=gh~x main", refused: "git rebase --exec names git or gh"},
		{name: "rebase --exec of another command", cwd: work, args: "rebase --exec=make~test main"},
		{name: "rebase --exec given twice", cwd: work, args: "rebase -x make -x git~x main", refused: "git rebase --exec names git or gh"},
		{name: "rebase after --", cwd: work, args: "rebase -- -x"},
		{name: "bisect run of git", cwd: work, args: "bisect run git~log", refused: "git bisect run names git or gh"},
		{name: "bisect run of sh -c", cwd: work, args: "bisect run sh -c git~push", refused: "git bisect run names git or gh"},
		{name: "bisect run of a script", cwd: work, args: "bisect run ./test.sh"},
		{name: "bisect start", cwd: work, args: "bisect start"},
		{name: "submodule foreach that runs git", cwd: work, args: "submodule foreach --recursive git~push", refused: "git submodule foreach names git or gh"},
		{name: "submodule foreach of a shell command", cwd: work, args: "submodule foreach echo~$name"},
		{name: "submodule status", cwd: work, args: "submodule status"},
		{name: "filter-branch that runs git", cwd: work, args: "filter-branch --tree-filter git~rm~f", refused: "git filter-branch names git or gh"},
		{name: "difftool with --extcmd that runs git", cwd: work, args: "difftool --extcmd=git~x", refused: "git difftool names git or gh"},
		{name: "instaweb --httpd that runs git", cwd: work, args: "instaweb --httpd=git~push", refused: "git instaweb --httpd names git or gh"},
		{name: "instaweb --httpd, value apart", cwd: work, args: "instaweb --httpd git~push", refused: "git instaweb --httpd names git or gh"},
		{name: "instaweb -d, value apart", cwd: work, args: "instaweb -d git~push", refused: "git instaweb --httpd names git or gh"},
		{name: "instaweb -dgit glued", cwd: work, args: "instaweb -dgit", refused: "git instaweb --httpd names git or gh"},
		{name: "instaweb -ld, value apart", cwd: work, args: "instaweb -ld git~push", refused: "git instaweb --httpd names git or gh"},
		{name: "instaweb --http abbreviation", cwd: work, args: "instaweb --http=gh~x", refused: "git instaweb --httpd names git or gh"},
		{name: "instaweb --httpd that builds a word at run time", cwd: work, args: "instaweb --httpd=$X", refused: "runs a command word built at run time"},
		{name: "instaweb --httpd of a server", cwd: work, args: "instaweb --httpd=lighttpd"},
		{name: "instaweb -d of a server", cwd: work, args: "instaweb -d~apache2~--port=8080"},
		{name: "instaweb --port", cwd: work, args: "instaweb --port=8080~start"},
		{name: "send-email --to-cmd that runs git", cwd: work, args: "send-email --to-cmd=git~push~#~x.patch", refused: "git send-email names git or gh"},
		{name: "send-email --to-cmd, value apart", cwd: work, args: "send-email --to-cmd git~x x.patch", refused: "git send-email names git or gh"},
		{name: "send-email --cc-cmd that runs gh", cwd: work, args: "send-email --cc-cmd=gh~x x.patch", refused: "git send-email names git or gh"},
		{name: "send-email --header-cmd that runs git", cwd: work, args: "send-email --header-cmd=git~x x.patch", refused: "git send-email names git or gh"},
		{name: "send-email --sendmail-cmd that runs git", cwd: work, args: "send-email --sendmail-cmd=git~x x.patch", refused: "git send-email names git or gh"},
		{name: "send-email with one dash", cwd: work, args: "send-email -to-cmd=git~x x.patch", refused: "git send-email names git or gh"},
		{name: "send-email --smtp-server that is git", cwd: work, args: "send-email --smtp-server=git~x x.patch", refused: "git send-email names git or gh"},
		{name: "send-email --smtp-server, value apart", cwd: work, args: "send-email --smtp-server git~x x.patch", refused: "git send-email names git or gh"},
		{name: "send-email --smtp-server with one dash", cwd: work, args: "send-email -smtp-server=gh~x x.patch", refused: "git send-email names git or gh"},
		{name: "send-email --header-c abbreviation", cwd: work, args: "send-email --header-c=git~x x.patch", refused: "git send-email names git or gh"},
		{name: "send-email --he abbreviation of two characters", cwd: work, args: "send-email --he=git~x x.patch", refused: "git send-email names git or gh"},
		{name: "send-email --to-cm abbreviation", cwd: work, args: "send-email --to-cm=git~x x.patch", refused: "git send-email names git or gh"},
		{name: "send-email --TO-CMD in capitals", cwd: work, args: "send-email --TO-CMD=git~x x.patch", refused: "git send-email names git or gh"},
		{name: "send-email --to-cmd that builds a word at run time", cwd: work, args: "send-email --to-cmd=$X x.patch", refused: "runs a command word built at run time"},
		{name: "send-email --to-cmd of another command", cwd: work, args: "send-email --to-cmd=./get-maintainers x.patch"},
		{name: "send-email --smtp-server of a host", cwd: work, args: "send-email --smtp-server=smtp.example.com x.patch"},
		{name: "send-email --smtp-server-port of a port", cwd: work, args: "send-email --smtp-server-port=587 x.patch"},
		{name: "send-email --to of an address", cwd: work, args: "send-email --to=a@b.c x.patch"},
		{name: "send-email --cc of an address", cwd: work, args: "send-email --cc=a@b.c x.patch"},
		{name: "send-email --TO of an address in capitals", cwd: work, args: "send-email --TO=a@b.c x.patch"},
		{name: "send-email after --", cwd: work, args: "send-email -- --to-cmd=git~x"},
		{name: "an alias that loops", cwd: aliased, args: "loop"},
		{name: "an alias of commit with another option", cwd: aliased, args: "fix -n", refused: "skips the managed hooks"},
		{name: "an alias with an unclosed quote", cwd: aliased, args: "broken", refused: "unclosed quote"},
		{name: "a command git does not know, no alias", cwd: aliased, args: "frobnicate"},
		{name: "a command git does not know under autocorrect", cwd: autocorrect, args: "pus --no-verify", refused: "help.autocorrect"},
		{name: "a command git does not know when autocorrect only shows", cwd: showing, args: "pus"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := w.shim(tc.cwd, tc.env...)
			d := s.Decide(append([]string{"git"}, splitArgs(tc.args)...))
			if tc.refused != "" {
				if !strings.Contains(d.Refusal, tc.refused) {
					t.Fatalf("got %+v, want a refusal containing %q", d, tc.refused)
				}
				return
			}
			if d.Refusal != "" {
				t.Fatalf("refused: %s", d.Refusal)
			}
			if d.Path != w.git {
				t.Errorf("path %q, want the real git %q", d.Path, w.git)
			}
			for _, want := range tc.wantEnv {
				if !slices.Contains(d.Env, want) {
					t.Errorf("env lacks %s", want)
				}
			}
		})
	}
}

func TestDecideGitSetsClaudeCodeForPushOnly(t *testing.T) {
	w := newWorld(t)
	work := w.repo("clone", "https://github.com/other/clone.git")
	for _, args := range []string{"commit -m x", "status", "merge topic"} {
		d := w.shim(work).Decide(append([]string{"git"}, strings.Fields(args)...))
		if d.Refusal != "" {
			t.Fatalf("%s refused: %s", args, d.Refusal)
		}
		for _, kv := range d.Env {
			if strings.HasPrefix(kv, "CLAUDECODE=") {
				t.Errorf("%s: env carries %s", args, kv)
			}
		}
	}
}

func TestDecideGitDoesNotLeakTheEnvironmentInARefusal(t *testing.T) {
	w := newWorld(t)
	work := w.repo("clone", "https://github.com/other/clone.git")
	d := w.shim(work, "GH_TOKEN=ghp_secretvalue", "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=core.hooksPath", "GIT_CONFIG_VALUE_0=/x").
		Decide([]string{"git", "push"})
	if d.Refusal == "" || strings.Contains(d.Refusal, "ghp_secretvalue") {
		t.Fatalf("got %q", d.Refusal)
	}
}

func TestDecideGitProfiles(t *testing.T) {
	w := newWorld(t)
	work := w.repo("clone", "https://github.com/other/clone.git")
	plain := w.mkdir(w.tmp + "/plain-home")
	w.write(plain+"/.gitconfig", "[user]\n\tname = T\n")
	configured := w.repo("configured", "https://github.com/other/configured.git")
	w.run(configured, "config", "core.hooksPath", "/nonexistent-hooks")
	aliased := w.repo("aliased", "https://github.com/other/aliased.git")
	w.run(aliased, "config", "alias.p", "push --no-verify")
	w.run(aliased, "config", "alias.pp", "-c core.hooksPath=/dev/null push")
	w.run(aliased, "config", "alias.ok", "push -u")

	devnullHome := w.mkdir(w.tmp + "/devnull-home")
	w.write(devnullHome+"/.gitconfig", "[user]\n\tname = T\n[core]\n\thooksPath = /dev/null\n")
	devnull := Profile{Sandbox: true, HooksPath: "/dev/null"}
	unset := Profile{Sandbox: true}
	named := Profile{Sandbox: true, HooksPath: w.hooks}
	// HOME of the sandbox image: no global core.hooksPath.
	sandboxHome := "HOME=" + plain
	tests := []struct {
		name    string
		profile Profile
		cwd     string
		args    string
		env     []string
		refused string // a substring of the refusal; "" lets the call through
		claude  bool   // the real git is handed CLAUDECODE=1
	}{
		{name: "workstation: a push gets CLAUDECODE", cwd: work, args: "push origin feat", claude: true},
		{name: "workstation: no hooks path is refused", cwd: work, args: "push", env: []string{sandboxHome}, refused: "not set"},
		{name: "workstation: another hooks path is refused", cwd: work, args: "-c core.hooksPath=/dev/null commit -m x", refused: "core.hooksPath"},

		{name: "sandbox, unset: a push goes through without CLAUDECODE", profile: unset, cwd: work, args: "push origin feat", env: []string{sandboxHome}},
		{name: "sandbox, unset: a commit goes through", profile: unset, cwd: work, args: "commit -m x", env: []string{sandboxHome}},
		{name: "sandbox, unset: a CLAUDECODE of the call is left as it is", profile: unset, cwd: work, args: "push", env: []string{sandboxHome, "CLAUDECODE=0"}},
		{name: "sandbox, unset: -c core.hooksPath=/dev/null", profile: unset, cwd: work, args: "-c core.hooksPath=/dev/null push",
			env: []string{sandboxHome}, refused: "this image sets none"},
		{name: "sandbox, unset: -c core.hooksPath= (empty)", profile: unset, cwd: work, args: "-c core.hooksPath= commit -m x",
			env: []string{sandboxHome}, refused: "this image sets none"},
		{name: "sandbox, unset: -c core.hookspath in another case", profile: unset, cwd: work, args: "-c core.hookspath=/x commit -m x",
			env: []string{sandboxHome}, refused: "this image sets none"},
		{name: "sandbox, unset: --config-env", profile: unset, cwd: work, args: "--config-env=core.hooksPath=EVIL push",
			env: []string{sandboxHome, "EVIL=/dev/null"}, refused: "this image sets none"},
		{name: "sandbox, unset: GIT_CONFIG_COUNT", profile: unset, cwd: work, args: "push",
			env:     []string{sandboxHome, "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=core.hooksPath", "GIT_CONFIG_VALUE_0=/x"},
			refused: "this image sets none"},
		{name: "sandbox, unset: GIT_CONFIG_PARAMETERS", profile: unset, cwd: work, args: "commit -m x",
			env: []string{sandboxHome, "GIT_CONFIG_PARAMETERS='core.hookspath'='/x'"}, refused: "this image sets none"},
		{name: "sandbox, unset: a global core.hooksPath", profile: unset, cwd: work, args: "push", refused: "this image sets none"},
		{name: "sandbox, unset: the repository's own core.hooksPath", profile: unset, cwd: configured, args: "push",
			env: []string{sandboxHome}, refused: "/nonexistent-hooks"},
		{name: "sandbox, unset: an alias that replaces the hooks path", profile: unset, cwd: aliased, args: "pp",
			env: []string{sandboxHome}, refused: "this image sets none"},
		{name: "sandbox, unset: an alias of a harmless push", profile: unset, cwd: aliased, args: "ok", env: []string{sandboxHome}},
		{name: "sandbox, unset: push --no-verify", profile: unset, cwd: work, args: "push --no-verify", env: []string{sandboxHome}, refused: "skips the managed hooks"},
		{name: "sandbox, unset: push --no-verif", profile: unset, cwd: work, args: "push --no-verif", env: []string{sandboxHome}, refused: "skips the managed hooks"},
		{name: "sandbox, unset: commit -n", profile: unset, cwd: work, args: "commit -nm x", env: []string{sandboxHome}, refused: "skips the managed hooks"},
		{name: "sandbox, unset: an alias that skips the hooks", profile: unset, cwd: aliased, args: "p", env: []string{sandboxHome}, refused: "skips the managed hooks"},
		{name: "sandbox, unset: GIT_EXEC_PATH", profile: unset, cwd: work, args: "push", env: []string{sandboxHome, "GIT_EXEC_PATH=/x"}, refused: "GIT_EXEC_PATH"},
		{name: "sandbox, unset: GIT_TEMPLATE_DIR", profile: unset, cwd: work, args: "commit -m x", env: []string{sandboxHome, "GIT_TEMPLATE_DIR=/x"}, refused: "GIT_TEMPLATE_DIR"},
		{name: "sandbox, unset: --exec-path=", profile: unset, cwd: work, args: "--exec-path=/x push", env: []string{sandboxHome}, refused: "--exec-path"},
		{name: "sandbox, unset: a command that runs no hook", profile: unset, cwd: work, args: "-c core.hooksPath=/dev/null log", env: []string{sandboxHome}},
		{name: "sandbox, unset: merge is not held to the hooks path", profile: unset, cwd: work, args: "-c core.hooksPath=/dev/null merge topic", env: []string{sandboxHome}},

		{name: "sandbox, named: the named directory", profile: named, cwd: work, args: "push origin feat"},
		{name: "sandbox, named: the named directory by -c", profile: named, cwd: work, args: "-c core.hooksPath=" + w.hooks + " commit -m x", env: []string{sandboxHome}},
		{name: "sandbox, named: no hooks path", profile: named, cwd: work, args: "push", env: []string{sandboxHome}, refused: "it must be " + w.hooks},
		{name: "sandbox, named: another directory", profile: named, cwd: work, args: "-c core.hooksPath=/dev/null push", refused: "not the hooks directory " + w.hooks},
		{name: "sandbox, named: the repository's own core.hooksPath", profile: named, cwd: configured, args: "commit -m x", refused: "/nonexistent-hooks"},
		{name: "sandbox, named: push --no-verify", profile: named, cwd: work, args: "push --no-verify", refused: "skips the managed hooks"},

		{name: "sandbox, /dev/null: the image's own setting", profile: devnull, cwd: work, args: "push origin feat", env: []string{"HOME=" + devnullHome}},
		{name: "sandbox, /dev/null: a commit", profile: devnull, cwd: work, args: "commit -m x", env: []string{"HOME=" + devnullHome}},
		{name: "sandbox, /dev/null: -c core.hooksPath=/dev/null, equal", profile: devnull, cwd: work, args: "-c core.hooksPath=/dev/null push",
			env: []string{sandboxHome}},
		{name: "sandbox, /dev/null: unset", profile: devnull, cwd: work, args: "push", env: []string{sandboxHome}, refused: "it must be /dev/null"},
		{name: "sandbox, /dev/null: -c core.hooksPath= (empty)", profile: devnull, cwd: work, args: "-c core.hooksPath= commit -m x",
			env: []string{"HOME=" + devnullHome}, refused: "not the hooks directory /dev/null"},
		{name: "sandbox, /dev/null: another directory", profile: devnull, cwd: work, args: "-c core.hooksPath=" + w.hooks + " push",
			env: []string{"HOME=" + devnullHome}, refused: "not the hooks directory /dev/null"},
		{name: "sandbox, /dev/null: the managed directory of a workstation", profile: devnull, cwd: work, args: "push", refused: "not the hooks directory /dev/null"},
		{name: "sandbox, /dev/null: the repository's own core.hooksPath", profile: devnull, cwd: configured, args: "push",
			env: []string{"HOME=" + devnullHome}, refused: "/nonexistent-hooks"},
		{name: "sandbox, /dev/null: GIT_CONFIG_COUNT", profile: devnull, cwd: work, args: "push",
			env:     []string{"HOME=" + devnullHome, "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=core.hooksPath", "GIT_CONFIG_VALUE_0=/x"},
			refused: "not the hooks directory /dev/null"},
		{name: "sandbox, /dev/null: push --no-verify", profile: devnull, cwd: work, args: "push --no-verify",
			env: []string{"HOME=" + devnullHome}, refused: "skips the managed hooks"},
		{name: "sandbox, /dev/null: commit -n", profile: devnull, cwd: work, args: "commit -nm x",
			env: []string{"HOME=" + devnullHome}, refused: "skips the managed hooks"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := w.shim(tc.cwd, tc.env...)
			s.Profile = tc.profile
			d := s.Decide(append([]string{"git"}, strings.Fields(tc.args)...))
			if tc.refused != "" {
				if !strings.Contains(d.Refusal, tc.refused) {
					t.Fatalf("got %+v, want a refusal containing %q", d, tc.refused)
				}
				return
			}
			if d.Refusal != "" {
				t.Fatalf("refused: %s", d.Refusal)
			}
			if got := slices.Contains(d.Env, "CLAUDECODE=1"); got != tc.claude {
				t.Errorf("CLAUDECODE=1 in the environment is %v, want %v", got, tc.claude)
			}
			if len(tc.env) > 0 && slices.Contains(tc.env, "CLAUDECODE=0") && !slices.Contains(d.Env, "CLAUDECODE=0") {
				t.Errorf("the sandbox profile changed CLAUDECODE: %v", d.Env)
			}
		})
	}
}
