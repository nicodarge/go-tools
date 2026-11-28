package plugincheck

import (
	"bytes"
	"crypto/sha256"
	"debug/elf"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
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
		"path-escape":           "path escapes from parent",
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

func TestPathEscapeIsTheOnlyProblem(t *testing.T) {
	errs := Check("testdata/broken/path-escape", Options{})
	if len(errs) != 1 || !strings.Contains(errs[0].Error(), "path escapes from parent") {
		t.Errorf("problems = %v", errs)
	}
}

func TestKeysAreCaseSensitive(t *testing.T) {
	good := string(readBytes(t, "testdata/good/package.json"))
	for name, text := range map[string]string{
		"Version":         strings.Replace(good, `"version"`, `"Version"`, 1),
		"PaperclipPlugin": strings.Replace(good, `"paperclipPlugin"`, `"PaperclipPlugin"`, 1),
		"Manifest":        strings.Replace(good, `"manifest"`, `"Manifest"`, 1),
		"Worker":          strings.Replace(good, `"worker"`, `"Worker"`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			if text == good {
				t.Fatal("the key was not replaced")
			}
			dir := copyGood(t)
			write(t, filepath.Join(dir, "package.json"), text)
			if errs := Check(dir, Options{}); len(errs) == 0 {
				t.Error("accepted")
			}
		})
	}
	t.Run("manifest Version", func(t *testing.T) {
		dir := copyGood(t)
		write(t, filepath.Join(dir, "dist", "manifest.js"), `export default {"Version":"1.2.3"};`+"\n")
		errs := Check(dir, Options{})
		if len(errs) != 1 || !strings.Contains(errs[0].Error(), "no string version") {
			t.Errorf("problems = %v", errs)
		}
	})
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
	static := writeELF(t, "")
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
	t.Run("symbolic link", func(t *testing.T) {
		link := filepath.Join(t.TempDir(), "worker")
		if err := os.Symlink(static, link); err != nil {
			t.Skipf("no symbolic links here: %v", err)
		}
		if errs := Check("testdata/good", Options{Binary: link}); len(errs) != 0 {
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
		bin := writeELF(t, "/lib64/ld-linux-x86-64.so.2")
		errs := Check("testdata/good", Options{Binary: bin})
		if len(errs) != 1 || !strings.Contains(errs[0].Error(), "PT_INTERP") {
			t.Errorf("problems: %v", errs)
		}
	})
}

func TestCommandLine(t *testing.T) {
	static := writeELF(t, "")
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
	if err := writeBytes(path, []byte(text)); err != nil {
		t.Fatal(err)
	}
}

func writeBytes(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	return root.WriteFile(filepath.Base(path), data, 0o600)
}

func readBytes(t *testing.T, path string) []byte {
	t.Helper()
	data, err := fs.ReadFile(os.DirFS(filepath.Dir(path)), filepath.Base(path))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func copyFile(t *testing.T, src string) string {
	t.Helper()
	dst := filepath.Join(t.TempDir(), "worker")
	if err := writeBytes(dst, readBytes(t, src)); err != nil {
		t.Fatal(err)
	}
	return dst
}

func copyGood(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("testdata/good")); err != nil {
		t.Fatal(err)
	}
	return dir
}

func digest(t *testing.T, path string) string {
	t.Helper()
	sum := sha256.Sum256(readBytes(t, path))
	return hex.EncodeToString(sum[:])
}

// writeELF writes a minimal 64-bit little-endian x86-64 ELF executable with one PT_LOAD segment,
// and a PT_INTERP segment when interp is set.
func writeELF(t *testing.T, interp string) string {
	t.Helper()
	phnum := uint16(1)
	if interp != "" {
		phnum = 2
	}
	const ehsize, phentsize = 64, 56
	hdr := elf.Header64{
		Type:      uint16(elf.ET_EXEC),
		Machine:   uint16(elf.EM_X86_64),
		Version:   uint32(elf.EV_CURRENT),
		Phoff:     ehsize,
		Ehsize:    ehsize,
		Phentsize: phentsize,
		Phnum:     phnum,
	}
	copy(hdr.Ident[:], elf.ELFMAG)
	hdr.Ident[elf.EI_CLASS] = byte(elf.ELFCLASS64)
	hdr.Ident[elf.EI_DATA] = byte(elf.ELFDATA2LSB)
	hdr.Ident[elf.EI_VERSION] = byte(elf.EV_CURRENT)
	end := uint64(ehsize + phentsize*uint32(phnum))
	progs := []elf.Prog64{{Type: uint32(elf.PT_LOAD), Flags: uint32(elf.PF_R), Filesz: end, Memsz: end, Align: 1}}
	tail := []byte(interp + "\x00")
	if interp != "" {
		progs = append(progs, elf.Prog64{Type: uint32(elf.PT_INTERP), Flags: uint32(elf.PF_R), Off: end, Filesz: uint64(len(tail)), Memsz: uint64(len(tail)), Align: 1})
	} else {
		tail = nil
	}
	var buf bytes.Buffer
	for _, v := range []any{hdr, progs} {
		if err := binary.Write(&buf, binary.LittleEndian, v); err != nil {
			t.Fatal(err)
		}
	}
	buf.Write(tail)
	path := filepath.Join(t.TempDir(), "worker")
	if err := writeBytes(path, buf.Bytes()); err != nil {
		t.Fatal(err)
	}
	return path
}
