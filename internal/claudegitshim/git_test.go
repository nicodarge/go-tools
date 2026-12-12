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
