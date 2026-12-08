// Package doc builds API documentation for Vex modules from their `///`
// doc comments, as HTML pages or as plain text.
package doc

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/vex-language/vex-lang/compiler/ast"
	"github.com/vex-language/vex-lang/compiler/modules"
	"github.com/vex-language/vex-lang/compiler/types"
)

// A documented module.
type Module struct {
	// The name the module is shown with, such as `json` or the program's
	// name.
	Name string

	// How the module is imported, such as `vex:json` or `models`; empty
	// for the root module.
	Path string

	// The `///` comment at the top of the module's files.
	Doc string

	Decls []*Decl

	// The name of the module's HTML page, set by [NewSet] so that no two
	// pages of a set share a name.
	page string

	// The `export fn`s that aren't `pub`, which C code calls and so the
	// API description lists, though the documentation doesn't.
	exports []*Decl
}

// The kind of a documented declaration.
type Kind string

const (
	Struct     Kind = "struct"
	Enum       Kind = "enum"
	Interface  Kind = "interface"
	TypeAlias  Kind = "typedef"
	ExternType Kind = "extern type"
	Extension  Kind = "extension"
	Func       Kind = "fn"
	Const      Kind = "const"
	Variable   Kind = "var"
	Case       Kind = "case"
	Field      Kind = "field"
	Method     Kind = "method"
	Property   Kind = "property"
	Operator   Kind = "operator"
)

// A documented declaration or member, with its signature and doc comment.
type Decl struct {
	Kind Kind

	// The declared name; for an extension, the type it extends.
	Name string

	// The declaration in source form without its body, such as
	// `fn add(a: int, b: int) -> int`.
	Signature string

	// The `///` comment, without the slashes. For a deprecated
	// declaration it starts with a line that says so.
	Doc string

	// Set for a `@deprecated` declaration: its message, or "" when it has
	// none.
	Deprecated *string

	// The cases, fields, properties, methods and constants of a type or
	// extension.
	Members []*Decl

	// The type or extension holding a member, or nil.
	Parent *Decl

	Module *Module

	// The names of the parameters and type parameters, which doc comments
	// may refer to.
	Params []string

	// The file and line the declaration starts on.
	File string
	Line int

	// The column the declaration starts on.
	col int

	// The syntax tree node and doc comment the declaration comes from,
	// and the builder state of its file, from which the API description
	// reads types.
	node    ast.Node
	comment string
	from    *builder
}

// Returns the fragment that identifies [d] on its module's page, such as
// `Point` or `Point.x`.
func (d *Decl) Anchor() string {
	name := d.Name
	switch {
	case d.Kind == Extension:
		name = "extension-" + anchorText(d.Name)
	case d.Kind == Property && strings.HasPrefix(d.Signature, "set "):
		// A setter shares its name with the getter.
		name = "set-" + name
	}
	if d.Parent != nil {
		return d.Parent.Anchor() + "." + anchorText(name)
	}
	return name
}

// Returns [s] with characters that don't belong in a fragment replaced.
func anchorText(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_':
			b.WriteRune(r)
		case r == '+':
			b.WriteString("plus")
		case r == '-':
			b.WriteString("minus")
		case r == '*':
			b.WriteString("times")
		case r == '/':
			b.WriteString("div")
		case r == '%':
			b.WriteString("mod")
		case r == '=':
			b.WriteString("eq")
		case r == '<':
			b.WriteString("lt")
		case r == '>':
			b.WriteString("gt")
		case r == '[':
			b.WriteString("index")
		case r == '!':
			b.WriteString("not")
		default:
			b.WriteByte('_')
		}
	}
	return b.String()
}

// Returns the name of the HTML page of [m].
func (m *Module) Page() string {
	if m.page != "" {
		return m.page
	}
	return m.pageBase() + ".html"
}

// Returns the name of the HTML page of [m] without its extension, before
// it is made unique.
func (m *Module) pageBase() string {
	if m.Path == "" {
		return fileText(m.Name)
	}
	return fileText(m.Path)
}

// Gives each module of [mods] a page name that differs from the index
// and from the others, ignoring case, as some file systems do.
func namePages(mods []*Module) {
	used := map[string]bool{"index": true}
	for _, m := range mods {
		base := m.pageBase()
		name := base
		for n := 2; used[strings.ToLower(name)]; n++ {
			name = fmt.Sprintf("%s-%d", base, n)
		}
		used[strings.ToLower(name)] = true
		m.page = name + ".html"
	}
}

// Returns [s] with characters that don't belong in a file name replaced
// by `-`.
func fileText(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '.' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	return b.String()
}

// Returns the declaration called [name] in [m], or nil.
func (m *Module) Lookup(name string) *Decl {
	for _, d := range m.Decls {
		if d.Kind != Extension && d.Name == name {
			return d
		}
	}
	return nil
}

// Returns the member called [name] of [d], or of an extension of the type
// [d] declares, or nil.
func (d *Decl) Member(name string) *Decl {
	for _, m := range d.Members {
		if m.Name == name {
			return m
		}
	}
	if d.Module != nil && d.Kind != Extension {
		for _, e := range d.Module.Decls {
			if e.Kind == Extension && baseName(e.Name) == d.Name {
				if m := e.Member(name); m != nil {
					return m
				}
			}
		}
	}
	return nil
}

// Returns a written type without its type arguments: `Box` for `Box<T>`.
func baseName(t string) string {
	if i := strings.IndexByte(t, '<'); i >= 0 {
		return t[:i]
	}
	return t
}

// Returns the documentation of the modules of [prog] that aren't part of
// the standard library, the root first.
//
// A root module without any `pub` declaration, such as a program of one
// file, has all its declarations documented; otherwise only `pub` ones.
func FromProgram(prog *modules.Program) []*Module { return FromProgramWith(prog, nil) }

// Returns the documentation of [prog] like [FromProgram], with the types
// in [info], from checking it, shown for variables whose type is
// inferred. [info] may be nil.
func FromProgramWith(prog *modules.Program, info *types.Info) []*Module {
	var out []*Module
	for _, m := range prog.Modules {
		if m.Std() || m.Private() {
			continue
		}
		dm := FromModuleWith(m, m.Root && !hasPub(m), info)
		if m.Root {
			dm.Name = rootName(prog)
		}
		var added []*Decl
		for _, d := range exported(m, info, map[*modules.Module]bool{m: true}) {
			if !hasDecl(dm, d) {
				setModule(d, dm)
				dm.Decls = append(dm.Decls, d)
				added = append(added, d)
			}
		}
		names := map[string]bool{}
		for _, d := range dm.Decls {
			names[d.Name] = true
		}
		for _, d := range added {
			unqualify(d, names)
		}
		out = append(out, dm)
	}
	return out
}

// Returns the documented declarations that [m] exports from other
// modules, through chains of exports, as `show` and `hide` allow. An
// extension comes with its module whatever the lists name.
func exported(m *modules.Module, info *types.Info, seen map[*modules.Module]bool) []*Decl {
	var out []*Decl
	for _, ex := range m.Exports {
		if ex.Module.Std() || seen[ex.Module] {
			continue
		}
		seen[ex.Module] = true
		all := append(FromModuleWith(ex.Module, false, info).Decls, exported(ex.Module, info, seen)...)
		for _, d := range all {
			if d.Kind == Extension || passes(ex.Decl, d.Name) {
				out = append(out, d)
			}
		}
	}
	return out
}

// Reports whether the export [ex] passes on [name], given its `show` or
// `hide` list.
func passes(ex *ast.Import, name string) bool {
	if len(ex.Show) > 0 {
		return slices.ContainsFunc(ex.Show, func(id *ast.Ident) bool { return id.Name == name })
	}
	return !slices.ContainsFunc(ex.Hide, func(id *ast.Ident) bool { return id.Name == name })
}

// Reports whether [m] already documents a declaration like [d].
func hasDecl(m *Module, d *Decl) bool {
	return slices.ContainsFunc(m.Decls, func(x *Decl) bool { return x.Kind == d.Kind && x.Name == d.Name && x.Signature == d.Signature })
}

// A name written through a module, such as `core.View`.
var moduleQualified = regexp.MustCompile(`\b[a-z_][A-Za-z0-9_]*\.([A-Z][A-Za-z0-9_]*)`)

// Writes the names in the signatures of [d] and its members that [names]
// holds without their module, as the exporting module shows them:
// `Fields<AnyState>` for `core.Fields<reactive.AnyState>`.
func unqualify(d *Decl, names map[string]bool) {
	d.Signature = moduleQualified.ReplaceAllStringFunc(d.Signature, func(q string) string {
		if n := q[strings.IndexByte(q, '.')+1:]; names[n] {
			return n
		}
		return q
	})
	for _, x := range d.Members {
		unqualify(x, names)
	}
}

// Moves [d] and its members to module [m].
func setModule(d *Decl, m *Module) {
	d.Module = m
	for _, x := range d.Members {
		setModule(x, m)
	}
}

// Returns the name shown for the root module of [prog]: the project's
// name, or the file's name without `.vx`.
func rootName(prog *modules.Program) string {
	if prog.Name != "" {
		return prog.Name
	}
	if len(prog.Root.Files) > 0 {
		return strings.TrimSuffix(path.Base(strings.ReplaceAll(prog.Root.Files[0].Name, "\\", "/")), ".vx")
	}
	return "main"
}

// Reports whether a file of [m] has a `pub` declaration.
func hasPub(m *modules.Module) bool {
	for _, tree := range m.Trees {
		for _, d := range tree.Decls {
			switch d := d.(type) {
			case *ast.FuncDecl:
				if d.Pub {
					return true
				}
			case *ast.StructDecl:
				if d.Pub {
					return true
				}
			case *ast.EnumDecl:
				if d.Pub {
					return true
				}
			case *ast.InterfaceDecl:
				if d.Pub {
					return true
				}
			case *ast.ConstDecl:
				if d.Pub {
					return true
				}
			case *ast.TypeAliasDecl:
				if d.Pub {
					return true
				}
			case *ast.ExternTypeDecl:
				if d.Pub {
					return true
				}
			case *ast.ExtensionDecl:
				if d.Pub {
					return true
				}
			}
		}
	}
	return false
}

// Returns the documentation of [m]: its `pub` declarations and members,
// or every declaration when [all] is set.
func FromModule(m *modules.Module, all bool) *Module { return FromModuleWith(m, all, nil) }

// Returns the documentation of [m] like [FromModule], with the types in
// [info], which may be nil.
func FromModuleWith(m *modules.Module, all bool, info *types.Info) *Module {
	dm := &Module{Name: m.Name, Path: m.Path}
	b := &builder{mod: dm, all: all, info: info, src: m}
	for i, tree := range m.Trees {
		if dm.Doc == "" {
			dm.Doc = tree.Doc
		}
		b.file = m.Files[i].Name
		b.source = m.SourcePath(m.Files[i])
		b.imports = m.Imports[m.Files[i]]
		b.self = &builder{mod: dm, file: b.file, source: b.source, all: all, info: info, src: m, imports: b.imports}
		for _, d := range tree.Decls {
			if x := b.decl(d); x != nil {
				dm.Decls = append(dm.Decls, x)
			} else if f, ok := d.(*ast.FuncDecl); ok && f.Export {
				dm.exports = append(dm.exports, b.fn(f, nil))
			}
		}
	}
	return dm
}

// Turns syntax tree declarations into [Decl]s.
type builder struct {
	mod  *Module
	file string

	// The file as [modules.Module.SourcePath] gives it.
	source string
	all    bool

	// A copy of the builder's state for the file being read, which the
	// declarations of the file keep.
	self *builder

	info *types.Info

	// The module being documented, and the imports of the file being
	// read, to tell which interfaces a type lists are public.
	src     *modules.Module
	imports map[string]*modules.Import
}

// Returns the interfaces of [list] that readers of the documentation can
// see: all of them when documenting everything, and otherwise those not
// declared private or internal.
func (b *builder) shown(list []*ast.NamedType) []*ast.NamedType {
	if b.all {
		return list
	}
	var out []*ast.NamedType
	for _, t := range list {
		m := b.src
		if t.Module != "" {
			if imp := b.imports[t.Module]; imp != nil {
				m = imp.Module
			} else {
				m = nil
			}
		}
		if d := interfaceDecl(m, t.Name); d != nil && (!d.Pub || d.Internal) {
			continue
		}
		out = append(out, t)
	}
	return out
}

// Returns the declaration of the interface called [name] in [m], or nil.
func interfaceDecl(m *modules.Module, name string) *ast.InterfaceDecl {
	if m == nil {
		return nil
	}
	for _, tree := range m.Trees {
		for _, d := range tree.Decls {
			if i, ok := d.(*ast.InterfaceDecl); ok && i.Name.Name == name {
				return i
			}
		}
	}
	return nil
}

// Returns the type the checker found for [e], or "" when it is unknown.
func (b *builder) typeOf(e ast.Expr) string {
	if b.info == nil {
		return ""
	}
	t := b.info.Types[e]
	if t == nil || t == types.Invalid {
		return ""
	}
	// The module's own types are written without its name, as in source.
	own := regexp.MustCompile(`(^|[^A-Za-z0-9_])` + regexp.QuoteMeta(b.mod.Name) + `\.`)
	return own.ReplaceAllString(t.String(), "$1")
}

func (b *builder) new(kind Kind, name string, n ast.Node, doc string) *Decl {
	d := &Decl{Kind: kind, Name: name, Doc: doc, Module: b.mod, File: b.file, Line: n.Pos().Line,
		col: n.Pos().Col, node: n, comment: doc, from: b.self}
	if dep := ast.DeprecationOf(n); dep != nil {
		msg := dep.Message
		d.Deprecated = &msg
		note := "Deprecated."
		if msg != "" {
			note = "Deprecated: " + msg
		}
		d.Doc = strings.TrimSpace(note + "\n\n" + doc)
	}
	return d
}

func (b *builder) decl(d ast.Decl) *Decl {
	switch d := d.(type) {
	case *ast.FuncDecl:
		if !b.all && (!d.Pub || d.Internal) || d.Test != "" {
			return nil
		}
		return b.fn(d, nil)
	case *ast.StructDecl:
		if !b.all && (!d.Pub || d.Internal) {
			return nil
		}
		x := b.new(Struct, d.Name.Name, d, d.Doc)
		x.Signature = "struct " + d.Name.Name + typeParamsString(d.TypeParams) + interfacesString(b.shown(d.Interfaces))
		if d.Union {
			x.Signature = "union" + strings.TrimPrefix(x.Signature, "struct")
		}
		if d.Extern {
			x.Signature = "extern " + x.Signature
		}
		if d.ValueStruct {
			x.Signature = "@valueStruct " + x.Signature
		}
		x.Params = typeParamNames(d.TypeParams)
		if d.Extension && len(d.Fields) == 1 {
			f := d.Fields[0]
			x.Signature = "extension type " + d.Name.Name + typeParamsString(d.TypeParams) +
				"(" + f.Name.Name + ": " + ast.TypeString(f.Type) + ")" + interfacesString(b.shown(d.Interfaces))
			b.members(x, d.Methods, d.Consts)
			return x
		}
		for _, f := range d.Fields {
			if b.all || f.Pub && !f.Internal || f.PubInit {
				m := b.new(Field, f.Name.Name, f, f.Doc)
				m.Signature = fieldString(f)
				b.add(x, m)
			}
		}
		b.members(x, d.Methods, d.Consts)
		return x
	case *ast.EnumDecl:
		if !b.all && (!d.Pub || d.Internal) {
			return nil
		}
		x := b.new(Enum, d.Name.Name, d, d.Doc)
		header := d.Interfaces
		if d.RawType != nil {
			header = append([]*ast.NamedType{d.RawType}, header...)
		}
		x.Signature = "enum " + d.Name.Name + typeParamsString(d.TypeParams) + interfacesString(b.shown(header))
		if d.Extern {
			x.Signature = "extern " + x.Signature
		}
		if d.NonExhaustive {
			x.Signature = "@nonExhaustive " + x.Signature
		}
		x.Params = typeParamNames(d.TypeParams)
		for _, c := range d.Cases {
			m := b.new(Case, c.Name.Name, c, c.Doc)
			m.Signature = caseString(c)
			for _, f := range c.Fields {
				m.Params = append(m.Params, f.Name.Name)
			}
			b.add(x, m)
		}
		b.members(x, d.Methods, d.Consts)
		return x
	case *ast.InterfaceDecl:
		if !b.all && (!d.Pub || d.Internal) {
			return nil
		}
		x := b.new(Interface, d.Name.Name, d, d.Doc)
		x.Signature = "interface " + d.Name.Name + typeParamsString(d.TypeParams) + interfacesString(b.shown(d.Supers))
		if d.Sealed {
			x.Signature = "sealed " + x.Signature
		}
		x.Params = typeParamNames(d.TypeParams)
		for _, f := range d.Methods {
			b.add(x, b.fn(f, x))
		}
		return x
	case *ast.ExtensionDecl:
		x := b.new(Extension, ast.TypeString(d.Type), d, d.Doc)
		x.Signature = "extension" + typeParamsString(d.TypeParams) + " " + x.Name
		x.Params = typeParamNames(d.TypeParams)
		b.members(x, d.Methods, d.Consts)
		if len(x.Members) == 0 {
			return nil
		}
		return x
	case *ast.ConstDecl:
		if !b.all && (!d.Pub || d.Internal) {
			return nil
		}
		return b.constant(d, false)
	case *ast.TypeAliasDecl:
		if !b.all && (!d.Pub || d.Internal) {
			return nil
		}
		x := b.new(TypeAlias, d.Name.Name, d, d.Doc)
		x.Signature = "typedef " + d.Name.Name + typeParamsString(d.TypeParams) + " = " + ast.TypeString(d.Type)
		x.Params = typeParamNames(d.TypeParams)
		return x
	case *ast.ExternTypeDecl:
		if !b.all && (!d.Pub || d.Internal) {
			return nil
		}
		x := b.new(ExternType, d.Name.Name, d, d.Doc)
		x.Signature = "extern type " + d.Name.Name
		if d.Release != "" {
			x.Signature += " release \"" + d.Release + "\""
		}
		return x
	}
	return nil
}

// Adds member [m] to [parent].
func (b *builder) add(parent, m *Decl) {
	m.Parent = parent
	parent.Members = append(parent.Members, m)
}

// Adds the visible methods and constants of a type or extension to [x].
func (b *builder) members(x *Decl, fns []*ast.FuncDecl, consts []*ast.ConstDecl) {
	for _, k := range consts {
		if b.all || k.Pub && !k.Internal {
			b.add(x, b.constant(k, true))
		}
	}
	for _, f := range fns {
		if f.Accessor == ast.Observer || !b.all && (!f.Pub || f.Internal) {
			continue
		}
		b.add(x, b.fn(f, x))
	}
}

func (b *builder) fn(f *ast.FuncDecl, parent *Decl) *Decl {
	kind := Func
	switch {
	case f.Accessor == ast.Getter || f.Accessor == ast.Setter:
		kind = Property
	case f.Accessor == ast.Operator:
		kind = Operator
	case parent != nil:
		kind = Method
	}
	name := f.Name.Name
	if kind == Operator {
		name = strings.TrimPrefix(name, "unary ")
	}
	x := b.new(kind, name, f, f.Doc)
	x.Signature = funcString(f, b.all)
	x.Params = typeParamNames(f.TypeParams)
	for _, p := range f.Params {
		if b.all || !p.Internal {
			x.Params = append(x.Params, p.Name.Name)
		}
	}
	return x
}

func (b *builder) constant(k *ast.ConstDecl, static bool) *Decl {
	kind := Const
	if k.Lazy {
		kind = Variable
	}
	x := b.new(kind, k.Name.Name, k, k.Doc)
	x.Signature = constString(k, static, b.typeOf)
	return x
}

func typeParamNames(tps []*ast.TypeParam) []string {
	var names []string
	for _, tp := range tps {
		names = append(names, tp.Name.Name)
	}
	return names
}
