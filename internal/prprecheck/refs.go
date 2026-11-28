package prprecheck

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"regexp"
	"strings"
)

const (
	// maxReadBytes is the largest file the readers below look into; a bigger one has no use.
	maxReadBytes = 1 << 20
	// maxScannedHits is the most hits of one name that are read; a name that matches more is
	// skipped, like one whose search output is over the cap.
	maxScannedHits = 5000
	maxCachedFiles = 256
)

// readFile is a file of the head tree read once: its text, and what each reader derived from it.
type readFile struct {
	src    string
	big    bool
	py     []string
	mods   map[string]*pyModule
	idents map[string][]identRec
	parsed bool
	blocks map[int]string
}

// pyModule is how a Python file reaches a module: whether it imports it, and the names it binds.
type pyModule struct {
	imports bool
	names   []string
}

// refReader decides, from the head tree's files, whether a grep hit is a reference to a removed
// name: a call or an import in code, not a string, a comment, a field or a local variable. Every
// file is read, split and parsed once whatever the number of names and hits, and a file over
// maxReadBytes is not read.
type refReader struct {
	g     *gitRepo
	head  string
	files map[string]*readFile
	res   map[string]*regexp.Regexp
}

func newRefReader(g *gitRepo, head string) *refReader {
	return &refReader{g: g, head: head, files: map[string]*readFile{}, res: map[string]*regexp.Regexp{}}
}

func (r *refReader) file(ctx context.Context, p string) (*readFile, error) {
	if f, ok := r.files[p]; ok {
		return f, nil
	}
	if len(r.files) >= maxCachedFiles {
		clear(r.files)
	}
	src, ok, err := r.g.fileWithin(ctx, r.head, p, maxReadBytes)
	if err != nil {
		return nil, err
	}
	f := &readFile{src: src, big: !ok}
	r.files[p] = f
	return f, nil
}

// re compiles a pattern once per key.
func (r *refReader) re(key, pattern string) *regexp.Regexp {
	if re, ok := r.res[key]; ok {
		return re
	}
	re := regexp.MustCompile(pattern)
	if len(r.res) > 4096 {
		clear(r.res)
	}
	r.res[key] = re
	return re
}

func (r *refReader) isReference(ctx context.Context, rn removedName, h grepHit) (bool, error) {
	switch rn.Lang {
	case langGo:
		return r.goReference(ctx, rn, h)
	case langPy, langSh:
		if strings.HasPrefix(rn.Name, "_") && path.Dir(h.Path) != path.Dir(rn.Path) {
			return false, nil
		}
		f, err := r.file(ctx, h.Path)
		if err != nil || f.big {
			return false, err
		}
		if rn.Lang == langPy {
			return r.pyReference(f, rn, h), nil
		}
		if h.Path != rn.Path && !strings.Contains(f.src, path.Base(rn.Path)) {
			return false, nil
		}
		return r.shReference(h.Text, rn.Name), nil
	}
	if rn.Kind == "puppet" || rn.Kind == "key" {
		return exactRef(h.Text, rn.Name), nil
	}
	return true, nil
}

func (r *refReader) goReference(ctx context.Context, rn removedName, h grepHit) (bool, error) {
	declDir := path.Dir(rn.Path)
	qualifier := ""
	if path.Dir(h.Path) != declDir {
		if !isExported(rn.Name) || declDir == "." {
			return false, nil
		}
		qualifier = path.Base(declDir)
	}
	f, err := r.file(ctx, h.Path)
	if err != nil || f.big {
		return false, err
	}
	if !f.parsed {
		f.idents = goIdentifiers(f.src)
		f.parsed = true
	}
	recs := f.idents[rn.Name]
	for _, rec := range recs {
		if rec.Local {
			return false, nil
		}
	}
	for _, rec := range recs {
		if rec.Line != h.Line {
			continue
		}
		if (qualifier == "" && rec.Bare) || (qualifier != "" && rec.SelX == qualifier) {
			return true, nil
		}
	}
	return false, nil
}

// identRec is one identifier of a Go file: the line, whether it declares a local or a parameter,
// whether it is a bare use, and the left side of the selector it follows, if any.
type identRec struct {
	Line  int
	Local bool
	Bare  bool
	SelX  string
}

// goIdentifiers parses src once and lists every identifier by name. A selector on a value, a
// struct field, a method name, a composite-literal key, a declaration, a string and a comment are
// not bare uses. A file that does not parse has no identifier.
func goIdentifiers(src string) map[string][]identRec {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "x.go", src, parser.SkipObjectResolution)
	if err != nil {
		return nil
	}
	out := map[string][]identRec{}
	var stack []ast.Node
	ast.Inspect(f, func(n ast.Node) bool {
		if n == nil {
			stack = stack[:len(stack)-1]
			return true
		}
		if id, ok := n.(*ast.Ident); ok {
			rec := classifyIdent(id, stack)
			rec.Line = fset.Position(id.Pos()).Line
			out[id.Name] = append(out[id.Name], rec)
		}
		stack = append(stack, n)
		return true
	})
	return out
}

func classifyIdent(id *ast.Ident, stack []ast.Node) identRec {
	if len(stack) == 0 {
		return identRec{}
	}
	parent := stack[len(stack)-1]
	inFunc := false
	for _, n := range stack {
		switch n.(type) {
		case *ast.FuncDecl, *ast.FuncLit:
			inFunc = true
		}
	}
	switch p := parent.(type) {
	case *ast.SelectorExpr:
		if p.Sel == id {
			if x, ok := p.X.(*ast.Ident); ok {
				return identRec{SelX: x.Name}
			}
			return identRec{}
		}
	case *ast.Field:
		for _, nm := range p.Names {
			if nm == id {
				if len(stack) >= 3 {
					if _, isFunc := stack[len(stack)-3].(*ast.FuncType); isFunc {
						return identRec{Local: true}
					}
				}
				return identRec{}
			}
		}
	case *ast.ValueSpec:
		for _, nm := range p.Names {
			if nm == id {
				return identRec{Local: inFunc}
			}
		}
	case *ast.AssignStmt:
		if p.Tok == token.DEFINE {
			for _, l := range p.Lhs {
				if l == id {
					return identRec{Local: true}
				}
			}
		}
	case *ast.RangeStmt:
		if p.Tok == token.DEFINE && (p.Key == id || p.Value == id) {
			return identRec{Local: true}
		}
	case *ast.TypeSpec:
		if p.Name == id {
			return identRec{}
		}
	case *ast.FuncDecl, *ast.LabeledStmt, *ast.BranchStmt, *ast.ImportSpec:
		return identRec{}
	case *ast.KeyValueExpr:
		if p.Key == id && len(stack) >= 2 {
			if _, lit := stack[len(stack)-2].(*ast.CompositeLit); lit {
				return identRec{}
			}
		}
	}
	return identRec{Bare: true}
}

// blankStrings returns Python source with the content of comments and of single, double and
// triple-quoted strings (docstrings included) replaced by spaces, line structure kept.
func blankStrings(src string) string {
	out := []byte(src)
	for i := 0; i < len(src); {
		c := src[i]
		switch c {
		case '#':
			for i < len(src) && src[i] != '\n' {
				out[i] = ' '
				i++
			}
		case '\'', '"':
			q := string(c)
			if strings.HasPrefix(src[i:], strings.Repeat(q, 3)) {
				q = strings.Repeat(q, 3)
			}
			i += len(q)
			for i < len(src) && !strings.HasPrefix(src[i:], q) {
				if src[i] == '\\' && i+1 < len(src) {
					out[i] = ' '
					i++
				}
				if src[i] != '\n' {
					out[i] = ' '
				}
				if src[i] == '\n' && len(q) == 1 {
					break
				}
				i++
			}
			if i < len(src) && strings.HasPrefix(src[i:], q) {
				i += len(q)
			}
		default:
			i++
		}
	}
	return string(out)
}

// pyModuleOf tells how the Python file reaches the module declPath: it imports it (`import m`,
// `import pkg.m as a`, `from pkg import m as a`), and under which names.
func (r *refReader) pyModuleOf(f *readFile, declPath string) *pyModule {
	stem := strings.TrimSuffix(path.Base(declPath), path.Ext(declPath))
	if m, ok := f.mods[stem]; ok {
		return m
	}
	q := regexp.QuoteMeta(stem)
	plain := r.re("imp:"+stem, `^\s*import\s+(?:[\w.]*\.)?`+q+`(?:\s+as\s+(\w+))?\s*$`)
	from := r.re("from:"+stem, `^\s*from\s+[\w.]+\s+import\s+(?:[\w\s,]*,\s*)?`+q+`(?:\s+as\s+(\w+))?\s*(?:,|$)`)
	direct := r.re("fromm:"+stem, `^\s*from\s+(?:[\w.]*\.)?`+q+`\s+import\b`)
	m := &pyModule{}
	for _, l := range f.pyLines() {
		for _, re := range []*regexp.Regexp{plain, from} {
			if sm := re.FindStringSubmatch(l); sm != nil {
				m.imports = true
				if sm[1] != "" {
					m.names = append(m.names, sm[1])
				}
			}
		}
		if direct.MatchString(l) {
			m.imports = true
		}
	}
	if len(m.names) == 0 {
		m.names = []string{stem}
	}
	if f.mods == nil {
		f.mods = map[string]*pyModule{}
	}
	f.mods[stem] = m
	return m
}

func (f *readFile) pyLines() []string {
	if f.py == nil {
		f.py = strings.Split(blankStrings(f.src), "\n")
	}
	return f.py
}

// pyReference tells whether the hit line of a Python file calls or imports the removed name, or,
// for a constant, mentions it in code, outside strings, comments and docstrings. A file other than
// the declaring one must import its module (or name its file, for a script loaded by path); a call
// through the module (`m.name(`, `a.name(` after `import m as a`) counts.
func (r *refReader) pyReference(f *readFile, rn removedName, h grepHit) bool {
	mod := &pyModule{}
	if h.Path != rn.Path {
		mod = r.pyModuleOf(f, rn.Path)
		if !mod.imports && !strings.Contains(f.src, path.Base(rn.Path)) {
			return false
		}
	}
	lines := f.pyLines()
	if h.Line < 1 || h.Line > len(lines) {
		return false
	}
	code := lines[h.Line-1]
	name := regexp.QuoteMeta(rn.Name)
	if r.re("def:"+rn.Name, `^\s*(?:async\s+)?(?:def|class)\s+`+name+`\b`).MatchString(code) {
		return false
	}
	if r.re("imp:"+rn.Name, `^\s*(?:from\s+\S+\s+)?import\s+.*\b`+name+`\b`).MatchString(code) {
		return true
	}
	if rn.Kind == "const" {
		return r.re("const:"+rn.Name, `(^|[^\w.])`+name+`\b`).MatchString(code)
	}
	if r.re("call:"+rn.Name, `(^|[^\w.])`+name+`\s*\(`).MatchString(code) {
		return true
	}
	if h.Path != rn.Path && mod.imports {
		for _, q := range mod.names {
			if r.re("qcall:"+q+"."+rn.Name, `(^|[^\w.])`+regexp.QuoteMeta(q)+`\.`+name+`\s*\(`).MatchString(code) {
				return true
			}
		}
	}
	return false
}

// shReference tells whether the line runs the removed shell function: the name in command
// position, outside a comment.
func (r *refReader) shReference(line, name string) bool {
	if i := r.re("shc", `(^|\s)#`).FindStringIndex(line); i != nil {
		line = line[:i[0]]
	}
	cmd := `(^|[;&|(]|\$\(|` + "`" + `|\b(?:then|do|else|elif|if|while|until)\b)\s*!?\s*`
	return r.re("sh:"+name, cmd+regexp.QuoteMeta(name)+`($|[\s;&|)])`).MatchString(line)
}

// exactRef tells whether the text holds the Puppet name itself, not a longer `name::more`, not
// `more::name`, and not a piece of a path or file name.
func exactRef(text, name string) bool {
	for from := 0; ; {
		i := strings.Index(text[from:], name)
		if i < 0 {
			return false
		}
		start, end := from+i, from+i+len(name)
		from = start + 1
		if start > 0 && (text[start-1] == '/' || text[start-1] == '-' || strings.HasSuffix(text[:start], "::")) {
			continue
		}
		rest := text[end:]
		switch {
		case rest == "":
		case rest[0] == '/' || rest[0] == '-', strings.HasPrefix(rest, "::") && len(rest) > 2 && nameChar(rest[2]):
			continue
		case rest[0] == '.' && len(rest) > 1 && rest[1] != ' ' && nameChar(rest[1]):
			continue
		}
		return true
	}
}
