package codegen

import (
	"fmt"
	"strings"

	"github.com/vex-language/vex-lang/compiler/ast"
	"github.com/vex-language/vex-lang/compiler/types"
)

// Generates `for x in items` over [it], an `Iterable<T>`: it asks for an
// iterator once, then calls its next method until that gives nil.
//
// When [items] is a struct, its `iterator` method is called directly. When
// that method is written `=> S(...)` for a struct S whose `next` keeps no
// reference to `self`, the iterator lives on the stack and `next` is
// called directly, so the loop allocates nothing.
func (g *gen) iterableLoop(s *ast.ForStmt, it *types.Interface) {
	iter := types.IteratorOf(it)
	next := iter.Method("next")
	opt := next.Result.(*types.Optional)
	elem := g.info.Defs[s.Elem]
	itv, o, k := g.temp(), g.temp(), g.temp()
	g.line("{")
	g.ind++
	direct := directIterator(g.info.Types[s.Iter])
	closing := true
	closeCall := func() string { return g.memberCall(iter.Method("close"), iter, itv) + ";" }
	nextCall := func() string { return g.memberCall(next, iter, itv) }
	switch {
	case direct == nil:
		g.line("void *%s = %s;", itv, g.atLine(g.lineOf(s), g.memberCall(it.Method("iterator"), it, g.expr(s.Iter))))
	case g.stackIterator(direct) != nil:
		st := g.stackIterator(direct)
		buf := g.temp()
		g.line("%s %s; void *%s = &%s;", structName(st), buf, itv, buf)
		g.line("%s;", g.atLine(g.lineOf(s), fmt.Sprintf("%s(%s, &%s)", intoName(direct), g.expr(s.Iter), buf)))
		closing = false
		if cf := st.Method("close"); hasBody(cf) {
			closing = true
			closeCall = func() string { return funcName(cf) + "(" + itv + ");" }
		}
		nextFn := st.Method("next")
		nextCall = func() string { return funcName(nextFn) + "(" + itv + ")" }
	default:
		g.line("void *%s = %s;", itv, g.atLine(g.lineOf(s), funcName(direct)+"("+g.expr(s.Iter)+")"))
	}
	g.line("for (int64_t %s = 0;; %s++) {", k, k)
	g.ind++
	g.line("%s = %s;", decl(opt, o), g.atLine(g.lineOf(s), nextCall()))
	g.line("if (!%s) break;", present(opt, o))
	if s.Index != nil {
		g.line("int64_t %s = %s;", g.declare(g.info.Defs[s.Index]), k)
	}
	g.line("%s = %s;", decl(elem.Type, g.declare(elem)), unwrap(opt, o))
	if s.Pattern != nil {
		g.letBind(s.Pattern, g.varName(elem))
	}
	g.ind--
	leave := ""
	if closing {
		leave = closeCall()
	}
	g.loopOf(s.Body).leave = leave
	g.body(s.Body)
	g.line("}")
	if leave != "" {
		g.line("%s", leave)
	}
	g.ind--
	g.line("}")
}

// Returns the `iterator` method of [t] when [t] is a struct that declares
// it, so a loop can call it without going through the interface; nil
// otherwise.
func directIterator(t types.Type) *types.Func {
	s, ok := t.(*types.Struct)
	if !ok || s.Args != nil {
		return nil
	}
	m := s.Method("iterator")
	if m == nil || m.Owner != s || m.Decl == nil || m.Decl.Lazy || m.Static || m.TypeArgs != nil || m.Generates() {
		return nil
	}
	return m
}

// Returns the struct the `iterator` method [m] always makes, when it is
// written `=> S(...)` and S can live on the stack for a loop: it has no
// `init`, lazy fields, fields with `didSet` or type arguments, and its
// `next` keeps no reference to `self`. Returns nil otherwise.
func (g *gen) stackIterator(m *types.Func) *types.Struct {
	if m == nil || m.Decl.ExprBody == nil {
		return nil
	}
	call, ok := m.Decl.ExprBody.(*ast.CallExpr)
	if !ok {
		return nil
	}
	c := g.info.Calls[call]
	if c == nil || c.Kind != types.ConstructorCall || wrapped(c.Struct) != nil {
		return nil
	}
	s := c.Struct
	if s.Args != nil || s.ByValue() || s.Init != nil || len(s.Interfaces) == 0 {
		return nil
	}
	for _, f := range s.Fields {
		// A didSet runs with `self` on each write, so it could keep it.
		if f.ByInit || f.DidSet != nil {
			return nil
		}
	}
	for _, f := range s.Methods {
		if f.Decl != nil && f.Decl.Lazy {
			return nil
		}
	}
	if cf := s.Method("close"); hasBody(cf) && !g.selfStays(cf) {
		return nil
	}
	next := s.Method("next")
	if next == nil || next.Owner != s || next.Decl == nil || next.Async || next.Generates() || !g.selfStays(next) {
		return nil
	}
	return s
}

// Reports whether [f] is a method with a body that does something.
func hasBody(f *types.Func) bool {
	if f == nil || f.Decl == nil {
		return false
	}
	return f.Decl.ExprBody != nil || f.Decl.Body != nil && len(f.Decl.Body.Stmts) > 0
}

// Reports whether the method [f] only reads and writes fields of `self`,
// never passing, storing, returning or capturing `self` itself, or calling
// another method or property on it.
func (g *gen) selfStays(f *types.Func) bool {
	fields := map[*ast.Ident]bool{}
	stays := true
	ast.Inspect(f.Decl, func(n ast.Node) bool {
		if !stays {
			return false
		}
		switch x := n.(type) {
		case *ast.MemberExpr:
			if id, ok := x.X.(*ast.Ident); ok {
				if m := g.info.Members[x]; m != nil && m.Field != nil {
					fields[id] = true
				}
			}
		case *ast.Ident:
			switch u := g.info.Uses[x].(type) {
			case *types.Var:
				if u.Kind == types.SelfVar && !fields[x] {
					stays = false
				}
			case *types.Func:
				if u.Owner != nil && !u.Static {
					stays = false
				}
			case *types.Property:
				stays = false
			}
		case *ast.FuncLit:
			for _, v := range g.info.Captures[x] {
				if v.Kind == types.SelfVar {
					stays = false
				}
			}
		}
		return true
	})
	return stays
}

// Returns the name of the C function that fills a stack iterator for the
// `iterator` method [m].
func intoName(m *types.Func) string { return "into_" + funcName(m) }

// Returns the signature of the C function named by [intoName], which
// fills the struct [s] that [m] would allocate.
func intoSig(m *types.Func, s *types.Struct) string {
	return fmt.Sprintf("void %s(%s, %s *out)", intoName(m), decl(m.Owner, "self"), structName(s))
}

// Writes, after the `iterator` method [f], the function that fills a
// stack iterator in its place, when [stackIterator] allows one.
func (g *gen) iteratorInto(f *types.Func) {
	s := g.stackIterator(directIterator(f.Owner))
	if s == nil || directIterator(f.Owner) != f {
		return
	}
	call := f.Decl.ExprBody.(*ast.CallExpr)
	c := g.info.Calls[call]
	g.enter(g.b)
	if self := g.info.Selves[f.Decl]; self != nil {
		g.self = self
		g.vals[self] = "self"
	}
	g.rng = newRanges(g.info, f.Decl.ExprBody)
	g.result, g.throws, g.tries, g.frames = f.Result, f.Throws, nil, nil
	g.line("")
	g.line("VX_PFN %s {", intoSig(f, s))
	g.ind++
	g.enterFrame(traceName(f))
	fill := g.orderedBy(c.Args, sourceRank(call, c.Args), func(cs []string) string {
		var b strings.Builder
		b.WriteString("({ out->vx_t = &desc_" + structIdent(s) + "; ")
		for i, fd := range s.Fields {
			fmt.Fprintf(&b, "out->f_%s = %s; ", fd.Name, cs[i])
		}
		for i, v := range g.debugArgs(c) {
			fmt.Fprintf(&b, "out->f_%s = %s; ", s.DebugFields[i].Name, v)
		}
		b.WriteString("})")
		return b.String()
	})
	g.line("%s;", fill)
	g.ind--
	g.line("}")
}
