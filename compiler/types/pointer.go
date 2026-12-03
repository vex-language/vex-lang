package types

import (
	"fmt"

	"github.com/vex-language/vex-lang/compiler/ast"
)

// A pointer to memory C owns, holding numbers of one C type, written
// `Pointer<int32>`. Vex can't tell how far the memory reaches or how long
// it lives, so reading and writing through one is unchecked.
type Pointer struct {
	// The element type as written: a sized number such as `int32`, or
	// `int` or `float`.
	Name string

	// The type Vex code reads and writes elements as: [Int] or [Float],
	// or an optional extern type.
	Elem Type

	// The extern type of the elements of a `Pointer<Db>`, which C fills in
	// as an out-parameter, or nil.
	Handle *Handle

	// The pointer type of the elements of a pointer to pointers, such as
	// the `Pointer<uint8>` of a `Pointer<Pointer<uint8>>`, C's `char **`,
	// or nil.
	Inner *Pointer
}

// Reports whether the elements are C pointers, read and written as
// optionals: those of a `Pointer<Db>` or a `Pointer<Pointer<uint8>>`.
func (p *Pointer) Indirect() bool { return p.Handle != nil || p.Inner != nil }

func (p *Pointer) String() string { return "Pointer<" + p.Name + ">" }

// Returns the C type of the elements, such as `int32_t`.
func (p *Pointer) CElem() string {
	if p.Indirect() {
		return "void *"
	}
	switch p.Name {
	case "int":
		return "int64_t"
	case "float":
		return "double"
	}
	return cNumbers[p.Name]
}

// Reports whether the elements are single bytes, which C strings are made
// of.
func (p *Pointer) Bytes() bool { return !p.Indirect() && (p.Name == "int8" || p.Name == "uint8") }

const pointerHint = "write the C type of its elements, e.g. Pointer<int32>, Pointer<uint8>, Pointer<float64>, an extern type such as Pointer<Db>, or another pointer such as Pointer<Pointer<uint8>>"

// Reports whether `Pointer` means the built-in type here.
func (c *checker) builtinPointer() bool {
	const name = "Pointer"
	return c.structs[name] == nil && c.enums[name] == nil && c.interfaces[name] == nil && c.handles[name] == nil &&
		c.genStructs[name] == nil && c.genEnums[name] == nil && c.genIfaces[name] == nil && c.aliases[name] == nil
}

// Returns the type written as `Pointer<T>`, at [at].
func (c *checker) pointerType(at ast.Node, args []ast.TypeExpr) Type {
	if len(args) != 1 {
		c.errorAt(at, pointerHint, "Pointer takes 1 type argument, found %d", len(args))
		return Invalid
	}
	nt, ok := args[0].(*ast.NamedType)
	if ok && nt.Module == "" && len(nt.Args) == 0 && c.handles[nt.Name] == nil {
		switch name := nt.Name; {
		case name == "int":
			return &Pointer{Name: name, Elem: Int}
		case name == "float", name == "float32", name == "float64":
			return &Pointer{Name: name, Elem: Float}
		case cNumbers[name] != "":
			return &Pointer{Name: name, Elem: Int}
		}
	}
	t := c.resolveType(args[0])
	if h, ok := t.(*Handle); ok {
		return &Pointer{Name: h.Name, Elem: &Optional{Elem: h}, Handle: h}
	}
	if p, ok := t.(*Pointer); ok {
		return &Pointer{Name: c.view.plain(p.String), Elem: &Optional{Elem: p}, Inner: p}
	}
	if t != Invalid {
		c.errorAt(args[0], pointerHint, "a Pointer can't hold %s", t)
	}
	return Invalid
}

// Checks `Pointer<T>(count: n)`, which allocates zeroed C memory for [n]
// elements.
func (c *checker) newPointer(e *ast.CallExpr, want Type) Type {
	call := &Call{Kind: BuiltinCall, Builtin: "Pointer"}
	c.info.Calls[e] = call
	var t Type = Invalid
	switch p, ok := want.(*Pointer); {
	case len(e.TypeArgs) > 0:
		t = c.pointerType(e.Fn, e.TypeArgs)
	case ok:
		t = p
	default:
		c.errorAt(e.Fn, "write its element type: Pointer<int32>(count: 4)", "can't tell what the pointer holds")
	}
	if len(e.Args) != 1 || e.Args[0].Name == nil || e.Args[0].Name.Name != "count" || e.Trailing != nil {
		c.checkArgs(e)
		c.errorAt(e.Fn, "e.g. Pointer<int32>(count: 4)", "Pointer<T>(...) takes one argument, count")
		return t
	}
	call.Args = []ast.Expr{e.Args[0].Value}
	c.assignable(Int, c.expr(e.Args[0].Value, Int), e.Args[0].Value, "argument 'count'")
	return t
}

// Returns the signature of method [name] of pointer [p], or nil.
func pointerMember(p *Pointer, name string) *memberSig {
	switch name {
	case "offset":
		return &memberSig{[]slot{{name: "by", typ: Int}}, p}
	case "free":
		return &memberSig{nil, Void}
	}
	if !p.Bytes() {
		return nil
	}
	switch name {
	case "copyString", "borrowString":
		return &memberSig{nil, String}
	case "copyBytes":
		return &memberSig{[]slot{{name: "count", typ: Int}}, Bytes}
	}
	return nil
}

// Returns the names of the methods of pointer [p].
func pointerMemberNames(p *Pointer) []string {
	names := []string{"offset", "free"}
	if p.Bytes() {
		names = append(names, "copyString", "borrowString", "copyBytes")
	}
	return names
}

// Reports a pointer method that needs byte elements, called on [p].
func (c *checker) pointerMemberError(at ast.Node, p *Pointer, name string) bool {
	switch name {
	case "copyString", "borrowString", "copyBytes":
		c.errorAt(at, fmt.Sprintf("C strings and bytes are read through a Pointer<int8> or Pointer<uint8>, not a %s", p), "'%s' needs a pointer to bytes", name)
		return true
	}
	return false
}
