package types

import (
	"fmt"

	"github.com/vex-language/vex-lang/compiler/ast"
)

// Returns T when [i] is the core interface `Fields<T>`, or nil.
func fieldsElem(i *Interface) Type {
	if !coreIface(i, "Fields") || len(i.Args) != 1 {
		return nil
	}
	return i.Args[0]
}

// Reports whether [t] holds a [want] inside an optional, list, set or map,
// where a derived `fields()` can't reach it.
func wrapsElem(want, t Type) bool {
	switch t := t.(type) {
	case *Optional:
		return assignableType(want, t.Elem) || wrapsElem(want, t.Elem)
	case *List:
		return assignableType(want, t.Elem) || wrapsElem(want, t.Elem)
	case *Set:
		return assignableType(want, t.Elem) || wrapsElem(want, t.Elem)
	case *Map:
		return assignableType(want, t.Key) || assignableType(want, t.Value) || wrapsElem(want, t.Key) || wrapsElem(want, t.Value)
	}
	return false
}

// Gives the type of [t] the generated `fn fields() -> [T]` of the
// interface [i], `Fields<T>`, which [im] requires: a list of the stored
// fields whose type is a T, in declaration order. Enums, which have no
// stored fields, list none. A field holding a T inside an optional or a
// collection is an error, since leaving it out would go unnoticed.
func (c *checker) deriveFields(t conformer, i *Interface, im *Func) {
	elem := fieldsElem(i)
	s, _ := t.typ.(*Struct)
	at := t.node.(*ast.Ident).Span
	lit := &ast.ListLit{Span: at}
	if s != nil {
		for _, f := range s.Fields {
			switch {
			case f.Type == nil || f.Type == Invalid:
			case assignableType(elem, f.Type):
				lit.Elems = append(lit.Elems, &ast.MemberExpr{Span: at, X: &ast.Ident{Span: at, Name: "self"}, Name: &ast.Ident{Span: at, Name: f.Name}})
			case wrapsElem(elem, f.Type):
				where := ast.Node(f.Decl.Name)
				if f.Decl.Type != nil {
					where = f.Decl.Type
				}
				c.errorAt(where, fmt.Sprintf("keep each %s in a field of its own, or write fn fields() -> [%s] yourself", elem, elem),
					"%s can't list field '%s' of type %s, since it holds %s inside it", i, f.Name, f.Type, article(elem))
			}
		}
	}
	decl := t.decl
	md := &ast.FuncDecl{Span: ast.Span{Start: decl.Pos(), End: decl.EndOffset()}, Name: &ast.Ident{Span: at, Name: im.Name}, Result: &ast.KnownType{Span: at, Type: im.Result}, ExprBody: lit}
	c.units[md] = c.units[decl]
	if s != nil {
		m := &Func{Name: im.Name, Decl: md, Owner: s}
		if !s.abstract {
			c.info.FuncOf[md] = m
		}
		c.addMethod(s, m)
		return
	}
	e := t.typ.(*Enum)
	m := &Func{Name: im.Name, Decl: md, Enum: e}
	c.addEnumMethod(e, m)
}

// Returns the `Fields<U>` among [ifaces] when [i] is a `Fields<T>` with
// another element type, or nil.
func otherFields(ifaces []*Interface, i *Interface) *Interface {
	if fieldsElem(i) == nil {
		return nil
	}
	for _, j := range ifaces {
		if fieldsElem(j) != nil && j != i {
			return j
		}
	}
	return nil
}
