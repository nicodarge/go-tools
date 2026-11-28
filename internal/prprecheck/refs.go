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

// refReader decides, from the head tree's files, whether a grep hit is a reference to a removed
// name: a call or an import in code, not a string, a comment, a field or a local variable.
type refReader struct {
	g      *gitRepo
	head   string
	files  map[string]string
	goRefs map[string]map[int]bool
}

func (r *refReader) content(ctx context.Context, p string) (string, error) {
	if c, ok := r.files[p]; ok {
		return c, nil
	}
	c, err := r.g.fileAt(ctx, r.head, p)
	if err != nil {
		return "", err
	}
	r.files[p] = c
	return c, nil
}

func (r *refReader) isReference(ctx context.Context, rn removedName, h grepHit) (bool, error) {
	switch rn.Lang {
	case langGo:
		return r.goReference(ctx, rn, h)
	case langPy, langSh:
		if strings.HasPrefix(rn.Name, "_") && path.Dir(h.Path) != path.Dir(rn.Path) {
			return false, nil
		}
		c, err := r.content(ctx, h.Path)
		if err != nil {
			return false, err
		}
		if h.Path != rn.Path && !strings.Contains(c, path.Base(rn.Path)) && !importsModule(c, rn.Path) {
			return false, nil
		}
		if rn.Lang == langPy {
			return pyReference(c, rn, h.Line), nil
		}
		return shReference(h.Text, rn.Name), nil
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
	key := h.Path + "\x00" + rn.Name + "\x00" + qualifier
	lines, ok := r.goRefs[key]
	if !ok {
		c, err := r.content(ctx, h.Path)
		if err != nil {
			return false, err
		}
		lines = goReferenceLines(c, rn.Name, qualifier)
		if r.goRefs == nil {
			r.goRefs = map[string]map[int]bool{}
		}
		r.goRefs[key] = lines
	}
	return lines[h.Line], nil
}

// goReferenceLines returns the lines where the Go source uses the package-level name: a bare
// identifier when qualifier is empty (a file of the declaring package), `qualifier.name` otherwise.
// Selectors on a value, struct fields, method names, composite-literal keys and declarations are
// not uses, and a file that declares the name as a local or a parameter is left out whole. A file
// that does not parse has no use.
func goReferenceLines(src, name, qualifier string) map[int]bool {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "x.go", src, parser.SkipObjectResolution)
	if err != nil {
		return nil
	}
	refs := map[int]bool{}
	shadowed := false
	var stack []ast.Node
	ast.Inspect(f, func(n ast.Node) bool {
		if n == nil {
			stack = stack[:len(stack)-1]
			return true
		}
		if id, ok := n.(*ast.Ident); ok && id.Name == name {
			switch classifyIdent(id, stack, qualifier) {
			case identUse:
				refs[fset.Position(id.Pos()).Line] = true
			case identLocal:
				shadowed = true
			}
		}
		stack = append(stack, n)
		return true
	})
	if shadowed {
		return nil
	}
	return refs
}

const (
	identSkip = iota
	identUse
	identLocal
)

func classifyIdent(id *ast.Ident, stack []ast.Node, qualifier string) int {
	if len(stack) == 0 {
		return identSkip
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
			x, ok := p.X.(*ast.Ident)
			if ok && qualifier != "" && x.Name == qualifier {
				return identUse
			}
			return identSkip
		}
	case *ast.Field:
		for _, nm := range p.Names {
			if nm == id {
				if len(stack) >= 3 {
					if _, isFunc := stack[len(stack)-3].(*ast.FuncType); isFunc {
						return identLocal
					}
				}
				return identSkip
			}
		}
	case *ast.ValueSpec:
		for _, nm := range p.Names {
			if nm == id {
				if inFunc {
					return identLocal
				}
				return identSkip
			}
		}
	case *ast.AssignStmt:
		if p.Tok == token.DEFINE {
			for _, l := range p.Lhs {
				if l == id {
					return identLocal
				}
			}
		}
	case *ast.RangeStmt:
		if p.Tok == token.DEFINE && (p.Key == id || p.Value == id) {
			return identLocal
		}
	case *ast.TypeSpec:
		if p.Name == id {
			return identSkip
		}
	case *ast.FuncDecl, *ast.LabeledStmt, *ast.BranchStmt, *ast.ImportSpec:
		return identSkip
	case *ast.KeyValueExpr:
		if p.Key == id && len(stack) >= 2 {
			if _, lit := stack[len(stack)-2].(*ast.CompositeLit); lit {
				return identSkip
			}
		}
	}
	if qualifier != "" {
		return identSkip
	}
	return identUse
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

func importsModule(src, declPath string) bool {
	stem := regexp.QuoteMeta(strings.TrimSuffix(path.Base(declPath), path.Ext(declPath)))
	re := regexp.MustCompile(`(?m)^\s*(?:from\s+(?:[\w.]*\.)?` + stem + `\s+import\b|import\s+(?:[\w.]*\.)?` + stem + `\b)`)
	return re.MatchString(src)
}

// pyReference tells whether line (1-based) of the Python source calls or imports the removed
// name, or, for a constant, mentions it in code, outside strings, comments and docstrings.
func pyReference(src string, rn removedName, line int) bool {
	lines := strings.Split(blankStrings(src), "\n")
	if line < 1 || line > len(lines) {
		return false
	}
	code := lines[line-1]
	name := regexp.QuoteMeta(rn.Name)
	if regexp.MustCompile(`^\s*(?:async\s+)?(?:def|class)\s+` + name + `\b`).MatchString(code) {
		return false
	}
	if regexp.MustCompile(`^\s*(?:from\s+\S+\s+)?import\s+.*\b` + name + `\b`).MatchString(code) {
		return true
	}
	if rn.Kind == "const" {
		return regexp.MustCompile(`(^|[^\w.])` + name + `\b`).MatchString(code)
	}
	return regexp.MustCompile(`(^|[^\w.])` + name + `\s*\(`).MatchString(code)
}

// shReference tells whether the line runs the removed shell function: the name in command
// position, outside a comment.
func shReference(line, name string) bool {
	if i := regexp.MustCompile(`(^|\s)#`).FindStringIndex(line); i != nil {
		line = line[:i[0]]
	}
	cmd := `(^|[;&|(]|\$\(|` + "`" + `|\b(?:then|do|else|elif|if|while|until)\b)\s*!?\s*`
	return regexp.MustCompile(cmd + regexp.QuoteMeta(name) + `($|[\s;&|)])`).MatchString(line)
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
