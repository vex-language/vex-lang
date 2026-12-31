package types

import (
	"fmt"
	"maps"
	"slices"

	"github.com/vex-language/vex-lang/compiler/ast"
	"github.com/vex-language/vex-lang/compiler/lexer"
)

// Reports whether [list] names the built-in [marker], such as `Equatable`
// or `Hashable`, which a struct or enum lists to get == or hashing.
func declares(list []*ast.NamedType, marker string) bool {
	for _, te := range list {
		if te.Module == "" && len(te.Args) == 0 && te.Name == marker {
			return true
		}
	}
	return false
}

// Reports whether [te] names one of the built-in markers.
func isMarker(te *ast.NamedType) bool {
	return te.Module == "" && len(te.Args) == 0 && (te.Name == "Equatable" || te.Name == "Hashable" || te.Name == "Codable" || te.Name == "Identity")
}

// Reports whether the struct asked for == by listing `Equatable`,
// `Hashable` or `Identity`.
func (s *Struct) Equatable() bool {
	return s.Decl != nil && (declares(s.Decl.Interfaces, "Equatable") || declares(s.Decl.Interfaces, "Hashable") || s.DerivesOrder()) || implies(s.Interfaces, "Equatable") || s.IdentityEq()
}

// Reports whether the struct compares and hashes by identity, as `===`
// does, because it or an interface it implements lists `Identity`.
func (s *Struct) IdentityEq() bool {
	return s.Underlying() == nil && (s.identity || implies(s.Interfaces, "Identity"))
}

// Reports whether [list] names the built-in `Identity`, which an
// interface of that name declared in the module hides.
func (c *checker) listsIdentity(list []*ast.NamedType) bool {
	return declares(list, "Identity") && c.interfaces["Identity"] == nil
}

// Reports whether a built-in constraint [have] gives [want]: `Hashable`
// gives `Equatable`, and `Identity` gives both.
func gives(have, want string) bool {
	return have == want || want == "Equatable" && have == "Hashable" || have == "Identity" && (want == "Equatable" || want == "Hashable")
}

// Reports whether one of [ifaces] lists the built-in constraint [name],
// or one that gives it.
func implies(ifaces []*Interface, name string) bool {
	for _, i := range ifaces {
		for _, c := range i.Constraints {
			if gives(c, name) {
				return true
			}
		}
	}
	return false
}

// Reports whether values of interface [i] compare and hash by identity:
// [i] or an interface it extends lists `Identity`.
func identityIface(i *Interface) bool {
	for _, j := range i.All() {
		if slices.Contains(j.Constraints, "Identity") {
			return true
		}
	}
	return false
}

// Reports whether the struct listed `Hashable`, or compares by identity.
func (s *Struct) Hashable() bool {
	return s.Decl != nil && declares(s.Decl.Interfaces, "Hashable") || implies(s.Interfaces, "Hashable") || s.IdentityEq()
}

// Returns the struct's own `fn hash() -> int`, or nil.
func (s *Struct) HashMethod() *Func { return hashMethod(s.Methods) }

// Reports whether the enum asked for == by listing `Equatable` or
// `Hashable`. Enums whose cases carry no values always have ==.
func (e *Enum) Equatable() bool {
	return e.Decl != nil && (declares(e.Decl.Interfaces, "Equatable") || declares(e.Decl.Interfaces, "Hashable")) || implies(e.Interfaces, "Equatable")
}

// Reports whether the enum listed `Hashable`.
func (e *Enum) Hashable() bool {
	return e.Decl != nil && declares(e.Decl.Interfaces, "Hashable") || implies(e.Interfaces, "Hashable")
}

// Returns the enum's own `fn hash() -> int`, or nil.
func (e *Enum) HashMethod() *Func { return hashMethod(e.Methods) }

func hashMethod(ms []*Func) *Func {
	m := memberOf(ms, "hash", ast.Method)
	if m == nil || m.Static || len(m.Params) != 0 || m.Result != Int {
		return nil
	}
	return m
}

// Reports whether [t] can be a field of a struct that hashes its fields:
// a map key type, or a float.
func hashableField(t Type) bool {
	if o, ok := t.(*Optional); ok {
		return hashableField(o.Elem)
	}
	return t == Float || mapKeyType(t)
}

// Checks the structs and enums that list `Equatable` or `Hashable`: their
// fields must have == and hash, unless they write their own.
// Generic types are checked once, on their templates, whose constraints
// then hold for every instance.
func (c *checker) checkEquality() {
	structs := c.info.Structs
	for _, name := range slices.Sorted(maps.Keys(c.genStructs)) {
		if t := c.genStructs[name].tmpl; t != nil {
			structs = append(structs, t)
		}
	}
	for _, s := range structs {
		if s == c.info.Error || s.generic != nil && !s.abstract || !s.Equatable() {
			continue
		}
		// Errors belong in the file that declares the type.
		back := c.enter(s.Decl)
		c.checkStructEquality(s)
		back()
	}
	enums := c.info.Enums
	for _, name := range slices.Sorted(maps.Keys(c.genEnums)) {
		if t := c.genEnums[name].tmpl; t != nil {
			enums = append(enums, t)
		}
	}
	for _, e := range enums {
		if e.generic != nil && !e.abstract {
			continue
		}
		back := c.enter(e.Decl)
		c.checkEnumEquality(e)
		back()
	}
}

// Checks a struct that has ==.
func (c *checker) checkStructEquality(s *Struct) {
	if s.IdentityEq() {
		c.checkIdentity(s.Decl.Name.Name, s.Decl.Name, s.Decl.Interfaces, s.Methods, s.Operator("=="))
		return
	}
	if s.DerivesOrder() && !declares(s.Decl.Interfaces, "Equatable") && !declares(s.Decl.Interfaces, "Hashable") {
		// Checked with the order, which needs ==.
		return
	}
	c.checkEqualFields(s.Decl.Name.Name, s.Decl.Name, s.Fields, s.Operator("==") != nil, s.Hashable(), s.Methods)
}

// Checks an enum that lists what gives it ==.
func (c *checker) checkEnumEquality(e *Enum) {
	if e.Decl != nil && c.listsIdentity(e.Decl.Interfaces) || implies(e.Interfaces, "Identity") {
		c.errorAt(identityAt(e.Decl.Interfaces, e.Decl.Name), "list Equatable to compare the cases and their values", "enum %s can't be Identity: an enum is a value, compared by its case and the values it carries", e.Name)
		return
	}
	if !e.Equatable() {
		return
	}
	var fields []*Field
	for _, cs := range e.Cases {
		fields = append(fields, cs.Fields...)
	}
	c.checkEqualFields(e.Decl.Name.Name, e.Decl.Name, fields, e.Operator("==") != nil, e.Hashable(), e.Methods)
}

// Checks a struct [name], declared at [at], that compares by identity: it
// may not write its own == or hash, which would contradict it.
func (c *checker) checkIdentity(name string, at ast.Node, listed []*ast.NamedType, methods []*Func, eq *Func) {
	why := "it lists Identity"
	if !declares(listed, "Identity") {
		why = "an interface it implements extends Identity"
	}
	if eq != nil && eq.Decl != nil {
		defer c.enter(eq.Decl)()
		c.errorAt(eq.Decl.Name, "remove this operator ==, or stop listing Identity", "%s compares by identity, since %s, so it can't define operator ==", name, why)
	}
	if h := memberOf(methods, "hash", ast.Method); h != nil && h.Decl != nil && len(h.Params) == 0 {
		defer c.enter(h.Decl)()
		c.errorAt(h.Decl.Name, "remove fn hash, which identity gives", "%s hashes by identity, since %s, so it can't define fn hash", name, why)
	}
}

// Returns where [list] names `Identity`, or [def].
func identityAt(list []*ast.NamedType, def ast.Node) ast.Node {
	for _, te := range list {
		if te.Module == "" && len(te.Args) == 0 && te.Name == "Identity" {
			return te
		}
	}
	return def
}

// Checks the [fields] of the type [name], declared at [at], that asked for
// == and, when [hashable], hashing. [ownEq] tells whether it writes its
// own ==, and [methods] are its methods.
func (c *checker) checkEqualFields(name string, at ast.Node, fields []*Field, ownEq, hashable bool, methods []*Func) {
	own := memberOf(methods, "hash", ast.Method)
	if own != nil && hashMethod(methods) == nil {
		defer c.enter(own.Decl)()
		c.errorAt(own.Decl.Name, "write fn hash() -> int", "hash must take no parameters and return int, so maps can use it")
		return
	}
	if hashable && ownEq && own == nil {
		c.errorAt(at, "add fn hash() -> int, e.g. => hash(field)", "%s writes its own ==, so it needs a matching fn hash() -> int to be Hashable", name)
	}
	for _, f := range fields {
		if f.Type == Invalid {
			continue
		}
		where := ast.Node(f.Decl.Name)
		if f.Decl.Type != nil {
			where = f.Decl.Type
		}
		switch {
		case !ownEq && !equatableField(f.Type):
			c.errorAt(where, equalHint(f.Type, "Equatable"), "field '%s' is %s, which has no ==, so %s can't be Equatable", f.Name, f.Type, name)
		case hashable && !ownEq && own == nil && !hashableField(f.Type):
			c.errorAt(where, equalHint(f.Type, "Hashable"), "field '%s' is %s, which can't be hashed, so %s can't be Hashable", f.Name, f.Type, name)
		}
	}
}

// Returns how a field of type [t] could get what [marker] needs.
func equalHint(t Type, marker string) string {
	switch t := t.(type) {
	case *Struct:
		return fmt.Sprintf("list %s on %s too", marker, t.Name)
	case *Enum:
		return fmt.Sprintf("list %s on %s too", marker, t.Name)
	case *TypeParam:
		return fmt.Sprintf("require it: <%s: %s>", t.Name, marker)
	case *Interface:
		if marker == "Hashable" {
			return fmt.Sprintf("make %s extend Identity, so its values hash by identity", t.Name)
		}
		return fmt.Sprintf("make %s extend Identity, so its values compare by identity", t.Name)
	}
	return "write your own operator ==" + map[string]string{"Hashable": " and fn hash() -> int"}[marker]
}

// Returns how a map could use keys of type [t].
func keyHint(t Type) string {
	switch t := t.(type) {
	case *Struct:
		if t.Underlying() != nil {
			return fmt.Sprintf("list Hashable on it: %s: Hashable", t.header())
		}
		return fmt.Sprintf("list Hashable on it: struct %s: Hashable", t.Name)
	case *Enum:
		return fmt.Sprintf("list Hashable on it: enum %s: Hashable", t.Name)
	case *TypeParam:
		return fmt.Sprintf("require it: <%s: Hashable>", t.Name)
	}
	return "use int, string, bool, Bytes, a record of those, or a struct or enum that lists Hashable"
}

// Reports whether the struct or enum whose method is being checked has a
// method `hash` that takes parameters, which a call `hash(x)` then means.
func (c *checker) ownHashWithParams() bool {
	if c.fn == nil {
		return false
	}
	var ms []*Func
	switch {
	case c.fn.Owner != nil:
		ms = c.fn.Owner.Methods
	case c.fn.Enum != nil:
		ms = c.fn.Enum.Methods
	}
	m := memberOf(ms, "hash", ast.Method)
	return m != nil && len(m.Params) > 0
}

// Reports whether [t] can be a field of a type that compares its fields:
// a type with ==, or a function, which compares by identity as `===`
// does, so a closure made anew is never equal to the old one.
func equatableField(t Type) bool {
	switch t := t.(type) {
	case *FuncType:
		return true
	case *Optional:
		return equatableField(t.Elem)
	}
	return comparable(t)
}

// Reports whether values of [t] are references, which `===` can compare.
// A function value compares the code and the variables it captured, so a
// copy is identical to the original.
func reference(t Type) bool {
	switch t := t.(type) {
	case *Struct:
		return t.Underlying() == nil
	case *List, *Map, *Set, *Interface, *Handle, *FuncType:
		return true
	case *Enum:
		return !t.Simple()
	}
	return t == Bytes
}

// Checks `a === b` or `a !== b`. Either side can be an optional, or
// `nil`: two nils are identical, and nil is never identical to an object.
func (c *checker) identity(e *ast.BinaryExpr) Type {
	op := "==="
	if e.Op == lexer.NotEqEq {
		op = "!=="
	}
	first, second := e.X, e.Y
	if isNil(first) {
		first, second = second, first
	}
	x := c.expr(first, nil)
	y := c.expr(second, x)
	if x == Invalid || y == Invalid {
		return Bool
	}
	for _, t := range []Type{x, y} {
		c.noteIdentity(t)
		if !reference(unwrapOpt(t)) {
			c.errorAt(e, "use == to compare values", "'%s' compares references, but %s is a value", op, article(t))
			return Bool
		}
	}
	if bx, by := unwrapOpt(x), unwrapOpt(y); !assignableType(bx, by) && !assignableType(by, bx) {
		c.errorAt(e, "", "can't compare %s and %s with '%s'", x, y, op)
	}
	return Bool
}

// Returns the type inside the optional [t], or [t] itself.
func unwrapOpt(t Type) Type {
	if o, ok := t.(*Optional); ok {
		return o.Elem
	}
	return t
}

// Checks `hash(a, b, ...)`, which combines the hashes of its arguments.
func (c *checker) hashCall(e *ast.CallExpr) Type {
	call := &Call{Kind: BuiltinCall, Builtin: "hash"}
	c.info.Calls[e] = call
	for _, a := range e.Args {
		if a.Name != nil {
			c.errorAt(a.Name, "", "hash doesn't take named arguments")
		}
		t := c.expr(a.Value, nil)
		if t != Invalid && !hashableField(t) {
			c.errorAt(a.Value, equalHint(t, "Hashable"), "%s can't be hashed", t)
		}
		call.Args = append(call.Args, a.Value)
	}
	if e.Trailing != nil {
		c.errorAt(e.Trailing, "", "hash doesn't take a trailing block")
	}
	return Int
}
