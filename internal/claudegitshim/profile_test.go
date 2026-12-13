package claudegitshim

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadProfile(t *testing.T) {
	tests := []struct {
		name    string
		content string
		mode    os.FileMode
		owner   int // 0: the owner of the test process
		want    Profile
		refused string // a substring of the error; "" is accepted
	}{
		{name: "workstation", content: "workstation\n", want: Profile{}},
		{name: "sandbox", content: "sandbox\n", want: Profile{Sandbox: true}},
		{name: "sandbox without a final newline", content: "sandbox", want: Profile{Sandbox: true}},
		{name: "sandbox with an empty hooks_path", content: "sandbox\nhooks_path=\n", want: Profile{Sandbox: true}},
		{name: "sandbox with a hooks_path", content: "sandbox\nhooks_path=/opt/hooks\n", want: Profile{Sandbox: true, HooksPath: "/opt/hooks"}},
		{name: "sandbox with /dev/null", content: "sandbox\nhooks_path=/dev/null\n", want: Profile{Sandbox: true, HooksPath: "/dev/null"}},
		{name: "comments, blank lines and CRLF", content: "# the image\r\n\r\nsandbox\r\n# hooks\r\nhooks_path=/opt/hooks\r\n",
			want: Profile{Sandbox: true, HooksPath: "/opt/hooks"}},
		{name: "surrounding blanks", content: "  sandbox  \n\thooks_path=/opt/hooks \n", want: Profile{Sandbox: true, HooksPath: "/opt/hooks"}},
		{name: "an empty file", content: "", refused: "names no profile"},
		{name: "comments only", content: "# nothing\n", refused: "names no profile"},
		{name: "an unknown profile", content: "workstations\n", refused: `unknown profile "workstations"`},
		{name: "a profile in another case", content: "Sandbox\n", refused: "unknown profile"},
		{name: "two profiles", content: "workstation\nsandbox\n", refused: "unknown line"},
		{name: "the profile after another line", content: "hooks_path=/x\nsandbox\n", refused: "unknown profile"},
		{name: "an unknown key", content: "sandbox\nhook_path=/x\n", refused: "unknown line"},
		{name: "hooks_path of the workstation profile", content: "workstation\nhooks_path=/x\n", refused: "belongs to the sandbox profile"},
		{name: "hooks_path twice", content: "sandbox\nhooks_path=/x\nhooks_path=/y\n", refused: "given twice"},
		{name: "hooks_path twice, the second empty", content: "sandbox\nhooks_path=/x\nhooks_path=\n", refused: "given twice"},
		{name: "a relative hooks_path", content: "sandbox\nhooks_path=hooks\n", refused: "not a clean absolute directory"},
		{name: "a hooks_path with a dot segment", content: "sandbox\nhooks_path=/opt/../hooks\n", refused: "not a clean absolute directory"},
		{name: "a hooks_path with a trailing slash", content: "sandbox\nhooks_path=/opt/hooks/\n", refused: "not a clean absolute directory"},
		{name: "a hooks_path with a NUL", content: "sandbox\nhooks_path=/opt/\x00hooks\n", refused: "not a clean absolute directory"},
		{name: "a file that others can write", content: "sandbox\n", mode: 0o666, refused: "writable by its group or by others"},
		{name: "a file that the group can write", content: "sandbox\n", mode: 0o664, refused: "writable by its group or by others"},
		{name: "a file of another owner", content: "sandbox\n", owner: os.Getuid() + 1, refused: "not owned by uid"},
		{name: "a file that is too large", content: "sandbox\n" + strings.Repeat("#", maxProfileBytes), refused: "larger than"},
		{name: "a file at the size limit", content: "sandbox\n" + strings.Repeat("#", maxProfileBytes-len("sandbox\n")), want: Profile{Sandbox: true}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "profile")
			if err := os.WriteFile(path, []byte(tc.content), 0o600); err != nil {
				t.Fatal(err)
			}
			if tc.mode != 0 {
				if err := os.Chmod(path, tc.mode); err != nil {
					t.Fatal(err)
				}
			}
			owner := tc.owner
			if owner == 0 {
				owner = os.Getuid()
			}
			got, err := LoadProfile(path, owner)
			if tc.refused != "" {
				if err == nil || !strings.Contains(err.Error(), tc.refused) {
					t.Fatalf("got %+v, %v, want an error containing %q", got, err, tc.refused)
				}
				if got != (Profile{}) {
					t.Errorf("an error came with the profile %+v", got)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("got %+v, %v, want %+v", got, err, tc.want)
			}
		})
	}
}

func TestLoadProfileOfAnUnusualPath(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "real"), []byte("sandbox\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "directory"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("missing", filepath.Join(dir, "dangling")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plain"), []byte("sandbox\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	owner := os.Getuid()
	tests := []struct {
		name    string
		path    string
		want    Profile
		refused string
	}{
		{name: "no such file is the workstation profile", path: filepath.Join(dir, "absent"), want: Profile{}},
		{name: "no such directory is the workstation profile", path: filepath.Join(dir, "absent", "profile"), want: Profile{}},
		{name: "a directory", path: filepath.Join(dir, "directory"), refused: "not a regular file"},
		{name: "a link to a file", path: filepath.Join(dir, "link"), want: Profile{Sandbox: true}},
		{name: "a link to nothing", path: filepath.Join(dir, "dangling"), refused: "a link to nothing"},
		{name: "a path below a file", path: filepath.Join(dir, "plain", "profile"), refused: "cannot be read"},
		{name: "a device", path: "/dev/null", refused: "not a regular file"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := LoadProfile(tc.path, owner)
			if tc.refused != "" {
				if err == nil || !strings.Contains(err.Error(), tc.refused) {
					t.Fatalf("got %+v, %v, want an error containing %q", got, err, tc.refused)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("got %+v, %v, want %+v", got, err, tc.want)
			}
		})
	}
}

func TestLoadProfileOfAnUnreadableFile(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads every file")
	}
	path := filepath.Join(t.TempDir(), "profile")
	if err := os.WriteFile(path, []byte("sandbox\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o000); err != nil {
		t.Fatal(err)
	}
	if got, err := LoadProfile(path, os.Getuid()); err == nil || !strings.Contains(err.Error(), "cannot be read") {
		t.Fatalf("got %+v, %v", got, err)
	}
}
