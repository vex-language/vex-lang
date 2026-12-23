package types

import (
	"fmt"
	"strings"

	"github.com/vex-language/vex-lang/compiler/ast"
	"github.com/vex-language/vex-lang/compiler/lexer"
)

// Returns the type inside the optional [t], which [what] unwraps,
// reporting an error if [t] isn't optional.
func (c *checker) unwrapped(t Type, n ast.Node, what string) Type {
	if o, ok := t.(*Optional); ok {
		return o.Elem
	}
	if op := c.chainOps[n]; op != "" && t != Invalid {
		c.errorAt(n, "use "+strings.TrimPrefix(op, "?")+" instead", "%s is only for optional values, but this is %s", op, t)
		return Invalid
	}
	if t != Invalid {
		c.errorAt(n, "it always has a value, so a plain let works", "%s needs an optional value, but this is %s", what, t)
	}
	return Invalid
}

func (c *checker) nilLit(e *ast.NilLit, want Type) Type {
	switch want.(type) {
	case *Optional:
		return want
	case nil:
		c.errorAt(e, "write the type, e.g. let user: User? = nil", "can't tell the type of nil")
		return Invalid
	}
	if want != Invalid {
		c.errorAt(e, fmt.Sprintf("make the type optional: %s?", want), "nil can't be used as %s, which always has a value", want)
	}
	return Invalid
}

// Reports whether [s] always ends by returning, stopping, or jumping out of
// the current loop iteration.
func leaves(s ast.Stmt) bool {
	switch s := s.(type) {
	case *ast.BreakStmt, *ast.ContinueStmt:
		return true
	case *ast.Block:
		return len(s.Stmts) > 0 && leaves(s.Stmts[len(s.Stmts)-1]) || terminates(s)
	case *ast.IfStmt:
		return s.Else != nil && leaves(s.Then) && leaves(s.Else) || terminates(s)
	}
	return terminates(s)
}

func isNil(e ast.Expr) bool {
	_, ok := e.(*ast.NilLit)
	return ok
}

// Checks `x == nil` or `x != nil`.
func (c *checker) nilComparison(e *ast.BinaryExpr) Type {
	value, nilSide := e.X, e.Y
	if isNil(value) {
		value, nilSide = e.Y, e.X
	}
	t := c.expr(value, nil)
	if _, ok := t.(*Optional); ok {
		c.expr(nilSide, t)
		op := "== nil"
		if e.Op == lexer.NotEq {
			op = "!= nil"
		}
		c.warnOuterTest(e, value, "%s "+op)
		return Bool
	}
	c.info.Types[nilSide] = Invalid
	if t != Invalid {
		c.errorAt(e, "", "can't compare %s with nil: only optional values can be nil", t)
	}
	return Bool
}

// Checks `x ?? fallback`: the value inside [x], or [fallback] when it is
// nil. With [want], an interface both convert to, the result has that
// type.
func (c *checker) coalesce(e *ast.BinaryExpr, want Type) Type {
	x := c.expr(e.X, nil)
	o, ok := x.(*Optional)
	if !ok {
		if j, isJump := e.Y.(*ast.JumpExpr); isJump {
			c.jumpExpr(j, x)
		} else {
			c.expr(e.Y, x)
		}
		if x != Invalid {
			c.errorAt(e.X, "it always has a value, so ?? isn't needed", "?? needs an optional on the left, but this is %s", x)
		}
		return x
	}
	if j, ok := e.Y.(*ast.JumpExpr); ok {
		c.jumpExpr(j, o.Elem)
		c.warnOuterDefault(e, x)
		return o.Elem
	}
	y := c.expr(e.Y, o.Elem)
	if y != Invalid {
		c.warnOuterDefault(e, x)
	}
	switch {
	case y == Invalid, assignableType(o.Elem, y):
		return o.Elem
	case Identical(y, o):
		return o
	}
	if i := wantedIface(want); i != nil && assignableType(i, o.Elem) && assignableType(i, y) {
		return i
	}
	c.errorAt(e.Y, conversionHint(o.Elem, y), "the default after ?? must be %s, found %s", o.Elem, y)
	return o.Elem
}

// Returns the type whose members [m] reads: for `x?.name`, the type inside
// the optional.
func (c *checker) recv(m *ast.MemberExpr) Type {
	x := c.expr(m.X, nil)
	o, isOpt := x.(*Optional)
	switch {
	case m.Optional && isOpt:
		return o.Elem
	case m.Optional:
		if x != Invalid {
			c.errorAt(m.Name, "use . instead", "?. is only for optional values, but this is %s", x)
		}
	case isOpt:
		c.errorAt(m.Name, fmt.Sprintf("use ?.%s, or unwrap it first with if let", m.Name.Name),
			"can't read '%s' from a %s: it may be nil", m.Name.Name, x)
		return Invalid
	}
	return x
}

// Reports `T?.name`, which uses ?. on a type rather than an optional value.
func (c *checker) typeChain(m *ast.MemberExpr) bool {
	if !m.Optional || (c.enumRef(m.X) == nil && c.structRef(m.X) == nil && c.genEnumRef(m.X) == nil && c.genStructRef(m.X) == nil) {
		return false
	}
	c.errorAt(m.Name, "use . instead", "?. is only for optional values, not types")
	return true
}

// Returns the type of [e], which reads member [m] whose own type is [t]:
// for `x?.name`, [t] made optional.
func (c *checker) chain(e ast.Expr, m *ast.MemberExpr, t Type) Type {
	return c.optChain(e, m.Optional, t)
}

// Returns the type of [e], whose own type is [t], made optional when
// [optional] marks it as a step of an optional chain.
func (c *checker) optChain(e ast.Expr, optional bool, t Type) Type {
	if !optional || t == Invalid {
		return t
	}
	_, ok := t.(*Optional)
	if !c.addsLevel(e, t) && ok || t == Void {
		c.info.Chains[e] = false
		return t
	}
	c.info.Chains[e] = true
	return &Optional{Elem: t}
}

// Returns the interface [want] asks for, also inside an optional, or nil.
func wantedIface(want Type) *Interface {
	if o, ok := want.(*Optional); ok {
		want = o.Elem
	}
	i, _ := want.(*Interface)
	return i
}

// Returns the `if let` that an assignment through `?.` or `?[ ]` stands
// for, or nil when [s] has neither. `a?.b.c = v` becomes
// `if let t = a { t.b.c = v }`, so [a] is read once and the value is only
// worked out when [a] isn't nil; a second link in the target nests another
// `if let` inside.
func (c *checker) optAssign(s *ast.AssignStmt) *ast.IfStmt {
	var link ast.Expr
	var base ast.Expr
	for e := s.Target; e != nil; {
		switch x := e.(type) {
		case *ast.MemberExpr:
			if x.Optional {
				link, base = x, x.X
			}
			e = x.X
		case *ast.IndexExpr:
			if x.Optional {
				link, base = x, x.X
			}
			e = x.X
		default:
			e = nil
		}
	}
	if link == nil {
		return nil
	}
	op := "?."
	if _, ok := link.(*ast.IndexExpr); ok {
		op = "?[ ]"
	}
	c.chainOps[base] = op
	tmp := &ast.Ident{Span: ast.Span{Start: base.Pos(), End: base.EndOffset()}, Name: "vx__chain"}
	var swap func(e ast.Expr) ast.Expr
	swap = func(e ast.Expr) ast.Expr {
		if e == link {
			switch x := e.(type) {
			case *ast.MemberExpr:
				return &ast.MemberExpr{Span: x.Span, X: tmp, Name: x.Name}
			case *ast.IndexExpr:
				return &ast.IndexExpr{Span: x.Span, X: tmp, Index: x.Index}
			}
		}
		switch x := e.(type) {
		case *ast.MemberExpr:
			return &ast.MemberExpr{Span: x.Span, X: swap(x.X), Name: x.Name, Optional: x.Optional}
		case *ast.IndexExpr:
			return &ast.IndexExpr{Span: x.Span, X: swap(x.X), Index: x.Index, Optional: x.Optional}
		}
		return e
	}
	inner := &ast.AssignStmt{Span: s.Span, Target: swap(s.Target), Op: s.Op, Value: s.Value}
	body := ast.Stmt(inner)
	if next := c.optAssign(inner); next != nil {
		body = next
	}
	return &ast.IfStmt{Span: s.Span, Cond: base, Bind: tmp, Then: &ast.Block{Span: s.Span, Stmts: []ast.Stmt{body}}}
}
