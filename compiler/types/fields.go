package types

import (
	"fmt"
	"strings"

	"github.com/vex-language/vex-lang/compiler/ast"
)

// Where working out the types of a struct's untyped fields stands.
type inferState int

const (
	notInferred inferState = iota
	inferring
	inferred
)

// Reports whether a field of [s] still has no type.
func (s *Struct) untyped() bool {
	for _, f := range s.Fields {
		if f.Type == nil {
			return true
		}
	}
	return false
}

// Gives the fields of [s] declared without a type the type of their
// default value. Structs whose defaults create [s] are worked out first.
func (c *checker) inferFields(s *Struct) {
	switch s.inference {
	case inferred:
		if s.recheck && c.scratching == 0 {
			s.recheck = false
			c.fieldDefaults(s, func(f *Field) { c.expr(f.Default, nil) })
		}
		return
	case inferring:
		for _, f := range s.Fields {
			if f.Type == nil {
				c.errorAt(f.Decl.Name, fmt.Sprintf("write its type: %s: T = ...", f.Name), "the type of '%s' can't be worked out, since its value depends on %s itself", f.Name, s.Name)
				f.Type = Invalid
			}
		}
		return
	}
	if !s.untyped() {
		s.inference = inferred
		return
	}
	s.inference = inferring
	c.fieldDefaults(s, func(f *Field) {
		t := c.expr(f.Default, nil)
		if f.Type == nil {
			// A cycle error may have set it already.
			f.Type, f.Inferred = t, true
		}
		if f.DidSet != nil {
			f.DidSet.Params[0].Type = f.Type
		}
	})
	s.recheck = c.scratching > 0 && s.generic == nil && !s.abstract
	s.inference = inferred
	// Another struct's default may get here first, so the interfaces wait
	// for this rather than for the declarations' order.
	if s.conformLater {
		s.conformLater = false
		c.conformances(s)
	}
}

// Runs [check] on each field of [s] declared without a type, in the scope
// its defaults are checked in.
func (c *checker) fieldDefaults(s *Struct, check func(f *Field)) {
	back := c.enter(s.Decl)
	outer, fn, self, lits, owner, env := c.scope, c.fn, c.self, c.lits, c.defaultsOwner, c.env
	c.scope, c.fn, c.self, c.lits, c.defaultsOwner = &scope{vars: map[string]*Var{}}, nil, nil, nil, s
	if s.generic == nil {
		c.env = nil
	}
	for _, f := range s.Fields {
		if f.Type != nil && !f.Inferred {
			continue
		}
		c.inferring = f
		check(f)
		c.inferring = nil
	}
	c.scope, c.fn, c.self, c.lits, c.defaultsOwner, c.env = outer, fn, self, lits, owner, env
	back()
}

// Returns the hint for giving a type, with the example [decl] written for
// the field being worked out or for a local.
func (c *checker) typeHint(decl string) string {
	if f := c.inferring; f != nil {
		_, rest, _ := strings.Cut(decl, ":")
		return fmt.Sprintf("give the field a type, e.g. %s:%s", f.Name, rest)
	}
	return "give the type, e.g. let " + decl
}

// Sets up the `init` block of [s] and marks the `let` fields it sets.
func (c *checker) initBlock(s *Struct) {
	d := s.Decl.Init
	if d == nil {
		return
	}
	m := &Func{Name: "init", Decl: d, Owner: s}
	s.Init = m
	if !s.abstract {
		c.info.FuncOf[d] = m
		c.info.Funcs = append(c.info.Funcs, m)
	}
	c.signature(m)
	for _, f := range s.Fields {
		if f.Let && f.Default == nil {
			for _, st := range d.Body.Stmts {
				if fieldAssigned(st, f.Name) {
					f.ByInit = true
				}
			}
			if f.ByInit && f.Decl.PubInit && (s.generic == nil || s.abstract) {
				c.errorAt(f.Decl.Name, "remove pub(init), or don't set it in init", "init sets the let field '%s', so it can't be a pub(init) parameter", f.Name)
			}
		}
	}
}

// Reports whether [s] is `name = ...` or `self.name = ...`.
func fieldAssigned(s ast.Stmt, name string) bool {
	a, ok := s.(*ast.AssignStmt)
	if !ok || a.Op.String() != "'='" {
		return false
	}
	switch t := a.Target.(type) {
	case *ast.Ident:
		return t.Name == name && t.Module == ""
	case *ast.MemberExpr:
		self, ok := t.X.(*ast.Ident)
		return ok && self.Name == "self" && t.Name.Name == name && !t.Optional
	}
	return false
}

// Checks that `init` sets the let fields it owns before anything reads
// them: before then it can't read them, use `self` or call a method.
func (c *checker) initOrder(s *Struct) {
	pending := map[*Field]bool{}
	for _, f := range s.Fields {
		if f.ByInit {
			pending[f] = true
		}
	}
	for _, st := range s.Init.Decl.Body.Stmts {
		if len(pending) == 0 {
			return
		}
		a, ok := st.(*ast.AssignStmt)
		var set *Field
		if ok {
			for f := range pending {
				if fieldAssigned(st, f.Name) {
					set = f
				}
			}
		}
		if set != nil {
			c.earlyUse(a.Value, pending)
			delete(pending, set)
			continue
		}
		c.earlyUse(st, pending)
		c.earlyReturn(st, pending)
	}
}

// Reports a `return` in [st], outside closures and local functions, which
// would end `init` before it sets the fields in [pending].
func (c *checker) earlyReturn(st ast.Stmt, pending map[*Field]bool) {
	var names []string
	for _, f := range c.fn.Owner.Fields {
		if pending[f] {
			names = append(names, f.Name)
		}
	}
	ast.Inspect(st, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit, *ast.LocalFuncStmt:
			return false
		case *ast.ReturnStmt:
			c.errorAtPos(n.Pos(), len("return"), "set "+quoteList(names)+" first", "init can't return before it sets %s", quoteList(names))
		}
		return true
	})
}

// Reports a use in [n] of a field in [pending], of `self`, or of a
// method, property or `didSet` of self, which could read a field before
// `init` sets it.
func (c *checker) earlyUse(n ast.Node, pending map[*Field]bool) {
	names := func() string {
		var out []string
		for _, f := range c.fn.Owner.Fields {
			if pending[f] {
				out = append(out, f.Name)
			}
		}
		return quoteList(out)
	}
	var inspect func(n ast.Node) bool
	inspect = func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.AssignStmt:
			if f := c.info.Observers[n]; f != nil {
				c.errorAt(n.Target, "set "+names()+" first", "init can't run the didSet of '%s' before it sets every let field", f.Name)
			}
			// Setting a field isn't reading it.
			for f := range pending {
				if fieldAssigned(n, f.Name) {
					ast.Inspect(n.Value, inspect)
					return false
				}
			}
		case *ast.Ident:
			switch u := c.info.Uses[n].(type) {
			case *Field:
				if pending[u] {
					c.errorAt(n, "set it first in init", "'%s' is read before init sets it", u.Name)
				}
			case *Var:
				if u.Kind == SelfVar {
					c.errorAt(n, "set "+names()+" first", "self can't be used in init before it sets every let field")
					return false
				}
			case *Func:
				if !u.Static && (u.Owner != nil || u.Iface != nil) {
					c.errorAt(n, "set "+names()+" first", "init can't call method '%s' before it sets every let field", u.Name)
				}
			case *SelfMember:
				if x, ok := u.Expr.X.(*ast.Ident); ok && x.Name == "self" {
					c.errorAt(n, "set "+names()+" first", "init can't use method '%s' before it sets every let field", n.Name)
				}
			case *Property:
				c.errorAt(n, "set "+names()+" first", "init can't use property '%s' before it sets every let field", n.Name)
			}
		case *ast.MemberExpr:
			if m := c.info.Members[n]; m != nil && m.Field != nil && pending[m.Field] {
				c.errorAt(n.Name, "set it first in init", "'%s' is read before init sets it", m.Field.Name)
				return false
			}
		}
		return true
	}
	ast.Inspect(n, inspect)
}

// Reports whether the code being checked is an init block, outside any
// closure.
func (c *checker) inInit() bool {
	return c.fn != nil && c.fn.Owner != nil && c.fn == c.fn.Owner.Init && len(c.lits) == 0
}

// Checks an assignment to field [f], named at [n]: a let field changes
// only in init, and only on self, a private(set) one only in its struct's
// methods, and an internal(set) one only in its package. [onSelf] tells whether the field belongs to self.
func (c *checker) fieldWrite(n ast.Node, f *Field, onSelf bool) {
	switch {
	case f.Let:
		if onSelf && c.inInit() && c.fn.Owner == f.Owner {
			return
		}
		c.errorAt(n, fmt.Sprintf("set it when creating the %s, or make a changed copy with copy(%s: ...)", f.Owner, f.Name),
			"can't change '%s': it's a let field of %s", f.Name, f.Owner)
	case f.PrivateSet:
		if c.fn != nil && sameStruct(c.fn.Owner, f.Owner) && (c.fn.Ext == nil || c.fn.Ext == f.Owner.Module) {
			return
		}
		c.errorAt(n, fmt.Sprintf("call a method of %s that changes it", f.Owner),
			"can't set '%s' outside %s: it's private(set)", f.Name, f.Owner)
	case f.Decl != nil && f.Decl.InternalSet && f.Owner.Module != nil && !samePackage(f.Owner.Module, c.mod):
		c.errorAt(n, fmt.Sprintf("call a function of %s's package that changes it", f.Owner),
			"can't set '%s' outside the package of %s: it's internal(set)", f.Name, f.Owner)
	}
}

// Reports whether [a] and [b] are the same struct, or instances of the
// same generic struct.
func sameStruct(a, b *Struct) bool {
	if a == nil || b == nil {
		return false
	}
	return a == b || a.generic != nil && a.generic == b.generic
}

// Checks `x.copy(field: value, ...)`, which makes a new [s] from the
// fields of x, with the given fields changed.
func (c *checker) copyCall(e *ast.CallExpr, m *ast.MemberExpr, s *Struct) Type {
	c.inferFields(s)
	var slots []slot
	keep := map[ast.Expr]bool{}
	for _, f := range s.Fields {
		if f.ByInit {
			continue
		}
		mark := &ast.Ident{Span: e.Span, Name: f.Name}
		keep[mark] = true
		sl := slot{name: f.Name, typ: f.Type, def: mark, copy: true}
		if s.Module != nil && s.Module != c.mod && f.Decl != nil && !c.reach(f.Decl.Pub, f.Decl.Internal, s.Module) {
			sl.hiddenIn = s
		}
		slots = append(slots, sl)
	}
	n := len(slots)
	slots = append(slots, debugSlots(s, true)...)
	call := &Call{Kind: CopyCall, Struct: s, Recv: m.X, Args: c.bind(e, slots, s.String()+".copy")[:n:n]}
	for _, a := range call.Args {
		call.Keep = append(call.Keep, keep[a])
	}
	c.info.Calls[e] = call
	return s
}
