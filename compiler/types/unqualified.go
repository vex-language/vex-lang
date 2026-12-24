package types

import (
	"fmt"
	"path"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/vex-language/vex-lang/compiler/ast"
	"github.com/vex-language/vex-lang/compiler/diag"
	"github.com/vex-language/vex-lang/compiler/modules"
)

// Reports whether [name] is a built-in or core name, which written alone
// always means the language's own declaration, never an imported one.
func builtinName(name string) bool {
	switch name {
	case "hash", "Channel", "Weak", "Set", "Future", "Pointer", "Bytes", "AnyHashable", "Range", "Type":
		return true
	}
	return IsBuiltinName(name) || asyncBuiltins[name] || coreNames[name] || streamName(name) || cNumbers[name] != ""
}

// Names of built-in and core types that a type declared by a module
// hides in that module.
var hideableBuiltins = map[string]bool{
	"Set": true, "Bytes": true, "Channel": true, "Weak": true, "Future": true, "Pointer": true, "AnyHashable": true,
	"Range": true, "Type": true, "Stream": true, "StreamController": true, "Identity": true,
}

// Warns at each type this module declares that hides a built-in type of
// the same name.
func (c *checker) warnHiddenBuiltins(d ast.Decl) {
	if strings.HasPrefix(c.mod.Path, "vex:") {
		return
	}
	name, what := typeDeclName(d)
	if name == nil || !hideableBuiltins[name.Name] && !coreNames[name.Name] {
		return
	}
	c.warnAt(name, fmt.Sprintf("rename it to use the built-in %s, which this module can't reach while it is hidden", name.Name),
		"%s %s hides the built-in %s in this module", what, name.Name, name.Name)
}

// Reports whether [name], written alone, always means a built-in or core
// declaration, so no import can give it.
func BuiltinName(name string) bool { return builtinName(name) }

// Reports whether module [m] declares [name] itself, in any of its files,
// or exports it.
func (c *checker) ownDeclares(m *Module, name string) bool {
	if c.own == nil {
		c.own = c.ownNames()
	}
	return c.own[m][name] || m.lookupName(name) != nil
}

// Reports whether [name], written alone here, means something other than
// an imported name: a type parameter or a declaration of this module and,
// as a value when [value], a local, or a member of the enclosing type.
func (c *checker) declaredHere(name string, value bool) bool {
	if _, ok := c.env[name]; ok {
		return true
	}
	if c.ownDeclares(c.mod, name) {
		return true
	}
	if !value {
		return false
	}
	if name == "self" || c.lookupVar(name) != nil || c.ownConst(name) != nil {
		return true
	}
	if s := c.ownStruct(); s != nil && (s.Field(name) != nil || s.Method(name) != nil || s.Property(name) != nil) {
		return true
	}
	if e := c.ownEnum(); e != nil && (e.Method(name) != nil || e.Property(name) != nil || e.Case(name) != nil) {
		return true
	}
	if c.fn != nil && c.fn.Iface != nil {
		if _, m := ifaceMethod(c.fn.Iface, name); m != nil {
			return true
		}
	}
	if c.self != nil {
		if i, ok := c.self.Type.(*Interface); ok {
			if _, m := ifaceMethod(i, name); m != nil || ifaceProperty(i, name) != nil {
				return true
			}
		}
	}
	return c.selfMember(name)
}

// Returns the key of the import through which [name], written alone at
// [at], means a public name of an imported module, or "" when it means
// something else here or nothing. Imports renamed with `as` give no
// names alone. When imports give different declarations, it reports the
// clash at [at] and picks the first, so the use is checked once.
func (c *checker) importedName(at ast.Node, name string, value bool) string {
	u := c.unit
	if u == nil || len(u.decls) == 0 || builtinName(name) || c.declaredHere(name, value) {
		return ""
	}
	hits := c.importsGiving(u, name)
	if len(hits) == 0 {
		return ""
	}
	var mods, written []string
	seen := map[any]bool{}
	for _, h := range hits {
		if !seen[h.obj] {
			seen[h.obj] = true
			mods = append(mods, h.mod.String())
			if !modules.Nameless(h.key) {
				written = append(written, h.key+"."+name)
			}
		}
	}
	if len(mods) > 1 {
		hint := fmt.Sprintf("hide %s in one of the imports", name)
		if len(written) > 0 {
			hint = fmt.Sprintf("write %s, or %s", orList(written), hint)
		}
		c.clash(at, hint, "'%s' is ambiguous: it comes from %s", name, andList(mods))
	}
	if u.used != nil {
		u.used[hits[0].key] = true
	}
	return hits[0].key
}

// A declaration that an import without `as` gives by its name alone.
type importHit struct {
	key string
	mod *Module
	obj any
}

// Returns the public declarations called [name] that the imports of [u]
// without `as` give, sorted by import key.
func (c *checker) importsGiving(u *unit, name string) []importHit {
	var hits []importHit
	for key, d := range u.decls {
		m := u.imports[key]
		if d.As != nil || m == nil || !passes(d, name) {
			continue
		}
		obj := m.lookupName(name)
		if obj == nil {
			continue
		}
		if pub, internal := declFlags(obj); !pub || internal && !samePackage(m, u.mod) {
			continue
		}
		hits = append(hits, importHit{key, m, obj})
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].key < hits[j].key })
	return hits
}

// Warns at each type a module declares that hides a type an import gives
// by the same name, in any file of the module, generic or not.
func (c *checker) warnHiddenImports() {
	files := map[*Module][]*unit{}
	for _, u := range c.files {
		if len(u.decls) > 0 {
			files[u.mod] = append(files[u.mod], u)
		}
	}
	for _, d := range c.decls {
		u := c.units[d]
		name, what := typeDeclName(d)
		if u == nil || name == nil || files[u.mod] == nil || strings.HasPrefix(u.mod.Path, "vex:") || builtinName(name.Name) {
			continue
		}
		var mods, written []string
		found := map[any]bool{}
		for _, fu := range files[u.mod] {
			for _, h := range c.importsGiving(fu, name.Name) {
				if !typeObject(h.obj) || found[h.obj] {
					continue
				}
				found[h.obj] = true
				mods = append(mods, h.mod.String())
				if !modules.Nameless(h.key) {
					written = append(written, h.key+"."+name.Name)
				}
			}
		}
		if len(mods) == 0 {
			continue
		}
		hint := fmt.Sprintf("rename it to use the imported %s", name.Name)
		if len(written) > 0 {
			hint = fmt.Sprintf("rename it, or write %s for the imported one", orList(written))
		}
		back := c.enter(d)
		c.warnAt(name, hint, "%s %s hides %s from %s in this module", what, name.Name, name.Name, andList(mods))
		back()
	}
}

// Returns the name of type declaration [d] and what kind it is, or nil.
func typeDeclName(d ast.Decl) (*ast.Ident, string) {
	switch d := d.(type) {
	case *ast.StructDecl:
		return d.Name, kindName(d)
	case *ast.EnumDecl:
		return d.Name, "enum"
	case *ast.InterfaceDecl:
		return d.Name, "interface"
	case *ast.TypeAliasDecl:
		return d.Name, "typedef"
	case *ast.ExternTypeDecl:
		return d.Name, "extern type"
	}
	return nil, ""
}

// Reports whether [obj], a declaration of a module, is a type.
func typeObject(obj any) bool {
	switch obj.(type) {
	case *Func, *genericFunc, *Const:
		return false
	}
	return true
}

// Returns the hint for an unknown [name] that an import renamed with
// `as` gives, such as `write u.twice` after `import "util" as u`, or ""
// when no such import gives it.
func (c *checker) renamedHint(name string) string {
	u := c.unit
	if u == nil {
		return ""
	}
	var keys []string
	for key, d := range u.decls {
		m := u.imports[key]
		if d.As == nil || m == nil || !passes(d, name) {
			continue
		}
		if obj := m.lookupName(name); obj != nil {
			if pub, internal := declFlags(obj); pub && (!internal || samePackage(m, c.mod)) {
				keys = append(keys, key)
			}
		}
	}
	if len(keys) == 0 {
		return ""
	}
	sort.Strings(keys)
	return fmt.Sprintf("write %s.%s: names of a renamed import need the prefix", keys[0], name)
}

// Returns [hint], or the hint of [renamedHint] for [name] when an import
// renamed with `as` gives it.
func (c *checker) orRenamed(name, hint string) string {
	if h := c.renamedHint(name); h != "" {
		return h
	}
	return hint
}

// Records an error about two imports giving one name. It is kept apart
// from the other errors, which speculative checks discard, since the use
// is resolved, and so not checked again, the first time it is seen.
func (c *checker) clash(n ast.Node, hint, format string, args ...any) {
	start, end := n.Pos().Offset, n.EndOffset()
	length := 1
	if end > start && end <= len(c.file.Src) {
		length = utf8.RuneCountInString(c.file.Src[start:end])
	}
	c.clashes = append(c.clashes, diag.Diagnostic{File: c.file, Pos: n.Pos(), Len: length, Message: fmt.Sprintf(format, args...), Hint: hint})
}

// Joins [items] as `a and b` or `a, b and c`.
func andList(items []string) string { return joinList(items, "and") }

// Joins [items] as `a or b` or `a, b or c`.
func orList(items []string) string { return joinList(items, "or") }

func joinList(items []string, last string) string {
	if len(items) < 2 {
		return strings.Join(items, "")
	}
	return strings.Join(items[:len(items)-1], ", ") + " " + last + " " + items[len(items)-1]
}

// Turns the name [id], when it means a name of an imported module, into
// that module's name, as if written `mod.name`.
func (c *checker) qualifyIdent(id *ast.Ident) {
	if id.Module == "" {
		if key := c.importedName(id, id.Name, true); key != "" {
			id.Module = key
		}
	}
}

// Qualifies the name that [e] starts with, as `Color` in `Color.error`
// or `Box` in `Box<int>.empty()`, when it is a name of an imported
// module.
func (c *checker) qualifyHead(e ast.Expr) {
	for {
		switch x := e.(type) {
		case *ast.Ident:
			c.qualifyIdent(x)
			return
		case *ast.MemberExpr:
			e = x.X
		case *ast.CallExpr:
			e = x.Fn
		case *ast.TypeArgsExpr:
			e = x.X
		default:
			return
		}
	}
}

// Turns the type name [te], when it means a type of the core module or
// of an imported module, into that module's name.
func (c *checker) qualifyType(te *ast.NamedType) {
	if te.Module != "" {
		return
	}
	if c.fromCore(te.Name) {
		te.Module = coreKey
		return
	}
	if key := c.importedName(te, te.Name, false); key != "" {
		te.Module = key
	}
}

// Reports names written through an import's name that its `show` or
// `hide` list leaves out, such as `ui.Inspector` after
// `import "package:ui" hide Inspector`.
func (c *checker) checkNarrowed(tree *ast.File, u *unit) {
	narrowed := false
	for _, d := range u.decls {
		narrowed = narrowed || len(d.Show) > 0 || len(d.Hide) > 0
	}
	if !narrowed {
		return
	}
	saved := c.file
	c.file = u.file
	defer func() { c.file = saved }()
	check := func(n ast.Node, key, name string) {
		if d := u.decls[key]; d != nil && !passes(d, name) {
			list := "hide"
			if len(d.Show) > 0 {
				list = "show"
			}
			c.errorAt(n, fmt.Sprintf("change the import's %s list to use it", list), "the import of %s leaves out '%s'", d.Path, name)
		}
	}
	ast.Inspect(tree, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.Ident:
			if n.Module != "" {
				check(n, n.Module, n.Name)
			}
		case *ast.NamedType:
			if n.Module != "" {
				check(n, n.Module, n.Name)
			}
		}
		return true
	})
}

// Reports names in the `show` and `hide` lists of imports that aren't
// public names of the imported module.
func (c *checker) checkImportLists() {
	saved := c.file
	defer func() { c.file = saved }()
	for _, u := range c.files {
		for key, d := range u.decls {
			m := u.imports[key]
			if m == nil {
				continue
			}
			for _, id := range append(append([]*ast.Ident{}, d.Show...), d.Hide...) {
				if obj := m.lookupName(id.Name); obj == nil || !isPub(obj) {
					c.file = u.file
					c.errorAt(id, didYouMean(id.Name, m.publicNames()), "%s has no public '%s'", m, id.Name)
				}
			}
		}
	}
}

// Returns the import of the current file that gives its names only
// unprefixed and whose path ends in [name] followed by what can't go in
// a name, as `"my-lib"` for `my` in `my-lib.parse()`, or nil.
func (c *checker) namelessPrefix(name string) *ast.Import {
	if c.unit == nil {
		return nil
	}
	for key, d := range c.unit.decls {
		if d.As != nil || !modules.Nameless(key) {
			continue
		}
		last := path.Base(d.Path)
		if strings.HasPrefix(last, name) && len(last) > len(name) && !identByte(last[len(name)]) {
			return d
		}
	}
	return nil
}

func identByte(b byte) bool {
	return b == '_' || '0' <= b && b <= '9' || 'a' <= b && b <= 'z' || 'A' <= b && b <= 'Z'
}

// Returns the hint for an error about [name], written alone, when it
// means a type of this module that hides a type an import gives, and
// [fits] reports that the imported one would have been right, or "".
func (c *checker) hiddenImportHint(name string, fits func(obj any) bool) string {
	u := c.unit
	if u == nil || len(u.decls) == 0 || c.mod == nil {
		return ""
	}
	own := c.mod.lookupName(name)
	what := typeKind(own)
	if what == "" {
		return ""
	}
	for _, h := range c.importsGiving(u, name) {
		if h.obj == own || !typeObject(h.obj) || !fits(h.obj) {
			continue
		}
		if modules.Nameless(h.key) {
			return fmt.Sprintf("%s %s in this module hides %s from %s; rename it to use the imported one", what, name, name, h.mod)
		}
		return fmt.Sprintf("%s %s in this module hides %s from %s; write %s.%s for the imported one", what, name, name, h.mod, h.key, name)
	}
	return ""
}

// Returns [hint], or the hint of [hiddenImportHint] for [name] when it
// gives one.
func (c *checker) orHidden(name string, fits func(obj any) bool, hint string) string {
	if h := c.hiddenImportHint(name, fits); h != "" {
		return h
	}
	return hint
}

// Returns the kind of the type declaration [obj], such as "struct", or ""
// when it is not a type.
func typeKind(obj any) string {
	switch x := obj.(type) {
	case *Struct:
		if x.Decl != nil {
			return kindName(x.Decl)
		}
	case *genericStruct:
		return kindName(x.decl)
	case *Enum, *genericEnum:
		return "enum"
	case *Interface, *genericIface:
		return "interface"
	case *typeAlias:
		return "typedef"
	case *Handle:
		return "extern type"
	}
	return ""
}

// Returns the type parameters of the type declaration [obj], or nil.
func typeParamsOf(obj any) []*TypeParam {
	switch x := obj.(type) {
	case *genericStruct:
		return x.params
	case *genericEnum:
		return x.params
	case *genericIface:
		return x.params
	case *typeAlias:
		return x.params
	}
	return nil
}

// Reports whether the type declaration [obj] is generic.
func isGenericType(obj any) bool { return len(typeParamsOf(obj)) > 0 }

// Reports whether the type declaration [obj] is not generic.
func notGenericType(obj any) bool { return !isGenericType(obj) }

// Returns a check that a type declaration takes [n] type arguments.
func takesTypeArgs(n int) func(obj any) bool {
	return func(obj any) bool {
		ps := typeParamsOf(obj)
		return n >= requiredParams(ps) && n <= len(ps)
	}
}

// Returns a check that a struct declaration has a field called [name].
func hasField(name string) func(obj any) bool {
	return func(obj any) bool {
		var d *ast.StructDecl
		switch x := obj.(type) {
		case *Struct:
			d = x.Decl
		case *genericStruct:
			d = x.decl
		}
		if d == nil {
			return false
		}
		for _, f := range d.Fields {
			if f.Name.Name == name {
				return true
			}
		}
		return false
	}
}

// Returns a check that an enum declaration has a case called [name].
func hasCase(name string) func(obj any) bool {
	return func(obj any) bool {
		var d *ast.EnumDecl
		switch x := obj.(type) {
		case *Enum:
			d = x.Decl
		case *genericEnum:
			d = x.decl
		}
		if d == nil {
			return false
		}
		for _, cs := range d.Cases {
			if cs.Name.Name == name {
				return true
			}
		}
		return false
	}
}

// Returns [hint], or the hint of [hiddenImportHint] for the type [te]
// when it is written without a module prefix.
func (c *checker) hiddenTypeHint(te *ast.NamedType, fits func(obj any) bool, hint string) string {
	if te.Module != "" {
		return hint
	}
	return c.orHidden(te.Name, fits, hint)
}

// Returns the hint of [hiddenImportHint] for [n] type arguments written
// at [at] for [callee], when [at] is a type named without a prefix.
func (c *checker) typeArgsHint(at ast.Node, callee string, n int) string {
	if te, ok := at.(*ast.NamedType); ok && te.Name == callee {
		return c.hiddenTypeHint(te, takesTypeArgs(n), "")
	}
	return ""
}
