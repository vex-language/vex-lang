package types

import "github.com/vex-language/vex-lang/compiler/ast"

// Warns at each use of a `@deprecated` declaration from a module other
// than the one that declares it, as Dart does.
func (c *checker) warnDeprecated() {
	saved := c.unit
	defer func() {
		if saved != nil {
			c.setUnit(saved)
		}
	}()
	for _, d := range c.decls {
		if u := c.units[d]; u != nil {
			c.deprecatedUses(d, u)
		}
	}
	// Instances of generic code, and members that extensions in other
	// modules add, are checked through their own copies.
	for _, f := range c.info.Funcs {
		if u := c.units[f.Decl]; u != nil && f.Decl != nil {
			c.deprecatedUses(f.Decl, u)
		}
	}
}

// Warns at the uses of deprecated declarations of other modules inside
// [root], which belongs to unit [u].
func (c *checker) deprecatedUses(root ast.Node, u *unit) {
	c.setUnit(u)
	setters := map[*ast.MemberExpr]bool{}
	ast.Inspect(root, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncDecl:
			if n != root && c.units[n] != nil && c.units[n] != u {
				return false
			}
		case *ast.AssignStmt:
			if m, ok := n.Target.(*ast.MemberExpr); ok {
				setters[m] = true
			}
		case *ast.NamedType:
			if n.Module != "" {
				if m := u.imports[n.Module]; m != nil {
					c.deprecatedUse(n, n.Name, typeDeprecation(m, n.Name), m)
				}
			}
		case *ast.Ident:
			switch obj := c.info.Uses[n].(type) {
			case *Func:
				c.deprecatedUse(n, obj.Name, obj.Decl.Deprecated, funcModule(obj))
			case *Const:
				c.deprecatedUse(n, obj.Name, obj.Decl.Deprecated, constModule(obj))
			}
		case *ast.CallExpr:
			call := c.info.Calls[n]
			if call == nil {
				break
			}
			at := calleeName(n.Fn)
			switch {
			case call.Func != nil && call.Func.Decl != nil:
				c.deprecatedUse(at, call.Func.Name, call.Func.Decl.Deprecated, funcModule(call.Func))
			case call.Struct != nil && call.Struct.Decl != nil:
				c.deprecatedUse(at, call.Struct.Name, call.Struct.Decl.Deprecated, call.Struct.Module)
			case call.Case != nil && call.Case.Decl != nil:
				c.deprecatedUse(at, call.Case.Name, call.Case.Decl.Deprecated, call.Case.Enum.Module)
			}
		case *ast.MemberExpr:
			if cs := c.info.CaseValues[n]; cs != nil && cs.Decl != nil {
				c.deprecatedUse(n.Name, cs.Name, cs.Decl.Deprecated, cs.Enum.Module)
			}
			m := c.info.Members[n]
			if m == nil {
				break
			}
			switch {
			case m.Field != nil && m.Field.Decl != nil && m.Field.Owner != nil:
				c.deprecatedUse(n.Name, m.Field.Name, m.Field.Decl.Deprecated, m.Field.Owner.Module)
			case m.Const != nil:
				c.deprecatedUse(n.Name, m.Const.Name, m.Const.Decl.Deprecated, constModule(m.Const))
			case m.Property != nil:
				f := m.Property.Get
				if setters[n] && m.Property.Set != nil || f == nil {
					f = m.Property.Set
				}
				if f != nil && f.Decl != nil {
					c.deprecatedUse(n.Name, f.Name, f.Decl.Deprecated, funcModule(f))
				}
			}
		case ast.Pattern:
			if cs := c.info.PatternCases[n]; cs != nil && cs.Decl != nil {
				c.deprecatedUse(n, cs.Name, cs.Decl.Deprecated, cs.Enum.Module)
			}
		}
		return true
	})
}

// Warns at [at] about [name] when [dep] is set and [mod], the module that
// declares it, isn't the one being checked.
func (c *checker) deprecatedUse(at ast.Node, name string, dep *ast.Deprecation, mod *Module) {
	if dep == nil || mod == nil || mod == c.mod {
		return
	}
	if dep.Message == "" {
		c.warnAt(at, "", "'%s' is deprecated", name)
		return
	}
	c.warnAt(at, "", "'%s' is deprecated: %s", name, dep.Message)
}

// Returns the name a call underlines: the method or function name.
func calleeName(fn ast.Expr) ast.Node {
	switch fn := fn.(type) {
	case *ast.MemberExpr:
		return fn.Name
	case *ast.TypeArgsExpr:
		return calleeName(fn.X)
	}
	return fn
}

// Returns the module that declares [f]: the extension's for a member an
// extension adds, otherwise its owner's.
func funcModule(f *Func) *Module {
	switch {
	case f.Ext != nil:
		return f.Ext
	case f.Module != nil:
		return f.Module
	case f.Owner != nil:
		return f.Owner.Module
	case f.Enum != nil:
		return f.Enum.Module
	case f.Iface != nil:
		return f.Iface.Module
	}
	return nil
}

// Returns the module that declares constant [k].
func constModule(k *Const) *Module {
	switch {
	case k.Module != nil:
		return k.Module
	case k.Owner != nil:
		return k.Owner.Module
	case k.Enum != nil:
		return k.Enum.Module
	}
	return nil
}

// Returns the deprecation of the type called [name] in module [m], or nil.
func typeDeprecation(m *Module, name string) *ast.Deprecation {
	switch {
	case m.structs[name] != nil && m.structs[name].Decl != nil:
		return m.structs[name].Decl.Deprecated
	case m.enums[name] != nil && m.enums[name].Decl != nil:
		return m.enums[name].Decl.Deprecated
	case m.interfaces[name] != nil && m.interfaces[name].Decl != nil:
		return m.interfaces[name].Decl.Deprecated
	case m.genStructs[name] != nil:
		return m.genStructs[name].decl.Deprecated
	case m.genEnums[name] != nil:
		return m.genEnums[name].decl.Deprecated
	case m.genIfaces[name] != nil:
		return m.genIfaces[name].decl.Deprecated
	case m.handles[name] != nil && m.handles[name].Decl != nil:
		return m.handles[name].Decl.Deprecated
	case m.aliases[name] != nil:
		return m.aliases[name].decl.Deprecated
	}
	return nil
}
