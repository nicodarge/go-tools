package claudegitshim

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// ProfilePath is the file that selects the profile. It is read once at start and never replaced by an
// environment variable, since the process under judgment controls its own environment.
const ProfilePath = "/etc/claude-git-shim/profile"

const maxProfileBytes = 4096

// Profile is the set of rules the shim applies. The zero value is the workstation profile.
type Profile struct {
	// Sandbox selects the rules of the Paperclip agents' sandbox image.
	Sandbox bool
	// HooksPath is the core.hooksPath the sandbox profile requires of push and commit; "" requires it
	// to be unset.
	HooksPath string
}

// LoadProfile reads the profile file at path. An absent file is the workstation profile; a file that
// cannot be read, is not a regular file owned by owner that nobody else can write, or holds anything but
// the grammar below is an error, so that the shim refuses to start rather than run the wrong rules.
//
// The first line that is not blank and does not start with # is `workstation` or `sandbox`. After a
// `sandbox` line, a single `hooks_path=<absolute directory>` line (empty for unset, the default) may follow.
func LoadProfile(path string, owner int) (Profile, error) {
	file, err := os.Open(filepath.Clean(path))
	if errors.Is(err, fs.ErrNotExist) {
		if _, linkErr := os.Lstat(filepath.Clean(path)); linkErr == nil {
			return Profile{}, fmt.Errorf("the profile file %s is a link to nothing", path)
		}
		return Profile{}, nil
	}
	if err != nil {
		return Profile{}, fmt.Errorf("the profile file %s cannot be read: %w", path, err)
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil {
		return Profile{}, fmt.Errorf("the profile file %s cannot be read: %w", path, err)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	switch {
	case !info.Mode().IsRegular():
		return Profile{}, fmt.Errorf("the profile file %s is not a regular file", path)
	case !ok || int(stat.Uid) != owner:
		return Profile{}, fmt.Errorf("the profile file %s is not owned by uid %d", path, owner)
	case info.Mode().Perm()&0o022 != 0:
		return Profile{}, fmt.Errorf("the profile file %s is writable by its group or by others", path)
	}
	data, err := io.ReadAll(io.LimitReader(file, maxProfileBytes+1))
	if err != nil {
		return Profile{}, fmt.Errorf("the profile file %s cannot be read: %w", path, err)
	}
	if len(data) > maxProfileBytes {
		return Profile{}, fmt.Errorf("the profile file %s is larger than %d bytes", path, maxProfileBytes)
	}
	profile, err := parseProfile(string(data))
	if err != nil {
		return Profile{}, fmt.Errorf("the profile file %s: %w", path, err)
	}
	return profile, nil
}

func parseProfile(text string) (Profile, error) {
	var (
		profile   Profile
		named     bool
		hooksPath bool
	)
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if !named {
			switch line {
			case "workstation":
			case "sandbox":
				profile.Sandbox = true
			default:
				return Profile{}, fmt.Errorf("unknown profile %q, want workstation or sandbox", line)
			}
			named = true
			continue
		}
		value, isHooksPath := strings.CutPrefix(line, "hooks_path=")
		switch {
		case !isHooksPath:
			return Profile{}, fmt.Errorf("unknown line %q, want hooks_path=<directory>", line)
		case !profile.Sandbox:
			return Profile{}, errors.New("hooks_path belongs to the sandbox profile")
		case hooksPath:
			return Profile{}, errors.New("hooks_path is given twice")
		case value != "" && (!filepath.IsAbs(value) || strings.ContainsAny(value, "\x00\r") || filepath.Clean(value) != value):
			return Profile{}, fmt.Errorf("hooks_path %q is not a clean absolute directory", value)
		}
		profile.HooksPath, hooksPath = value, true
	}
	if !named {
		return Profile{}, errors.New("it names no profile, want workstation or sandbox")
	}
	return profile, nil
}
