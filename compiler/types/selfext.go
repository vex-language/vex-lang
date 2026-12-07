package types

import "github.com/vex-language/vex-lang/compiler/ast"

// Reports whether the body of [fd] names `Self`.
func bodyUsesSelf(fd *ast.FuncDecl) bool {
	found := false
	visit := func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.NamedType:
			found = found || n.Name == "Self" && n.Module == ""
		case *ast.Ident:
			found = found || n.Name == "Self" && n.Module == ""
		}
		return !found
	}
	if fd.Body != nil {
		ast.Inspect(fd.Body, visit)
	}
	if fd.ExprBody != nil {
		ast.Inspect(fd.ExprBody, visit)
	}
	return found
}

// Declares [f], a method added to [i] whose body uses `Self`, the type of
// the value it is called on. Each implementing type gets a copy of it as
// its own method, so `Self` is that type; a call on an interface value
// runs the copy for the value's type.
func (c *checker) perTypeMethod(i *Interface, f *Func) {
	md := f.Decl
	switch {
	case len(md.TypeParams) > 0:
		c.errorAt(md.TypeParams[0], "write it without type parameters, or without Self", "a method added to an interface can't use Self and have its own type parameters")
		return
	case usesSelf(md):
		c.errorAt(md.Name, "use the interface's name in the signature, and Self only in the body", "a method added to an interface can use Self only in its body")
		return
	case md.Async:
		c.errorAt(md.Name, "remove async, or Self", "an async method added to an interface can't use Self")
		return
	}
	f.PerType = true
	c.signature(f)
	i.Exts = append(i.Exts, f)
	c.info.FuncOf[md] = f
	c.info.Funcs = append(c.info.Funcs, f)
}

// Marks [m], a default declared by an interface, as per-type when its
// body uses `Self`, as for [perTypeMethod]. Its signature can't use Self:
// such requirements have no default.
func (c *checker) perTypeDefault(m *Func) {
	if !bodyUsesSelf(m.Decl) {
		return
	}
	if m.Async {
		c.errorAt(m.Decl.Name, "remove async, or Self", "an async default can't use Self")
	}
	m.PerType = true
}

// Returns the copy of the per-type method [f] for type [t], creating it
// on first use, or [f] itself when [t] is an interface, a type parameter
// or the generic form of a type, whose calls pick the copy at run time or
// in each instance.
func (c *checker) perTypeCopy(t Type, f *Func) *Func {
	var owner *Struct
	var enum *Enum
	switch t := t.(type) {
	case *Struct:
		if t.abstract || t == c.info.Error {
			return f
		}
		owner = t
	case *Enum:
		if t.abstract {
			return f
		}
		enum = t
	default:
		return f
	}
	if cp := f.copies[t]; cp != nil {
		return cp
	}
	if f.copies == nil {
		f.copies = map[Type]*Func{}
	}
	md := ast.Clone(f.Decl)
	c.callerDefaults(md)
	cp := &Func{Name: f.Name, Module: f.Module, Decl: md, Owner: owner, Enum: enum, Ext: f.Ext, copied: true}
	f.copies[t] = cp
	f.Copies = append(f.Copies, cp)
	c.units[md] = c.units[f.Decl]
	c.info.FuncOf[md] = cp
	c.info.Funcs = append(c.info.Funcs, cp)
	env := ownerEnv(cp)
	if i := f.Iface; i != nil && i.generic != nil {
		for n, p := range c.ifaceParams(i.generic) {
			env[p.Name] = i.Args[n]
		}
	}
	c.withEnv(env, func() { c.signature(cp) })
	c.jobs = append(c.jobs, func() {
		c.withEnv(env, func() {
			c.paramDefaults(cp)
			c.funcBody(cp)
		})
	})
	return cp
}

// Returns the copy for [t] of [m], a method of [t], when [m] is a
// per-type default, so a call on a value of known type runs it directly.
func (c *checker) ownCopy(t Type, m *Func) *Func {
	if !m.PerType || m.Iface == nil {
		return m
	}
	return c.perTypeCopy(t, m)
}
