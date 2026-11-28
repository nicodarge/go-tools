package prprecheck

import (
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
				"data/common.yaml":        "gr_foo::port: 80\ngr_foo::keep: 1\n",
				"modules/gr_foo/init.pp":  "class gr_foo {\n  $p = lookup('gr_foo::port')\n}\n",
				"modules/gr_foo/other.pp": "class gr_foo::other {\n  $p = lookup('gr_foo::port_extra')\n}\n",
			},
			after: files{
				"data/common.yaml":        "gr_foo::keep: 1\n",
				"modules/gr_foo/init.pp":  "class gr_foo {\n  $p = lookup('gr_foo::port')\n}\n",
				"modules/gr_foo/other.pp": "class gr_foo::other {\n  $p = lookup('gr_foo::port_extra')\n}\n",
			},
			want: []string{"modules/gr_foo/init.pp:2 gr_foo::port"},
		},
		{
			name: "Hiera key that is the automatic binding of a class parameter",
			before: files{
				"data/common.yaml":       "gr_foo::port: 80\n",
				"modules/gr_foo/init.pp": "class gr_foo (\n  Integer $port = 1,\n) {\n  $p = lookup('gr_foo::port')\n}\n",
			},
			after: files{"data/common.yaml": deleted},
			want:  nil,
		},
		{
			name: "Hiera key looked up with a default",
			before: files{
				"data/node.yaml": "gr_foo::port: 80\n",
				"m/init.pp":      "class gr_foo (\n  Hash[String, Integer] $x = lookup('gr_foo::port', Hash[String, Integer], first, {}),\n)\n{}\n",
				"README.md":      "gr_foo::port documents the knob\n",
			},
			after: files{"data/node.yaml": deleted},
			want:  nil,
		},
		{
			name: "Hiera key looked up with a default_value option",
			before: files{
				"data/node.yaml": "gr_foo::port: 80\n",
				"m/init.pp":      "class gr_foo {\n  $p = lookup('gr_foo::port', {'default_value' => 1})\n}\n",
			},
			after: files{"data/node.yaml": deleted},
			want:  nil,
		},
		{
			name: "Hiera key looked up with a type but no default",
			before: files{
				"data/node.yaml": "gr_foo::port: 80\n",
				"m/init.pp":      "class gr_foo {\n  $p = lookup('gr_foo::port', Integer, first)\n}\n",
			},
			after: files{"data/node.yaml": deleted},
			want:  []string{"m/init.pp:2 gr_foo::port"},
		},
		{
			name: "Hiera key removed from one layer only",
			before: files{
				"data/common.yaml": "gr_foo::port: 80\n",
				"data/node.yaml":   "gr_foo::port: 81\n",
				"m/init.pp":        "class gr_foo { $p = lookup('gr_foo::port') }\n",
			},
			after: files{"data/node.yaml": deleted},
			want:  nil,
		},
		{
			name:   "Puppet class removed but still declared",
			before: files{"m/a.pp": "class gr_foo::old (\n) {\n}\n", "m/b.pp": "class gr_bar {\n  include gr_foo::old\n}\n"},
			after:  files{"m/a.pp": deleted},
			want:   []string{"m/b.pp:2 gr_foo::old"},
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
			before: files{"s/lib.sh": "do_thing() {\n  :\n}\n", "s/main.sh": "#!/bin/sh\ndo_thing\n", "s/note.py": "# do_thing\n", "s/doc.md": "do_thing\n"},
			after:  files{"s/lib.sh": deleted},
			want:   []string{"s/main.sh:2 do_thing"},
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
				"lib/use.py": "x = _helper_fn(1)\n",
				"app/use.py": "x = _helper_fn(1)\n",
			},
			after: files{"lib/m.py": "\n", "lib/use.py": "x = _helper_fn(1)\n", "app/use.py": "x = _helper_fn(1)\n"},
			want:  []string{"lib/use.py:1 _helper_fn"},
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
