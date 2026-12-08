package types

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/vex-language/vex-lang/compiler/ast"
)

// The sized C numbers that extern and export signatures may use, and
// their C types. They are int or float in Vex code.
var cNumbers = map[string]string{
	"int8": "int8_t", "int16": "int16_t", "int32": "int32_t", "int64": "int64_t",
	"uint8": "uint8_t", "uint16": "uint16_t", "uint32": "uint32_t", "uint64": "uint64_t",
	"float32": "float", "float64": "double",
}

func (c *checker) declareHandle(d *ast.ExternTypeDecl) {
	if c.reserved(d.Name, "an extern type") || c.taken(d.Name) {
		return
	}
	if cNumbers[d.Name.Name] != "" {
		c.errorAt(d.Name, "choose another name", "'%s' is a C number type", d.Name.Name)
		return
	}
	h := &Handle{Name: d.Name.Name, Module: c.mod, Decl: d, CName: d.CName, Release: d.Release}
	if h.CName == "" {
		h.CName = h.Name
	}
	c.handles[h.Name] = h
}

// Returns the type written as [te] and, in the signature of an extern or
// export function when [native] is set, the C type of a sized number.
func (c *checker) nativeType(te ast.TypeExpr, native bool) (Type, string) {
	if ot, ok := te.(*ast.OptionalType); ok && native {
		if nt, ok := ot.Elem.(*ast.NamedType); ok && nt.Module == "" && len(nt.Args) == 0 && cNumbers[nt.Name] != "" && c.handles[nt.Name] == nil {
			c.errorAt(te, fmt.Sprintf("use %s, and a separate value to say whether it is set", nt.Name), "%s? can't cross into C, since a C number has no nil", nt.Name)
			return Invalid, ""
		}
	}
	if fte, ok := te.(*ast.FuncType); ok && native {
		return c.callbackSig(fte), ""
	}
	if nt, ok := te.(*ast.NamedType); ok && native && nt.Module == "" && len(nt.Args) == 0 && cNumbers[nt.Name] != "" && c.handles[nt.Name] == nil {
		ct := cNumbers[nt.Name]
		if ct == "float" || ct == "double" {
			return Float, ct
		}
		return Int, ct
	}
	return c.resolveType(te), ""
}

// Returns the function type written as [te] in the signature of an extern
// function, whose parameters and result may be sized numbers such as
// `int32`, since C calls it with them.
func (c *checker) callbackSig(te *ast.FuncType) *FuncType {
	ft := &FuncType{Result: Void, Async: te.Async}
	sized := false
	for _, p := range te.Params {
		t, ct := c.nativeType(p, true)
		if _, ok := t.(*FuncType); ok {
			// C can't pass a closure to a callback; reported later.
			ct = ""
		}
		ft.Params = append(ft.Params, t)
		ft.CParams = append(ft.CParams, ct)
		sized = sized || ct != ""
	}
	if te.Result != nil {
		ft.Result, ft.CResult = c.nativeType(te.Result, true)
	}
	if !sized {
		ft.CParams = nil
	}
	if te.Throws != nil {
		ft.Throws = c.throwsType(te.Throws)
	}
	return ft
}

// Returns the names of the functions a library's runtime exports, from
// [LibraryAPI], which an export fn can't be named.
func RuntimeEntryNames() []string {
	var out []string
	for _, m := range apiName.FindAllStringSubmatch(LibraryAPI, -1) {
		out = append(out, m[1])
	}
	return out
}

// Matches the name of each function [LibraryAPI] declares.
var apiName = regexp.MustCompile(`(?m)^[a-z0-9_]+ \*?(vex_[a-z0-9_]+)\(`)

// The entry points of a library's runtime, as its C header declares
// them.
const LibraryAPI = `// Prepares the Vex runtime on the calling thread and runs the program's
// main, then returns. Call it once, before anything else; Vex code runs
// on this thread from then on. Without it, the first call of an exported
// function starts the program on its thread the same way.
void vex_start(void);

// Reports whether the program runs: vex_start, or the first call of an
// exported function, started it and vex_stop hasn't ended it. It may be
// called from any thread.
bool vex_is_running(void);

// Runs the tasks that are ready and the timers that are due. Returns the
// milliseconds until the next timer, or -1 when nothing is pending.
int64_t vex_poll(void);

// Runs ready work as vex_poll does, until nothing more is ready or
// vex_now_ns() reaches deadline_ns, checked between tasks: a task runs on
// to its next wait. Returns 0 while work is left ready, so the host polls
// again next frame, otherwise what vex_poll returns.
int64_t vex_poll_until(int64_t deadline_ns);

// Returns the monotonic clock vex_poll_until's deadline is measured on, in
// nanoseconds. It may be called from any thread, before vex_start too.
int64_t vex_now_ns(void);

// Lets Vex free the context of a callback that C no longer calls.
void vex_release(void *ctx);

// Returns a descriptor that becomes readable whenever vex_poll has work
// that didn't come from this thread, such as a timer coming due, or -1
// where there is none. vex_poll drains it.
int vex_wake_fd(void);

// Ends the program: stops its isolates at their next wait and joins their
// threads, drops pending timers and tasks, closes vex_wake_fd's descriptor
// and frees the heap, so the library can be unloaded with nothing left
// running, or started again with vex_start. Call it on the thread that
// called vex_start, outside any call into Vex, after stopping the host's
// own calls of callbacks.
void vex_stop(void);

// Collects garbage if enough was allocated since the last collection and
// the pause is predicted to end before deadline_ns on vex_now_ns()'s
// clock, so a host with time left before its next frame takes the pause
// there rather than inside a frame. Returns 1 if it collected, else 0.
// Call it on the thread that called vex_start.
int vex_collect_idle(int64_t deadline_ns);
`

// Reports types in the signature of extern or export function [f] that
// can't cross into C.
func (c *checker) nativeTypes(f *Func) {
	what, hint := "passed to C", "C functions take int, float, bool, string, string?, sized numbers such as int32, extern types, extern structs and enums, pointers, Bytes, [string] and fn(...) callbacks"
	if f.Decl.Export {
		switch name := f.Decl.Name.Name; {
		case slices.Contains(RuntimeEntryNames(), name):
			c.errorAt(f.Decl.Name, "use another name", "'%s' is already exported by the Vex runtime", name)
		case cLibraryNames[name]:
			c.errorAt(f.Decl.Name, "use another name, such as my_"+name, "export function '%s' would clash with the C library function of that name", name)
		}
		what, hint = "taken from C", "export functions take int, float, bool, string, string?, sized numbers such as int32, extern types, extern structs and extern enums, and pointers"
	}
	if f.Decl.Variadic && f.Decl.ThreadStack {
		c.errorAt(f.Decl.Name, "call it from a C function with fixed parameters that is @threadStack", "a C function with '...' can't be @threadStack")
	}
	if f.Decl.Variadic && len(f.Params) == 0 {
		c.errorAt(f.Decl.Name, "declare the first parameter, e.g. fn "+f.Name+"(format: string, ...)", "a C function with '...' needs a parameter before it")
	}
	for i, p := range f.Params {
		at := f.Decl.Params[i].Type
		if ft, ok := p.Type.(*FuncType); ok && f.Decl.Extern {
			c.callbackType(ft, at)
			continue
		}
		if f.Decl.Export && c.releasedError(at, p.Type, what) {
			continue
		}
		if p.Type != Invalid && !cValue(p.Type) && !IsExternStruct(p.Type) && !IsExternEnum(p.Type) && !runtimeValue(f, p.Type) && !(f.Decl.Extern && (bytesParam(p.Type) || StringsParam(p.Type))) {
			c.errorAt(at, hint, "%s can't be %s", p.Type, what)
		}
	}
	_, future := f.Result.(*Future)
	switch r := f.Result; {
	case r == Void || r == Invalid:
	case f.Decl.Export && Released(r) != nil:
		c.releasedError(f.Decl.Result, r, "returned to C")
	case future && f.Decl.Extern && strings.HasPrefix(f.Decl.CName, "vx_"):
		// Runtime functions, used by the standard library, may give futures.
	case runtimeValue(f, r), IsExternStruct(r), IsExternEnum(r):
	case f.Decl.Extern && IsExternEnum(optionalElem(r)):
		// nil when C gives a value that is no case.
	case f.Decl.Export && (r == String || Identical(r, &Optional{Elem: String})):
		c.errorAt(f.Decl.Result, "return a handle, or let C pass in a buffer", "export functions can't return strings yet, since C would hold memory Vex manages")
	case !cValue(r):
		what := "returned from C"
		if f.Decl.Export {
			what = "returned to C"
		}
		c.errorAt(f.Decl.Result, hint, "%s can't be %s", r, what)
	}
	if f.Decl.Export {
		if f.Owner != nil || f.Enum != nil {
			c.errorAt(f.Decl.Name, "move it to the top level", "only top-level functions can be exported")
		}
		if f.Name == "main" {
			c.errorAt(f.Decl.Name, "", "main can't be exported; it is where the program starts")
		}
		if strings.HasPrefix(f.Name, "vx_") {
			c.errorAt(f.Decl.Name, "choose a name that doesn't start with vx_", "names starting with vx_ are kept for the Vex runtime")
		}
	}
}

// Reports whether [t] is Bytes or Bytes?, which runtime functions, used by
// the standard library, may take and give as [f] does.
func runtimeValue(f *Func, t Type) bool {
	if o, ok := t.(*Optional); ok {
		t = o.Elem
	}
	return t == Bytes && f.Decl.Extern && strings.HasPrefix(f.Decl.CName, "vx_")
}

// Reports whether [t] is Bytes or Bytes?, which an extern function takes
// as two C parameters: a pointer to the bytes and their count.
func BytesParam(t Type) bool { return bytesParam(t) }

func bytesParam(t Type) bool {
	if o, ok := t.(*Optional); ok {
		t = o.Elem
	}
	return t == Bytes
}

// Reports whether [t] is `[string]`, which an extern function takes as a
// C array of strings followed by NULL, C's `const char **`.
func StringsParam(t Type) bool {
	l, ok := t.(*List)
	return ok && l.Elem == String
}

// Reports whether values of [t] can be passed to and from C.
func cValue(t Type) bool {
	switch t := t.(type) {
	case *Handle, *Pointer:
		return true
	case *Optional:
		switch t.Elem.(type) {
		case *Handle, *Pointer:
			return true
		}
		return t.Elem == String
	}
	switch t {
	case Int, Float, Bool, String, Invalid:
		return true
	}
	return false
}

// Reports what callback type [ft], at [at], uses that C can't call with.
func (c *checker) callbackType(ft *FuncType, at ast.Node) {
	const hint = "callbacks take int, float, bool, string, string?, sized numbers such as int32, extern types, extern structs and enums, pointers and Bytes, and return int, float, bool, an extern type, struct or enum, or a pointer"
	if ft.Throws != nil {
		c.errorAt(at, "catch errors inside the callback", "callbacks passed to C can't throw")
	}
	for _, p := range ft.Params {
		if c.releasedError(at, p, "passed to a callback") {
			return
		}
		if _, ok := p.(*FuncType); ok || !cValue(p) && !IsExternStruct(p) && !IsExternEnum(p) && !bytesParam(p) {
			c.errorAt(at, hint, "C can't pass %s to a callback", p)
			return
		}
	}
	if ft.Async {
		if r := ft.Result; r != Void && r != nil && r != Invalid {
			c.errorAt(at, "drop the result; C gets nothing back from a queued call", "an async fn callback can't return %s", r)
		}
		return
	}
	if c.releasedError(at, ft.Result, "returned from a callback") {
		return
	}
	if r := ft.Result; r != Void && r != nil && r != Invalid && !IsExternStruct(r) && !IsExternEnum(r) && (!cValue(r) || r == String || Identical(r, &Optional{Elem: String})) {
		c.errorAt(at, hint, "a callback passed to C can't return %s", r)
	}
}

// Returns the extern type with a release function that [t] is, alone or
// as an optional, or nil.
func Released(t Type) *Handle {
	if o, ok := t.(*Optional); ok {
		t = o.Elem
	}
	if h, ok := t.(*Handle); ok && h.Release != "" {
		return h
	}
	return nil
}

// Reports, at [at], that [t] is an extern type Vex releases, which only
// extern function results and pointers may hand over, when it is one.
func (c *checker) releasedError(at ast.Node, t Type, where string) bool {
	h := Released(t)
	if h != nil {
		c.errorAt(at, "declare another extern type, without release, for pointers C keeps", "%s can't be %s, since Vex releases it", h, where)
	}
	return h != nil
}

// Returns the type inside the optional [t], or nil.
func optionalElem(t Type) Type {
	if o, ok := t.(*Optional); ok {
		return o.Elem
	}
	return nil
}

// Matches the arguments of call [e] to the parameters of [f]. For an
// extern function with `...`, the arguments after its parameters follow,
// and must be values C's default argument promotions apply to.
func (c *checker) bindCall(e *ast.CallExpr, f *Func, callee string) []ast.Expr {
	if !f.Decl.Variadic {
		return c.bind(e, c.paramSlots(f), callee)
	}
	fixed := *e
	n := min(len(f.Params), len(e.Args))
	fixed.Args, fixed.Trailing = e.Args[:n], nil
	args := c.bind(&fixed, c.paramSlots(f), callee)
	if e.Trailing != nil {
		c.errorAt(e.Trailing, "pass the arguments inside ( )", "%s takes '...', so it can't take a trailing block", callee)
	}
	for _, a := range e.Args[n:] {
		if a.Name != nil {
			c.errorAt(a.Name, "remove the name", "arguments passed through '...' have no names")
		}
		t := c.expr(a.Value, nil)
		switch {
		case IsExternStruct(t):
			c.errorAt(a.Value, "declare it as a parameter before '...'", "%s is an extern struct, so it can't be passed through '...'", t)
		case !cValue(t):
			c.errorAt(a.Value, "pass int, float, bool, string, string?, an extern type or a pointer", "%s can't be passed to C through '...'", t)
		}
		args = append(args, a.Value)
	}
	return args
}

// Reports, at [id], that extern function [f] takes `...` and so can only
// be called, when it does.
// Reports, and returns true, when [f] has an internal parameter of
// another package, so it can't be used as a value here: its function type
// would have a parameter the caller can't pass.
func (c *checker) internalValue(at ast.Node, f *Func) bool {
	for _, p := range f.Params {
		if p.Internal != nil && !samePackage(p.Internal, c.mod) {
			c.errorAt(at, fmt.Sprintf("call it in a closure: fn(...) => %s(...)", qualifiedName(f)), "%s has the internal parameter '%s', so outside its package it can only be called, not used as a value", qualifiedName(f), p.Name)
			return true
		}
	}
	return false
}

func (c *checker) variadicValue(id *ast.Ident, f *Func) bool {
	if f.Decl.Variadic {
		c.errorAt(id, "call it, or wrap it in a closure with fixed parameters", "'%s' takes '...', so it can only be called", f.Name)
	}
	return f.Decl.Variadic
}
