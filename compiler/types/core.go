package types

import (
	"github.com/vex-language/vex-lang/compiler/ast"
	"github.com/vex-language/vex-lang/compiler/modules"
)

// The name under which every file imports the core module. It can't be
// written in code, so the module's names are only reached unqualified.
const coreKey = "\x00core"

// The names the core module gives every file.
var coreNames = map[string]bool{"Iterable": true, "Iterator": true, "Fields": true, "SourceLocation": true, "TaskScope": true}

// Reports whether [name], written alone, means the core module's
// declaration: nothing in scope here declares it.
func (c *checker) fromCore(name string) bool {
	if !coreNames[name] || c.imports[coreKey] == nil {
		return false
	}
	if _, ok := c.env[name]; ok {
		return false
	}
	return c.structs[name] == nil && c.enums[name] == nil && c.interfaces[name] == nil &&
		c.genStructs[name] == nil && c.genEnums[name] == nil && c.genIfaces[name] == nil &&
		c.aliases[name] == nil && c.handles[name] == nil
}

// Reports whether [i] is an instance of the core module's interface
// called [name], such as `Iterable<int>`.
func coreIface(i *Interface, name string) bool {
	return i.Base == name && i.Module != nil && i.Module.Path == "vex:"+modules.CoreName
}

// Returns the `Iterable<T>` that a value of type [t] can be looped over
// as, or nil.
func (c *checker) iterableOf(t Type) *Interface {
	for _, f := range c.recvForms(t) {
		if i, ok := f.(*Interface); ok && coreIface(i, "Iterable") {
			c.ifaceMembers(i)
			return i
		}
	}
	return nil
}

// Returns the `Iterable<T>` that a list of type [l] can be used as, and
// records the struct that wraps it.
func (c *checker) listIterable(l *List) *Interface {
	core := c.rootUnit.imports[coreKey]
	if core == nil || l.Elem == Invalid || hasTypeParam(l.Elem) {
		return nil
	}
	gi, gs := core.genIfaces["Iterable"], core.genStructs["ListIterable"]
	if gi == nil || gs == nil {
		return nil
	}
	i := c.instIface(gi, []Type{l.Elem}, nil)
	if i == nil {
		return nil
	}
	if c.info.ListIterables[i] == nil {
		s := c.instStruct(gs, []Type{l.Elem}, nil)
		if s == nil {
			return nil
		}
		c.info.ListIterables[i] = s
	}
	return i
}

// Returns the hint for [e]: a list of the elements of [hint] when it is
// an `Iterable` and [e] a list literal, so `[]` takes its element type
// from an Iterable<int> too.
func listHint(e ast.Expr, hint Type) Type {
	if _, ok := e.(*ast.ListLit); ok {
		if i, ok := hint.(*Interface); ok && coreIface(i, "Iterable") && !i.abstract && len(i.Args) == 1 {
			return &List{Elem: i.Args[0]}
		}
	}
	return hint
}

// Reports whether [got], a list, converts to [want], the `Iterable` of
// its elements.
func (c *checker) listAsIterable(want, got Type) bool {
	i, ok := want.(*Interface)
	if !ok || !coreIface(i, "Iterable") || i.abstract || len(i.Args) != 1 {
		return false
	}
	l, ok := got.(*List)
	return ok && Identical(l.Elem, i.Args[0]) && c.listIterable(l) == i
}

// Learns the type parameters that appear only in the interfaces other
// type parameters require, such as U in `fn first<T: Iterable<U>, U>(xs: T)`,
// from the interfaces their bound types implement. A list bound to a type
// parameter that requires an Iterable is used as one, so the instance
// sees the same members whatever iterable it is called with.
func (c *checker) inferFromConstraints(b *binding) {
	for range b.params {
		changed := false
		for _, p := range b.params {
			t := b.types[p]
			if t == nil || t == Invalid {
				continue
			}
			for _, i := range p.Ifaces {
				if l, ok := t.(*List); ok && coreIface(i, "Iterable") && len(i.Args) == 1 {
					if it := c.listIterable(l); it != nil {
						b.unify(i.Args[0], l.Elem)
						if Identical(b.subst(i.Args[0]), l.Elem) {
							b.types[p], t, changed = it, it, true
						}
					}
				}
				if !i.abstract || i.generic == nil {
					continue
				}
				for _, j := range c.recvForms(t) {
					if j, ok := j.(*Interface); ok && j.generic == i.generic && !j.abstract && len(j.Args) == len(i.Args) {
						before := len(b.types)
						for k := range i.Args {
							b.unify(i.Args[k], j.Args[k])
						}
						changed = changed || len(b.types) != before
						break
					}
				}
			}
		}
		if !changed {
			return
		}
	}
}

// Returns the `Iterator<T>` that the iterator method of [it], an
// `Iterable<T>`, returns.
func IteratorOf(it *Interface) *Interface {
	return it.Method("iterator").Result.(*Interface)
}

// Reports whether [body] has a yield statement of its own, outside the
// closures and local functions inside it.
func hasYield(body *ast.Block) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		switch n.(type) {
		case *ast.YieldStmt:
			found = true
		case *ast.FuncLit, *ast.FuncDecl:
			return false
		}
		return !found
	})
	return found
}
