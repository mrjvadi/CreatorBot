// Package featurecover is the coverage test of a product's feature switches:
// it reads the product's source for everything a person or a timer can reach
// (commands, button presses, scheduled jobs, link operations, panel routes and
// pages) and fails for one that is tied neither to a feature nor to an
// exemption with its reason. A new capability without a switch fails the gate.
//
// What the scan recognises, and therefore how a product must write them:
//
//   - command:x   `case "x"` in a switch over cmd, command(...) or updateloop.Command(...),
//     or cmd == "x"
//   - callback:x  a constant named cbSomething, a literal "x:" + ..., or
//     `case "x"` in a switch over kind (Bot directories)
//   - job:f       the first call inside Loops.Go(func() {...}), the function
//     given to Process.Start("what", f), run.Every or run.EveryAfter, and `go f()` in a Bot directory
//   - op:OpX      .Handle(linkv1.OpX, ...)
//   - command:x and callback:x also from RegisterCommand("x", ...) and
//     RegisterCallback("x:", ...), for a bot that keeps tables of them
//   - job:x.Run  with Source.Goroutines, the first Run call of a
//     `go func() {...}()` in a Code directory
//   - route:M /p  a "METHOD /api/..." literal, in the product and in the kit
//     packages it imports
//   - page:/p     a path of a web route file
package featurecover

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Source says where a product's surfaces are written.
type Source struct {
	Bot  []string // directories of the update loop
	Code []string // other directories: the panel API, the process wiring, the link API
	Web  string   // the web app's source directory; "" for none
	Kit  string   // products/kit; "" skips the routes of kit packages
	// Goroutines also reads the loops a Code directory starts with `go`.
	Goroutines bool
}

const kitModule = "github.com/mrjvadi/products/kit/"

var (
	routePattern  = regexp.MustCompile(`^(GET|POST|PUT|PATCH|DELETE) /api/`)
	prefixPattern = regexp.MustCompile(`^[a-z]{1,8}:$`)
	pagePattern   = regexp.MustCompile(`\bpath:\s*['"](/[^'"]*)['"]`)
)

type scan struct {
	found   map[string]bool
	imports map[string]bool
	gos     bool
}

// Scan lists the surfaces of a product, sorted.
func Scan(src Source) ([]string, error) {
	s := &scan{found: map[string]bool{}, imports: map[string]bool{}, gos: src.Goroutines}
	for _, dir := range src.Bot {
		if err := s.dir(dir, true, false); err != nil {
			return nil, err
		}
	}
	for _, dir := range src.Code {
		if err := s.dir(dir, false, false); err != nil {
			return nil, err
		}
	}
	if src.Kit != "" {
		for pkg := range s.imports {
			if err := s.dir(filepath.Join(src.Kit, pkg), false, true); err != nil {
				return nil, err
			}
		}
	}
	if src.Web != "" {
		if err := s.pages(src.Web); err != nil {
			return nil, err
		}
	}
	out := make([]string, 0, len(s.found))
	for k := range s.found {
		out = append(out, k)
	}
	slices.Sort(out)
	return out, nil
}

func (s *scan) dir(dir string, bot, routesOnly bool) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), filepath.Join(dir, name), nil, 0)
		if err != nil {
			return err
		}
		for _, imp := range f.Imports {
			path, _ := strconv.Unquote(imp.Path.Value)
			if pkg, ok := strings.CutPrefix(path, kitModule); ok && !routesOnly {
				s.imports[pkg] = true
			}
		}
		ast.Inspect(f, func(n ast.Node) bool {
			s.route(n)
			if !routesOnly {
				s.node(n, bot)
			}
			return true
		})
	}
	return nil
}

func (s *scan) add(kind, name string) {
	if name != "" {
		s.found[kind+":"+name] = true
	}
}

func text(e ast.Expr) string {
	lit, ok := e.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return ""
	}
	v, _ := strconv.Unquote(lit.Value)
	return v
}

func (s *scan) route(n ast.Node) {
	if e, ok := n.(ast.Expr); ok {
		if v := text(e); routePattern.MatchString(v) {
			s.add("route", v)
		}
	}
}

func (s *scan) node(n ast.Node, bot bool) {
	switch x := n.(type) {
	case *ast.SwitchStmt:
		s.cases(x, bot)
	case *ast.BinaryExpr:
		s.compared(x, bot)
	case *ast.ValueSpec:
		if bot {
			s.constants(x)
		}
	case *ast.CallExpr:
		s.call(x)
	case *ast.GoStmt:
		if bot {
			s.add("job", called(x.Call.Fun))
		} else if s.gos {
			s.goroutine(x.Call.Fun)
		}
	}
}

func (s *scan) compared(x *ast.BinaryExpr, bot bool) {
	if x.Op == token.EQL && isCommand(x.X) {
		s.add("command", text(x.Y))
	}
	if v := text(x.X); bot && x.Op == token.ADD && prefixPattern.MatchString(v) {
		s.add("callback", strings.TrimSuffix(v, ":"))
	}
}

// constants reads the callback data: constants named cbSomething.
func (s *scan) constants(x *ast.ValueSpec) {
	for i, name := range x.Names {
		if i < len(x.Values) && len(name.Name) > 2 && strings.HasPrefix(name.Name, "cb") && ast.IsExported(name.Name[2:]) {
			s.add("callback", strings.TrimSuffix(text(x.Values[i]), ":"))
		}
	}
}

func isCommand(e ast.Expr) bool {
	if c, ok := e.(*ast.CallExpr); ok {
		e = c.Fun
	}
	name := called(e)
	return name == "cmd" || name == "command" || strings.HasSuffix(name, ".Command")
}

func (s *scan) cases(sw *ast.SwitchStmt, bot bool) {
	kind := ""
	if id, ok := sw.Tag.(*ast.Ident); ok && id.Name == "kind" && bot {
		kind = "callback"
	}
	if sw.Tag != nil && isCommand(sw.Tag) {
		kind = "command"
	}
	if kind == "" {
		return
	}
	for _, st := range sw.Body.List {
		if c, ok := st.(*ast.CaseClause); ok {
			for _, e := range c.List {
				s.add(kind, text(e))
			}
		}
	}
}

// called is the dotted name of a function expression.
func called(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.Ident:
		return x.Name
	case *ast.SelectorExpr:
		if base := called(x.X); base != "" {
			return base + "." + x.Sel.Name
		}
		return x.Sel.Name
	}
	return ""
}

func (s *scan) call(c *ast.CallExpr) {
	name := called(c.Fun)
	switch {
	case strings.HasSuffix(name, "Loops.Go") && len(c.Args) == 1:
		s.loop(c.Args[0])
	case (name == "run.Every" || name == "run.EveryAfter") && len(c.Args) == 3:
		s.job(c.Args[2])
	case strings.HasSuffix(name, ".Start") && len(c.Args) == 2 && text(c.Args[0]) != "":
		s.loop(c.Args[1])
	case strings.HasSuffix(name, ".Handle") && len(c.Args) == 2:
		s.operation(c.Args[0])
	case len(c.Args) == 2:
		s.registered(name, c.Args[0])
	}
}

// job is what run.Every runs: a function written in place is a loop, a named
// one a job.
func (s *scan) job(run ast.Expr) {
	if fn, ok := run.(*ast.FuncLit); ok {
		s.loop(fn)
		return
	}
	s.add("job", called(run))
}

// registered names a command or callback a bot hands to its router.
func (s *scan) registered(name string, first ast.Expr) {
	switch name {
	case "RegisterCommand":
		s.add("command", text(first))
	case "RegisterCallback":
		s.add("callback", strings.TrimSuffix(text(first), ":"))
	}
}

func (s *scan) operation(e ast.Expr) {
	if op, ok := e.(*ast.SelectorExpr); ok && strings.HasPrefix(op.Sel.Name, "Op") {
		s.add("op", op.Sel.Name)
	}
}

// loop names a job by the first call of its function. run.Every inside a loop
// is named by what it runs.
func (s *scan) loop(e ast.Expr) {
	fn, ok := e.(*ast.FuncLit)
	if !ok {
		s.add("job", called(e))
		return
	}
	done := false
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		if c, ok := n.(*ast.CallExpr); ok && !done {
			done = true
			if name := called(c.Fun); name != "run.Every" && name != "run.EveryAfter" {
				s.add("job", name)
			}
		}
		return !done
	})
}

func (s *scan) pages(dir string) error {
	return filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, "route.tsx") && !strings.HasSuffix(path, "routes.ts") {
			return err
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, m := range pagePattern.FindAllStringSubmatch(string(raw), -1) {
			s.add("page", m[1])
		}
		return nil
	})
}

// goroutine names a `go func() {...}()` by the first Run it calls.
func (s *scan) goroutine(e ast.Expr) {
	fn, ok := e.(*ast.FuncLit)
	if !ok {
		return
	}
	done := false
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		if c, ok := n.(*ast.CallExpr); ok && !done {
			if name := called(c.Fun); strings.Contains(name[strings.LastIndex(name, ".")+1:], "Run") {
				done = true
				s.add("job", name)
			}
		}
		return !done
	})
}
