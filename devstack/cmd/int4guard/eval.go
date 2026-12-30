package main

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"regexp"
	"strings"
)

// maxTexts bounds how many texts one expression may stand for.
const maxTexts = 48

// evaluator works out which texts a string expression can be: constants,
// joined strings, variables with every value they are given, and functions of
// the same package.
type evaluator struct {
	info  *types.Info
	given map[types.Object][]ast.Expr // var → every value assigned with =
	added map[types.Object][]ast.Expr // var → every value appended with +=
	funcs map[types.Object]*ast.FuncDecl
	args  map[types.Object][]string // parameters of the function being read
	depth int
}

func newEvaluator(p pkg) *evaluator {
	e := &evaluator{info: p.info, given: map[types.Object][]ast.Expr{}, added: map[types.Object][]ast.Expr{},
		funcs: map[types.Object]*ast.FuncDecl{}, args: map[types.Object][]string{}}
	for _, f := range p.files {
		ast.Inspect(f, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.FuncDecl:
				e.funcs[p.info.Defs[n.Name]] = n
			case *ast.ValueSpec:
				for i, id := range n.Names {
					if i < len(n.Values) && len(n.Values) == len(n.Names) {
						e.note(e.given, id, n.Values[i])
					}
				}
			case *ast.AssignStmt:
				e.assign(n)
			}
			return true
		})
	}
	return e
}

func (e *evaluator) assign(n *ast.AssignStmt) {
	if len(n.Lhs) != len(n.Rhs) {
		return
	}
	for i, l := range n.Lhs {
		id, ok := l.(*ast.Ident)
		if !ok {
			continue
		}
		if n.Tok == token.ADD_ASSIGN {
			e.note(e.added, id, n.Rhs[i])
		} else {
			e.note(e.given, id, n.Rhs[i])
		}
	}
}

func (e *evaluator) note(m map[types.Object][]ast.Expr, id *ast.Ident, v ast.Expr) {
	if o := e.info.ObjectOf(id); o != nil {
		m[o] = append(m[o], v)
	}
}

// texts is every text x can be; ok is false when some part is only known at
// run time.
func (e *evaluator) texts(x ast.Expr) (out []string, ok bool) {
	if e.depth > 12 {
		return nil, false
	}
	e.depth++
	defer func() { e.depth-- }()
	if v := e.info.Types[x].Value; v != nil && v.Kind() == constant.String {
		return []string{constant.StringVal(v)}, true
	}
	switch x := x.(type) {
	case *ast.ParenExpr:
		return e.texts(x.X)
	case *ast.BinaryExpr:
		return e.join(x.X, x.Y)
	case *ast.Ident:
		return e.variable(e.info.ObjectOf(x))
	case *ast.IndexExpr:
		return e.element(x.X)
	case *ast.CallExpr:
		return e.call(x)
	}
	return nil, false
}

func (e *evaluator) join(a, b ast.Expr) ([]string, bool) {
	left, ok := e.texts(a)
	if !ok {
		return nil, false
	}
	right, ok := e.texts(b)
	return product(left, right), ok
}

func product(left, right []string) []string {
	var out []string
	for _, l := range left {
		for _, r := range right {
			if len(out) < maxTexts {
				out = append(out, l+r)
			}
		}
	}
	return out
}

func (e *evaluator) variable(o types.Object) ([]string, bool) {
	if v, ok := e.args[o]; ok {
		return v, true
	}
	if o == nil || len(e.given[o]) == 0 {
		return nil, false
	}
	var out []string
	for _, v := range e.given[o] {
		t, ok := e.texts(v)
		if !ok {
			return nil, false
		}
		out = append(out, t...)
	}
	all := out // the variable as given, and with everything appended to it
	for _, v := range e.added[o] {
		t, ok := e.texts(v)
		if !ok {
			return nil, false
		}
		all = product(all, t)
		out = append(out, all...)
	}
	return out, true
}

// element is any value of a map or list literal.
func (e *evaluator) element(x ast.Expr) ([]string, bool) {
	if id, ok := x.(*ast.Ident); ok {
		if g := e.given[e.info.ObjectOf(id)]; len(g) == 1 {
			x = g[0]
		}
	}
	lit, ok := x.(*ast.CompositeLit)
	if !ok {
		return nil, false
	}
	var out []string
	for _, v := range lit.Elts {
		if kv, ok := v.(*ast.KeyValueExpr); ok {
			v = kv.Value
		}
		t, ok := e.texts(v)
		if !ok {
			return nil, false
		}
		out = append(out, t...)
	}
	return out, len(out) > 0
}

var plainVerb = regexp.MustCompile(`%[sv]`)

func (e *evaluator) call(x *ast.CallExpr) ([]string, bool) {
	var id *ast.Ident
	switch f := x.Fun.(type) {
	case *ast.Ident:
		id = f
	case *ast.SelectorExpr:
		id = f.Sel
	default:
		return nil, false
	}
	o := e.info.ObjectOf(id)
	if o == nil {
		return nil, false
	}
	if fn, ok := o.(*types.Func); ok && fn.FullName() == "fmt.Sprintf" {
		return e.sprintf(x)
	}
	decl := e.funcs[o]
	if decl == nil || decl.Body == nil {
		return nil, false
	}
	return e.function(decl, x.Args)
}

// function is every text a function of this package returns for these arguments.
func (e *evaluator) function(decl *ast.FuncDecl, args []ast.Expr) ([]string, bool) {
	i := 0
	for _, f := range decl.Type.Params.List {
		for _, name := range f.Names {
			if i < len(args) {
				if t, ok := e.texts(args[i]); ok {
					e.args[e.info.Defs[name]] = t
				}
			}
			i++
		}
	}
	var out []string
	known := true
	ast.Inspect(decl.Body, func(n ast.Node) bool {
		if _, inner := n.(*ast.FuncLit); inner {
			return false
		}
		if r, ok := n.(*ast.ReturnStmt); ok && len(r.Results) > 0 {
			t, ok := e.texts(r.Results[0])
			known = known && ok
			out = append(out, t...)
		}
		return true
	})
	return out, known && len(out) > 0
}

func (e *evaluator) sprintf(x *ast.CallExpr) ([]string, bool) {
	out, ok := e.texts(x.Args[0])
	if !ok {
		return nil, false
	}
	for _, a := range x.Args[1:] {
		t, ok := e.texts(a)
		if !ok {
			return nil, false
		}
		var next []string
		for _, f := range out {
			at := plainVerb.FindStringIndex(f)
			if at == nil {
				return nil, false
			}
			next = append(next, product(product([]string{f[:at[0]]}, t), []string{f[at[1]:]})...)
		}
		out = next
	}
	for _, t := range out {
		if strings.Contains(t, "%") && plainVerb.MatchString(t) {
			return nil, false
		}
	}
	return out, true
}

// pieces is every constant text x is built from, for an x that texts cannot
// work out.
func (e *evaluator) pieces(x ast.Expr) []string {
	if e.depth > 6 {
		return nil
	}
	e.depth++
	defer func() { e.depth-- }()
	var out []string
	ast.Inspect(x, func(n ast.Node) bool {
		v, ok := n.(ast.Expr)
		if !ok {
			return true
		}
		if c := e.info.Types[v].Value; c != nil && c.Kind() == constant.String {
			out = append(out, constant.StringVal(c))
			return false
		}
		if id, ok := v.(*ast.Ident); ok {
			o := e.info.ObjectOf(id)
			for _, g := range append(append([]ast.Expr{}, e.given[o]...), e.added[o]...) {
				out = append(out, e.pieces(g)...)
			}
		}
		return true
	})
	return out
}
