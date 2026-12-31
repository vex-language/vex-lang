// Package codegen translates a checked Vex program into C.
package codegen

import (
	_ "embed"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/vex-language/vex-lang/compiler/ast"
	"github.com/vex-language/vex-lang/compiler/lexer"
	"github.com/vex-language/vex-lang/compiler/types"
)

//go:generate go run ../../tools/unigen -ucd ../../tools/unigen/ucd -o runtime/vexuni.h

//go:embed runtime/vexrt.h
var runtimeSrc string

//go:embed runtime/vexuni.h
var unicodeTables string

// The C runtime, with the Unicode tables in place of the line that
// includes them.
var runtime = strings.Replace(runtimeSrc, "#include \"vexuni.h\"\n", unicodeTables, 1)

// The runtime side of `vex:crypto`, added only to programs that import it,
// since it links Monocypher and the system's cryptography library.
//
//go:embed runtime/crypto.h
var cryptoRuntime string

type gen struct {
	// The index of the source file being translated, for runtime errors.
	file int

	info *types.Info
	b    *strings.Builder
	ind  int

	// The function or closure being generated: C code reading each variable
	// (an lvalue), the address of each boxed variable, the names in use and
	// the method's `self`, if any.
	vals  map[*types.Var]string
	boxes map[*types.Var]string

	// What is known about its ints and list lengths, to leave out checks
	// that can't fail.
	rng *ranges

	// Set while generating the values of constants, whose lists and maps
	// are frozen.
	constMode bool

	// Set when functions keep frames for stack traces.
	traces bool

	// Whether the program is built as a library for a host, whose
	// exported functions start it when the host hasn't.
	library bool

	// Where the variables of each function are recorded for a debugger,
	// or nil.
	debug *DebugInfo

	// The `#line` directive that points the C lines being written at the
	// statement they come from, or "" for lines that come from no
	// statement. Directives are written only into [root], the builder of
	// the function being generated, at the start of its lines, and only
	// when [lines], the options naming the files, is set.
	srcLine string
	root    *strings.Builder
	lines   *Options

	// The name shown in stack traces for the function being generated, set
	// while it has a frame that its calls record their lines in.
	frameName string

	// The names of local functions, by the closure that makes each one.
	localNames map[*ast.FuncLit]string

	// The temporaries pattern variables are stored in while their pattern
	// is tested.
	patTemps map[*types.Var]string
	used     map[string]bool
	tmp      int
	self     *types.Var

	// Lists and structs that need a function to show their values.
	reprs map[string]types.Type

	// The C function of each closure.
	litNames map[*ast.FuncLit]string

	// The closures whose environments live on the stack: those passed
	// straight to a built-in member or a function that only calls them
	// during the call, and those kept in a local that is only called.
	stackLits map[*ast.FuncLit]bool

	// The escape state of the parameters of the functions looked at so
	// far.
	escapes map[*types.Func]*paramEscape

	// The closures that capture each variable, and the [types.Info] they
	// were found in.
	capturers     map[*types.Var][]*ast.FuncLit
	capturersInfo *types.Info

	// While a built-in member call is generated, where the declarations of
	// the stack environments of its closures go; nil otherwise.
	envDecls *[]string

	// The prototypes of the wrappers of functions used as values.
	wrapDecls strings.Builder

	// The wrappers of extern functions, which every unit that calls one
	// compiles, so a C function that this target lacks is only named by
	// the units that call it.
	externDefs strings.Builder

	// The translation units the code is written into, by name, and the
	// one being written.
	units map[string]*unit
	cur   *unit

	// Encoders and decoders of values sent between isolates, by mangled
	// type, the entry functions of new isolates, and the comparisons that
	// sort lists.
	codecs     map[string]bool
	codecDecls strings.Builder

	// The C variable holding the value of each `if` used as a value, while
	// its branches are written.
	ifResults map[*ast.IfExpr]string
	codecDefs strings.Builder

	// The C variable each collection being built adds its elements to.
	builds map[ast.Expr]string
	fills  map[ast.Expr]fill

	// Named functions used as values, which need a wrapper.
	fnValues map[*types.Func]bool

	// Functions used as throwing function values, which get a wrapper
	// taking the error slot.
	throwingValues map[*types.Func]bool

	// Optional and record types, which each need a C struct, by name.
	opts map[string]*types.Optional
	recs map[string]*types.Record

	// While an optional chain is generated: C code standing for its
	// receiver, and the chains being generated.
	recvs    map[ast.Expr]string
	chaining map[ast.Expr]bool

	// The result type and thrown type of the function or closure being
	// generated, and the try expressions around the current expression.
	result types.Type
	throws types.Type
	tries  []tryGen

	// The blocks and loops around the current statement, innermost last,
	// with the work a jump out of them must do first.
	frames []*frame

	// The loops being generated, by body.
	loopBodies map[*ast.Block]*loopInfo

	// The value type of the stream function being generated.
	yields types.Type

	// Set while generating a generator's body, whose yields store into
	// its iterator.
	generating bool

	// The iterator descriptors written so far, by element type.
	genDescs map[string]bool

	// The type identities written so far.
	dyn dynTypes

	// The enums of the JSON module, and the functions converting values
	// to and from them, which come after the constants they may use.
	json, jsonErr *types.Enum
	jsonDefs      strings.Builder
}

// Options choose what the generated program carries.
type Options struct {
	// Whether runtime errors list the calls that led to them. Each call
	// then records itself, which slows down programs made of many small
	// calls.
	Traces bool

	// Where the C compiler reads the generated C from. When set, the C of
	// each statement starts with a `#line` directive naming its Vex source,
	// so debuggers show and stop at Vex lines, and the code in between
	// points back at this file.
	CFile string

	// The paths those directives name: one for each file of
	// [types.Info.Files], or the one source file of a program without
	// them.
	Paths []string

	// When set, receives the functions and variables of the program for a
	// debugger, and the C keeps the functions that show values, so the
	// debugger can call them.
	Debug *DebugInfo

	// Builds a library instead of a program: no C main, but vex_start,
	// which prepares the runtime on the calling thread, runs main and
	// returns, leaving the rest to the host's calls of vex_poll.
	Library bool
}

// Returns the C source of the program described by [info], with stack
// traces. [srcName] is the file name shown in runtime errors.
func Generate(info *types.Info, srcName string) string {
	return GenerateWith(info, srcName, Options{Traces: true})
}

// Like [Generate], with the choices in [opts].
func GenerateWith(info *types.Info, srcName string, opts Options) string {
	return GenerateUnits(info, srcName, opts).Join(opts.CFile)
}

// A program's C split into translation units that compile on their own,
// so a build can reuse the objects of units whose text hasn't changed.
// Each unit is compiled with VX_SPLIT defined, after [Prelude], [Runtime]
// and [Header]; the runtime is compiled once more on its own, with
// VX_RT_DEFINE also defined, to hold its definitions.
type Split struct {
	// The macros the runtime reads, such as VX_TRACES.
	Prelude string

	// The runtime, the same for every program with the same prelude.
	Runtime string

	// The program's declarations, which every unit includes.
	Header string

	// The program's units in a stable order. The first is compiled with
	// VX_PROG_DEFINE defined, so it holds the definitions of the
	// functions and data that [Header] defines.
	Units []Unit
}

// A translation unit of a program.
type Unit struct {
	// Tells the unit apart from the program's others, such as "main" or
	// "mod3net" for the module `net`.
	Name string
	Text string

	// Set when the unit includes C headers from outside the program,
	// whose changes don't show in [Text].
	External bool
}

// Returns the C of [s] as one translation unit. When [cfile], the file
// the C compiler reads it from, is set, a `#line` directive points back
// at it after each run of lines from Vex source.
func (s *Split) Join(cfile string) string {
	var b strings.Builder
	b.WriteString(s.Prelude)
	b.WriteString(s.Runtime)
	b.WriteString(s.Header)
	for _, u := range s.Units {
		b.WriteString(u.Text)
	}
	if cfile != "" {
		return PointBack(b.String(), cfile)
	}
	return b.String()
}

// Like [GenerateWith], split into translation units.
func GenerateUnits(info *types.Info, srcName string, opts Options) *Split {
	g := &gen{traces: opts.Traces, info: info, reprs: map[string]types.Type{}, fnValues: map[*types.Func]bool{}, throwingValues: map[*types.Func]bool{},
		opts: map[string]*types.Optional{}, recs: map[string]*types.Record{}, recvs: map[ast.Expr]string{}, chaining: map[ast.Expr]bool{},
		builds: map[ast.Expr]string{}, fills: map[ast.Expr]fill{}, litNames: map[*ast.FuncLit]string{}, stackLits: map[*ast.FuncLit]bool{}, escapes: map[*types.Func]*paramEscape{}, localNames: map[*ast.FuncLit]string{}, codecs: map[string]bool{},
		ifResults: map[*ast.IfExpr]string{}}
	g.library = opts.Library && !info.Testing
	if opts.CFile != "" {
		g.lines = &opts
	}
	if opts.Debug != nil {
		g.debug = opts.Debug
		g.debug.Funcs = map[string]*DebugFunc{}
	}
	g.collectOptionals()
	for _, t := range info.Types {
		g.needRepr(t)
	}
	for _, s := range info.Structs {
		g.needRepr(s)
	}
	for _, e := range info.Enums {
		g.needRepr(e)
	}
	for _, o := range info.Wraps {
		g.needRepr(o)
	}
	for _, t := range info.Converts {
		g.needRepr(t)
	}
	for _, t := range info.TypeTests {
		g.needRepr(t)
	}
	for _, t := range info.PatternTests {
		g.needRepr(t)
	}

	// Function bodies come first, since they discover the closures and
	// function values whose declarations must precede them. Each goes
	// into a translation unit: its module's, or one of those the modules
	// share.
	g.units = map[string]*unit{}
	mainUnit := g.unit("main", "m", 0, 0)
	g.use(g.unit("types", "t", 1, 0))
	for _, s := range heapStructs(info) {
		g.constructor(s)
	}
	for _, s := range externStructs(info) {
		g.externConverters(s)
	}
	for _, e := range info.Enums {
		if types.IsExternEnum(e) {
			g.externEnumConverters(e)
		}
	}
	for _, e := range info.Enums {
		for _, cs := range e.Cases {
			g.caseConstructor(cs)
		}
	}
	g.use(g.unit("reprs", "p", 2, 0))
	for _, name := range g.reprNames() {
		g.repr(name, g.reprs[name])
	}
	copies := map[*types.Func]bool{}
	for _, f := range info.Funcs {
		for _, c := range f.Copies {
			copies[c] = true
		}
	}
	for _, f := range info.Funcs {
		g.use(g.funcUnit(f, copies[f]))
		g.function(f)
		if f.Owner != nil && directIterator(f.Owner) == f {
			g.iteratorInto(f)
		}
	}
	// The starting values of constants and variables come before the
	// function value wrappers, which they can use too.
	g.use(mainUnit)
	consts := g.constsInit(info)
	vars := g.varsInit(info)
	for _, f := range info.Funcs {
		g.use(g.funcUnit(f, copies[f]))
		if g.fnValues[f] {
			g.fnValueWrapper(f, false)
		}
		if g.throwingValues[f] {
			g.fnValueWrapper(f, true)
		}
		if f.Async && !f.Streams() {
			g.spawnWrapper(f)
		}
	}
	g.use(mainUnit)

	var prelude strings.Builder
	if g.traces {
		prelude.WriteString("#define VX_TRACES 1\n")
	}
	if info.Testing {
		prelude.WriteString("#define VX_TEST_CLOCK 1\n")
	}
	rt := runtime
	for _, m := range info.Modules {
		if m.Path == "vex:crypto" {
			rt += cryptoRuntime
		}
	}

	var out strings.Builder
	g.b, g.ind = &out, 0
	g.line("")
	g.line("// --- Program ---")
	g.line("")
	g.b.WriteString(programLinkage)
	for _, s := range heapStructs(info) {
		g.line("typedef struct %s %s;", structName(s), structName(s))
	}
	for _, e := range info.Enums {
		g.line("typedef struct %s %s;", enumName(e), enumName(e))
	}
	g.tyinfoType()
	g.valueTypedefs()
	g.descType()
	g.writeTypeInfos()
	g.externLayouts(info)
	for _, s := range heapStructs(info) {
		if s.ByValue() {
			continue
		}
		g.line("struct %s {", structName(s))
		if len(s.Interfaces) > 0 {
			g.line("    const vx_desc *vx_t;")
		}
		if types.IsExternUnion(s) {
			// It holds no pointers the collector follows.
			g.line("    %s u;", cStructName(s))
		}
		var fields []string
		for _, f := range g.storedFields(s) {
			fields = append(fields, decl(f.Type, "f_"+f.Name))
			g.line("    %s;", fields[len(fields)-1])
		}
		// Each lazy field keeps its state, 0 before the first read, 1 while
		// computing and 2 once set, and its value.
		for _, m := range s.Methods {
			if m.Decl.Lazy {
				fields = append(fields, "int32_t lz_"+m.Name, decl(m.Result, "lzv_"+m.Name))
				g.line("    int32_t lz_%s;", m.Name)
				g.line("    %s;", fields[len(fields)-1])
			}
		}
		g.line("};")
		g.layoutMacro(structName(s), fields)
	}
	for _, e := range info.Enums {
		g.enumStruct(e)
	}
	g.line("")
	for _, s := range heapStructs(info) {
		g.line("VX_PFN %s;", g.constructorSig(s))
	}
	for _, e := range info.Enums {
		for _, cs := range e.Cases {
			g.line("VX_PFN %s;", caseSig(cs))
		}
	}
	for _, name := range g.reprNames() {
		g.line("VX_PFN vx_str repr_%s(%s);", name, decl(g.reprs[name], "v"))
		g.line("VX_PFN void wr_%s(vx_buf *b, %s);", name, decl(g.reprs[name], "v"))
		if showsInline(g.reprs[name]) {
			g.line("VX_PFN vx_str show_%s(%s);", name, decl(g.reprs[name], "v"))
		}
	}
	for _, f := range info.Funcs {
		if f.Decl.Variadic {
			continue
		}
		if f.Decl.Extern {
			g.line("static inline %s;", g.signature(f, false))
			continue
		}
		g.line("VX_PFN %s;", g.signature(f, false))
		if f.Owner != nil && directIterator(f.Owner) == f {
			if st := g.stackIterator(f); st != nil {
				g.line("VX_PFN %s;", intoSig(f, st))
			}
		}
		if f.Async && !f.Streams() {
			g.line("VX_PFN %s;", spawnSig(f))
		}
	}
	g.b.WriteString(g.wrapDecls.String())
	for _, s := range info.Structs {
		if len(s.Interfaces) > 0 {
			g.structDescriptor(s)
		}
	}
	for _, e := range info.Enums {
		if len(e.Interfaces) > 0 {
			g.enumDescriptor(e)
		}
	}
	g.releaseThunks(info)
	g.b.WriteString(g.codecDecls.String())
	g.b.WriteString(g.codecDefs.String())
	g.b.WriteString(g.externDefs.String())
	g.constsStruct(info)
	g.varsStruct(info)
	g.b.WriteString(g.jsonDefs.String())
	header := out.String()

	g.enter(&mainUnit.defs)
	g.b.WriteString(consts)
	g.b.WriteString(vars)
	g.keepReprs()
	g.line("")
	names := []string{cQuote(srcName)}
	if len(info.Files) > 1 {
		names = names[:0]
		for _, f := range info.Files {
			names = append(names, cQuote(f.Name))
		}
	}
	g.line("static const char *const vx_srcs[] = {%s};", strings.Join(names, ", "))
	g.line("")
	if info.Testing {
		g.testWrappers()
	}
	switch {
	case opts.Library && info.Testing:
		g.testLibraryMain(vars != "", consts != "")
	case opts.Library:
		g.libraryStart(info, vars != "", consts != "")
	default:
		g.programMain(info, vars != "", consts != "")
	}
	// The functions giving extern constants include the program's C
	// headers, which the build can't see change, so they have a unit of
	// their own.
	cheaders := g.unit("cheaders", "h", 4, 0)
	cheaders.external = true
	g.enter(&cheaders.defs)
	g.externConsts(info)

	split := &Split{Prelude: prelude.String(), Runtime: rt, Header: header}
	for _, u := range g.sortedUnits() {
		text := u.decls.String() + u.defs.String() + u.lams.String()
		if u != mainUnit && strings.TrimSpace(text) == "" {
			continue
		}
		split.Units = append(split.Units, Unit{Name: u.name, Text: text, External: u.external})
	}
	return split
}

// Writes the C main of the program described by [info]. [vars] and
// [consts] tell whether it has variables and constants kept in globals.
func (g *gen) programMain(info *types.Info, vars, consts bool) {
	g.line("int main(int argc, char **argv) {")
	g.line("    vx_argc = argc;")
	g.line("    vx_argv = argv;")
	g.line("    vx_init(__builtin_frame_address(0));")
	g.line("#if !defined(_WIN32) && !defined(VX_FREESTANDING)")
	g.line("    vx_catch_quit();")
	g.line("#endif")
	g.line("    vx_files = vx_srcs;")
	if vars {
		g.line("    vx_vars_parts = vx_v_parts;")
		g.line("    vx_vars_len = vx_v_len;")
	}
	if consts {
		g.line("    vx_consts_init();")
	}
	switch main := mainFunc(info); {
	case info.Testing:
		g.testMain()
	case main != nil && main.Async:
		g.line("    vx_future *f = sp_fn_main();")
		if main.Throws != nil {
			g.line("    vx_loop_main(f);")
		} else {
			g.line("    vx_loop();")
		}
		line := info.FileOf[main.Decl]<<lineBits | main.Decl.Pos().Line
		g.line("    if (f->state == 0) vx_fail(%d, \"main waits for a future that can never complete, since nothing is left to run\");", line)
		if main.Throws != nil {
			g.line("    if (f->state == 2) vx_uncaught(%s, f->err);", errorMessage(info, main.Throws, "f->err"))
		} else {
			g.line("    (void)f;")
		}
	case main != nil && main.Throws != nil:
		g.line("    void *err = NULL;")
		g.line("    fn_main(&err);")
		g.line("    if (err) vx_uncaught(%s, err);", errorMessage(info, main.Throws, "err"))
		g.line("    vx_loop();")
	default:
		g.line("    fn_main();")
		g.line("    vx_loop();")
	}
	g.line("    return 0;")
	g.line("}")
}

// Returns the C source [src] with a `#line` directive pointing back at
// [cfile] before each run of lines that follows lines from Vex source. A
// directive naming the file the one before it named leaves the name out.
func PointBack(src, cfile string) string {
	var b strings.Builder
	b.Grow(len(src))
	n, mapped, after, file := 0, false, false, ""
	for _, l := range strings.SplitAfter(src, "\n") {
		if num, name, ok := strings.Cut(strings.TrimPrefix(l, "#line "), " "); ok && strings.HasPrefix(l, "#line ") {
			if strings.TrimSuffix(name, "\n") == file {
				l = "#line " + num + "\n"
			}
			file = strings.TrimSuffix(name, "\n")
			mapped, after = true, true
			b.WriteString(l)
			n++
			continue
		}
		if !after && mapped && strings.TrimSpace(l) != "" {
			file = cQuote(cfile)
			fmt.Fprintf(&b, "#line %d %s\n", n+2, file)
			n++
			mapped = false
		}
		after = false
		b.WriteString(l)
		n++
	}
	return b.String()
}

// Returns the `#line` directive for the source line of [n], or "" when
// line information is off.
func (g *gen) directive(n ast.Node) string {
	if g.lines == nil || g.file >= len(g.lines.Paths) {
		return ""
	}
	return fmt.Sprintf("#line %d %s", n.Pos().Line, cQuote(g.lines.Paths[g.file]))
}

// Writes one line at the current indentation.
// Returns the line of [n] as passed to the runtime: the line number, with
// the index of its file in the bits above [lineBits].
func (g *gen) lineOf(n ast.Node) int { return g.file<<lineBits | n.Pos().Line }

const lineBits = 20

func (g *gen) line(format string, args ...any) {
	if g.srcLine != "" && g.b == g.root {
		// Every line of the statement, including those of statements
		// nested in its expressions, points at the statement.
		text := strings.Repeat("    ", g.ind) + fmt.Sprintf(format, args...)
		fmt.Fprintf(g.b, "%s\n%s\n", g.srcLine, strings.ReplaceAll(text, "\n", "\n"+g.srcLine+"\n"))
		return
	}
	if format != "" {
		g.b.WriteString(strings.Repeat("    ", g.ind))
		fmt.Fprintf(g.b, format, args...)
	}
	g.b.WriteByte('\n')
}

// --- Names and types ---

func structName(s *types.Struct) string { return "S_" + structIdent(s) }

// Returns C code reading the field [name] of [x], a value of the struct
// [s]: through the pointer, or from the value of a by-value struct.
func fieldRef(s *types.Struct, x, name string) string {
	if s.ByValue() {
		return "(" + x + ").f_" + name
	}
	return x + "->f_" + name
}

// Returns the type the extension type [t] compiles to, or nil when [t]
// isn't an extension type.
func wrapped(t types.Type) types.Type {
	if s, ok := t.(*types.Struct); ok {
		return s.Underlying()
	}
	return nil
}

// Returns the structs that are created as C structs: all but the
// extension types.
func heapStructs(info *types.Info) []*types.Struct {
	var out []*types.Struct
	for _, s := range info.Structs {
		if s.Underlying() == nil {
			out = append(out, s)
		}
	}
	return out
}

// Returns a C-safe name for [s]: its name, with the type arguments of a
// generic instance spelled out, as in `Box__int`.
func structIdent(s *types.Struct) string {
	if s.Args == nil {
		return modTag(s.Module) + cid(s.Name)
	}
	return modTag(s.Module) + cid(s.Base) + "__" + mangleList(s.Args)
}

// Returns the prefix that keeps the C names of module [m] apart from those
// of other modules. It starts with a digit, which no Vex name can, so it
// can't collide with names of the root module.
func modTag(m *types.Module) string {
	if m == nil || m.Index == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d", m.Index)
	for _, r := range m.Name {
		if r < 128 && (r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	b.WriteByte('_')
	return b.String()
}

// Returns the suffix that tells apart the instances of a generic method.
func typeArgsTag(f *types.Func) string {
	if f.TypeArgs == nil {
		return ""
	}
	return "__" + mangleList(f.TypeArgs)
}

func mangleList(ts []types.Type) string {
	parts := make([]string, len(ts))
	for i, t := range ts {
		parts[i] = mangle(t)
	}
	return strings.Join(parts, "_")
}

// Returns the C name of a function or method. Methods include the length of
// the struct name so `A_b.c` and `A.b_c` can't collide.
func funcName(f *types.Func) string {
	if f.Owner != nil {
		owner := structIdent(f.Owner)
		// Accessors share their property's name, so each kind has its own
		// prefix.
		prefix := map[ast.Accessor]string{ast.Method: "m", ast.Getter: "g", ast.Setter: "s", ast.Observer: "o", ast.Operator: "p"}[f.Decl.Accessor]
		name := cid(f.Name)
		if f.Decl.Accessor == ast.Operator {
			name = operatorNames[f.Name]
		}
		return fmt.Sprintf("%s%d%s_%s", prefix, len(owner), owner, name) + typeArgsTag(f)
	}
	if f.Enum != nil {
		id := enumIdent(f.Enum)
		if f.Decl.Accessor == ast.Operator {
			return fmt.Sprintf("p%d%s_%s", len(id), id, operatorNames[f.Name])
		}
		return fmt.Sprintf("m%d%s_%s", len(id), id, cid(f.Name)) + typeArgsTag(f)
	}
	if f.Recv != nil {
		// Extensions of built-in types: the receiver's type tells apart
		// members of the same name, and the accessor kind a getter.
		recv := mangle(f.Recv)
		prefix := map[ast.Accessor]string{ast.Method: "x", ast.Getter: "xg"}[f.Decl.Accessor]
		return fmt.Sprintf("%s%s%d%s_%s", prefix, modTag(f.Module), len(recv), recv, cid(f.Name)) + typeArgsTag(f)
	}
	if f.Iface != nil {
		id := strings.TrimPrefix(ifaceName(f.Iface), "I")
		prefix := map[ast.Accessor]string{ast.Method: "i", ast.Getter: "ig", ast.Setter: "is"}[f.Decl.Accessor]
		return prefix + id + "_" + cid(f.Name) + typeArgsTag(f)
	}
	if f.TypeArgs != nil {
		return "fn_" + modTag(f.Module) + cid(f.Name) + "__" + mangleList(f.TypeArgs)
	}
	return "fn_" + modTag(f.Module) + cid(f.Name)
}

// The C names of the operators a struct can define.
var operatorNames = map[string]string{
	"+": "plus", "-": "minus", "*": "times", "/": "div", "%": "rem", "unary -": "neg",
	"==": "eq", "<": "lt", "[]": "get", "[]=": "set",
}

// Returns [name], a name from the program, for use inside a C name. Each
// `_` becomes `_u`, so the result never holds `__`, which separates the
// type arguments of generic instances: `id__int` stays apart from `id<int>`.
// Returns [name] as part of a C identifier. The `#` of the functions of
// test blocks, such as `test#1`, becomes `_h`.
func cid(name string) string {
	return strings.ReplaceAll(strings.ReplaceAll(name, "_", "_u"), "#", "_h")
}

func ctype(t types.Type) string {
	switch t := t.(type) {
	case *types.List:
		return "vx_list *"
	case *types.Map, *types.Set:
		return "vx_map *"
	case *types.Interface, *types.Handle:
		return "void *"
	case *types.Pointer:
		return t.CElem() + " *"
	case *types.Future:
		return "vx_future *"
	case *types.Channel:
		return "vx_chan *"
	case *types.Weak:
		return "vx_weak *"
	case *types.Stream:
		return "vx_stream *"
	case *types.Record:
		return "rec_" + mangle(t)
	case *types.Struct:
		if u := t.Underlying(); u != nil {
			return ctype(u)
		}
		if t.ByValue() {
			return structName(t)
		}
		return structName(t) + " *"
	case *types.FuncType:
		return "vx_fn"
	case *types.Enum:
		return enumName(t) + " *"
	case *types.Optional:
		if nullable(t) {
			return ctype(t.Elem)
		}
		return "opt_" + mangle(t.Elem)
	}
	switch t {
	case types.Int:
		return "int64_t"
	case types.Float:
		return "double"
	case types.Bool:
		return "bool"
	case types.String:
		return "vx_str"
	case types.Range:
		return "vx_range"
	case types.Bytes:
		return "vx_list *"
	case types.TypeType:
		return "const vx_tyinfo *"
	case types.AnyHashable:
		return "void *"
	}
	return "void"
}

// Returns a C declaration of [name] with type [t].
func decl(t types.Type, name string) string {
	c := ctype(t)
	if strings.HasSuffix(c, "*") {
		return c + name
	}
	return c + " " + name
}

// Returns a C declaration of [name] as a pointer to a value of type [t].
func declPtr(t types.Type, name string) string {
	c := ctype(t)
	if strings.HasSuffix(c, "*") {
		return c + "*" + name
	}
	return c + " *" + name
}

// Returns the C type of a pointer to a closure function of type [ft].
func fnPtrType(ft *types.FuncType) string {
	params := []string{"void *"}
	for _, p := range ft.Params {
		params = append(params, ctype(p))
	}
	if ft.Throws != nil {
		params = append(params, "void **")
	}
	return ctype(ft.Result) + " (*)(" + strings.Join(params, ", ") + ")"
}

// Returns a name for [t] usable inside C identifiers, such as `L_int`.
// Struct names and parameter lists carry their length, so different types
// never share a name.
func mangle(t types.Type) string {
	switch t := t.(type) {
	case *types.List:
		return "L_" + mangle(t.Elem)
	case *types.Map:
		return "M_" + mangle(t.Key) + "_" + mangle(t.Value)
	case *types.Set:
		return "Q_" + mangle(t.Elem)
	case *types.Interface:
		return ifaceName(t)
	case *types.Struct:
		id := structIdent(t)
		return fmt.Sprintf("S%d%s", len(id), id)
	case *types.Enum:
		id := enumIdent(t)
		return fmt.Sprintf("E%d%s", len(id), id)
	case *types.Optional:
		return "O_" + mangle(t.Elem)
	case *types.Handle:
		id := modTag(t.Module) + t.Name
		return fmt.Sprintf("H%d%s", len(id), id)
	case *types.Pointer:
		if t.Handle != nil {
			return "P_" + mangle(t.Handle)
		}
		if t.Inner != nil {
			return "PP_" + mangle(t.Inner)
		}
		return "P_" + t.Name
	case *types.Channel:
		return "K_" + mangle(t.Elem)
	case *types.Weak:
		return "W_" + mangle(t.Elem)
	case *types.Stream:
		if t.Controller {
			return "SC_" + mangle(t.Elem)
		}
		return "S_" + mangle(t.Elem)
	case *types.Record:
		var b strings.Builder
		fmt.Fprintf(&b, "R%d_%d", len(t.Positional), len(t.Named))
		for _, p := range t.Positional {
			b.WriteString("_" + mangle(p))
		}
		for _, f := range t.Named {
			fmt.Fprintf(&b, "_%d%s_%s", len(f.Name), f.Name, mangle(f.Type))
		}
		return b.String() + "_E"
	case *types.Future:
		if t.Throws != nil {
			return "U2_" + mangle(t.Elem) + "_" + mangle(t.Throws)
		}
		return "U1_" + mangle(t.Elem)
	case *types.FuncType:
		parts := []string{fmt.Sprintf("F%d", len(t.Params))}
		if t.Throws != nil {
			parts[0] = fmt.Sprintf("T%d", len(t.Params))
		}
		for _, p := range t.Params {
			parts = append(parts, mangle(p))
		}
		parts = append(parts, mangle(t.Result))
		if t.Throws != nil {
			parts = append(parts, mangle(t.Throws))
		}
		return strings.Join(parts, "_")
	}
	if t == types.String {
		return "str"
	}
	return t.String()
}

// Gives a C name to a new variable, unique within the current function.
func (g *gen) declare(v *types.Var) string {
	base := "v_" + v.Name
	name := base
	for n := 2; g.used[name]; n++ {
		name = fmt.Sprintf("%s_%d", base, n)
	}
	g.used[name] = true
	g.vals[v] = name
	return name
}

// Returns C code reading (or assigning) the variable [v].
func (g *gen) varName(v *types.Var) string {
	if c, ok := g.vals[v]; ok {
		return c
	}
	return "self"
}

// Returns C code for the current method's `self`.
// Returns the type of `self`, or nil when it isn't known here.
func (g *gen) selfType() types.Type {
	if g.self != nil {
		return g.self.Type
	}
	return nil
}

func (g *gen) selfRef() string {
	if g.self != nil {
		return g.varName(g.self)
	}
	return "self"
}

// Starts generating a new function or closure body into [b].
func (g *gen) enter(b *strings.Builder) {
	g.b, g.ind, g.root, g.srcLine = b, 0, b, ""
	g.vals, g.boxes, g.used, g.tmp, g.self = map[*types.Var]string{}, map[*types.Var]string{}, map[string]bool{}, 0, nil
	g.frameName = ""
}

// Starts the frame of the function being generated, which stack traces
// show as [name].
func (g *gen) enterFrame(name string) {
	if !g.traces {
		return
	}
	g.frameName = name
	g.line("VX_ENTER(%s);", cQuote(name))
}

// Returns [code], a call at [line], recording the line in the frame of the
// function being generated first.
func (g *gen) atLine(line int, code string) string {
	if g.frameName == "" {
		return code
	}
	return fmt.Sprintf("(vx_fr.line = %d, %s)", line, code)
}

// Returns the name of [f] in stack traces, such as `Point.distance`.
func traceName(f *types.Func) string {
	switch {
	case f.Decl.Test != "":
		return "test " + strconv.Quote(f.Decl.Test)
	case f.Owner != nil:
		return f.Owner.Name + "." + f.Name
	case f.Enum != nil:
		return f.Enum.Name + "." + f.Name
	case f.Iface != nil:
		return f.Iface.Name + "." + f.Name
	case f.Recv != nil:
		return f.Recv.String() + "." + f.Name
	}
	return f.Name
}

// Returns a fresh name for a temporary value.
func (g *gen) temp() string {
	g.tmp++
	return fmt.Sprintf("_t%d", g.tmp)
}

// --- Declarations ---

// Returns the stored fields of [s]: its fields, then in debug builds its
// debug-only fields.
func (g *gen) storedFields(s *types.Struct) []*types.Field {
	if !g.info.Debug || len(s.DebugFields) == 0 {
		return s.Fields
	}
	return append(s.Fields[:len(s.Fields):len(s.Fields)], s.DebugFields...)
}

// Returns the C signature of the constructor of [s]. In debug builds the
// values of the debug-only fields follow the fields.
func (g *gen) constructorSig(s *types.Struct) string {
	var params []string
	for _, f := range g.storedFields(s) {
		if !f.ByInit {
			params = append(params, decl(f.Type, "f_"+f.Name))
		}
	}
	if len(params) == 0 {
		params = []string{"void"}
	}
	return fmt.Sprintf("%s new_%s(%s)", ctype(s), structName(s), strings.Join(params, ", "))
}

func (g *gen) constructor(s *types.Struct) {
	g.line("")
	g.line("VX_PFN %s {", g.constructorSig(s))
	if s.ByValue() {
		g.line("    %s o;", structName(s))
		for _, f := range g.storedFields(s) {
			g.line("    o.f_%s = f_%s;", f.Name, f.Name)
		}
		g.line("    return o;")
		g.line("}")
		return
	}
	g.line("    %s *o = vx_alloc_obj(sizeof(%s), VXPM_%s);", structName(s), structName(s), structName(s))
	if len(s.Interfaces) > 0 {
		g.line("    o->vx_t = &desc_%s;", structIdent(s))
	}
	for _, f := range g.storedFields(s) {
		if !f.ByInit {
			g.line("    o->f_%s = f_%s;", f.Name, f.Name)
		}
	}
	if s.Init != nil {
		g.line("    %s(o);", funcName(s.Init))
	}
	g.line("    return o;")
	g.line("}")
}

// Returns a pointer to a `SourceLocation` made once for the call [call]
// that creates it from literals: a read-only static object, outside the
// heap, so the collector never scans or frees it and each evaluation
// allocates nothing. A struct passed by value needs no object.
func (g *gen) staticLocation(call *ast.CallExpr) string {
	c := g.info.Calls[call]
	s := c.Struct
	if s.ByValue() {
		return g.expr(call)
	}
	var fields []string
	if len(s.Interfaces) > 0 {
		fields = append(fields, ".vx_t = &desc_"+structIdent(s))
	}
	for i, f := range s.Fields {
		var v string
		switch a := c.Args[i].(type) {
		case *ast.StringLit:
			v = fmt.Sprintf("{%s, %d}", cQuote(a.Value), len(a.Value))
		default:
			v = g.expr(a)
		}
		fields = append(fields, ".f_"+f.Name+" = "+v)
	}
	name := structName(s)
	return fmt.Sprintf("({ static const %s vx_loc = {%s}; (%s *)&vx_loc; })", name, strings.Join(fields, ", "), name)
}

// Returns the C signature of [f], declaring its parameters when [define] is set.
func (g *gen) signature(f *types.Func, define bool) string {
	params := g.params(f, define)
	if len(params) == 0 {
		params = []string{"void"}
	}
	return decl(f.Result, funcName(f)+"("+strings.Join(params, ", ")+")")
}

// Returns the C parameters of [f], named as in its body when [define] is
// set.
func (g *gen) params(f *types.Func, define bool) []string {
	var params []string
	if f.Owner != nil && !f.Static {
		params = append(params, decl(f.Owner, "self"))
	}
	if f.Enum != nil && !f.Static {
		params = append(params, enumName(f.Enum)+" *self")
	}
	if f.Iface != nil {
		params = append(params, "void *self")
	}
	if f.Recv != nil {
		params = append(params, decl(f.Recv, "self"))
	}
	for i, p := range f.Params {
		name := "v_" + p.Name
		if define {
			name = g.declare(g.info.Defs[f.Decl.Params[i].Name])
		}
		params = append(params, decl(p.Type, name))
	}
	if f.Throws != nil {
		params = append(params, "void **vx_err")
	}
	return params
}

func (g *gen) function(f *types.Func) {
	if f.Member != nil {
		g.enter(g.b)
		g.unionAccessor(f)
		return
	}
	if f.Decl.Variadic {
		return
	}
	if f.PerType {
		g.enter(g.b)
		g.perTypeDispatch(f)
		return
	}
	if f.Decl.Extern {
		outer := g.b
		g.enter(&g.externDefs)
		g.externFunction(f)
		g.b = outer
		return
	}
	if f.Decl.Export {
		defer g.exportFunction(f)
	}
	g.findStackClosures(f)
	g.file = g.info.FileOf[f.Decl]
	g.enter(g.b)
	defer func() { g.srcLine = "" }()
	g.result, g.throws, g.tries, g.frames = f.Result, f.Throws, nil, nil
	if f.Streams() {
		g.streamFunction(f)
		return
	}
	if f.Generates() {
		g.generatorFunction(f)
		return
	}
	if f.Decl.ExprBody != nil {
		g.rng = newRanges(g.info, f.Decl.ExprBody)
	} else {
		g.rng = newRanges(g.info, f.Decl.Body)
	}
	if self := g.info.Selves[f.Decl]; self != nil {
		g.self = self
		g.vals[self] = "self"
	}
	g.line("")
	g.srcLine = g.directive(f.Decl)
	g.line("VX_PFN %s {", g.signature(f, true))
	defer g.recordDebug(funcName(f), traceName(f))
	g.ind++
	if f.Decl.Lazy {
		g.lazyBody(f)
		g.ind--
		g.line("}")
		return
	}
	if f.Decl.DebugOnly && !g.info.Debug {
		// A release build skips the test, so its body, which may use
		// debug-only fields, is left out.
		g.ind--
		g.line("}")
		return
	}
	g.enterFrame(traceName(f))
	if e := f.Decl.ExprBody; e != nil {
		if f.Result == types.Void || types.IsPanic(e) {
			g.line("%s;", g.expr(e))
		} else {
			g.line("return %s;", g.expr(e))
		}
	} else {
		g.stmtsIn(f.Decl.Body.Stmts, nil)
		if f.Result != types.Void {
			g.line("__builtin_unreachable();")
		}
	}
	g.ind--
	g.line("}")
}

// Returns the C statement that stores [value] into [lvalue], a word of the
// heap object [holder] that may be old, between the write barriers; with
// [VX_STORE_ELEM] when [elem], for an element of a list. Every such store
// the generator emits goes through here, which barrier_test.go checks.
func heapStore(holder, lvalue, value string, elem bool) string {
	macro := "VX_STORE"
	if elem {
		macro = "VX_STORE_ELEM"
	}
	return fmt.Sprintf("%s(%s, %s, %s);", macro, holder, lvalue, value)
}

// Writes the body of the getter of the lazy field [f]: the value kept by
// an earlier read, or the value worked out now and kept. Reading the
// field while working it out stops the program rather than recursing.
func (g *gen) lazyBody(f *types.Func) {
	state, value := "self->lz_"+f.Name, "self->lzv_"+f.Name
	g.line("if (__builtin_expect(%s == 2, 1)) return %s;", state, value)
	g.line("if (%s == 1) vx_fail(%d, \"lazy field '%s' was read while it was being computed\");", state, g.lineOf(f.Decl), f.Name)
	g.enterFrame(traceName(f))
	g.line("%s = 1;", state)
	g.line("%s = %s;", decl(f.Result, "vx_lz"), g.expr(f.Decl.ExprBody))
	g.line("%s", heapStore("self", value, "vx_lz", false))
	g.line("%s = 2;", state)
	g.line("return vx_lz;")
}

// --- Showing values ---

// Records that values of [t] may be shown, along with the types inside it.
func (g *gen) needRepr(t types.Type) {
	switch t := t.(type) {
	case *types.List:
		if _, ok := g.reprs[mangle(t)]; !ok {
			g.reprs[mangle(t)] = t
			g.needRepr(t.Elem)
		}
	case *types.Map:
		if _, ok := g.reprs[mangle(t)]; !ok {
			g.reprs[mangle(t)] = t
			g.needRepr(t.Key)
			g.needRepr(t.Value)
		}
	case *types.Set:
		if _, ok := g.reprs[mangle(t)]; !ok {
			g.reprs[mangle(t)] = t
			g.needRepr(t.Elem)
		}
	case *types.Interface:
		g.reprs[mangle(t)] = t
	case *types.Struct:
		if _, ok := g.reprs[mangle(t)]; !ok {
			g.reprs[mangle(t)] = t
			for _, f := range t.Fields {
				g.needRepr(f.Type)
			}
		}
	case *types.Optional:
		if _, ok := g.reprs[mangle(t)]; !ok {
			g.reprs[mangle(t)] = t
			g.needRepr(t.Elem)
		}
	case *types.Record:
		if _, ok := g.reprs[mangle(t)]; !ok {
			g.reprs[mangle(t)] = t
			for _, f := range t.FieldTypes() {
				g.needRepr(f)
			}
		}
	case *types.Enum:
		if _, ok := g.reprs[mangle(t)]; !ok {
			g.reprs[mangle(t)] = t
			for _, cs := range t.Cases {
				for _, f := range cs.Fields {
					g.needRepr(f.Type)
				}
			}
		}
	}
}

func (g *gen) reprNames() []string {
	names := make([]string, 0, len(g.reprs))
	for n := range g.reprs {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// Returns C code giving [x] as it appears inside a list or struct, with
// strings quoted.
func repr(t types.Type, x string) string {
	switch t := t.(type) {
	case *types.List, *types.Map, *types.Set, *types.Struct, *types.Enum, *types.Optional, *types.Interface, *types.Record:
		return fmt.Sprintf("repr_%s(%s)", mangle(t), x)
	case *types.FuncType:
		return "VX_LIT(" + cQuote("<"+t.String()+">") + ")"
	case *types.Handle:
		if t.Release != "" {
			return "vx_res_str(" + cQuote(t.CName) + ", " + x + ")"
		}
		return "vx_handle_str(" + cQuote(t.CName) + ", " + x + ")"
	case *types.Pointer:
		return "vx_handle_str(" + cQuote(t.String()) + ", (void *)" + x + ")"
	case *types.Future, *types.Channel, *types.Weak, *types.Stream:
		return "VX_LIT(" + cQuote("<"+t.String()+">") + ")"
	}
	switch t {
	case types.Int:
		return "vx_int_str(" + x + ")"
	case types.Float:
		return "vx_float_str(" + x + ")"
	case types.Bool:
		return "vx_bool_str(" + x + ")"
	case types.String:
		return "vx_str_quote(" + x + ")"
	case types.Range:
		return "vx_range_str(" + x + ")"
	case types.Bytes:
		return "vx_bytes_str(" + x + ")"
	case types.TypeType:
		return "((" + x + ")->name)"
	case types.AnyHashable:
		return "vx_ah_repr(" + x + ")"
	}
	return "VX_LIT(\"\")"
}

// Returns a C statement that writes [x] as in [repr] to the buffer [b].
func write(t types.Type, b, x string) string {
	switch t.(type) {
	case *types.List, *types.Map, *types.Set, *types.Struct, *types.Enum, *types.Optional, *types.Interface, *types.Record:
		return fmt.Sprintf("wr_%s(%s, %s);", mangle(t), b, x)
	}
	switch t {
	case types.Int:
		return fmt.Sprintf("vx_buf_int(%s, %s);", b, x)
	case types.Float:
		return fmt.Sprintf("vx_buf_float(%s, %s);", b, x)
	case types.String:
		return fmt.Sprintf("vx_buf_quote(%s, %s);", b, x)
	}
	return fmt.Sprintf("vx_buf_add(%s, %s);", b, repr(t, x))
}

// Returns a C statement that writes the text [s] to the buffer [b].
func writeLit(b, s string) string {
	return fmt.Sprintf("vx_buf_add(%s, VX_LIT(%s));", b, cQuote(s))
}

// Returns C code giving [x] as printed: strings as they are, everything
// else as in [repr].
func show(t types.Type, x string) string {
	if t == types.String {
		return x
	}
	if t == types.AnyHashable {
		return "vx_ah_show(" + x + ")"
	}
	if showsInline(t) {
		return fmt.Sprintf("show_%s(%s)", mangle(t), x)
	}
	return repr(t, x)
}

// Reports whether printing [t] on its own differs from showing it inside a
// list: a `string?` prints without quotes.
func showsInline(t types.Type) bool {
	o, ok := t.(*types.Optional)
	return ok && o.Elem == types.String
}

// Writes the functions that show [t]: wr_NAME writes it to a buffer, and
// repr_NAME returns it as a string.
func (g *gen) repr(name string, t types.Type) {
	g.line("")
	g.line("VX_PFN vx_str repr_%s(%s) {", name, decl(t, "v"))
	m := types.ToString(t)
	if m != nil {
		g.line("    return %s(v);", funcName(m))
	} else {
		g.line("    vx_buf b = {0};")
		g.line("    wr_%s(&b, v);", name)
		g.line("    return vx_buf_done(&b);")
	}
	g.line("}")
	if showsInline(t) {
		g.line("")
		g.line("VX_PFN vx_str show_%s(%s) {", name, decl(t, "v"))
		g.line("    return v.has ? v.v : VX_LIT(\"nil\");")
		g.line("}")
	}
	g.line("")
	g.line("VX_PFN void wr_%s(vx_buf *b, %s) {", name, decl(t, "v"))
	if m != nil {
		g.line("    vx_buf_add(b, %s(v));", funcName(m))
		g.line("}")
		return
	}
	switch t := t.(type) {
	case *types.List:
		g.line("    vx_buf_add(b, VX_LIT(\"[\"));")
		g.line("    for (int64_t i = 0; i < v->len; i++) {")
		g.line("        if (i > 0) vx_buf_add(b, VX_LIT(\", \"));")
		g.line("        %s", write(t.Elem, "b", fmt.Sprintf("((%s*)v->data)[i]", ctype(t.Elem))))
		g.line("    }")
		g.line("    vx_buf_add(b, VX_LIT(\"]\"));")
	case *types.Interface:
		g.line("    (*(const vx_desc **)v)->wr(b, v);")
	case *types.Record:
		g.recordRepr(t)
	case *types.Set:
		g.setRepr(t)
	case *types.Map:
		g.line("    if (v->len == 0) {")
		g.line("        vx_buf_add(b, VX_LIT(\"[:]\"));")
		g.line("        return;")
		g.line("    }")
		g.line("    vx_buf_add(b, VX_LIT(\"[\"));")
		g.line("    vx_map_iter it = vx_map_iter_new(v);")
		g.line("    bool first = true;")
		g.line("    for (char *e; (e = vx_map_next(v, &it)); first = false) {")
		g.line("        if (!first) vx_buf_add(b, VX_LIT(\", \"));")
		g.line("        %s", write(t.Key, "b", fmt.Sprintf("*(%s*)(e + VX_MAP_KEY)", ctype(t.Key))))
		g.line("        vx_buf_add(b, VX_LIT(\": \"));")
		g.line("        %s", write(t.Value, "b", fmt.Sprintf("*(%s*)(e + v->voff)", ctype(t.Value))))
		g.line("    }")
		g.line("    vx_buf_add(b, VX_LIT(\"]\"));")
	case *types.Struct:
		if u := t.Underlying(); u != nil {
			g.line("    %s", writeLit("b", t.Name+"("+t.Fields[0].Name+": "))
			g.line("    %s", write(u, "b", "v"))
			g.line("    vx_buf_add(b, VX_LIT(\")\"));")
			break
		}
		if !t.ByValue() {
			g.line("    if (vx_repr_enter(v)) {")
			g.line("        %s", writeLit("b", t.Name+"(...)"))
			g.line("        return;")
			g.line("    }")
		}
		for i, f := range t.Fields {
			label := f.Name + ": "
			if i == 0 {
				label = t.Name + "(" + label
			} else {
				label = ", " + label
			}
			g.line("    %s", writeLit("b", label))
			g.line("    %s", write(f.Type, "b", fieldRef(t, "v", f.Name)))
		}
		// A union shows each field read from its storage.
		for i, f := range t.Members {
			label := f.Name + ": "
			if i == 0 {
				label = t.Name + "(" + label
			} else {
				label = ", " + label
			}
			g.line("    %s", writeLit("b", label))
			g.line("    %s", write(f.Type, "b", funcName(t.Property(f.Name).Get)+"(v)"))
		}
		if len(t.Fields) == 0 && len(t.Members) == 0 {
			g.line("    %s", writeLit("b", t.Name+"("))
		}
		if !t.ByValue() {
			g.line("    vx_repr_leave(v);")
		}
		g.line("    vx_buf_add(b, VX_LIT(\")\"));")
	case *types.Optional:
		g.line("    if (%s) {", present(t, "v"))
		g.line("        %s", write(t.Elem, "b", unwrap(t, "v")))
		g.line("    } else {")
		g.line("        vx_buf_add(b, VX_LIT(\"nil\"));")
		g.line("    }")
	case *types.Enum:
		g.line("    switch (v->tag) {")
		for _, cs := range t.Cases {
			name := t.Name + "." + cs.Name
			if len(cs.Fields) == 0 {
				g.line("    case %d: %s return;", cs.Index, writeLit("b", name))
				continue
			}
			g.line("    case %d:", cs.Index)
			for i, f := range cs.Fields {
				label := f.Name + ": "
				if i == 0 {
					label = name + "(" + label
				} else {
					label = ", " + label
				}
				g.line("        %s", writeLit("b", label))
				g.line("        %s", write(f.Type, "b", fmt.Sprintf("v->u.c_%s.f_%s", cs.Name, f.Name)))
			}
			g.line("        vx_buf_add(b, VX_LIT(\")\"));")
			g.line("        return;")
		}
		g.line("    }")
		g.line("    __builtin_unreachable();")
	}
	g.line("}")
}

// --- Statements ---

// Writes [header] followed by the block [b] in braces.
func (g *gen) block(header string, b *ast.Block) {
	if header == "" {
		g.line("{")
	} else {
		g.line("%s {", header)
	}
	g.body(b)
	g.line("}")
}

// Returns a condition for `if (...)`, without a redundant outer pair of
// parentheses.
func cond(c string) string {
	// A statement expression `({ ... })` keeps its parentheses, and a
	// string literal may hold unbalanced ones, so neither is touched.
	if !strings.HasPrefix(c, "(") || !strings.HasSuffix(c, ")") || strings.HasPrefix(c, "({") || strings.Contains(c, `"`) {
		return c
	}
	depth := 0
	for i, r := range c {
		switch r {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 && i != len(c)-1 {
				return c
			}
		}
	}
	return c[1 : len(c)-1]
}

func (g *gen) stmt(s ast.Stmt) {
	if g.lines != nil {
		saved := g.srcLine
		g.srcLine = g.directive(s)
		defer func() { g.srcLine = saved }()
	}
	r := g.rng
	if r == nil || g.constMode {
		g.emitStmt(s)
		return
	}
	switch s := s.(type) {
	case *ast.LetStmt:
		r.forget(s)
		g.emitStmt(s)
		r.forget(s)
		if s.Pattern == nil {
			r.declare(g.info.Defs[s.Name], s.Value)
		}
	case *ast.AssignStmt:
		// The new value's range is worked out before the assignment drops
		// what was known about the target.
		v := r.local(s.Target)
		next, known := anyInt, false
		nested := len(r.assigned(s.Value)) > 0
		if nested {
			r.forget(s)
		}
		if v != nil && !nested && g.info.Types[s.Target] == types.Int && g.info.Operators[s] == nil {
			if s.Op == lexer.Assign {
				next, known = r.of(s.Value), true
			} else if k, ok := compoundOps[s.Op]; ok {
				next, known = combine(k, r.of(s.Target), r.of(s.Value))
			}
		}
		g.emitStmt(s)
		r.forget(s)
		if known {
			r.vals[v] = next
		}
	case *ast.WhileStmt:
		if s.Bind != nil || s.Case != nil || len(s.More) > 0 {
			r.forget(s)
			g.emitStmt(s)
			r.forget(s)
			break
		}
		saved := r.save()
		r.enterLoop(s)
		g.loopOf(s.Body)
		head := "while (" + cond(g.expr(s.Cond)) + ")"
		r.assume(s.Cond)
		g.block(head, s.Body)
		r.vals = saved
		r.forget(s)
	case *ast.ForStmt:
		saved := r.save()
		if _, ok := s.Iter.(*ast.RangeExpr); !ok {
			// A range loop does this itself once its ends are read.
			r.enterLoop(s)
		}
		g.forStmt(s)
		r.vals = saved
		r.forget(s)
	default:
		r.forget(s)
		g.emitStmt(s)
		r.forget(s)
	}
}

// Generates the statement [s].
func (g *gen) emitStmt(s ast.Stmt) {
	switch s := s.(type) {
	case *ast.Block:
		g.block("", s)
	case *ast.LetStmt:
		if s.Pattern != nil {
			g.letPattern(s)
			break
		}
		g.letStmt(s)
	case *ast.AssignStmt:
		g.assign(s)
	case *ast.GuardStmt:
		g.guardStmt(s)
	case *ast.ExprStmt:
		if lit, ok := g.info.Elements[s]; ok {
			g.element(s.X, lit)
			break
		}
		if e := g.info.IfValues[s]; e != nil {
			if r := g.ifResults[e]; r != "" {
				g.line("%s = %s;", r, g.expr(s.X))
			} else {
				g.line("%s;", g.expr(s.X))
			}
			break
		}
		if m, ok := s.X.(*ast.MatchExpr); ok && g.info.Matches[m].Stmt {
			g.matchStmt(m)
			break
		}
		g.line("%s;", g.expr(s.X))
	case *ast.IfStmt:
		g.ifStmt(s)
	case *ast.WhileStmt:
		g.loopOf(s.Body)
		switch {
		case len(s.More) > 0 || s.Case != nil:
			g.whileConds(s)
		case s.Bind != nil:
			g.whileLet(s)
		default:
			g.block("while ("+cond(g.expr(s.Cond))+")", s.Body)
		}
	case *ast.ForStmt:
		g.forStmt(s)
	case *ast.ReturnStmt:
		switch {
		case s.Value == nil:
			g.line("%sreturn;", g.leaving())
		case g.hasCleanup():
			r := g.temp()
			g.line("%s = %s;", decl(g.result, r), g.expr(s.Value))
			g.line("%sreturn %s;", g.leaving(), r)
		default:
			g.line("return %s;", g.expr(s.Value))
		}
	case *ast.YieldStmt:
		g.yieldStmt(s)
	case *ast.LocalFuncStmt:
		g.localFunc(s)
	case *ast.ThrowStmt:
		if g.traces {
			g.line("*vx_err = vx_throw(%s, %d);", g.expr(s.Value), g.lineOf(s))
		} else {
			g.line("*vx_err = %s;", g.expr(s.Value))
		}
		g.line("%s%s", g.leaving(), zeroReturn(g.result))
	case *ast.BreakStmt:
		g.jump(s.Label, false)
	case *ast.ContinueStmt:
		g.jump(s.Label, true)
	case *ast.DeferStmt:
		f := g.frames[len(g.frames)-1]
		f.defers = append(f.defers, s)
	case *ast.LabeledStmt:
		info := g.loopOf(loopBody(s.Loop))
		info.label = s.Label.Name
		g.stmt(s.Loop)
		if info.breaks {
			g.line("brk_%d: ;", info.id)
		}
	case *ast.RepeatStmt:
		g.loopOf(s.Body)
		g.line("do {")
		g.body(s.Body)
		g.line("} while (%s);", cond(g.expr(s.Cond)))
	}
}

// Writes the statements of [b] one level deeper, without braces. The body
// of a loop also marks where its jumps go.
func (g *gen) body(b *ast.Block) {
	g.ind++
	info := g.loopBodies[b]
	if info != nil {
		g.frames = append(g.frames, &frame{loop: info})
	}
	g.stmtsIn(b.Stmts, nil)
	if info != nil {
		if info.conts {
			g.line("cont_%d: ;", info.id)
		}
		g.frames = g.frames[:len(g.frames)-1]
	}
	g.ind--
}

// Writes an if statement, with `else if` chains on the closing brace line.
func (g *gen) ifStmt(s *ast.IfStmt) {
	if len(s.More) > 0 {
		g.ifConds(s)
		return
	}
	if s.Bind != nil {
		g.ifLet(s)
		return
	}
	if s.Case != nil {
		g.ifCase(s)
		return
	}
	if v, ok := g.info.Known[s.Cond]; ok {
		// Only the branch taken is generated.
		if v {
			g.block("", s.Then)
			return
		}
		switch e := s.Else.(type) {
		case *ast.IfStmt:
			g.ifStmt(e)
		case *ast.Block:
			g.block("", e)
		}
		return
	}
	g.line("if (%s) {", cond(g.expr(s.Cond)))
	for {
		g.body(s.Then)
		switch e := s.Else.(type) {
		case *ast.IfStmt:
			_, known := g.info.Known[e.Cond]
			if e.Bind != nil || e.Case != nil || known || len(e.More) > 0 {
				g.line("} else {")
				g.ind++
				g.ifStmt(e)
				g.ind--
				g.line("}")
				return
			}
			g.line("} else if (%s) {", cond(g.expr(e.Cond)))
			s = e
			continue
		case *ast.Block:
			g.line("} else {")
			g.body(e)
		}
		g.line("}")
		return
	}
}

// Records, before the body of the loop [s] over the range [r], what is known
// about the loop variable. The range's ends were read before the loop.
func (g *gen) loopRange(s *ast.ForStmt, r *ast.RangeExpr) {
	if g.rng == nil {
		return
	}
	lo, hi := g.rng.of(r.Lo), g.rng.of(r.Hi)
	g.rng.enterLoop(s)
	if !r.Inclusive {
		if hi.hi == math.MinInt64 {
			return
		}
		hi.hi--
	}
	if lo.lo <= hi.hi {
		g.rng.vals[g.info.Defs[s.Elem]] = interval{lo.lo, hi.hi}
	}
}

func (g *gen) forStmt(s *ast.ForStmt) {
	g.loopOf(s.Body)
	if s.Await {
		g.forAwait(s)
		return
	}
	if r, ok := s.Iter.(*ast.RangeExpr); ok {
		v := g.declare(g.info.Defs[s.Elem])
		hi := g.temp()
		cmp := "<"
		if r.Inclusive {
			cmp = "<="
		}
		if r.Inclusive {
			// Testing for the end after each pass, not with <=, lets a range
			// end at the largest int.
			done := g.temp()
			head := fmt.Sprintf("for (int64_t %s = %s, %s = %s, %s = %s > %s; !%s; %s = %s == %s, %s++)", v, g.expr(r.Lo), hi, g.expr(r.Hi), done, v, hi, done, done, v, hi, v)
			g.loopRange(s, r)
			g.block(head, s.Body)
			return
		}
		head := fmt.Sprintf("for (int64_t %s = %s, %s = %s; %s %s %s; %s++)", v, g.expr(r.Lo), hi, g.expr(r.Hi), v, cmp, hi, v)
		g.loopRange(s, r)
		g.block(head, s.Body)
		return
	}
	if g.info.Types[s.Iter] == types.Range {
		r, k := g.temp(), g.temp()
		g.line("{")
		g.ind++
		g.line("vx_range %s = %s;", r, g.expr(s.Iter))
		g.line("for (uint64_t %s = 0; %s < %s.n; %s++) {", k, k, r, k)
		g.ind++
		g.line("int64_t %s = vx_range_at(%s, %s);", g.declare(g.info.Defs[s.Elem]), r, k)
		g.ind--
		g.body(s.Body)
		g.line("}")
		g.ind--
		g.line("}")
		return
	}
	if g.info.Types[s.Iter] == types.Bytes {
		g.bytesLoop(s)
		return
	}
	if g.pairLoop(s) || g.charsLoop(s) {
		return
	}
	if it := g.info.Iterables[s]; it != nil {
		g.iterableLoop(s, it)
		return
	}
	// Items added during the loop aren't visited, so pushing inside the
	// loop can't make it endless; removed items end it early.
	if m, ok := g.info.Types[s.Iter].(*types.Map); ok {
		g.mapLoop(s, m)
		return
	}
	if set, ok := g.info.Types[s.Iter].(*types.Set); ok {
		g.setLoop(s, set)
		return
	}
	elem := g.info.Defs[s.Elem]
	list, n, i, data, capacity := g.temp(), g.temp(), g.temp(), g.temp(), g.temp()
	g.line("{")
	g.ind++
	g.line("vx_list *%s = %s;", list, g.expr(s.Iter))
	g.line("%s", shareList(list, ctype(elem.Type), n, data, capacity))
	g.line("for (int64_t %s = 0; %s < %s; %s++) {", i, i, n, i)
	g.ind++
	if s.Index != nil {
		g.line("int64_t %s = %s;", g.declare(g.info.Defs[s.Index]), i)
	}
	g.line("%s = %s[%s];", decl(elem.Type, g.declare(elem)), data, i)
	if s.Pattern != nil {
		g.letBind(s.Pattern, g.varName(elem))
	}
	g.ind--
	leave := doneList(list, data, capacity)
	g.loopOf(s.Body).leave = leave
	g.body(s.Body)
	g.line("}")
	g.line("%s", leave)
	g.ind--
	g.line("}")
}

// Returns C code that starts reading the list [list] of [elem] elements:
// it sets [n] to the length and [data] to the elements, and marks the
// list so that a change gives it new storage, keeping what [data] points
// to as it is. [capacity] keeps what [doneList] needs.
func shareList(list, elem, n, data, capacity string) string {
	return fmt.Sprintf("int64_t %s = %s->len; %s *%s = (%s *)%s->data; int64_t %s = vx_list_share(%s);",
		n, list, elem, data, elem, list, capacity, list)
}

// Returns C code that ends the read [shareList] started.
func doneList(list, data, capacity string) string {
	return fmt.Sprintf("vx_list_done(%s, %s, %s);", list, data, capacity)
}

// The binary operator applied by each compound assignment.
var compoundOps = map[lexer.Kind]lexer.Kind{
	lexer.PlusAssign:    lexer.Plus,
	lexer.MinusAssign:   lexer.Minus,
	lexer.StarAssign:    lexer.Star,
	lexer.SlashAssign:   lexer.Slash,
	lexer.PercentAssign: lexer.Percent,

	lexer.AmpPlusAssign:  lexer.AmpPlus,
	lexer.AmpMinusAssign: lexer.AmpMinus,
	lexer.AmpStarAssign:  lexer.AmpStar,

	lexer.AmpAssign:   lexer.Amp,
	lexer.PipeAssign:  lexer.Pipe,
	lexer.CaretAssign: lexer.Caret,
	lexer.ShlAssign:   lexer.Shl,
	lexer.ShrAssign:   lexer.Shr,
}

// Generates an assignment. The target's list and index (or object) are
// evaluated first, then the value, and only then is the element located, so
// a value that grows the list can't leave a stale pointer.
func (g *gen) assign(s *ast.AssignStmt) {
	if ifs := g.info.OptAssigns[s]; ifs != nil {
		g.ifStmt(ifs)
		return
	}
	t := g.info.Types[s.Target]
	var setup []string
	var target, recv string
	// Whether the target is in an object, which the write barrier records,
	// and what it records: the object, the list's elements, or the target
	// itself.
	inHeap, barrier, elem := true, "", false
	// For a byte of Bytes, the line that checks the value is a byte.
	byteLine := 0
	// For an element of a pointer to an extern type, the Vex type of the
	// value stored there as C wants it.
	var cvalue types.Type
	switch x := s.Target.(type) {
	case *ast.IndexExpr:
		if set := g.info.IndexSets[x]; set != nil {
			g.indexSet(s, x, set)
			return
		}
		if mt, ok := g.info.Types[x.X].(*types.Map); ok {
			m, k := g.temp(), g.temp()
			setup = append(setup,
				fmt.Sprintf("vx_map *%s = %s;", m, g.expr(x.X)),
				fmt.Sprintf("%s = %s;", decl(mt.Key, k), g.expr(x.Index)))
			target = fmt.Sprintf("(*(%s*)vx_map_set(vx_map_mut(%s, %d), &%s))", ctype(t), m, g.lineOf(x), k)
			break
		}
		if p, ok := g.info.Types[x.X].(*types.Pointer); ok {
			ptr, idx := g.temp(), g.temp()
			setup = append(setup,
				fmt.Sprintf("%s = %s;", decl(p, ptr), g.expr(x.X)),
				fmt.Sprintf("int64_t %s = %s;", idx, g.expr(x.Index)))
			target, inHeap = fmt.Sprintf("%s[%s]", ptr, idx), false
			if p.Indirect() {
				cvalue = p.Elem
			}
			break
		}
		list, idx := g.temp(), g.temp()
		setup = append(setup,
			fmt.Sprintf("vx_list *%s = %s;", list, g.expr(x.X)),
			fmt.Sprintf("int64_t %s = %s;", idx, g.expr(x.Index)))
		if g.info.Types[x.X] == types.Bytes {
			target, byteLine = fmt.Sprintf("(*VX_BYTE(%s, %s, %d))", list, idx, g.lineOf(x)), g.lineOf(x)
			break
		}
		barrier, elem = list+"->data", true
		if g.rng != nil && !g.constMode && g.rng.inBounds(x.X, x.Index) {
			// A list that keeps its length was made by a literal here, so
			// it isn't a constant's.
			target = fmt.Sprintf("(((%s *)%s->data)[%s])", ctype(t), list, idx)
			break
		}
		target = fmt.Sprintf("(*VX_AT(%s, vx_list_set(%s, %d), %s, %d))", ctype(t), list, g.lineOf(x), idx, g.lineOf(x))
	case *ast.MemberExpr:
		if k := g.info.Members[x].Const; k != nil {
			target, inHeap = g.constRef(k), false
			break
		}
		obj := g.temp()
		setup = append(setup, fmt.Sprintf("%s = %s;", decl(g.info.Types[x.X], obj), g.expr(x.X)))
		if p := g.info.Members[x].Property; p != nil {
			g.setProperty(s, obj, g.info.Types[x.X], p, setup)
			return
		}
		target = fmt.Sprintf("%s->f_%s", obj, x.Name.Name)
		recv, barrier = obj, obj
	default:
		if id, ok := s.Target.(*ast.Ident); ok {
			switch g.info.Uses[id].(type) {
			case *types.Property:
				g.setProperty(s, g.selfRef(), g.selfType(), g.info.Uses[id].(*types.Property), nil)
				return
			case *types.Field:
				recv = g.selfRef()
				barrier = recv
			case *types.Var:
				inHeap = g.info.Uses[id].(*types.Var).Boxed()
			case *types.Const:
				inHeap = false
			}
		}
		target = g.expr(s.Target)
	}
	store := func(value string) {
		if byteLine != 0 {
			value = fmt.Sprintf("vx_byte(%s, %d)", value, byteLine)
		}
		if cvalue != nil {
			value = fmt.Sprintf("({ %s; %s; })", decl(cvalue, "v = "+value), toC(cvalue, "v"))
		}
		if !inHeap || flat(t) {
			g.line("%s = %s;", target, value)
			return
		}
		if barrier != "" {
			g.line("%s", heapStore(barrier, target, value, elem))
			return
		}
		p := g.temp()
		g.line("{ %s *%s = &%s; %s }", ctype(t), p, target, heapStore(p, "*"+p, value, false))
	}
	observer := g.info.Observers[s]
	op, compound := compoundOps[s.Op]
	// A compound assignment reads the target before the value runs, as
	// x += f() reads x first.
	old := target
	if compound {
		old = g.temp()
		setup = append(setup, fmt.Sprintf("%s = %s;", decl(t, old), target))
	}
	value := g.expr(s.Value)
	if setup != nil || observer != nil {
		v := g.temp()
		setup = append(setup, fmt.Sprintf("%s = %s;", decl(g.valueType(s), v), value))
		value = v
	}
	if compound {
		value = g.compound(s, op, t, old, value)
	}
	if setup == nil {
		store(value)
		return
	}
	g.line("{")
	g.ind++
	for _, l := range setup {
		g.line("%s", l)
	}
	if observer != nil {
		prev := g.temp()
		g.line("%s = %s;", decl(t, prev), target)
		store(value)
		g.line("%s;", g.atLine(g.lineOf(s), funcName(observer)+"("+recv+", "+prev+")"))
	} else {
		store(value)
	}
	g.ind--
	g.line("}")
}

// Generates `x[i] = v` with the `[]=` operator [set] of x's struct. A
// compound assignment reads the old value with its `[]` operator first.
func (g *gen) indexSet(s *ast.AssignStmt, x *ast.IndexExpr, set *types.Func) {
	rt, t := g.info.Types[x.X], g.info.Types[s.Target]
	recv, idx, v := g.temp(), g.temp(), g.temp()
	g.line("{")
	g.ind++
	g.line("%s = %s;", decl(rt, recv), g.expr(x.X))
	g.line("%s = %s;", decl(set.Params[0].Type, idx), g.expr(x.Index))
	value := g.expr(s.Value)
	if op, compound := compoundOps[s.Op]; compound {
		old := g.temp()
		g.line("%s = %s;", decl(t, old), g.atLine(g.lineOf(s), g.memberCall(g.info.Operators[x], rt, recv, idx)))
		g.line("%s = %s;", decl(g.valueType(s), v), value)
		value = g.compound(s, op, t, old, v)
	}
	g.line("%s;", g.atLine(g.lineOf(s), g.memberCall(set, rt, recv, idx, value)))
	g.ind--
	g.line("}")
}

// Generates an assignment to the property [p] of [recv], after the lines
// in [setup]. A compound assignment reads it with the getter first.
func (g *gen) setProperty(s *ast.AssignStmt, recv string, rt types.Type, p *types.Property, setup []string) {
	t := g.info.Types[s.Target]
	op, compound := compoundOps[s.Op]
	var old string
	if compound {
		old = g.temp()
		setup = append(setup, fmt.Sprintf("%s = %s;", decl(t, old), g.atLine(g.lineOf(s), g.memberCall(p.Get, rt, recv))))
	}
	v := g.temp()
	setup = append(setup, fmt.Sprintf("%s = %s;", decl(g.valueType(s), v), g.expr(s.Value)))
	value := v
	if compound {
		value = g.compound(s, op, t, old, v)
	}
	g.line("{")
	g.ind++
	for _, l := range setup {
		g.line("%s", l)
	}
	g.line("%s;", g.atLine(g.lineOf(s), g.memberCall(p.Set, rt, recv, value)))
	g.ind--
	g.line("}")
}

// --- Closures ---

// Generates the C function for the closure [e] and returns C code creating
// its value. Captured variables are copied into a heap environment; boxed
// ones are shared through their address.
func (g *gen) funcLit(e *ast.FuncLit) string {
	ft := g.info.Types[e].(*types.FuncType)
	caps := g.info.Captures[e]
	g.cur.nlams++
	name := fmt.Sprintf("lam%s_%d", g.cur.tag, g.cur.nlams)
	env := "env_" + name
	g.litNames[e] = name

	// Values for the environment, read in the enclosing context.
	inits := make([]string, len(caps))
	for i, v := range caps {
		if v.Boxed() {
			inits[i] = g.boxes[v]
		} else {
			inits[i] = g.varName(v)
		}
	}

	outer, ind, vals, boxes, used, tmp, self, rng := g.b, g.ind, g.vals, g.boxes, g.used, g.tmp, g.self, g.rng
	result, throws, tries, frames, frameName := g.result, g.throws, g.tries, g.frames, g.frameName
	root, srcLine, envDecls := g.root, g.srcLine, g.envDecls
	g.frames, g.envDecls = nil, nil
	var body strings.Builder
	g.enter(&body)
	if e.ExprBody != nil {
		g.rng = newRanges(g.info, e.ExprBody)
	} else {
		g.rng = newRanges(g.info, e.Body)
	}
	g.result, g.throws, g.tries = ft.Result, ft.Throws, nil
	params := []string{"void *env_"}
	for i, p := range e.Params {
		params = append(params, decl(ft.Params[i], g.declare(g.info.Defs[p.Name])))
	}
	if ft.Throws != nil {
		params = append(params, "void **vx_err")
	}
	sig := decl(ft.Result, name+"("+strings.Join(params, ", ")+")")
	g.line("")
	g.srcLine = g.directive(e)
	g.line("static %s {", sig)
	g.ind++
	switch {
	case g.localNames[e] != "":
		g.enterFrame(g.localNames[e])
	case frameName != "":
		g.enterFrame("closure in " + frameName)
	default:
		g.enterFrame("closure")
	}
	if len(caps) > 0 {
		g.line("struct %s *_env = env_;", env)
	}
	for i, v := range caps {
		field := fmt.Sprintf("_env->c%d", i)
		if v.Boxed() {
			g.vals[v], g.boxes[v] = "(*"+field+")", field
		} else {
			g.vals[v] = field
		}
		if v.Kind == types.SelfVar {
			g.self = v
		}
	}
	if e.ExprBody != nil {
		if ft.Result == types.Void || types.IsPanic(e.ExprBody) {
			g.line("%s;", g.expr(e.ExprBody))
		} else {
			g.line("return %s;", g.expr(e.ExprBody))
		}
	} else {
		g.stmtsIn(e.Body.Stmts, nil)
		if ft.Result != types.Void {
			g.line("__builtin_unreachable();")
		}
	}
	g.ind--
	g.line("}")
	g.recordDebug(name, g.frameName)
	g.b, g.ind, g.vals, g.boxes, g.used, g.tmp, g.self, g.rng = outer, ind, vals, boxes, used, tmp, self, rng
	g.result, g.throws, g.tries, g.frames, g.frameName = result, throws, tries, frames, frameName
	g.root, g.srcLine, g.envDecls = root, srcLine, envDecls

	if len(caps) > 0 {
		fmt.Fprintf(&g.cur.decls, "struct %s {", env)
		var fields []string
		for i, v := range caps {
			field := fmt.Sprintf("c%d", i)
			if v.Boxed() {
				fields = append(fields, declPtr(v.Type, field))
			} else {
				fields = append(fields, decl(v.Type, field))
			}
			fmt.Fprintf(&g.cur.decls, " %s;", fields[i])
		}
		g.cur.decls.WriteString(" };\n")
		fmt.Fprintf(&g.cur.decls, "#define VXPM_%s %s\n", env, structLayout("struct "+env, cFields(fields)))
	}
	fmt.Fprintf(&g.cur.decls, "static %s;\n", sig)
	g.cur.lams.WriteString(body.String())

	if len(caps) == 0 {
		return fmt.Sprintf("((vx_fn){(void *)%s, NULL})", name)
	}
	ptr := g.temp()
	var b strings.Builder
	if g.stackLits[e] && g.envDecls != nil {
		*g.envDecls = append(*g.envDecls, fmt.Sprintf("struct %s %s;", env, ptr))
		b.WriteString("({ ")
		for i, init := range inits {
			fmt.Fprintf(&b, "%s.c%d = %s; ", ptr, i, init)
		}
		fmt.Fprintf(&b, "(vx_fn){(void *)%s, &%s}; })", name, ptr)
		return b.String()
	}
	fmt.Fprintf(&b, "({ struct %s *%s = vx_alloc_obj(sizeof(struct %s), VXPM_%s); ", env, ptr, env, env)
	for i, init := range inits {
		fmt.Fprintf(&b, "%s->c%d = %s; ", ptr, i, init)
	}
	fmt.Fprintf(&b, "(vx_fn){(void *)%s, %s}; })", name, ptr)
	return b.String()
}

// Writes `fnv_NAME`, which lets the top-level function [f] be called
// through a function value, or with [throwing] `fntv_NAME`, which takes
// the error slot of a throwing function value that [f] never fills, or,
// when [f] throws an enum, fills with an [Error].
func (g *gen) fnValueWrapper(f *types.Func, throwing bool) {
	if throwing && f.Throws != nil {
		g.errorValueWrapper(f)
		return
	}
	params := []string{"void *env_"}
	var args []string
	for i, p := range f.Params {
		params = append(params, decl(p.Type, fmt.Sprintf("a%d", i)))
		args = append(args, fmt.Sprintf("a%d", i))
	}
	if f.Throws != nil {
		params = append(params, "void **vx_err")
		args = append(args, "vx_err")
	}
	name := "fnv_"
	if throwing {
		params = append(params, "void **vx_err")
		name = "fntv_"
	}
	sig := decl(f.Result, name+funcName(f)+"("+strings.Join(params, ", ")+")")
	fmt.Fprintf(&g.wrapDecls, "VX_PFN %s;\n", sig)
	call := funcName(f) + "(" + strings.Join(args, ", ") + ")"
	if f.Result != types.Void {
		call = "return " + call
	}
	fmt.Fprintf(&g.cur.defs, "\nVX_PFN %s {\n    %s;\n}\n", sig, call)
}

// Writes `fntv_NAME` for the top-level function [f], which throws an
// enum: called through a plain throwing function value, it turns the enum
// into an [Error].
func (g *gen) errorValueWrapper(f *types.Func) {
	params := []string{"void *env_"}
	var args []string
	for i, p := range f.Params {
		params = append(params, decl(p.Type, fmt.Sprintf("a%d", i)))
		args = append(args, fmt.Sprintf("a%d", i))
	}
	params = append(params, "void **vx_err")
	args = append(args, "vx_err")
	sig := decl(f.Result, "fntv_"+funcName(f)+"("+strings.Join(params, ", ")+")")
	fmt.Fprintf(&g.wrapDecls, "VX_PFN %s;\n", sig)
	conv := fmt.Sprintf("new_%s(%s)", structName(g.info.Error), errorMessage(g.info, f.Throws, "*vx_err"))
	if g.traces {
		conv = fmt.Sprintf("vx_rethrow(*vx_err, %s)", conv)
	}
	call := funcName(f) + "(" + strings.Join(args, ", ") + ")"
	fix := fmt.Sprintf("if (*vx_err != NULL) *vx_err = %s;", conv)
	if f.Result == types.Void {
		fmt.Fprintf(&g.cur.defs, "\nVX_PFN %s {\n    %s;\n    %s\n}\n", sig, call, fix)
		return
	}
	fmt.Fprintf(&g.cur.defs, "\nVX_PFN %s {\n    %s = %s;\n    %s\n    return r;\n}\n", sig, decl(f.Result, "r"), call, fix)
}

// --- Expressions ---

// Reports whether evaluating [e] may call a function, so its order relative
// to other calls matters.
func (g *gen) hasCall(e ast.Expr) bool {
	if g.info.Operators[e] != nil {
		return true
	}
	switch e := e.(type) {
	case *ast.CallExpr, *ast.TryExpr, *ast.AwaitExpr:
		return true
	case *ast.UnaryExpr:
		return g.hasCall(e.X)
	case *ast.BinaryExpr:
		return g.hasCall(e.X) || g.hasCall(e.Y)
	case *ast.IndexExpr:
		return g.hasCall(e.X) || g.hasCall(e.Index)
	case *ast.MemberExpr:
		if m := g.info.Members[e]; m != nil && m.Property != nil {
			return true
		}
		return g.hasCall(e.X)
	case *ast.ListLit:
		if e.Body != nil {
			return true
		}
		for _, x := range e.Elems {
			if g.hasCall(x) {
				return true
			}
		}
	case *ast.MapLit:
		if e.Body != nil {
			return true
		}
		for i, k := range e.Keys {
			if g.hasCall(k) || g.hasCall(e.Values[i]) {
				return true
			}
		}
	case *ast.InterpolatedString:
		for _, x := range e.Exprs {
			if g.hasCall(x) {
				return true
			}
		}
	case *ast.MatchExpr, *ast.IfExpr:
		// Branches may run calls, so these are ordered like one.
		return true
	case *ast.TypeTest:
		return g.hasCall(e.X)
	}
	return false
}

// Generates [es] so they run left to right, and passes their C code to
// [render]. C leaves the order of arguments unspecified, and a call can
// change what another argument reads, so when any of them calls a function
// they are first stored in temporaries. Nil entries stay empty.
func (g *gen) ordered(es []ast.Expr, render func(cs []string) string) string {
	return g.orderedBy(es, nil, render)
}

// Like [ordered], but stores the temporaries in the order of [rank]: es[i]
// runs before es[j] when rank[i] < rank[j]. A nil rank keeps [es] order.
func (g *gen) orderedBy(es []ast.Expr, rank []int, render func(cs []string) string) string {
	calls, n := 0, 0
	for _, e := range es {
		if e != nil {
			n++
			if g.hasCall(e) {
				calls++
			}
		}
	}
	cs := make([]string, len(es))
	if calls == 0 || n < 2 {
		for i, e := range es {
			if e != nil {
				cs[i] = g.expr(e)
			}
		}
		return render(cs)
	}
	var b strings.Builder
	order := make([]int, len(es))
	for i := range order {
		order[i] = i
	}
	if rank != nil {
		sort.SliceStable(order, func(a, b int) bool { return rank[order[a]] < rank[order[b]] })
	}
	b.WriteString("({ ")
	for _, i := range order {
		e := es[i]
		if e == nil {
			continue
		}
		cs[i] = g.temp()
		fmt.Fprintf(&b, "%s = %s; ", decl(g.typeOf(e), cs[i]), g.expr(e))
	}
	b.WriteString(render(cs))
	b.WriteString("; })")
	return b.String()
}

func (g *gen) expr(e ast.Expr) string {
	if f, ok := g.info.FileOf[e]; ok && f != g.file {
		saved := g.file
		g.file = f
		defer func() { g.file = saved }()
	}
	if s, ok := g.recvs[e]; ok {
		return s
	}
	if o := g.info.Wraps[e]; o != nil {
		return wrapOpt(o, g.converted(e, g.value(e)))
	}
	if wrap, ok := g.info.Chains[e]; ok {
		if g.chaining[e] {
			return g.value(e)
		}
		return g.converted(e, g.chain(e, wrap))
	}
	return g.converted(e, g.value(e))
}

// Returns the C code of [e] itself, before any conversion to an optional.
func (g *gen) value(e ast.Expr) string {
	t := g.info.Types[e]
	switch e := e.(type) {
	case *ast.IntLit:
		v, _ := strconv.ParseInt(e.Value, 0, 64)
		if t == types.Float {
			return strconv.FormatInt(v, 10) + ".0"
		}
		return "INT64_C(" + strconv.FormatInt(v, 10) + ")"
	case *ast.FloatLit:
		return e.Value
	case *ast.BoolLit:
		return strconv.FormatBool(e.Value)
	case *ast.StringLit:
		return "VX_LIT(" + cQuote(e.Value) + ")"
	case *ast.InterpolatedString:
		return g.interpolated(e)
	case *ast.Ident:
		switch u := g.info.Uses[e].(type) {
		case *types.Var:
			if u.Narrows != nil {
				if o, ok := u.Narrows.Type.(*types.Optional); ok {
					return castTo(unwrap(o, g.varName(u.Narrows)), o.Elem, u.Type)
				}
				return fmt.Sprintf("((%s)%s)", ctype(u.Type), g.varName(u.Narrows))
			}
			return g.varName(u)
		case *types.Field:
			if wrapped(u.Owner) != nil {
				return g.selfRef()
			}
			return fieldRef(u.Owner, g.selfRef(), u.Name)
		case *types.Property:
			return g.atLine(g.lineOf(e), g.memberCall(u.Get, g.selfType(), g.selfRef()))
		case *types.SelfMember:
			return g.expr(u.Expr)
		case *types.Func:
			if g.info.ThrowingRefs[e] {
				g.throwingValues[u] = true
				return "((vx_fn){(void *)fntv_" + funcName(u) + ", NULL})"
			}
			g.fnValues[u] = true
			return "((vx_fn){(void *)fnv_" + funcName(u) + ", NULL})"
		case *types.Const:
			return g.constRef(u)
		}
	case *ast.TypeArgsExpr:
		return g.expr(e.X)
	case *ast.FuncLit:
		return g.funcLit(e)
	case *ast.ImplicitMember:
		if k := g.info.ImplicitConsts[e]; k != nil {
			return g.constRef(k)
		}
		return caseFunc(g.info.CaseValues[e]) + "()"
	case *ast.TryExpr:
		return g.tryExpr(e)
	case *ast.AwaitExpr:
		return g.await(e)
	case *ast.RecordLit:
		return g.recordLit(e, t.(*types.Record))
	case *ast.MatchExpr:
		return g.matchExpr(e)
	case *ast.IfExpr:
		return g.ifValue(e)
	case *ast.TypeTest:
		return g.typeTest(e)
	case *ast.ListLit:
		if s, ok := t.(*types.Set); ok {
			return g.setLit(e, s)
		}
		if e.Body != nil {
			return g.collection(e, e.Body, t)
		}
		elem := t.(*types.List).Elem
		if len(e.Elems) == 0 {
			if g.constMode {
				return "vx_list_freeze(" + newList(elem, "0", "0", "NULL") + ")"
			}
			return newList(elem, "0", "0", "NULL")
		}
		return g.ordered(e.Elems, func(cs []string) string {
			l := newList(elem, strconv.Itoa(len(cs)), "0", fmt.Sprintf("(%s[]){%s}", ctype(elem), strings.Join(cs, ", ")))
			if g.constMode {
				return "vx_list_freeze(" + l + ")"
			}
			return l
		})
	case *ast.UnaryExpr:
		if f := g.info.Operators[e]; f != nil {
			return g.atLine(g.lineOf(e), g.memberCall(f, g.info.Types[e.X], g.expr(e.X)))
		}
		if types.IsMinInt(e) && t == types.Int {
			return "INT64_MIN"
		}
		if _, lit := e.X.(*ast.IntLit); e.Op == lexer.Minus && t == types.Int && !lit {
			return fmt.Sprintf("vx_neg(%s, %d)", g.expr(e.X), g.lineOf(e))
		}
		return "(" + op(e.Op) + g.expr(e.X) + ")"
	case *ast.NilLit:
		return "((" + ctype(t) + "){0})"
	case *ast.BinaryExpr:
		if e.Op == lexer.AndAnd || e.Op == lexer.OrOr {
			return fmt.Sprintf("(%s %s %s)", g.expr(e.X), op(e.Op), g.expr(e.Y))
		}
		if e.Op == lexer.QuestionQuestion {
			return g.coalesce(e)
		}
		if _, isNil := e.Y.(*ast.NilLit); isNil && (e.Op == lexer.Eq || e.Op == lexer.NotEq) {
			return g.nilTest(e.Op, e.X)
		}
		if _, isNil := e.X.(*ast.NilLit); isNil && (e.Op == lexer.Eq || e.Op == lexer.NotEq) {
			return g.nilTest(e.Op, e.Y)
		}
		operand := g.typeOf(e.X)
		if e.Op == lexer.EqEq || e.Op == lexer.NotEqEq {
			cmp := "=="
			if e.Op == lexer.NotEqEq {
				cmp = "!="
			}
			return g.ordered([]ast.Expr{e.X, e.Y}, func(cs []string) string {
				return g.identity(e, cmp, cs[0], cs[1])
			})
		}
		if (e.Op == lexer.Eq || e.Op == lexer.NotEq) && g.info.Operators[e] == nil && needsEqFunc(operand) {
			return g.ordered([]ast.Expr{e.X, e.Y}, func(cs []string) string {
				if e.Op == lexer.NotEq {
					return "(!" + g.eq(operand, cs[0], cs[1]) + ")"
				}
				return g.eq(operand, cs[0], cs[1])
			})
		}
		if f := g.info.Operators[e]; f != nil {
			return g.ordered([]ast.Expr{e.X, e.Y}, func(cs []string) string {
				return g.atLine(g.lineOf(e), g.operator(e.Op, f, operand, cs[0], cs[1]))
			})
		}
		if operand == types.Int && g.rng != nil && g.rng.safe(e.Op, e.X, e.Y) {
			return g.ordered([]ast.Expr{e.X, e.Y}, func(cs []string) string {
				return unchecked(e.Op, cs[0], cs[1])
			})
		}
		return g.ordered([]ast.Expr{e.X, e.Y}, func(cs []string) string {
			return binop(e.Op, operand, cs[0], cs[1], g.lineOf(e))
		})
	case *ast.CallExpr:
		return g.call(e)
	case *ast.RangeExpr:
		return g.ordered([]ast.Expr{e.Lo, e.Hi}, func(cs []string) string {
			return fmt.Sprintf("vx_range_new(%s, %s, %t)", cs[0], cs[1], e.Inclusive)
		})
	case *ast.IndexExpr:
		if m, ok := g.info.Types[e.X].(*types.Map); ok {
			return g.ordered([]ast.Expr{e.X, e.Index}, func(cs []string) string {
				k, p := g.temp(), g.temp()
				return fmt.Sprintf("({ %s = %s; %s *%s = vx_map_find(%s, &%s); %s ? %s : (%s){0}; })",
					decl(m.Key, k), cs[1], ctype(m.Value), p, cs[0], k, p, wrapOpt(t.(*types.Optional), "*"+p), ctype(t))
			})
		}
		if f := g.info.Operators[e]; f != nil {
			return g.ordered([]ast.Expr{e.X, e.Index}, func(cs []string) string {
				return g.atLine(g.lineOf(e), g.memberCall(f, g.info.Types[e.X], cs[0], cs[1]))
			})
		}
		if g.info.Types[e.Index] == types.Range {
			return g.slice(e)
		}
		if g.info.Types[e.X] == types.Bytes {
			return g.ordered([]ast.Expr{e.X, e.Index}, func(cs []string) string {
				return fmt.Sprintf("((int64_t)*VX_BYTE(%s, %s, %d))", cs[0], cs[1], g.lineOf(e))
			})
		}
		if p, ok := g.info.Types[e.X].(*types.Pointer); ok {
			return g.ordered([]ast.Expr{e.X, e.Index}, func(cs []string) string {
				return pointerAt(p, cs[0], cs[1])
			})
		}
		if g.rng != nil && g.rng.inBounds(e.X, e.Index) {
			return g.ordered([]ast.Expr{e.X, e.Index}, func(cs []string) string {
				return fmt.Sprintf("(((%s *)%s->data)[%s])", ctype(t), cs[0], cs[1])
			})
		}
		return g.ordered([]ast.Expr{e.X, e.Index}, func(cs []string) string {
			return fmt.Sprintf("(*VX_AT(%s, %s, %s, %d))", ctype(t), cs[0], cs[1], g.lineOf(e))
		})
	case *ast.MapLit:
		if e.Body != nil {
			return g.collection(e, e.Body, t)
		}
		if g.constMode {
			return "vx_map_freeze(" + g.mapLit(e, t.(*types.Map)) + ")"
		}
		return g.mapLit(e, t.(*types.Map))
	case *ast.KnownExpr:
		return g.expr(e.X)
	case *ast.CallerLocation:
		return g.staticLocation(g.info.CallerLocations[e])
	case *ast.MemberExpr:
		if f := g.info.TearOffs[e]; f != nil {
			return g.expr(f)
		}
		if cs := g.info.CaseValues[e]; cs != nil {
			return caseFunc(cs) + "()"
		}
		m := g.info.Members[e]
		if m.Const != nil {
			return g.constRef(m.Const)
		}
		switch m.Builtin {
		case "enum.allCases":
			return g.allCasesFunc(g.info.Types[e].(*types.List).Elem.(*types.Enum)) + "()"
		case "enum.name":
			return g.caseNameFunc(g.info.Types[e.X].(*types.Enum)) + "(" + g.expr(e.X) + ")"
		case "enum.rawValue":
			return g.rawValueFunc(g.info.Types[e.X].(*types.Enum)) + "(" + g.expr(e.X) + ")"
		case "int.max":
			return "INT64_MAX"
		case "int.min":
			return "INT64_MIN"
		case "float.infinity":
			return "((double)INFINITY)"
		case "float.nan":
			return "((double)NAN)"
		case "isFrozen":
			if _, ok := g.info.Types[e.X].(*types.List); ok {
				return "((" + g.expr(e.X) + ")->cap == VX_CAP_FROZEN)"
			}
			return "((" + g.expr(e.X) + ")->frozen != 0)"
		case "isEmpty", "first", "last":
			if l, ok := g.info.Types[e.X].(*types.List); ok {
				return g.listProperty(e, m.Builtin, l, g.expr(e.X))
			}
			if _, ok := g.info.Types[e.X].(*types.Map); ok {
				return "((" + g.expr(e.X) + ")->len == 0)"
			}
		case "indices":
			return "vx_range_new(0, (" + g.expr(e.X) + ")->len, false)"
		case "entries":
			return g.mapEntries(g.info.Types[e.X].(*types.Map), g.expr(e.X))
		case "isCancelled":
			return "((" + g.expr(e.X) + ")->state == 3)"
		case "isDone":
			return "((" + g.expr(e.X) + ")->state != 0)"
		case "stream":
			return g.expr(e.X)
		case "isClosed":
			return "((" + g.expr(e.X) + ")->closed)"
		case "runtimeType":
			return g.runtimeType(g.info.Types[e.X], g.expr(e.X))
		case "type.name":
			return "((" + g.expr(e.X) + ")->name)"
		case "type.declaredAt":
			return g.declaredAt(g.info.Types[e], g.expr(e.X))
		case "isNaN":
			return "((bool)isnan(" + g.expr(e.X) + "))"
		case "isFinite":
			return "((bool)isfinite(" + g.expr(e.X) + "))"
		}
		x := g.expr(e.X)
		if m.RecordField != "" {
			return fmt.Sprintf("(%s).%s", x, recordField(m.RecordField))
		}
		if m.Property != nil {
			return g.atLine(g.lineOf(e), g.memberCall(m.Property.Get, g.info.Types[e.X], x))
		}
		if m.Field != nil {
			if wrapped(m.Field.Owner) != nil {
				return x
			}
			return fieldRef(m.Field.Owner, x, m.Field.Name)
		}
		if g.info.Types[e.X] == types.String {
			if m.Builtin == "isEmpty" {
				return "((" + x + ").len == 0)"
			}
			if m.Builtin == "graphemeCount" {
				return "vx_str_grapheme_count(" + x + ")"
			}
			return "vx_str_len(" + x + ")"
		}
		if _, ok := g.info.Types[e.X].(*types.Set); (ok || g.info.Types[e.X] == types.Bytes) && m.Builtin == "isEmpty" {
			return "(" + x + "->len == 0)"
		}
		if g.info.Types[e.X] == types.Range {
			switch m.Builtin {
			case "start":
				return "(" + x + ").start"
			case "end":
				return "(" + x + ").end"
			case "isEmpty":
				return "((" + x + ").n == 0)"
			}
			return fmt.Sprintf("vx_range_count(%s, %d)", x, g.lineOf(e))
		}
		switch m.Builtin {
		case "keys":
			return "vx_map_list(" + x + ", false)"
		case "values":
			return "vx_map_list(" + x + ", true)"
		}
		return x + "->len"
	}
	panic(fmt.Sprintf("codegen: unexpected expression %T at %s", e, e.Pos()))
}

func op(k lexer.Kind) string { return strings.Trim(k.String(), "'") }

// Returns C code applying the binary operator [k] to [a] and [b] with
// operator [f] of struct [t]. `!=` negates `==`, and the other orderings
// come from `<`.
func (g *gen) operator(k lexer.Kind, f *types.Func, t types.Type, a, b string) string {
	switch k {
	case lexer.NotEq, lexer.GtEq:
		return "(!" + g.memberCall(f, t, a, b) + ")"
	case lexer.Gt:
		return g.memberCall(f, t, b, a)
	case lexer.LtEq:
		return "(!" + g.memberCall(f, t, b, a) + ")"
	}
	return g.memberCall(f, t, a, b)
}

// Returns the type of the C value assigned by [s]: the target's, or for a
// struct's compound operator, its parameter's.
func (g *gen) valueType(s *ast.AssignStmt) types.Type {
	if f := g.info.Operators[s]; f != nil {
		return f.Params[0].Type
	}
	return g.info.Types[s.Target]
}

// Returns C code applying the compound assignment [s], whose operator is
// [k], to the old value [old] of type [t] and the assigned value [v].
func (g *gen) compound(s *ast.AssignStmt, k lexer.Kind, t types.Type, old, v string) string {
	if f := g.info.Operators[s]; f != nil {
		return g.atLine(g.lineOf(s), g.memberCall(f, t, old, v))
	}
	if t == types.Int && g.rng != nil && g.rng.safe(k, s.Target, s.Value) {
		return unchecked(k, old, v)
	}
	return binop(k, t, old, v, g.lineOf(s))
}

// Returns C code applying the int operator [k] to [a] and [b] without
// checks, for operands the range analysis proved safe.
func unchecked(k lexer.Kind, a, b string) string {
	if k == lexer.Shl {
		return fmt.Sprintf("VX_SHL(%s, %s)", a, b)
	}
	return fmt.Sprintf("(%s %s %s)", a, op(k), b)
}

// Returns C code applying the binary operator [k] to [a] and [b], whose
// type is [t].
func binop(k lexer.Kind, t types.Type, a, b string, line int) string {
	if u := wrapped(t); u != nil {
		return binop(k, u, a, b, line)
	}
	if t == types.String {
		switch k {
		case lexer.Plus:
			return fmt.Sprintf("vx_str_concat(%s, %s)", a, b)
		case lexer.Eq:
			return fmt.Sprintf("vx_str_eq(%s, %s)", a, b)
		case lexer.NotEq:
			return fmt.Sprintf("(!vx_str_eq(%s, %s))", a, b)
		default:
			return fmt.Sprintf("(vx_str_cmp(%s, %s) %s 0)", a, b, op(k))
		}
	}
	if _, ok := t.(*types.Enum); ok {
		return fmt.Sprintf("((%s)->tag %s (%s)->tag)", a, op(k), b)
	}
	if t == types.Int {
		switch k {
		case lexer.Plus:
			return fmt.Sprintf("vx_add(%s, %s, %d)", a, b, line)
		case lexer.Minus:
			return fmt.Sprintf("vx_sub(%s, %s, %d)", a, b, line)
		case lexer.Star:
			return fmt.Sprintf("vx_mul(%s, %s, %d)", a, b, line)
		case lexer.AmpPlus:
			return fmt.Sprintf("VX_WRAP(%s, +, %s)", a, b)
		case lexer.AmpMinus:
			return fmt.Sprintf("VX_WRAP(%s, -, %s)", a, b)
		case lexer.AmpStar:
			return fmt.Sprintf("VX_WRAP(%s, *, %s)", a, b)
		case lexer.Slash:
			return fmt.Sprintf("vx_div(%s, %s, %d)", a, b, line)
		case lexer.Percent:
			return fmt.Sprintf("vx_mod(%s, %s, %d)", a, b, line)
		case lexer.Shl:
			return fmt.Sprintf("vx_shl(%s, %s, %d)", a, b, line)
		case lexer.Shr:
			return fmt.Sprintf("vx_shr(%s, %s, %d)", a, b, line)
		}
	}
	return fmt.Sprintf("(%s %s %s)", a, op(k), b)
}

// Generates a string with embedded values. An int or float with no format
// spec is written into a buffer on the stack, so the only allocation is the
// result.
func (g *gen) interpolated(e *ast.InterpolatedString) string {
	return g.ordered(e.Exprs, func(cs []string) string {
		var parts, decls []string
		for i, text := range e.Texts {
			if text != "" {
				parts = append(parts, "VX_LIT("+cQuote(text)+")")
			}
			if i < len(cs) {
				t := g.info.Types[e.Exprs[i]]
				if i < len(e.Specs) && e.Specs[i] != nil {
					parts = append(parts, formatted(e.Specs[i], t, cs[i]))
				} else if t == types.Int || t == types.Float {
					buf, part := g.temp(), g.temp()
					size, fn := "24", "vx_int_in"
					if t == types.Float {
						size, fn = "VX_FLOAT_LEN", "vx_float_in"
					}
					decls = append(decls, fmt.Sprintf("char %s[%s]; vx_str %s = %s(%s, %s);", buf, size, part, fn, buf, cs[i]))
					parts = append(parts, part)
				} else {
					parts = append(parts, show(t, cs[i]))
				}
			}
		}
		join := fmt.Sprintf("vx_str_join(%d, (vx_str[]){%s})", len(parts), strings.Join(parts, ", "))
		if len(decls) == 0 {
			return join
		}
		return "({ " + strings.Join(decls, " ") + " " + join + "; })"
	})
}

// Returns the code that formats [x], of type [t], as format spec [s] asks.
func formatted(s *ast.FormatSpec, t types.Type, x string) string {
	numeric := t == types.Int || t == types.Float
	code := show(t, x)
	if numeric && s.Numeric() {
		flags := []string{}
		for _, f := range []struct {
			on   bool
			name string
		}{{s.Plus, "PLUS"}, {s.Alt, "ALT"}, {s.Type == 'X', "UPPER"}, {s.Comma, "COMMA"}, {s.Zero, "ZERO"}} {
			if f.on {
				flags = append(flags, "VX_FMT_"+f.name)
			}
		}
		fl := "0"
		if len(flags) > 0 {
			fl = strings.Join(flags, " | ")
		}
		if t == types.Int && s.Precision < 0 {
			base := map[byte]int{0: 10, 'x': 16, 'X': 16, 'b': 2, 'o': 8}[s.Type]
			code = fmt.Sprintf("vx_fmt_int(%s, %d, %s, %d)", x, base, fl, s.Width)
		} else if t == types.Int {
			code = fmt.Sprintf("vx_fmt_int_fixed(%s, %d, %s, %d)", x, s.Precision, fl, s.Width)
		} else {
			code = fmt.Sprintf("vx_fmt_float(%s, %d, %s, %d)", x, s.Precision, fl, s.Width)
		}
		if s.Zero {
			return code
		}
	}
	if s.Width == 0 {
		return code
	}
	align := s.Align
	if align == 0 {
		align = '<'
		if numeric {
			align = '>'
		}
	}
	fill := s.Fill
	if fill == "" {
		fill = " "
	}
	return fmt.Sprintf("vx_fmt_pad(%s, %d, '%c', %s)", code, s.Width, align, cQuote(fill))
}

// Returns the position in the source of each bound argument of [e], so
// named arguments run in the order they are written. Defaults come last.
func sourceRank(e *ast.CallExpr, bound []ast.Expr) []int {
	rank := make([]int, len(bound))
	for i, b := range bound {
		rank[i] = len(e.Args) + i
		for j, a := range e.Args {
			if a.Value == b {
				rank[i] = j
			}
		}
	}
	return rank
}

func (g *gen) call(e *ast.CallExpr) string {
	code := g.callCode(e)
	if thrown := g.info.Throwing[e]; thrown != nil {
		return g.throwingCall(e, code, thrown)
	}
	return code
}

func (g *gen) callCode(e *ast.CallExpr) string {
	c := g.info.Calls[e]
	if c.Kind == types.BuiltinCall && c.Builtin == "expect" {
		return g.expect(e, c)
	}
	line := g.lineOf(e)
	rank := sourceRank(e, c.Args)
	switch c.Kind {
	case types.FuncCall, types.StaticCall:
		if c.Func.Decl.Variadic {
			return g.orderedBy(c.Args, rank, func(cs []string) string {
				return g.atLine(line, g.variadicCall(c.Func, c.Args, cs))
			})
		}
		return g.withStackEnvs(c.Args, func() string {
			return g.orderedBy(c.Args, rank, func(cs []string) string {
				return g.atLine(line, g.callee(e, c.Func)+"("+g.args(e, cs)+")")
			})
		})
	case types.ConstructorCall:
		if wrapped(c.Struct) != nil {
			return g.expr(c.Args[0])
		}
		return g.orderedBy(c.Args, rank, func(cs []string) string {
			code := "new_" + structName(c.Struct) + "(" + strings.Join(append(cs, g.debugArgs(c)...), ", ") + ")"
			if c.Struct.Init != nil {
				code = g.atLine(line, code)
			}
			return code
		})
	case types.CopyCall:
		return g.copyCall(c, rank)
	case types.CaseCall:
		return g.orderedBy(c.Args, rank, func(cs []string) string {
			return caseFunc(c.Case) + "(" + strings.Join(cs, ", ") + ")"
		})
	case types.RawCall:
		return g.fromRawFunc(c.Enum) + "(" + g.expr(c.Args[0]) + ")"
	case types.MethodCall:
		return g.withStackEnvs(c.Args, func() string {
			if c.Recv == nil {
				return g.orderedBy(c.Args, rank, func(cs []string) string {
					return g.atLine(line, g.callee(e, c.Func)+"("+g.args(e, append([]string{g.selfRef()}, cs...))+")")
				})
			}
			return g.orderedBy(append([]ast.Expr{c.Recv}, c.Args...), append([]int{-1}, rank...), func(cs []string) string {
				return g.atLine(line, g.callee(e, c.Func)+"("+g.args(e, cs)+")")
			})
		})
	case types.InterfaceCall:
		return g.atLine(line, g.ifaceCall(e, c, rank))
	case types.BuiltinCall:
		switch c.Builtin {
		case "all", "any", "run":
			return g.atLine(line, g.asyncBuiltin(e, c))
		case "isolate.run", "isolate.spawn":
			return g.atLine(line, g.isolateCall(e, c))
		case "time.timeout":
			return g.atLine(line, g.timeoutCall(e, c))
		case "TaskScope.launch":
			spawn := g.valueSpawner(g.info.Types[c.Args[0]].(*types.FuncType))
			return g.ordered([]ast.Expr{c.Recv, c.Args[0]}, func(cs []string) string {
				return g.atLine(line, fmt.Sprintf("vx_scope_launch(%s->f_core, %s, %s)", cs[0], spawn, cs[1]))
			})
		case "reload.shapeOf", "reload.snapshot", "reload.restore":
			return g.reloadCall(e, c)
		case "Channel":
			return "vx_chan_new()"
		case "Weak":
			return "vx_weak_new((const void *)" + g.expr(c.Args[0]) + ")"
		case "Set":
			return g.newSetCall(e, c)
		case "Pointer":
			p := g.info.Types[e].(*types.Pointer)
			return fmt.Sprintf("((%s)vx_ptr_alloc(%s, sizeof(%s), %d))", ctype(p), g.expr(c.Args[0]), p.CElem(), line)
		case "StreamController":
			elem := g.info.Types[e].(*types.Stream).Elem
			return "vx_stream_new(" + valueSize(elem) + ", " + layoutOf(elem) + ")"
		}
		return g.atLine(line, g.builtin(c, g.info.Types[e], line))
	case types.MemberBuiltinCall:
		return g.atLine(line, g.memberBuiltin(e, c, line))
	case types.ValueCall:
		ft := g.info.Types[c.Callee].(*types.FuncType)
		if g.info.Spawns[e] {
			spawn := g.valueSpawner(ft)
			return g.ordered(append([]ast.Expr{c.Callee}, c.Args...), func(cs []string) string {
				return g.atLine(line, spawn+"("+strings.Join(cs, ", ")+")")
			})
		}
		fp := fnPtrType(ft)
		return g.ordered(append([]ast.Expr{c.Callee}, c.Args...), func(cs []string) string {
			f := g.temp()
			args := ""
			for _, a := range cs[1:] {
				args += ", " + a
			}
			if g.info.Throwing[e] != nil {
				args += ", &" + g.tries[len(g.tries)-1].err
			}
			return fmt.Sprintf("({ vx_fn %s = %s; %s; })", f, cs[0], g.atLine(line, fmt.Sprintf("((%s)%s.fn)(%s.env%s)", fp, f, f, args)))
		})
	}
	panic("codegen: unknown call kind")
}

func (g *gen) builtin(c *types.Call, result types.Type, line int) string {
	return g.ordered(c.Args, func(cs []string) string {
		arg := func(i int, fallback string) string {
			if i < len(cs) && cs[i] != "" {
				return cs[i]
			}
			return fallback
		}
		switch c.Builtin {
		case "print", "println", "eprint", "eprintln":
			fn := "vx_print"
			if c.Builtin[0] == 'e' {
				fn = "vx_eprint"
			}
			newline := strings.HasSuffix(c.Builtin, "ln")
			if len(cs) == 0 {
				return fmt.Sprintf("%s(%t, 0, NULL)", fn, newline)
			}
			parts := make([]string, len(cs))
			for i, x := range cs {
				parts[i] = show(g.info.Types[c.Args[i]], x)
			}
			return fmt.Sprintf("%s(%t, %d, (vx_str[]){%s})", fn, newline, len(parts), strings.Join(parts, ", "))
		case "input":
			return "vx_input(" + arg(0, `VX_LIT("")`) + ")"
		case "panic":
			return fmt.Sprintf("vx_panic(%s, %d)", cs[0], line)
		case "assert":
			return fmt.Sprintf("vx_assert(%s, %s, %d)", cs[0], arg(1, `VX_LIT("")`), line)
		case "str":
			return show(g.info.Types[c.Args[0]], cs[0])
		case "zip":
			ta, tb := g.info.Types[c.Args[0]].(*types.List), g.info.Types[c.Args[1]].(*types.List)
			return g.zippedList(result.(*types.List).Elem, ta.Elem, tb.Elem, cs[0], cs[1])
		case "freeze":
			return g.freeze(g.info.Types[c.Args[0]], cs[0], line)
		case "hash":
			ts := make([]types.Type, len(c.Args))
			for i, a := range c.Args {
				ts[i] = g.info.Types[a]
			}
			return g.hashCall(ts, cs)
		case "str.radix":
			return fmt.Sprintf("vx_int_str_radix(%s, %s, %d)", cs[0], cs[1], line)
		case "jsonOf":
			return g.toJSON(g.info.Types[c.Args[0]], cs[0])
		case "jsonAs":
			return fmt.Sprintf("%s(%s, NULL, &%s)", g.fromJSONFunc(result), cs[0], g.tries[len(g.tries)-1].err)
		case "jsonRead":
			return fmt.Sprintf("%s(%s, &%s)", g.jsonDecodeFunc(result), cs[0], g.tries[len(g.tries)-1].err)
		case "jsonText":
			return fmt.Sprintf("%s(%s, %s)", g.jsonEncodeFunc(g.info.Types[c.Args[0]]), cs[0], cs[1])
		case "AnyHashable":
			return cs[0]
		case "Bytes", "Bytes.count", "Bytes.list", "Bytes.fromHex":
			return bytesBuiltin(c.Builtin, cs, result, line)
		case "int.parse", "float.parse":
			t, v := ctype(result), g.temp()
			if c.Builtin == "int.parse" {
				return fmt.Sprintf("({ int64_t %s; bool ok = vx_int_parse(%s, %s, %d, &%s); (%s){ok, %s}; })", v, cs[0], arg(1, "10"), line, v, t, v)
			}
			return fmt.Sprintf("({ double %s; bool ok = vx_float_parse(%s, &%s); (%s){ok, %s}; })", v, cs[0], v, t, v)
		}
		from := g.info.Types[c.Args[0]]
		switch {
		case c.Builtin == "int" && from == types.Float:
			return fmt.Sprintf("vx_float_to_int(%s, %d)", cs[0], line)
		case c.Builtin == "int" && from == types.String:
			return fmt.Sprintf("vx_str_to_int(%s, %d)", cs[0], line)
		case c.Builtin == "float" && from == types.Int:
			return "((double)" + cs[0] + ")"
		case c.Builtin == "float" && from == types.String:
			return fmt.Sprintf("vx_str_to_float(%s, %d)", cs[0], line)
		}
		return cs[0]
	})
}

// The argument positions of the built-in members that take a function
// they only call while they run, and never keep or return, by the kind of
// receiver. Other arguments, such as the starting value of `reduce` or the
// key of `getOrPut`, may be kept and are not listed.
var callingMembers = map[string]map[string][]int{
	"list": {"sort": {0}, "sorted": {0}, "removeWhere": {0}, "find": {0}, "any": {0}, "all": {0},
		"filter": {0}, "map": {0}, "flatMap": {0}, "reduce": {1}},
	"map": {"getOrPut": {1}, "update": {1}, "filter": {0}, "mapValues": {0}},
}

// Generates the call [e] of the built-in member [c]. A closure written as
// an argument of a member that never keeps it gets its environment on the
// stack, declared around the call, so the call allocates nothing for it.
func (g *gen) memberBuiltin(e *ast.CallExpr, c *types.Call, line int) string {
	if !g.markStackLits(c) {
		return g.memberBuiltinCode(e, c, line)
	}
	saved := g.envDecls
	var decls []string
	g.envDecls = &decls
	code := g.memberBuiltinCode(e, c, line)
	g.envDecls = saved
	if len(decls) == 0 {
		return code
	}
	return "({ " + strings.Join(decls, " ") + " " + code + "; })"
}

// Returns [code] run with [g.envDecls] collecting the stack environments
// of the closures among [args] that have them, declared around it.
func (g *gen) withStackEnvs(args []ast.Expr, code func() string) string {
	stack := false
	for _, a := range args {
		if lit, ok := a.(*ast.FuncLit); ok && g.stackLits[lit] {
			stack = true
		}
	}
	if !stack {
		return code()
	}
	saved := g.envDecls
	var decls []string
	g.envDecls = &decls
	out := code()
	g.envDecls = saved
	if len(decls) == 0 {
		return out
	}
	return "({ " + strings.Join(decls, " ") + " " + out + "; })"
}

// Generates the `let` statement [s]. A closure it keeps on the stack has
// its environment declared just before, so it lives as long as the local.
func (g *gen) letStmt(s *ast.LetStmt) {
	lit, ok := s.Value.(*ast.FuncLit)
	if !ok || !g.stackLits[lit] {
		g.bindVar(g.info.Defs[s.Name], g.expr(s.Value))
		return
	}
	saved := g.envDecls
	var decls []string
	g.envDecls = &decls
	value := g.expr(s.Value)
	g.envDecls = saved
	for _, d := range decls {
		g.line("%s", d)
	}
	g.bindVar(g.info.Defs[s.Name], value)
}

// Adds to [g.stackLits] the closures written as the arguments of [c], a
// built-in member call, that the member only calls and never keeps, and
// reports whether it takes such an argument.
func (g *gen) markStackLits(c *types.Call) bool {
	kind := ""
	switch g.info.Types[c.Recv].(type) {
	case *types.List:
		kind = "list"
	case *types.Map:
		kind = "map"
	}
	at, ok := callingMembers[kind][c.Builtin]
	if !ok {
		return false
	}
	for _, i := range at {
		if i >= len(c.Args) {
			continue
		}
		if lit, ok := c.Args[i].(*ast.FuncLit); ok && !lit.Async {
			g.stackLits[lit] = true
		}
	}
	return true
}

// Adds to [g.stackLits] the closures in the body of [f] that get stack
// environments, those of trailing blocks included.
func (g *gen) findStackClosures(f *types.Func) {
	ast.Inspect(f.Decl, func(n ast.Node) bool {
		if x, ok := n.(*ast.CallExpr); ok {
			if c := g.info.Calls[x]; c != nil {
				if c.Kind == types.MemberBuiltinCall {
					g.markStackLits(c)
				} else {
					g.markCallLits(x, c, funcModule(f))
				}
			}
		}
		return true
	})
	g.markLocalLits(f.Decl, f.Decl, !f.Async && !f.Generates() && !f.Streams(), funcModule(f))
}

// Reports whether the box of the captured variable [v] can live on the
// stack: every closure capturing it gets a stack environment, so none
// outlives the call it is passed to.
func (g *gen) stackBox(v *types.Var) bool {
	if g.capturersInfo != g.info {
		g.capturers, g.capturersInfo = map[*types.Var][]*ast.FuncLit{}, g.info
		for lit, vs := range g.info.Captures {
			for _, w := range vs {
				g.capturers[w] = append(g.capturers[w], lit)
			}
		}
	}
	lits := g.capturers[v]
	for _, lit := range lits {
		if !g.stackLits[lit] {
			return false
		}
	}
	return len(lits) > 0
}

// Returns the lines that declare [name], the box of the captured variable
// [v]: on the heap, or on the stack when only closures that never outlive
// the call they are passed to capture it.
func (g *gen) boxDecl(v *types.Var, name string) string {
	if g.stackBox(v) {
		cell := g.temp()
		return fmt.Sprintf("%s; %s = &%s;", decl(v.Type, cell), declPtr(v.Type, name), cell)
	}
	return fmt.Sprintf("%s = %s;", declPtr(v.Type, name), boxAlloc(v.Type))
}

func (g *gen) memberBuiltinCode(e *ast.CallExpr, c *types.Call, line int) string {
	recv := g.info.Types[c.Recv]
	return g.ordered(append([]ast.Expr{c.Recv}, c.Args...), func(cs []string) string {
		if ch, ok := recv.(*types.Channel); ok {
			return g.channelCall(e, c, ch, cs, line)
		}
		if w, ok := recv.(*types.Weak); ok {
			return g.weakGet(w, cs[0])
		}
		if s, ok := recv.(*types.Stream); ok {
			if c.Builtin == "add" {
				x := g.temp()
				return fmt.Sprintf("({ %s = %s; vx_stream_add(%s, &%s, %d); })", decl(s.Elem, x), cs[1], cs[0], x, line)
			}
			return "vx_stream_close(" + cs[0] + ")"
		}
		if _, ok := recv.(*types.Future); ok && c.Builtin == "cancel" {
			return "vx_cancel(" + cs[0] + ")"
		}
		if recv == types.Float && c.Builtin == "toFixed" {
			return fmt.Sprintf("vx_float_fixed(%s, %s, %d)", cs[0], cs[1], line)
		}
		if recv == types.Bytes {
			return bytesMember(c, cs, g.info.Types[e], line)
		}
		if p, ok := recv.(*types.Pointer); ok {
			return pointerMember(c, p, cs, line)
		}
		if _, ok := recv.(*types.Handle); ok && c.Builtin == "close" {
			return "vx_res_close(" + cs[0] + ")"
		}
		if recv == types.Range {
			switch c.Builtin {
			case "contains":
				return fmt.Sprintf("vx_range_contains(%s, %s)", cs[0], cs[1])
			case "step":
				return fmt.Sprintf("vx_range_step(%s, %s, %d)", cs[0], cs[1], line)
			case "reversed":
				return "vx_range_reversed(" + cs[0] + ")"
			}
			return fmt.Sprintf("vx_range_list(%s, %d)", cs[0], line)
		}
		if s, ok := recv.(*types.Set); ok {
			return g.setCall(e, c, s, cs, line)
		}
		if m, ok := recv.(*types.Map); ok {
			k := g.temp()
			switch c.Builtin {
			case "contains":
				return fmt.Sprintf("({ %s = %s; vx_map_find(%s, &%s) != NULL; })", decl(m.Key, k), cs[1], cs[0], k)
			case "remove":
				r, v, o := g.temp(), g.temp(), g.optOf(e)
				return fmt.Sprintf("({ %s = %s; %s %s = {0}; %s; if (vx_map_remove(vx_map_mut(%s, %d), &%s, &%s)) %s = %s; %s; })",
					decl(m.Key, k), cs[1], ctype(o), r, decl(m.Value, v), cs[0], line, k, v, r, wrapOpt(o, v), r)
			case "copy":
				return "vx_map_copy(" + cs[0] + ")"
			case "freeze":
				return "vx_map_freeze(" + cs[0] + ")"
			case "clear":
				return fmt.Sprintf("vx_map_clear(vx_map_mut(%s, %d))", cs[0], line)
			}
			return g.mapMember(e, c, m, cs, line)
		}
		if l, ok := recv.(*types.List); ok {
			if s := g.listMember(e, c, l, cs, line); s != "" {
				return s
			}
			elem := ctype(l.Elem)
			switch c.Builtin {
			case "push":
				return push(l.Elem, fmt.Sprintf("vx_list_mut(%s, %d)", cs[0], line), cs[1])
			case "pop":
				x := g.temp()
				return fmt.Sprintf("({ %s; vx_list_pop(vx_list_mut(%s, %d), %d, &%s); %s; })", decl(l.Elem, x), cs[0], line, line, x, x)
			case "copy":
				return "vx_list_copy(" + cs[0] + ")"
			case "freeze":
				return fmt.Sprintf("vx_list_freeze_at(%s, %d)", cs[0], line)
			case "cast":
				if to := g.info.Types[e]; !types.Identical(to, l) {
					return g.convert(to, l, cs[0])
				}
				return "vx_list_copy(" + cs[0] + ")"
			case "filter", "map":
				list, f, i, x, out := g.temp(), g.temp(), g.temp(), g.temp(), g.temp()
				ft := g.info.Types[c.Args[0]].(*types.FuncType)
				call := fmt.Sprintf("((%s)%s.fn)(%s.env, %s)", fnPtrType(ft), f, f, x)
				resultElem := ft.Result
				body := fmt.Sprintf("if (%s) %s;", call, push(l.Elem, out, x))
				if c.Builtin == "map" {
					body = push(resultElem, out, call) + ";"
				} else {
					resultElem = l.Elem
				}
				// Like a for loop, it visits the elements there were at the
				// start.
				n := g.temp()
				capacity := "0"
				if c.Builtin == "map" {
					capacity = n
				}
				data, old := g.temp(), g.temp()
				return fmt.Sprintf("({ vx_list *%s = %s; vx_fn %s = %s; %s vx_list *%s = %s; "+
					"for (int64_t %s = 0; %s < %s; %s++) { %s = %s[%s]; %s } %s %s; })",
					list, cs[0], f, cs[1], shareList(list, elem, n, data, old), out, newList(resultElem, "0", capacity, "NULL"),
					i, i, n, i, decl(l.Elem, x), data, i, body, doneList(list, data, old), out)
			case "contains":
				list, v, i, found := g.temp(), g.temp(), g.temp(), g.temp()
				item := fmt.Sprintf("((%s*)%s->data)[%s]", elem, list, i)
				eq := g.eq(l.Elem, item, v)
				return fmt.Sprintf("({ vx_list *%s = %s; %s = %s; bool %s = false; "+
					"for (int64_t %s = 0; %s < %s->len; %s++) if (%s) { %s = true; break; } %s; })",
					list, cs[0], decl(l.Elem, v), cs[1], found, i, i, list, i, eq, found, found)
			}
		}
		switch c.Builtin {
		case "toBytes":
			return fmt.Sprintf("({ vx_str s = %s; vx_bytes_new(s.len, s.ptr); })", cs[0])
		case "upper", "lower", "capitalize", "reversed":
			return fmt.Sprintf("vx_str_%s(%s)", c.Builtin, cs[0])
		case "contains":
			return fmt.Sprintf("vx_str_contains(%s, %s)", cs[0], cs[1])
		case "count":
			return fmt.Sprintf("vx_str_count(%s, %s, %d)", cs[0], cs[1], line)
		case "split":
			limit := "0"
			if c.Args[1] != nil {
				limit = cs[2]
			}
			return fmt.Sprintf("vx_str_split(%s, %s, %s, %d)", cs[0], cs[1], limit, line)
		case "repeat":
			return fmt.Sprintf("vx_str_repeat(%s, %s, %d)", cs[0], cs[1], line)
		case "padStart", "padEnd":
			fill := `VX_LIT(" ")`
			if c.Args[1] != nil {
				fill = cs[2]
			}
			return fmt.Sprintf("vx_str_pad(%s, %s, %s, %t, %d)", cs[0], cs[1], fill, c.Builtin == "padStart", line)
		case "replace":
			return fmt.Sprintf("vx_str_replace(%s, %s, %s, %d)", cs[0], cs[1], cs[2], line)
		case "trim", "chars", "lines", "graphemes":
			return fmt.Sprintf("vx_str_%s(%s)", c.Builtin, cs[0])
		case "trimStart", "trimEnd", "startsWith", "endsWith":
			name := map[string]string{"trimStart": "trim_start", "trimEnd": "trim_end", "startsWith": "starts_with", "endsWith": "ends_with"}[c.Builtin]
			return fmt.Sprintf("vx_str_%s(%s)", name, strings.Join(cs, ", "))
		case "indexOf", "lastIndexOf":
			i, f := g.temp(), "vx_str_index_of"
			if c.Builtin == "lastIndexOf" {
				f = "vx_str_last_index_of"
			}
			return fmt.Sprintf("({ int64_t %s = %s(%s, %s); (%s){%s >= 0, %s}; })", i, f, cs[0], cs[1], ctype(g.info.Types[e]), i, i)
		case "substring":
			return fmt.Sprintf("vx_str_substring(%s, %s, %s, %d)", cs[0], cs[1], cs[2], line)
		}
		panic("codegen: unknown built-in member " + c.Builtin)
	})
}

// Returns [s] as a C string literal. Bytes outside printable ASCII use
// octal escapes, which never run into the following character.
func cQuote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '"' || c == '\\':
			b.WriteByte('\\')
			b.WriteByte(c)
		case c == '?':
			b.WriteString(`\?`)
		case c >= 0x20 && c < 0x7f:
			b.WriteByte(c)
		default:
			fmt.Fprintf(&b, "\\%03o", c)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// Generates a local function. When its body, or a closure, uses it, its
// box exists before the closure is made, so the body can call it.
func (g *gen) localFunc(s *ast.LocalFuncStmt) {
	v := g.info.Defs[s.Decl.Name]
	g.localNames[s.Lit] = s.Decl.Name.Name
	if !v.Boxed() {
		g.bindVar(v, g.expr(s.Lit))
		return
	}
	name := g.declare(v)
	g.line("%s = %s;", declPtr(v.Type, name), boxAlloc(v.Type))
	g.vals[v], g.boxes[v] = "(*"+name+")", name
	g.line("%s", heapStore(name, "*"+name, g.expr(s.Lit), false))
}

// Declares the local variable [v] with the C value [value], on the heap
// when closures share it.
func (g *gen) bindVar(v *types.Var, value string) {
	if v.Boxed() {
		name := g.declare(v)
		g.line("%s", g.boxDecl(v, name))
		if flat(v.Type) {
			g.line("*%s = %s;", name, value)
		} else {
			g.line("%s", heapStore(name, "*"+name, value, false))
		}
		g.vals[v], g.boxes[v] = "(*"+name+")", name
		return
	}
	g.line("%s = %s;", decl(v.Type, g.declare(v)), value)
}

// Returns C code for the values of the debug-only fields the constructor
// call [c] passes in debug builds; none in release builds.
func (g *gen) debugArgs(c *types.Call) []string {
	if !g.info.Debug {
		return nil
	}
	var out []string
	for _, a := range c.Debug {
		out = append(out, g.expr(a))
	}
	return out
}

// Returns C code for the defaults of the debug-only fields of [s], for a
// value made without a call, as when decoding; none in release builds.
func (g *gen) debugDefaults(s *types.Struct) []string {
	if !g.info.Debug {
		return nil
	}
	var out []string
	for _, f := range s.DebugFields {
		// Lines the value needs go inside it, since the caller may be
		// building code outside a function body.
		outer, ind := g.b, g.ind
		var b strings.Builder
		g.b, g.ind = &b, 0
		v := g.expr(f.Default)
		g.b, g.ind = outer, ind
		if pre := strings.TrimSpace(b.String()); pre != "" {
			v = fmt.Sprintf("({ %s %s; })", pre, v)
		}
		out = append(out, v)
	}
	return out
}
