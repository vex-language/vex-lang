package types

import (
	"fmt"

	"github.com/vex-language/vex-lang/compiler/ast"
	"github.com/vex-language/vex-lang/compiler/diag"
)

// An `export` line: a module whose public names another module exports
// as its own.
type export struct {
	mod  *Module
	decl *ast.Import
	file *diag.File
}

// Reports whether [ex] passes on [name], given its `show` or `hide` list.
func (ex *export) passes(name string) bool { return passes(ex.decl, name) }

// Reports whether the import or export [d] gives [name], given its
// `show` or `hide` list.
func passes(d *ast.Import, name string) bool {
	if len(d.Show) > 0 {
		for _, id := range d.Show {
			if id.Name == name {
				return true
			}
		}
		return false
	}
	for _, id := range d.Hide {
		if id.Name == name {
			return false
		}
	}
	return true
}

// Reports whether [m] is [t] or exports it, directly or through modules
// it exports.
func (m *Module) reaches(t *Module) bool {
	seen := map[*Module]bool{}
	var walk func(*Module) bool
	walk = func(x *Module) bool {
		if x == t {
			return true
		}
		if seen[x] {
			return false
		}
		seen[x] = true
		for _, ex := range x.exports {
			if walk(ex.mod) {
				return true
			}
		}
		return false
	}
	return walk(m)
}

// A public top-level name of a module, with what it names.
type pubName struct {
	name string
	obj  any
	add  func(dst *tables)
}

// Returns the public top-level names declared in or exported by [t], in
// the tables of [t]; internal ones stay in their package.
func (t *tables) pubNames() []pubName {
	var out []pubName
	for n, x := range t.structs {
		if x.Decl != nil && x.Decl.Pub && !x.Decl.Internal {
			out = append(out, pubName{n, x, func(d *tables) { d.structs[n] = x }})
		}
	}
	for n, x := range t.enums {
		if x.Decl != nil && x.Decl.Pub && !x.Decl.Internal {
			out = append(out, pubName{n, x, func(d *tables) { d.enums[n] = x }})
		}
	}
	for n, x := range t.funcs {
		if x.Decl != nil && x.Decl.Pub && !x.Decl.Internal {
			out = append(out, pubName{n, x, func(d *tables) { d.funcs[n] = x }})
		}
	}
	for n, x := range t.interfaces {
		if x.Decl != nil && x.Decl.Pub && !x.Decl.Internal {
			out = append(out, pubName{n, x, func(d *tables) { d.interfaces[n] = x }})
		}
	}
	for n, x := range t.genFuncs {
		if x.decl.Pub && !x.decl.Internal {
			out = append(out, pubName{n, x, func(d *tables) { d.genFuncs[n] = x }})
		}
	}
	for n, x := range t.genStructs {
		if x.decl.Pub && !x.decl.Internal {
			out = append(out, pubName{n, x, func(d *tables) { d.genStructs[n] = x }})
		}
	}
	for n, x := range t.genEnums {
		if x.decl.Pub && !x.decl.Internal {
			out = append(out, pubName{n, x, func(d *tables) { d.genEnums[n] = x }})
		}
	}
	for n, x := range t.genIfaces {
		if x.decl.Pub && !x.decl.Internal {
			out = append(out, pubName{n, x, func(d *tables) { d.genIfaces[n] = x }})
		}
	}
	for n, x := range t.handles {
		if x.Decl != nil && x.Decl.Pub && !x.Decl.Internal {
			out = append(out, pubName{n, x, func(d *tables) { d.handles[n] = x }})
		}
	}
	for n, x := range t.consts {
		if x.Decl != nil && x.Decl.Pub && !x.Decl.Internal {
			out = append(out, pubName{n, x, func(d *tables) { d.consts[n] = x }})
		}
	}
	for n, x := range t.aliases {
		if x.decl.Pub && !x.decl.Internal {
			out = append(out, pubName{n, x, func(d *tables) { d.aliases[n] = x }})
		}
	}
	return out
}

// Returns what [name] names among the top-level names of [t], or nil.
func (t *tables) lookupName(name string) any {
	switch {
	case t.structs[name] != nil && t.structs[name].Decl != nil:
		return t.structs[name]
	case t.enums[name] != nil:
		return t.enums[name]
	case t.funcs[name] != nil:
		return t.funcs[name]
	case t.interfaces[name] != nil:
		return t.interfaces[name]
	case t.genFuncs[name] != nil:
		return t.genFuncs[name]
	case t.genStructs[name] != nil:
		return t.genStructs[name]
	case t.genEnums[name] != nil:
		return t.genEnums[name]
	case t.genIfaces[name] != nil:
		return t.genIfaces[name]
	case t.handles[name] != nil:
		return t.handles[name]
	case t.consts[name] != nil:
		return t.consts[name]
	case t.aliases[name] != nil:
		return t.aliases[name]
	}
	return nil
}

// Returns the names of the top-level declarations of each module.
func (c *checker) ownNames() map[*Module]map[string]bool {
	out := map[*Module]map[string]bool{}
	for _, d := range c.decls {
		u := c.units[d]
		if u == nil {
			continue
		}
		var id *ast.Ident
		switch d := d.(type) {
		case *ast.FuncDecl:
			id = d.Name
		case *ast.StructDecl:
			id = d.Name
		case *ast.EnumDecl:
			id = d.Name
		case *ast.InterfaceDecl:
			id = d.Name
		case *ast.ExternTypeDecl:
			id = d.Name
		case *ast.TypeAliasDecl:
			id = d.Name
		case *ast.ConstDecl:
			id = d.Name
		}
		if id == nil {
			continue
		}
		if out[u.mod] == nil {
			out[u.mod] = map[string]bool{}
		}
		out[u.mod][id.Name] = true
	}
	return out
}

// Adds the public names of the modules each module exports to its own
// names, through chains of exports, so `ui.View` names the `View` that a
// module of `ui` declares. The names keep their identity: the same struct
// is reached through every module that exports it.
//
// It runs once the types are declared and again once functions and
// constants are; [final] reports clashes and unknown names in `show` and
// `hide` lists, at the export.
func (c *checker) reexport(final bool) {
	own := c.ownNames()
	saved := c.file
	defer func() { c.file = saved }()
	for changed := true; changed; {
		changed = false
		for _, m := range c.info.Modules {
			for _, ex := range m.exports {
				for _, p := range ex.mod.pubNames() {
					if !ex.passes(p.name) {
						continue
					}
					cur := m.lookupName(p.name)
					if cur == p.obj {
						continue
					}
					if final && (own[m][p.name] || cur != nil) {
						c.file = ex.file
						if own[m][p.name] {
							c.errorAt(ex.decl, fmt.Sprintf("add hide %s to the export, or rename one", p.name), "'%s' from %s clashes with the '%s' declared in this module", p.name, ex.mod, p.name)
						} else if o := m.exportedFrom[p.name]; o != nil {
							c.errorAt(ex.decl, fmt.Sprintf("add hide %s to one of the exports, or rename one", p.name), "'%s' from %s clashes with the '%s' exported from %s", p.name, ex.mod, p.name, o.mod)
						}
						continue
					}
					if own[m][p.name] || cur != nil {
						continue
					}
					p.add(&m.tables)
					if m.exportedFrom == nil {
						m.exportedFrom = map[string]*export{}
					}
					m.exportedFrom[p.name] = ex
					changed = true
				}
			}
		}
	}
	if !final {
		return
	}
	c.showExported()
	for _, m := range c.info.Modules {
		for _, ex := range m.exports {
			for _, id := range append(append([]*ast.Ident{}, ex.decl.Show...), ex.decl.Hide...) {
				if ex.mod.lookupName(id.Name) == nil || !isPub(ex.mod.lookupName(id.Name)) {
					c.file = ex.file
					c.errorAt(id, didYouMean(id.Name, ex.mod.publicNames()), "%s has no public '%s'", ex.mod, id.Name)
				}
			}
		}
	}
}

// Records, for each name a package's public module exports from one of
// its lib/src modules, that code outside the package sees it under the
// public module.
func (c *checker) showExported() {
	for _, r := range c.info.Modules {
		if !r.pkgRoot {
			continue
		}
		for name, ex := range r.exportedFrom {
			d := ex.mod
			for seen := map[*Module]bool{}; d.exportedFrom[name] != nil && !seen[d]; {
				seen[d] = true
				d = d.exportedFrom[name].mod
			}
			if d.private && d.pkg == r.pkg {
				if d.shownIn == nil {
					d.shownIn = map[string]*Module{}
				}
				d.shownIn[name] = r
			}
		}
	}
}

// Reports whether a top-level name found by [tables.lookupName] is public.
func isPub(obj any) bool {
	pub, internal := declFlags(obj)
	return pub && !internal
}

// Returns whether a top-level name found by [tables.lookupName] is marked
// pub, and whether it is internal.
func declFlags(obj any) (pub, internal bool) {
	switch x := obj.(type) {
	case *Struct:
		if x.Decl != nil {
			return x.Decl.Pub, x.Decl.Internal
		}
	case *Enum:
		if x.Decl != nil {
			return x.Decl.Pub, x.Decl.Internal
		}
	case *Func:
		if x.Decl != nil {
			return x.Decl.Pub, x.Decl.Internal
		}
	case *Interface:
		if x.Decl != nil {
			return x.Decl.Pub, x.Decl.Internal
		}
	case *genericFunc:
		return x.decl.Pub, x.decl.Internal
	case *genericStruct:
		return x.decl.Pub, x.decl.Internal
	case *genericEnum:
		return x.decl.Pub, x.decl.Internal
	case *genericIface:
		return x.decl.Pub, x.decl.Internal
	case *Handle:
		if x.Decl != nil {
			return x.Decl.Pub, x.Decl.Internal
		}
	case *Const:
		if x.Decl != nil {
			return x.Decl.Pub, x.Decl.Internal
		}
	case *typeAlias:
		return x.decl.Pub, x.decl.Internal
	}
	return false, false
}
