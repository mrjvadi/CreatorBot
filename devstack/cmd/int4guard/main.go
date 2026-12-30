// Command int4guard finds SQL parameters that Postgres reads as 32 bits while
// the Go code sends 64: a Telegram id (over 2^31) then fails to encode and the
// whole statement is lost, and only for real users, never for the small ids of
// a test. nullif($1, 0) is enough to cause it.
//
//	int4guard -root <dir> -dsn <server> <module>...
//
// It type-checks each module, works out the text of every statement, and asks
// a server that has the module's real migrations for the parameter types.
package main

import (
	"context"
	"flag"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

type finding struct{ where, what string }

func main() {
	root := flag.String("root", "..", "the folder that holds the modules")
	dsn := flag.String("dsn", "", "a superuser DSN of a throw-away server")
	verbose := flag.Bool("v", false, "also list the statements that could not be checked")
	flag.Parse()
	bad, err := run(context.Background(), *root, *dsn, flag.Args(), *verbose)
	if err != nil {
		fmt.Fprintln(os.Stderr, "int4guard:", err)
		os.Exit(2)
	}
	if bad > 0 {
		fmt.Printf("%d parameter(s) lose 64-bit values; write $n::bigint\n", bad)
		os.Exit(1)
	}
}

func run(ctx context.Context, root, dsn string, modules []string, verbose bool) (bad int, err error) {
	srv, err := connect(ctx, dsn, root)
	if err != nil {
		return 0, err
	}
	defer srv.close(ctx)
	for _, m := range modules {
		pkgs, err := load(filepath.Join(root, m))
		if err != nil {
			return bad, err
		}
		dbs, err := srv.databases(ctx, m)
		if err != nil {
			return bad, err
		}
		if len(dbs) == 0 {
			continue
		}
		r := &report{root: root}
		for _, p := range pkgs {
			r.scan(ctx, p, dbs)
		}
		bad += len(r.bad)
		fmt.Printf("%-20s %4d statements, %d wrong, %d unchecked\n", m, r.seen, len(r.bad), len(r.unknown))
		show(r.bad)
		if verbose {
			show(r.unknown)
		}
	}
	return bad, nil
}

func show(list []finding) {
	sort.Slice(list, func(i, j int) bool { return list[i].where < list[j].where })
	for _, f := range list {
		fmt.Printf("  %s: %s\n", f.where, f.what)
	}
}

type report struct {
	root         string
	seen         int
	bad, unknown []finding
}

var statement = regexp.MustCompile(`(?is)^\s*(--[^\n]*\n\s*)*(select|insert|update|delete|with|merge)\s`)

// scan checks every call that takes a statement and its arguments, the
// project's own wrappers included.
func (r *report) scan(ctx context.Context, p pkg, dbs []database) {
	for _, f := range p.files {
		ast.Inspect(f, func(n ast.Node) bool {
			if c, ok := n.(*ast.CallExpr); ok {
				r.call(ctx, p, c, dbs)
			}
			return true
		})
	}
}

func (r *report) call(ctx context.Context, p pkg, c *ast.CallExpr, dbs []database) {
	sig, ok := p.info.TypeOf(c.Fun).(*types.Signature)
	if !ok || !sig.Variadic() || sig.Params().Len() < 2 {
		return
	}
	at := sig.Params().Len() - 2 // the text stands right before the arguments
	if at >= len(c.Args) || !isString(sig.Params().At(at).Type()) || !takesAny(sig) || !queries(c) {
		return
	}
	where := r.position(p.fset, c.Pos())
	e := newEvaluator(p)
	texts, ok := e.texts(c.Args[at])
	if !ok {
		if !isParameter(p, c.Args[at]) { // a wrapper's body: its callers are checked
			r.unknown = append(r.unknown, finding{where, "the text is only known at run time"})
			r.guess(p, c, at+1, where, strings.Join(e.pieces(c.Args[at]), " "))
		}
		return
	}
	for _, sql := range texts {
		if statement.MatchString(sql) {
			r.seen++
			r.check(ctx, p, c, at+1, where, sql, dbs)
			if len(r.bad) > 0 && r.bad[len(r.bad)-1].where == where {
				return
			}
		}
	}
}

func (r *report) check(ctx context.Context, p pkg, c *ast.CallExpr, first int, where, sql string, dbs []database) {
	narrow, err := parameters(ctx, dbs, sql)
	if err != nil {
		r.unknown = append(r.unknown, finding{where, err.Error()})
		return
	}
	for _, n := range narrow {
		if c.Ellipsis != token.NoPos || first+n >= len(c.Args) {
			r.unknown = append(r.unknown, finding{where, fmt.Sprintf("$%d is 32 bits and its value comes in a list", n+1)})
			continue
		}
		arg := c.Args[first+n]
		if p.info.Types[arg].Value != nil {
			continue // a constant
		}
		switch t := p.info.TypeOf(arg); {
		case wide(t):
			r.bad = append(r.bad, finding{where, fmt.Sprintf("$%d is 32 bits, %s is %s", n+1, types.ExprString(arg), t)})
		case types.IsInterface(t):
			r.unknown = append(r.unknown, finding{where, fmt.Sprintf("$%d is 32 bits, the type of %s is not known", n+1, types.ExprString(arg))})
		}
	}
}

// untyped are the forms that make Postgres take a parameter for 32 bits.
var untyped = regexp.MustCompile(`(?i)(?:nullif|coalesce)\(\s*\$(\d+)\s*,\s*\d+\s*\)|\$(\d+)\s*(?:=|<>|!=|<|>|<=|>=)\s*\d+\b|\b\d+\s*(?:=|<>|!=|<|>|<=|>=)\s*\$(\d+)\b|\$(\d+)::int(?:eger|4)?\b`)

// guess looks for those forms in a statement whose text is not fully known.
func (r *report) guess(p pkg, c *ast.CallExpr, first int, where, sql string) {
	told := map[int]bool{}
	for _, m := range untyped.FindAllStringSubmatch(sql, -1) {
		n, _ := strconv.Atoi(m[1] + m[2] + m[3] + m[4])
		if n == 0 || told[n] || regexp.MustCompile(fmt.Sprintf(`\$%d::(?:bigint|int8)`, n)).MatchString(sql) {
			continue
		}
		told[n] = true
		if i := first + n - 1; c.Ellipsis == token.NoPos && i < len(c.Args) && wide(p.info.TypeOf(c.Args[i])) {
			r.bad = append(r.bad, finding{where, fmt.Sprintf("$%d is read as 32 bits in %q, %s is 64", n, m[0], types.ExprString(c.Args[i]))})
		}
	}
}

func (r *report) position(fset *token.FileSet, pos token.Pos) string {
	at := fset.Position(pos)
	abs, _ := filepath.Abs(r.root)
	rel, err := filepath.Rel(abs, at.Filename)
	if err != nil {
		rel = at.Filename
	}
	return fmt.Sprintf("%s:%d", rel, at.Line)
}

// wide is an integer of 64 bits by name, or a pointer to or a list of them.
// Plain int is the convention for the small serial ids.
func wide(t types.Type) bool {
	switch u := t.Underlying().(type) {
	case *types.Pointer:
		return wide(u.Elem())
	case *types.Slice:
		return wide(u.Elem())
	case *types.Basic:
		return u.Kind() == types.Int64 || u.Kind() == types.Uint64
	}
	return false
}

func isString(t types.Type) bool {
	b, ok := t.Underlying().(*types.Basic)
	return ok && b.Kind() == types.String
}

func takesAny(sig *types.Signature) bool {
	s, ok := sig.Params().At(sig.Params().Len() - 1).Type().(*types.Slice)
	return ok && types.IsInterface(s.Elem())
}

// queries leaves out fmt and log, which have the same shape.
func queries(c *ast.CallExpr) bool {
	s, ok := c.Fun.(*ast.SelectorExpr)
	if !ok {
		return true
	}
	x, ok := s.X.(*ast.Ident)
	return !ok || (x.Name != "fmt" && x.Name != "slog" && x.Name != "errors") &&
		!strings.HasPrefix(s.Sel.Name, "Info") && !strings.HasPrefix(s.Sel.Name, "Warn") &&
		!strings.HasPrefix(s.Sel.Name, "Error") && !strings.HasPrefix(s.Sel.Name, "Debug")
}

func isParameter(p pkg, x ast.Expr) bool {
	id, ok := x.(*ast.Ident)
	if !ok {
		return false
	}
	o := p.info.ObjectOf(id)
	for _, f := range p.files {
		for _, d := range f.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || o == nil || o.Pos() < fn.Type.Pos() || o.Pos() > fn.Type.End() {
				continue
			}
			return true
		}
	}
	return false
}
