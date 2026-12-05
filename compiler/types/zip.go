package types

import "github.com/vex-language/vex-lang/compiler/ast"

// Checks `zip(a, b)`, the list of pairs of the elements of lists [a] and
// [b], as long as the shorter one. A function named zip takes precedence.
func (c *checker) zipCall(e *ast.CallExpr) Type {
	if len(e.Args) != 2 || e.Trailing != nil || e.Args[0].Name != nil || e.Args[1].Name != nil {
		c.checkArgs(e)
		c.errorAt(e.Fn, "e.g. zip(names, ages)", "zip takes 2 lists")
		return Invalid
	}
	var elems []Type
	call := &Call{Kind: BuiltinCall, Builtin: "zip"}
	for _, a := range e.Args {
		t := c.expr(a.Value, nil)
		l, ok := t.(*List)
		if !ok {
			if t != Invalid {
				c.errorAt(a.Value, "e.g. zip(names, ages)", "zip needs lists, found %s", t)
			}
			return Invalid
		}
		elems = append(elems, l.Elem)
		call.Args = append(call.Args, a.Value)
	}
	c.info.Calls[e] = call
	return &List{Elem: &Record{Positional: elems}}
}
