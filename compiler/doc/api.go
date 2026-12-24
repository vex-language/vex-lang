package doc

import (
	"bytes"
	"cmp"
	"encoding/json"
	"io"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/vex-language/vex-lang/compiler/ast"
	"github.com/vex-language/vex-lang/compiler/modules"
	"github.com/vex-language/vex-lang/compiler/types"
)

// The version of the API description's format. It changes only when a
// reader of an older version could misread the output.
const APIVersion = 1

// A description of the public API of a package, as `vex build
// --emit-api` writes it, in the format docs/design/api.schema.json
// describes.
type API struct {
	Version int          `json:"version"`
	Package string       `json:"package"`
	Modules []*APIModule `json:"modules"`
}

// A module of an [API].
type APIModule struct {
	Name         string     `json:"name"`
	Path         string     `json:"path"`
	Doc          string     `json:"doc,omitempty"`
	Links        []*APILink `json:"links,omitempty"`
	Declarations []*APIDecl `json:"declarations"`
}

// A declaration or member of an [APIModule]. Which fields are set
// depends on [APIDecl.Kind].
type APIDecl struct {
	Kind           string          `json:"kind"`
	Name           string          `json:"name"`
	ID             string          `json:"id"`
	Visibility     string          `json:"visibility"`
	Signature      string          `json:"signature"`
	Location       APILocation     `json:"location"`
	Doc            string          `json:"doc,omitempty"`
	Links          []*APILink      `json:"links,omitempty"`
	Deprecated     *APIDeprecation `json:"deprecated,omitempty"`
	ReexportedFrom *string         `json:"reexportedFrom,omitempty"`

	TypeParams   []*APITypeParam `json:"typeParams,omitempty"`
	Conformances []*APIType      `json:"conformances,omitempty"`
	Codable      string          `json:"codable,omitempty"`
	Extern       bool            `json:"extern,omitempty"`
	Union        bool            `json:"union,omitempty"`
	ValueStruct  bool            `json:"valueStruct,omitempty"`
	Sealed       bool            `json:"sealed,omitempty"`

	NonExhaustive  bool       `json:"nonExhaustive,omitempty"`
	RawType        *APIType   `json:"rawType,omitempty"`
	Representation *APIParam  `json:"representation,omitempty"`
	Fields         []*APIDecl `json:"fields,omitempty"`
	Cases          []*APIDecl `json:"cases,omitempty"`
	Members        []*APIDecl `json:"members,omitempty"`

	Static    bool        `json:"static,omitempty"`
	Async     bool        `json:"async,omitempty"`
	Accessor  string      `json:"accessor,omitempty"`
	Unary     bool        `json:"unary,omitempty"`
	Variadic  bool        `json:"variadic,omitempty"`
	Export    bool        `json:"export,omitempty"`
	CName     string      `json:"cName,omitempty"`
	Params    []*APIParam `json:"params,omitempty"`
	Result    *APIType    `json:"result,omitempty"`
	Throws    *APIType    `json:"throws,omitempty"`
	Type      *APIType    `json:"type,omitempty"`
	Setter    string      `json:"setter,omitempty"`
	InitParam bool        `json:"initParam,omitempty"`
	DebugOnly bool        `json:"debugOnly,omitempty"`
	Bits      int         `json:"bits,omitempty"`
	Default   *string     `json:"default,omitempty"`
	Payload   []*APIParam `json:"payload,omitempty"`
	RawValue  *string     `json:"rawValue,omitempty"`
	Value     *string     `json:"value,omitempty"`
	Release   string      `json:"release,omitempty"`
}

// Where a declaration starts: its file relative to the project, as
// `#callerLocation` gives it, and its line and column.
type APILocation struct {
	File   string `json:"file"`
	Line   int    `json:"line"`
	Column int    `json:"column"`
}

// The `@deprecated` attribute of a declaration.
type APIDeprecation struct {
	Message string `json:"message"`
}

// A `[reference]` in a doc comment and what it names.
type APILink struct {
	Ref string `json:"ref"`

	// One of `declaration`, `parameter`, `builtin` or `unresolved`.
	Kind   string     `json:"kind"`
	Target *APITarget `json:"target,omitempty"`
}

// The declaration a [APILink] names.
type APITarget struct {
	Module string `json:"module"`
	ID     string `json:"id"`
}

// A type parameter, the interfaces it must implement and the type it
// takes when none is written or inferred.
type APITypeParam struct {
	Name        string     `json:"name"`
	Constraints []*APIType `json:"constraints,omitempty"`
	Default     *APIType   `json:"default,omitempty"`
}

// A parameter, enum case value or extension type representation.
type APIParam struct {
	Name    string   `json:"name"`
	Type    *APIType `json:"type,omitempty"`
	Default *string  `json:"default,omitempty"`
}

// A type, as a tree a generator can walk. Which fields are set depends
// on [APIType.Kind].
type APIType struct {
	Kind       string           `json:"kind"`
	Module     *string          `json:"module,omitempty"`
	Name       string           `json:"name,omitempty"`
	Args       []*APIType       `json:"args,omitempty"`
	Wrapped    *APIType         `json:"wrapped,omitempty"`
	Element    *APIType         `json:"element,omitempty"`
	Length     int              `json:"length,omitempty"`
	Key        *APIType         `json:"key,omitempty"`
	Value      *APIType         `json:"value,omitempty"`
	Positional []*APIType       `json:"positional,omitempty"`
	Named      []*APIRecordItem `json:"named,omitempty"`
	Params     []*APIType       `json:"params,omitempty"`
	Result     *APIType         `json:"result,omitempty"`
	Throws     *APIType         `json:"throws,omitempty"`
	Async      bool             `json:"async,omitempty"`
	Text       string           `json:"text,omitempty"`
}

// A named field of a record type.
type APIRecordItem struct {
	Name string   `json:"name"`
	Type *APIType `json:"type"`
}

// Returns the API description of the modules of [s], which make up the
// package called [pkg]: the root module first, then the others by path.
func (s *Set) API(pkg string) *API {
	api := &API{Version: APIVersion, Package: pkg}
	mods := slices.Clone(s.Modules)
	sort.SliceStable(mods, func(i, j int) bool {
		if (mods[i].Path == "") != (mods[j].Path == "") {
			return mods[i].Path == ""
		}
		return mods[i].Path < mods[j].Path
	})
	for _, m := range mods {
		am := &APIModule{Name: m.Name, Path: m.Path, Doc: m.Doc, Links: s.links(m, nil, m.Doc), Declarations: []*APIDecl{}}
		for _, d := range append(slices.Clone(m.Decls), m.exports...) {
			am.Declarations = append(am.Declarations, s.apiDecl(m, d))
		}
		sortDecls(am.Declarations)
		api.Modules = append(api.Modules, am)
	}
	retarget(api)
	return api
}

// Points the types that name a declaration of a module the API leaves
// out, such as one under lib/src, at the module that exports it.
func retarget(api *API) {
	listed := map[string]bool{}
	exporter := map[[2]string]string{}
	for _, m := range api.Modules {
		listed[m.Path] = true
	}
	for _, m := range slices.Backward(api.Modules) {
		for _, d := range m.Declarations {
			if d.ReexportedFrom != nil {
				exporter[[2]string{*d.ReexportedFrom, d.Name}] = m.Path
			}
		}
	}
	var visit func(t *APIType)
	visit = func(t *APIType) {
		if t == nil {
			return
		}
		if t.Module != nil && !listed[*t.Module] {
			if p, ok := exporter[[2]string{*t.Module, t.Name}]; ok {
				t.Module = &p
			}
		}
		for _, list := range [][]*APIType{t.Args, t.Positional, t.Params} {
			for _, x := range list {
				visit(x)
			}
		}
		for _, x := range t.Named {
			visit(x.Type)
		}
		for _, x := range []*APIType{t.Wrapped, t.Element, t.Key, t.Value, t.Result, t.Throws} {
			visit(x)
		}
	}
	var decl func(d *APIDecl)
	decl = func(d *APIDecl) {
		for _, tp := range d.TypeParams {
			for _, c := range tp.Constraints {
				visit(c)
			}
			visit(tp.Default)
		}
		for _, x := range d.Conformances {
			visit(x)
		}
		for _, x := range []*APIType{d.RawType, d.Result, d.Throws, d.Type} {
			visit(x)
		}
		for _, list := range [][]*APIParam{d.Params, d.Payload} {
			for _, p := range list {
				visit(p.Type)
			}
		}
		if d.Representation != nil {
			visit(d.Representation.Type)
		}
		for _, list := range [][]*APIDecl{d.Fields, d.Cases, d.Members} {
			for _, x := range list {
				decl(x)
			}
		}
	}
	for _, m := range api.Modules {
		for _, d := range m.Declarations {
			decl(d)
		}
	}
}

// Writes [api] as indented JSON with a final newline.
func WriteAPI(w io.Writer, api *API) error {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(api); err != nil {
		return err
	}
	_, err := w.Write(b.Bytes())
	return err
}

// Sorts declarations by id, then by place, so that the output doesn't
// depend on the order of files.
func sortDecls(list []*APIDecl) {
	slices.SortStableFunc(list, func(a, b *APIDecl) int {
		return cmp.Or(strings.Compare(a.ID, b.ID), strings.Compare(a.Location.File, b.Location.File),
			cmp.Compare(a.Location.Line, b.Location.Line), cmp.Compare(a.Location.Column, b.Location.Column))
	})
}

// Returns the API description of [d], a declaration of [m].
func (s *Set) apiDecl(m *Module, d *Decl) *APIDecl {
	x := &APIDecl{
		Kind:      apiKind(d),
		Name:      d.Name,
		ID:        d.Anchor(),
		Signature: d.Signature,
		Location:  APILocation{File: d.from.source, Line: d.Line, Column: d.col},
		Doc:       d.comment,
		Links:     s.links(m, d, d.comment),
	}
	if d.Deprecated != nil {
		x.Deprecated = &APIDeprecation{Message: *d.Deprecated}
	}
	if d.Parent == nil && d.from.src.Path != m.Path {
		p := d.from.src.Path
		x.ReexportedFrom = &p
	}
	scope := map[string]bool{}
	for p := d.Parent; p != nil; p = p.Parent {
		for _, tp := range typeParamsOf(p.node) {
			scope[tp.Name.Name] = true
		}
	}
	for _, tp := range typeParamsOf(d.node) {
		scope[tp.Name.Name] = true
	}
	t := func(te ast.TypeExpr) *APIType { return d.from.apiType(te, scope) }
	x.TypeParams = d.from.apiTypeParams(typeParamsOf(d.node), scope)

	members := func() {
		for _, mem := range d.Members {
			am := s.apiDecl(m, mem)
			switch am.Kind {
			case "field":
				x.Fields = append(x.Fields, am)
			case "case":
				x.Cases = append(x.Cases, am)
			default:
				x.Members = append(x.Members, am)
			}
		}
		sortDecls(x.Members)
	}

	switch n := d.node.(type) {
	case *ast.StructDecl:
		x.Visibility = visibility(n.Pub, n.Internal)
		x.Extern, x.Union, x.ValueStruct = n.Extern, n.Union, n.ValueStruct
		x.Conformances = apiTypes(d.from.shown(n.Interfaces), t)
		x.Codable = codable(n.Interfaces, n.Methods)
		if n.Extension && len(n.Fields) == 1 {
			f := n.Fields[0]
			x.Representation = &APIParam{Name: f.Name.Name, Type: t(f.Type)}
		}
		members()
		if x.Codable == "derived" && !n.Extension {
			x.Fields = s.wireFields(d, n, x.Fields, t)
		}
	case *ast.EnumDecl:
		x.Visibility = visibility(n.Pub, n.Internal)
		x.Extern, x.NonExhaustive = n.Extern, n.NonExhaustive
		if n.RawType != nil {
			x.RawType = t(n.RawType)
		}
		x.Conformances = apiTypes(d.from.shown(n.Interfaces), t)
		x.Codable = codable(n.Interfaces, n.Methods)
		members()
	case *ast.InterfaceDecl:
		x.Visibility = visibility(n.Pub, n.Internal)
		x.Sealed = n.Sealed
		x.Conformances = apiTypes(d.from.shown(n.Supers), t)
		members()
	case *ast.ExtensionDecl:
		x.Visibility = visibility(n.Pub, n.Internal)
		x.Type = t(n.Type)
		members()
	case *ast.TypeAliasDecl:
		x.Visibility = visibility(n.Pub, n.Internal)
		x.Type = t(n.Type)
	case *ast.ExternTypeDecl:
		x.Visibility = visibility(n.Pub, n.Internal)
		x.CName = n.CName
		x.Release = n.Release
	case *ast.ConstDecl:
		x.Visibility = visibility(n.Pub, n.Internal)
		x.Static = d.Parent != nil
		x.Extern = n.Extern
		x.CName = n.CName
		x.Type = d.from.constType(n, t)
		if !n.Lazy && n.Value != nil {
			v := exprString(n.Value)
			x.Value = &v
		}
	case *ast.FuncDecl:
		s.apiFunc(x, d, n, t)
	case *ast.Field:
		s.apiField(x, n, d.from, t)
	case *ast.EnumCase:
		x.Visibility = "pub"
		for _, f := range n.Fields {
			x.Payload = append(x.Payload, &APIParam{Name: f.Name.Name, Type: t(f.Type)})
		}
		if n.Value != nil {
			v := exprString(n.Value)
			x.RawValue = &v
		}
	}
	return x
}

// Fills in the parts of [x] that describe function [n].
func (s *Set) apiFunc(x *APIDecl, d *Decl, n *ast.FuncDecl, t func(ast.TypeExpr) *APIType) {
	x.Visibility = visibility(n.Pub, n.Internal)
	if d.Parent != nil && d.Parent.Kind == Interface {
		// A requirement is as visible as its interface.
		x.Visibility = visibility(true, false)
		if i, ok := d.Parent.node.(*ast.InterfaceDecl); ok {
			x.Visibility = visibility(i.Pub, i.Internal)
		}
	}
	x.Static, x.Async, x.Variadic = n.Static, n.Async, n.Variadic
	switch {
	case n.Lazy:
		x.Accessor = "lazy"
	case n.Accessor == ast.Getter:
		x.Accessor = "get"
	case n.Accessor == ast.Setter:
		x.Accessor = "set"
	case n.Accessor == ast.Operator:
		x.Unary = strings.HasPrefix(n.Name.Name, "unary ") || len(n.Params) == 0
	}
	if n.Export {
		x.Export = true
		x.CName = n.Name.Name
	}
	if n.Extern {
		x.Extern = true
		x.CName = cmp.Or(n.CName, n.Name.Name)
	}
	for _, p := range n.Params {
		if p.Internal && !d.from.all {
			continue
		}
		ap := &APIParam{Name: p.Name.Name}
		if p.Type != nil {
			ap.Type = t(p.Type)
		}
		if p.Default != nil {
			v := exprString(p.Default)
			ap.Default = &v
		}
		x.Params = append(x.Params, ap)
	}
	if n.Result != nil {
		x.Result = t(n.Result)
	}
	x.Throws = d.from.apiThrows(n.Throws, t)
}

// Fills in the parts of [x] that describe struct field [f].
func (s *Set) apiField(x *APIDecl, f *ast.Field, from *builder, t func(ast.TypeExpr) *APIType) {
	x.Visibility = visibility(f.Pub, f.Internal)
	switch {
	case f.Let:
		x.Setter = "none"
	case f.PrivateSet:
		x.Setter = "private"
	case f.InternalSet && x.Visibility == "pub":
		x.Setter = "internal"
	default:
		x.Setter = x.Visibility
	}
	x.InitParam = f.Pub && !f.Internal || f.PubInit
	x.DebugOnly = f.DebugOnly
	x.Bits = f.Bits
	if f.Type != nil {
		x.Type = t(f.Type)
	} else if f.Default != nil {
		x.Type = from.inferred(f.Default)
	}
	if f.Default != nil {
		v := exprString(f.Default)
		x.Default = &v
	}
}

// Returns every field of Codable struct [n] in declaration order, since
// each is a key of its JSON: the documented ones in [shown], and the
// others with only their name, type and default.
func (s *Set) wireFields(d *Decl, n *ast.StructDecl, shown []*APIDecl, t func(ast.TypeExpr) *APIType) []*APIDecl {
	byName := map[string]*APIDecl{}
	for _, f := range shown {
		byName[f.Name] = f
	}
	var out []*APIDecl
	for _, f := range n.Fields {
		if x := byName[f.Name.Name]; x != nil {
			out = append(out, x)
			continue
		}
		x := &APIDecl{
			Kind:      "field",
			Name:      f.Name.Name,
			ID:        d.Anchor() + "." + anchorText(f.Name.Name),
			Signature: fieldString(f),
			Location:  APILocation{File: d.from.source, Line: f.Pos().Line, Column: f.Pos().Col},
		}
		s.apiField(x, f, d.from, t)
		out = append(out, x)
	}
	return out
}

// Returns how values of a type that lists [ifaces] become JSON: `derived`
// from its fields, `custom` through its own `encode` and `decode`, or ""
// when it isn't Codable.
func codable(ifaces []*ast.NamedType, methods []*ast.FuncDecl) string {
	if !slices.ContainsFunc(ifaces, func(t *ast.NamedType) bool { return t.Module == "" && t.Name == "Codable" }) {
		return ""
	}
	enc := slices.ContainsFunc(methods, func(f *ast.FuncDecl) bool { return f.Name.Name == "encode" && !f.Static })
	dec := slices.ContainsFunc(methods, func(f *ast.FuncDecl) bool { return f.Name.Name == "decode" && f.Static })
	if enc && dec {
		return "custom"
	}
	return "derived"
}

// Returns the kind an [APIDecl] gives [d].
func apiKind(d *Decl) string {
	switch d.Kind {
	case Struct:
		if s, ok := d.node.(*ast.StructDecl); ok && s.Extension {
			return "extensionType"
		}
		return "struct"
	case TypeAlias:
		return "typedef"
	case ExternType:
		return "externType"
	case Func:
		return "function"
	case Const:
		return "constant"
	case Variable:
		return "variable"
	}
	return string(d.Kind)
}

// Returns `pub`, `internal` or `private`.
func visibility(pub, internal bool) string {
	switch {
	case internal:
		return "internal"
	case pub:
		return "pub"
	}
	return "private"
}

// Returns the type parameters a declaration node has, or nil.
func typeParamsOf(n ast.Node) []*ast.TypeParam {
	switch n := n.(type) {
	case *ast.StructDecl:
		return n.TypeParams
	case *ast.EnumDecl:
		return n.TypeParams
	case *ast.InterfaceDecl:
		return n.TypeParams
	case *ast.ExtensionDecl:
		return n.TypeParams
	case *ast.TypeAliasDecl:
		return n.TypeParams
	case *ast.FuncDecl:
		return n.TypeParams
	}
	return nil
}

func apiTypes(list []*ast.NamedType, t func(ast.TypeExpr) *APIType) []*APIType {
	var out []*APIType
	for _, n := range list {
		out = append(out, t(n))
	}
	return out
}

// Returns the links in doc comment [text] of [d] in [m], or of the
// module itself when [d] is nil, sorted and once each.
func (s *Set) links(m *Module, d *Decl, text string) []*APILink {
	var refs []string
	Markdown(text, func(ref string) (string, bool) {
		refs = append(refs, ref)
		return "", true
	})
	slices.Sort(refs)
	refs = slices.Compact(refs)
	var out []*APILink
	for _, ref := range refs {
		l := &APILink{Ref: ref, Kind: "unresolved"}
		if t := s.find(m, d, ref); t != nil {
			l.Kind = "declaration"
			l.Target = &APITarget{Module: t.Module.Path, ID: t.Anchor()}
		} else if s.isParam(d, ref) {
			l.Kind = "parameter"
		} else if s.known[strings.Split(ref, ".")[0]] {
			l.Kind = "builtin"
		}
		out = append(out, l)
	}
	return out
}

// Reports whether [ref] names a parameter of [d] or of a declaration
// holding it.
func (s *Set) isParam(d *Decl, ref string) bool {
	for x := d; x != nil; x = x.Parent {
		if contains(x.Params, ref) {
			return true
		}
	}
	return false
}

// The type names the language gives every module.
var builtinTypes = map[string]bool{
	"int": true, "float": true, "bool": true, "string": true, "void": true, "Error": true,
	"Range": true, "Future": true, "Bytes": true, "Set": true, "AnyHashable": true, "Type": true,
	"Pointer": true, "Channel": true, "Weak": true, "Stream": true, "Codable": true, "Comparable": true, "Equatable": true, "Hashable": true,
	"Identity": true, "Self": true,
	"int8": true, "int16": true, "int32": true, "int64": true,
	"uint8": true, "uint16": true, "uint32": true, "uint64": true, "float32": true, "float64": true,
}

// The names a module can't declare, so that they always mean the
// built-in type.
var reservedTypes = map[string]bool{"int": true, "float": true, "bool": true, "string": true, "void": true, "Error": true}

var (
	coreOnce  sync.Once
	coreTypes map[string]bool
)

// Reports whether the core module, which every module sees, declares a
// type called [name].
func coreType(name string) bool {
	coreOnce.Do(func() {
		coreTypes = map[string]bool{}
		if core, err := modules.LoadStd(modules.CoreName); err == nil {
			for n := range declaredTypes(core) {
				coreTypes[n] = true
			}
		}
	})
	return coreTypes[name]
}

// Returns the names of the types [m] declares.
func declaredTypes(m *modules.Module) map[string]bool {
	out := map[string]bool{}
	for _, tree := range m.Trees {
		for _, d := range tree.Decls {
			switch d := d.(type) {
			case *ast.StructDecl:
				out[d.Name.Name] = true
			case *ast.EnumDecl:
				out[d.Name.Name] = true
			case *ast.InterfaceDecl:
				out[d.Name.Name] = true
			case *ast.TypeAliasDecl:
				out[d.Name.Name] = true
			case *ast.ExternTypeDecl:
				out[d.Name.Name] = true
			}
		}
	}
	return out
}

// Returns the module that declares type [name] for [m]: [m] itself or a
// module it exports, or nil.
func declaringModule(m *modules.Module, name string, seen map[*modules.Module]bool) *modules.Module {
	if m == nil || seen[m] {
		return nil
	}
	seen[m] = true
	if declaredTypes(m)[name] {
		return m
	}
	for _, ex := range m.Exports {
		if passes(ex.Decl, name) {
			if found := declaringModule(ex.Module, name, seen); found != nil {
				return found
			}
		}
	}
	return nil
}

// Returns the path of the module that declares the type called [name]
// written without a module in this builder's file.
func (b *builder) typeModule(name string) string {
	if found := declaringModule(b.src, name, map[*modules.Module]bool{}); found != nil {
		return found.Path
	}
	if coreType(name) {
		return "vex:" + modules.CoreName
	}
	keys := make([]string, 0, len(b.imports))
	for k := range b.imports {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		if found := declaringModule(b.imports[k].Module, name, map[*modules.Module]bool{}); found != nil {
			return found.Path
		}
	}
	return b.src.Path
}

// Returns type [te] as written in this builder's file, where the names in
// [scope] are type parameters.
func (b *builder) apiType(te ast.TypeExpr, scope map[string]bool) *APIType {
	t := func(x ast.TypeExpr) *APIType { return b.apiType(x, scope) }
	switch te := te.(type) {
	case nil:
		return nil
	case *ast.NamedType:
		var args []*APIType
		for _, a := range te.Args {
			args = append(args, t(a))
		}
		if te.Module != "" && te.Module[0] != 0 {
			path := te.Module
			if imp := b.imports[te.Module]; imp != nil {
				path = imp.Module.Path
				if found := declaringModule(imp.Module, te.Name, map[*modules.Module]bool{}); found != nil {
					path = found.Path
				}
			}
			return &APIType{Kind: "named", Module: &path, Name: te.Name, Args: args}
		}
		switch {
		case len(args) == 0 && scope[te.Name]:
			return &APIType{Kind: "typeParam", Name: te.Name}
		case reservedTypes[te.Name]:
			return &APIType{Kind: "builtin", Name: te.Name, Args: args}
		}
		if found := declaringModule(b.src, te.Name, map[*modules.Module]bool{}); found == nil && builtinTypes[te.Name] {
			return &APIType{Kind: "builtin", Name: te.Name, Args: args}
		}
		path := b.typeModule(te.Name)
		return &APIType{Kind: "named", Module: &path, Name: te.Name, Args: args}
	case *ast.OptionalType:
		return &APIType{Kind: "optional", Wrapped: t(te.Elem)}
	case *ast.ListType:
		return &APIType{Kind: "list", Element: t(te.Elem)}
	case *ast.ArrayType:
		return &APIType{Kind: "array", Length: te.Len, Element: t(te.Elem)}
	case *ast.MapType:
		return &APIType{Kind: "map", Key: t(te.Key), Value: t(te.Value)}
	case *ast.RecordType:
		r := &APIType{Kind: "record"}
		for _, p := range te.Positional {
			r.Positional = append(r.Positional, t(p))
		}
		for _, f := range te.Named {
			r.Named = append(r.Named, &APIRecordItem{Name: f.Name.Name, Type: t(f.Type)})
		}
		return r
	case *ast.FuncType:
		f := &APIType{Kind: "function", Async: te.Async, Result: t(te.Result)}
		for _, p := range te.Params {
			f.Params = append(f.Params, t(p))
		}
		f.Throws = b.apiThrows(te.Throws, t)
		return f
	}
	return &APIType{Kind: "opaque", Text: ast.TypeString(te)}
}

// Returns the error type of [th], the built-in Error for a plain
// `throws`, or nil when it is nil.
func (b *builder) apiThrows(th *ast.Throws, t func(ast.TypeExpr) *APIType) *APIType {
	switch {
	case th == nil:
		return nil
	case th.Type == nil:
		return &APIType{Kind: "builtin", Name: "Error"}
	}
	return t(th.Type)
}

func (b *builder) apiTypeParams(tps []*ast.TypeParam, scope map[string]bool) []*APITypeParam {
	var out []*APITypeParam
	for _, tp := range tps {
		x := &APITypeParam{Name: tp.Name.Name}
		for _, c := range tp.Constraints {
			x.Constraints = append(x.Constraints, b.apiType(c, scope))
		}
		if tp.Default != nil {
			x.Default = b.apiType(tp.Default, scope)
		}
		out = append(out, x)
	}
	return out
}

// Returns the type of constant or variable [k]: as written, or as
// inferred from its value.
func (b *builder) constType(k *ast.ConstDecl, t func(ast.TypeExpr) *APIType) *APIType {
	if k.Type != nil {
		return t(k.Type)
	}
	if k.Value == nil {
		return nil
	}
	return b.inferred(k.Value)
}

// Returns the type of [e], the value of a field or constant declared
// without a type: that of its literal, or the one the checker found.
func (b *builder) inferred(e ast.Expr) *APIType {
	if lt := literalType(e); lt != "" {
		return &APIType{Kind: "builtin", Name: lt}
	}
	if b.info != nil {
		if t := b.info.Types[e]; t != nil && t != types.Invalid {
			return checkedType(t)
		}
	}
	return &APIType{Kind: "opaque", Text: exprString(e)}
}

// Returns a type the checker found as an [APIType].
func checkedType(t types.Type) *APIType {
	named := func(m *types.Module, name, base string, args []types.Type) *APIType {
		if base != "" {
			name = base
		}
		path := ""
		if m != nil {
			path = m.Path
		}
		return &APIType{Kind: "named", Module: &path, Name: name, Args: checkedTypes(args)}
	}
	switch t := t.(type) {
	case *types.Basic:
		return &APIType{Kind: "builtin", Name: t.String()}
	case *types.TypeParam:
		return &APIType{Kind: "typeParam", Name: t.Name}
	case *types.Optional:
		return &APIType{Kind: "optional", Wrapped: checkedType(t.Elem)}
	case *types.List:
		return &APIType{Kind: "list", Element: checkedType(t.Elem)}
	case *types.Map:
		return &APIType{Kind: "map", Key: checkedType(t.Key), Value: checkedType(t.Value)}
	case *types.Set:
		return &APIType{Kind: "builtin", Name: "Set", Args: []*APIType{checkedType(t.Elem)}}
	case *types.Future:
		return &APIType{Kind: "builtin", Name: "Future", Args: []*APIType{checkedType(t.Elem)}}
	case *types.Channel:
		return &APIType{Kind: "builtin", Name: "Channel", Args: []*APIType{checkedType(t.Elem)}}
	case *types.Weak:
		return &APIType{Kind: "builtin", Name: "Weak", Args: []*APIType{checkedType(t.Elem)}}
	case *types.Stream:
		return &APIType{Kind: "builtin", Name: "Stream", Args: []*APIType{checkedType(t.Elem)}}
	case *types.Record:
		r := &APIType{Kind: "record", Positional: checkedTypes(t.Positional)}
		for _, f := range t.Named {
			r.Named = append(r.Named, &APIRecordItem{Name: f.Name, Type: checkedType(f.Type)})
		}
		return r
	case *types.FuncType:
		f := &APIType{Kind: "function", Async: t.Async, Params: checkedTypes(t.Params)}
		if t.Result != nil && t.Result != types.Void {
			f.Result = checkedType(t.Result)
		}
		if t.Throws != nil {
			f.Throws = checkedType(t.Throws)
		}
		return f
	case *types.Struct:
		return named(t.Module, t.Name, t.Base, t.Args)
	case *types.Enum:
		return named(t.Module, t.Name, t.Base, t.Args)
	case *types.Interface:
		return named(t.Module, t.Name, "", nil)
	}
	return &APIType{Kind: "opaque", Text: t.String()}
}

func checkedTypes(list []types.Type) []*APIType {
	var out []*APIType
	for _, t := range list {
		out = append(out, checkedType(t))
	}
	return out
}
