package codegen

import (
	"fmt"
	"strings"

	"github.com/vex-language/vex-lang/compiler/ast"
	"github.com/vex-language/vex-lang/compiler/types"
)

// Reports whether [e] is a call of the built-in [name], and returns it.
func (g *gen) builtinCallOf(e ast.Expr, name string) *types.Call {
	call, ok := e.(*ast.CallExpr)
	if !ok {
		return nil
	}
	c := g.info.Calls[call]
	if c == nil || c.Builtin != name || (c.Kind != types.BuiltinCall && c.Kind != types.MemberBuiltinCall) {
		return nil
	}
	return c
}

// Generates `for (i, x) in xs.enumerated()` and `for (a, b) in zip(xs, ys)`
// over lists without building the list of pairs, and reports whether [s]
// is one of them. Like a loop over a list, it visits the elements there
// were at the start.
func (g *gen) pairLoop(s *ast.ForStmt) bool {
	var lists []ast.Expr
	if c := g.builtinCallOf(s.Iter, "enumerated"); c != nil && c.Kind == types.MemberBuiltinCall {
		if _, ok := g.info.Types[c.Recv].(*types.List); !ok {
			return false
		}
		lists = []ast.Expr{c.Recv}
	} else if c := g.builtinCallOf(s.Iter, "zip"); c != nil && c.Kind == types.BuiltinCall {
		lists = c.Args
	} else {
		return false
	}
	elem := g.info.Defs[s.Elem]
	i := g.temp()
	g.line("{")
	g.ind++
	var ns, parts, leaves []string
	for _, l := range lists {
		list, n, data, capacity := g.temp(), g.temp(), g.temp(), g.temp()
		et := g.info.Types[l].(*types.List).Elem
		g.line("vx_list *%s = %s;", list, g.expr(l))
		g.line("%s", shareList(list, ctype(et), n, data, capacity))
		ns = append(ns, n)
		parts = append(parts, data)
		leaves = append(leaves, doneList(list, data, capacity))
	}
	count := ns[len(ns)-1]
	if len(ns) == 2 {
		count = g.temp()
		g.line("int64_t %s = %s < %s ? %s : %s;", count, ns[0], ns[1], ns[0], ns[1])
	}
	g.line("for (int64_t %s = 0; %s < %s; %s++) {", i, i, count, i)
	g.ind++
	if s.Index != nil {
		g.line("int64_t %s = %s;", g.declare(g.info.Defs[s.Index]), i)
	}
	var inits []string
	if len(lists) == 1 {
		inits = []string{".p0 = " + i, ".p1 = " + parts[0] + "[" + i + "]"}
	} else {
		for k, d := range parts {
			inits = append(inits, fmt.Sprintf(".p%d = %s[%s]", k, d, i))
		}
	}
	g.line("%s = (%s){%s};", decl(elem.Type, g.declare(elem)), ctype(elem.Type), strings.Join(inits, ", "))
	if s.Pattern != nil {
		g.letBind(s.Pattern, g.varName(elem))
	}
	g.ind--
	leave := strings.Join(leaves, " ")
	g.loopOf(s.Body).leave = leave
	g.body(s.Body)
	g.line("}")
	g.line("%s", leave)
	g.ind--
	g.line("}")
	return true
}

// Generates `for c in s` and `for c in s.chars()` over the characters of a
// string, which are slices of it, and reports whether [s] is one of them.
func (g *gen) charsLoop(s *ast.ForStmt) bool {
	iter := s.Iter
	if c := g.builtinCallOf(iter, "chars"); c != nil && c.Kind == types.MemberBuiltinCall && g.info.Types[c.Recv] == types.String {
		iter = c.Recv
	} else if g.info.Types[iter] != types.String {
		return false
	}
	elem := g.info.Defs[s.Elem]
	str, i, k, w := g.temp(), g.temp(), g.temp(), g.temp()
	g.line("{")
	g.ind++
	g.line("vx_str %s = %s;", str, g.expr(iter))
	g.line("int64_t %s = 0;", k)
	g.line("for (int64_t %s = 0, %s; %s < %s.len; %s += %s, %s++) {", i, w, i, str, i, w, k)
	g.ind++
	g.line("%s = vx_utf8_width(%s, %s);", w, str, i)
	if s.Index != nil {
		g.line("int64_t %s = %s;", g.declare(g.info.Defs[s.Index]), k)
	}
	g.line("%s = (vx_str){%s.ptr + %s, %s};", decl(elem.Type, g.declare(elem)), str, i, w)
	if s.Pattern != nil {
		g.letBind(s.Pattern, g.varName(elem))
	}
	g.ind--
	g.body(s.Body)
	g.line("}")
	g.ind--
	g.line("}")
	return true
}

// Returns C code for the list of pairs `xs.enumerated()` gives.
func (g *gen) enumeratedList(pair types.Type, elem types.Type, xs string) string {
	list, out, n, i := g.temp(), g.temp(), g.temp(), g.temp()
	item := fmt.Sprintf("((%s){.p0 = %s, .p1 = ((%s *)%s->data)[%s]})", ctype(pair), i, ctype(elem), list, i)
	return fmt.Sprintf("({ vx_list *%s = %s; int64_t %s = %s->len; vx_list *%s = %s; for (int64_t %s = 0; %s < %s; %s++) %s; %s; })",
		list, xs, n, list, out, newList(pair, "0", n, "NULL"), i, i, n, i, push(pair, out, item), out)
}

// Returns C code for the list of pairs `zip(xs, ys)` gives.
func (g *gen) zippedList(pair types.Type, a, b types.Type, xs, ys string) string {
	la, lb, out, n, i := g.temp(), g.temp(), g.temp(), g.temp(), g.temp()
	item := fmt.Sprintf("((%s){.p0 = ((%s *)%s->data)[%s], .p1 = ((%s *)%s->data)[%s]})", ctype(pair), ctype(a), la, i, ctype(b), lb, i)
	return fmt.Sprintf("({ vx_list *%s = %s; vx_list *%s = %s; int64_t %s = %s->len < %s->len ? %s->len : %s->len; vx_list *%s = %s; for (int64_t %s = 0; %s < %s; %s++) %s; %s; })",
		la, xs, lb, ys, n, la, lb, la, lb, out, newList(pair, "0", n, "NULL"), i, i, n, i, push(pair, out, item), out)
}
