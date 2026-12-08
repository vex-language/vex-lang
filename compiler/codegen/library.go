package codegen

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/vex-language/vex-lang/compiler/types"
)

// Writes vex_start, which a library has in place of a C main: it prepares
// the runtime with the calling thread's stack and runs main, then returns.
// Also writes vx_lib_autostart, which runs it from the first call of an
// exported function when the host never called it.
// An async main runs as the first task until it first waits, and the
// host's calls of vex_poll run the rest; an error it throws later stops
// the program from the vex_poll that finds it. [vars] and [consts] tell
// whether the program has variables outside functions and constants built
// at startup.
func (g *gen) libraryStart(info *types.Info, vars, consts bool) {
	main := mainFunc(info)
	if main != nil && main.Async && main.Throws != nil {
		g.line("static void vx_main_failed(void *err) {")
		g.line("    vx_uncaught(%s, err);", errorMessage(info, main.Throws, "err"))
		g.line("}")
		g.line("")
	}
	g.line("void vex_start(void) {")
	g.line("    vx_lib_init();")
	g.line("    vx_lib_depth++;")
	g.line("    vx_files = vx_srcs;")
	// After vex_stop, the globals still name the last run's heap.
	if vars {
		g.line("    memset(&vx_v, 0, sizeof vx_v);")
		g.line("    memset(vx_vs, 0, sizeof vx_vs);")
		g.line("    vx_vars_parts = vx_v_parts;")
		g.line("    vx_vars_len = vx_v_len;")
	}
	if consts {
		g.line("    memset(&vx_k, 0, sizeof vx_k);")
		g.line("    vx_consts_init();")
	}
	switch {
	case main == nil:
	case main.Async && main.Throws != nil:
		g.line("    vx_future *f = sp_fn_main();")
		g.line("    if (f->state == 2) vx_main_failed(f->err);")
		g.line("    vx_main_uncaught = vx_main_failed;")
		g.line("    vx_main_future = f;")
	case main.Async:
		g.line("    (void)sp_fn_main();")
	case main.Throws != nil:
		g.line("    void *err = NULL;")
		g.line("    fn_main(&err);")
		g.line("    if (err) vx_uncaught(%s, err);", errorMessage(info, main.Throws, "err"))
	default:
		g.line("    fn_main();")
	}
	g.line("    vx_lib_depth--;")
	g.line("}")
	g.line("")
	// The first thread to call an exported function starts the program;
	// one that comes while it starts fails the entry check.
	g.line("VX_PFN void vx_lib_autostart(void) {")
	g.line("    static bool starting;")
	g.line("    if (vx_started || __atomic_exchange_n(&starting, true, __ATOMIC_ACQ_REL)) return;")
	g.line("    vex_start();")
	g.line("    __atomic_store_n(&starting, false, __ATOMIC_RELEASE);")
	g.line("}")
}

// Returns the C header of the library built from the program described
// by [info], named [name]: the runtime's entry points and the program's
// exported functions, with the extern structs they take or return.
func Header(info *types.Info, name string) string {
	var b strings.Builder
	guard := "VEX_" + strings.ToUpper(cIdent(name)) + "_H"
	fmt.Fprintf(&b, "// The C interface of the Vex library %s, written by vex build.\n", name)
	fmt.Fprintf(&b, "#ifndef %s\n#define %s\n\n", guard, guard)
	b.WriteString("#include <stdbool.h>\n#include <stdint.h>\n\n")
	b.WriteString("#ifdef __cplusplus\nextern \"C\" {\n#endif\n\n")
	b.WriteString(libraryAPI)
	var exports []*types.Func
	for _, f := range info.Funcs {
		if f.Decl.Export {
			exports = append(exports, f)
		}
	}
	structs, bytes := headerTypes(exports)
	if bytes {
		b.WriteString("\n// A Vex Bytes value, which C passes back as it got it.\ntypedef struct vx_list vx_list;\n")
	}
	for _, s := range structs {
		kind := "struct"
		if s.Decl.Union {
			kind = "union"
		}
		fmt.Fprintf(&b, "\ntypedef %s {\n", kind)
		for _, f := range externFields(s) {
			if f.C != nil {
				fmt.Fprintf(&b, "    %s %s%s;\n", cFieldType(f.Type, f.C), f.Name, f.C.Suffix())
			}
		}
		fmt.Fprintf(&b, "} %s;\n", cStructName(s))
	}
	if len(exports) > 0 {
		b.WriteString("\n// The program's exported functions.\n")
	}
	for _, f := range exports {
		var params []string
		for i, p := range f.Params {
			params = append(params, fmt.Sprintf("%s %s", externType(p.Type, f.CParams[i]), p.Name))
		}
		if len(params) == 0 {
			params = []string{"void"}
		}
		fmt.Fprintf(&b, "%s %s(%s);\n", externType(f.Result, f.CResult), f.Name, strings.Join(params, ", "))
	}
	fmt.Fprintf(&b, "\n#ifdef __cplusplus\n}\n#endif\n\n#endif\n")
	return b.String()
}

// Returns the symbols a shared library built from the program described
// by [info] exports: the runtime's entry points and the program's
// exported functions.
func LibraryExports(info *types.Info) []string {
	var out []string
	for _, m := range apiName.FindAllStringSubmatch(libraryAPI, -1) {
		out = append(out, m[1])
	}
	for _, f := range info.Funcs {
		if f.Decl.Export {
			out = append(out, f.Name)
		}
	}
	return out
}

// Matches the name of each function [libraryAPI] declares.
var apiName = regexp.MustCompile(`(?m)^[a-z0-9_]+ \*?(vex_[a-z0-9_]+)\(`)

// The runtime's entry points, as the header declares them.
const libraryAPI = `// Prepares the Vex runtime on the calling thread and runs the program's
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

// Returns the extern structs that [fns] take or return, each after those
// it holds, and whether any of them takes or returns Bytes.
func headerTypes(fns []*types.Func) ([]*types.Struct, bool) {
	var out []*types.Struct
	done := map[*types.Struct]bool{}
	bytes := false
	var visit func(s *types.Struct)
	visit = func(s *types.Struct) {
		if done[s] {
			return
		}
		done[s] = true
		for _, f := range externFields(s) {
			if inner := heldStruct(f); inner != nil {
				visit(inner)
			}
		}
		out = append(out, s)
	}
	use := func(t types.Type) {
		if o, ok := t.(*types.Optional); ok {
			t = o.Elem
		}
		if s, ok := t.(*types.Struct); ok && types.IsExternStruct(s) {
			visit(s)
		}
		if t == types.Bytes {
			bytes = true
		}
	}
	for _, f := range fns {
		for _, p := range f.Params {
			use(p.Type)
		}
		use(f.Result)
	}
	return out, bytes
}

// Returns [s] with each character that can't be in a C identifier
// replaced by an underscore.
func cIdent(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' {
			return r
		}
		return '_'
	}, s)
}
