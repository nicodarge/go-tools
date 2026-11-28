// Package plugincheck validates the structure of a built Paperclip plugin directory.
package plugincheck

import (
	"bytes"
	"crypto/sha256"
	"debug/elf"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/nicodarge/go-tools/internal/core"
)

const (
	maxFile     = 1 << 20
	maxShimLine = 20

	manifestPrefix = "export default "
	manifestSuffix = ";\n"
)

var (
	tagPattern    = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$`)
	digestPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// Options selects the optional checks. An empty Tag or Binary skips that check.
type Options struct {
	// Tag is a release tag, vX.Y.Z, that must be the version of the plugin.
	Tag string
	// Binary is the path of the binary the worker shim starts.
	Binary string
}

type pluginPackage struct {
	version  string
	manifest string
	worker   string
}

// Check validates the plugin directory dir and returns every problem it finds, none when the
// directory is valid.
func Check(dir string, o Options) []error {
	var errs []error
	if o.Tag != "" && !tagPattern.MatchString(o.Tag) {
		errs = append(errs, fmt.Errorf("--tag %q is not vX.Y.Z", o.Tag))
	}
	raw, err := readFile(dir, "package.json")
	if err != nil {
		return append(errs, err)
	}
	pkg, problems, err := parsePackage(raw)
	if err != nil {
		return append(errs, err)
	}
	errs = append(errs, problems...)
	if o.Tag != "" && tagPattern.MatchString(o.Tag) && o.Tag != "v"+pkg.version {
		errs = append(errs, fmt.Errorf("--tag %s does not match the package.json version %q", o.Tag, pkg.version))
	}
	if pkg.manifest != "" {
		errs = append(errs, checkManifest(dir, pkg.manifest, pkg.version)...)
	}
	if pkg.worker != "" {
		errs = append(errs, checkShim(dir, pkg.worker)...)
	}
	if o.Binary != "" {
		errs = append(errs, checkBinary(o.Binary)...)
	}
	return errs
}

// decodeObject decodes a JSON object into its members; keys are matched case-sensitively, as
// Node's JSON.parse and Paperclip read them.
func decodeObject(raw []byte) (map[string]json.RawMessage, error) {
	var members map[string]json.RawMessage
	if err := json.Unmarshal(raw, &members); err != nil {
		return nil, err
	}
	if members == nil {
		return nil, errors.New("not a JSON object")
	}
	return members, nil
}

func stringMember(members map[string]json.RawMessage, key string) string {
	var s string
	if err := json.Unmarshal(members[key], &s); err != nil {
		return ""
	}
	return s
}

func parsePackage(raw []byte) (pluginPackage, []error, error) {
	members, err := decodeObject(raw)
	if err != nil {
		return pluginPackage{}, nil, fmt.Errorf("package.json: %w", err)
	}
	var pkg pluginPackage
	var errs []error
	pkg.version = stringMember(members, "version")
	if pkg.version == "" {
		errs = append(errs, errors.New("package.json: no version"))
	}
	for _, key := range []string{"dependencies", "scripts"} {
		if _, ok := members[key]; ok {
			errs = append(errs, fmt.Errorf("package.json: has a %s key", key))
		}
	}
	plugin, err := decodeObject(members["paperclipPlugin"])
	if err != nil {
		return pkg, append(errs, errors.New("package.json: no paperclipPlugin object")), nil
	}
	pkg.manifest = stringMember(plugin, "manifest")
	if pkg.manifest == "" {
		errs = append(errs, errors.New("package.json: paperclipPlugin.manifest is missing or empty"))
	}
	pkg.worker = stringMember(plugin, "worker")
	if pkg.worker == "" {
		errs = append(errs, errors.New("package.json: paperclipPlugin.worker is missing or empty"))
	}
	return pkg, errs, nil
}

func checkManifest(dir, path, version string) []error {
	data, err := readFile(dir, path)
	if err != nil {
		return []error{err}
	}
	text := string(data)
	if !strings.HasPrefix(text, manifestPrefix) || !strings.HasSuffix(text, manifestSuffix) ||
		len(text) < len(manifestPrefix)+len(manifestSuffix) {
		return []error{fmt.Errorf("%s: is not `export default {json};` followed by one newline", path)}
	}
	body := text[len(manifestPrefix) : len(text)-len(manifestSuffix)]
	if !strings.HasPrefix(body, "{") || !strings.HasSuffix(body, "}") {
		return []error{fmt.Errorf("%s: the exported value is not a JSON object", path)}
	}
	members, err := decodeObject([]byte(body))
	if err != nil {
		return []error{fmt.Errorf("%s: the exported value is not JSON: %w", path, err)}
	}
	got := stringMember(members, "version")
	if got == "" {
		return []error{fmt.Errorf("%s: the manifest has no string version", path)}
	}
	if got != version {
		return []error{fmt.Errorf("%s: manifest version %q differs from the package.json version %q", path, got, version)}
	}
	return nil
}

func checkShim(dir, path string) []error {
	data, err := readFile(dir, path)
	if err != nil {
		return []error{err}
	}
	var errs []error
	lines := bytes.Count(data, []byte("\n"))
	if len(data) > 0 && data[len(data)-1] != '\n' {
		lines++
	}
	if lines > maxShimLine {
		errs = append(errs, fmt.Errorf("%s: %d lines, at most %d allowed", path, lines, maxShimLine))
	}
	if n := bytes.Count(data, []byte("spawn(")); n != 1 {
		errs = append(errs, fmt.Errorf("%s: %d spawn( calls, exactly 1 required", path, n))
	}
	return errs
}

func checkBinary(path string) []error {
	f, err := openOperatorFile(path)
	if err != nil {
		return []error{fmt.Errorf("binary: %w", err)}
	}
	defer func() { _ = f.Close() }()
	file, err := elf.NewFile(f)
	if err != nil {
		return []error{fmt.Errorf("binary %s: not an ELF file: %w", path, err)}
	}
	defer func() { _ = file.Close() }()
	var errs []error
	for _, p := range file.Progs {
		if p.Type == elf.PT_INTERP {
			errs = append(errs, fmt.Errorf("binary %s: dynamically linked (has a PT_INTERP program header)", path))
			break
		}
	}
	errs = append(errs, checkDigest(f, path)...)
	return errs
}

func checkDigest(binary io.ReadSeeker, path string) []error {
	f, err := openOperatorFile(path + ".sha256")
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return []error{fmt.Errorf("%s.sha256: %w", path, err)}
	}
	defer func() { _ = f.Close() }()
	sums, err := readAll(f, path+".sha256")
	if err != nil {
		return []error{err}
	}
	fields := strings.Fields(string(sums))
	if len(fields) == 0 || !digestPattern.MatchString(fields[0]) {
		return []error{fmt.Errorf("%s.sha256: does not start with a lowercase SHA-256 digest", path)}
	}
	if _, err := binary.Seek(0, io.SeekStart); err != nil {
		return []error{fmt.Errorf("binary %s: %w", path, err)}
	}
	h := sha256.New()
	if _, err := io.Copy(h, binary); err != nil {
		return []error{fmt.Errorf("binary %s: %w", path, err)}
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != fields[0] {
		return []error{fmt.Errorf("binary %s: SHA-256 %s differs from %s.sha256 (%s)", path, got, path, fields[0])}
	}
	return nil
}

// openOperatorFile opens a path the operator named on the command line, which may be anywhere and
// may be a symbolic link.
func openOperatorFile(path string) (*os.File, error) {
	f, err := os.DirFS(filepath.Dir(path)).Open(filepath.Base(path))
	if err != nil {
		return nil, err
	}
	file, ok := f.(*os.File)
	if !ok {
		_ = f.Close()
		return nil, fmt.Errorf("%s: not a file", path)
	}
	return file, nil
}

// readFile reads the file name inside dir, which it may not leave, and refuses one larger than
// maxFile.
func readFile(dir, name string) ([]byte, error) {
	f, err := core.OpenIn(dir, name)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	defer func() { _ = f.Close() }()
	return readAll(f, name)
}

func readAll(r io.Reader, name string) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxFile+1))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	if len(data) > maxFile {
		return nil, fmt.Errorf("%s: larger than %d bytes", name, maxFile)
	}
	return data, nil
}
