package types

import "github.com/vex-language/vex-lang/compiler/ast"

// Checks `freeze(x)`, which freezes [x] when it is a list, map or set, or
// an optional holding one, and gives it back. It takes a value of any
// type, so generic code can freeze a `T`. A declaration named freeze takes
// precedence.
func (c *checker) freezeCall(e *ast.CallExpr) Type {
	if len(e.Args) != 1 || e.Trailing != nil || e.Args[0].Name != nil {
		c.checkArgs(e)
		c.errorAt(e.Fn, "e.g. freeze(items)", "freeze takes 1 value")
		return Invalid
	}
	x := e.Args[0].Value
	t := c.expr(x, nil)
	if t == Void {
		c.errorAt(x, "", "%s has no value", c.valueless(x))
		return Invalid
	}
	c.info.Calls[e] = &Call{Kind: BuiltinCall, Builtin: "freeze", Args: []ast.Expr{x}}
	return t
}
