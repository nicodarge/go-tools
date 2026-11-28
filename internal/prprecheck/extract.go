package prprecheck

import (
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// File languages. A declaration carries the language its name is searched for in: files of that
// language only, everywhere for langAny, and under the declaring file's directory for langFlag.
const (
	langGo   = "go"
	langPy   = "py"
	langSh   = "sh"
	langPP   = "pp"
	langYAML = "yaml"
	langAny  = ""
	langFlag = "flag"
	minName  = 4
	blockAny = "member"
)

type decl struct {
	Name string
	Kind string
	Lang string
}

var stopNames = []string{
	"main", "init", "test", "name", "help", "data", "args", "path", "file", "type", "self", "none",
	"true", "false", "list", "dict", "node", "item", "value", "values", "result", "error", "string",
}

var (
	goFuncRe   = regexp.MustCompile(`^func\s+([A-Za-z_]\w*)\s*[\[(]`)
	goTypeRe   = regexp.MustCompile(`^type\s+([A-Za-z_]\w*)\b`)
	goValRe    = regexp.MustCompile(`^(const|var)\s+([A-Za-z_]\w*(?:\s*,\s*[A-Za-z_]\w*)*)`)
	goMemberRe = regexp.MustCompile(`^\t([A-Za-z_]\w*(?:\s*,\s*[A-Za-z_]\w*)*)(?:\s.*)?$`)
	goTypeMem  = regexp.MustCompile(`^\t([A-Za-z_]\w*)\s+\S`)
	goFlagRe   = regexp.MustCompile(`\b(?:flag|fs|flags|fset)\.(?:String|Bool|Int|Int64|Uint|Uint64|Float64|Duration|` +
		`Func|BoolFunc|StringVar|BoolVar|IntVar|Int64Var|UintVar|Uint64Var|Float64Var|DurationVar|TextVar|Var)\(.*?"([A-Za-z][\w-]*)"`)
	goEnvRe   = regexp.MustCompile(`os\.(?:Getenv|LookupEnv)\("([A-Z][A-Z0-9_]*)"\)`)
	goTestRe  = regexp.MustCompile(`^(?:Test|Benchmark|Fuzz|Example)(?:[A-Z_]|$)`)
	goBlockRe = regexp.MustCompile(`^(const|var|type)\s*\(\s*(?://.*)?$`)

	pyDefRe   = regexp.MustCompile(`^(?:async\s+)?def\s+(\w+)\s*\(`)
	pyClassRe = regexp.MustCompile(`^class\s+(\w+)`)
	pyConstRe = regexp.MustCompile(`^([A-Z][A-Z0-9_]{3,})\s*(?::[^=]+)?=[^=]`)
	pyEnvRe   = regexp.MustCompile(`os\.environ\[\s*["']([A-Z][A-Z0-9_]*)["']\s*\]|os\.(?:getenv|environ\.get)\(\s*["']([A-Z][A-Z0-9_]*)["']`)
	pyFlagRe  = regexp.MustCompile(`add_argument\(\s*(?:["']-\w["']\s*,\s*)?["']--([A-Za-z][\w-]*)["']`)

	shFuncRe = regexp.MustCompile(`^(?:function\s+([A-Za-z_][\w-]*)|([A-Za-z_][\w-]*)\s*\(\s*\))`)
	shVarRe  = regexp.MustCompile(`^(?:export\s+|readonly\s+)?([A-Z][A-Z0-9_]{3,})=`)

	ppDeclRe = regexp.MustCompile(`^\s*(?:class|define|type|function)\s+([A-Za-z_][\w:]*)`)

	yamlKeyRe  = regexp.MustCompile(`^\s*(?:-\s+)?["']?([A-Za-z0-9_]+(?:::[A-Za-z0-9_]+)+|[A-Z][A-Z0-9]*(?:_[A-Z0-9]+)+)["']?\s*:(?:\s|$)`)
	yamlNameRe = regexp.MustCompile(`^\s*(?:-\s+)?name:\s*["']?([A-Z][A-Z0-9]*(?:_[A-Z0-9]+)+)["']?\s*$`)
)

func langOf(p string) string {
	base := path.Base(p)
	switch {
	case strings.HasSuffix(base, ".go"):
		return langGo
	case strings.HasSuffix(base, ".py"):
		return langPy
	case strings.HasSuffix(base, ".sh"), strings.HasSuffix(base, ".bash"), strings.HasSuffix(base, ".sh.epp"):
		return langSh
	case strings.HasSuffix(base, ".pp"):
		return langPP
	case strings.HasSuffix(base, ".yaml"), strings.HasSuffix(base, ".yml"), strings.HasSuffix(base, ".eyaml"):
		return langYAML
	}
	return langAny
}

// skippedPath is a path whose lines are never judged: vendored, generated or fixture content.
func skippedPath(p string) bool {
	for _, seg := range strings.Split(path.Dir(p), "/") {
		switch seg {
		case "vendor", "node_modules", "testdata":
			return true
		}
	}
	base := path.Base(p)
	return strings.HasSuffix(base, ".sum") || strings.HasSuffix(base, ".lock") || strings.HasPrefix(base, "CHANGELOG")
}

// specific tells whether a name is unlikely to be an ordinary word: it holds a separator (other
// than a leading or trailing underscore) or a digit, mixes cases, or has eight characters.
func specific(name string) bool {
	name = strings.Trim(name, "_")
	if len(name) >= 8 || strings.ContainsAny(name, "_-:.0123456789") {
		return true
	}
	for i, r := range name {
		if i > 0 && unicode.IsUpper(r) && strings.ToUpper(name) != name {
			return true
		}
	}
	return false
}

// scopedByPackage is a Go declaration whose references are found by package, which makes a
// common word safe to search for.
func scopedByPackage(d decl, file string) bool {
	if langOf(file) != langGo {
		return false
	}
	switch d.Kind {
	case "func", "type", "const", "var", "flag":
		return true
	}
	return false
}

func usable(d decl, file string) bool {
	if len(d.Name) < minName || slices.Contains(stopNames, strings.ToLower(d.Name)) {
		return false
	}
	if !scopedByPackage(d, file) && !specific(d.Name) {
		return false
	}
	if d.Lang == langGo && strings.HasSuffix(file, "_test.go") && goTestRe.MatchString(d.Name) {
		return false
	}
	return !strings.HasPrefix(d.Name, "__")
}

// extract returns the names a source line declares, by simple per-language rules on one line:
// `block` is the kind of the top-level const/var/type block holding the line ("" outside one,
// blockAny when the kind is unknown).
func extract(file, text, block string) []decl {
	var out []decl
	add := func(name, kind, lang string) {
		d := decl{Name: name, Kind: kind, Lang: lang}
		if usable(d, file) && !slices.Contains(out, d) {
			out = append(out, d)
		}
	}
	switch langOf(file) {
	case langGo:
		extractGo(text, block, add)
	case langPy:
		if m := pyDefRe.FindStringSubmatch(text); m != nil {
			add(m[1], "def", langPy)
		}
		if m := pyClassRe.FindStringSubmatch(text); m != nil {
			add(m[1], "class", langPy)
		}
		if m := pyConstRe.FindStringSubmatch(text); m != nil {
			add(m[1], "const", langPy)
		}
		for _, m := range pyEnvRe.FindAllStringSubmatch(text, -1) {
			add(m[1]+m[2], "env", langAny)
		}
		if m := pyFlagRe.FindStringSubmatch(text); m != nil {
			add(m[1], "flag", langFlag)
		}
	case langSh:
		if m := shFuncRe.FindStringSubmatch(text); m != nil {
			add(m[1]+m[2], "function", langSh)
		}
		if m := shVarRe.FindStringSubmatch(text); m != nil {
			add(m[1], "variable", langAny)
		}
	case langPP:
		if m := ppDeclRe.FindStringSubmatch(text); m != nil {
			add(m[1], "puppet", langAny)
		}
	case langYAML:
		if m := yamlKeyRe.FindStringSubmatch(text); m != nil {
			add(m[1], "key", langAny)
		}
		if m := yamlNameRe.FindStringSubmatch(text); m != nil {
			add(m[1], "env", langAny)
		}
	}
	return out
}

func extractGo(text, block string, add func(name, kind, lang string)) {
	if m := goFuncRe.FindStringSubmatch(text); m != nil {
		add(m[1], "func", langGo)
	}
	if m := goTypeRe.FindStringSubmatch(text); m != nil {
		add(m[1], "type", langGo)
	}
	if m := goValRe.FindStringSubmatch(text); m != nil {
		for _, n := range strings.Split(m[2], ",") {
			add(strings.TrimSpace(n), m[1], langGo)
		}
	}
	switch block {
	case "const", "var", blockAny:
		if m := goMemberRe.FindStringSubmatch(text); m != nil {
			kind := block
			if kind == blockAny {
				kind = "const"
			}
			for _, n := range strings.Split(m[1], ",") {
				add(strings.TrimSpace(n), kind, langGo)
			}
		}
	}
	if block == "type" || block == blockAny {
		if m := goTypeMem.FindStringSubmatch(text); m != nil {
			add(m[1], "type", langGo)
		}
	}
	if m := goFlagRe.FindStringSubmatch(text); m != nil {
		add(m[1], "flag", langFlag)
	}
	for _, m := range goEnvRe.FindAllStringSubmatch(text, -1) {
		add(m[1], "env", langAny)
	}
}

// goBlocks maps each line number of a Go file that lies inside a top-level `const (`, `var (` or
// `type (` block to the block's kind.
func goBlocks(content string) map[int]string {
	out := map[int]string{}
	kind := ""
	for i, l := range strings.Split(content, "\n") {
		switch {
		case kind == "":
			if m := goBlockRe.FindStringSubmatch(l); m != nil {
				kind = m[1]
			}
		case strings.HasPrefix(l, ")"):
			kind = ""
		default:
			out[i+1] = kind
		}
	}
	return out
}

func isExported(name string) bool {
	for _, r := range name {
		return unicode.IsUpper(r)
	}
	return false
}
