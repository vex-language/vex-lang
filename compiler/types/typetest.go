package types

import (
	"fmt"

	"github.com/vex-language/vex-lang/compiler/ast"
	"github.com/vex-language/vex-lang/compiler/lexer"
)

// Checks `x is T` or `x as? T`.
func (c *checker) typeTest(e *ast.TypeTest) Type {
	xt := c.expr(e.X, nil)
	op := "is"
	if e.Cast {
		op = "as?"
	}
	target := c.testTarget(e.Type, testedValue(xt), op, e.X)
	if target != nil {
		c.info.TypeTests[e] = target
	}
	if e.Cast {
		if target == nil {
			return Invalid
		}
		return &Optional{Elem: target}
	}
	return Bool
}

// Returns the type a type test checks the value of [t] against: an
// optional interface value or AnyHashable is unwrapped, and nil never
// holds the tested type.
func testedValue(t Type) Type {
	if o, ok := t.(*Optional); ok {
		if _, iface := o.Elem.(*Interface); iface || o.Elem == AnyHashable {
			return o.Elem
		}
	}
	return t
}

// Resolves [te], the type a value of type [subject] is tested for, and
// returns it, or nil after reporting why it can't be tested. [what] names
// the test in messages and [at] is the tested value.
func (c *checker) testTarget(te ast.TypeExpr, subject Type, what string, at ast.Node) Type {
	if any := c.anyInstance(te); any != nil {
		return c.anyInstanceTarget(te, any, subject, what, at)
	}
	target := c.resolveType(te)
	if target == Invalid || subject == Invalid {
		return nil
	}
	if subject == AnyHashable {
		switch {
		case target == AnyHashable:
			c.errorAt(te, "", "every AnyHashable is an AnyHashable, so this always holds")
			return nil
		case !mapKeyType(target):
			c.errorAt(te, keyHint(target), "an AnyHashable holds only hashable values, and %s isn't one", target)
			return nil
		}
		return target
	}
	iface, ok := subject.(*Interface)
	if !ok {
		c.errorAt(at, "it is always "+article(subject), "'%s' tests an interface value, but this is %s", what, subject)
		return nil
	}
	switch target.(type) {
	case *Struct, *Enum:
		if !implements(target, iface) {
			c.errorAt(te, "", "%s doesn't implement %s, so a %s value is never one", target, iface, iface)
			return nil
		}
	case *Interface:
		if implements(iface, target.(*Interface)) {
			c.errorAt(te, "", "every %s is a %s, so this always holds", iface, target)
			return nil
		}
	default:
		c.errorAt(te, "", "'%s' tests for a struct, enum or interface, found %s", what, target)
		return nil
	}
	return target
}

// Returns the generic struct or enum that [te] names without type
// arguments, as `is ForEach` does, or nil.
func (c *checker) anyInstance(te ast.TypeExpr) *AnyInstance {
	nt, ok := te.(*ast.NamedType)
	if !ok || len(nt.Args) > 0 {
		return nil
	}
	c.qualifyType(nt)
	gs, ge := c.genStructs[nt.Name], c.genEnums[nt.Name]
	name := nt.Name
	if nt.Module != "" {
		m := c.imported(nt.Module)
		if m == nil {
			return nil
		}
		gs, ge, name = m.genStructs[nt.Name], m.genEnums[nt.Name], nt.Module+"."+nt.Name
		if gs != nil && c.private(te, m, c.reach(gs.decl.Pub, gs.decl.Internal, m), kindName(gs.decl)+" '"+nt.Name+"'") ||
			ge != nil && c.private(te, m, c.reach(ge.decl.Pub, ge.decl.Internal, m), "enum '"+nt.Name+"'") {
			return nil
		}
	} else if c.structs[nt.Name] != nil || c.enums[nt.Name] != nil || c.interfaces[nt.Name] != nil || c.aliases[nt.Name] != nil {
		return nil
	}
	switch {
	case gs != nil:
		t := c.structTemplate(gs)
		return &AnyInstance{Name: name, Module: t.Module, tmpl: t, example: typeParamExample(gs.params)}
	case ge != nil:
		t := c.enumTemplate(ge)
		return &AnyInstance{Name: name, Module: t.Module, tmpl: t, example: typeParamExample(ge.params)}
	}
	return nil
}

// Checks a test of [subject] for any instance of the generic type [any].
// Only `is` takes one, since `as?` needs a type to give.
func (c *checker) anyInstanceTarget(te ast.TypeExpr, any *AnyInstance, subject Type, what string, at ast.Node) Type {
	if subject == Invalid {
		return nil
	}
	if what != "is" {
		if what == "as?" {
			what = "'as?'"
		}
		c.errorAt(te, fmt.Sprintf("write its type arguments, e.g. %s<%s>, or test for any instance with 'is %s'", any.Name, any.example, any.Name),
			"%s is generic, so %s needs type arguments", any.Name, what)
		return nil
	}
	if subject == AnyHashable {
		return any
	}
	iface, ok := subject.(*Interface)
	if !ok {
		c.errorAt(at, "it is always "+article(subject), "'%s' tests an interface value, but this is %s", what, subject)
		return nil
	}
	if !implements(any.tmpl, iface) {
		c.errorAt(te, "", "%s doesn't implement %s, so a %s value is never one", any.Name, iface, iface)
		return nil
	}
	return any
}

// A name that a condition shows to have a narrower type.
type narrowing struct {
	v *Var
	t Type
}

// Returns the names [cond] narrows when it holds: each `name is T` it
// requires, directly or through `&&`. Only names that can't change are
// narrowed.
func (c *checker) narrowings(cond ast.Expr) []narrowing {
	switch e := cond.(type) {
	case *ast.BinaryExpr:
		if e.Op == lexer.AndAnd {
			return append(c.narrowings(e.X), c.narrowings(e.Y)...)
		}
	case *ast.TypeTest:
		id, ok := e.X.(*ast.Ident)
		target := c.info.TypeTests[e]
		if !ok || e.Cast || target == nil {
			return nil
		}
		if _, any := target.(*AnyInstance); any {
			return nil
		}
		if v, ok := c.info.Uses[id].(*Var); ok {
			return []narrowing{{v, target}}
		}
	}
	return nil
}

// Opens a scope in which the names [cond] narrows have their narrower
// types; the caller pops it.
func (c *checker) pushNarrowed(cond ast.Expr) {
	ns := c.narrowings(cond)
	c.push()
	for _, n := range ns {
		if n.v.Mutable {
			if c.scope.tested == nil {
				c.scope.tested = map[string]Type{}
			}
			c.scope.tested[n.v.Name] = n.t
			continue
		}
		root := n.v
		if root.Narrows != nil {
			root = root.Narrows
		}
		c.scope.vars[root.Name] = &Var{Name: root.Name, Type: n.t, Kind: root.Kind, Decl: root.Decl, Narrows: root, lit: root.lit}
	}
}

// Returns a hint for a member missing from the interface value [x] when
// [x] is a var that a type test couldn't narrow, or [fallback].
func (c *checker) narrowHint(x ast.Expr, fallback string) string {
	id, ok := x.(*ast.Ident)
	if !ok {
		return fallback
	}
	v, ok := c.info.Uses[id].(*Var)
	if !ok || !v.Mutable {
		return fallback
	}
	for s := c.scope; s != nil; s = s.parent {
		if t, ok := s.tested[v.Name]; ok {
			return fmt.Sprintf("'%s' is a var, so 'is' can't narrow it; write if let x = %s as? %s", v.Name, v.Name, t)
		}
	}
	return fallback
}

// Checks a typed pattern `t: Text` against a value of type [t].
func (c *checker) typedPattern(p *ast.TypedPattern, t Type, b *binder) {
	target := c.testTarget(p.Type, t, "a typed pattern", p)
	if target == nil {
		c.bindInvalid(p, b)
		return
	}
	c.info.PatternTests[p] = target
	c.bindName(b, p.Name, target)
}

// Checks `x.runtimeType`, and `t.name` and `t.declaredAt` on a [TypeType] value, or returns
// nil when [e] is neither. A member of [x]'s own called `runtimeType`
// takes precedence.
func (c *checker) typeMember(e *ast.MemberExpr, x Type, writing bool) Type {
	name := e.Name.Name
	switch {
	case name == "name" && x == TypeType:
		if writing {
			c.errorAt(e.Name, "", "a type's name can't be changed")
		}
		c.info.Members[e] = &Member{Builtin: "type.name"}
		return String
	case name == "declaredAt" && x == TypeType:
		if writing {
			c.errorAt(e.Name, "", "a type's declaredAt can't be changed")
		}
		s := c.sourceLocation()
		if s == nil {
			return nil
		}
		c.declaredAt = true
		c.info.Members[e] = &Member{Builtin: "type.declaredAt"}
		return &Optional{Elem: s}
	case name != "runtimeType" || x == Invalid || x == Void:
		return nil
	}
	switch t := x.(type) {
	case *Struct:
		if t.Field(name) != nil || t.Property(name) != nil || t.Method(name) != nil {
			return nil
		}
	case *Enum:
		if t.Property(name) != nil || t.Method(name) != nil {
			return nil
		}
	case *Interface, *TypeParam:
		if ifaceProperty(x, name) != nil {
			return nil
		}
		if _, m := ifaceMethod(x, name); m != nil {
			return nil
		}
	}
	if writing {
		c.errorAt(e.Name, "", "runtimeType can't be changed")
	}
	c.info.Members[e] = &Member{Builtin: "runtimeType"}
	return TypeType
}

// Checks `AnyHashable(x)`, which wraps the hashable value [x].
func (c *checker) newAnyHashable(e *ast.CallExpr) Type {
	call := &Call{Kind: BuiltinCall, Builtin: "AnyHashable"}
	c.info.Calls[e] = call
	if e.Trailing != nil {
		c.errorAt(e.Trailing, "", "AnyHashable doesn't take a trailing block")
	}
	if len(e.Args) != 1 || e.Args[0].Name != nil {
		c.checkArgs(e)
		c.errorAt(e.Fn, "e.g. AnyHashable(42) or AnyHashable(user.id)", "AnyHashable takes one value")
		return AnyHashable
	}
	a := e.Args[0].Value
	call.Args = []ast.Expr{a}
	if t := c.expr(a, AnyHashable); t != Invalid && t != AnyHashable {
		c.errorAt(a, keyHint(t), "%s can't be hashed, so it can't be an AnyHashable", t)
	}
	return AnyHashable
}
