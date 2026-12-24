package types

import "github.com/vex-language/vex-lang/compiler/ast"

// A weak reference to a value of [Elem], `Weak<T>`: it gives the value back
// while something else keeps it, and doesn't keep it itself.
type Weak struct {
	Elem Type
}

// Returns the type as written: `Weak<Node>`.
func (w *Weak) String() string { return "Weak<" + w.Elem.String() + ">" }

// Reports whether `Weak` names the built-in type, as no declaration of the
// program takes the name.
func (c *checker) builtinWeak() bool {
	const name = "Weak"
	return c.structs[name] == nil && c.genStructs[name] == nil && c.enums[name] == nil && c.genEnums[name] == nil && c.interfaces[name] == nil && c.genIfaces[name] == nil && c.handles[name] == nil && c.aliases[name] == nil
}

// Returns the type written as `Weak<T>` at [at].
func (c *checker) weakType(at ast.Node, args []ast.TypeExpr) Type {
	if len(args) != 1 {
		c.errorAt(at, "write Weak<Node>", "Weak takes 1 type argument, found %d", len(args))
		return Invalid
	}
	elem := c.resolveType(args[0])
	if elem == Invalid || !c.weakTarget(args[0], elem) {
		return Invalid
	}
	return &Weak{Elem: elem}
}

// Reports whether a weak reference can hold a [t], reporting why not at
// [at]. A struct held this way is a reference, never passed by value.
func (c *checker) weakTarget(at ast.Node, t Type) bool {
	const hint = "Weak holds a struct, list, map, set or Bytes, which is one object that others refer to"
	switch t := t.(type) {
	case *Struct:
		switch {
		case t.Underlying() != nil:
			c.errorAt(at, hint, "Weak can't hold %s, an extension type, which is the value it wraps", t)
		case t.Decl != nil && (t.Decl.Extern || t.Decl.Union):
			c.errorAt(at, hint, "Weak can't hold %s, a C struct", t)
		default:
			if c.weakHeld == nil {
				c.weakHeld = map[*Struct]bool{}
			}
			c.weakHeld[t] = true
			return true
		}
	case *List, *Map, *Set:
		return true
	case *Optional:
		c.errorAt(at, "write Weak<"+t.Elem.String()+">; get() already returns nil once the value is gone", "Weak can't hold an optional")
	case *Interface:
		c.errorAt(at, hint, "Weak can't hold an interface value yet, such as %s", t)
	case *FuncType:
		c.errorAt(at, hint, "Weak can't hold a function yet")
	case *TypeParam:
		c.errorAt(at, "name the type: Weak<Node>", "Weak can't hold the type parameter %s yet", t)
	default:
		if t == Bytes {
			return true
		}
		c.errorAt(at, hint, "Weak can't hold %s", t)
	}
	return false
}

// Checks `Weak(value)`, which makes a weak reference to the value.
func (c *checker) newWeak(e *ast.CallExpr, want Type) Type {
	call := &Call{Kind: BuiltinCall, Builtin: "Weak"}
	c.info.Calls[e] = call
	if len(e.Args) != 1 || e.Trailing != nil || e.Args[0].Name != nil {
		c.checkArgs(e)
		c.errorAt(e.Fn, "write Weak(node)", "Weak takes one value without a label")
		return Invalid
	}
	var weak *Weak
	if len(e.TypeArgs) > 0 {
		t := c.weakType(e.Fn, e.TypeArgs)
		if t == Invalid {
			c.checkArgs(e)
			return Invalid
		}
		weak = t.(*Weak)
	} else if w, ok := want.(*Weak); ok {
		weak = w
	}
	arg := e.Args[0].Value
	call.Args = []ast.Expr{arg}
	if weak != nil {
		c.assignable(weak.Elem, c.expr(arg, weak.Elem), arg, "argument")
		return weak
	}
	t := c.expr(arg, nil)
	if t == Invalid || !c.weakTarget(arg, t) {
		return Invalid
	}
	return &Weak{Elem: t}
}
