package codegen

import (
	"github.com/vex-language/vex-lang/compiler/ast"
	"github.com/vex-language/vex-lang/compiler/types"
)

// The escape state of a function's parameters, as worked out by
// [gen.paramsOnlyCalled].
type paramEscape struct {
	// Set while the function's body is being looked at, so a call that
	// reaches it again, directly or through other functions, counts as
	// one that keeps the closure.
	busy bool

	// For each parameter, whether the function only calls it, or passes
	// it on to calls that only call it, and never keeps it.
	called []bool
}

// Returns the function [c] calls when it is a direct call of a function
// whose whole body is compiled with the code in [from] and runs while the
// call does: not through an interface or a function value, not async, a
// generator, extern, exported, variadic, lazy or an accessor, and not in
// another package. Returns nil otherwise.
func knownCallee(c *types.Call, from *types.Module) *types.Func {
	switch c.Kind {
	case types.FuncCall, types.StaticCall, types.MethodCall:
	default:
		return nil
	}
	f := c.Func
	if f == nil || f.Decl == nil || from == nil || funcModule(f) == nil || !types.SamePackage(funcModule(f), from) {
		return nil
	}
	d := f.Decl
	if d.Body == nil && d.ExprBody == nil {
		return nil
	}
	if d.Extern || d.Export || d.Variadic || d.Lazy || d.Async || d.Accessor != ast.Method {
		return nil
	}
	if f.Async || f.Iface != nil || f.PerType || f.Member != nil || f.Generates() || f.Streams() {
		return nil
	}
	// Generic methods, and methods of generic types, are left alone.
	if len(f.TypeArgs) > 0 && (f.Owner != nil || f.Enum != nil || f.Recv != nil) || f.Owner != nil && f.Owner.Args != nil || f.Enum != nil && f.Enum.Args != nil {
		return nil
	}
	return f
}

// Reports whether the function [f] only calls its parameter [i] and never
// keeps it, so a closure passed there may have its environment on the
// caller's stack. Recursion through [f] counts as keeping it.
func (g *gen) paramOnlyCalled(f *types.Func, i int) bool {
	called := g.paramsOnlyCalled(f)
	return i < len(called) && called[i]
}

// Returns, for each parameter of [f], whether [f] only calls it; see
// [gen.paramOnlyCalled].
func (g *gen) paramsOnlyCalled(f *types.Func) []bool {
	if e := g.escapes[f]; e != nil {
		if e.busy {
			return nil
		}
		return e.called
	}
	e := &paramEscape{busy: true}
	g.escapes[f] = e
	called := make([]bool, len(f.Params))
	var body ast.Node = f.Decl.Body
	if f.Decl.ExprBody != nil {
		body = f.Decl.ExprBody
	}
	for i, p := range f.Decl.Params {
		if i >= len(f.Params) {
			break
		}
		if _, ok := f.Params[i].Type.(*types.FuncType); !ok {
			continue
		}
		if v := g.info.Defs[p.Name]; v != nil && v.Kind == types.ParamVar {
			called[i] = g.onlyCalled(v, body, funcModule(f))
		}
	}
	e.busy, e.called = false, called
	return called
}

// Reports whether every use of the function-typed variable [v] in [body],
// code of module [mod], calls it or passes it to a parameter that only
// calls it: a function argument of a built-in member listed in
// [callingMembers], or a parameter for which [gen.paramOnlyCalled] holds.
// A closure that captures [v], and any use in a `defer` or an `await`,
// counts as keeping it.
func (g *gen) onlyCalled(v *types.Var, body ast.Node, mod *types.Module) bool {
	if v.Captured || v.Mutable {
		return false
	}
	if ft, ok := v.Type.(*types.FuncType); !ok || ft.Async {
		return false
	}
	isV := func(x ast.Expr) bool {
		id, ok := x.(*ast.Ident)
		return ok && g.info.Uses[id] == v
	}
	allowed := map[*ast.Ident]bool{}
	ok := true
	ast.Inspect(body, func(n ast.Node) bool {
		if !ok {
			return false
		}
		switch n := n.(type) {
		case *ast.DeferStmt, *ast.AwaitExpr, *ast.YieldStmt:
			if g.mentions(n, v) {
				ok = false
			}
			return false
		case *ast.CallExpr:
			c := g.info.Calls[n]
			if c == nil {
				break
			}
			switch {
			case c.Kind == types.ValueCall:
				if isV(c.Callee) {
					if g.info.Spawns[n] {
						ok = false
						return false
					}
					allowed[c.Callee.(*ast.Ident)] = true
				}
			case c.Kind == types.MemberBuiltinCall:
				for _, i := range g.callingArgs(c) {
					if isV(c.Args[i]) {
						allowed[c.Args[i].(*ast.Ident)] = true
					}
				}
			default:
				if g.info.Spawns[n] {
					break
				}
				f := knownCallee(c, mod)
				if f == nil {
					break
				}
				for i, a := range c.Args {
					if isV(a) && g.paramOnlyCalled(f, i) {
						allowed[a.(*ast.Ident)] = true
					}
				}
			}
		case *ast.Ident:
			switch u := g.info.Uses[n].(type) {
			case *types.Var:
				if u == v && !allowed[n] || u.Narrows == v {
					ok = false
				}
			}
		}
		return true
	})
	return ok
}

// Reports whether [n] names the variable [v].
func (g *gen) mentions(n ast.Node, v *types.Var) bool {
	found := false
	ast.Inspect(n, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok {
			if u, ok := g.info.Uses[id].(*types.Var); ok && (u == v || u.Narrows == v) {
				found = true
			}
		}
		return !found
	})
	return found
}

// Returns the positions of the arguments of [c], a built-in member call,
// that the member only calls and never keeps.
func (g *gen) callingArgs(c *types.Call) []int {
	kind := ""
	switch g.info.Types[c.Recv].(type) {
	case *types.List:
		kind = "list"
	case *types.Map:
		kind = "map"
	}
	var out []int
	for _, i := range callingMembers[kind][c.Builtin] {
		if i < len(c.Args) {
			out = append(out, i)
		}
	}
	return out
}

// Adds to [g.stackLits] the closures written as arguments of [c], a call
// of a user function, at parameters the function only calls, and reports
// whether there are any. [from] is the module of the calling code.
func (g *gen) markCallLits(e *ast.CallExpr, c *types.Call, from *types.Module) bool {
	if g.info.Spawns[e] {
		return false
	}
	f := knownCallee(c, from)
	if f == nil {
		return false
	}
	found := false
	for i, a := range c.Args {
		if lit, ok := a.(*ast.FuncLit); ok && !lit.Async && g.paramOnlyCalled(f, i) {
			g.stackLits[lit] = true
			found = true
		}
	}
	return found
}

// Adds to [g.stackLits] the closures that `let` statements in [n] keep in
// a local that is only called or passed to parameters that only call it.
// [n] is code of [d], a function of module [mod]. Its own lets count only
// when [direct] is set; those of the closures and local functions in it
// count unless they are async or generators.
func (g *gen) markLocalLits(d *ast.FuncDecl, n ast.Node, direct bool, mod *types.Module) {
	switch n := n.(type) {
	case *ast.FuncLit:
		direct = !n.Async
	case *ast.FuncDecl:
		if n != d {
			direct = !n.Async && !yields(n)
		}
	case *ast.CallExpr:
		// A trailing block is the body of a closure among the arguments.
		if c := g.info.Calls[n]; c != nil && n.Trailing != nil {
			for _, a := range c.Args {
				if lit, ok := a.(*ast.FuncLit); ok && lit.Body == n.Trailing {
					eachChild(n, func(x ast.Node) {
						g.markLocalLits(d, x, direct && x != n.Trailing || !lit.Async && x == n.Trailing, mod)
					})
					return
				}
			}
		}
	case *ast.LetStmt:
		lit, ok := n.Value.(*ast.FuncLit)
		if direct && ok && !lit.Async && n.Name != nil && !n.Mutable {
			if v := g.info.Defs[n.Name]; v != nil && v.Kind == types.LocalVar && g.onlyCalled(v, d, mod) {
				g.stackLits[lit] = true
			}
		}
	}
	eachChild(n, func(x ast.Node) { g.markLocalLits(d, x, direct, mod) })
}

// Calls [f] for each node directly inside [n].
func eachChild(n ast.Node, f func(ast.Node)) {
	ast.Inspect(n, func(x ast.Node) bool {
		if x == n {
			return true
		}
		f(x)
		return false
	})
}

// Reports whether [n] holds a `yield`.
func yields(n ast.Node) bool {
	found := false
	ast.Inspect(n, func(n ast.Node) bool {
		if _, ok := n.(*ast.YieldStmt); ok {
			found = true
		}
		return !found
	})
	return found
}
