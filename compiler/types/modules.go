package types

import (
	"fmt"
	"sort"
	"strings"

	"github.com/vex-language/vex-lang/compiler/ast"
	"github.com/vex-language/vex-lang/compiler/diag"
	"github.com/vex-language/vex-lang/compiler/modules"
)

// A module as the checker sees it: the top-level names of one folder.
type Module struct {
	// How it is imported, such as `vex:math` or `models`; empty for the
	// root module.
	Path string
	Name string

	// The module's place in the program; 0 for the root module.
	Index int

	// The same value for every module of one package, or nil for the
	// standard library; see [modules.Module.PackageID].
	pkg     any
	pkgName string

	// Set for a support module of the tests, in the project's test folder.
	test bool

	// Set for a module of a program in the package's bench folder.
	bench bool

	// The modules it exports, and the export each exported name came
	// through.
	exports      []*export
	exportedFrom map[string]*export

	tables
}

// Reports whether the module belongs to a program in its package's bench
// folder.
func (m *Module) Bench() bool { return m.bench }

// Returns the module as written in messages, such as `vex:math`.
func (m *Module) String() string {
	if m.Path == "" {
		return "main"
	}
	return m.Path
}

// The top-level names of a module.
type tables struct {
	structs    map[string]*Struct
	enums      map[string]*Enum
	funcs      map[string]*Func
	interfaces map[string]*Interface
	genFuncs   map[string]*genericFunc
	genStructs map[string]*genericStruct
	genEnums   map[string]*genericEnum
	genIfaces  map[string]*genericIface
	handles    map[string]*Handle
	consts     map[string]*Const
	aliases    map[string]*typeAlias
	recvs      map[string][]*recvFunc
}

func newTables() tables {
	return tables{
		structs:    map[string]*Struct{},
		consts:     map[string]*Const{},
		enums:      map[string]*Enum{},
		funcs:      map[string]*Func{},
		interfaces: map[string]*Interface{},
		genFuncs:   map[string]*genericFunc{},
		genStructs: map[string]*genericStruct{},
		genEnums:   map[string]*genericEnum{},
		genIfaces:  map[string]*genericIface{},
		handles:    map[string]*Handle{},
		aliases:    map[string]*typeAlias{},
		recvs:      map[string][]*recvFunc{},
	}
}

// Where a declaration lives: its module, its file, and the modules that
// file imports.
type unit struct {
	mod     *Module
	file    *diag.File
	imports map[string]*Module

	// The import declarations by the name they give, and the names the
	// file uses, for warnings about unused imports.
	decls map[string]*ast.Import
	used  map[string]bool
}

// Records the units of [clone], a copy of the struct or enum [orig] made
// for an instance: those of [orig], method by method, as members that
// extensions add live in the extension's module.
func (c *checker) registerClone(clone, orig ast.Decl) {
	c.register(clone, c.units[orig])
	var from, to []*ast.FuncDecl
	switch o := orig.(type) {
	case *ast.StructDecl:
		from, to = o.Methods, clone.(*ast.StructDecl).Methods
	case *ast.EnumDecl:
		from, to = o.Methods, clone.(*ast.EnumDecl).Methods
	}
	for i, m := range from {
		c.units[to[i]] = c.units[m]
	}
}

// Returns the module of the extension that declares [md], or nil when a
// struct or enum declares it.
func (c *checker) extModule(md *ast.FuncDecl) *Module {
	if md.Recv == nil {
		return nil
	}
	if u := c.units[md]; u != nil {
		return u.mod
	}
	return nil
}

// Records that [d], and the methods inside it, live in [u].
func (c *checker) register(d ast.Decl, u *unit) {
	c.units[d] = u
	switch d := d.(type) {
	case *ast.StructDecl:
		for _, m := range d.Methods {
			c.units[m] = u
		}
		if d.Init != nil {
			c.units[d.Init] = u
		}
	case *ast.EnumDecl:
		for _, m := range d.Methods {
			c.units[m] = u
		}
	case *ast.InterfaceDecl:
		for _, m := range d.Methods {
			c.units[m] = u
		}
	case *ast.ExtensionDecl:
		for _, m := range d.Methods {
			c.units[m] = u
		}
	}
}

// Switches to the module and file of declaration [n] and returns a func
// that switches back.
func (c *checker) enter(n ast.Node) func() {
	u := c.units[n]
	if u == nil || u == c.unit {
		return func() {}
	}
	saved := c.unit
	c.setUnit(u)
	return func() { c.setUnit(saved) }
}

func (c *checker) setUnit(u *unit) {
	c.unit = u
	c.mod = u.mod
	c.file = u.file
	c.imports = u.imports
	c.tables = u.mod.tables
}

// Returns the module of an imported name such as `math` in `math.sqrt`.
func (c *checker) imported(name string) *Module { return c.imports[name] }

// Reports, and returns true, when [what] in module [m] can't be used here
// because it isn't marked pub.
func (c *checker) private(at ast.Node, m *Module, pub bool, what string) bool {
	internal := c.internalOnly
	c.internalOnly = false
	if pub || m == nil || m == c.mod {
		return false
	}
	if internal {
		c.errorAt(at, fmt.Sprintf("mark it pub instead of internal in %s to use it from other packages", m), "%s is internal to its package", what)
		return true
	}
	c.errorAt(at, fmt.Sprintf("mark it pub in %s to use it from other modules", m), "%s is private to %s", what, m)
	return true
}

// Reports whether modules [a] and [b] belong to the same package. Each
// module of the standard library is a package of its own.
func samePackage(a, b *Module) bool {
	return a == b || a != nil && b != nil && a.pkg != nil && a.pkg == b.pkg
}

// Reports whether a declaration of module [m], marked pub as [pub] and
// internal as [internal], can be used outside [m] from here: internal
// ones only within [m]'s package.
func (c *checker) reach(pub, internal bool, m *Module) bool {
	c.internalOnly = pub && internal && !samePackage(m, c.mod)
	return pub && !c.internalOnly
}

// Returns the names module [m] makes public, for suggestions.
func (m *Module) publicNames() []string {
	var names []string
	for n, f := range m.funcs {
		if f.Decl != nil && f.Decl.Pub {
			names = append(names, n)
		}
	}
	for n, g := range m.genFuncs {
		if g.decl.Pub {
			names = append(names, n)
		}
	}
	for n, s := range m.structs {
		if s.Decl != nil && s.Decl.Pub {
			names = append(names, n)
		}
	}
	for n, g := range m.genStructs {
		if g.decl.Pub {
			names = append(names, n)
		}
	}
	for n, e := range m.enums {
		if e.Decl.Pub {
			names = append(names, n)
		}
	}
	for n, g := range m.genEnums {
		if g.decl.Pub {
			names = append(names, n)
		}
	}
	for n, g := range m.genIfaces {
		if g.decl.Pub {
			names = append(names, n)
		}
	}
	for n, h := range m.handles {
		if h.Decl.Pub {
			names = append(names, n)
		}
	}
	for n, i := range m.interfaces {
		if i.Decl.Pub {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	return names
}

// Reports that module [m] has no public [name].
func (c *checker) unknownIn(at ast.Node, m *Module, name string) {
	c.errorAt(at, didYouMean(name, m.publicNames()), "%s has no '%s'", m, name)
}

// Reports whether a top-level declaration is public.
func declPub(d ast.Decl) bool {
	switch d := d.(type) {
	case *ast.FuncDecl:
		return d.Pub
	case *ast.StructDecl:
		return d.Pub
	case *ast.EnumDecl:
		return d.Pub
	case *ast.InterfaceDecl:
		return d.Pub
	case *ast.ExternTypeDecl:
		return d.Pub
	case *ast.TypeAliasDecl:
		return d.Pub
	}
	return false
}

// Turns `mod.name`, where `mod` is a module imported by the file, into a
// single name that remembers its module.
func qualify(tree *ast.File, imports map[string]*Module) {
	if len(imports) == 0 {
		return
	}
	ast.Rewrite(tree, func(e ast.Expr) ast.Expr {
		m, ok := e.(*ast.MemberExpr)
		if !ok {
			return e
		}
		id, ok := m.X.(*ast.Ident)
		if !ok || id.Module != "" || imports[id.Name] == nil {
			return e
		}
		return &ast.Ident{Span: m.Span, Name: m.Name.Name, Module: id.Name}
	})
}

// Checks a whole program and returns what was learned about it.
//
// On errors the returned error is a [diag.List] whose diagnostics name
// their files; the [Info] is still returned but may be incomplete.
func CheckProgram(prog *modules.Program) (*Info, error) {
	c := newChecker()
	c.info.CHeaders = prog.CHeaderPaths()
	mods := map[*modules.Module]*Module{}
	for i, pm := range prog.Modules {
		mods[pm] = &Module{Path: pm.Path, Name: pm.Name, Index: i, pkg: pm.PackageID(), pkgName: pm.PackageName(), test: pm.Test(), bench: pm.Bench(), tables: newTables()}
	}
	for pm, m := range mods {
		for _, ex := range pm.Exports {
			m.exports = append(m.exports, &export{mod: mods[ex.Module], decl: ex.Decl, file: ex.File})
		}
	}
	root := mods[prog.Root]
	c.root = root
	var core *Module
	for _, pm := range prog.Modules {
		if pm.Core() {
			core = mods[pm]
		}
	}
	for _, pm := range prog.Modules {
		m := mods[pm]
		c.info.Modules = append(c.info.Modules, m)
		for i, f := range pm.Files {
			u := &unit{mod: m, file: f, imports: map[string]*Module{}, decls: map[string]*ast.Import{}}
			for name, imp := range pm.Imports[f] {
				u.imports[name] = mods[imp.Module]
				u.decls[name] = imp.Decl
			}
			if core != nil && m != core {
				u.imports[coreKey] = core
			}
			tree := pm.Trees[i]
			c.sourcePaths[f] = pm.SourcePath(f)
			c.callerDefaults(tree)
			qualify(tree, u.imports)
			u.used = moduleUses(tree)
			c.files = append(c.files, u)
			for _, d := range tree.Decls {
				c.register(d, u)
				c.decls = append(c.decls, d)
			}
			if m == root && c.rootUnit == nil {
				c.rootUnit = u
			}
		}
	}
	if c.rootUnit == nil {
		c.rootUnit = &unit{mod: root, imports: map[string]*Module{}}
	}
	c.testing = prog.Testing
	c.bench = prog.Bench
	c.library = prog.Library
	c.info.Testing, c.info.Tests, c.info.TestFiles = prog.Testing, prog.Tests, prog.TestFiles
	c.setUnit(c.rootUnit)
	return c.run()
}

// Builds a program of a single file without imports.
func singleFile(f *diag.File, file *ast.File) *modules.Program {
	m := &modules.Module{
		Name:    "main",
		Root:    true,
		Files:   []*diag.File{f},
		Trees:   []*ast.File{file},
		Imports: map[*diag.File]map[string]*modules.Import{f: {}},
	}
	prog := &modules.Program{Modules: []*modules.Module{m}, Root: m}
	if core, err := modules.Core(); err == nil {
		prog.Modules = append(prog.Modules, core)
	}
	return prog
}

// Reports, and returns true, when field [f] is private to another module.
func (c *checker) fieldPrivate(at ast.Node, f *Field) bool {
	if f.Owner == nil || f.Decl == nil {
		return false
	}
	return c.private(at, f.Owner.Module, c.reach(f.Decl.Pub, f.Decl.Internal, f.Owner.Module), fmt.Sprintf("field '%s' of %s", f.Name, f.Owner))
}

// Reports, and returns true, when method [m] is private to another
// module. Methods an interface requires are public with the interface.
func (c *checker) methodPrivate(at ast.Node, m *Func) bool {
	if c.extensionHidden(at, m) {
		return true
	}
	if m.Decl == nil || m.Decl.Pub && !m.Decl.Internal || m.Iface != nil && m.Ext == nil {
		return false
	}
	if m.Ext != nil {
		kind := map[ast.Accessor]string{ast.Method: "method", ast.Getter: "getter", ast.Setter: "setter", ast.Operator: "operator"}[m.Decl.Accessor]
		return c.private(at, m.Ext, c.reach(m.Decl.Pub, m.Decl.Internal, m.Ext), fmt.Sprintf("%s '%s' of the extension", kind, m.Name))
	}
	var mod *Module
	owner := ""
	switch {
	case m.Owner != nil:
		mod, owner = m.Owner.Module, m.Owner.String()
		if requiredBy(m.Owner.Interfaces, m) {
			return false
		}
	case m.Enum != nil:
		mod, owner = m.Enum.Module, m.Enum.String()
		if requiredBy(m.Enum.Interfaces, m) {
			return false
		}
	default:
		return false
	}
	kind := map[ast.Accessor]string{ast.Method: "method", ast.Getter: "getter", ast.Setter: "setter", ast.Operator: "operator"}[m.Decl.Accessor]
	return c.private(at, mod, c.reach(m.Decl.Pub, m.Decl.Internal, mod), fmt.Sprintf("%s '%s' of %s", kind, m.Name, owner))
}

// Reports whether one of [ifaces] requires [m], which makes it public.
func requiredBy(ifaces []*Interface, m *Func) bool {
	for _, i := range ifaces {
		if memberOf(i.Methods, m.Name, m.Decl.Accessor) != nil {
			return true
		}
	}
	return false
}

// Reports when struct [s] of another module can't be created here because
// of private fields: one is given, or one has no default.
func (c *checker) constructPrivate(e *ast.CallExpr, s *Struct) bool {
	if s.Module == nil || s.Module == c.mod {
		return false
	}
	for _, f := range s.Fields {
		if f.Decl == nil || c.reach(f.Decl.Pub, f.Decl.Internal, s.Module) || f.ByInit {
			continue
		}
		for _, a := range e.Args {
			if a.Name != nil && a.Name.Name == f.Name {
				c.errorAt(a.Name, fmt.Sprintf("mark it pub in %s to set it from other modules", s.Module), "field '%s' of %s is private to %s", f.Name, s, s.Module)
				return true
			}
		}
		if f.Default == nil {
			hint := fmt.Sprintf("give '%s' a default or mark it pub, or add a pub static fn that creates it", f.Name)
			if strings.HasPrefix(s.Module.Path, "vex:") {
				hint = fmt.Sprintf("use a function of %s that makes one", s.Module)
			}
			c.errorAt(e.Fn, hint, "%s can't be created outside %s because field '%s' is private", s, s.Module, f.Name)
			return true
		}
	}
	return false
}

// Returns the type written as `mod.Name`.
func (c *checker) qualifiedType(te *ast.NamedType) Type {
	m := c.imported(te.Module)
	if m == nil {
		c.errorAt(te, fmt.Sprintf("import it at the top of the file, e.g. import \"%s\"", te.Module), "unknown module '%s'", te.Module)
		return Invalid
	}
	if g := m.genStructs[te.Name]; g != nil {
		if c.private(te, m, c.reach(g.decl.Pub, g.decl.Internal, m), kindName(g.decl)+" '"+te.Name+"'") {
			return Invalid
		}
		if len(te.Args) == 0 {
			c.errorAt(te, fmt.Sprintf("write its type arguments, e.g. %s.%s<%s>", te.Module, te.Name, typeParamExample(g.params)), "%s.%s is generic, so it needs type arguments", te.Module, te.Name)
			return Invalid
		}
		return c.genericInst(te, g, c.typeArgs(te))
	}
	if g := m.genEnums[te.Name]; g != nil {
		if c.private(te, m, c.reach(g.decl.Pub, g.decl.Internal, m), "enum '"+te.Name+"'") {
			return Invalid
		}
		if len(te.Args) == 0 {
			c.errorAt(te, fmt.Sprintf("write its type arguments, e.g. %s.%s<%s>", te.Module, te.Name, typeParamExample(g.params)), "%s.%s is generic, so it needs type arguments", te.Module, te.Name)
			return Invalid
		}
		return c.genericEnumInst(te, g, c.typeArgs(te))
	}
	if g := m.genIfaces[te.Name]; g != nil {
		if c.private(te, m, c.reach(g.decl.Pub, g.decl.Internal, m), "interface '"+te.Name+"'") {
			return Invalid
		}
		if len(te.Args) == 0 {
			c.errorAt(te, fmt.Sprintf("write its type arguments, e.g. %s.%s<%s>", te.Module, te.Name, typeParamExample(c.ifaceParams(g))), "%s.%s is generic, so it needs type arguments", te.Module, te.Name)
			return Invalid
		}
		return c.genericIfaceInst(te, g, c.typeArgs(te))
	}
	if a := m.aliases[te.Name]; a != nil {
		if c.private(te, m, c.reach(a.decl.Pub, a.decl.Internal, m), "typedef '"+te.Name+"'") {
			return Invalid
		}
		return c.aliasType(te, a)
	}
	var t Type
	pub := false
	switch {
	case m.structs[te.Name] != nil && m.structs[te.Name].Decl != nil:
		s := m.structs[te.Name]
		t, pub = s, c.reach(s.Decl.Pub, s.Decl.Internal, m)
	case m.enums[te.Name] != nil:
		e := m.enums[te.Name]
		t, pub = e, c.reach(e.Decl.Pub, e.Decl.Internal, m)
	case m.interfaces[te.Name] != nil:
		i := m.interfaces[te.Name]
		t, pub = i, c.reach(i.Decl.Pub, i.Decl.Internal, m)
	case m.handles[te.Name] != nil:
		h := m.handles[te.Name]
		t, pub = h, c.reach(h.Decl.Pub, h.Decl.Internal, m)
	default:
		c.unknownIn(te, m, te.Name)
		return Invalid
	}
	if len(te.Args) > 0 {
		c.errorAt(te, "", "'%s.%s' is not generic, so it takes no type arguments", te.Module, te.Name)
		return Invalid
	}
	if c.private(te, m, pub, fmt.Sprintf("'%s'", te.Name)) {
		return Invalid
	}
	return t
}

// Checks a call of a name from an imported module, as in `math.sqrt(x)`.
func (c *checker) moduleCall(e *ast.CallExpr, id *ast.Ident, want Type) Type {
	m := c.imported(id.Module)
	name := id.Name
	fail := func() Type {
		c.checkArgs(e)
		return Invalid
	}
	if m.Path == "vex:isolate" && (name == "run" || name == "spawn") {
		return c.isolateCall(e, name, want)
	}
	if m.Path == "vex:time" && name == "timeout" {
		return c.timeoutCall(e, want)
	}
	if len(e.TypeArgs) > 0 && m.genFuncs[name] == nil && m.genStructs[name] == nil {
		c.errorAt(e.TypeArgs[0], "remove the <...>", "'%s.%s' is not generic, so it takes no type arguments", id.Module, name)
	}
	switch {
	case m.consts[name] != nil && m.consts[name].Lazy:
		return c.callValue(e)
	case m.funcs[name] != nil:
		f := m.funcs[name]
		if c.private(id, m, c.reach(f.Decl.Pub, f.Decl.Internal, m), "function '"+name+"'") {
			return fail()
		}
		c.info.Calls[e] = &Call{Kind: FuncCall, Func: f, Args: c.bindCall(e, f, id.Module+"."+name)}
		return f.Result
	case m.genFuncs[name] != nil:
		g := m.genFuncs[name]
		if c.private(id, m, c.reach(g.decl.Pub, g.decl.Internal, m), "function '"+name+"'") {
			return fail()
		}
		return c.genericFuncCall(e, g, want)
	case m.genStructs[name] != nil:
		g := m.genStructs[name]
		if c.private(id, m, c.reach(g.decl.Pub, g.decl.Internal, m), kindName(g.decl)+" '"+name+"'") {
			return fail()
		}
		return c.genericStructCall(e, g, want)
	case m.structs[name] != nil && m.structs[name].Decl != nil:
		s := m.structs[name]
		if c.private(id, m, c.reach(s.Decl.Pub, s.Decl.Internal, m), kindName(s.Decl)+" '"+name+"'") || c.constructPrivate(e, s) {
			return fail()
		}
		return c.construct(e, s)
	case m.enums[name] != nil:
		if c.private(id, m, c.reach(m.enums[name].Decl.Pub, m.enums[name].Decl.Internal, m), "enum '"+name+"'") {
			return fail()
		}
		return c.enumCall(e, m.enums[name], id, id.Module+".")
	case m.interfaces[name] != nil:
		c.errorAt(id, "", "%s.%s is an interface, so it can't be created", id.Module, name)
	case m.aliases[name] != nil:
		a := m.aliases[name]
		if c.private(id, m, c.reach(a.decl.Pub, a.decl.Internal, m), "typedef '"+name+"'") {
			return fail()
		}
		switch t := c.aliasTarget(a).(type) {
		case *Struct:
			if len(a.params) > 0 {
				c.errorAt(id, "create it with the struct's own name", "%s.%s is a generic typedef, so it can't be called", id.Module, name)
			} else if !c.constructPrivate(e, t) {
				return c.construct(e, t)
			}
		case *Enum:
			return c.enumCall(e, t, id, id.Module+".")
		default:
			c.errorAt(id, "", "%s.%s names %s, so it can't be called", id.Module, name, t)
		}
	default:
		c.unknownIn(id, m, name)
	}
	return fail()
}

// Checks a name from an imported module used as a value, as in
// `list.map(math.abs)`.
func (c *checker) moduleIdent(id *ast.Ident) Type {
	m := c.imported(id.Module)
	name := id.Name
	if k := m.consts[name]; k != nil {
		if c.private(id, m, c.reach(k.Decl.Pub, k.Decl.Internal, m), "constant '"+name+"'") {
			return Invalid
		}
		c.checkConst(k)
		c.info.Uses[id] = k
		return k.Type
	}
	if f := m.funcs[name]; f != nil {
		if c.private(id, m, c.reach(f.Decl.Pub, f.Decl.Internal, m), "function '"+name+"'") {
			return Invalid
		}
		c.info.Uses[id] = f
		if c.variadicValue(id, f) {
			return Invalid
		}
		return funcValue(f)
	}
	switch {
	case m.structs[name] != nil && m.structs[name].Decl != nil, m.genStructs[name] != nil, m.genEnums[name] != nil, m.interfaces[name] != nil, m.genIfaces[name] != nil, m.handles[name] != nil, m.aliases[name] != nil:
		c.errorAt(id, "", "'%s.%s' is a type, not a value", id.Module, name)
	case m.enums[name] != nil:
		c.errorAt(id, caseHint("use one of its cases, e.g. "+id.Module+".", m.enums[name], true), "'%s.%s' is a type, not a value", id.Module, name)
	default:
		c.unknownIn(id, m, name)
	}
	return Invalid
}

// Returns the struct or enum of another module named by [id], reporting
// it if private.
func (c *checker) moduleRef(id *ast.Ident) (*Struct, *Enum) {
	m := c.imported(id.Module)
	if s := m.structs[id.Name]; s != nil && s.Decl != nil {
		c.private(id, m, c.reach(s.Decl.Pub, s.Decl.Internal, m), kindName(s.Decl)+" '"+id.Name+"'")
		return s, nil
	}
	if e := m.enums[id.Name]; e != nil {
		c.private(id, m, c.reach(e.Decl.Pub, e.Decl.Internal, m), "enum '"+id.Name+"'")
		return nil, e
	}
	if a, t := c.aliasedNominal(m, id.Name); a != nil {
		c.private(id, m, c.reach(a.decl.Pub, a.decl.Internal, m), "typedef '"+id.Name+"'")
		s, _ := t.(*Struct)
		e, _ := t.(*Enum)
		return s, e
	}
	return nil, nil
}

// Returns the interface written as `mod.Name`, or nil after reporting why
// not, unless [quiet].
func (c *checker) qualifiedIface(te *ast.NamedType, quiet bool) *Interface {
	var t Type
	if quiet {
		c.scratch(false, func() { t = c.qualifiedType(te) })
		i, _ := t.(*Interface)
		return i
	}
	switch t := c.qualifiedType(te).(type) {
	case *Interface:
		return t
	case *Struct, *Enum:
		c.errorAt(te, "", "'%s' is not an interface", t)
	}
	return nil
}

// Records the file of each declaration and default value, so runtime
// errors can name it.
func (c *checker) fileTable() {
	index := map[*diag.File]int{}
	for _, u := range c.units {
		if _, ok := index[u.file]; !ok && u.file != nil {
			index[u.file] = 0
		}
	}
	if len(index) < 2 {
		return
	}
	files := make([]*diag.File, 0, len(index))
	for f := range index {
		files = append(files, f)
	}
	sort.Slice(files, func(i, j int) bool {
		if a, b := files[i] == c.rootUnit.file, files[j] == c.rootUnit.file; a != b {
			return a
		}
		return files[i].Name < files[j].Name
	})
	for i, f := range files {
		index[f] = i
	}
	c.info.Files = files
	c.info.FileOf = map[ast.Node]int{}
	for n, u := range c.units {
		c.info.FileOf[n] = index[u.file]
	}
	for _, k := range c.info.Consts {
		c.info.FileOf[k.Decl] = index[k.unit.file]
	}
	for _, f := range c.info.Funcs {
		for _, p := range f.Params {
			if p.Default != nil {
				c.info.FileOf[p.Default] = c.info.FileOf[f.Decl]
			}
		}
	}
	for _, s := range c.info.Structs {
		for _, f := range s.Fields {
			if f.Default != nil && s.Decl != nil {
				c.info.FileOf[f.Default] = c.info.FileOf[s.Decl]
			}
		}
	}
}

// Returns the imported modules that [tree] names, as in `math.sqrt` or
// `models.User`.
func moduleUses(tree *ast.File) map[string]bool {
	used := map[string]bool{}
	ast.Inspect(tree, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.Ident:
			if n.Module != "" {
				used[n.Module] = true
			}
		case *ast.NamedType:
			if n.Module != "" {
				used[n.Module] = true
			}
		}
		return true
	})
	return used
}

// Warns about the imports of project files that are never used. The
// standard library's own files are left alone.
func (c *checker) warnUnusedImports() {
	saved := c.file
	for _, u := range c.files {
		if strings.HasPrefix(u.mod.Path, "vex:") {
			continue
		}
		for name, d := range u.decls {
			if u.used[name] {
				continue
			}
			c.file = u.file
			c.warnAt(d, "remove this import", "'%s' is imported but never used", d.Path)
		}
	}
	c.file = saved
}
