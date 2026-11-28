package plugincheck

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func joined(errs []error) string {
	return errors.Join(errs...).Error()
}

func TestGoodDirectory(t *testing.T) {
	if errs := Check("testdata/good", Options{}); len(errs) != 0 {
		t.Fatalf("unexpected problems: %v", errs)
	}
	if errs := Check("testdata/good", Options{Tag: "v1.2.3"}); len(errs) != 0 {
		t.Fatalf("unexpected problems with the matching tag: %v", errs)
	}
}

func TestBrokenDirectories(t *testing.T) {
	for dir, want := range map[string]string{
		"dependencies":          "has a dependencies key",
		"empty-dependencies":    "has a dependencies key",
		"scripts":               "has a scripts key",
		"no-plugin":             "no paperclipPlugin object",
		"no-worker-key":         "paperclipPlugin.worker is missing",
		"no-manifest-key":       "paperclipPlugin.manifest is missing",
		"no-version":            "no version",
		"manifest-not-export":   "is not `export default {json};`",
		"manifest-not-object":   "not a JSON object",
		"manifest-bad-json":     "not JSON",
		"manifest-version":      `manifest version "1.2.4" differs`,
		"manifest-no-version":   "no string version",
		"shim-long":             "27 lines, at most 20",
		"shim-two-spawns":       "2 spawn( calls",
		"shim-no-spawn":         "0 spawn( calls",
		"missing-manifest-file": "manifest.js",
		"path-escape":           "outside.js",
	} {
		t.Run(dir, func(t *testing.T) {
			errs := Check(filepath.Join("testdata", "broken", dir), Options{})
			if len(errs) == 0 {
				t.Fatal("no problem reported")
			}
			if got := joined(errs); !strings.Contains(got, want) {
				t.Errorf("problems %q lack %q", got, want)
			}
		})
	}
}

func TestMissingDirectoryAndPackage(t *testing.T) {
	for _, dir := range []string{filepath.Join(t.TempDir(), "absent"), t.TempDir()} {
		if errs := Check(dir, Options{}); len(errs) == 0 {
			t.Errorf("no problem for %s", dir)
		}
	}
}

func TestInvalidPackageJSON(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "package.json"), "{")
	errs := Check(dir, Options{})
	if len(errs) != 1 || !strings.Contains(errs[0].Error(), "package.json") {
		t.Errorf("problems = %v", errs)
	}
}

func TestTag(t *testing.T) {
	for tag, want := range map[string]string{
		"v1.2.4":   `--tag v1.2.4 does not match the package.json version "1.2.3"`,
		"1.2.3":    "is not vX.Y.Z",
		"v1.2":     "is not vX.Y.Z",
		"v1.2.3\n": "is not vX.Y.Z",
	} {
		errs := Check("testdata/good", Options{Tag: tag})
		if len(errs) == 0 || !strings.Contains(joined(errs), want) {
			t.Errorf("tag %q: problems %v lack %q", tag, errs, want)
		}
	}
}

func TestManifestFormat(t *testing.T) {
	const body = `{"id":"example","version":"1.2.3"}`
	for name, text := range map[string]string{
		"no newline":         "export default " + body + ";",
		"two newlines":       "export default " + body + ";\n\n",
		"no semicolon":       "export default " + body + "\n",
		"crlf":               "export default " + body + ";\r\n",
		"leading whitespace": " export default " + body + ";\n",
		"space before end":   "export default " + body + " ;\n",
		"pretty after brace": "export default " + body + "\n;\n",
		"two statements":     "export default " + body + ";\nexport const x = 1;\n",
		"trailing data":      "export default " + body + " {};\n",
		"empty":              "",
	} {
		t.Run(name, func(t *testing.T) {
			dir := copyGood(t)
			write(t, filepath.Join(dir, "dist", "manifest.js"), text)
			if errs := Check(dir, Options{}); len(errs) == 0 {
				t.Error("accepted")
			}
		})
	}
	t.Run("multi-line json", func(t *testing.T) {
		dir := copyGood(t)
		write(t, filepath.Join(dir, "dist", "manifest.js"), "export default {\n  \"version\": \"1.2.3\"\n};\n")
		if errs := Check(dir, Options{}); len(errs) != 0 {
			t.Errorf("problems: %v", errs)
		}
	})
}

func TestShimLineCount(t *testing.T) {
	line := "// padding\n"
	for lines, ok := range map[int]bool{19: true, 20: true, 21: false} {
		dir := copyGood(t)
		write(t, filepath.Join(dir, "dist", "worker.js"), "spawn(x);\n"+strings.Repeat(line, lines-1))
		if got := len(Check(dir, Options{})) == 0; got != ok {
			t.Errorf("%d lines: accepted = %v, want %v", lines, got, ok)
		}
	}
	dir := copyGood(t)
	write(t, filepath.Join(dir, "dist", "worker.js"), "spawn(x);\n"+strings.Repeat(line, 19)+"// no newline")
	if errs := Check(dir, Options{}); len(errs) == 0 {
		t.Error("an unterminated 21st line was not counted")
	}
}

func TestBinary(t *testing.T) {
	static := buildStatic(t)
	t.Run("static", func(t *testing.T) {
		if errs := Check("testdata/good", Options{Binary: static}); len(errs) != 0 {
			t.Errorf("problems: %v", errs)
		}
	})
	t.Run("digest matches", func(t *testing.T) {
		bin := copyFile(t, static)
		write(t, bin+".sha256", digest(t, bin)+"  worker\n")
		if errs := Check("testdata/good", Options{Binary: bin}); len(errs) != 0 {
			t.Errorf("problems: %v", errs)
		}
	})
	t.Run("digest differs", func(t *testing.T) {
		bin := copyFile(t, static)
		write(t, bin+".sha256", strings.Repeat("0", 64)+"  worker\n")
		errs := Check("testdata/good", Options{Binary: bin})
		if len(errs) != 1 || !strings.Contains(errs[0].Error(), "differs from") {
			t.Errorf("problems: %v", errs)
		}
	})
	t.Run("digest malformed", func(t *testing.T) {
		for _, text := range []string{"", "not a digest\n", strings.ToUpper(digest(t, static)) + "\n"} {
			bin := copyFile(t, static)
			write(t, bin+".sha256", text)
			if errs := Check("testdata/good", Options{Binary: bin}); len(errs) != 1 {
				t.Errorf("%q: problems = %v", text, errs)
			}
		}
	})
	t.Run("digest alone", func(t *testing.T) {
		bin := copyFile(t, static)
		write(t, bin+".sha256", digest(t, bin)+"\n")
		if errs := Check("testdata/good", Options{Binary: bin}); len(errs) != 0 {
			t.Errorf("problems: %v", errs)
		}
	})
	t.Run("not ELF", func(t *testing.T) {
		bin := filepath.Join(t.TempDir(), "worker")
		write(t, bin, "#!/bin/sh\n")
		errs := Check("testdata/good", Options{Binary: bin})
		if len(errs) != 1 || !strings.Contains(errs[0].Error(), "not an ELF file") {
			t.Errorf("problems: %v", errs)
		}
	})
	t.Run("missing", func(t *testing.T) {
		if errs := Check("testdata/good", Options{Binary: filepath.Join(t.TempDir(), "worker")}); len(errs) != 1 {
			t.Errorf("problems: %v", errs)
		}
	})
	t.Run("dynamic", func(t *testing.T) {
		bin := buildDynamic(t)
		errs := Check("testdata/good", Options{Binary: bin})
		if len(errs) != 1 || !strings.Contains(errs[0].Error(), "PT_INTERP") {
			t.Errorf("problems: %v", errs)
		}
	})
}

func TestCommandLine(t *testing.T) {
	static := buildStatic(t)
	for name, tc := range map[string]struct {
		args []string
		code int
		out  string
		err  string
	}{
		"valid":        {[]string{"--tag", "v1.2.3", "--binary", static, "testdata/good"}, 0, "testdata/good is valid", ""},
		"broken":       {[]string{"testdata/broken/scripts"}, 1, "", "has a scripts key"},
		"no directory": {nil, 2, "", "usage:"},
		"two":          {[]string{"a", "b"}, 2, "", "usage:"},
		"unknown flag": {[]string{"--nope", "a"}, 2, "", "usage:"},
		"help":         {[]string{"-h"}, 0, "usage:", ""},
	} {
		t.Run(name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if code := Main(tc.args, &stdout, &stderr); code != tc.code {
				t.Errorf("exit %d, want %d (stderr %q)", code, tc.code, stderr.String())
			}
			if !strings.Contains(stdout.String(), tc.out) || !strings.Contains(stderr.String(), tc.err) {
				t.Errorf("stdout %q, stderr %q", stdout.String(), stderr.String())
			}
		})
	}
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func copyFile(t *testing.T, src string) string {
	t.Helper()
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "worker")
	if err := os.WriteFile(dst, data, 0o700); err != nil {
		t.Fatal(err)
	}
	return dst
}

func copyGood(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"package.json", "dist/manifest.js", "dist/worker.js"} {
		data, err := os.ReadFile(filepath.Join("testdata", "good", name))
		if err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(dir, name), string(data))
	}
	return dir
}

func digest(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func buildStatic(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	write(t, filepath.Join(dir, "main.go"), "package main\n\nfunc main() {}\n")
	out := filepath.Join(dir, "static")
	cmd := exec.Command("go", "build", "-o", out, "main.go")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GO111MODULE=off", "GOFLAGS=")
	if msg, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, msg)
	}
	return out
}

func buildDynamic(t *testing.T) string {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("a dynamic ELF needs a Linux C toolchain")
	}
	cc, err := exec.LookPath("cc")
	if err != nil {
		t.Skip("no C compiler")
	}
	dir := t.TempDir()
	write(t, filepath.Join(dir, "main.c"), "int main(void) { return 0; }\n")
	out := filepath.Join(dir, "dynamic")
	cmd := exec.Command(cc, "-o", out, "main.c")
	cmd.Dir = dir
	if msg, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("the C compiler cannot build a program: %v\n%s", err, msg)
	}
	return out
}
