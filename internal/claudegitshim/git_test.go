package claudegitshim

import (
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

	tests := []struct {
		name    string
		cwd     string
		args    string
		env     []string
		refused string // a substring of the refusal; "" lets the call through
		wantEnv []string
	}{
		{name: "a plain push goes through with CLAUDECODE set", cwd: work, args: "push origin feat",
			wantEnv: []string{"CLAUDECODE=1", "CLAUDE_GIT_SHIM_HOPS=1"}},
		{name: "an empty CLAUDECODE is replaced", cwd: work, args: "push", env: []string{"CLAUDECODE="}, wantEnv: []string{"CLAUDECODE=1"}},
		{name: "a cleared CLAUDECODE is set again", cwd: work, args: "push", env: []string{"CLAUDECODE=0"}, wantEnv: []string{"CLAUDECODE=1"}},
		{name: "push --no-verify", cwd: work, args: "push --no-verify", refused: "skips the managed hooks"},
		{name: "push --no-verif", cwd: work, args: "push origin feat --no-verif", refused: "skips the managed hooks"},
		{name: "push --no-verify behind global options", cwd: work, args: "-C . -c color.ui=never push --no-verify", refused: "skips the managed hooks"},
		{name: "commit --no-verify", cwd: work, args: "commit --no-verify -m x", refused: "skips the managed hooks"},
		{name: "commit -n", cwd: work, args: "commit -nm x", refused: "skips the managed hooks"},
		{name: "merge --no-verify", cwd: work, args: "merge --no-verify x", refused: "skips the managed hooks"},
		{name: "am -n", cwd: work, args: "am -n", refused: "skips the managed hooks"},
		{name: "rebase --no-verify", cwd: work, args: "rebase --no-verify main", refused: "skips the managed hooks"},
		{name: "cherry-pick --no-verify", cwd: work, args: "cherry-pick --no-verify abc", refused: "skips the managed hooks"},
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
		{name: "a directory that does not exist", cwd: work, args: "-C /nonexistent push", refused: "core.hooksPath"},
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
		{name: "a shell alias is left to the git it runs", cwd: aliased, args: "q"},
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
