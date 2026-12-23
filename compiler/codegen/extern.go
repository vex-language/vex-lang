package codegen

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/vex-language/vex-lang/compiler/types"
)

// C math functions on doubles that the C compiler knows: calls to them
// compile to single instructions where the CPU has one.
var mathBuiltins = map[string]int{
	"sqrt": 1, "cbrt": 1, "sin": 1, "cos": 1, "tan": 1, "asin": 1, "acos": 1, "atan": 1,
	"sinh": 1, "cosh": 1, "tanh": 1, "exp": 1, "exp2": 1, "log": 1, "log2": 1, "log10": 1,
	"floor": 1, "ceil": 1, "round": 1, "trunc": 1, "fabs": 1,
	"pow": 2, "atan2": 2, "hypot": 2, "fmod": 2, "fmin": 2, "fmax": 2,
}

// Returns the C type an extern or export function uses for [t], or
// [sized] when the signature names a sized number such as int32.
func externType(t types.Type, sized string) string {
	if sized != "" {
		return sized
	}
	switch t := t.(type) {
	case *types.Handle, *types.Pointer:
		return "void *"
	case *types.Struct:
		if types.IsExternStruct(t) {
			return cStructName(t)
		}
	case *types.Enum:
		if types.IsExternEnum(t) {
			return t.CRaw
		}
	case *types.Optional:
		switch t.Elem.(type) {
		case *types.Handle, *types.Pointer:
			return "void *"
		}
		if types.IsExternEnum(t.Elem) {
			return externType(t.Elem, "")
		}
		if t.Elem == types.Bytes {
			return "vx_list *"
		}
	}
	switch t {
	case types.Bytes:
		return "vx_list *"
	case types.Int:
		return "int64_t"
	case types.Float:
		return "double"
	case types.Bool:
		return "bool"
	case types.Void:
		return "void"
	}
	return "const char *"
}

// Returns C code giving the Vex value [x] of type [t] as C wants it.
func toC(t types.Type, x string) string {
	if h := types.Released(t); h != nil {
		if t == h {
			return "vx_res_ptr(" + x + ")"
		}
		return fmt.Sprintf("(%s.has ? vx_res_ptr(%s.v) : NULL)", x, x)
	}
	switch t := t.(type) {
	case *types.Optional:
		switch t.Elem.(type) {
		case *types.Handle, *types.Pointer:
			return fmt.Sprintf("(%s.has ? (void *)%s.v : NULL)", x, x)
		}
		if t.Elem == types.Bytes {
			return fmt.Sprintf("(%s.has ? %s.v : NULL)", x, x)
		}
		return fmt.Sprintf("(%s.has ? vx_cstr_borrow(%s.v) : NULL)", x, x)
	}
	if t == types.String {
		return "vx_cstr_borrow(" + x + ")"
	}
	if types.IsExternStruct(t) {
		return "vx_to_c_" + structIdent(t.(*types.Struct)) + "(" + x + ")"
	}
	if types.IsExternEnum(t) {
		return "vx_to_c_" + enumIdent(t.(*types.Enum)) + "(" + x + ")"
	}
	return x
}

// Returns C code giving the C value [x] as a Vex value of type [t].
func fromC(t types.Type, x string) string {
	switch t := t.(type) {
	case *types.Handle:
		if t.Release != "" {
			return adopt(t, x)
		}
	case *types.Enum:
		if types.IsExternEnum(t) {
			return fmt.Sprintf("vx_from_c_%s(%s, false)", enumIdent(t), x)
		}
	case *types.Optional:
		if e, ok := t.Elem.(*types.Enum); ok && types.IsExternEnum(e) {
			return fmt.Sprintf("vx_from_c_%s(%s, true)", enumIdent(e), x)
		}
		return fmt.Sprintf("({ %s r = %s; r ? (%s){true, %s} : (%s){false}; })", externType(t, ""), x, ctype(t), fromC(t.Elem, "r"), ctype(t))
	}
	switch t {
	case types.String:
		return "vx_str_from_c(" + x + ")"
	case types.Int, types.Float:
		return "(" + ctype(t) + ")" + x
	}
	if types.IsExternStruct(t) {
		return "vx_from_c_" + structIdent(t.(*types.Struct)) + "(" + x + ")"
	}
	return x
}

// Returns C code giving the C pointer [x] as a value of extern type [h],
// which owns it and releases it once it is unreachable or closed, through
// the thunk [releaseThunks] defines.
func adopt(h *types.Handle, x string) string {
	return fmt.Sprintf("vx_res_adopt(%s, vx_rel_%s, %s)", x, cid(h.Release), cQuote(h.Name))
}

// Defines, for the release function of each extern type in [info], a
// function of type void (*)(void *) that calls it, which the runtime calls
// when it releases a value. The release function itself takes a pointer to
// its own C type, and calling it through void (*)(void *) is undefined
// behavior that UndefinedBehaviorSanitizer and control-flow integrity stop.
// The thunk's own call still goes through a declaration that takes void *,
// as every extern function's declaration here does for a pointer, while C
// defines the function with its own pointer type and, as for sqlite3_close,
// perhaps a result: a direct call through an incompatible declaration,
// which no sanitizer checks and which is harmless where all object pointers
// share one representation, as on every target Vex supports. Declaring each
// C function with its real types is a change to the whole FFI.
func (g *gen) releaseThunks(info *types.Info) {
	done := map[string]bool{}
	for _, h := range info.Handles {
		if h.Release == "" || done[h.Release] {
			continue
		}
		done[h.Release] = true
		id := cid(h.Release)
		fmt.Fprintf(&g.codecDefs, "extern void vx_relc_%s(void *) __asm__(VX_SYM(%s));\n", id, cQuote(h.Release))
		fmt.Fprintf(&g.codecDefs, "VX_FN void vx_rel_%s(void *p) { vx_relc_%s(p); }\n", id, id)
	}
}

// Returns the two C arguments that pass [x], of type Bytes or Bytes?, to
// C without a copy: a pointer to its bytes and their count. Returns nil
// for other types. The collector never moves the bytes, and the pointer
// keeps them alive during the call.
func bytesArgs(t types.Type, x string) []string {
	if o, ok := t.(*types.Optional); ok && o.Elem == types.Bytes {
		return []string{fmt.Sprintf("(%s.has ? (uint8_t *)%s.v->data : NULL)", x, x), fmt.Sprintf("(%s.has ? %s.v->len : 0)", x, x)}
	}
	if t == types.Bytes {
		return []string{"(uint8_t *)" + x + "->data", x + "->len"}
	}
	return nil
}

// Returns the C function pointer type that C code calls the callback of
// type [ft] through: its context first, then its parameters.
func callbackPtr(ft *types.FuncType) string {
	params := []string{"void *"}
	for n, p := range ft.Params {
		if types.BytesParam(p) {
			params = append(params, "const uint8_t *", "int64_t")
			continue
		}
		params = append(params, callbackParamType(ft, n))
	}
	return callbackResultType(ft) + " (*)(" + strings.Join(params, ", ") + ")"
}

// Returns the C type of parameter [n] of callback type [ft]: the sized
// number its signature names, such as `int32_t`, or [callbackType].
func callbackParamType(ft *types.FuncType, n int) string {
	if n < len(ft.CParams) && ft.CParams[n] != "" {
		return ft.CParams[n]
	}
	return callbackType(ft.Params[n])
}

// Returns the C type of the result of callback type [ft].
func callbackResultType(ft *types.FuncType) string {
	if ft.CResult != "" {
		return ft.CResult
	}
	return callbackType(resultOf(ft))
}

// Returns the C type a callback takes or gives for [t]: a pointer keeps
// its element type, such as `int32_t *`, so the function C calls has the
// type C declares.
func callbackType(t types.Type) string {
	if o, ok := t.(*types.Optional); ok {
		if p, ok := o.Elem.(*types.Pointer); ok {
			t = p
		}
	}
	if p, ok := t.(*types.Pointer); ok {
		return ctype(p)
	}
	return externType(t, "")
}

func resultOf(ft *types.FuncType) types.Type {
	if ft.Result == nil {
		return types.Void
	}
	return ft.Result
}

// Returns the C parameters of the function C calls for a callback of type
// [ft], after its context, and C code giving each parameter as Vex wants
// it. Bytes come as a pointer and a count, copied into new Bytes.
func callbackParams(ft *types.FuncType) (params, args []string) {
	for n, p := range ft.Params {
		a := fmt.Sprintf("a%d", n)
		if types.BytesParam(p) {
			params = append(params, "const uint8_t *"+a, "int64_t "+a+"n")
			args = append(args, bytesFromC(p, a, a+"n"))
			continue
		}
		params = append(params, callbackParamType(ft, n)+" "+a)
		args = append(args, fromC(p, a))
	}
	return params, args
}

// Returns C code giving the [n] bytes at [x] as a copy of type [t], Bytes
// or Bytes?, which NULL makes empty or nil.
func bytesFromC(t types.Type, x, n string) string {
	if t == types.Bytes {
		return fmt.Sprintf("vx_ptr_bytes(%s, %s, 0)", x, n)
	}
	return fmt.Sprintf("(%s ? (%s){true, vx_ptr_bytes(%s, %s, 0)} : (%s){false})", x, ctype(t), x, n, ctype(t))
}

// Writes the function C calls for callback parameter [i] of extern
// function [f], which calls the Vex closure kept in its context. For an
// async fn it copies what C passed and queues the call onto the isolate
// owning the closure, so any thread may call it.
func (g *gen) trampoline(f *types.Func, i int, ft *types.FuncType) string {
	name := fmt.Sprintf("vx_cb_%s_%d", funcName(f), i)
	params, args := callbackParams(ft)
	params = append([]string{"void *ctx"}, params...)
	if ft.Async {
		g.queuedCallback(name, ft, params)
		return name
	}
	args = append([]string{"cb.env"}, args...)
	r := resultOf(ft)
	call := fmt.Sprintf("((%s)cb.fn)(%s)", fnPtrType(ft), strings.Join(args, ", "))
	if r != types.Void {
		call = "return " + toC(r, call)
		if ft.CResult != "" {
			call = "return (" + ft.CResult + ")" + toC(r, call[len("return "):])
		}
	}
	g.line("")
	g.line("static %s %s(%s) { vx_fn cb = vx_cb_fn(ctx); %s; }", callbackResultType(ft), name, strings.Join(params, ", "), call)
	return name
}

// Writes [name], the function C calls for an async fn callback of type
// [ft] with the C parameters [params], and the function that later runs
// the call on the isolate's event loop as a new task.
func (g *gen) queuedCallback(name string, ft *types.FuncType, params []string) {
	var fields, copies, frees, vals, vargs []string
	for n, p := range ft.Params {
		a := fmt.Sprintf("a%d", n)
		v := fmt.Sprintf("v%d", n)
		switch {
		case types.BytesParam(p):
			fields = append(fields, "char *"+a+"; int64_t "+a+"n;")
			copies = append(copies, fmt.Sprintf("m->%s = vx_cb_copy(%s, (size_t)(%s ? %sn : 0)); m->%sn = %sn;", a, a, a, a, a, a))
			vals = append(vals, decl(p, v)+" = "+bytesFromC(p, "(const uint8_t *)m->"+a, "m->"+a+"n")+";")
			frees = append(frees, "free(m->"+a+");")
		case p == types.String || types.Identical(p, &types.Optional{Elem: types.String}):
			fields = append(fields, "char *"+a+";")
			copies = append(copies, fmt.Sprintf("m->%s = vx_cb_copy(%s, %s ? strlen(%s) + 1 : 0);", a, a, a, a))
			vals = append(vals, decl(p, v)+" = "+fromC(p, "(const char *)m->"+a)+";")
			frees = append(frees, "free(m->"+a+");")
		default:
			fields = append(fields, callbackParamType(ft, n)+" "+a+";")
			copies = append(copies, fmt.Sprintf("m->%s = %s;", a, a))
			vals = append(vals, decl(p, v)+" = "+fromC(p, "m->"+a)+";")
		}
		vargs = append(vargs, v)
	}
	if len(fields) == 0 {
		fields = []string{"char unused;"}
	}
	spawn := g.valueSpawner(ft)
	sparams := []string{"vx_fn"}
	for _, p := range ft.Params {
		sparams = append(sparams, ctype(p))
	}
	g.line("")
	g.line("typedef struct { %s } vx_cbm_%s;", strings.Join(fields, " "), name)
	g.line("VX_FN vx_future *%s(%s);", spawn, strings.Join(sparams, ", "))
	g.line("static void vx_cbr_%s(void *ctx, char *buf) {", name)
	g.line("    vx_cbm_%s *m = (vx_cbm_%s *)buf;", name, name)
	for _, v := range vals {
		g.line("    %s", v)
	}
	for _, f := range frees {
		g.line("    %s", f)
	}
	g.line("    %s(%s);", spawn, strings.Join(append([]string{"((vx_cb_ctx *)ctx)->fn"}, vargs...), ", "))
	g.line("}")
	g.line("static void %s(%s) {", name, strings.Join(params, ", "))
	g.line("    vx_cbm_%s *m = (vx_cbm_%s *)vx_cb_copy(&(vx_cbm_%s){0}, sizeof(vx_cbm_%s));", name, name, name, name)
	for _, c := range copies {
		g.line("    %s", c)
	}
	g.line("    vx_cb_post(ctx, vx_cbr_%s, (char *)m);", name)
	g.line("}")
}

// Returns C code giving the closure [x] of type [ft] to C as a callback's
// context.
func keepFn(ft *types.FuncType, x string) string {
	return fmt.Sprintf("vx_keep_fn(%s, %t)", x, ft.Async)
}

// Writes the Vex side of extern function [f]: a wrapper with a Vex
// signature that converts strings and calls the C function.
func (g *gen) externFunction(f *types.Func) {
	cname := f.Decl.CName
	if cname == "" {
		cname = f.Name
	}
	var params, cparams, args, keep, pre []string
	floats := f.Result == types.Float && f.CResult == ""
	native := runtimeSigs[cname]
	for i, p := range f.Params {
		name := fmt.Sprintf("a%d", i)
		params = append(params, decl(p.Type, name))
		if h := types.Released(p.Type); h == p.Type {
			keep = append(keep, name)
		} else if h != nil {
			keep = append(keep, name+".v")
		}
		if ft, ok := p.Type.(*types.FuncType); ok {
			cparams = append(cparams, callbackPtr(ft), "void *")
			args = append(args, g.trampoline(f, i, ft), keepFn(ft, name))
			floats = false
			continue
		}
		if types.StringsParam(p.Type) {
			// The array lives in collected memory, kept alive with the
			// strings it points at until C returns.
			arr := fmt.Sprintf("s%d", i)
			pre = append(pre, fmt.Sprintf("const char **%s = vx_cstr_array(%s);", arr, name))
			keep = append(keep, arr)
			cparams = append(cparams, "const char **")
			args = append(args, arr)
			floats = false
			continue
		}
		if bytes := bytesArgs(p.Type, name); bytes != nil && !strings.HasPrefix(cname, "vx_") {
			cparams = append(cparams, "uint8_t *", "int64_t")
			args = append(args, bytes...)
			floats = false
			continue
		}
		cparams = append(cparams, externType(p.Type, f.CParams[i]))
		floats = floats && p.Type == types.Float && f.CParams[i] == ""
		arg := toC(p.Type, name)
		if p.Type == types.String && i < len(native.strs) && native.strs[i] {
			arg = name
		}
		if f.CParams[i] != "" {
			arg = "(" + f.CParams[i] + ")" + arg
		}
		args = append(args, arg)
	}
	if len(params) == 0 {
		params, cparams = []string{"void"}, []string{"void"}
	}
	callee := cname
	arity, math := mathBuiltins[cname]
	switch {
	case floats && math && arity == len(f.Params):
		callee = "__builtin_" + cname
	case native.result != "":
	default:
		callee = "vx_c_" + funcName(f)
		g.line("")
		g.line("extern %s %s(%s) __asm__(VX_SYM(%s));", externType(f.Result, f.CResult), callee, strings.Join(cparams, ", "), cQuote(cname))
		if f.Decl.ThreadStack || f.Module != nil && f.Module.ThreadStack {
			callee = g.threadStackCall(f, callee, cparams)
		}
	}
	call := callee + "(" + strings.Join(args, ", ") + ")"
	result := fromC(f.Result, call)
	if native.result == "vx_str" {
		switch {
		case f.Result == types.String:
			result = call
		case types.Identical(f.Result, &types.Optional{Elem: types.String}):
			// A runtime function gives no string with a null pointer.
			result = fmt.Sprintf("({ vx_str r = %s; r.ptr ? (%s){true, r} : (%s){false}; })", call, ctype(f.Result), ctype(f.Result))
		}
	}
	g.line("")
	g.line("static inline %s {", decl(f.Result, funcName(f)+"("+strings.Join(params, ", ")+")"))
	for _, p := range pre {
		g.line("    %s", p)
	}
	switch {
	case len(keep) > 0:
		// The values that own C pointers stay reachable until C returns,
		// so the collector can't release a pointer C is using.
		if f.Result == types.Void {
			g.line("    %s;", call)
		} else {
			g.line("    %s;", decl(f.Result, "r = "+result))
		}
		for _, k := range keep {
			g.line("    VX_KEEP(%s);", k)
		}
		if f.Result != types.Void {
			g.line("    return r;")
		}
	case f.Result == types.Void:
		g.line("    %s;", call)
	default:
		g.line("    return %s;", result)
	}
	g.line("}")
}

// Writes a function with the C signature [cparams] of extern function
// [f] that calls [callee] on the thread's own stack, and returns its name.
// The arguments and the result go through a struct on the caller's stack.
func (g *gen) threadStackCall(f *types.Func, callee string, cparams []string) string {
	name := "vx_ts_" + funcName(f)
	result := externType(f.Result, f.CResult)
	var fields, params, inits, args []string
	if cparams[0] != "void" {
		for i, t := range cparams {
			p := fmt.Sprintf("p%d", i)
			fields = append(fields, cDecl(t, p)+";")
			params = append(params, cDecl(t, p))
			inits = append(inits, p)
			args = append(args, "a->"+p)
		}
	}
	call := callee + "(" + strings.Join(args, ", ") + ")"
	ret := ""
	if f.Result != types.Void {
		fields = append(fields, cDecl(result, "r")+";")
		call = "a->r = " + call
		ret = " return a.r;"
	}
	if len(fields) == 0 {
		fields = []string{"char unused;"}
	}
	if len(params) == 0 {
		params, inits = []string{"void"}, []string{"0"}
	}
	g.line("typedef struct { %s } %s_args;", strings.Join(fields, " "), name)
	g.line("static void %s_run(void *v) { %s_args *a = v; %s; }", name, name, call)
	g.line("static %s %s(%s) { %s_args a = {%s}; vx_on_thread_stack(%s_run, &a);%s }", result, name, strings.Join(params, ", "), name, strings.Join(inits, ", "), name, ret)
	return name
}

// Returns the C declaration of [name] with the C type [t], which may be
// a function pointer type such as `void (*)(void *)`.
func cDecl(t, name string) string {
	if i := strings.Index(t, "(*)"); i >= 0 {
		return t[:i+2] + name + t[i+2:]
	}
	if strings.HasSuffix(t, "*") {
		return t + name
	}
	return t + " " + name
}

// Writes the C function that export function [f] gives C code to call,
// under [f]'s own name, converting to and from Vex values.
func (g *gen) exportFunction(f *types.Func) {
	var params, args []string
	for i, p := range f.Params {
		name := fmt.Sprintf("a%d", i)
		params = append(params, externType(p.Type, f.CParams[i])+" "+name)
		args = append(args, fromC(p.Type, name))
	}
	if len(params) == 0 {
		params = []string{"void"}
	}
	call := funcName(f) + "(" + strings.Join(args, ", ") + ")"
	g.line("")
	g.line("%s %s(%s) {", externType(f.Result, f.CResult), f.Name, strings.Join(params, ", "))
	if g.library {
		g.line("    VX_LIB_EXPORT(%s);", cQuote(f.Name))
	} else {
		g.line("    VX_LIB_CALL(%s);", cQuote(f.Name))
	}
	if f.Result == types.Void {
		g.line("    %s;", call)
	} else {
		if types.IsExternStruct(f.Result) || types.IsExternEnum(f.Result) {
			g.line("    return %s;", toC(f.Result, call))
		} else {
			g.line("    return (%s)%s;", externType(f.Result, f.CResult), toC(f.Result, call))
		}
	}
	g.line("}")
}

// The C signature of a runtime function.
type runtimeSig struct {
	result string

	// Whether each parameter is a `vx_str`.
	strs []bool
}

// The signatures of the runtime functions. A runtime function that takes
// or gives `vx_str` gets Vex strings as they are, with their length, so
// text holding NUL bytes passes through whole.
var runtimeSigs = func() map[string]runtimeSig {
	m := map[string]runtimeSig{}
	re := regexp.MustCompile(`(?m)^VX_FN (?:inline )?([A-Za-z_][A-Za-z0-9_ ]*?[ *]+)(vx_[A-Za-z0-9_]+)\(([^)]*)\)`)
	for _, sm := range re.FindAllStringSubmatch(runtime+cryptoRuntime, -1) {
		sig := runtimeSig{result: strings.TrimSpace(sm[1])}
		for _, p := range strings.Split(sm[3], ",") {
			sig.strs = append(sig.strs, strings.HasPrefix(strings.TrimSpace(p), "vx_str "))
		}
		m[sm[2]] = sig
	}
	return m
}()
