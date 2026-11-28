package prprecheck

import (
	"cmp"
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"regexp"
	"strings"
)

const (
	// maxReadBytes is the largest file the readers below look into; a bigger one is reported as
	// unchecked.
	maxReadBytes = 1 << 20
	// maxScannedHits is the most in-scope hits of one name that are read; a name that matches more
	// is reported as unchecked, like one whose search output is over the cap.
	maxScannedHits = 5000
	// maxCachedBytes bounds the files kept in memory, each counted as its text plus fileOverhead
	// for what is derived from it. When it is reached the cache is emptied.
	maxCachedBytes = 32 << 20
	fileOverhead   = 1 << 10
)

// readFile is a file of the head tree read once: its text, and what each reader derived from it.
type readFile struct {
	src      string
	big      bool
	py       []string
	pyInfo   *pyImports
	idents   map[string][]identRec
	parsed   bool
	parseErr bool
	blocks   map[int]string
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
	// cached is the size of the files in the cache, maxBytes its bound, reads the number of files
	// fetched from git.
	cached, maxBytes, reads int
	// unchecked is what the reader could not look into, reported instead of dropped.
	unchecked map[finding]struct{}
}

func newRefReader(g *gitRepo, head string) *refReader {
	return &refReader{g: g, head: head, files: map[string]*readFile{}, res: map[string]*regexp.Regexp{},
		maxBytes: maxCachedBytes, unchecked: map[finding]struct{}{}}
}

// note records something the run could not check.
func (r *refReader) note(path, subject, msg string) {
	r.unchecked[finding{Check: checkRemovedUnchecked, Path: path, Subject: subject, Message: msg}] = struct{}{}
}

func (r *refReader) file(ctx context.Context, p string) (*readFile, error) {
	if f, ok := r.files[p]; ok {
		return f, nil
	}
	src, ok, err := r.g.fileWithin(ctx, r.head, p, maxReadBytes)
	if err != nil {
		return nil, err
	}
	r.reads++
	f := &readFile{src: src, big: !ok}
	if f.big {
		r.note(p, p, fmt.Sprintf("file over %d bytes, not read: references to removed names in it are not checked", maxReadBytes))
	}
	if r.cached+len(src)+fileOverhead > r.maxBytes {
		clear(r.files)
		r.cached = 0
	}
	r.cached += len(src) + fileOverhead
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
		f.idents, f.parseErr = goIdentifiers(f.src)
		f.parsed = true
		if f.parseErr {
			r.note(h.Path, h.Path, "Go file does not parse: references to removed names in it are not checked")
		}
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
// not bare uses. A file that does not parse has no identifier, and the second result is true.
func goIdentifiers(src string) (map[string][]identRec, bool) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "x.go", src, parser.SkipObjectResolution)
	if err != nil {
		return nil, true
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
	return out, false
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
// triple-quoted strings (docstrings included) replaced by spaces, line structure kept. The
// expressions between the braces of an f-string are code and stay.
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
			fstring := isFString(src, i)
			q := string(c)
			if strings.HasPrefix(src[i:], strings.Repeat(q, 3)) {
				q = strings.Repeat(q, 3)
			}
			i += len(q)
			for i < len(src) && !strings.HasPrefix(src[i:], q) {
				if fstring && src[i] == '{' {
					i = skipFStringExpr(src, out, i, q)
					continue
				}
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

// isFString tells whether the quote at src[i] opens a string with an f prefix (`f`, `rf`, `Fr`).
func isFString(src string, i int) bool {
	j := i
	for j > 0 && i-j < 2 && strings.IndexByte("rRbBfFuU", src[j-1]) >= 0 {
		j--
	}
	if j > 0 && (src[j-1] == '_' || src[j-1] >= '0' && src[j-1] <= '9' || src[j-1] >= 'a' && src[j-1] <= 'z' || src[j-1] >= 'A' && src[j-1] <= 'Z') {
		return false
	}
	return strings.ContainsAny(src[j:i], "fF")
}

// skipFStringExpr is called at a `{` in the body of an f-string closed by q: it blanks `{{`, and
// leaves the expression of a replacement field as it is. It returns the index after it.
func skipFStringExpr(src string, out []byte, i int, q string) int {
	if strings.HasPrefix(src[i:], "{{") {
		out[i], out[i+1] = ' ', ' '
		return i + 2
	}
	depth := 0
	for i < len(src) && !strings.HasPrefix(src[i:], q) {
		switch src[i] {
		case '{':
			depth++
		case '}':
			depth--
		case '\n':
			if len(q) == 1 {
				return i
			}
		}
		i++
		if depth == 0 {
			break
		}
	}
	return i
}

// pyImport is one name an import statement brings in: the dotted module path, the name it is
// bound to when it has an `as`, and, for `from m import x`, the module m.
type pyImport struct {
	from  string
	name  string
	alias string
}

// pyImports is the import statements of a Python file: what each one brings in, and the lines
// they span.
type pyImports struct {
	items []pyImport
	lines map[int]bool
}

var (
	pyStatementRe = regexp.MustCompile(`^(?:import|from)\s`)
	pyImportRe    = regexp.MustCompile(`^import\s+(.*)$`)
	pyFromRe      = regexp.MustCompile(`^from\s+([\w.]+)\s+import\s+(.*)$`)
	pyAsRe        = regexp.MustCompile(`^([\w.]+)(?:\s+as\s+(\w+))?$`)
)

// parsePyImports reads the import statements of the blanked lines: `import a, b.c as d`,
// `from m import x as y, z`, parenthesised lists over several lines, backslash continuations and
// statements after a `;`.
func parsePyImports(lines []string) *pyImports {
	imps := &pyImports{lines: map[int]bool{}}
	for i := 0; i < len(lines); i++ {
		last := i
		for _, seg := range strings.Split(lines[i], ";") {
			text := strings.TrimSpace(seg)
			if !pyStatementRe.MatchString(text) {
				continue
			}
			end := i
			for end+1 < len(lines) && (strings.Count(text, "(") > strings.Count(text, ")") || strings.HasSuffix(text, "\\")) {
				end++
				text = strings.TrimSuffix(text, "\\") + " " + strings.TrimSpace(lines[end])
			}
			last = max(last, end)
			for n := i; n <= end; n++ {
				imps.lines[n+1] = true
			}
			imps.add(text)
		}
		i = last
	}
	return imps
}

func (p *pyImports) add(stmt string) {
	from := ""
	list := ""
	if m := pyFromRe.FindStringSubmatch(stmt); m != nil {
		from, list = m[1], m[2]
	} else if m := pyImportRe.FindStringSubmatch(stmt); m != nil {
		list = m[1]
	} else {
		return
	}
	list = strings.TrimSpace(strings.NewReplacer("(", " ", ")", " ").Replace(list))
	for _, item := range strings.Split(list, ",") {
		if m := pyAsRe.FindStringSubmatch(strings.TrimSpace(item)); m != nil {
			p.items = append(p.items, pyImport{from: from, name: m[1], alias: m[2]})
		}
	}
}

// pyModule is how a Python file reaches a module: whether it imports it, and the dotted names it
// is bound to.
type pyModule struct {
	imports bool
	names   []string
}

// moduleOf tells how the file reaches the module whose file is called stem: `import m`, `import
// pkg.m` (bound to `pkg`, used as `pkg.m`), `import pkg.m as a`, `from pkg import m as a`, or
// `from m import x` (which imports it but binds no name).
func (p *pyImports) moduleOf(stem string) pyModule {
	var m pyModule
	for _, it := range p.items {
		last := it.name[strings.LastIndex(it.name, ".")+1:]
		fromLast := it.from[strings.LastIndex(it.from, ".")+1:]
		switch {
		case it.from == "" && last == stem:
			m.imports = true
			m.names = append(m.names, cmp.Or(it.alias, it.name))
		case it.from != "" && it.name == stem:
			m.imports = true
			m.names = append(m.names, cmp.Or(it.alias, it.name))
		case it.from != "" && fromLast == stem:
			m.imports = true
		}
	}
	if len(m.names) == 0 {
		m.names = []string{stem}
	}
	return m
}

func (f *readFile) pyLines() []string {
	if f.py == nil {
		f.py = strings.Split(blankStrings(f.src), "\n")
	}
	return f.py
}

func (f *readFile) imports() *pyImports {
	if f.pyInfo == nil {
		f.pyInfo = parsePyImports(f.pyLines())
	}
	return f.pyInfo
}

// pyReference tells whether the hit line of a Python file calls or imports the removed name, or,
// for a constant, mentions it in code, outside strings, comments and docstrings. A file other than
// the declaring one must import its module (or name its file, for a script loaded by path); a use
// through the module (`m.name`, `pkg.m.name`, `a.name` after `import m as a`) counts.
func (r *refReader) pyReference(f *readFile, rn removedName, h grepHit) bool {
	var mod pyModule
	if h.Path != rn.Path {
		stem := strings.TrimSuffix(path.Base(rn.Path), path.Ext(rn.Path))
		mod = f.imports().moduleOf(stem)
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
	if f.imports().lines[h.Line] {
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
			if r.re("qcall:"+q+"."+rn.Name, `(^|[^\w.])`+regexp.QuoteMeta(q)+`\s*\.\s*`+name+`\b`).MatchString(code) {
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
