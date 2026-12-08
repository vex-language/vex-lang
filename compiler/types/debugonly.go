package types

import (
	"fmt"

	"github.com/vex-language/vex-lang/compiler/ast"
	"github.com/vex-language/vex-lang/compiler/lexer"
)

// The hint given where a debug-only field is used outside debug code.
const debugUseHint = "wrap the use in if os.isDebug { ... }, or put guard os.isDebug else { return } before it"

// Resolves the `@debugOnly` field [fd] of [s] and adds it to
// [Struct.DebugFields].
func (c *checker) debugField(s *Struct, fd *ast.Field) {
	name := fd.Name.Name
	switch {
	case s.Decl.Extern || s.Decl.Union:
		c.errorAt(fd.Name, "remove @debugOnly: C code shares the layout of an extern struct", "a field of an extern struct can't be debug-only")
		return
	case fd.Type == nil:
		c.errorAt(fd.Name, fmt.Sprintf("write its type: %s: T = ...", name), "debug-only field '%s' needs a type", name)
		return
	case fd.Default == nil:
		c.errorAt(fd.Name, fmt.Sprintf("give it a default, e.g. %s: %s = ...", name, ast.TypeString(fd.Type)), "debug-only field '%s' needs a default value, since it is never a parameter of the initializer", name)
	case fd.PubInit:
		c.errorAt(fd.Name, "remove pub(init)", "debug-only field '%s' is never a parameter of the initializer", name)
	}
	f := &Field{Name: name, Default: fd.Default, Owner: s, Decl: fd, Let: fd.Let, PrivateSet: fd.PrivateSet, DebugOnly: true}
	f.Type = c.resolveType(fd.Type)
	s.DebugFields = append(s.DebugFields, f)
}

// Checks the defaults of the debug-only fields of [s], which run only in
// debug builds.
func (c *checker) debugDefaults(s *Struct) {
	c.debugCode++
	defer func() { c.debugCode-- }()
	for _, f := range s.DebugFields {
		if f.Default != nil {
			c.assignable(f.Type, c.expr(f.Default, f.Type), f.Default, "default of '"+f.Name+"'")
		}
	}
}

// Returns the slots of the debug-only fields of [s], which calls can't
// set, so a name given for one gets a message saying why. For the
// initializer each takes its field's default; for `copy` [copy] is set
// and each keeps the receiver's value.
func debugSlots(s *Struct, copy bool) []slot {
	var out []slot
	for _, f := range s.DebugFields {
		sl := slot{name: f.Name, typ: f.Type, debugIn: s, copy: copy}
		if !copy {
			sl.def = f.Default
		}
		out = append(out, sl)
	}
	return out
}

// Checks the call [e] of the memberwise initializer of [s], named
// [callee] in errors. The debug-only fields take their defaults, with
// `#callerLocation` standing for the location of [e].
func (c *checker) construction(e *ast.CallExpr, s *Struct, callee string) *Call {
	slots := c.ctorSlots(s)
	n := len(slots)
	args := c.bind(e, append(slots, debugSlots(s, false)...), callee)
	call := &Call{Kind: ConstructorCall, Struct: s, Args: args[:n:n]}
	if len(args) > n {
		call.Debug = args[n:]
	}
	return call
}

// Reports, and returns false, when the debug-only field [f] is used at
// [at] in code that may run in a release build.
func (c *checker) debugFieldUse(at ast.Node, f *Field) bool {
	if !f.DebugOnly || c.debugCode > 0 {
		return true
	}
	c.errorAt(at, debugUseHint, "'%s' is a debug-only field of %s, so it can only be used where os.isDebug is true", f.Name, f.Owner)
	return false
}

// Reports whether the condition [e] can only hold in a debug build:
// `os.isDebug`, or `os.isDebug && more`. Such a condition is known to be
// false in a release build, which then leaves out the code it guards.
func (c *checker) impliesDebug(e ast.Expr) bool {
	var k *Const
	switch e := e.(type) {
	case *ast.BinaryExpr:
		return e.Op == lexer.AndAnd && c.impliesDebug(e.X)
	case *ast.Ident:
		k, _ = c.info.Uses[e].(*Const)
	case *ast.MemberExpr:
		if m := c.info.Members[e]; m != nil {
			k = m.Const
		}
	}
	return k != nil && k.Name == "isDebug" && k.Owner == nil && k.Module != nil && k.Module.Path == "vex:os"
}

// Reports whether the header of `if` or `guard` is the single condition
// [cond], which [impliesDebug].
func (c *checker) debugHeader(conds []*ast.Cond) bool {
	return len(conds) == 1 && conds[0].Bind == nil && conds[0].Case == nil && c.impliesDebug(conds[0].Value)
}

// Reports the debug-only fields of value structs that couldn't be stored
// inline: in a debug build they are kept in the struct's value, so they
// must be `let` and hold what a value struct can.
func (c *checker) valueDebugFields() {
	saved := c.unit
	defer func() {
		if saved != nil {
			c.setUnit(saved)
		}
	}()
	loc := c.rootUnit.imports[coreKey]
	for _, s := range c.info.Structs {
		if !s.byValue || len(s.DebugFields) == 0 || c.units[s.Decl] == nil {
			continue
		}
		c.setUnit(c.units[s.Decl])
		for _, f := range s.DebugFields {
			if len(c.errs)+1 >= maxErrors {
				// Reporting more would stop the checker outside its
				// recovery from too many errors.
				return
			}
			t := unwrapOpt(f.Type)
			inner, isStruct := t.(*Struct)
			ok := t == Int || t == Float || t == Bool || t == String || isStruct && (inner.byValue || loc != nil && inner == loc.structs["SourceLocation"])
			if e, isEnum := t.(*Enum); isEnum {
				ok = e.Args == nil && !e.abstract && plainEnum(e)
			}
			switch {
			case !f.Let:
				c.errorAt(f.Decl.Name, "make it let", "debug-only field '%s' of value struct %s must be let, as its other fields are", f.Name, s.Name)
			case !ok:
				c.errorAt(f.Decl.Name, "use a type a value struct can hold, such as int, string or SourceLocation", "debug-only field '%s' of value struct %s can't hold %s", f.Name, s.Name, f.Type)
			}
		}
	}
}

// Records the `&&` operators along the left side of the header [conds]
// when it is a single condition, whose right sides may use debug-only
// fields once their left sides imply `os.isDebug`.
func (c *checker) markDebugChain(conds []*ast.Cond) {
	if len(conds) != 1 || conds[0].Bind != nil || conds[0].Case != nil {
		return
	}
	for e, ok := conds[0].Value.(*ast.BinaryExpr); ok && e.Op == lexer.AndAnd; e, ok = e.X.(*ast.BinaryExpr) {
		if c.debugChains == nil {
			c.debugChains = map[*ast.BinaryExpr]bool{}
		}
		c.debugChains[e] = true
	}
}
