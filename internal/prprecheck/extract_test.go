package prprecheck

import (
	"reflect"
	"testing"
)

func names(ds []decl) []string {
	var out []string
	for _, d := range ds {
		out = append(out, d.Kind+":"+d.Name)
	}
	return out
}

func TestExtract(t *testing.T) {
	cases := []struct {
		file, text, block string
		want              []string
	}{
		// Go
		{"a.go", "func Compute(a int) int {", "", []string{"func:Compute"}},
		{"a.go", "func compute[T any](a T) T {", "", []string{"func:compute"}},
		{"a.go", "func (s *Server) Handle(w int) {", "", nil},
		{"a.go", "type Server struct {", "", []string{"type:Server"}},
		{"a.go", "type Alias = Server", "", []string{"type:Alias"}},
		{"a.go", "const MaxItems = 10", "", []string{"const:MaxItems"}},
		{"a.go", "var errBoom, errBang = x, y", "", []string{"var:errBoom", "var:errBang"}},
		{"a.go", "\tMaxRetries = 3", "const", []string{"const:MaxRetries"}},
		{"a.go", "\tModeFast Mode = iota", "const", []string{"const:ModeFast"}},
		{"a.go", "\tModeSlow", "const", []string{"const:ModeSlow"}},
		{"a.go", "\tdefaultName = \"x\"", "var", []string{"var:defaultName"}},
		{"a.go", "\tConfig struct {", "type", []string{"type:Config"}},
		{"a.go", "\tfoo.Compute(1)", "", nil},
		{"a.go", "\tfieldName string", "", nil},
		{"a.go", "\t// MaxItems is the cap", "const", nil},
		{"a.go", "func main() {", "", nil},
		{"a.go", "func run() int {", "", nil},
		{"a.go", "func TestThing(t *testing.T) {", "", []string{"func:TestThing"}},
		{"a_test.go", "func TestThing(t *testing.T) {", "", nil},
		{"a_test.go", "func helperThing(t *testing.T) {", "", []string{"func:helperThing"}},
		{"a.go", `	fs.StringVar(&base, "base-ref", "", "")`, "", []string{"flag:base-ref"}},
		{"a.go", `	fs.Func("require", "", func(v string) error {`, "", []string{"flag:require"}},
		{"a.go", `	x := flag.Bool("verbose", false, "")`, "", []string{"flag:verbose"}},
		{"a.go", `	x := b.String("verbose")`, "", nil},
		{"a.go", `	v := os.Getenv("NETBOX_URL")`, "", []string{"env:NETBOX_URL"}},
		{"a.go", `	v := os.Getenv("lower")`, "", nil},
		{"a.go", `	v := os.Getenv("HOME")`, "", nil},
		{"a.go", `	v := os.Getenv("HOME_DIR")`, "", []string{"env:HOME_DIR"}},
		// Python
		{"a.py", "def redact(text):", "", nil},
		{"a.py", "def redactor_for_text(text):", "", []string{"def:redactor_for_text"}},
		{"a.py", "class Redact:", "", nil},
		{"a.py", "def with_(x):", "", nil},
		{"a.py", "def _private(x):", "", nil},
		{"a.py", `p.add_argument("--config")`, "", nil},
		{"a.py", "def compute_total(x):", "", []string{"def:compute_total"}},
		{"a.py", "async def fetch_all(x):", "", []string{"def:fetch_all"}},
		{"a.py", "    def method_name(self):", "", nil},
		{"a.py", "class WorkerPool(Base):", "", []string{"class:WorkerPool"}},
		{"a.py", "MAX_RETRIES = 3", "", []string{"const:MAX_RETRIES"}},
		{"a.py", "MAX_RETRIES: int = 3", "", []string{"const:MAX_RETRIES"}},
		{"a.py", "MAX_RETRIES == 3", "", nil},
		{"a.py", "    MAX_RETRIES = 3", "", nil},
		{"a.py", "lower_case = 3", "", nil},
		{"a.py", "def __init__(self):", "", nil},
		{"a.py", `url = os.environ["API_URL"]`, "", []string{"env:API_URL"}},
		{"a.py", `url = os.getenv('API_URL', "x")`, "", []string{"env:API_URL"}},
		{"a.py", `url = os.environ.get("API_URL")`, "", []string{"env:API_URL"}},
		{"a.py", `p.add_argument("-v", "--dry-run", action="store_true")`, "", []string{"flag:dry-run"}},
		{"a.py", `p.add_argument("--dry")`, "", nil},
		// shell
		{"a.sh", "do_the_thing() {", "", []string{"function:do_the_thing"}},
		{"a.sh", "function do_the_thing {", "", []string{"function:do_the_thing"}},
		{"a.sh", "  inner_fn() {", "", nil},
		{"a.sh", "export API_TOKEN_FILE=/x", "", []string{"variable:API_TOKEN_FILE"}},
		{"a.sh", "WORK_DIR=\"$1\"", "", []string{"variable:WORK_DIR"}},
		{"a.sh", "local_dir=/x", "", nil},
		{"a.sh", "  WORK_DIR=/x", "", nil},
		{"a.sh", "if [ \"$A\" = x ]; then", "", nil},
		{"a.sh.epp", "render_it() {", "", []string{"function:render_it"}},
		// Puppet
		{"init.pp", "class mod_foo::config (", "", []string{"puppet:mod_foo::config"}},
		{"init.pp", "define mod_foo::vhost (", "", []string{"puppet:mod_foo::vhost"}},
		{"init.pp", "type Mod_foo::Port = Integer", "", []string{"puppet:Mod_foo::Port"}},
		{"init.pp", "function mod_foo::helper(String $x) >> String {", "", []string{"puppet:mod_foo::helper"}},
		{"init.pp", "  $x = class_name", "", nil},
		// YAML
		{"common.yaml", "mod_foo::port: 80", "", []string{"key:mod_foo::port"}},
		{"common.yaml", "mod_foo::port:", "", []string{"key:mod_foo::port"}},
		{"common.yaml", "  mod_foo::sub::enabled: true", "", []string{"key:mod_foo::sub::enabled"}},
		{"common.yaml", `"mod_foo::port": 80`, "", []string{"key:mod_foo::port"}},
		{"common.yaml", "    LOG_LEVEL: debug", "", []string{"key:LOG_LEVEL"}},
		{"common.yaml", "  - name: LOG_LEVEL", "", []string{"env:LOG_LEVEL"}},
		{"common.yaml", "name: node", "", nil},
		{"common.yaml", "image: nginx", "", nil},
		{"common.yaml", "enabled: true", "", nil},
		{"common.yaml", "key: 'mod_foo::port'", "", nil},
		{"common.yaml", "  - mod_foo::port", "", nil},
		{"common.yaml", "# mod_foo::port: 80", "", nil},
		{"README.md", "mod_foo::port: 80", "", nil},
	}
	for _, c := range cases {
		got := names(extract(c.file, c.text, c.block))
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("extract(%q, %q, %q) = %v, want %v", c.file, c.text, c.block, got, c.want)
		}
	}
}

func TestGoBlocks(t *testing.T) {
	src := "package x\n\nconst (\n\tA = 1\n\tB\n)\n\nvar v = 1\n\ntype (\n\tT struct{}\n)\n\nfunc f() {\n\tx := 1\n}\n\nvar (\n\tC = 1 // x\n)\n"
	got := goBlocks(src)
	want := map[int]string{4: "const", 5: "const", 11: "type", 19: "var"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("goBlocks = %v, want %v", got, want)
	}
}

func TestSkippedPath(t *testing.T) {
	for p, want := range map[string]bool{
		"vendor/x/a.go": true, "a/node_modules/b.js": true, "internal/x/testdata/a.go": true,
		"go.sum": true, "tools/x/go.sum": true, "CHANGELOG.md": true, "cmd/a/main.go": false,
	} {
		if got := skippedPath(p); got != want {
			t.Errorf("skippedPath(%q) = %v", p, got)
		}
	}
}

func TestLookupHasDefault(t *testing.T) {
	for line, want := range map[string]bool{
		"$p = lookup('a::b')":                            false,
		"$p = lookup('a::b', Hash)":                      false,
		"$p = lookup('a::b', Hash, first)":               false,
		"$p = lookup('a::b', Hash, first, {})":           true,
		"$p = lookup('a::b', Hash[String, X], first)":    false,
		"$p = lookup('a::b', Hash[String, X], first, 1)": true,
		"$p = lookup('a::b', {'default_value' => 1})":    true,
		"$p = lookup('a::b', String, first, 'x,y,z')":    true,
		"$p = lookup('a::b', String, first, ',')":        true,
		"$p = lookup('a::b', Hash, first,":               false,
		"$p = lookup('other', Hash, first, {})":          false,
		"$p = $a::b":                                     false,
	} {
		if got := lookupHasDefault(line, "a::b"); got != want {
			t.Errorf("lookupHasDefault(%q) = %v", line, got)
		}
	}
}
