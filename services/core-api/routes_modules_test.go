package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/modules"
)

// Every API route belongs to a module of the catalog (internal/modules), a
// vertical module's routes are gated by RequireModule with that module's key,
// and no core route is gated at all.
//
// The routes are read from this package's source rather than from a running
// gin.Engine: main() wires the router together with the database, the broker
// and a dozen background workers, and gin's RoutesInfo does not say which
// middleware a route carries — which is the half of the question the gating
// check needs. The registration code follows a handful of patterns
// (x := parent.Group("/p", mw...), x.Use(mw...), x.GET("/p", mw..., h),
// y := middleware.RequireModule(database, key)), and the test fails loudly
// if it finds fewer routes than the API obviously has.

type routeInfo struct {
	method, path, module string
	pos                  token.Position
}

type groupInfo struct {
	prefix, module string
}

var httpMethods = map[string]bool{"GET": true, "POST": true, "PUT": true, "DELETE": true, "PATCH": true, "HEAD": true, "OPTIONS": true, "Any": true}

func TestEveryRouteBelongsToAModule(t *testing.T) {
	routes := parseRoutes(t)
	if len(routes) < 150 {
		t.Fatalf("found only %d routes: the route parser no longer understands main.go", len(routes))
	}
	t.Logf("%d routes checked", len(routes))
	used := map[string]bool{}
	for _, r := range routes {
		owner := modules.OwnerOfRoute(r.path)
		if owner == "" {
			t.Errorf("%s %s (%s) belongs to no module: add its prefix to the core or to a module in internal/modules", r.method, r.path, r.pos)
			continue
		}
		for _, m := range modules.Catalog {
			for _, p := range m.APIPrefixes {
				if m.Key == owner && prefixCovers(p, r.path) {
					used[m.Key+" "+p] = true
				}
			}
		}
		m, _ := modules.Get(owner)
		switch {
		case m.Core && r.module != "":
			t.Errorf("%s %s (%s) is core (%s) but gated by module %q: the core is never switched off", r.method, r.path, r.pos, owner, r.module)
		case !m.Core && r.module != owner:
			t.Errorf("%s %s (%s) belongs to module %q but is gated by %q", r.method, r.path, r.pos, owner, r.module)
		}
	}
	// A prefix no route uses is a catalog entry gone stale.
	for _, m := range modules.Catalog {
		for _, p := range m.APIPrefixes {
			if !used[m.Key+" "+p] {
				t.Errorf("module %q claims %s, but no route is registered there", m.Key, p)
			}
		}
	}
}

// Every vertical module is gated somewhere: a module that can be switched off
// in the UI and still answers on the API would be a lie.
func TestEveryVerticalModuleIsGated(t *testing.T) {
	gated := map[string]bool{}
	for _, r := range parseRoutes(t) {
		gated[r.module] = true
	}
	for _, k := range modules.Vertical() {
		if !gated[k] {
			t.Errorf("vertical module %q gates no route", k)
		}
	}
}

func prefixCovers(prefix, path string) bool {
	ps := strings.Split(strings.Trim(prefix, "/"), "/")
	xs := strings.Split(strings.Trim(path, "/"), "/")
	if len(ps) > len(xs) {
		return false
	}
	for i, p := range ps {
		if p != xs[i] && !strings.HasPrefix(p, ":") && !strings.HasPrefix(xs[i], ":") {
			return false
		}
	}
	return true
}

// routeParser follows one file's router variables: the groups with their
// prefix and module, and the RequireModule values kept in variables.
type routeParser struct {
	t      *testing.T
	fset   *token.FileSet
	consts map[string]string
	groups map[string]*groupInfo
	mwVars map[string]string // identifier -> module key of a RequireModule value
	routes []routeInfo
}

func parseRoutes(t *testing.T) []routeInfo {
	t.Helper()
	consts := moduleConsts(t)
	fset := token.NewFileSet()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var routes []routeInfo
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		p := &routeParser{t: t, fset: fset, consts: consts,
			groups: map[string]*groupInfo{"router": {}}, mwVars: map[string]string{}}
		ast.Inspect(f, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.AssignStmt:
				p.assign(n)
			case *ast.CallExpr:
				p.call(n)
			}
			return true
		})
		routes = append(routes, p.routes...)
	}
	return routes
}

// moduleOf returns the key of a RequireModule among these arguments.
func (p *routeParser) moduleOf(args []ast.Expr) string {
	for _, a := range args {
		if id, ok := a.(*ast.Ident); ok && p.mwVars[id.Name] != "" {
			return p.mwVars[id.Name]
		}
		if k := requireModuleKey(a, p.consts); k != "" {
			return k
		}
	}
	return ""
}

// path reads a literal path argument; anything else fails the test.
func (p *routeParser) path(e ast.Expr, what string) string {
	s, err := strconv.Unquote(lit(e))
	if err != nil {
		p.t.Fatalf("%s: %s with a non-literal path", p.fset.Position(e.Pos()), what)
	}
	return s
}

// assign records x := middleware.RequireModule(...) and x := parent.Group(...).
func (p *routeParser) assign(n *ast.AssignStmt) {
	if len(n.Lhs) != 1 || len(n.Rhs) != 1 {
		return
	}
	lhs, ok := n.Lhs[0].(*ast.Ident)
	if !ok {
		return
	}
	if k := requireModuleKey(n.Rhs[0], p.consts); k != "" {
		p.mwVars[lhs.Name] = k
		return
	}
	call, ok := n.Rhs[0].(*ast.CallExpr)
	if !ok {
		return
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Group" || len(call.Args) == 0 {
		return
	}
	parent, ok := sel.X.(*ast.Ident)
	if !ok || p.groups[parent.Name] == nil {
		return
	}
	pg := p.groups[parent.Name]
	g := &groupInfo{prefix: pg.prefix + p.path(call.Args[0], "group"), module: pg.module}
	if k := p.moduleOf(call.Args[1:]); k != "" {
		g.module = k
	}
	p.groups[lhs.Name] = g
}

// call records group.Use(...) and group.GET(...) and the like.
func (p *routeParser) call(n *ast.CallExpr) {
	sel, ok := n.Fun.(*ast.SelectorExpr)
	if !ok {
		return
	}
	recv, ok := sel.X.(*ast.Ident)
	if !ok || p.groups[recv.Name] == nil {
		return
	}
	g := p.groups[recv.Name]
	if sel.Sel.Name == "Use" {
		if k := p.moduleOf(n.Args); k != "" {
			g.module = k
		}
		return
	}
	if !httpMethods[sel.Sel.Name] || len(n.Args) == 0 {
		return
	}
	r := routeInfo{method: sel.Sel.Name, path: g.prefix + p.path(n.Args[0], "route"), module: g.module, pos: p.fset.Position(n.Pos())}
	if k := p.moduleOf(n.Args[1:]); k != "" {
		r.module = k
	}
	p.routes = append(p.routes, r)
}

func lit(e ast.Expr) string {
	if b, ok := e.(*ast.BasicLit); ok && b.Kind == token.STRING {
		return b.Value
	}
	return ""
}

// requireModuleKey returns the module of a middleware.RequireModule(db, key)
// call, key a string literal or a modules.X constant.
func requireModuleKey(e ast.Expr, consts map[string]string) string {
	call, ok := e.(*ast.CallExpr)
	if !ok {
		return ""
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "RequireModule" || len(call.Args) != 2 {
		return ""
	}
	switch a := call.Args[1].(type) {
	case *ast.BasicLit:
		k, _ := strconv.Unquote(a.Value)
		return k
	case *ast.SelectorExpr:
		if v, ok := consts[a.Sel.Name]; ok {
			return v
		}
	}
	return "?unresolved"
}

// moduleConsts reads the string constants of internal/modules.
func moduleConsts(t *testing.T) map[string]string {
	t.Helper()
	dir := filepath.Join("..", "..", "internal", "modules")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	fset := token.NewFileSet()
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join(dir, e.Name()), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			gd, ok := d.(*ast.GenDecl)
			if !ok || gd.Tok != token.CONST {
				continue
			}
			for _, s := range gd.Specs {
				vs := s.(*ast.ValueSpec)
				for i, n := range vs.Names {
					if i < len(vs.Values) {
						if v, err := strconv.Unquote(lit(vs.Values[i])); err == nil {
							out[n.Name] = v
						}
					}
				}
			}
		}
	}
	return out
}
