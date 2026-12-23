package types

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/vex-language/vex-lang/compiler/ast"
)

// A generic interface: its declaration, type parameters and instances.
type genericIface struct {
	decl   *ast.InterfaceDecl
	params []*TypeParam
	insts  map[string]*Interface
	tmpl   *Interface
	failed bool
	ready  bool
}

func (c *checker) declareInterface(d *ast.InterfaceDecl) {
	if c.reserved(d.Name, "an interface") || c.taken(d.Name, "an interface") {
		return
	}
	if len(d.TypeParams) > 0 {
		c.genIfaces[d.Name.Name] = &genericIface{decl: d, insts: map[string]*Interface{}}
		return
	}
	i := &Interface{Name: d.Name.Name, Module: c.mod, Decl: d, Sealed: d.Sealed, Index: len(c.info.Interfaces)}
	c.interfaces[i.Name] = i
	c.info.Interfaces = append(c.info.Interfaces, i)
}

// Returns the type parameters of [g], resolving them on first use, since
// their constraints may name interfaces declared after it.
func (c *checker) ifaceParams(g *genericIface) []*TypeParam {
	if !g.ready {
		g.ready = true
		defer c.enter(g.decl)()
		c.withEnv(nil, func() { g.params = c.typeParams(g.decl.TypeParams) })
	}
	return g.params
}

// Returns [g] as seen by generic code, with its own type parameters.
func (c *checker) ifaceTemplate(g *genericIface) *Interface {
	if g.tmpl == nil {
		c.once(func() {
			params := c.ifaceParams(g)
			g.tmpl = c.instIface(g, paramTypes(params), nil)
		})
	}
	return g.tmpl
}

// Returns the instance of [g] for [args], creating it on first use.
func (c *checker) instIface(g *genericIface, args []Type, at ast.Node) *Interface {
	if !c.coreArgsOK(g, args, at) {
		return nil
	}
	params := c.ifaceParams(g)
	key := typeKey(args)
	if i := g.insts[key]; i != nil {
		return i
	}
	abstract := false
	for _, a := range args {
		abstract = abstract || hasTypeParam(a)
	}
	if !c.deepEnough(at, g.decl.Name.Name, args, abstract) {
		return nil
	}
	defer c.enter(g.decl)()
	i := &Interface{Name: g.decl.Name.Name + "<" + c.instanceArgs(args) + ">", Module: c.mod, Base: g.decl.Name.Name, Args: args, Decl: g.decl, Sealed: g.decl.Sealed, generic: g, abstract: abstract}
	if !abstract {
		i.Decl = ast.Clone(g.decl)
		c.callerDefaults(i.Decl)
		c.register(i.Decl, c.units[g.decl])
		i.Index = len(c.info.Interfaces)
		c.info.Interfaces = append(c.info.Interfaces, i)
	}
	g.insts[key] = i
	c.ifaceMembers(i)
	if !abstract {
		depth := c.depth + 1
		c.jobs = append(c.jobs, func() {
			c.runInstance(depth, g.failed, func() {
				c.withEnv(envOf(params, args), func() { c.ifaceBodies(i) })
			})
		})
	}
	return i
}

// Checks the parameter defaults and bodies of the defaults of an instance
// of a generic interface.
func (c *checker) ifaceBodies(i *Interface) {
	for _, m := range i.Methods {
		if hasBody(m.Decl) && !m.PerType {
			c.paramDefaults(m)
			c.funcBody(m)
		}
	}
}

// Returns the instance of [g] for [args], written as [te].
func (c *checker) genericIfaceInst(te *ast.NamedType, g *genericIface, args []Type) Type {
	params := c.ifaceParams(g)
	if len(args) != len(params) {
		c.errorAt(te, c.hiddenTypeHint(te, takesTypeArgs(len(args)), ""), "%s takes %s, found %d", te.Name, plural(len(params), "type argument"), len(args))
		return Invalid
	}
	for n, p := range params {
		if args[n] == Invalid {
			return Invalid
		}
		if !c.meetsConstraints(p, args[n], te.Args[n], te.Name, bindOf(params, args)) {
			return Invalid
		}
	}
	if i := c.instIface(g, args, te); i != nil {
		return i
	}
	return Invalid
}

// Returns the type names in scope in the members of [i].
func ifaceEnv(i *Interface) map[string]Type {
	var env map[string]Type
	if i.generic != nil {
		env = envOf(i.generic.params, i.Args)
	}
	return withSelf(env, i.SelfType())
}

// Resolves the interfaces [i] extends and its members the first time it is
// needed.
func (c *checker) ifaceMembers(i *Interface) {
	defer c.enter(i.Decl)()
	if i.resolved {
		return
	}
	i.resolved = true
	c.withEnv(ifaceEnv(i), func() {
		for _, te := range i.Decl.Supers {
			if isMarker(te) && c.interfaces[te.Name] == nil {
				switch {
				case te.Name == "Codable":
					c.errorAt(te, "list Codable on each struct or enum", "an interface can extend Equatable and Hashable, but not Codable")
				case slices.Contains(i.Constraints, te.Name):
					c.errorAt(te, "", "%s is listed twice", te.Name)
				default:
					i.Constraints = append(i.Constraints, te.Name)
				}
				continue
			}
			j := c.ifaceRef(te, false, "an interface")
			if j == nil {
				continue
			}
			c.ifaceMembers(j)
			switch {
			case j.Extends(i):
				c.errorAt(te, "", "interface %s can't extend itself", i.Name)
				continue
			case slices.Contains(i.Supers, j):
				c.errorAt(te, "", "%s is listed twice", j.Name)
				continue
			}
			c.checkSealed(te, j, i.Module, "interface "+i.Name, false)
			i.Supers = append(i.Supers, j)
		}
		i.constraint = declConstraintOnly(i.Decl)
		for _, j := range i.Supers {
			i.constraint = i.constraint || j.constraint
		}
		for _, md := range i.Decl.Methods {
			m := &Func{Name: md.Name.Name, Module: i.Module, Decl: md, Iface: i, Static: md.Static}
			if c.memberReserved(md.Name, "a method") {
				continue
			}
			if prev := ifaceClash(i.Methods, m); prev != nil {
				c.errorAt(md.Name, "", "'%s' is already declared on line %d", m.Name, prev.Decl.Pos().Line)
				continue
			}
			if j, prev := c.inheritedClash(i, m); prev != nil {
				c.inheritedDefault(i, m, j, prev)
				continue
			}
			i.Methods = append(i.Methods, m)
			if c.genericMethod(m, true, false) {
				c.methodSignature(m)
			} else {
				c.signature(m)
			}
			if !c.requirementOK(m) {
				continue
			}
			if hasBody(md) {
				c.perTypeDefault(m)
			}
			if hasBody(md) && !i.abstract {
				c.info.FuncOf[md] = m
				c.info.Funcs = append(c.info.Funcs, m)
			}
		}
		for _, m := range i.Methods {
			if m.Decl.Accessor != ast.Setter {
				continue
			}
			if g := ifaceProperty(i, m.Name).Get; g != nil && len(m.Params) == 1 && !Identical(g.Result, m.Params[0].Type) {
				c.errorAt(m.Decl.Params[0].Type, fmt.Sprintf("use %s, the type of the getter", g.Result), "setter '%s' takes %s, but its getter returns %s", m.Name, m.Params[0].Type, g.Result)
			}
		}
	})
}

// Returns the member of [ms] that [m] can't be declared next to: one of
// the same name, unless they are the getter and setter of a property.
func ifaceClash(ms []*Func, m *Func) *Func {
	for _, prev := range ms {
		if prev.Name != m.Name {
			continue
		}
		pair := prev.Decl.Accessor != m.Decl.Accessor && prev.Decl.Accessor != ast.Method && m.Decl.Accessor != ast.Method
		if !pair {
			return prev
		}
	}
	return nil
}

// Returns the interface that [i] extends, and its member, that [m] clashes
// with, if any.
func (c *checker) inheritedClash(i *Interface, m *Func) (*Interface, *Func) {
	for _, s := range i.Supers {
		for _, j := range s.All() {
			if prev := ifaceClash(j.Methods, m); prev != nil {
				return j, prev
			}
		}
	}
	return nil, nil
}

// Returns the interface [te] names, or nil after reporting an error that
// says it must be [what].
func (c *checker) ifaceRef(te *ast.NamedType, quiet bool, what string) *Interface {
	report := func(n ast.Node, hint, format string, args ...any) {
		if !quiet {
			c.errorAt(n, hint, format, args...)
		}
	}
	c.qualifyType(te)
	if te.Module != "" {
		return c.qualifiedIface(te, quiet)
	}
	saved := c.asConstraint
	c.asConstraint = true
	defer func() { c.asConstraint = saved }()
	if c.genIfaces[te.Name] != nil || len(te.Args) > 0 && c.interfaces[te.Name] != nil || c.aliases[te.Name] != nil {
		var t Type
		if quiet {
			c.scratch(false, func() { t = c.resolveType(te) })
		} else {
			t = c.resolveType(te)
		}
		i, _ := t.(*Interface)
		if i == nil && t != Invalid && c.aliases[te.Name] != nil {
			report(te, "only interfaces can be listed after ':'", "'%s' names %s, not an interface", te.Name, t)
		}
		return i
	}
	if i := c.interfaces[te.Name]; i != nil {
		return i
	}
	hint := "only interfaces can be listed after ':'"
	switch {
	case c.structs[te.Name] != nil || c.genStructs[te.Name] != nil:
		report(te, hint, "'%s' is a struct, not an interface", te.Name)
	case c.enums[te.Name] != nil || c.genEnums[te.Name] != nil:
		report(te, hint, "'%s' is an enum, not an interface", te.Name)
	default:
		var names []string
		for n := range c.interfaces {
			names = append(names, n)
		}
		for n := range c.genIfaces {
			names = append(names, n)
		}
		report(te, didYouMean(te.Name, names), "unknown interface '%s'", te.Name)
	}
	return nil
}

func hasBody(fd *ast.FuncDecl) bool { return fd.Body != nil || fd.ExprBody != nil }

// What a struct or enum is checked against when it declares interfaces.
type conformer struct {
	name   string
	node   ast.Node
	kind   string
	decls  []*ast.NamedType
	ifaces *[]*Interface

	// The type's members, to which defaults it doesn't override are added.
	methods *[]*Func

	// Returns the stored field called [name], or nil. Nil for enums.
	field func(name string) *Field

	// Reports whether [m] is declared by the type itself.
	owns func(m *Func) bool

	// The type, which `Self` in the requirements stands for.
	typ Type

	// The module that declares the type, and its declaration.
	mod  *Module
	decl ast.Node

	// Set for instances of generic types, which are checked through their
	// generic form, so mismatches are reported in terms of its type
	// parameters.
	quiet bool
}

// Resolves the interfaces [s] declares and checks that it implements them.
func (c *checker) conformances(s *Struct) {
	defer c.enter(s.Decl)()
	decls := s.Decl.Interfaces
	if s.Decl.Extension {
		c.extensionMarkers(s)
		decls = nil
	}
	c.conform(conformer{
		name: s.Name, node: s.Decl.Name, kind: "struct", decls: decls,
		ifaces: &s.Interfaces, methods: &s.Methods,
		field: func(name string) *Field {
			if f := s.Field(name); f != nil && !f.DebugOnly {
				return f
			}
			return nil
		},
		owns:  func(m *Func) bool { return m.Owner == s },
		typ:   s,
		mod:   s.Module,
		decl:  s.Decl,
		quiet: s.generic != nil && !s.abstract,
	})
}

// Resolves the interfaces [e] declares and checks that it implements them.
func (c *checker) enumConformances(e *Enum) {
	c.conform(conformer{
		name: e.Name, node: e.Decl.Name, kind: "enum", decls: e.Decl.Interfaces,
		ifaces: &e.Interfaces, methods: &e.Methods,
		owns:  func(m *Func) bool { return m.Enum == e },
		quiet: e.generic != nil && !e.abstract,
		typ:   e,
		mod:   e.Module,
		decl:  e.Decl,
	})
}

func (c *checker) conform(t conformer) {
	report := func(n ast.Node, hint, format string, args ...any) {
		if !t.quiet {
			c.errorAt(n, hint, format, args...)
		}
	}
	var listed []*Interface
	for _, te := range t.decls {
		if isMarker(te) && c.interfaces[te.Name] == nil {
			continue
		}
		i := c.ifaceRef(te, t.quiet, "an interface")
		if i == nil {
			continue
		}
		if slices.Contains(listed, i) {
			report(te, "", "%s is listed twice", i.Name)
			continue
		}
		listed = append(listed, i)
		c.ifaceMembers(i)
		c.checkSealed(te, i, t.mod, t.kind+" "+t.name, t.quiet)
		for _, j := range i.All() {
			c.ifaceMembers(j)
			if other := otherFields(*t.ifaces, j); other != nil {
				report(te, "list one interface that both kinds of field implement", "%s %s gets both %s and %s, but a type has only one fields()", t.kind, t.name, other, j)
				continue
			}
			if !slices.Contains(*t.ifaces, j) {
				*t.ifaces = append(*t.ifaces, j)
			}
		}
	}
	// Interfaces come before those they extend, so the defaults they give
	// for inherited members are found first.
	order := slices.Clone(*t.ifaces)
	slices.SortStableFunc(order, func(a, b *Interface) int { return ifaceDepth(b) - ifaceDepth(a) })
	for _, j := range order {
		for _, im := range j.Methods {
			c.conformMember(t, j, im, report)
		}
	}
	if !t.quiet {
		c.extClashes(*t.ifaces, *t.methods, t.owns)
	}
	for _, j := range *t.ifaces {
		for _, f := range j.Exts {
			if f.PerType {
				c.perTypeCopy(t.typ, f)
			}
		}
	}
	for _, m := range *t.methods {
		if m.PerType {
			c.perTypeCopy(t.typ, m)
		}
	}
}

// Reports an error at [te] when [i], or an interface it extends, is sealed
// in a package other than that of [mod], where [what] is declared.
func (c *checker) checkSealed(te *ast.NamedType, i *Interface, mod *Module, what string, quiet bool) {
	if quiet {
		return
	}
	for _, j := range i.All() {
		if j.Sealed && !samePackage(j.Module, mod) {
			where := j.Module.String()
			if j.Module.pkgName != "" {
				where = "package " + j.Module.pkgName
			}
			hint := fmt.Sprintf("move %s into %s, or use an interface that isn't sealed", what, where)
			if j != i {
				c.errorAt(te, hint, "%s extends %s, which is sealed, so only types in %s can implement it", i, j, where)
			} else {
				c.errorAt(te, hint, "%s is sealed, so only types in %s can implement it", j, where)
			}
			return
		}
	}
}

// Checks that the type of [t] provides member [im] of interface [i].
func (c *checker) conformMember(t conformer, i *Interface, im *Func, report func(ast.Node, string, string, ...any)) {
	kind := im.Decl.Accessor
	at := func(m *Func) ast.Node {
		if t.owns(m) {
			return m.Decl.Name
		}
		return t.node
	}
	var f *Field
	if t.field != nil && kind != ast.Method {
		f = t.field(im.Name)
	}
	m := memberOf(*t.methods, im.Name, kind)
	if m != nil && m.gen != nil {
		c.methodSignature(m)
	}
	im = c.forSelf(im, t.typ)
	switch {
	case f != nil:
		if want := memberType(im); !Identical(f.Type, want) {
			report(f.Decl.Name, "", "field '%s' doesn't match %s: expected %s, found %s", f.Name, i.Name, want, f.Type)
		}
		if kind == ast.Setter && (f.Let || f.PrivateSet) {
			what := "a let field"
			if f.PrivateSet {
				what = "private(set)"
			}
			report(f.Decl.Name, "", "field '%s' is %s, so it can't provide the setter %s requires", f.Name, what, i.Name)
		}
	case m == nil && c.subDefault(t, i, im, report):
	case m == nil && hasBody(im.Decl):
		*t.methods = append(*t.methods, im)
	case m == nil && fieldsElem(i) != nil:
		c.deriveFields(t, i, im)
	case m == nil:
		hint := "add " + memberExample(im)
		if kind != ast.Method && t.field != nil {
			hint += fmt.Sprintf(", or a field %s: %s", im.Name, memberType(im))
		}
		report(t.node, hint, "%s doesn't implement %s from %s", t.name, memberDesc(im), i.Name)
	case m.Iface != nil && m != im && hasBody(m.Decl) && hasBody(im.Decl):
		report(t.node, fmt.Sprintf("write its own %s to choose", memberExample(im)), "%s gets a default %s from both %s and %s", t.name, memberDesc(im), m.Iface.Name, i.Name)
	case m.Static && !im.Static:
		report(m.Decl.Name, "remove static", "'%s' can't be static, since it implements %s", m.Name, i.Name)
	case !m.Static && im.Static:
		report(at(m), "make it static: static fn "+m.Name+"(...)", "'%s' must be static, since it implements %s", m.Name, i.Name)
	case (m.gen == nil) != (im.gen == nil):
		report(at(m), "", "'%s' doesn't match %s: expected %s, found %s", m.Name, i.Name, methodDesc(im), methodDesc(m))
	case m.gen != nil && !c.sameGenericMethod(m, im):
		report(at(m), "", "'%s' doesn't match %s: expected %s, found %s", m.Name, i.Name, methodDesc(im), methodDesc(m))
	case m.gen == nil && !implementsType(methodType(m), methodType(im)):
		report(at(m), "", "'%s' doesn't match %s: expected %s, found %s", m.Name, i.Name, memberType(im), memberType(m))
	case m.Async && !im.Async:
		report(at(m), "remove async", "'%s' can't be async, since it implements %s", m.Name, i.Name)
	case !m.Async && im.Async:
		report(at(m), "add async: async fn "+m.Name+"(...)", "'%s' must be async, since it implements %s", m.Name, i.Name)
	}
}

// Describes interface member [m], such as `getter 'size'`.
func memberDesc(m *Func) string {
	kind := map[ast.Accessor]string{ast.Method: "", ast.Getter: "getter ", ast.Setter: "setter "}[m.Decl.Accessor]
	return kind + "'" + m.Name + "'"
}

// Returns the type of [m] as an error shows it: a method's function type,
// or a property's type.
func memberType(m *Func) Type {
	switch m.Decl.Accessor {
	case ast.Getter:
		return m.Result
	case ast.Setter:
		return m.Params[0].Type
	}
	return methodType(m)
}

// Returns how [m] is declared, such as `fn area() -> float` or
// `get size -> int`.
func memberExample(m *Func) string {
	switch m.Decl.Accessor {
	case ast.Getter:
		return "get " + m.Name + " -> " + m.Result.String()
	case ast.Setter:
		return "set " + m.Name + "(" + m.Params[0].Name + ": " + m.Params[0].Type.String() + ")"
	}
	return methodExample(m)
}

// Returns the type of method [m] without its receiver.
// Reports whether a method of type [m] can implement a requirement of
// type [im]: the same type, or one that doesn't throw where [im] may.
func implementsType(m, im *FuncType) bool {
	if m.Throws == nil && im.Throws != nil {
		cp := *im
		cp.Throws = nil
		im = &cp
	}
	return Identical(m, im)
}

func methodType(m *Func) *FuncType {
	ft := &FuncType{Result: m.Result, Throws: m.Throws}
	for _, p := range m.Params {
		ft.Params = append(ft.Params, p.Type)
	}
	return ft
}

// Returns how [m] is declared, such as `fn area() -> float`.
func methodExample(m *Func) string {
	s := "fn " + m.Name + "("
	for i, p := range m.Params {
		if i > 0 {
			s += ", "
		}
		s += p.Name + ": " + p.Type.String()
	}
	s += ")" + throwsString(m.Throws)
	if m.Result != Void {
		s += " -> " + m.Result.String()
	}
	return s
}

// Reports whether a value of type [t] can be used as interface [i].
func implements(t Type, i *Interface) bool {
	switch t := t.(type) {
	case *Interface:
		return t.Extends(i)
	case *Struct:
		return slices.Contains(t.Interfaces, i)
	case *Enum:
		return slices.Contains(t.Interfaces, i)
	case *TypeParam:
		for _, j := range t.Ifaces {
			if j.Extends(i) {
				return true
			}
		}
	}
	return false
}

// Reports whether a value of type [got] can be used where [want] is
// expected: the same type, or a struct used as an interface it implements.
func assignableType(want, got Type) bool {
	if Identical(want, got) {
		return true
	}
	// A plain function can run where an async one is expected: it is
	// called the same way and simply never waits.
	if w, ok := want.(*FuncType); ok && w.Async {
		if g, ok := got.(*FuncType); ok && !g.Async {
			sync := *w
			sync.Async = false
			return Identical(&sync, g)
		}
	}
	i, ok := want.(*Interface)
	return ok && implements(got, i)
}

// Reports whether a [got] list, map or optional can be used where a [want]
// one is expected by copying it with each element converted, as a
// [Circle] can be used as a [Shape]. Nested ones convert the same way, and
// any hashable value converts to an [AnyHashable] holding it.
func convertible(want, got Type) bool {
	if Identical(want, got) {
		return false
	}
	if want == AnyHashable {
		return got != Invalid && mapKeyType(got)
	}
	switch w := want.(type) {
	case *List:
		g, ok := got.(*List)
		return ok && elemConverts(w.Elem, g.Elem)
	case *Map:
		g, ok := got.(*Map)
		return ok && Identical(w.Key, g.Key) && elemConverts(w.Value, g.Value)
	case *Optional:
		g, ok := got.(*Optional)
		switch {
		case !ok || optDepth(want) < optDepth(got):
			return false
		case optDepth(want) > optDepth(got):
			return elemConverts(w.Elem, got)
		}
		return elemConverts(w.Elem, g.Elem)
	}
	return false
}

// Reports whether an element of type [got] converts implicitly to [want]
// inside a copied list or map.
func elemConverts(want, got Type) bool {
	if assignableType(want, got) {
		return true
	}
	if o, ok := want.(*Optional); ok {
		if g, ok := got.(*Optional); ok && optDepth(want) == optDepth(got) {
			return elemConverts(o.Elem, g.Elem)
		}
		return optDepth(want) > optDepth(got) && elemConverts(o.Elem, got)
	}
	return convertible(want, got)
}

// Returns the interfaces whose members are available on a value of type
// [t]: an interface and those it extends, or those a type parameter
// requires.
func ifacesOf(t Type) []*Interface {
	var out []*Interface
	switch t := t.(type) {
	case *Interface:
		out = t.All()
	case *TypeParam:
		for _, i := range t.Ifaces {
			out = append(out, i.All()...)
		}
	}
	return out
}

// Returns the interface method called [name] available on a value of
// type [t], and the interface that declares it.
func ifaceMethod(t Type, name string) (*Interface, *Func) {
	for _, i := range ifacesOf(t) {
		if m := i.Method(name); m != nil {
			return i, m
		}
	}
	return nil, nil
}

// Returns the interface property called [name] available on a value of
// type [t], or nil. Its getter and setter may come from different
// interfaces, one extending the other.
func ifaceProperty(t Type, name string) *Property {
	p := &Property{}
	for _, i := range ifacesOf(t) {
		if q := i.Property(name); q != nil {
			p.Get = cmp.Or(p.Get, q.Get)
			p.Set = cmp.Or(p.Set, q.Set)
		}
	}
	if p.Get == nil && p.Set == nil {
		return nil
	}
	return p
}

// Checks a call of interface method [m] on [recv], or on `self` when
// [recv] is nil.
func (c *checker) ifaceCall(e *ast.CallExpr, m *Func, recv ast.Expr) Type {
	if !m.InTable() && c.fn != nil && c.fn.Iface != nil && (recv == nil || c.isSelf(recv)) {
		c.checkArgs(e)
		c.errorAt(e.Fn, "call it from generic code, where each type's own version is used", "a default method can't call '%s', which only generic code can reach", m.Name)
		return Invalid
	}
	sig := m
	if recv != nil {
		if tp, ok := c.info.Types[recv].(*TypeParam); ok {
			sig = c.forSelf(m, tp)
		}
	}
	if m.gen != nil {
		inst := c.genericRequirement(e, sig, m)
		if inst == nil {
			return Invalid
		}
		sig = inst
	}
	c.info.Calls[e] = &Call{Kind: InterfaceCall, Func: m, Recv: recv, Args: c.bind(e, c.paramSlots(sig), m.Name)}
	return sig.Result
}

// Returns the generic requirement [m], with the signature [sig], for the
// type arguments of the call [e], or nil after an error. Only generic code
// calls it, so no body is made.
func (c *checker) genericRequirement(e *ast.CallExpr, sig, m *Func) *Func {
	args := c.inferTypeArgs(e, m.gen.params, c.paramSlots(sig), sig.Result, nil, m.Name)
	if args == nil {
		return nil
	}
	bound := bindOf(m.gen.params, args)
	cp := *sig
	cp.Params = nil
	for _, p := range sig.Params {
		cp.Params = append(cp.Params, &Param{Name: p.Name, Type: c.substType(p.Type, bound), Default: p.Default, Internal: p.Internal})
	}
	cp.Result = c.substType(sig.Result, bound)
	return &cp
}

// Reports whether [x] is `self`.
func (c *checker) isSelf(x ast.Expr) bool {
	id, ok := x.(*ast.Ident)
	if !ok {
		return false
	}
	v, ok := c.info.Uses[id].(*Var)
	return ok && v.Kind == SelfVar
}

// Returns the type parameter that [x] names, or nil.
func (c *checker) typeParamRef(x ast.Expr) *TypeParam {
	id, ok := x.(*ast.Ident)
	if !ok || id.Module != "" || c.lookupVar(id.Name) != nil {
		return nil
	}
	tp, _ := c.env[id.Name].(*TypeParam)
	return tp
}

// Returns the static requirement [name] of one of the interfaces type
// parameter [tp] must implement, with its signature for [tp], or nils after
// reporting an error at [at].
func (c *checker) staticRequirement(at *ast.Ident, tp *TypeParam) (*Func, *Func) {
	name := at.Name
	for _, i := range tp.Ifaces {
		for _, j := range i.All() {
			im := j.Method(name)
			if im == nil {
				continue
			}
			if !im.Static {
				c.errorAt(at, fmt.Sprintf("call it on a value of type %s", tp.Name), "'%s' isn't a static requirement of %s", name, j.Name)
				return nil, nil
			}
			return im, c.forSelf(im, tp)
		}
	}
	c.errorAt(at, fmt.Sprintf("require an interface with static fn %s: <%s: Name>", name, tp.Name), "%s has no static requirement '%s'", tp.Name, name)
	return nil, nil
}

// Checks `T.name(...)`, a call of a static requirement of one of the
// interfaces type parameter [tp] must implement.
func (c *checker) staticRequirementCall(e *ast.CallExpr, m *ast.MemberExpr, tp *TypeParam, want Type) Type {
	im, sig := c.staticRequirement(m.Name, tp)
	if im == nil {
		c.checkArgs(e)
		return Invalid
	}
	if im.gen != nil {
		if sig = c.genericRequirement(e, sig, im); sig == nil {
			return Invalid
		}
	}
	c.info.Calls[e] = &Call{Kind: StaticCall, Func: im, Args: c.bind(e, c.paramSlots(sig), tp.Name+"."+m.Name.Name)}
	return sig.Result
}

// Returns the names of the methods available on [t], for hints.
func ifaceNames(t Type) []string {
	var names []string
	for _, i := range ifacesOf(t) {
		for _, m := range i.Methods {
			names = append(names, m.Name)
		}
	}
	return names
}

// Checks that [t] meets the constraints of type parameter [p], reporting
// an error at [at] for [callee] when it doesn't.
func (c *checker) meetsConstraints(p *TypeParam, t Type, at ast.Node, callee string, bound map[*TypeParam]Type) bool {
	for _, cst := range p.Constraints {
		if !satisfies(t, cst) {
			hint := constraintHint(cst)
			if cst == "Codable" {
				hint = codableHint(t)
			}
			c.errorAt(at, hint, "%s needs %s to be %s, but %s isn't", callee, p.Name, cst, t)
			return false
		}
	}
	for _, i := range p.Ifaces {
		if i.abstract {
			if !c.coreArgsBound(i, bound, at, callee) {
				return false
			}
			if j, ok := c.substType(i, bound).(*Interface); ok {
				i = j
			}
		}
		if !implements(t, i) {
			hint := ""
			switch s := t.(type) {
			case *Struct:
				hint = fmt.Sprintf("declare it: struct %s: %s", s.Name, i.Name)
			case *Enum:
				hint = fmt.Sprintf("declare it: enum %s: %s", s.Name, i.Name)
			case *List:
				if _, opt := s.Elem.(*Optional); opt && coreIface(i, "Iterable") {
					hint = "a list of optionals isn't an Iterable, since nil from next() ends the loop"
				} else if coreIface(i, "Iterable") {
					hint = fmt.Sprintf("leave the type arguments out, or write %s for %s; a list is used as one", i.Name, p.Name)
				}
			}
			c.errorAt(at, hint, "%s needs %s to implement %s, but %s doesn't", callee, p.Name, i.Name, t)
			return false
		}
	}
	return true
}

// Returns the type parameters of [params] bound to [args], leaving out
// those not known yet.
func bindOf(params []*TypeParam, args []Type) map[*TypeParam]Type {
	m := map[*TypeParam]Type{}
	for i, p := range params {
		if i < len(args) && args[i] != nil {
			m[p] = args[i]
		}
	}
	return m
}

// Returns [t] with the type parameters in [bound] replaced, creating the
// generic instances that needs.
func (c *checker) substType(t Type, bound map[*TypeParam]Type) Type {
	args := func(ts []Type) []Type {
		out := make([]Type, len(ts))
		for i, a := range ts {
			out[i] = c.substType(a, bound)
		}
		return out
	}
	switch t := t.(type) {
	case *TypeParam:
		if r, ok := bound[t]; ok {
			return r
		}
	case *List:
		return &List{Elem: c.substType(t.Elem, bound)}
	case *Map:
		return &Map{Key: c.substType(t.Key, bound), Value: c.substType(t.Value, bound)}
	case *Set:
		return &Set{Elem: c.substType(t.Elem, bound)}
	case *Optional:
		return &Optional{Elem: c.substType(t.Elem, bound)}
	case *Future:
		return &Future{Elem: c.substType(t.Elem, bound), Throws: t.Throws}
	case *Channel:
		return &Channel{Elem: c.substType(t.Elem, bound)}
	case *Stream:
		return &Stream{Elem: c.substType(t.Elem, bound), Controller: t.Controller}
	case *Record:
		var ts []Type
		for _, f := range t.FieldTypes() {
			ts = append(ts, c.substType(f, bound))
		}
		return t.withTypes(ts)
	case *FuncType:
		return &FuncType{Params: args(t.Params), Result: c.substType(t.Result, bound), Throws: t.Throws}
	case *Struct:
		if t.abstract {
			if s := c.instStruct(t.generic, args(t.Args), nil); s != nil {
				return s
			}
		}
	case *Enum:
		if t.abstract {
			if e := c.instEnum(t.generic, args(t.Args), nil); e != nil {
				return e
			}
		}
	case *Interface:
		if t.abstract {
			if i := c.instIface(t.generic, args(t.Args), nil); i != nil {
				return i
			}
		}
	}
	return t
}

// Checks [m], declared by [i] with the name of [prev], a member of [j],
// an interface [i] extends. With a body it is [i]'s default for [prev];
// otherwise it is reported as a clash.
func (c *checker) inheritedDefault(i *Interface, m *Func, j *Interface, prev *Func) {
	md := m.Decl
	if !hasBody(md) || md.Accessor != prev.Decl.Accessor {
		c.errorAt(md.Name, "", "'%s' is already required by %s", m.Name, j.Name)
		return
	}
	if !prev.InTable() || len(md.TypeParams) > 0 || md.Static {
		c.errorAt(md.Name, "leave out the body: each type writes its own", "%s's %s can't have a default", j.Name, memberDesc(prev))
		return
	}
	if prev := memberOf(i.Defaults, m.Name, md.Accessor); prev != nil {
		c.errorAt(md.Name, "", "'%s' is already declared on line %d", m.Name, prev.Decl.Pos().Line)
		return
	}
	c.signature(m)
	if !Identical(methodType(m), methodType(prev)) || m.Async != prev.Async {
		c.errorAt(md.Name, "", "'%s' doesn't match %s: expected %s, found %s", m.Name, j.Name, memberType(prev), memberType(m))
		return
	}
	c.perTypeDefault(m)
	i.Defaults = append(i.Defaults, m)
	if !i.abstract {
		c.info.FuncOf[md] = m
		c.info.Funcs = append(c.info.Funcs, m)
	}
}

// Adds to [t]'s members the default that an interface it implements gives
// for [im], a member of [i] that interface extends, and reports whether
// there is one. Two defaults where neither interface extends the other
// are reported.
func (c *checker) subDefault(t conformer, i *Interface, im *Func, report func(ast.Node, string, string, ...any)) bool {
	var found []*Func
	for _, k := range *t.ifaces {
		if k == i || !k.Extends(i) {
			continue
		}
		if d := memberOf(k.Defaults, im.Name, im.Decl.Accessor); d != nil {
			found = append(found, d)
		}
	}
	// Keeps only the most specific defaults.
	var best []*Func
	for _, d := range found {
		shadowed := false
		for _, e := range found {
			shadowed = shadowed || e != d && e.Iface.Extends(d.Iface)
		}
		if !shadowed {
			best = append(best, d)
		}
	}
	switch len(best) {
	case 0:
		return false
	case 1:
		*t.methods = append(*t.methods, best[0])
	default:
		report(t.node, fmt.Sprintf("write its own %s to choose", memberExample(im)), "%s gets a default %s from both %s and %s", t.name, memberDesc(im), best[0].Iface.Name, best[1].Iface.Name)
	}
	return true
}

// Returns the length of the longest chain of interfaces [i] extends,
// counting itself.
func ifaceDepth(i *Interface) int {
	d := 0
	for _, s := range i.Supers {
		d = max(d, ifaceDepth(s))
	}
	return d + 1
}
