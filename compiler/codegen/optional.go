package codegen

import (
	"fmt"
	"sort"

	"github.com/vex-language/vex-lang/compiler/ast"
	"github.com/vex-language/vex-lang/compiler/lexer"
	"github.com/vex-language/vex-lang/compiler/types"
)

// Reports whether optionals of [o] are a pointer that is NULL for nil,
// rather than a struct with a flag. Struct and enum values are pointers
// that are never NULL; an extension type goes by the value it wraps.
func nullable(o *types.Optional) bool {
	if u := wrapped(o.Elem); u != nil {
		if _, ok := u.(*types.Optional); ok {
			return false
		}
		return nullable(&types.Optional{Elem: u})
	}
	switch t := o.Elem.(type) {
	case *types.Struct:
		return !t.ByValue()
	case *types.Enum:
		return true
	}
	return false
}

// Returns how many optionals wrap [t].
func optDepth(t types.Type) (n int) {
	for o, ok := t.(*types.Optional); ok; o, ok = o.Elem.(*types.Optional) {
		n++
	}
	return n
}

// Returns C code testing whether the optional [x] of type [o] holds a value.
func present(o *types.Optional, x string) string {
	if nullable(o) {
		return "((" + x + ") != NULL)"
	}
	return "((" + x + ").has)"
}

// Returns C code giving the value inside the non-nil optional [x].
func unwrap(o *types.Optional, x string) string {
	if nullable(o) {
		return x
	}
	return "(" + x + ").v"
}

// Returns C code giving [x] wrapped in an optional of type [o].
func wrapOpt(o *types.Optional, x string) string {
	if nullable(o) {
		return "(" + x + ")"
	}
	return fmt.Sprintf("((%s){true, %s})", ctype(o), x)
}

// Returns the optional type of [e], which the checker gave it.
func (g *gen) optOf(e ast.Expr) *types.Optional {
	return g.info.Types[e].(*types.Optional)
}

// Finds every optional type the program uses, so each gets a C struct.
func (g *gen) collectOptionals() {
	seen := map[types.Type]bool{}
	var visit func(t types.Type)
	visit = func(t types.Type) {
		if t == nil || seen[t] {
			return
		}
		seen[t] = true
		switch t := t.(type) {
		case *types.Optional:
			if !nullable(t) {
				g.opts[ctype(t)] = t
			}
			visit(t.Elem)
		case *types.List:
			visit(t.Elem)
		case *types.Set:
			visit(t.Elem)
		case *types.Future:
			visit(t.Elem)
		case *types.Record:
			g.recs[ctype(t)] = t
			for _, f := range t.FieldTypes() {
				visit(f)
			}
		case *types.Map:
			visit(t.Key)
			visit(t.Value)
		case *types.FuncType:
			for _, p := range t.Params {
				visit(p)
			}
			visit(t.Result)
		case *types.Struct:
			for _, f := range t.Fields {
				visit(f.Type)
			}
		case *types.Enum:
			for _, cs := range t.Cases {
				for _, f := range cs.Fields {
					visit(f.Type)
				}
			}
		}
	}
	for _, t := range g.info.Types {
		visit(t)
	}
	for _, o := range g.info.Wraps {
		visit(o)
	}
	for _, t := range g.info.Converts {
		visit(t)
	}
	for _, v := range g.info.Defs {
		visit(v.Type)
	}
	for _, f := range g.info.Funcs {
		for _, p := range f.Params {
			visit(p.Type)
		}
		visit(f.Result)
	}
	for _, s := range g.info.Structs {
		visit(s)
	}
	for _, e := range g.info.Enums {
		visit(e)
	}
	// Generators and loops call interface methods that no expression names.
	for _, i := range g.info.Interfaces {
		for _, m := range i.Methods {
			if !m.InTable() {
				continue
			}
			for _, p := range m.Params {
				visit(p.Type)
			}
			visit(m.Result)
		}
	}
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// Writes `if let`: the bound name exists only inside the first block.
func (g *gen) ifLet(s *ast.IfStmt) {
	tmp := g.temp()
	g.line("{")
	g.ind++
	o := g.optOf(s.Cond)
	g.line("%s = %s;", decl(o, tmp), g.expr(s.Cond))
	g.line("if (%s) {", present(o, tmp))
	v := g.info.Defs[s.Bind]
	g.ind++
	g.line("%s = %s;", decl(v.Type, g.declare(v)), unwrap(o, tmp))
	g.ind--
	g.body(s.Then)
	switch e := s.Else.(type) {
	case *ast.IfStmt:
		g.line("} else {")
		g.ind++
		g.ifStmt(e)
		g.ind--
	case *ast.Block:
		g.line("} else {")
		g.body(e)
	}
	g.line("}")
	g.ind--
	g.line("}")
}

func (g *gen) nilTest(k lexer.Kind, x ast.Expr) string {
	if k == lexer.Eq {
		return "(!" + present(g.optOf(x), g.expr(x)) + ")"
	}
	return present(g.optOf(x), g.expr(x))
}

// Returns `x ?? fallback`; the fallback runs only when [x] is nil.
func (g *gen) coalesce(e *ast.BinaryExpr) string {
	tmp := g.temp()
	o := g.optOf(e.X)
	x := fmt.Sprintf("%s = %s;", decl(o, tmp), g.expr(e.X))
	value := unwrap(o, tmp)
	// `x ?? y` with an optional y keeps x's optional whole; on a T?? with a
	// T? default, the result is the T? inside.
	if types.Identical(g.info.Types[e], o) {
		value = tmp
	}
	fallback := ""
	if j, ok := e.Y.(*ast.JumpExpr); ok {
		fallback = g.jumpExpr(j, g.info.Types[e])
	} else {
		fallback = g.expr(e.Y)
	}
	if _, ok := g.info.Types[e].(*types.Interface); ok {
		value, fallback = "(void *)"+value, "(void *)("+fallback+")"
	}
	return fmt.Sprintf("({ %s %s ? %s : %s; })", x, present(o, tmp), value, fallback)
}

// Returns an optional chain such as `x?.name`, `x?.greet()` or `xs?[i]`:
// nil when the receiver is nil, otherwise the member, wrapped in an optional if [wrap].
func (g *gen) chain(e ast.Expr, wrap bool) string {
	var x ast.Expr
	switch e := e.(type) {
	case *ast.MemberExpr:
		x = e.X
	case *ast.CallExpr:
		x = e.Fn.(*ast.MemberExpr).X
	case *ast.IndexExpr:
		x = e.X
	}
	opt := g.info.Types[x].(*types.Optional)
	tmp := g.temp()
	recv := g.expr(x)
	t := g.info.Types[e]

	// Generate the member as if the receiver were the value inside, and an
	// index as giving the element itself.
	g.recvs[x], g.chaining[e], g.info.Types[x] = unwrap(opt, tmp), true, opt.Elem
	if _, index := e.(*ast.IndexExpr); index && wrap {
		g.info.Types[e] = t.(*types.Optional).Elem
	}
	inner := g.expr(e)
	delete(g.recvs, x)
	delete(g.chaining, e)
	g.info.Types[x], g.info.Types[e] = opt, t

	head := fmt.Sprintf("%s = %s;", decl(opt, tmp), recv)
	if t == types.Void {
		return fmt.Sprintf("({ %s if %s %s; })", head, present(opt, tmp), inner)
	}
	if wrap {
		inner = wrapOpt(t.(*types.Optional), inner)
	}
	return fmt.Sprintf("({ %s %s ? %s : (%s){0}; })", head, present(opt, tmp), inner, ctype(t))
}

// Returns the type of the C code [g.expr] produces for [e], which is an
// optional when the value is wrapped in one.
func (g *gen) typeOf(e ast.Expr) types.Type {
	if o := g.info.Wraps[e]; o != nil {
		return o
	}
	if t := g.info.Converts[e]; t != nil {
		return t
	}
	return g.info.Types[e]
}

// Generates `while let name = value { ... }`, which stops at nil.
func (g *gen) whileLet(s *ast.WhileStmt) {
	tmp := g.temp()
	g.line("for (;;) {")
	g.ind++
	o := g.optOf(s.Cond)
	g.line("%s = %s;", decl(o, tmp), g.expr(s.Cond))
	g.line("if (!%s) break;", present(o, tmp))
	v := g.info.Defs[s.Bind]
	g.line("%s = %s;", decl(v.Type, g.declare(v)), unwrap(o, tmp))
	g.ind--
	g.body(s.Body)
	g.line("}")
}
