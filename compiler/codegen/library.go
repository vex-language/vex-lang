package codegen

import (
	"fmt"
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
	// The first thread to call an exported function starts the program,
	// once: after vex_stop, calls fail the entry check. Another thread
	// that calls while it starts, main included, is told so.
	g.line("VX_PFN void vx_lib_autostart(const char *name) {")
	g.line("    static bool starting;")
	g.line("    bool other = __atomic_load_n(&starting, __ATOMIC_ACQUIRE);")
	g.line("    if (!other && (vx_started || __atomic_load_n(&vx_lib_ran, __ATOMIC_ACQUIRE))) return;")
	g.line("    if (other || __atomic_exchange_n(&starting, true, __ATOMIC_ACQ_REL)) {")
	g.line("        fflush(stdout);")
	g.line("        fprintf(stderr, \"error: %%s was called while the program is starting on another thread, whose call of an exported function started it; call Vex from that thread\\n\", name);")
	g.line("        vx_logcat_drain();")
	g.line("        _Exit(1);")
	g.line("    }")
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
	b.WriteString(types.LibraryAPI)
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
	out = append(out, types.RuntimeEntryNames()...)
	for _, f := range info.Funcs {
		if f.Decl.Export {
			out = append(out, f.Name)
		}
	}
	return out
}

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
