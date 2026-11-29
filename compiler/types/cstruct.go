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
}

// Reports whether [t] is a struct declared with `extern struct`.
func IsExternStruct(t Type) bool {
	s, ok := t.(*Struct)
	return ok && s.Decl != nil && s.Decl.Extern
}

const externFieldHint = "extern struct fields are numbers such as int32, bool, extern structs, extern types and fixed-size arrays such as [4 of int32]"

// Returns the Vex type and C layout of field [fd] of extern struct [s].
func (c *checker) externField(s *Struct, fd *ast.Field) (Type, *CLayout) {
	if fd.Type == nil {
		c.errorAt(fd.Name, fmt.Sprintf("write its type, e.g. %s: int32", fd.Name.Name), "fields of an extern struct need a type, since C lays them out by type")
		return Invalid, nil
	}
	return c.externValue(s, fd.Type)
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
	case IsExternStruct(t):
		return t, &CLayout{}
	}
	switch t := t.(type) {
	case *Handle:
		return t, &CLayout{}
	case *Optional:
		if _, ok := t.Elem.(*Handle); ok {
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
	c.errorAt(te, externFieldHint, "%s can't be a field of extern struct %s", t, s.Name)
	return Invalid, nil
}

// Returns the value a field of type [t] and layout [l], written [te],
// starts with when it is left out: zero, false, nil or a zeroed struct,
// as C zeroes it. Handles that can't be nil have none.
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

// Returns the C array length of [l] and its elements, as in `[4][2]`.
func (l *CLayout) Dims() string {
	s := ""
	for ; l != nil && l.Len > 0; l = l.Elem {
		s += "[" + strconv.Itoa(l.Len) + "]"
	}
	return s
}
