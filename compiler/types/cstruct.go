package types

import (
	"fmt"
	"strconv"

	"github.com/vex-language/vex-lang/compiler/ast"
)

// The C layout of a field of an extern struct, or of an element of one of
// its fixed-size arrays.
type CLayout struct {
	// The C type of a number, such as `int32_t`; empty for other values.
	Number string

	// The length of a fixed-size array, whose elements have the layout
	// [Elem]; 0 for other values.
	Len  int
	Elem *CLayout

	// The width of a bitfield; 0 for other values.
	Bits int
}

// Reports whether [t] is a struct declared with `extern struct`.
func IsExternStruct(t Type) bool {
	s, ok := t.(*Struct)
	return ok && s.Decl != nil && s.Decl.Extern
}

// Reports whether [t] is a union declared with `extern union`.
func IsExternUnion(t Type) bool {
	s, ok := t.(*Struct)
	return ok && s.Decl != nil && s.Decl.Union
}

// Reports whether [t] is an enum declared with `extern enum`.
func IsExternEnum(t Type) bool {
	e, ok := t.(*Enum)
	return ok && e.Decl != nil && e.Decl.Extern
}

const externFieldHint = "extern struct fields are numbers such as int32, bool, extern structs, unions and enums, extern types, pointers and fixed-size arrays such as [4 of int32]"

// Returns the Vex type and C layout of field [fd] of extern struct [s].
func (c *checker) externField(s *Struct, fd *ast.Field) (Type, *CLayout) {
	if fd.Type == nil {
		c.errorAt(fd.Name, fmt.Sprintf("write its type, e.g. %s: int32", fd.Name.Name), "fields of an extern struct need a type, since C lays them out by type")
		return Invalid, nil
	}
	t, l := c.externValue(s, fd.Type)
	if fd.Bits > 0 && l != nil {
		size := map[string]int{"int8_t": 8, "uint8_t": 8, "int16_t": 16, "uint16_t": 16, "int32_t": 32, "uint32_t": 32, "int64_t": 64, "uint64_t": 64}[l.Number]
		if t == Bool && l.Len == 0 {
			l.Number, size = "bool", 1
		}
		switch {
		case size == 0:
			c.errorAt(fd.Type, "use a C integer type, e.g. uint32", "a bitfield must be an integer or bool, not %s", ast.TypeString(fd.Type))
			return Invalid, nil
		case fd.Bits > size:
			c.errorAt(fd.Type, fmt.Sprintf("use at most %d bits, or a wider type", size), "%s has only %d bits, so it can't hold a %d-bit field", ast.TypeString(fd.Type), size, fd.Bits)
			return Invalid, nil
		}
		l.Bits = fd.Bits
	}
	return t, l
}

// Returns the Vex type and C layout of [te], written in extern struct [s].
func (c *checker) externValue(s *Struct, te ast.TypeExpr) (Type, *CLayout) {
	if at, ok := te.(*ast.ArrayType); ok {
		elem, l := c.externValue(s, at.Elem)
		if l == nil {
			return Invalid, nil
		}
		return &List{Elem: elem}, &CLayout{Len: at.Len, Elem: l}
	}
	if lt, ok := te.(*ast.ListType); ok {
		c.errorAt(te, fmt.Sprintf("use a fixed-size array, e.g. [4 of %s]", ast.TypeString(lt.Elem)), "lists can't be fields of an extern struct, since C structs have a fixed size")
		return Invalid, nil
	}
	t, num := c.nativeType(te, true)
	switch {
	case t == Invalid:
		return Invalid, nil
	case num != "":
		return t, &CLayout{Number: num}
	case t == Int:
		return t, &CLayout{Number: "int64_t"}
	case t == Float:
		return t, &CLayout{Number: "double"}
	case t == Bool:
		return t, &CLayout{}
	case IsExternStruct(t), IsExternEnum(t):
		return t, &CLayout{}
	}
	if c.releasedError(te, t, "a field of an extern struct") {
		return Invalid, nil
	}
	switch t := t.(type) {
	case *Handle, *Pointer:
		return t, &CLayout{}
	case *Optional:
		switch t.Elem.(type) {
		case *Handle, *Pointer:
			return t, &CLayout{}
		}
		if IsExternStruct(t.Elem) {
			c.errorAt(te, "drop the ?", "%s can't be nil, since a C struct is always there", t)
			return Invalid, nil
		}
	case *Struct:
		c.errorAt(te, "declare it with extern struct", "%s isn't an extern struct, so C doesn't know its layout", t)
		return Invalid, nil
	}
	kind := "struct"
	if s.Decl.Union {
		kind = "union"
	}
	c.errorAt(te, externFieldHint, "%s can't be a field of extern %s %s", t, kind, s.Name)
	return Invalid, nil
}

// Returns the value a field of type [t] and layout [l], written [te],
// starts with when it is left out: zero, false, nil or a zeroed struct,
// as C zeroes it. Handles and pointers that can't be nil have none.
func zeroValue(te ast.TypeExpr, t Type, l *CLayout, at ast.Span) ast.Expr {
	switch {
	case l.Len > 0:
		elem := zeroValue(te.(*ast.ArrayType).Elem, t.(*List).Elem, l.Elem, at)
		if elem == nil {
			return nil
		}
		lit := &ast.ListLit{Span: at}
		for range l.Len {
			lit.Elems = append(lit.Elems, elem)
		}
		return lit
	case t == Int:
		return &ast.IntLit{Span: at, Value: "0"}
	case t == Float:
		return &ast.FloatLit{Span: at, Value: "0.0"}
	case t == Bool:
		return &ast.BoolLit{Span: at}
	}
	switch t.(type) {
	case *Optional:
		return &ast.NilLit{Span: at}
	case *Struct:
		if nt, ok := te.(*ast.NamedType); ok {
			return &ast.CallExpr{Span: at, Fn: &ast.Ident{Span: at, Name: nt.Name, Module: nt.Module}}
		}
	}
	return nil
}

// Reports extern structs that hold themselves through fixed-size arrays.
// Those holding themselves directly are reported with other structs.
func (c *checker) checkExternCycles() {
	for _, s := range c.info.Structs {
		if !IsExternStruct(s) || s.Module != c.mod {
			continue
		}
		seen := map[*Struct]bool{}
		var reaches func(from *Struct, viaArray bool) bool
		reaches = func(from *Struct, viaArray bool) bool {
			for _, f := range from.Fields {
				if f.C == nil {
					continue
				}
				t, arr := f.Type, false
				for l, ok := t.(*List); ok; l, ok = t.(*List) {
					t, arr = l.Elem, true
				}
				inner, ok := t.(*Struct)
				if !ok || !IsExternStruct(inner) {
					continue
				}
				if inner == s && (viaArray || arr) {
					return true
				}
				if !seen[inner] {
					seen[inner] = true
					if reaches(inner, viaArray || arr) {
						return true
					}
				}
			}
			return false
		}
		if reaches(s, false) {
			back := c.enter(s.Decl)
			c.errorAt(s.Decl.Name, "hold a list of it in a struct that isn't extern", "extern struct '%s' contains itself, so C could never lay it out", s.Name)
			back()
			for _, f := range s.Fields {
				if f.Decl.Default == nil {
					f.Default = nil
				}
			}
		}
	}
}

// Returns what follows the name of a C field with layout [l]: the
// lengths of an array, as in `[4][2]`, or the width of a bitfield.
func (l *CLayout) Suffix() string {
	if l.Bits > 0 {
		return " : " + strconv.Itoa(l.Bits)
	}
	s := ""
	for ; l != nil && l.Len > 0; l = l.Elem {
		s += "[" + strconv.Itoa(l.Len) + "]"
	}
	return s
}

// Declares field [fd] of extern union [s]: a getter and a setter reading
// and writing the storage all its fields share.
func (c *checker) unionMember(s *Struct, fd *ast.Field) {
	switch {
	case fd.Default != nil:
		c.errorAt(fd.Default, "remove the value, and set the field after creating the union", "fields of an extern union start at zero")
	case fd.Let || fd.PrivateSet:
		c.errorAt(fd.Name, "remove it", "fields of an extern union share their storage, so they can't be let or private(set)")
	}
	if fd.PubInit {
		c.errorAt(fd.Name, "remove pub(init), and set the field after creating the union", "an extern union is created with all its fields zero, so '%s' can't be pub(init)", fd.Name.Name)
	}
	for _, m := range s.Members {
		if m.Name == fd.Name.Name {
			c.errorAt(fd.Name, "", "field '%s' is already declared on line %d", m.Name, m.Decl.Pos().Line)
			return
		}
	}
	t, l := c.externField(s, fd)
	if l == nil {
		return
	}
	m := &Field{Name: fd.Name.Name, Type: t, Owner: s, Decl: fd, C: l}
	s.Members = append(s.Members, m)
	at := fd.Name.Span
	known := &ast.KnownType{Span: at, Type: t}
	get := &ast.FuncDecl{Span: fd.Span, Pub: fd.Pub, Name: fd.Name, Accessor: ast.Getter, Result: known}
	set := &ast.FuncDecl{Span: fd.Span, Pub: fd.Pub, Name: fd.Name, Accessor: ast.Setter,
		Params: []*ast.Param{{Span: at, Name: &ast.Ident{Span: at, Name: "value"}, Type: known}}}
	for _, d := range []*ast.FuncDecl{get, set} {
		c.units[d] = c.units[s.Decl]
		c.addMethod(s, &Func{Name: m.Name, Decl: d, Owner: s, Member: m})
	}
}

// Checks extern constant [k], whose value C gives when the program starts.
func (c *checker) externConst(k *Const) {
	k.Type, k.CType = c.nativeType(k.Decl.Type, true)
	switch k.Type {
	case Invalid:
		return
	case Int, Float, Bool, String:
	default:
		c.errorAt(k.Decl.Type, "C constants are numbers, bool or string", "an extern constant can't be %s", k.Type)
		k.Type = Invalid
		return
	}
	c.info.Consts = append(c.info.Consts, k)
}
