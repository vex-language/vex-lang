package lsp

import (
	"sort"
	"strings"

	"github.com/vex-language/vex-lang/compiler/ast"
	"github.com/vex-language/vex-lang/compiler/modules"
	"github.com/vex-language/vex-lang/compiler/types"
)

// What a [symbol] is.
type symKind uint8

const (
	symVar symKind = iota
	symParam
	symFunc
	symMethod
	symStruct
	symEnum
	symCase
	symField
	symConst
	symInterface
	symAlias
	symHandle
	symTypeParam

	// The name a file imports a module by.
	symModule
)

// A declared name: a variable, function, type, field, case or constant.
type symbol struct {
	name string
	kind symKind

	// Where the name is declared; nil for a symbol without a place, such
	// as the `it` of a block.
	file       *fileInfo
	start, end int

	// The declaration, and what the checker made of it: a [*types.Var],
	// [*types.Func], [*types.Struct] and so on. Either may be nil.
	decl ast.Node
	obj  any
}

// A use or the declaration of a [symbol] at a range of a file.
type ref struct {
	start, end int
	sym        *symbol
	decl       bool
}

// A declaration as found by its place: the byte offset and the name.
type declKey struct {
	off  int
	name string
}

// The symbols of a program and where each is used.
type index struct {
	a *analysis

	// The declarations of every module, by place.
	decls map[declKey][]*symbol

	// The top-level names of each module, by module index.
	top []map[string]*symbol

	// The local variables, by the identifier that declares them.
	vars map[*ast.Ident]*symbol

	// Symbols made for objects without a declaration in a source file.
	loose map[any]*symbol

	// The module index of each module.
	modIndex map[*modules.Module]int

	// The core module's index, or -1.
	core int

	// The public names of each module, by module index, as
	// [index.pubNames] finds them.
	pub map[int]map[string]*symbol
}

// Builds the index of [a]'s program.
func buildIndex(a *analysis) *index {
	x := &index{
		a:        a,
		decls:    map[declKey][]*symbol{},
		vars:     map[*ast.Ident]*symbol{},
		loose:    map[any]*symbol{},
		modIndex: map[*modules.Module]int{},
		core:     -1,
		pub:      map[int]map[string]*symbol{},
	}
	x.top = make([]map[string]*symbol, len(a.prog.Modules))
	for i, m := range a.prog.Modules {
		x.modIndex[m] = i
		x.top[i] = map[string]*symbol{}
		if m.Core() {
			x.core = i
		}
	}
	files := sortedFiles(a)
	for _, f := range files {
		x.declare(f)
	}
	x.fill()
	for _, f := range files {
		if !f.std() {
			x.locals(f)
		}
	}
	for _, f := range files {
		if !f.std() {
			x.uses(f)
			sort.SliceStable(f.refs, func(i, j int) bool { return f.refs[i].start < f.refs[j].start })
		}
	}
	return x
}

// Returns the files of [a] in a fixed order: by module, then by name.
func sortedFiles(a *analysis) []*fileInfo {
	var out []*fileInfo
	for _, f := range a.files {
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].modIndex != out[j].modIndex {
			return out[i].modIndex < out[j].modIndex
		}
		return out[i].file.Name < out[j].file.Name
	})
	return out
}

// Adds a symbol for the name [id] declared in [f], and its declaration
// as a reference.
func (x *index) add(f *fileInfo, id *ast.Ident, kind symKind, decl ast.Node) *symbol {
	if id == nil || id.Name == "" || !textIs(f.file.Src, id.Pos().Offset, id.Name) {
		return nil
	}
	start := id.Pos().Offset
	s := &symbol{name: id.Name, kind: kind, file: f, start: start, end: start + len(id.Name), decl: decl}
	k := declKey{start, id.Name}
	x.decls[k] = append(x.decls[k], s)
	if !f.std() {
		f.refs = append(f.refs, ref{start: s.start, end: s.end, sym: s, decl: true})
	}
	return s
}

// Records the declarations of file [f].
func (x *index) declare(f *fileInfo) {
	top := x.top[f.modIndex]
	setTop := func(s *symbol) {
		if s != nil && top[s.name] == nil {
			top[s.name] = s
		}
	}
	typeParams := func(tps []*ast.TypeParam) {
		for _, tp := range tps {
			x.add(f, tp.Name, symTypeParam, tp)
		}
	}
	funcs := func(fs []*ast.FuncDecl) {
		for _, fd := range fs {
			if fd.Accessor == ast.Operator || fd.Accessor == ast.Observer {
				continue
			}
			x.add(f, fd.Name, symMethod, fd)
			typeParams(fd.TypeParams)
		}
	}
	consts := func(ks []*ast.ConstDecl) {
		for _, k := range ks {
			x.add(f, k.Name, symConst, k)
		}
	}
	if !f.std() {
		x.declareImports(f)
	}
	for _, d := range f.tree.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			if d.Test == "" {
				setTop(x.add(f, d.Name, symFunc, d))
				typeParams(d.TypeParams)
			}
		case *ast.StructDecl:
			setTop(x.add(f, d.Name, symStruct, d))
			typeParams(d.TypeParams)
			for _, fd := range d.Fields {
				x.add(f, fd.Name, symField, fd)
			}
			funcs(d.Methods)
			consts(d.Consts)
		case *ast.EnumDecl:
			setTop(x.add(f, d.Name, symEnum, d))
			typeParams(d.TypeParams)
			for _, c := range d.Cases {
				x.add(f, c.Name, symCase, c)
				for _, fd := range c.Fields {
					x.add(f, fd.Name, symField, fd)
				}
			}
			funcs(d.Methods)
			consts(d.Consts)
		case *ast.InterfaceDecl:
			setTop(x.add(f, d.Name, symInterface, d))
			typeParams(d.TypeParams)
			funcs(d.Methods)
		case *ast.ExtensionDecl:
			typeParams(d.TypeParams)
			funcs(d.Methods)
			consts(d.Consts)
		case *ast.ConstDecl:
			setTop(x.add(f, d.Name, symConst, d))
		case *ast.TypeAliasDecl:
			setTop(x.add(f, d.Name, symAlias, d))
			typeParams(d.TypeParams)
		case *ast.ExternTypeDecl:
			setTop(x.add(f, d.Name, symHandle, d))
		}
	}
}

// Gives each declared symbol what the checker made of it, so the hover
// of a name declared but never used still shows its type.
func (x *index) fill() {
	info := x.a.info
	for _, f := range info.Funcs {
		if asWritten(f.TypeArgs) {
			x.symOf(f)
		}
	}
	for _, st := range info.Structs {
		if !asWritten(st.Args) {
			continue
		}
		x.symOf(st)
		for _, f := range st.Fields {
			x.symOf(f)
		}
		for _, f := range st.DebugFields {
			x.symOf(f)
		}
	}
	for _, e := range info.Enums {
		if !asWritten(e.Args) {
			continue
		}
		x.symOf(e)
		for _, c := range e.Cases {
			x.symOf(c)
		}
	}
	for _, i := range info.Interfaces {
		x.symOf(i)
	}
	for _, k := range info.Consts {
		x.symOf(k)
	}
}

// Reports whether [args], the type arguments of a declaration's
// instance, are its own type parameters, or there are none: the instance
// that shows the declaration as written.
func asWritten(args []types.Type) bool {
	for _, a := range args {
		if _, ok := a.(*types.TypeParam); !ok {
			return false
		}
	}
	return true
}

// Records the names file [f] imports modules by. Each is declared at its
// `as` name, or else at the module's path.
func (x *index) declareImports(f *fileInfo) {
	f.imports = map[string]*symbol{}
	for name, imp := range f.mod.Imports[f.file] {
		d := imp.Decl
		s := &symbol{name: name, kind: symModule, file: f, decl: d}
		if d.As != nil {
			s.start = d.As.Pos().Offset
		} else {
			// Inside the quotes, on the last part of the path.
			end := d.PathSpan.End - 1
			s.start, s.end = end-len(name), end
			if s.start <= d.PathSpan.Start.Offset || f.file.Src[s.start:s.end] != name {
				continue
			}
		}
		s.end = s.start + len(name)
		if i, ok := x.modIndex[imp.Module]; ok {
			s.obj = i
		}
		f.imports[name] = s
		f.refs = append(f.refs, ref{start: s.start, end: s.end, sym: s, decl: true})
	}
}

// Records the local variables and parameters declared in file [f].
func (x *index) locals(f *fileInfo) {
	defs := x.a.info.Defs
	inspect(f.tree, func(n ast.Node) bool {
		id, ok := n.(*ast.Ident)
		if !ok {
			return true
		}
		v := defs[id]
		if v == nil || x.vars[id] != nil || !textIs(f.file.Src, id.Pos().Offset, id.Name) {
			return true
		}
		kind := symVar
		if v.Kind == types.ParamVar {
			kind = symParam
		}
		start := id.Pos().Offset
		s := &symbol{name: id.Name, kind: kind, file: f, start: start, end: start + len(id.Name), decl: id, obj: v}
		x.vars[id] = s
		f.refs = append(f.refs, ref{start: s.start, end: s.end, sym: s, decl: true})
		return true
	})
}

// Calls [fn] for [n] and the nodes inside it like [ast.Inspect], but
// doesn't look inside nodes the type checker wrote, whose types point
// back into the program.
func inspect(n ast.Node, fn func(ast.Node) bool) {
	ast.Inspect(n, func(n ast.Node) bool {
		switch n.(type) {
		case *ast.KnownExpr, *ast.KnownType:
			return false
		}
		return fn(n)
	})
}

// Returns the declared symbol at [id] in module [mod], or nil.
func (x *index) declAt(mod int, id *ast.Ident) *symbol {
	if id == nil {
		return nil
	}
	list := x.decls[declKey{id.Pos().Offset, id.Name}]
	for _, s := range list {
		if s.file.modIndex == mod {
			return s
		}
	}
	if len(list) > 0 {
		return list[0]
	}
	return nil
}

// Returns the module index of [m], or -1.
func modOf(m *types.Module) int {
	if m == nil {
		return -1
	}
	return m.Index
}

// Returns the symbol that [obj], something the checker resolved a name
// to, stands for, or nil.
func (x *index) symOf(obj any) *symbol {
	var s *symbol
	switch o := obj.(type) {
	case *types.Var:
		for o.Narrows != nil {
			o = o.Narrows
		}
		if o.Kind == types.SelfVar {
			return nil
		}
		if id, ok := o.Decl.(*ast.Ident); ok && x.vars[id] != nil {
			return x.vars[id]
		}
		return x.looseSym(o, o.Name, symVar)
	case *types.Func:
		if o.Decl == nil {
			return nil
		}
		s = x.declAt(modOf(o.Module), o.Decl.Name)
	case *types.Property:
		if o.Get != nil {
			return x.symOf(o.Get)
		}
		return x.symOf(o.Set)
	case *types.Field:
		if o.Decl == nil {
			return nil
		}
		mod := -1
		if o.Owner != nil {
			mod = modOf(o.Owner.Module)
		}
		s = x.declAt(mod, o.Decl.Name)
	case *types.Const:
		if o.Decl == nil {
			return nil
		}
		s = x.declAt(modOf(o.Module), o.Decl.Name)
	case *types.Case:
		if o.Decl == nil || o.Enum == nil {
			return nil
		}
		s = x.declAt(modOf(o.Enum.Module), o.Decl.Name)
	case *types.Struct:
		if o.Decl == nil {
			return nil
		}
		s = x.declAt(modOf(o.Module), o.Decl.Name)
	case *types.Enum:
		if o.Decl == nil {
			return nil
		}
		s = x.declAt(modOf(o.Module), o.Decl.Name)
	case *types.Interface:
		if o.Decl == nil {
			return nil
		}
		s = x.declAt(modOf(o.Module), o.Decl.Name)
	case *types.Handle:
		if o.Decl == nil {
			return nil
		}
		s = x.declAt(modOf(o.Module), o.Decl.Name)
	case *types.SelfMember:
		return x.memberSym(o.Expr)
	}
	if s != nil && s.obj == nil {
		s.obj = obj
	}
	return s
}

// Returns a symbol without a place for [obj].
func (x *index) looseSym(obj any, name string, kind symKind) *symbol {
	if s := x.loose[obj]; s != nil {
		return s
	}
	s := &symbol{name: name, kind: kind, obj: obj}
	x.loose[obj] = s
	return s
}

// Returns the symbol the member access [m] names, from what the checker
// recorded, or nil.
func (x *index) memberSym(m *ast.MemberExpr) *symbol {
	info := x.a.info
	if mem := info.Members[m]; mem != nil {
		switch {
		case mem.Field != nil:
			return x.symOf(mem.Field)
		case mem.Property != nil:
			return x.symOf(mem.Property)
		case mem.Const != nil:
			return x.symOf(mem.Const)
		}
	}
	if c := info.CaseValues[m]; c != nil {
		return x.symOf(c)
	}
	return nil
}

// Returns the symbol a call's function stands for, from what the
// checker recorded about [call], or nil.
func (x *index) callSym(call *types.Call) *symbol {
	switch {
	case call == nil:
		return nil
	case call.Func != nil:
		return x.symOf(call.Func)
	case call.Case != nil:
		return x.symOf(call.Case)
	case call.Struct != nil:
		return x.symOf(call.Struct)
	case call.Enum != nil:
		return x.symOf(call.Enum)
	}
	return nil
}

// Returns the top-level symbol called [name] that code in module [mod]
// can use without a module name, or nil.
func (x *index) topLevel(mod int, name string) *symbol {
	if mod >= 0 && mod < len(x.top) {
		if s := x.top[mod][name]; s != nil {
			return s
		}
	}
	if x.core >= 0 {
		if s := x.top[x.core][name]; s != nil && declPub(s.decl) {
			return s
		}
	}
	return nil
}

// Returns the public symbol called [name] that an import of file [f]
// gives without a prefix, or nil. Imports renamed with `as` give none;
// when several give the name, the first by import name wins, as in the
// checker.
func (x *index) importedTop(f *fileInfo, name string) *symbol {
	if types.BuiltinName(name) {
		return nil
	}
	imps := f.mod.Imports[f.file]
	keys := make([]string, 0, len(imps))
	for key := range imps {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		d := imps[key].Decl
		if d == nil || d.As != nil || !importGives(d, name) {
			continue
		}
		if mod := x.imported(f, key); mod >= 0 {
			if s := x.pubNames(mod)[name]; s != nil {
				return s
			}
		}
	}
	return nil
}

// Returns the public names of module [mod], with those it passes on
// through `export` lines.
func (x *index) pubNames(mod int) map[string]*symbol {
	if names := x.pub[mod]; names != nil {
		return names
	}
	names := map[string]*symbol{}
	x.pub[mod] = names
	for n, s := range x.top[mod] {
		if declPub(s.decl) {
			names[n] = s
		}
	}
	for _, ex := range x.a.prog.Modules[mod].Exports {
		m, ok := x.modIndex[ex.Module]
		if !ok || ex.Decl == nil {
			continue
		}
		for n, s := range x.pubNames(m) {
			if names[n] == nil && importGives(ex.Decl, n) {
				names[n] = s
			}
		}
	}
	return names
}

// Returns the symbol that `module.name` names for module [mod]: a public
// name, or else, for code the checker rejects, a private one.
func (x *index) inModule(mod int, name string) *symbol {
	if s := x.pubNames(mod)[name]; s != nil {
		return s
	}
	return x.top[mod][name]
}

// Reports whether the import [d] gives [name], given its `show` or
// `hide` list.
func importGives(d *ast.Import, name string) bool {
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

// Returns the top-level symbol called [name] that code in file [f] can
// use without a prefix: its module's own, the core module's, or an
// imported one.
func (x *index) visible(f *fileInfo, name string) *symbol {
	if s := x.topLevel(f.modIndex, name); s != nil {
		return s
	}
	return x.importedTop(f, name)
}

// Returns the module that file [f] imports as [name], or -1.
func (x *index) imported(f *fileInfo, name string) int {
	imp := f.mod.Imports[f.file][name]
	if imp == nil || imp.Module == nil {
		return -1
	}
	if i, ok := x.modIndex[imp.Module]; ok {
		return i
	}
	return -1
}

// Reports whether the declaration [d] is public.
func declPub(d ast.Node) bool {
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
	case *ast.ConstDecl:
		return d.Pub
	}
	return false
}

// Records the uses of names in file [f].
func (x *index) uses(f *fileInfo) {
	w := &useWalker{x: x, f: f, info: x.a.info, skip: map[ast.Node]bool{}}
	for _, r := range f.refs {
		if r.decl {
			w.declared = append(w.declared, r.start)
		}
	}
	for _, d := range f.tree.Decls {
		w.decl(d)
	}
}

// Walks a file, recording what each name refers to.
type useWalker struct {
	x    *index
	f    *fileInfo
	info *types.Info

	// Nodes already handled through their parent.
	skip map[ast.Node]bool

	// The offsets of declared names, which aren't uses.
	declared []int

	// The type parameters in scope, by name.
	tparams map[string]*symbol
}

// Walks declaration [d] with its type parameters in scope.
func (w *useWalker) decl(d ast.Decl) {
	switch d := d.(type) {
	case *ast.StructDecl:
		outer := w.withParams(nil, d.TypeParams)
		for _, i := range d.Interfaces {
			w.walk(i)
		}
		for _, f := range d.Fields {
			w.walk(f)
		}
		for _, k := range d.Consts {
			w.walk(k)
		}
		if d.Init != nil {
			w.walk(d.Init)
		}
		w.methods(d.Methods)
		w.tparams = outer
	case *ast.EnumDecl:
		outer := w.withParams(nil, d.TypeParams)
		if d.RawType != nil {
			w.walk(d.RawType)
		}
		for _, i := range d.Interfaces {
			w.walk(i)
		}
		for _, c := range d.Cases {
			w.walk(c)
		}
		for _, k := range d.Consts {
			w.walk(k)
		}
		w.methods(d.Methods)
		w.tparams = outer
	case *ast.InterfaceDecl:
		outer := w.withParams(nil, d.TypeParams)
		for _, s := range d.Supers {
			w.walk(s)
		}
		w.methods(d.Methods)
		w.tparams = outer
	case *ast.ExtensionDecl:
		outer := w.withParams(nil, d.TypeParams)
		w.walk(d.Type)
		for _, k := range d.Consts {
			w.walk(k)
		}
		w.methods(d.Methods)
		w.tparams = outer
	case *ast.FuncDecl:
		outer := w.withParams(nil, d.TypeParams)
		w.walk(d)
		w.tparams = outer
	case *ast.TypeAliasDecl:
		outer := w.withParams(nil, d.TypeParams)
		w.walk(d.Type)
		w.tparams = outer
	default:
		w.walk(d)
	}
}

// Walks the methods [ms], each with its own type parameters in scope.
func (w *useWalker) methods(ms []*ast.FuncDecl) {
	for _, m := range ms {
		outer := w.withParams(w.tparams, m.TypeParams)
		w.walk(m)
		w.tparams = outer
	}
}

// Puts [tps] in scope on top of [base], and returns the type parameters
// in scope before.
func (w *useWalker) withParams(base map[string]*symbol, tps []*ast.TypeParam) map[string]*symbol {
	outer := w.tparams
	if base == nil {
		base = outer
		if len(tps) > 0 {
			base = nil
		}
	}
	scope := map[string]*symbol{}
	for k, v := range base {
		scope[k] = v
	}
	for _, tp := range tps {
		if s := w.x.declAt(w.f.modIndex, tp.Name); s != nil {
			scope[tp.Name.Name] = s
		}
	}
	w.tparams = scope
	return outer
}

// Records a use of [s] at [start, end).
func (w *useWalker) use(start, end int, s *symbol) {
	if s == nil || start < 0 || end > len(w.f.file.Src) {
		return
	}
	if s.file == w.f && s.start == start {
		return
	}
	w.f.refs = append(w.f.refs, ref{start: start, end: end, sym: s})
}

// Records a use of [s] at identifier [id], if its text is in the source.
func (w *useWalker) useIdent(id *ast.Ident, s *symbol) {
	if id == nil || s == nil || !textIs(w.f.file.Src, id.Pos().Offset, id.Name) {
		return
	}
	w.use(id.Pos().Offset, id.Pos().Offset+len(id.Name), s)
}

func (w *useWalker) walk(n ast.Node) {
	inspect(n, func(n ast.Node) bool {
		if w.skip[n] {
			return false
		}
		switch n := n.(type) {
		case *ast.Ident:
			w.ident(n)
		case *ast.MemberExpr:
			w.member(n)
		case *ast.CallExpr:
			w.call(n)
		case *ast.NamedType:
			w.namedType(n)
		case *ast.ImplicitMember:
			w.skip[n.Name] = true
			if c := w.info.CaseValues[n]; c != nil {
				w.useIdent(n.Name, w.x.symOf(c))
			}
		case *ast.FuncDecl:
			w.skip[n.Name] = true
		case *ast.TypeParam:
			w.skip[n.Name] = true
		case *ast.Field:
			w.skip[n.Name] = true
		case *ast.EnumCase:
			w.skip[n.Name] = true
		case *ast.ConstDecl:
			w.skip[n.Name] = true
		case *ast.BreakStmt:
			w.skip[n.Label] = true
		case *ast.ContinueStmt:
			w.skip[n.Label] = true
		case *ast.LabeledStmt:
			w.skip[n.Label] = true
		case *ast.NamePattern:
			if c := w.info.PatternCases[n]; c != nil {
				w.skip[n.Name] = true
				w.useIdent(n.Name, w.x.symOf(c))
			}
		case *ast.CasePattern:
			w.casePattern(n)
		}
		return true
	})
}

// Records what the identifier [id] refers to.
func (w *useWalker) ident(id *ast.Ident) {
	if w.info.Defs[id] != nil {
		return
	}
	if id.Module != "" {
		// A name of an imported module, as in `math.sqrt`, spans the
		// module name too.
		w.moduleUse(id.Pos().Offset, id.Module)
		start := id.EndOffset() - len(id.Name)
		if !textIs(w.f.file.Src, start, id.Name) {
			return
		}
		s := w.x.symOf(w.info.Uses[id])
		if s == nil {
			if mod := w.x.imported(w.f, id.Module); mod >= 0 {
				s = w.x.inModule(mod, id.Name)
			}
		}
		w.use(start, start+len(id.Name), s)
		return
	}
	if u, ok := w.info.Uses[id]; ok {
		w.useIdent(id, w.x.symOf(u))
		return
	}
	w.useIdent(id, w.x.visible(w.f, id.Name))
}

// Records what the member access [m] refers to.
func (w *useWalker) member(m *ast.MemberExpr) {
	w.skip[m.Name] = true
	if s := w.x.memberSym(m); s != nil {
		w.useIdent(m.Name, s)
	}
}

// Records what a call's function and named arguments refer to.
func (w *useWalker) call(e *ast.CallExpr) {
	call := w.info.Calls[e]
	switch fn := e.Fn.(type) {
	case *ast.Ident:
		if _, ok := w.info.Uses[fn]; !ok && call != nil {
			if s := w.x.callSym(call); s != nil {
				w.skip[fn] = true
				if fn.Module != "" {
					w.moduleUse(fn.Pos().Offset, fn.Module)
				}
				start := fn.EndOffset() - len(fn.Name)
				if textIs(w.f.file.Src, start, fn.Name) {
					w.use(start, start+len(fn.Name), s)
				}
			}
		}
	case *ast.MemberExpr:
		if s := w.x.callSym(call); s != nil && w.x.memberSym(fn) == nil {
			w.skip[fn.Name] = true
			w.useIdent(fn.Name, s)
		}
	case *ast.ImplicitMember:
		if call != nil && call.Case != nil {
			w.skip[fn] = true
			w.useIdent(fn.Name, w.x.symOf(call.Case))
		}
	}
	for _, a := range e.Args {
		if a.Name == nil {
			continue
		}
		w.skip[a.Name] = true
		w.useIdent(a.Name, w.argSym(call, a.Name.Name))
	}
}

// Returns the parameter or field called [name] that a named argument of
// [call] sets, or nil.
func (w *useWalker) argSym(call *types.Call, name string) *symbol {
	if call == nil {
		return nil
	}
	switch {
	case call.Func != nil && call.Func.Decl != nil:
		decl := call.Func.Decl
		for _, p := range decl.Params {
			if p.Name != nil && p.Name.Name == name {
				return w.x.paramSym(decl, p.Name)
			}
		}
	case call.Struct != nil:
		if f := call.Struct.Field(name); f != nil {
			return w.x.symOf(f)
		}
	case call.Case != nil:
		for _, f := range call.Case.Fields {
			if f.Name == name && f.Decl != nil {
				return w.x.declAt(modOf(call.Case.Enum.Module), f.Decl.Name)
			}
		}
	}
	return nil
}

// Returns the symbol of parameter [id] of function [decl], or nil.
func (x *index) paramSym(decl *ast.FuncDecl, id *ast.Ident) *symbol {
	if s := x.vars[id]; s != nil {
		return s
	}
	// A clone of a generic function has its own parameter identifiers,
	// at the same places as the original's.
	for _, s := range x.vars {
		if s.kind == symParam && s.start == id.Pos().Offset && s.name == id.Name {
			return s
		}
	}
	return nil
}

// Records what a pattern such as `circle(r)` or `Point(:x, :y)` names.
func (w *useWalker) casePattern(p *ast.CasePattern) {
	w.skip[p.Name] = true
	var fields func(name string) *symbol
	if c := w.info.PatternCases[p]; c != nil {
		w.useIdent(p.Name, w.x.symOf(c))
		fields = func(name string) *symbol {
			for _, f := range c.Fields {
				if f.Name == name && f.Decl != nil {
					return w.x.declAt(modOf(c.Enum.Module), f.Decl.Name)
				}
			}
			return nil
		}
	} else if s := w.info.PatternStructs[p]; s != nil {
		w.useIdent(p.Name, w.x.symOf(s))
		fields = func(name string) *symbol {
			if f := s.Field(name); f != nil {
				return w.x.symOf(f)
			}
			return nil
		}
	}
	for _, a := range p.Args {
		if a.Name == nil {
			continue
		}
		w.skip[a.Name] = true
		// `:x` binds a variable at the field's own name.
		if a.Pattern != nil && a.Pattern.Pos().Offset == a.Name.Pos().Offset {
			continue
		}
		if fields != nil {
			w.useIdent(a.Name, fields(a.Name.Name))
		}
	}
}

// Records a use of the imported module [name] at [start].
func (w *useWalker) moduleUse(start int, name string) {
	if s := w.f.imports[name]; s != nil && textIs(w.f.file.Src, start, name) {
		w.use(start, start+len(name), s)
	}
}

// Records what a written type such as `User` or `models.User` names.
// The checker fills in the module of a type written alone, so the
// source tells whether the prefix is there.
func (w *useWalker) namedType(t *ast.NamedType) {
	src := w.f.file.Src
	start := t.Pos().Offset
	if t.Module != "" && textIs(src, start, t.Module) && strings.HasPrefix(src[start+len(t.Module):], ".") {
		w.moduleUse(start, t.Module)
		start += len(t.Module) + 1
		if !textIs(src, start, t.Name) {
			return
		}
		if mod := w.x.imported(w.f, t.Module); mod >= 0 {
			w.use(start, start+len(t.Name), w.x.inModule(mod, t.Name))
		}
		return
	}
	if !textIs(src, start, t.Name) {
		return
	}
	s := w.tparams[t.Name]
	if s == nil {
		s = w.x.visible(w.f, t.Name)
	}
	if s != nil {
		switch s.kind {
		case symStruct, symEnum, symInterface, symAlias, symHandle, symTypeParam:
			w.use(start, start+len(t.Name), s)
		}
	}
}

// Returns the reference at byte offset [off] of [f], or nil. An offset
// just after a name counts as on it.
func (f *fileInfo) refAt(off int) *ref {
	i := sort.Search(len(f.refs), func(i int) bool { return f.refs[i].end >= off })
	var best *ref
	for ; i < len(f.refs) && f.refs[i].start <= off; i++ {
		r := &f.refs[i]
		if off >= r.start && off <= r.end && (best == nil || off < r.end) {
			best = r
		}
	}
	return best
}

// Returns every reference to [s] across the program's own files, the
// standard library left out, sorted by file and offset.
func (x *index) refsTo(s *symbol) []struct {
	f *fileInfo
	r ref
} {
	var out []struct {
		f *fileInfo
		r ref
	}
	for _, f := range sortedFiles(x.a) {
		for _, r := range f.refs {
			if r.sym == s {
				out = append(out, struct {
					f *fileInfo
					r ref
				}{f, r})
			}
		}
	}
	return out
}
