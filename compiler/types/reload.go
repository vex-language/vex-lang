package types

import "github.com/vex-language/vex-lang/compiler/ast"

// Checks a call of `vex:runtime/reload`: `shapeOf<T>()`, `snapshot(x)`
// or `restore<T>(bytes)`. They work on any type, so they are built in
// rather than declared in the module.
func (c *checker) reloadCall(e *ast.CallExpr, id *ast.Ident, want Type) Type {
	name := id.Name
	full := id.Module + "." + name
	call := &Call{Kind: BuiltinCall, Builtin: "reload." + name}
	c.info.Calls[e] = call
	var arg Type
	if len(e.TypeArgs) > 1 {
		c.errorAt(e.TypeArgs[1], "", "%s takes one type argument", full)
	}
	if len(e.TypeArgs) > 0 {
		if arg = c.resolveType(e.TypeArgs[0]); arg == Invalid {
			c.checkArgs(e)
			return Invalid
		}
	}
	oneArg := len(e.Args) == 1 && e.Args[0].Name == nil && e.Trailing == nil
	switch name {
	case "shapeOf":
		if len(e.Args) > 0 || e.Trailing != nil || arg == nil {
			c.checkArgs(e)
			c.errorAt(e.Fn, "write "+full+"<User>()", "%s takes a type argument and no arguments", full)
			return Invalid
		}
		call.TypeArg = arg
		return Int
	case "snapshot":
		if !oneArg {
			c.checkArgs(e)
			c.errorAt(e.Fn, "write "+full+"(state)", "%s takes one value", full)
			return Invalid
		}
		x := e.Args[0].Value
		t := c.expr(x, arg)
		if t == Invalid {
			return Invalid
		}
		if t == Void {
			c.errorAt(x, "", "%s has no value", c.valueless(x))
			return Invalid
		}
		if arg != nil && !assignableType(arg, t) {
			c.errorAt(x, "", "%s needs %s, found %s", full, arg, t)
			return Invalid
		}
		if arg == nil {
			arg = t
		}
		call.Args = []ast.Expr{x}
		call.TypeArg = arg
		return &Optional{Elem: Bytes}
	case "restore":
		if !oneArg {
			c.checkArgs(e)
			c.errorAt(e.Fn, "write "+full+"<User>(bytes)", "%s takes the Bytes a snapshot gave", full)
			return Invalid
		}
		x := e.Args[0].Value
		if t := c.expr(x, Bytes); t != Bytes && t != Invalid {
			c.errorAt(x, "", "%s needs Bytes, found %s", full, t)
			return Invalid
		}
		if arg == nil && want != nil && want != Invalid {
			// A declared `T?` may arrive as the T it holds.
			arg = want
			if o, ok := want.(*Optional); ok {
				arg = o.Elem
			}
		}
		switch arg.(type) {
		case nil:
			c.errorAt(e.Fn, "write "+full+"<User>(bytes)", "%s needs the type to restore", full)
			return Invalid
		case *Optional:
			var at ast.Node = e.Fn
			if len(e.TypeArgs) > 0 {
				at = e.TypeArgs[0]
			}
			c.errorAt(at, "wrap the value, e.g. in a record, to tell nil from a failed restore", "%s gives nil when the bytes don't fit, so the type can't be optional itself", full)
			return Invalid
		}
		call.Args = []ast.Expr{x}
		call.TypeArg = arg
		return &Optional{Elem: arg}
	}
	c.checkArgs(e)
	c.errorAt(id, "it has shapeOf, snapshot and restore", "%s has no '%s'", c.imported(id.Module), name)
	return Invalid
}
