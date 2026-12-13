package apireview

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// tree is a root directory with a sibling directory outside it, and links that try to reach it.
type tree struct {
	t       *testing.T
	base    string
	root    string
	outside string
}

func newTree(t *testing.T) tree {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	tr := tree{t: t, base: base, root: filepath.Join(base, "root"), outside: filepath.Join(base, "outside")}
	tr.write("root/a.txt", "alpha\n")
	tr.write("root/sub/b.txt", "beta\n")
	tr.write("root/.git/config", "[core]\n")
	tr.write("root/sub/.git/x", "nested\n")
	tr.write("outside/secret.txt", "secret\n")
	if err := os.Symlink(".git/config", filepath.Join(tr.root, "link-git")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(tr.outside, filepath.Join(tr.root, "link-out-dir")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(tr.outside, "secret.txt"), filepath.Join(tr.root, "link-out-file")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("sub/b.txt", filepath.Join(tr.root, "link-in")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../outside/secret.txt", filepath.Join(tr.root, "sub", "link-up")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(tr.root, "pipe"), 0o600); err != nil {
		t.Fatal(err)
	}
	return tr
}

func (tr tree) write(rel, content string) {
	tr.t.Helper()
	p := filepath.Join(tr.base, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		tr.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		tr.t.Fatal(err)
	}
}

func (tr tree) confiner(t *testing.T) *confiner {
	t.Helper()
	c, err := newConfiner(tr.root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.release)
	return c
}

func TestResolve(t *testing.T) {
	tr := newTree(t)
	c := tr.confiner(t)
	tests := []struct {
		name    string
		path    string
		want    string
		outside bool
		git     bool
		failure string
	}{
		{name: "relative file", path: "a.txt", want: "a.txt"},
		{name: "dot", path: ".", want: "."},
		{name: "dot dot inside the root", path: "./sub/../a.txt", want: "a.txt"},
		{name: "absolute inside the root", path: filepath.Join(tr.root, "sub", "b.txt"), want: "sub/b.txt"},
		{name: "link that stays inside", path: "link-in", want: "sub/b.txt"},
		{name: "dot dot out", path: "../outside/secret.txt", outside: true},
		{name: "dot dot out of a subdirectory", path: "sub/../../outside/secret.txt", outside: true},
		{name: "many dot dots", path: strings.Repeat("../", 40) + "etc/passwd", outside: true},
		{name: "absolute outside", path: filepath.Join(tr.outside, "secret.txt"), outside: true},
		{name: "absolute outside that does not exist", path: "/definitely/not/here", outside: true},
		{name: "the parent of the root", path: tr.base, outside: true},
		{name: "link to a directory outside", path: "link-out-dir/secret.txt", outside: true},
		{name: "link to a directory outside, itself", path: "link-out-dir", outside: true},
		{name: "link to a file outside", path: "link-out-file", outside: true},
		{name: "relative link that climbs out", path: "sub/link-up", outside: true},
		{name: "git directory", path: ".git", git: true},
		{name: "file in the git directory", path: ".git/config", git: true},
		{name: "file in a nested git directory", path: "sub/.git/x", git: true},
		{name: "absolute path in the git directory", path: filepath.Join(tr.root, ".git", "config"), git: true},
		{name: "dot dot into the git directory", path: "sub/../.git/config", git: true},
		{name: "link into the git directory", path: "link-git", git: true},
		{name: "missing file", path: "missing.txt", failure: "no such file"},
		{name: "empty", path: "", failure: "empty"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rel, _, err := c.resolve(tt.path)
			switch {
			case tt.outside:
				if !errors.Is(err, errOutsideRoot) {
					t.Fatalf("resolve(%q) = %q, %v; want errOutsideRoot", tt.path, rel, err)
				}
			case tt.git:
				if !errors.Is(err, errGitDir) {
					t.Fatalf("resolve(%q) = %q, %v; want errGitDir", tt.path, rel, err)
				}
			case tt.failure != "":
				if err == nil || !strings.Contains(err.Error(), tt.failure) {
					t.Fatalf("resolve(%q) error = %v, want one containing %q", tt.path, err, tt.failure)
				}
				if errors.Is(err, errOutsideRoot) {
					t.Fatalf("resolve(%q) = %v, want a plain failure", tt.path, err)
				}
			default:
				if err != nil || rel != tt.want {
					t.Fatalf("resolve(%q) = %q, %v; want %q", tt.path, rel, err, tt.want)
				}
			}
		})
	}
}

func TestResolveThroughASymlinkedRoot(t *testing.T) {
	tr := newTree(t)
	link := filepath.Join(tr.base, "root-link")
	if err := os.Symlink(tr.root, link); err != nil {
		t.Fatal(err)
	}
	c, err := newConfiner(link)
	if err != nil {
		t.Fatal(err)
	}
	defer c.release()
	for _, name := range []string{"a.txt", filepath.Join(link, "a.txt"), filepath.Join(tr.root, "a.txt")} {
		if rel, _, resolveErr := c.resolve(name); resolveErr != nil || rel != "a.txt" {
			t.Errorf("resolve(%q) = %q, %v; want a.txt", name, rel, resolveErr)
		}
	}
	if _, _, resolveErr := c.resolve("link-out-file"); !errors.Is(resolveErr, errOutsideRoot) {
		t.Errorf("resolve(link-out-file) = %v, want errOutsideRoot", resolveErr)
	}
}

func TestNewConfinerRefusesWhatIsNotADirectory(t *testing.T) {
	tr := newTree(t)
	for _, dir := range []string{filepath.Join(tr.root, "a.txt"), filepath.Join(tr.root, "missing")} {
		if c, openErr := newConfiner(dir); openErr == nil {
			c.release()
			t.Errorf("newConfiner(%q) succeeded", dir)
		}
	}
}

func TestFIFOIsRefusedWithoutBlocking(t *testing.T) {
	tr := newTree(t)
	c := tr.confiner(t)
	rel, info, err := c.resolve("pipe")
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().IsRegular() {
		t.Fatalf("a FIFO reports mode %v", info.Mode())
	}
	done := make(chan error, 1)
	go func() {
		f, openErr := c.openRegular(rel)
		if openErr == nil {
			_ = f.Close()
		}
		done <- openErr
	}()
	select {
	case openErr := <-done:
		if !errors.Is(openErr, errNotRegular) {
			t.Errorf("openRegular(pipe) = %v, want errNotRegular", openErr)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("openRegular blocked on a FIFO")
	}
	out, isError := c.execute(t.Context(), "read", []byte(`{"path":"pipe"}`))
	if !isError {
		t.Errorf("read of a FIFO succeeded: %q", out)
	}
}

func TestDeviceIsRefused(t *testing.T) {
	tr := newTree(t)
	c := tr.confiner(t)
	if err := os.Symlink("/dev/null", filepath.Join(tr.root, "null")); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/dev/null", "null"} {
		if out, isError := c.execute(t.Context(), "read", []byte(`{"path":"`+path+`"}`)); !isError {
			t.Errorf("read of %s succeeded: %q", path, out)
		}
	}
}

func TestOpenRegularRefusesALinkMadeAfterResolve(t *testing.T) {
	tr := newTree(t)
	c := tr.confiner(t)
	rel, _, err := c.resolve("a.txt")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(filepath.Join(tr.root, "a.txt")); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(filepath.Join(tr.outside, "secret.txt"), filepath.Join(tr.root, "a.txt")); err != nil {
		t.Fatal(err)
	}
	f, err := c.openRegular(rel)
	if err == nil {
		_ = f.Close()
		t.Fatal("openRegular followed a link that leaves the root")
	}
	if strings.Contains(err.Error(), "secret") {
		t.Errorf("error leaks the target: %v", err)
	}
}
