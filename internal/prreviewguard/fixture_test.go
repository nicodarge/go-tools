package prreviewguard

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type fixture struct {
	t    *testing.T
	tmp  string
	env  []string
	repo map[string]string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(tmp, "home")
	if err = os.MkdirAll(home, 0o750); err != nil {
		t.Fatal(err)
	}
	var env []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(name, "GIT_") || name == "CLAUDE_CODE_ENTRYPOINT" || name == "HOME" || name == "XDG_CONFIG_HOME" {
			continue
		}
		env = append(env, kv)
	}
	env = append(env, "HOME="+home, "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GORACE=atexit_sleep_ms=0")
	fx := &fixture{t: t, tmp: tmp, env: env, repo: map[string]string{}}
	fx.stubBinary(filepath.Join(tmp, "stubs", "gh"), "gh")
	fx.stubBinary(filepath.Join(tmp, "stubs", "record"), "pr-review-record")
	return fx
}

func runIn(dir string, env []string, name string, args ...string) (string, string, error) {
	path, err := systemTool(name)
	if err != nil {
		return "", "", err
	}
	var out, errb bytes.Buffer
	cmd := &exec.Cmd{Path: path, Args: append([]string{name}, args...), Dir: dir, Env: env, Stdout: &out, Stderr: &errb}
	err = cmd.Run()
	return strings.TrimSpace(out.String()), errb.String(), err
}

func (fx *fixture) bareGit(args ...string) string {
	fx.t.Helper()
	out, errText, err := runIn("", fx.env, "git", args...)
	if err != nil {
		fx.t.Fatalf("git %v: %v: %s", args, err, errText)
	}
	return out
}

func (fx *fixture) git(work string, args ...string) string {
	fx.t.Helper()
	return fx.bareGit(append([]string{"-C", work}, args...)...)
}

func (fx *fixture) commit(work, text string) {
	fx.t.Helper()
	if err := os.WriteFile(filepath.Join(work, "f"), []byte(text), 0o600); err != nil {
		fx.t.Fatal(err)
	}
	fx.git(work, "add", "f")
	fx.git(work, "commit", "-qm", text)
}

// record appends a verdict line as pr-review-record does.
func (fx *fixture) record(work, verdict string) {
	fx.t.Helper()
	target := fx.git(work, "rev-parse", "HEAD")
	branch := fx.git(work, "rev-parse", "--abbrev-ref", "HEAD")
	base := fx.git(work, "merge-base", "origin/production", target)
	common := fx.git(work, "rev-parse", "--path-format=absolute", "--git-common-dir")
	f, err := os.OpenFile(filepath.Clean(filepath.Join(common, "pr-review-verdict")), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		fx.t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if _, err = fmt.Fprintf(f, "%s %s %s %s\n", branch, target, verdict, base); err != nil {
		fx.t.Fatal(err)
	}
}

func (fx *fixture) build(name string, origin ...string) string {
	fx.t.Helper()
	url := "https://github.com/nicodarge/{name}.git"
	if len(origin) > 0 {
		url = origin[0]
	}
	bare := filepath.Join(fx.tmp, name+".git")
	work := filepath.Join(fx.tmp, name)
	fx.bareGit("init", "--bare", "-q", bare)
	fx.bareGit("init", "-q", "-b", "production", work)
	for _, kv := range [][2]string{{"user.email", "t@example.invalid"}, {"user.name", "T"}, {"commit.gpgsign", "false"}} {
		fx.git(work, "config", kv[0], kv[1])
	}
	fx.commit(work, "one")
	fx.git(work, "remote", "add", "origin", strings.ReplaceAll(url, "{name}", name))
	fx.git(work, "remote", "set-url", "--push", "origin", bare)
	fx.git(work, "push", "-q", "--no-verify", "origin", "production")
	fx.git(work, "checkout", "-qb", "feat")
	fx.commit(work, "two")
	fx.git(work, "push", "-q", "--no-verify", "-u", "origin", "feat")
	fx.repo[name] = work
	return work
}

func (fx *fixture) writeFile(path, text string) {
	fx.t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		fx.t.Fatal(err)
	}
}

// stubBinary links name in dir to the test binary, which TestMain turns into the stub of that name.
func (fx *fixture) stubBinary(dir, name string) {
	fx.t.Helper()
	self, err := os.Executable()
	if err != nil {
		fx.t.Fatal(err)
	}
	if err = os.MkdirAll(dir, 0o750); err != nil {
		fx.t.Fatal(err)
	}
	if err = os.Symlink(self, filepath.Join(dir, name)); err != nil {
		fx.t.Fatal(err)
	}
}

type invocation struct {
	entrypoint *string
	ghEnv      []string
	withGH     bool
	withRecord bool
	pathOnly   string
	procCwd    string
}

func (fx *fixture) env2(in invocation) []string {
	env := append([]string{}, fx.env...)
	if in.entrypoint != nil {
		env = append(env, "CLAUDE_CODE_ENTRYPOINT="+*in.entrypoint)
	}
	env = append(env, in.ghEnv...)
	path := os.Getenv("PATH")
	switch {
	case in.pathOnly != "":
		path = in.pathOnly
	default:
		if in.withRecord {
			path = filepath.Join(fx.tmp, "stubs", "record") + ":" + path
		}
		if in.withGH {
			path = filepath.Join(fx.tmp, "stubs", "gh") + ":" + path
		}
	}
	return append(env, "PATH="+path)
}

func (fx *fixture) run(payload string, in invocation) (code int, stderr, stdout string) {
	var out, errb bytes.Buffer
	code = Run(strings.NewReader(payload), &out, &errb, fx.env2(in), in.procCwd)
	return code, errb.String(), out.String()
}

func cli() *string {
	s := "cli"
	return &s
}

func bashPayload(command, cwd string) string {
	data, err := json.Marshal(map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": command}, "cwd": cwd})
	if err != nil {
		panic(err)
	}
	return string(data)
}

// systemTool is the program name stands for, found at its system location first and only then on PATH:
// under claude-git-shim PATH starts with the shim, which would judge the calls that build a fixture with
// an isolated git configuration.
func systemTool(name string) (string, error) {
	for _, dir := range []string{"/usr/bin", "/bin", "/usr/local/bin"} {
		path := filepath.Join(dir, name)
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0 {
			return path, nil
		}
	}
	return exec.LookPath(name)
}
