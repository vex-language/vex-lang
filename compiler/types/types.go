// Package types checks a Vex syntax tree and works out the type of every
// expression.
package types

import (
	"slices"
	"strings"

	"github.com/vex-language/vex-lang/compiler/ast"
	"github.com/vex-language/vex-lang/compiler/diag"
	"github.com/vex-language/vex-lang/compiler/modules"
)

// A Vex type.
type Type interface {
	String() string
}

// A built-in scalar type, or void.
type Basic struct{ name string }

// Returns the type's name, such as `int`.
func (b *Basic) String() string { return b.name }

var (
	Int    = &Basic{"int"}
	Float  = &Basic{"float"}
	Bool   = &Basic{"bool"}
	String = &Basic{"string"}

	// A range of ints such as `0..10`, which a struct, enum or interface
	// called Range hides.
	Range = &Basic{"Range"}

	// A growable buffer of bytes, each an int from 0 to 255, which a
	// struct, enum or interface called Bytes hides.
	Bytes = &Basic{"Bytes"}

	// The identity of a type, which `x.runtimeType` gives: equatable,
	// hashable and printed as the type's name. A struct, enum or interface
	// called Type hides it.
	TypeType = &Basic{"Type"}

	// Any hashable value with its type erased, compared and hashed as the
	// value it holds. A struct, enum or interface called AnyHashable
	// hides it.
	AnyHashable = &Basic{"AnyHashable"}

	// The result type of a function that returns nothing.
	Void = &Basic{"void"}

	// The type of an expression that already has an error. It matches every
	// type, so one mistake doesn't cause a chain of follow-up errors.
	Invalid = &Basic{"invalid"}
)

// A generic struct or enum written without type arguments in `x is Name`,
// which holds for any of its instances.
type AnyInstance struct {
	Name   string
	Module *Module

	// The generic type's template, a [Struct] or [Enum], and example
	// type arguments for hints.
	tmpl    Type
	example string
}

// Returns the generic type's template, a [Struct] or [Enum] whose type
// arguments are its own type parameters.
func (a *AnyInstance) Template() Type { return a.tmpl }

// Returns the generic type's name.
func (a *AnyInstance) String() string { return a.Name }

// A list type such as `[int]`.
type List struct{ Elem Type }

// Returns the type in source form, such as `[int]`.
func (l *List) String() string { return "[" + l.Elem.String() + "]" }

// A map type such as `[string: int]`. Maps are reference types and keep
// the order their keys were added in.
type Map struct{ Key, Value Type }

// Returns the type in source form, such as `[string: int]`.
func (m *Map) String() string { return "[" + m.Key.String() + ": " + m.Value.String() + "]" }

// An interface: the methods a struct promises to have. Interface values
// hold any struct that implements it, and calls go through a table of the
// struct's methods.
type Interface struct {
	Name   string
	Module *Module

	// The methods, getters and setters, in declaration order; a member's
	// place is its slot in the table. Members with a body are defaults.
	Methods []*Func
	Decl    *ast.InterfaceDecl

	// The interfaces it extends directly.
	Supers []*Interface

	// Whether only structs and enums of its own module implement it, so a
	// match can list them all.
	Sealed bool

	// The interface's position in [Info.Interfaces].
	Index int

	// For an instance of a generic interface such as `Store<int>`: the
	// generic interface's name and the type arguments.
	Base string
	Args []Type

	// Methods added by `extension Name { ... }`, which every implementing
	// type gets and can't replace.
	Exts []*Func

	// Defaults it gives for members that interfaces it extends require,
	// as in `interface Leaf: View { fn body() -> View => self }`.
	Defaults []*Func

	// The built-in constraints it lists among the interfaces it extends,
	// `Equatable` or `Hashable`, which each implementing type gets.
	Constraints []string

	generic  *genericIface
	abstract bool
	resolved bool

	// The type `Self` names in the requirements, and whether a static,
	// Self or generic requirement makes the interface constraint-only.
	selfType   *TypeParam
	constraint bool
}

// Returns [i] and every interface it extends, directly or not.
func (i *Interface) All() []*Interface {
	var out []*Interface
	var add func(j *Interface)
	add = func(j *Interface) {
		for _, k := range out {
			if k == j {
				return
			}
		}
		out = append(out, j)
		for _, s := range j.Supers {
			add(s)
		}
	}
	add(i)
	return out
}

// Reports whether a value of interface [i] can be used as interface [j]:
// [j] is [i] or one it extends.
func (i *Interface) Extends(j *Interface) bool {
	for _, k := range i.All() {
		if k == j {
			return true
		}
	}
	return false
}

// Returns the interface's name.
func (i *Interface) String() string {
	return typeName(i.Module, i.Name, i.Base, i.Args, i.generic != nil)
}

// Returns [name] prefixed with its module unless that is the root module.
//
// Code outside a package sees a name that the package's public module
// exports from one of its lib/src modules under that public module, as
// in `ui.Text`, since that is how it writes it.
func qualified(m *Module, name string) string {
	if m != nil && m.shownIn[name] != nil {
		if from := m.view.viewer(); from != nil && from.pkg != m.pkg {
			return m.shownIn[name].Name + "." + name
		}
	}
	return plainName(m, name)
}

// Returns the name of a struct, enum or interface in module [m]. An
// instance of a generic one is named from [base] and its type arguments
// [args], each shown as it reads where the message is.
func typeName(m *Module, name, base string, args []Type, instance bool) string {
	if !instance {
		return qualified(m, name)
	}
	return qualified(m, base) + "<" + typeList(args) + ">"
}

// Returns [name] prefixed with its module unless that is the root module,
// the same from every module.
func plainName(m *Module, name string) string {
	if m == nil || m.Index == 0 || m.Path == "vex:"+modules.CoreName {
		return name
	}
	return m.Name + "." + name
}

// Which module's point of view messages name types and functions from.
type viewer struct {
	// The module whose code is being checked, or nil once checking is
	// done, when names keep their modules.
	from *Module
}

// Returns the module names are shown to, or nil.
func (v *viewer) viewer() *Module {
	if v == nil {
		return nil
	}
	return v.from
}

// Returns what [f] gives with every name shown under its own module,
// for text that must not depend on where it is written, such as the
// names of generic instances.
func (v *viewer) plain(f func() string) string {
	saved := v.from
	v.from = nil
	defer func() { v.from = saved }()
	return f()
}

// Returns the method called [name], or nil.
func (i *Interface) Method(name string) *Func { return memberOf(i.Methods, name, ast.Method) }

// Returns the property called [name] that [i] itself requires, or nil.
func (i *Interface) Property(name string) *Property {
	return propertyOf(i.Methods, name)
}

// Returns the member of [ms] called [name] of [kind], or nil.
func memberOf(ms []*Func, name string, kind ast.Accessor) *Func {
	for _, m := range ms {
		if m.Name == name && m.Decl.Accessor == kind {
			return m
		}
	}
	return nil
}

// Returns the property in [ms] called [name], or nil when there is
// neither a getter nor a setter of that name.
func propertyOf(ms []*Func, name string) *Property {
	p := &Property{Get: memberOf(ms, name, ast.Getter), Set: memberOf(ms, name, ast.Setter)}
	if p.Get == nil && p.Set == nil {
		return nil
	}
	return p
}

// Returns the slot of [m] in the interface's method table.
func (i *Interface) Slot(m *Func) int {
	for n, x := range i.Methods {
		if x == m {
			return n
		}
	}
	return -1
}

// A type parameter of a generic function or struct, as seen while its
// body is checked. [Constraints] name what the type must support.
type TypeParam struct {
	Name        string
	Constraints []string

	// For `Self` in the requirements of an interface: that interface.
	Self *Interface

	// The interfaces the type must implement.
	Ifaces []*Interface

	// The type taken when none is written or inferred, or nil. It may
	// name the type parameters declared before this one.
	Default Type
}

// Returns the parameter's name.
func (t *TypeParam) String() string { return t.Name }

// Reports whether the parameter guarantees [constraint]. Comparable and
// Hashable types can also be compared with `==`.
func (t *TypeParam) Has(constraint string) bool {
	cs := slices.Clone(t.Constraints)
	ifaces := t.Ifaces
	if t.Self != nil {
		ifaces = append(slices.Clone(ifaces), t.Self)
	}
	for _, i := range ifaces {
		for _, j := range i.All() {
			cs = append(cs, j.Constraints...)
		}
	}
	for _, c := range cs {
		if gives(c, constraint) || constraint == "Equatable" && c == "Comparable" {
			return true
		}
	}
	return false
}

// A function type such as `fn(int) -> bool`.
type FuncType struct {
	Params []Type
	Result Type

	// Set for async functions: a call gives a future unless it is awaited.
	Async bool

	// What the function throws: the built-in Error struct, an enum, or nil
	// when it doesn't throw.
	Throws Type

	// For a callback an extern function takes, the C types of the sized
	// numbers its parameters and result name, such as `int32_t`, or "".
	// They don't change the type: a `fn(int32)` is a `fn(int)`.
	CParams []string
	CResult string
}

// Returns the type in source form, such as `fn(int) -> bool`.
func (f *FuncType) String() string {
	params := make([]string, len(f.Params))
	for i, p := range f.Params {
		params[i] = p.String()
	}
	s := "fn(" + strings.Join(params, ", ") + ")" + throwsString(f.Throws)
	if f.Async {
		s = "async " + s
	}
	if f.Result != Void && f.Result != nil {
		s += " -> " + f.Result.String()
	}
	return s
}

// Returns ` throws`, ` throws(E)` or "" for what a function throws.
func throwsString(t Type) string {
	switch t := t.(type) {
	case nil:
		return ""
	case *Enum:
		return " throws(" + t.Name + ")"
	}
	return " throws"
}

// A struct type. Structs are reference types: copies share the same fields.
type Struct struct {
	Name    string
	Module  *Module
	Fields  []*Field
	Methods []*Func
	Decl    *ast.StructDecl

	// For an instance of a generic struct such as `Box<int>`: the generic
	// struct's name and the type arguments. Name is then `Box<int>`.
	Base string
	Args []Type

	// The interfaces the struct implements.
	Interfaces []*Interface

	// The struct's static constants.
	Consts []*Const

	// The `init` block, or nil.
	Init *Func

	// The fields of an extern union, which share its storage and are read
	// and written through getters and setters. A union has no [Fields].
	Members []*Field

	// The `@debugOnly` fields, kept apart from [Fields]: they are stored
	// only in debug builds and take no part in the constructor, `copy`,
	// derived conformances, reflection or layouts shared with C.
	DebugFields []*Field

	// Where working out the types of fields declared without one stands.
	inference inferState

	// Set when the untyped fields were worked out while trying out code,
	// whose findings are thrown away, so their defaults must be checked
	// again for the code generator.
	recheck bool

	// Set while checking the interfaces it lists waits for the types of
	// its untyped fields.
	conformLater bool

	generic *genericStruct

	// Set for instances whose arguments are type parameters. They are only
	// used while checking generic code and are never compiled.
	abstract bool

	// Set when the struct lists the built-in `Identity`.
	identity bool

	// Set when the struct is passed by value; see [Struct.ByValue].
	byValue bool
}

// Returns the struct's name.
func (s *Struct) String() string { return typeName(s.Module, s.Name, s.Base, s.Args, s.generic != nil) }

// Returns the field called [name], debug-only fields included, or nil.
func (s *Struct) Field(name string) *Field {
	for _, f := range s.Fields {
		if f.Name == name {
			return f
		}
	}
	for _, f := range s.DebugFields {
		if f.Name == name {
			return f
		}
	}
	return nil
}

// Returns the method called [name], or nil.
func (s *Struct) Method(name string) *Func { return s.member(name, ast.Method) }

// Returns the operator called [name], such as `+`, `unary -` or `[]`, or
// nil.
func (s *Struct) Operator(name string) *Func { return s.member(name, ast.Operator) }

// Returns the property called [name], or nil when the struct has neither a
// getter nor a setter of that name.
func (s *Struct) Property(name string) *Property { return propertyOf(s.Methods, name) }

func (s *Struct) member(name string, kind ast.Accessor) *Func { return memberOf(s.Methods, name, kind) }

// A C pointer type declared with `extern type`. Vex passes its values
// around but never looks inside them.
type Handle struct {
	Name   string
	Module *Module
	Decl   *ast.ExternTypeDecl

	// The C name it is shown with: [Decl]'s `as` name, or [Name].
	CName string

	// The C function that releases a value once it is unreachable or
	// closed, or empty when C keeps ownership.
	Release string
}

// Returns the type's name.
func (h *Handle) String() string { return qualified(h.Module, h.Name) }

// The future result of async work: a value of [Elem] once it is done, or
// the error it throws, of type [Throws] (nil when it can't fail).
type Future struct {
	Elem   Type
	Throws Type
}

// Returns the type as written: `Future<int>` or `Future<int, Error>`.
func (f *Future) String() string {
	if f.Throws != nil {
		return "Future<" + f.Elem.String() + ", " + f.Throws.String() + ">"
	}
	return "Future<" + f.Elem.String() + ">"
}

// A channel that carries values of [Elem] between isolates.
type Channel struct {
	Elem Type
}

func (c *Channel) String() string { return "Channel<" + c.Elem.String() + ">" }

// Values that arrive over time, `Stream<T>`, or the controller that adds
// them, `StreamController<T>`, when [Controller] is set. Both are the same
// object at run time.
type Stream struct {
	Elem       Type
	Controller bool
}

func (s *Stream) String() string {
	if s.Controller {
		return "StreamController<" + s.Elem.String() + ">"
	}
	return "Stream<" + s.Elem.String() + ">"
}

// An optional type: a value of [Elem], or nil.
type Optional struct {
	Elem Type
}

// Returns the type as written, such as `User?` or `(fn() -> int)?`.
func (o *Optional) String() string {
	if f, ok := o.Elem.(*FuncType); ok && f.Result != Void && f.Result != nil {
		return "(" + f.String() + ")?"
	}
	return o.Elem.String() + "?"
}

// An enum type: a value that is one of [Cases]. Like structs, enum values
// are references, but they never change after they are created.
type Enum struct {
	Name    string
	Module  *Module
	Cases   []*Case
	Methods []*Func
	Decl    *ast.EnumDecl

	// For an instance of a generic enum such as `Result<int>`: the generic
	// enum's name and the type arguments. Name is then `Result<int>`.
	Base string
	Args []Type

	// The interfaces it implements, including those they extend.
	Interfaces []*Interface

	// The enum's static constants.
	Consts []*Const

	// The type of the cases' raw values, [Int] or [String], or nil when the
	// enum has none.
	Raw Type

	// For an extern enum, the C type of its raw values, such as `int32_t`.
	CRaw string

	generic *genericEnum

	// Set for instances whose arguments are type parameters, used only
	// while checking generic code.
	abstract bool
}

// Returns the enum's name.
func (e *Enum) String() string { return typeName(e.Module, e.Name, e.Base, e.Args, e.generic != nil) }

// Returns the case called [name], or nil.
func (e *Enum) Case(name string) *Case {
	for _, c := range e.Cases {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// Returns the method called [name], or nil.
func (e *Enum) Method(name string) *Func { return memberOf(e.Methods, name, ast.Method) }

// Returns the operator called [name], such as `+` or `unary -`, or nil.
func (e *Enum) Operator(name string) *Func { return memberOf(e.Methods, name, ast.Operator) }

// Returns the method or getter called [name], or nil.
func (e *Enum) member(name string) *Func {
	for _, m := range e.Methods {
		if m.Name == name {
			return m
		}
	}
	return nil
}

// Returns the getter called [name], as a property, or nil.
func (e *Enum) Property(name string) *Property { return propertyOf(e.Methods, name) }

// Reports whether no case carries values, so values can be compared with ==.
func (e *Enum) Simple() bool {
	for _, c := range e.Cases {
		if len(c.Fields) > 0 {
			return false
		}
	}
	return true
}

// An enum case and the values it carries.
type Case struct {
	Name   string
	Fields []*Field
	Enum   *Enum

	// The position of the case in its enum, used as its tag.
	Index int
	Decl  *ast.EnumCase

	// The raw value, an int64 or a string, when the enum has a raw type.
	Raw any
}

// A struct field.
type Field struct {
	Name    string
	Type    Type
	Default ast.Expr
	Owner   *Struct
	Decl    *ast.Field

	// The field's `didSet` block, or nil.
	DidSet *Func

	// Set for a `let` field, which only `init` can change.
	Let bool

	// Set for a `private(set)` field, which only the struct's own methods
	// can change.
	PrivateSet bool

	// Set for a `let` field without a default that `init` sets, which
	// isn't a parameter of the constructor.
	ByInit bool

	// Set when the type comes from the default value.
	Inferred bool

	// Set for a `@debugOnly` field, one of its owner's [Struct.DebugFields].
	DebugOnly bool

	// The C layout of a field of an extern struct; nil for other structs.
	C *CLayout
}

// A computed property of a struct: its getter and setter, either of which
// may be nil.
type Property struct {
	Get, Set *Func
}

// Returns the property's type: the getter's result or the setter's value.
func (p *Property) Type() Type {
	if p.Get != nil {
		return p.Get.Result
	}
	return p.Set.Params[0].Type
}

// A function, method or static method.
type Func struct {
	// Whether [Generates] holds: 1, -1, or 0 until it is first asked.
	yields int8

	Name   string
	Module *Module
	Params []*Param
	Result Type
	Decl   *ast.FuncDecl

	// What the function throws: the built-in Error struct, an enum, or nil
	// when it doesn't throw.
	Throws Type

	// The struct or enum a method belongs to; both are nil for a
	// top-level function.
	Owner  *Struct
	Enum   *Enum
	Static bool

	// The type arguments of an instance of a generic function, such as
	// [int] for `first<int>`.
	TypeArgs []Type

	// The interface a method belongs to. Only methods with a body, the
	// defaults, are compiled; they receive `self` as the interface.
	Iface *Interface

	// Set for `async fn`.
	Async bool

	// The module of the extension that declares this member, or nil.
	Ext *Module

	// The field of an extern union that this getter or setter reads or
	// writes; nil for other functions.
	Member *Field

	// The built-in type an extension adds this member to, such as
	// `string`; it is passed as `self`.
	Recv Type

	// For extern and export functions, the C types of the parameters and
	// the result where they differ from the usual ones: a sized number
	// such as `int32_t` for an `int32` in the signature, or "".
	CParams []string
	CResult string

	// For a method with its own type parameters, as seen by generic code:
	// the parameters and the instances. [TypeArgs] is then the parameters.
	gen *genericMethod

	// Set for a method an interface extension adds, or an interface
	// default, whose body uses `Self`. Each implementing type gets its own
	// copy, one of [Copies], and calls on interface values pick the copy
	// for the value's type.
	PerType bool
	Copies  []*Func
	copies  map[Type]*Func

	// Set for one of the [Copies] of a per-type method.
	copied bool
}

// Returns the copy of the per-type method [f] for [t], or nil.
func (f *Func) CopyFor(t Type) *Func {
	return f.copies[t]
}

// Returns the signature, such as `fn add(a: int, b: int) -> int`.
func (f *Func) String() string {
	var b strings.Builder
	b.WriteString("fn ")
	if f.Owner != nil {
		b.WriteString(f.Owner.Name + ".")
	}
	if f.Enum != nil {
		b.WriteString(f.Enum.Name + ".")
	}
	b.WriteString(f.Name + "(")
	for i, p := range f.Params {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(p.Name + ": " + p.Type.String())
	}
	if f.Decl != nil && f.Decl.Variadic {
		if len(f.Params) > 0 {
			b.WriteString(", ")
		}
		b.WriteString("...")
	}
	b.WriteString(")" + throwsString(f.Throws))
	if f.Result != Void {
		b.WriteString(" -> " + f.Result.String())
	}
	return b.String()
}

// A function parameter.
type Param struct {
	Name    string
	Type    Type
	Default ast.Expr

	// The module that declares the function when the parameter is marked
	// `internal`, or nil. Outside that module's package the parameter
	// isn't part of a call.
	Internal *Module
}

// A local variable, parameter, loop variable or `self`.
type Var struct {
	Name    string
	Type    Type
	Mutable bool
	Kind    VarKind
	Decl    ast.Node

	// Set when a closure uses the variable.
	Captured bool

	// For a name narrowed by a type test, as in `if view is Text`, the
	// variable it narrows. The two share storage.
	Narrows *Var

	// The type arguments inferred as optionals for the value the variable
	// was declared with, when its type wasn't written.
	inferred string
	// The same for each field, when the value was a record literal.
	fields map[string]string

	// The closure the variable is declared in, or nil for a function body.
	lit *ast.FuncLit
}

// Reports whether the variable must live on the heap, so that closures
// and the enclosing function share changes to it.
func (v *Var) Boxed() bool { return v.Captured && (v.Mutable || v.Kind == FuncVar) }

// What declared a [Var].
type VarKind uint8

const (
	LocalVar VarKind = iota
	ParamVar
	LoopVar
	SelfVar

	// A local function, which its own body may capture before its value
	// is made.
	FuncVar

	// A name bound by a match pattern.
	PatternVar
)

// The checked meaning of a [ast.TryExpr].
type Try struct {
	// The type the try holds its error as: the error type of the enclosing
	// function when the error passes up, or the catch's error type. Calls
	// throwing an enum convert it to an Error when this is Error. Nil for
	// `try?`.
	Target Type

	// The catch's error variable, if it names one.
	Bind *Var

	// Set when the catch block's last statement gives the try's value.
	Value bool
}

// The checked meaning of a match.
type Match struct {
	// One entry per arm, in order.
	Arms []*MatchArm

	// Set when the match is used as a statement, so its arms may be blocks
	// and their values are dropped.
	Stmt bool

	// The arm that runs when the subject is known when compiling, such as
	// `os.target`, or -1. The other arms generate no code.
	Known int

	// The types declared in tests that implement the sealed interface the
	// match is on. The arms needn't handle them, so a value of one that no
	// arm matches stops the program.
	TestTypes []Type
}

// The checked meaning of one match arm.
type MatchArm struct {
	// The variables the arm's pattern binds.
	Vars []*Var

	// Set when the arm's expression never finishes (it calls panic), so
	// it doesn't take part in the match's type.
	NoValue bool
}

// Reports whether [a] and [b] are the same type. [Invalid] matches anything.
func Identical(a, b Type) bool {
	if a == Invalid || b == Invalid {
		return true
	}
	switch a := a.(type) {
	case *List:
		b, ok := b.(*List)
		return ok && Identical(a.Elem, b.Elem)
	case *Map:
		b, ok := b.(*Map)
		return ok && Identical(a.Key, b.Key) && Identical(a.Value, b.Value)
	case *Set:
		b, ok := b.(*Set)
		return ok && Identical(a.Elem, b.Elem)
	case *Optional:
		b, ok := b.(*Optional)
		return ok && Identical(a.Elem, b.Elem)
	case *Channel:
		b, ok := b.(*Channel)
		return ok && Identical(a.Elem, b.Elem)
	case *Weak:
		b, ok := b.(*Weak)
		return ok && Identical(a.Elem, b.Elem)
	case *Pointer:
		b, ok := b.(*Pointer)
		return ok && a.Name == b.Name && a.Handle == b.Handle
	case *Stream:
		b, ok := b.(*Stream)
		return ok && a.Controller == b.Controller && Identical(a.Elem, b.Elem)
	case *Record:
		b, ok := b.(*Record)
		if !ok || !sameShape(a, b) {
			return false
		}
		bt := b.FieldTypes()
		for i, t := range a.FieldTypes() {
			if !Identical(t, bt[i]) {
				return false
			}
		}
		return true
	case *Future:
		b, ok := b.(*Future)
		return ok && Identical(a.Elem, b.Elem) && (a.Throws == nil) == (b.Throws == nil) && (a.Throws == nil || Identical(a.Throws, b.Throws))
	case *FuncType:
		b, ok := b.(*FuncType)
		if !ok || a.Async != b.Async || len(a.Params) != len(b.Params) || !Identical(a.Result, b.Result) {
			return false
		}
		if (a.Throws == nil) != (b.Throws == nil) || a.Throws != nil && !Identical(a.Throws, b.Throws) {
			return false
		}
		for i := range a.Params {
			if !Identical(a.Params[i], b.Params[i]) {
				return false
			}
		}
		return true
	}
	return a == b
}

// Reports whether values of type [t] can be printed and interpolated.
func printable(t Type) bool { return t != Void }

// Reports whether [t] is int or float.
func numeric(t Type) bool { return t == Int || t == Float || t == Invalid }

// How a call is carried out.
type CallKind uint8

const (
	// A top-level function: `add(1, 2)`.
	FuncCall CallKind = iota

	// A method on a value: `user.greet()`, or `greet()` inside a method.
	MethodCall

	// A static method: `User.guest()`.
	StaticCall

	// Creating a struct: `User(name: "Ann")`.
	ConstructorCall

	// A built-in function: `println(x)`.
	BuiltinCall

	// A built-in member of a list or string: `nums.push(4)`.
	MemberBuiltinCall

	// A call of a function value: `onTap()`, `handlers[0](x)`.
	ValueCall

	// Creating an enum value: `Shape.circle(radius: 1)`, `.rect(...)`.
	CaseCall

	// A call of an interface method, through the method table of the
	// receiver. Recv is nil for a call on `self` in a default method.
	InterfaceCall

	// A changed copy of a struct: `user.copy(age: 31)`. [Call.Keep] marks
	// the fields copied as they are.
	CopyCall

	// Finding the case of [Call.Enum] with a raw value:
	// `Color(rawValue: 2)`.
	RawCall
)

// The checked meaning of a call expression.
type Call struct {
	Kind CallKind

	// The source of the condition of `expect`, shown when it fails.
	Text string

	// The function or method called, for FuncCall, MethodCall and StaticCall.
	Func *Func

	// The struct created, for ConstructorCall.
	Struct *Struct

	// The enum case created, for CaseCall.
	Case *Case

	// The enum whose case is looked up, for RawCall.
	Enum *Enum

	// The built-in name, such as `println` or `push`.
	Builtin string

	// The function value called, for ValueCall.
	Callee ast.Expr

	// The receiver of a method or member built-in; nil for a method called
	// on the implicit `self` inside another method.
	Recv ast.Expr

	// The arguments in parameter (or field) order, with defaults filled in.
	Args []ast.Expr

	// For ConstructorCall: the values of the struct's debug-only fields, in
	// order, which only debug builds store.
	Debug []ast.Expr

	// For CopyCall: set for each field of [Args] that isn't given, which
	// keeps the receiver's value.
	Keep []bool

	// The type a built-in works on, for `reload.shapeOf<T>()`,
	// `reload.snapshot(x)` and `reload.restore<T>(bytes)`.
	TypeArg Type
}

// A name that means a member of `self` inside an extension of a built-in
// type, such as `len` for `self.len`; [Expr] is that member access.
type SelfMember struct {
	Expr *ast.MemberExpr
}

// The checked meaning of a member access that isn't a call.
type Member struct {
	// The field read, or nil for a built-in property such as `.len`.
	Field *Field

	// The computed property read or assigned, or nil.
	Property *Property

	// The built-in property name, such as `len`, or the qualified name of a
	// built-in type's constant, such as `int.max`.
	Builtin string

	// The record field read: `$1` or a name.
	RecordField string

	// The constant read: `Circle.pi` or `math.pi`.
	Const *Const
}

// Everything the checker learned about a file, for later compiler stages.
type Info struct {
	// The modules of the program, the root first.
	Modules []*Module

	// The C headers the generated C includes for extern constants.
	CHeaders []string

	// The source files, and the file of each declaration and of each
	// default value; empty for a program of one file.
	Files  []*diag.File
	FileOf map[ast.Node]int

	// The type of every expression.
	Types map[ast.Expr]Type

	// What each identifier in an expression refers to: a [*Var], a
	// [*Field] or [*Func] of the implicit `self`, or a top-level [*Func]
	// used as a value.
	Uses map[*ast.Ident]any

	// The variable each declaration introduces (let, var, params, loops).
	Defs map[*ast.Ident]*Var

	Calls   map[*ast.CallExpr]*Call
	Members map[*ast.MemberExpr]*Member

	// The `self` variable of each method.
	Selves map[*ast.FuncDecl]*Var

	// Declarations in source order.
	Structs    []*Struct
	Funcs      []*Func
	Interfaces []*Interface
	Handles    []*Handle

	// The constants, each after the ones its value uses.
	Consts []*Const

	// The [Func] for each declaration, including methods.
	FuncOf map[*ast.FuncDecl]*Func

	// Values of a type used where its optional is expected, such as 5
	// passed as an int?; each is stored as a present value.
	Wraps map[ast.Expr]*Optional

	// Lists and maps used where one with other element types is expected,
	// such as a [Circle] passed as a [Shape], with the type each becomes.
	// Each is copied with its elements converted.
	Converts map[ast.Expr]Type

	// Names of functions that don't throw, used as values where a
	// throwing function is expected, and of functions that throw an enum,
	// used where a plain `throws` function is expected.
	ThrowingRefs map[ast.Expr]bool

	// The elements of collection literals with a body and of builder
	// blocks: each expression statement that adds an element, mapped to
	// the [ast.ListLit] or [ast.MapLit] it adds to.
	Elements map[*ast.ExprStmt]ast.Expr

	// The type each `is` or `as?` tests for.
	TypeTests map[*ast.TypeTest]Type

	// The type each typed pattern, or struct pattern matching an interface
	// value, tests the value for.
	PatternTests map[ast.Pattern]Type

	// The branches of each `if` used as a value: the expression statement
	// of each branch that gives a value, mapped to its [ast.IfExpr].
	IfValues map[*ast.ExprStmt]*ast.IfExpr

	// Assignments to a field with a `didSet` block, and the block to run
	// after each.
	Observers map[*ast.AssignStmt]*Func

	// The `if let` an assignment through `?.` or `?[ ]` stands for.
	OptAssigns map[*ast.AssignStmt]*ast.IfStmt

	// Optional chains (`x?.name`, `x?.f()`). The value is true when the
	// member's own value must be wrapped in an optional, false when it
	// already is one or has no value.
	Chains map[ast.Expr]bool

	// Methods, static methods, constructors and enum cases used as values
	// without a call, each with the closure it stands for.
	TearOffs map[*ast.MemberExpr]ast.Expr

	// Each `#callerLocation`, with the `SourceLocation` it creates: the
	// location of the call that left the argument out, for the copies
	// [Call.Args] holds, or of the directive itself, for a default used
	// with no call, as when JSON decoding fills in a missing field.
	CallerLocations map[*ast.CallerLocation]*ast.CallExpr

	// The `SourceLocation` a `Type`'s `declaredAt` gives for each struct
	// and enum declared outside the standard library, as a checked call
	// creating it. It is filled in only for debug builds of programs that
	// read `declaredAt`.
	TypeLocations map[ast.Decl]*ast.CallExpr

	// Operators a struct defines, used by binary and unary expressions,
	// indexing and compound assignments. For an index assignment, the
	// `[]` operator that reads the old value of a compound assignment.
	Operators map[ast.Node]*Func

	// The `[]=` operator of each index assignment to a struct.
	IndexSets map[*ast.IndexExpr]*Func

	// Enum cases used as values without a call: `Shape.empty`, `.up`.
	CaseValues map[ast.Expr]*Case

	// Static constants and variables named by `.name` where their type is
	// expected, as in `.title` for `Font.title`.
	ImplicitConsts map[*ast.ImplicitMember]*Const

	// Problems that don't stop the program from building, such as a local
	// variable that is never used.
	Warnings diag.List

	// Set when `os.isDebug` is true. In other builds the calls of
	// `vex:runtime/reload` do nothing.
	Debug bool

	// Set for a program built to run its tests, with the functions of its
	// test blocks in order.
	Testing bool
	Tests   []*ast.FuncDecl

	// The absolute path of the file declaring each of [Tests], when the
	// program was loaded from disk.
	TestFiles []string

	// Conditions of `if` and `guard` known when compiling, such as
	// `os.target == .macos`, with their value. The branch not taken is
	// checked but generates no code.
	Known map[ast.Expr]bool

	// What each match does.
	Matches map[*ast.MatchExpr]*Match

	// The type of value each pattern tests.
	PatternTypes map[ast.Pattern]Type

	// Enum cases named by patterns such as `empty` or `circle(r)`.
	PatternCases map[ast.Pattern]*Case

	// Structs named by patterns such as `Point(:x, :y)`.
	PatternStructs map[*ast.CasePattern]*Struct

	// The variables bound by the pattern of each `let`, `for` and `if
	// case`.
	PatternVars map[ast.Pattern][]*Var

	// Enums in source order.
	Enums []*Enum

	// The built-in Error struct, with its one field `message`.
	Error *Struct

	// Calls of functions that can throw, and awaits of futures that can
	// fail, with what each throws.
	Throwing map[ast.Expr]Type

	// Calls of async functions that aren't awaited, which start the call
	// as a task and give its future.
	Spawns map[*ast.CallExpr]bool

	// The `Iterable<T>` each `for in` loop over an iterable value reads
	// through.
	Iterables map[*ast.ForStmt]*Interface

	// The struct that wraps a list used as each `Iterable<T>`, such as a
	// [1, 2] passed where an Iterable<int> is expected.
	ListIterables map[*Interface]*Struct

	// How each try handles errors.
	Tries map[*ast.TryExpr]*Try

	// The variables each closure uses from outside itself, in first-use
	// order. A closure nested in another also lists what its inner
	// closures need, so it can pass them on.
	Captures map[*ast.FuncLit][]*Var

	// What checking the bodies of generic functions and types once, with
	// their type parameters, learned about their names and expressions:
	// [Types], [Uses], [Defs], [Calls], [Members], [CaseValues],
	// [PatternCases] and [PatternStructs]. Code is generated from the
	// instances instead; tools that look at the source use these.
	Templates *Info
}

// Reports whether [f] is a stream function: an async function whose
// result is a `Stream<T>`, whose body gives values with `yield`.
func (f *Func) Streams() bool {
	s, ok := f.Result.(*Stream)
	return f.Async && ok && !s.Controller
}

// Reports whether [f] is a generator: a function that isn't async, whose
// result is an `Iterable<T>` and whose body gives values with `yield`.
func (f *Func) Generates() bool {
	if f.yields == 0 {
		f.yields = -1
		if i, ok := f.Result.(*Interface); ok && !f.Async && coreIface(i, "Iterable") && f.Decl != nil && f.Decl.Body != nil && hasYield(f.Decl.Body) {
			f.yields = 1
		}
	}
	return f.yields == 1
}

// Reports whether [ft] is the type of a stream function, whose calls give
// their stream at once.
func (ft *FuncType) Streams() bool {
	s, ok := ft.Result.(*Stream)
	return ft.Async && ok && !s.Controller
}
