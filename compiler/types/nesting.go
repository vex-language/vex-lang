package types

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/vex-language/vex-lang/compiler/ast"
	"github.com/vex-language/vex-lang/compiler/lexer"
)

// Returns how many optionals wrap [t]: 2 for `int??`.
func optDepth(t Type) (n int) {
	for o, ok := t.(*Optional); ok; o, ok = o.Elem.(*Optional) {
		n++
	}
	return n
}

// Reports whether [e], a `?.` step, a `try?` or a list item beside a nil,
// makes a [t] optional even when it already is. In generic code a T is made
// a T?, and so it is in the instances where T is an optional.
func (c *checker) addsLevel(e ast.Expr, t Type) bool {
	site := recvSite{c.file, e.EndOffset()}
	if _, ok := t.(*TypeParam); ok {
		if c.typeParamSteps == nil {
			c.typeParamSteps = map[recvSite]bool{}
		}
		c.typeParamSteps[site] = true
	}
	return c.typeParamSteps[site]
}

// Records that [e] inferred an optional for type parameters its [result]
// is built from, so a T? of that T is now a T??.
func (c *checker) noteInferred(e *ast.CallExpr, params []*TypeParam, args []Type, result Type) {
	delete(c.inferred, e)
	if len(e.TypeArgs) > 0 {
		return
	}
	var chose []string
	for i, p := range params {
		if _, ok := args[i].(*Optional); ok && buildsOn(result, p) {
			chose = append(chose, p.Name+" = "+args[i].String())
		}
	}
	if chose != nil {
		if c.inferred == nil {
			c.inferred = map[ast.Expr]string{}
		}
		c.inferred[e] = strings.Join(chose, ", ")
	}
}

// Reports whether [t] holds [p] inside another type. A [t] that is only
// [p] gives back what an argument already was.
func buildsOn(t Type, p *TypeParam) bool {
	if t == Type(p) {
		return false
	}
	var has func(t Type) bool
	any := func(ts []Type) bool {
		for _, t := range ts {
			if has(t) {
				return true
			}
		}
		return false
	}
	has = func(t Type) bool {
		switch t := t.(type) {
		case *TypeParam:
			return t == p
		case *Optional:
			return has(t.Elem)
		case *List:
			return has(t.Elem)
		case *Set:
			return has(t.Elem)
		case *Map:
			return has(t.Key) || has(t.Value)
		case *Future:
			return has(t.Elem)
		case *Channel:
			return has(t.Elem)
		case *Stream:
			return has(t.Elem)
		case *Record:
			return any(t.FieldTypes())
		case *FuncType:
			return any(t.Params) || has(t.Result)
		case *Struct:
			return any(t.Args)
		case *Enum:
			return any(t.Args)
		case *Interface:
			return any(t.Args)
		}
		return false
	}
	return has(t)
}

// Returns the type arguments, such as "T = int?", that were inferred as
// optionals for the call [e] takes its value from, or "" when there is no
// such call. A declared type ends the trail, since it shows the nesting is
// meant.
func (c *checker) inferredFrom(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.Ident:
		if v, ok := c.info.Uses[e].(*Var); ok {
			return v.inferred
		}
	case *ast.CallExpr:
		if s := c.inferred[e]; s != "" {
			return s
		}
		if m, ok := e.Fn.(*ast.MemberExpr); ok && c.addsOwnLevel(m) {
			return ""
		}
		from := e.Fn
		if m, ok := e.Fn.(*ast.MemberExpr); ok {
			from = m.X
		}
		if s := c.inferredFrom(from); s != "" {
			return s
		}
		// Set([x]) holds what the list does, unless its type is written.
		if call := c.info.Calls[e]; call != nil && call.Kind == BuiltinCall && call.Builtin == "Set" && len(e.TypeArgs) == 0 {
			for _, a := range e.Args {
				return c.inferredFrom(a.Value)
			}
		}
		// A generic function that returns its argument keeps its trail.
		if call := c.info.Calls[e]; call != nil && call.Func != nil && call.Func.TypeArgs != nil {
			for _, a := range e.Args {
				if s := c.inferredFrom(a.Value); s != "" {
					return s
				}
			}
		}
	case *ast.FuncLit:
		if e.Result == nil {
			return c.inferredResult(e)
		}
	case *ast.MemberExpr:
		if c.addsOwnLevel(e) {
			return ""
		}
		// A field declared without the struct's type parameters has the
		// type written for it.
		if f, _ := c.genericField(e); f != nil && !hasTypeParam(f.Type) {
			return ""
		}
		if id, ok := e.X.(*ast.Ident); ok {
			if v, ok := c.info.Uses[id].(*Var); ok && v.fields != nil {
				return v.fields[e.Name.Name]
			}
		}
		return c.inferredFrom(e.X)
	case *ast.IndexExpr:
		return c.inferredFrom(e.X)
	case *ast.TryExpr:
		return c.inferredFrom(e.X)
	case *ast.AwaitExpr:
		return c.inferredFrom(e.X)
	case *ast.RecordLit:
		for _, f := range e.Fields {
			if s := c.inferredFrom(f.Value); s != "" {
				return s
			}
		}
	case *ast.SpreadExpr:
		return c.inferredFrom(e.X)
	case *ast.ListLit:
		for _, x := range e.Elems {
			if s := c.inferredFrom(x); s != "" {
				return s
			}
		}
		if e.Body != nil {
			from := ""
			ast.Inspect(e.Body, func(n ast.Node) bool {
				if s, ok := n.(*ast.ExprStmt); ok && from == "" {
					from = c.inferredFrom(s.X)
				}
				return from == ""
			})
			return from
		}
	}
	return ""
}

// Reports whether [m] reads an element that has at most one optional, so
// that the second one of the result is the read's own, as in `xs.first` on
// an [int?], which was an int?? before nesting.
func (c *checker) addsOwnLevel(m *ast.MemberExpr) bool {
	t := c.info.Types[m.X]
	if o, ok := t.(*Optional); ok && m.Optional {
		t = o.Elem
	}
	var elem Type
	switch t := t.(type) {
	case *List:
		elem = t.Elem
	case *Channel:
		elem = t.Elem
	default:
		return false
	}
	switch m.Name.Name {
	case "first", "last", "find", "pop", "receive", "receiveSync":
		return optDepth(elem) < 2
	}
	return false
}

// Returns what [inferredFrom] gives for each field of [e] when it is a
// record literal, or nil.
func (c *checker) inferredFields(e ast.Expr) map[string]string {
	r, ok := e.(*ast.RecordLit)
	if !ok {
		return nil
	}
	fields := map[string]string{}
	for i, f := range r.Fields {
		name := "$" + strconv.Itoa(i+1)
		if f.Name != nil {
			name = f.Name.Name
		}
		fields[name] = c.inferredFrom(f.Value)
	}
	return fields
}

// Returns what [inferredFrom] gives for the values [f], a closure without
// a written result, returns.
func (c *checker) inferredResult(f *ast.FuncLit) string {
	if f.ExprBody != nil {
		return c.inferredFrom(f.ExprBody)
	}
	from := ""
	ast.Inspect(f.Body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.ReturnStmt:
			if from == "" && n.Value != nil {
				from = c.inferredFrom(n.Value)
			}
		case *ast.FuncLit, *ast.FuncDecl:
			return false
		}
		return true
	})
	if s := f.Body.Stmts; from == "" && f.Block && len(s) > 0 {
		if last, ok := s[len(s)-1].(*ast.ExprStmt); ok {
			from = c.inferredFrom(last.X)
		}
	}
	return from
}

// Returns the field of a generic struct that [e] reads, as the generic
// declares it, and the struct, or nil.
func (c *checker) genericField(e *ast.MemberExpr) (*Field, *Struct) {
	t := c.info.Types[e.X]
	if o, ok := t.(*Optional); ok && e.Optional {
		t = o.Elem
	}
	s, ok := t.(*Struct)
	if !ok || s.generic == nil || s.generic.tmpl == nil {
		return nil, nil
	}
	for _, f := range s.generic.tmpl.Fields {
		if f.Name == e.Name.Name {
			return f, s
		}
	}
	return nil, nil
}

// Returns the source of [e] for a message, or "the value" when it is long.
func (c *checker) quoted(e ast.Expr) string {
	s := c.source(e)
	if s == "" || strings.Contains(s, "\n") || utf8.RuneCountInString(s) > 40 {
		return "the value"
	}
	return s
}

// Warns when [test], at [at], sees only the outer optional of [x], whose
// nesting comes from an inferred type argument.
func (c *checker) warnOuterTest(at ast.Node, x ast.Expr, test string) {
	t := c.info.Types[x]
	from := c.inferredFrom(x)
	if optDepth(t) < 2 || from == "" {
		return
	}
	src := c.quoted(x)
	declare := fmt.Sprintf("`let r: %s = %s` first", t, src)
	if id, ok := x.(*ast.Ident); ok {
		declare = fmt.Sprintf("`%s: %s` where it is declared", id.Name, t)
	}
	hint := fmt.Sprintf("write `%s` to test both levels, or %s to show the nesting is meant", fmt.Sprintf(test, src+" ?? nil"), declare)
	if m, ok := x.(*ast.MemberExpr); ok {
		if f, s := c.genericField(m); f != nil {
			hint = fmt.Sprintf("%s's %s here, so %s is %s; %s", s.Base, strings.ReplaceAll(from, " = ", " is "), src, t, hint)
		}
	}
	c.warnAt(at, hint, "this tests only the outer optional of %s; %s can be present, holding nil (%s here)", t, src, from)
}

// Warns when the default of `x ?? y`, which isn't optional, is used only
// when [x] has no value, not when it holds a nil.
func (c *checker) warnOuterDefault(e *ast.BinaryExpr, x Type) {
	from := c.inferredFrom(e.X)
	if optDepth(x) < 2 || from == "" {
		return
	}
	if _, jump := e.Y.(*ast.JumpExpr); !jump && optDepth(c.info.Types[e.Y]) > 0 {
		return
	}
	src, fallback := c.quoted(e.X), c.defaultSource(e.Y)
	use := "get " + fallback
	if _, jump := e.Y.(*ast.JumpExpr); jump {
		use = fallback
	}
	c.warnAt(e, fmt.Sprintf("write `%s ?? nil ?? %s` to %s for both levels", src, fallback, use),
		"?? gives its default only when %s has no value; a present nil stays nil (%s here)", src, from)
}

// Returns the source of the default [y] for a message.
func (c *checker) defaultSource(y ast.Expr) string {
	if j, ok := y.(*ast.JumpExpr); ok {
		return jumpName(j.Stmt)
	}
	return c.quoted(y)
}

// Returns the hint for using [got], at [n], where [want] is needed, when
// the two differ by how optionals nest, or "".
func (c *checker) nestingHint(n ast.Node, want, got Type) string {
	e, ok := n.(ast.Expr)
	if !ok {
		return ""
	}
	o, ok := got.(*Optional)
	if !ok {
		return ""
	}
	if b, ok := e.(*ast.BinaryExpr); ok && b.Op == lexer.QuestionQuestion && optDepth(c.info.Types[b.X]) > 1 && Identical(o.Elem, want) {
		return fmt.Sprintf("?? opens one level of %s; write `%s ?? nil ?? %s` to give a default for both", c.info.Types[b.X], c.quoted(b.X), c.defaultSource(b.Y))
	}
	if optDepth(got) < 2 || !Identical(o.Elem, want) {
		return ""
	}
	src := c.quoted(e)
	hint := fmt.Sprintf("%s can be nil for \"no value\" or hold a nil; write `%s ?? nil` to treat both as nil, or `if let` to tell them apart", got, src)
	if from := c.inferredFrom(e); from != "" {
		hint += " (" + from + " here)"
	}
	return hint
}

// Returns [hint] for a missing member of [recv], or how to reach it
// through `?.` on a T??.
func (c *checker) chainHint(m *ast.MemberExpr, recv Type, hint string) string {
	if _, ok := recv.(*Optional); !ok || !m.Optional {
		return hint
	}
	return fmt.Sprintf("?. opens one level; use if let, or (%s ?? nil)?.%s", c.quoted(m.X), m.Name.Name)
}
