package prprecheck

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

type files map[string]string

// deleted, as the content of a file in the second state, deletes it.
const deleted = "\x00delete"

// removedFindings commits before, then applies after on top of it (a file in after is written, or
// deleted when its content is deleted; the others stay), and returns the removed-name findings as
// `path:line name`.
func removedFindings(t *testing.T, before, after files) []string {
	t.Helper()
	r := newTestRepo(t)
	for p, c := range before {
		r.write(p, c)
	}
	base := r.commit("base")
	for p, c := range after {
		if c == deleted {
			r.remove(p)
		} else {
			r.write(p, c)
		}
	}
	head := r.commit("head")
	res := r.precheck(base, head, "")
	if (res.code == exitClean) != (len(res.lines()) == 0) || res.code == exitError {
		t.Fatalf("code %d, stdout %q, stderr %q", res.code, res.stdout, res.stderr)
	}
	var out []string
	for _, l := range res.lines() {
		f := strings.Split(l, "\t")
		if f[0] != checkRemovedReferenced {
			t.Fatalf("unexpected finding %q", l)
		}
		out = append(out, fmt.Sprintf("%s:%s %s", f[1], f[2], f[3]))
	}
	return out
}

func TestRemovedNames(t *testing.T) {
	cases := []struct {
		name          string
		before, after files
		want          []string
	}{
		{
			name:   "Go function still called in the package",
			before: files{"p/a.go": "package p\n\nfunc Gone() {}\n", "p/b.go": "package p\n\nfunc use() {\n\tGone()\n}\n"},
			after:  files{"p/a.go": "package p\n"},
			want:   []string{"p/b.go:4 Gone"},
		},
		{
			name: "exported Go function used through its package selector only",
			before: files{
				"p/a.go":     "package p\n\nfunc Gone() {}\n",
				"cmd/x/m.go": "package main\n\nfunc main() {\n\tp.Gone()\n\tother.Gone()\n\tGone()\n}\n",
			},
			after: files{"p/a.go": "package p\n", "cmd/x/m.go": "package main\n\nfunc main() {\n\tp.Gone()\n\tother.Gone()\n\tGone()\n}\n"},
			want:  []string{"cmd/x/m.go:4 Gone"},
		},
		{
			name: "unexported Go name used in another directory is another name",
			before: files{
				"p/a.go": "package p\n\nfunc gone() {}\n",
				"q/b.go": "package q\n\nfunc gone() {}\n\nfunc use() {\n\tgone()\n}\n",
			},
			after: files{"p/a.go": "package p\n", "q/b.go": "package q\n\nfunc use() {\n\tgone()\n}\n"},
			want:  nil,
		},
		{
			name: "unexported Go name is not reachable through a selector",
			before: files{
				"p/a.go":     "package p\n\nfunc gone() {}\n",
				"cmd/x/m.go": "package main\n\nfunc main() {\n\tp.gone()\n}\n",
			},
			after: files{"p/a.go": "package p\n"},
			want:  nil,
		},
		{
			name:   "declaration moved to another file",
			before: files{"p/a.go": "package p\n\nfunc Gone() {}\n", "p/b.go": "package p\n\nfunc use() {\n\tGone()\n}\n"},
			after:  files{"p/a.go": "package p\n", "p/c.go": "package p\n\nfunc Gone() {}\n", "p/b.go": "package p\n\nfunc use() {\n\tGone()\n}\n"},
			want:   nil,
		},
		{
			name: "name still declared in another package",
			before: files{
				"p/a.go": "package p\n\nfunc Gone() {}\n",
				"q/a.go": "package q\n\nfunc Gone() {}\n",
				"q/b.go": "package q\n\nfunc use() {\n\tGone()\n}\n",
			},
			after: files{"p/a.go": "package p\n", "q/a.go": "package q\n\nfunc Gone() {}\n", "q/b.go": "package q\n\nfunc use() {\n\tGone()\n}\n"},
			want:  nil,
		},
		{
			name:   "Go method is not judged",
			before: files{"p/a.go": "package p\n\ntype S struct{}\n\nfunc (s S) Gone() {}\n", "p/b.go": "package p\n\nfunc use(s S) {\n\ts.Gone()\n}\n"},
			after:  files{"p/a.go": "package p\n\ntype S struct{}\n"},
			want:   nil,
		},
		{
			name:   "Go comment mention is not a reference",
			before: files{"p/a.go": "package p\n\nfunc Gone() {}\n", "p/b.go": "package p\n\n// Gone used to be here.\nfunc use() {}\n"},
			after:  files{"p/a.go": "package p\n"},
			want:   nil,
		},
		{
			name: "const and var block members",
			before: files{
				"p/a.go": "package p\n\nconst (\n\tModeFast = iota\n\tModeSlow\n)\n\nvar (\n\tdefaultThing = 1\n)\n",
				"p/b.go": "package p\n\nfunc use() int {\n\treturn ModeSlow + defaultThing\n}\n",
			},
			after: files{"p/a.go": "package p\n\nconst (\n\tModeFast = iota\n)\n", "p/b.go": "package p\n\nfunc use() int {\n\treturn ModeSlow + defaultThing\n}\n"},
			want:  []string{"p/b.go:4 ModeSlow", "p/b.go:4 defaultThing"},
		},
		{
			name: "type block member",
			before: files{
				"p/a.go": "package p\n\ntype (\n\tKeeper struct{}\n\tGoneType struct{}\n)\n",
				"p/b.go": "package p\n\nvar _ GoneType\n",
			},
			after: files{"p/a.go": "package p\n\ntype (\n\tKeeper struct{}\n)\n", "p/b.go": "package p\n\nvar _ GoneType\n"},
			want:  []string{"p/b.go:3 GoneType"},
		},
		{
			name: "Hiera key still looked up",
			before: files{
				"data/common.yaml":         "mod_foo::port: 80\nmod_foo::keep: 1\n",
				"modules/mod_foo/init.pp":  "class mod_foo {\n  $p = lookup('mod_foo::port')\n}\n",
				"modules/mod_foo/other.pp": "class mod_foo::other {\n  $p = lookup('mod_foo::port_extra')\n}\n",
			},
			after: files{
				"data/common.yaml":         "mod_foo::keep: 1\n",
				"modules/mod_foo/init.pp":  "class mod_foo {\n  $p = lookup('mod_foo::port')\n}\n",
				"modules/mod_foo/other.pp": "class mod_foo::other {\n  $p = lookup('mod_foo::port_extra')\n}\n",
			},
			want: []string{"modules/mod_foo/init.pp:2 mod_foo::port"},
		},
		{
			name: "Hiera key that is the automatic binding of a class parameter",
			before: files{
				"data/common.yaml":        "mod_foo::port: 80\n",
				"modules/mod_foo/init.pp": "class mod_foo (\n  Integer $port = 1,\n) {\n  $p = lookup('mod_foo::port')\n}\n",
			},
			after: files{"data/common.yaml": deleted},
			want:  nil,
		},
		{
			name: "Hiera key looked up with a default",
			before: files{
				"data/node.yaml": "mod_foo::port: 80\n",
				"m/init.pp":      "class mod_foo (\n  Hash[String, Integer] $x = lookup('mod_foo::port', Hash[String, Integer], first, {}),\n)\n{}\n",
				"README.md":      "mod_foo::port documents the knob\n",
			},
			after: files{"data/node.yaml": deleted},
			want:  nil,
		},
		{
			name: "Hiera key looked up with a default_value option",
			before: files{
				"data/node.yaml": "mod_foo::port: 80\n",
				"m/init.pp":      "class mod_foo {\n  $p = lookup('mod_foo::port', {'default_value' => 1})\n}\n",
			},
			after: files{"data/node.yaml": deleted},
			want:  nil,
		},
		{
			name: "Hiera key looked up with a type but no default",
			before: files{
				"data/node.yaml": "mod_foo::port: 80\n",
				"m/init.pp":      "class mod_foo {\n  $p = lookup('mod_foo::port', Integer, first)\n}\n",
			},
			after: files{"data/node.yaml": deleted},
			want:  []string{"m/init.pp:2 mod_foo::port"},
		},
		{
			name: "Hiera key removed from one layer only",
			before: files{
				"data/common.yaml": "mod_foo::port: 80\n",
				"data/node.yaml":   "mod_foo::port: 81\n",
				"m/init.pp":        "class mod_foo { $p = lookup('mod_foo::port') }\n",
			},
			after: files{"data/node.yaml": deleted},
			want:  nil,
		},
		{
			name:   "Puppet class removed but still declared",
			before: files{"m/a.pp": "class mod_foo::old (\n) {\n}\n", "m/b.pp": "class mod_bar {\n  include mod_foo::old\n}\n"},
			after:  files{"m/a.pp": deleted},
			want:   []string{"m/b.pp:2 mod_foo::old"},
		},
		{
			name: "environment variable still exported by a script",
			before: files{
				"cmd/t/main.go": "package main\n\nimport \"os\"\n\nfunc main() {\n\t_ = os.Getenv(\"TOOL_TOKEN\")\n}\n",
				"deploy/env.sh": "export TOOL_TOKEN_FILE=/x\nexport TOOL_TOKEN=abc\n",
			},
			after: files{"cmd/t/main.go": "package main\n\nfunc main() {\n}\n", "deploy/env.sh": "export TOOL_TOKEN_FILE=/x\nexport TOOL_TOKEN=abc\n"},
			want:  nil,
		},
		{
			name: "environment variable referenced in a manifest",
			before: files{
				"cmd/t/main.go": "package main\n\nimport \"os\"\n\nfunc main() {\n\t_ = os.Getenv(\"TOOL_TOKEN\")\n}\n",
				"k8s/dep.yaml":  "env:\n  - value: x\n    key: TOOL_TOKEN\n",
			},
			after: files{"cmd/t/main.go": "package main\n\nfunc main() {\n}\n", "k8s/dep.yaml": "env:\n  - value: x\n    key: TOOL_TOKEN\n"},
			want:  []string{"k8s/dep.yaml:3 TOOL_TOKEN"},
		},
		{
			name: "flag removed, still passed by a script of its tool",
			before: files{
				"cmd/t/main.go":     "package main\n\nfunc main() {\n\tfs.StringVar(&x, \"dry-run\", \"\", \"\")\n}\n",
				"cmd/t/run_test.go": "package main\n\nvar args = []string{\"--dry-run\", \"-dry-run\", \"--dry-run-all\"}\n",
				"README.md":         "other tool: --dry-run\n",
			},
			after: files{
				"cmd/t/main.go":     "package main\n\nfunc main() {\n}\n",
				"cmd/t/run_test.go": "package main\n\nvar args = []string{\"--dry-run\", \"-dry-run\", \"--dry-run-all\"}\n",
				"README.md":         "other tool: --dry-run\n",
			},
			want: []string{"cmd/t/run_test.go:3 dry-run"},
		},
		{
			name:   "shell function removed, called from another script only",
			before: files{"s/lib.sh": "do_thing() {\n  :\n}\n", "s/main.sh": "#!/bin/sh\n. ./lib.sh\ndo_thing\n", "s/note.py": "# do_thing\n", "s/doc.md": "do_thing\n"},
			after:  files{"s/lib.sh": deleted},
			want:   []string{"s/main.sh:3 do_thing"},
		},
		{
			name:   "Python function removed, imported elsewhere",
			before: files{"lib/m.py": "def compute_total(x):\n    return x\n", "lib/use.py": "from m import compute_total\n\n\ndef go():\n    return compute_total(1)\n"},
			after:  files{"lib/m.py": "\n", "lib/use.py": "from m import compute_total\n\n\ndef go():\n    return compute_total(1)\n"},
			want:   []string{"lib/use.py:1 compute_total", "lib/use.py:5 compute_total"},
		},
		{
			name: "Python private name stays inside its directory",
			before: files{
				"lib/m.py":   "def _helper_fn(x):\n    return x\n",
				"lib/use.py": "import m\nx = _helper_fn(1)\n",
				"app/use.py": "import m\nx = _helper_fn(1)\n",
			},
			after: files{"lib/m.py": "\n"},
			want:  []string{"lib/use.py:2 _helper_fn"},
		},
		{
			name:   "short and stop-listed names are never judged",
			before: files{"p/a.go": "package p\n\nfunc run() {}\n\nfunc Name() {}\n\nfunc Data() {}\n", "p/b.go": "package p\n\nfunc use() {\n\trun()\n\tName()\n\tData()\n}\n"},
			after:  files{"p/a.go": "package p\n"},
			want:   nil,
		},
		{
			name:   "whole-word match only",
			before: files{"p/a.go": "package p\n\nfunc Gone() {}\n", "p/b.go": "package p\n\nfunc GoneAway() {}\n\nfunc NotGone() {}\n"},
			after:  files{"p/a.go": "package p\n"},
			want:   nil,
		},
		{
			name:   "deleted file",
			before: files{"p/a.go": "package p\n\nfunc Gone() {}\n\ntype GoneT struct{}\n", "p/b.go": "package p\n\nvar _ GoneT\n"},
			after:  files{"p/a.go": deleted},
			want:   []string{"p/b.go:3 GoneT"},
		},
		{
			name: "fixtures and vendored code are not judged",
			before: files{
				"p/testdata/a.go": "package p\n\nfunc Gone() {}\n",
				"p/b.go":          "package p\n\nfunc use() {\n\tGone()\n}\n",
			},
			after: files{"p/testdata/a.go": deleted},
			want:  nil,
		},
		{
			name: "reference in Markdown added by the diff is not reported, an older one is",
			before: files{
				"cmd/t/main.go": "package main\n\nimport \"os\"\n\nfunc main() {\n\t_ = os.Getenv(\"TOOL_TOKEN\")\n}\n",
				"NOTES.md":      "set TOOL_TOKEN\n",
			},
			after: files{
				"cmd/t/main.go": "package main\n\nfunc main() {\n}\n",
				"NOTES.md":      "set TOOL_TOKEN\nTOOL_TOKEN was removed here\n",
			},
			want: []string{"NOTES.md:1 TOOL_TOKEN"},
		},
		{
			name:   "Go name mentioned in Markdown only is not judged",
			before: files{"p/a.go": "package p\n\nfunc Gone() {}\n", "NOTES.md": "see Gone\n"},
			after:  files{"p/a.go": "package p\n"},
			want:   nil,
		},
		{
			name: "at most five references per name",
			before: files{
				"p/a.go": "package p\n\nfunc Gone() {}\n",
				"p/b.go": "package p\n\nfunc u() {\n\tGone()\n\tGone()\n\tGone()\n\tGone()\n\tGone()\n\tGone()\n}\n",
			},
			after: files{"p/a.go": "package p\n", "p/b.go": "package p\n\nfunc u() {\n\tGone()\n\tGone()\n\tGone()\n\tGone()\n\tGone()\n\tGone()\n}\n"},
			want:  []string{"p/b.go:4 Gone", "p/b.go:5 Gone", "p/b.go:6 Gone", "p/b.go:7 Gone", "p/b.go:8 Gone"},
		},
		{
			name:   "binary files are not searched",
			before: files{"p/a.go": "package p\n\nfunc Gone() {}\n", "p/blob.dat": "Gone\x00Gone\n"},
			after:  files{"p/a.go": "package p\n"},
			want:   nil,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := removedFindings(t, c.before, c.after)
			if len(got) == 0 && len(c.want) == 0 {
				return
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("got  %q\nwant %q", got, c.want)
			}
		})
	}
}

func TestRemovedNamesFalsePositiveClasses(t *testing.T) {
	cases := []struct {
		name          string
		before, after files
		want          []string
	}{
		{
			name: "Go: selectors, fields, methods and composite keys are not uses; a call is",
			before: files{
				"p/a.go": "package p\n\nfunc Load() {}\n",
				"p/b.go": "package p\n\ntype S struct {\n\tLoad int\n}\n\nfunc (s *S) Load2() {}\n\nfunc (s *S) Load() {}\n\n" +
					"func use(s *S) {\n\t_ = s.Load\n\t_ = S{Load: 1}\n\tLoad()\n}\n",
			},
			after: files{"p/a.go": "package p\n"},
			want:  []string{"p/b.go:14 Load"},
		},
		{
			name: "Go: a file that declares the name as a local is left out",
			before: files{
				"p/a.go": "package p\n\nfunc Load() {}\n",
				"p/b.go": "package p\n\nfunc use() {\n\tLoad := 1\n\t_ = Load\n}\n",
			},
			after: files{"p/a.go": "package p\n"},
			want:  nil,
		},
		{
			name: "Go: a parameter of that name is a local",
			before: files{
				"p/a.go": "package p\n\nfunc Load() {}\n",
				"p/b.go": "package p\n\nfunc use(Load int) int {\n\treturn Load\n}\n",
			},
			after: files{"p/a.go": "package p\n"},
			want:  nil,
		},
		{
			name: "Go: a string or a comment holding the name is not a use",
			before: files{
				"p/a.go": "package p\n\nfunc Load() {}\n",
				"p/b.go": "package p\n\nvar msg = \"Load failed\"\n\n// Load is gone\nfunc use() {}\n",
			},
			after: files{"p/a.go": "package p\n"},
			want:  nil,
		},
		{
			name: "Go: a file that does not parse has no use",
			before: files{
				"p/a.go": "package p\n\nfunc Load() {}\n",
				"p/b.go": "package p\n\nfunc use( {\n\tLoad()\n",
			},
			after: files{"p/a.go": "package p\n"},
			want:  nil,
		},
		{
			name: "Python: a parameter, a docstring and a string are not calls",
			before: files{
				"s/lib.py": "def published_keys(x):\n    return x\n",
				"s/use.py": "import lib\n\n\ndef f(published_keys):\n    \"\"\"Uses published_keys and reachable.\n\n    published_keys again\n    \"\"\"\n    note = 'published_keys()'\n    return published_keys  # published_keys()\n",
			},
			after: files{"s/lib.py": "\n"},
			want:  nil,
		},
		{
			name: "Python: a call in a file that imports the module is a use",
			before: files{
				"s/lib.py": "def published_keys(x):\n    return x\n",
				"s/use.py": "from lib import published_keys\n\nx = published_keys(1)\n",
			},
			after: files{"s/lib.py": "\n"},
			want:  []string{"s/use.py:1 published_keys", "s/use.py:3 published_keys"},
		},
		{
			name: "Python: a call through the module name or its alias is a use",
			before: files{
				"s/tool.py": "def published_keys(x):\n    return x\n",
				"s/use1.py": "import tool\n\nx = tool.published_keys(1)\ny = other.published_keys(1)\n",
				"s/use2.py": "import tool as t\n\nx = t.published_keys(2)\ny = tool.published_keys(2)\n",
				"s/use3.py": "from pkg import tool as tt\n\nx = tt.published_keys(3)\n",
				"s/use4.py": "import something\n\nx = tool.published_keys(4)\n",
			},
			after: files{"s/tool.py": "\n"},
			want:  []string{"s/use1.py:3 published_keys", "s/use2.py:3 published_keys", "s/use3.py:3 published_keys"},
		},
		{
			name: "Python: a call in a file that does not import the module is another function",
			before: files{
				"s/lib.py": "def published_keys(x):\n    return x\n",
				"s/use.py": "from other import thing\n\nx = published_keys(1)\n",
			},
			after: files{"s/lib.py": "\n"},
			want:  nil,
		},
		{
			name: "shell: the name as an argument is not a call, in command position it is",
			before: files{
				"s/lib.sh":  "reachable_hosts() {\n  :\n}\n",
				"s/main.sh": "#!/bin/sh\nsource lib.sh\necho reachable_hosts\n# reachable_hosts\nif reachable_hosts; then\n  :\nfi\n",
			},
			after: files{"s/lib.sh": deleted},
			want:  []string{"s/main.sh:5 reachable_hosts"},
		},
		{
			name: "shell: a script that never sources the declaring file does not call its function",
			before: files{
				"s/lib.sh":  "reachable_hosts() {\n  :\n}\n",
				"s/main.sh": "#!/bin/sh\nreachable_hosts\n",
			},
			after: files{"s/lib.sh": deleted},
			want:  nil,
		},
		{
			name: "Puppet: a longer name with the removed one as a prefix or a suffix, and a path, are other things",
			before: files{
				"m/a.pp":    "class mod_patchmon::agent {\n}\n",
				"m/b.pp":    "class mod_x {\n  include mod_patchmon::agent::token_secret\n  include other::mod_patchmon::agent\n}\n",
				"README.md": "see modules/mod_patchmon/manifests/agent.pp and mod_patchmon::agent_extra\n",
			},
			after: files{"m/a.pp": deleted},
			want:  nil,
		},
		{
			name: "Puppet: the exact name is a reference",
			before: files{
				"m/a.pp": "class mod_patchmon::agent {\n}\n",
				"m/b.pp": "class mod_x {\n  include mod_patchmon::agent\n}\n",
			},
			after: files{"m/a.pp": deleted},
			want:  []string{"m/b.pp:2 mod_patchmon::agent"},
		},
		{
			name: "Puppet: a single-word class is not found in a module path",
			before: files{
				"m/a.pp":    "class mod_patchmon {\n}\n",
				"README.md": "see modules/mod_patchmon/ and the class mod_patchmon.\n",
			},
			after: files{"m/a.pp": deleted},
			want:  []string{"README.md:1 mod_patchmon"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := removedFindings(t, c.before, c.after)
			if len(got) == 0 && len(c.want) == 0 {
				return
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("got  %q\nwant %q", got, c.want)
			}
		})
	}
}

func TestFilesOverTheReadCapAreNotRead(t *testing.T) {
	pad := func(comment string, n int) string {
		return strings.Repeat(comment+strings.Repeat("x", 60)+"\n", n)
	}
	small := 100
	big := maxReadBytes/60 + 100
	run := func(n int) []string {
		return removedFindings(t, files{
			"p/a.go":   "package p\n\nfunc Load() {}\n",
			"p/b.go":   "package p\n\nfunc use() {\n\tLoad()\n}\n" + pad("// ", n),
			"s/lib.py": "def published_keys(x):\n    return x\n",
			"s/use.py": "import lib\n\nx = published_keys(1)\n" + pad("# ", n),
		}, files{"p/a.go": "package p\n", "s/lib.py": "\n"})
	}
	if got := run(small); !reflect.DeepEqual(got, []string{"p/b.go:4 Load", "s/use.py:3 published_keys"}) {
		t.Fatalf("small files: %q", got)
	}
	if got := run(big); len(got) != 0 {
		t.Fatalf("files over the cap were read: %q", got)
	}
}

func TestNameWithTooManyHitsIsSkipped(t *testing.T) {
	r := newTestRepo(t)
	r.write("p/a.go", "package p\n\nfunc Load() {}\n")
	r.write("p/b.go", "package p\n\nfunc use() {\n\tLoad()\n}\n")
	base := r.commit("base")
	r.remove("p/a.go")
	head := r.commit("head")
	patch, err := r.g.patch(t.Context(), base, head)
	if err != nil {
		t.Fatal(err)
	}
	changes := parsePatch(patch)
	got, err := checkRemoved(t.Context(), r.g, base, head, changes)
	if err != nil || len(got) != 1 {
		t.Fatalf("with the default cap: %v, %v", got, err)
	}
	r.g.maxOutput = 20
	got, err = checkRemoved(t.Context(), r.g, base, head, changes)
	if err != nil || len(got) != 0 {
		t.Fatalf("a search over the output cap must skip the name: %v, %v", got, err)
	}
}

func TestGitOutputOverTheCapIsAnError(t *testing.T) {
	r := newTestRepo(t)
	r.write("a.txt", "a\n")
	r.commit("one")
	r.g.maxOutput = 4
	if _, err := r.g.output(t.Context(), "log"); !errors.Is(err, errOutputTooLarge) {
		t.Fatalf("err = %v", err)
	}
}
