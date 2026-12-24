// Package bind writes Vex declarations for the functions, types and
// constants of a C header, read from the syntax tree clang prints.
package bind

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/vex-language/vex-lang/compiler/format"
	"github.com/vex-language/vex-lang/compiler/lexer"
	"github.com/vex-language/vex-lang/compiler/types"
)

// What [Generate] binds.
type Options struct {
	// The header: a path, relative to [Dir] unless absolute, or a name the
	// C compiler finds on its include path, such as "sqlite3.h".
	Header string

	// The prefixes of the C names to bind, such as "sqlite3_". Without
	// any, everything the header itself declares is bound.
	Prefixes []string

	// Flags for the C compiler, such as -I and -D. Folders of -I are
	// relative to [Dir].
	Flags []string

	// The folder relative paths start from, usually the project's.
	Dir string

	// The release functions of extern types, by the C name of the type,
	// such as "sqlite3_close" for "sqlite3". The key "char" names the
	// function that frees the strings C hands over through `char **`
	// out-parameters, such as "sqlite3_free".
	Release map[string]string

	// The callbacks C may call from its own threads, bound as `async fn`:
	// a C function's name for all of its callbacks, or `function.param`
	// for one of them.
	Async []string
}

// The declarations [Generate] wrote.
type Result struct {
	// The Vex source, formatted.
	Source []byte

	// The files inside [Options.Dir] the declarations come from, relative
	// to it and with `/`: the header and the headers it includes.
	Inputs []string

	// How many declarations were written and how many C names were left
	// out.
	Bound, Skipped int

	// What was bound but needs a word, such as an enum value kept as its
	// bit pattern, one line each.
	Notes []string
}

// Returns the Vex declarations for the header [opts] names.
func Generate(opts Options) (*Result, error) {
	if opts.Dir == "" {
		opts.Dir = "."
	}
	dir, err := filepath.Abs(opts.Dir)
	if err != nil {
		return nil, err
	}
	include := "#include <" + opts.Header + ">\n"
	headerFile := ""
	path := opts.Header
	if !filepath.IsAbs(path) {
		path = filepath.Join(dir, filepath.FromSlash(path))
	}
	if info, err := os.Stat(path); err == nil && !info.IsDir() {
		headerFile = path
		include = "#include \"" + filepath.ToSlash(path) + "\"\n"
	}
	tmp, err := os.MkdirTemp("", "vex-bind-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	wrapper := filepath.Join(tmp, "vexbind.c")
	if err := os.WriteFile(wrapper, []byte(include), 0o644); err != nil {
		return nil, err
	}
	var flags []string
	for _, f := range opts.Flags {
		if d, ok := strings.CutPrefix(f, "-I"); ok && d != "" && !filepath.IsAbs(d) {
			f = "-I" + filepath.Join(dir, filepath.FromSlash(d))
		}
		flags = append(flags, f)
	}
	defs, files, err := macros(wrapper, flags)
	if err != nil {
		return nil, err
	}
	b := newBinder(opts.Prefixes)
	b.release = opts.Release
	for _, a := range opts.Async {
		b.async[a] = false
	}
	b.header = headerFile
	if b.header == "" {
		for _, f := range files {
			if s := filepath.ToSlash(f); s == opts.Header || strings.HasSuffix(s, "/"+opts.Header) {
				b.header = f
				break
			}
		}
	}

	// Each macro's type comes from a variable it initializes, one per line
	// from the second on, so the lines clang reports errors on name the
	// macros that aren't values.
	var probes strings.Builder
	probes.WriteString(include)
	var candidates []macro
	for _, m := range defs {
		if m.name == "" || !b.wanted(m.name, m.file) {
			continue
		}
		switch {
		case m.function:
			b.skip(m.name, "it is a macro with parameters")
			continue
		case m.body == "":
			b.skip(m.name, "it is a macro without a value")
			continue
		}
		fmt.Fprintf(&probes, "__auto_type vexbind_probe_%d = (%s);\n", len(candidates), m.name)
		candidates = append(candidates, m)
	}
	if err := os.WriteFile(wrapper, []byte(probes.String()), 0o644); err != nil {
		return nil, err
	}
	tree, bad, err := astDumpLines(wrapper, flags)
	if err != nil {
		return nil, err
	}
	b.collect(tree)
	b.macros = candidates
	b.badLines = bad
	src, err := b.generate(opts)
	if err != nil {
		return nil, err
	}
	for _, name := range sortedKeys(opts.Release) {
		switch {
		case b.released[name]:
		case name == "char":
			return nil, fmt.Errorf("the release function for char can't be used: no char ** out-parameter is bound")
		default:
			return nil, fmt.Errorf("the release function for %s can't be used: %s isn't bound as an extern type", name, name)
		}
	}
	for _, name := range opts.Async {
		if !b.async[name] {
			return nil, fmt.Errorf("--async %s: no bound function has a callback of that name", name)
		}
	}
	res := &Result{Bound: b.bound, Skipped: len(b.skipped), Notes: b.notes}
	for _, f := range files {
		if rel, ok := inside(dir, f); ok {
			res.Inputs = append(res.Inputs, rel)
		}
	}
	sort.Strings(res.Inputs)
	stampLine := "// vex-bind: " + stamp(opts, dir, res.Inputs)
	if len(res.Inputs) > 0 {
		stampLine += " " + strings.Join(res.Inputs, " ")
	}
	full := header(opts) + stampLine + "\n" + src
	out, err := format.Source([]byte(full))
	if err != nil {
		return nil, fmt.Errorf("the generated declarations don't format, which is a bug in vex bind: %v\n%s", err, full)
	}
	res.Source = out
	return res, nil
}

// Returns the comment the generated file starts with, naming the command
// that writes it.
func header(opts Options) string {
	cmd := "vex bind c " + opts.Header
	if len(opts.Prefixes) > 0 {
		cmd += " --prefix " + strings.Join(opts.Prefixes, ",")
	}
	for _, name := range sortedKeys(opts.Release) {
		cmd += " --release " + name + "=" + opts.Release[name]
	}
	for _, name := range opts.Async {
		cmd += " --async " + name
	}
	return "// Generated by `" + cmd + "`; do not edit.\n"
}

// Returns the keys of [m] in order.
func sortedKeys(m map[string]string) []string {
	var keys []string
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// Returns [file] relative to [dir] with `/`, when it is inside it.
func inside(dir, file string) (string, bool) {
	abs, err := filepath.Abs(file)
	if err != nil {
		return "", false
	}
	rel, err := filepath.Rel(dir, abs)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}

// Where a type is used: in a function's parameters or result, a field,
// a callback's parameters or result, or as an array element.
type context int

const (
	inParam context = iota
	inResult
	inField
	inCallbackParam
	inCallbackResult
	inArray
)

// How a C struct or union is bound.
type recordKind int

const (
	undecided recordKind = iota
	asHandle
	asStruct
)

// A C struct or union.
type record struct {
	tag     string
	name    string
	typedef string

	// The name of a typedef for a pointer to it, such as the `handle` of
	// `typedef struct impl *handle`.
	ptrTypedef string

	// For a struct or union without a name inside another: the struct that
	// holds it, and the name of its field.
	owner *record
	field string

	// The complete definition, or nil for a struct C only declares.
	def   *node
	file  string
	order int

	byValue, byPointer, fieldsMarked bool

	kind     recordKind
	vex      string
	err      string
	building bool
	done     bool
}

// Returns how [r] is named in messages: by its typedef, or as
// `struct name`.
func (r *record) describe() string {
	if r.typedef != "" || r.ptrTypedef != "" || r.name == "" {
		return r.cName()
	}
	return r.tag + " " + r.name
}

// Returns the C name of [r], as shown when one is printed.
func (r *record) cName() string {
	switch {
	case r.typedef != "":
		return r.typedef
	case r.ptrTypedef != "":
		return r.ptrTypedef
	case r.name != "":
		return r.name
	case r.owner != nil:
		return r.owner.cName() + "_" + r.field
	}
	return ""
}

// A C enum.
type enum struct {
	name    string
	typedef string
	def     *node
	file    string
	order   int

	vex  string
	raw  string
	zero string
	err  string
	done bool
}

// A typedef, by its name.
type typedef struct {
	qual string

	// The id of the struct, union or enum it names directly.
	tagID string
}

// An item of the generated file, kept in the order of its C declaration.
type item struct {
	order int
	text  string
}

// Turns the declarations of one header into Vex code.
type binder struct {
	prefixes []string
	header   string

	recordsByID   map[string]*record
	recordsByName map[string]*record
	enumsByID     map[string]*enum
	enumsByName   map[string]*enum
	typedefs      map[string]*typedef

	funcs      []*node
	vars       []*node
	anonConsts []*node
	probes     map[int]*node
	macros     []macro
	badLines   map[int]bool
	order      int

	// Vex names already given out.
	names map[string]bool

	// The release functions of extern types by C name, and those used.
	release  map[string]string
	released map[string]bool

	// The names [Options.Async] gives, and whether each was used.
	async map[string]bool

	// The functions that copy and release the strings C hands over, by
	// release function.
	takers map[string]string

	consts, handles, enums, structs, fns, helpers []item
	skipped                                       []string
	notes                                         []string
	bound                                         int
}

func newBinder(prefixes []string) *binder {
	return &binder{
		prefixes:      prefixes,
		recordsByID:   map[string]*record{},
		recordsByName: map[string]*record{},
		enumsByID:     map[string]*enum{},
		enumsByName:   map[string]*enum{},
		typedefs:      map[string]*typedef{},
		probes:        map[int]*node{},
		names:         map[string]bool{},
		released:      map[string]bool{},
		async:         map[string]bool{},
		takers:        map[string]string{},
	}
}

// Reports whether the C name [name], declared in [file], is to be bound.
func (b *binder) wanted(name, file string) bool {
	if name == "" || strings.HasPrefix(name, "__") {
		return false
	}
	if len(b.prefixes) > 0 {
		for _, p := range b.prefixes {
			if strings.HasPrefix(name, p) {
				return true
			}
		}
		return false
	}
	return b.header != "" && sameFile(file, b.header)
}

var statCache = map[string]os.FileInfo{}

// Reports whether paths [a] and [b] name the same file.
func sameFile(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	stat := func(p string) os.FileInfo {
		if info, ok := statCache[p]; ok {
			return info
		}
		info, _ := os.Stat(p)
		statCache[p] = info
		return info
	}
	ia, ib := stat(a), stat(b)
	return ia != nil && ib != nil && os.SameFile(ia, ib)
}

// Records a C name that isn't bound, and why.
func (b *binder) skip(name, why string) {
	b.skipped = append(b.skipped, name+": "+why)
}

// Gathers the declarations at the top of [tree].
func (b *binder) collect(tree *node) {
	for _, n := range tree.Inner {
		b.order++
		switch n.Kind {
		case "RecordDecl":
			b.addRecord(n, nil, "")
		case "EnumDecl":
			b.addEnum(n)
		case "TypedefDecl":
			b.addTypedef(n)
		case "FunctionDecl":
			b.funcs = append(b.funcs, n)
		case "VarDecl":
			if rest, ok := strings.CutPrefix(n.Name, "vexbind_probe_"); ok {
				i, _ := strconv.Atoi(rest)
				b.probes[i] = n
				continue
			}
			b.vars = append(b.vars, n)
		}
	}
}

// Adds struct or union [n], held in field [field] of [owner] when it has
// no name, and the structs inside it.
func (b *binder) addRecord(n *node, owner *record, field string) *record {
	var r *record
	if n.Name != "" {
		key := n.TagUsed + " " + n.Name
		r = b.recordsByName[key]
		if r == nil {
			r = &record{tag: n.TagUsed, name: n.Name, file: n.file, order: b.order}
			b.recordsByName[key] = r
		}
	} else {
		r = &record{tag: n.TagUsed, owner: owner, field: field, file: n.file, order: b.order}
	}
	b.recordsByID[n.ID] = r
	if n.CompleteDefinition && r.def == nil {
		r.def = n
		r.file = n.file
		for i, c := range n.Inner {
			switch c.Kind {
			case "RecordDecl":
				field := ""
				if i+1 < len(n.Inner) && n.Inner[i+1].Kind == "FieldDecl" {
					field = n.Inner[i+1].Name
				}
				b.addRecord(c, r, field)
			case "EnumDecl":
				b.addEnum(c)
			}
		}
	}
	return r
}

func (b *binder) addEnum(n *node) {
	var e *enum
	if n.Name != "" {
		e = b.enumsByName[n.Name]
		if e == nil {
			e = &enum{name: n.Name, file: n.file, order: b.order}
			b.enumsByName[n.Name] = e
		}
	} else {
		e = &enum{file: n.file, order: b.order}
	}
	b.enumsByID[n.ID] = e
	if len(n.Inner) > 0 && e.def == nil {
		e.def = n
		e.file = n.file
	}
}

func (b *binder) addTypedef(n *node) {
	if n.Type == nil || b.typedefs[n.Name] != nil {
		return
	}
	td := &typedef{qual: n.Type.QualType}
	b.typedefs[n.Name] = td
	if len(n.Inner) == 0 {
		return
	}
	t := n.Inner[0]
	if t.Kind == "ElaboratedType" && len(t.Inner) > 0 {
		if t.OwnedTagDecl != nil {
			td.tagID = t.OwnedTagDecl.ID
		}
		t = t.Inner[0]
	}
	if (t.Kind == "RecordType" || t.Kind == "EnumType") && t.Decl != nil {
		td.tagID = t.Decl.ID
	}
	if td.tagID != "" {
		if r := b.recordsByID[td.tagID]; r != nil && r.typedef == "" {
			r.typedef = n.Name
		}
		if e := b.enumsByID[td.tagID]; e != nil && e.typedef == "" {
			e.typedef = n.Name
		}
		return
	}
	// typedef struct impl *handle;
	if p := parseCType(td.qual); p.kind == cPointer && p.elem.kind == cTag && p.elem.name != "" {
		if r := b.recordsByName[p.elem.tag+" "+p.elem.name]; r != nil && r.ptrTypedef == "" {
			r.ptrTypedef = n.Name
		}
	}
}

// Standard C typedefs, bound as the sized number they always are.
var stdNumbers = map[string]string{
	"int8_t": "int8", "int16_t": "int16", "int32_t": "int32", "int64_t": "int64",
	"uint8_t": "uint8", "uint16_t": "uint16", "uint32_t": "uint32", "uint64_t": "uint64",
	"intptr_t": "int64", "uintptr_t": "uint64", "size_t": "uint64", "ssize_t": "int64",
	"ptrdiff_t": "int64", "intmax_t": "int64", "uintmax_t": "uint64",
}

// Typedefs for C's variable argument lists, which Vex can't pass.
var vaLists = map[string]bool{"va_list": true, "__builtin_va_list": true, "__gnuc_va_list": true, "__va_list": true}

// Returns [t] with typedefs replaced by what they name, except standard
// ones such as `int32_t`.
func (b *binder) resolve(t *ctype) *ctype {
	for range 64 {
		if t.kind != cName || stdNumbers[t.name] != "" || vaLists[t.name] {
			return t
		}
		td := b.typedefs[t.name]
		if td == nil {
			return &ctype{kind: cUnknown, text: t.name}
		}
		isConst := t.isConst
		if td.tagID != "" {
			if r := b.recordsByID[td.tagID]; r != nil {
				return &ctype{kind: cTag, tag: r.tag, id: td.tagID, isConst: isConst}
			}
			if _, ok := b.enumsByID[td.tagID]; ok {
				return &ctype{kind: cTag, tag: "enum", id: td.tagID, isConst: isConst}
			}
		}
		t = parseCType(td.qual)
		if isConst {
			c := *t
			c.isConst = true
			t = &c
		}
	}
	return &ctype{kind: cUnknown, text: t.name}
}

// Returns the struct or union of the tag type [t], or nil.
func (b *binder) recordOf(t *ctype) *record {
	if t.id != "" {
		return b.recordsByID[t.id]
	}
	return b.recordsByName[t.tag+" "+t.name]
}

// Returns the enum of the tag type [t], or nil.
func (b *binder) enumOf(t *ctype) *enum {
	if t.id != "" {
		return b.enumsByID[t.id]
	}
	return b.enumsByName[t.name]
}

// Returns the sized Vex number for the C number type [t], or "".
func (b *binder) number(t *ctype) string {
	switch t.kind {
	case cName:
		return stdNumbers[t.name]
	case cBuiltin:
		long, ulong := "int64", "uint64"
		if runtime.GOOS == "windows" {
			long, ulong = "int32", "uint32"
		}
		return map[string]string{
			"char": "int8", "signed char": "int8", "unsigned char": "uint8",
			"short": "int16", "unsigned short": "uint16", "int": "int32", "unsigned int": "uint32",
			"long": long, "unsigned long": ulong, "long long": "int64", "unsigned long long": "uint64",
			"float": "float32", "double": "float64",
		}[t.name]
	}
	return ""
}

// Returns how the sized number [n] is written: `int` and `float` for the
// 64-bit ones, which are the same C types, and the sized name otherwise.
func numberIn(n string, ctx context) (string, string) {
	switch n {
	case "int64":
		return "int", ""
	case "float64":
		return "float", ""
	}
	return n, ""
}

// Returns the Vex type for the C type [t] used in [ctx], or why there is
// none.
func (b *binder) vexType(t *ctype, ctx context) (string, string) {
	r := b.resolve(t)
	switch r.kind {
	case cBuiltin:
		switch {
		case r.name == "void" && (ctx == inResult || ctx == inCallbackResult):
			return "", ""
		case r.name == "_Bool":
			return "bool", ""
		}
		if n := b.number(r); n != "" {
			return numberIn(n, ctx)
		}
		return "", fmt.Sprintf("%s has no Vex type", r)
	case cName:
		if n := stdNumbers[r.name]; n != "" {
			return numberIn(n, ctx)
		}
		return "", "a va_list can't be passed from Vex"
	case cTag:
		if r.tag == "enum" {
			e := b.enumOf(r)
			if e == nil {
				return "", fmt.Sprintf("%s isn't defined", b.describe(r))
			}
			return b.enumType(e)
		}
		rec := b.recordOf(r)
		if rec == nil || rec.def == nil {
			return "", fmt.Sprintf("%s is only declared, so its layout is unknown", b.describe(r))
		}
		if b.decide(rec) != asStruct {
			return "", fmt.Sprintf("%s is used through pointers", rec.cName())
		}
		return b.structType(rec)
	case cPointer:
		return b.pointerType(r, ctx)
	case cArray:
		if ctx != inField && ctx != inArray {
			return b.pointerType(&ctype{kind: cPointer, elem: r.elem}, ctx)
		}
		if r.n < 0 {
			return "", "a flexible array member has no fixed size"
		}
		elem, why := b.vexType(r.elem, inArray)
		if why != "" {
			return "", why
		}
		return fmt.Sprintf("[%d of %s]", r.n, elem), ""
	case cFunc:
		return "", fmt.Sprintf("%s is a function type", r)
	}
	return "", fmt.Sprintf("the C type %q isn't understood", r.text)
}

// Returns how [r] is shown in messages.
func (b *binder) describe(r *ctype) string {
	if r.kind == cTag && r.id != "" {
		if rec := b.recordsByID[r.id]; rec != nil {
			return rec.describe()
		}
		if e := b.enumsByID[r.id]; e != nil {
			return "enum " + e.cName()
		}
	}
	return r.String()
}

// Returns the Vex type of the C pointer [p] in [ctx]. Pointers in results
// and fields are optional, since C may give NULL.
func (b *binder) pointerType(p *ctype, ctx context) (string, string) {
	opt := ""
	if ctx == inResult || ctx == inField || ctx == inArray {
		opt = "?"
	}
	e := b.resolve(p.elem)
	switch e.kind {
	case cBuiltin:
		switch e.name {
		case "char", "signed char":
			if e.isConst && (ctx == inParam || ctx == inResult || ctx == inCallbackParam) {
				// An input string, or one C keeps, copied into Vex.
				return "string", ""
			}
			return "Pointer<uint8>" + opt, ""
		case "void":
			return "Pointer<uint8>" + opt, ""
		case "_Bool":
			return "", "pointers to bool aren't supported"
		}
		if n := b.number(e); n != "" {
			return "Pointer<" + n + ">" + opt, ""
		}
		return "", fmt.Sprintf("%s has no Vex type", e)
	case cName:
		if n := stdNumbers[e.name]; n != "" {
			return "Pointer<" + n + ">" + opt, ""
		}
		return "", "a va_list can't be passed from Vex"
	case cTag:
		if e.tag == "enum" {
			en := b.enumOf(e)
			if en == nil {
				return "", fmt.Sprintf("%s isn't defined", b.describe(e))
			}
			if _, why := b.enumType(en); why != "" {
				return "", why
			}
			return "Pointer<" + en.raw + ">" + opt, ""
		}
		rec := b.recordOf(e)
		if rec == nil {
			return "", fmt.Sprintf("%s isn't declared", b.describe(e))
		}
		if b.decide(rec) == asStruct {
			if ctx == inField || ctx == inArray {
				return "Pointer<uint8>" + opt, ""
			}
			return "", fmt.Sprintf("it is a pointer to %s, which is bound as an extern struct; pointers to extern structs aren't supported yet", rec.describe())
		}
		if fn := b.releaseOf(rec); fn != "" {
			// Values Vex releases come from C only through results and
			// out-parameters.
			switch ctx {
			case inField, inArray:
				return "Pointer<uint8>" + opt, ""
			case inCallbackParam, inCallbackResult:
				return "", fmt.Sprintf("%s is released by %s, so callbacks can't pass it", rec.cName(), fn)
			}
		}
		return b.handleType(rec) + opt, ""
	case cPointer, cArray:
		if ctx == inField || ctx == inArray {
			return "Pointer<uint8>" + opt, ""
		}
		if inner := b.resolve(e.elem); ctx == inParam && e.kind == cPointer && inner.kind == cTag && inner.tag != "enum" {
			// An out-parameter such as sqlite3 **, which C fills in.
			if rec := b.recordOf(inner); rec != nil && b.decide(rec) == asHandle {
				return "Pointer<" + b.handleType(rec) + ">", ""
			}
		}
		if e.kind == cArray {
			return "", fmt.Sprintf("%s is a pointer to an array, which Vex can't pass", p)
		}
		inner, why := b.innerPointer(e)
		if why != "" {
			return "", why
		}
		return "Pointer<" + inner + ">" + opt, ""
	case cFunc:
		return "", "function pointers are bound only as callback parameters followed by a void * context"
	}
	return "", fmt.Sprintf("the C type %q isn't understood", e.String())
}

// Returns the Vex type of the C pointer [p] as the element of another
// pointer, such as the `Pointer<uint8>` of a `char **`, which reads as
// `Pointer<Pointer<uint8>>`, or why there is none.
func (b *binder) innerPointer(p *ctype) (string, string) {
	e := b.resolve(p.elem)
	switch e.kind {
	case cBuiltin:
		switch e.name {
		case "char", "signed char", "void":
			return "Pointer<uint8>", ""
		}
		if n := b.number(e); n != "" {
			return "Pointer<" + n + ">", ""
		}
	case cName:
		if n := stdNumbers[e.name]; n != "" {
			return "Pointer<" + n + ">", ""
		}
	case cTag:
		if e.tag == "enum" {
			en := b.enumOf(e)
			if en == nil {
				return "", fmt.Sprintf("%s isn't defined", b.describe(e))
			}
			if _, why := b.enumType(en); why != "" {
				return "", why
			}
			return "Pointer<" + en.raw + ">", ""
		}
		rec := b.recordOf(e)
		switch {
		case rec == nil:
			return "", fmt.Sprintf("%s isn't declared", b.describe(e))
		case b.decide(rec) == asStruct:
			return "", fmt.Sprintf("it points at pointers to %s, which is bound as an extern struct; pointers to extern structs aren't supported yet", rec.describe())
		case b.releaseOf(rec) != "":
			return "", fmt.Sprintf("it points at pointers to %s, which is released by %s, so it is reached only through a Pointer<%s> out-parameter", rec.cName(), b.releaseOf(rec), b.handleType(rec))
		}
		return "Pointer<" + b.handleType(rec) + ">", ""
	case cPointer:
		inner, why := b.innerPointer(e)
		if why != "" {
			return "", why
		}
		return "Pointer<" + inner + ">", ""
	}
	return "", fmt.Sprintf("%s has no Vex pointer type", p)
}

// Returns the C type a field of [t] has when it is a pointer that Vex
// holds as `Pointer<uint8>`, for a comment beside it, or "".
func (b *binder) opaquePointer(t *ctype) string {
	r := b.resolve(t)
	if r.kind != cPointer {
		return ""
	}
	e := b.resolve(r.elem)
	switch {
	case e.kind == cPointer || e.kind == cArray:
		return t.String()
	case e.kind == cTag && e.tag != "enum":
		if rec := b.recordOf(e); rec != nil && (b.decide(rec) == asStruct || b.releaseOf(rec) != "") {
			return rec.describe() + " *"
		}
	}
	return ""
}

// Marks the structs [t] uses: by value, or through a pointer.
func (b *binder) mark(t *ctype, byValue bool) {
	r := b.resolve(t)
	switch r.kind {
	case cTag:
		if r.tag == "enum" {
			return
		}
		rec := b.recordOf(r)
		if rec == nil {
			return
		}
		if !byValue {
			rec.byPointer = true
			return
		}
		rec.byValue = true
		b.markFields(rec)
	case cPointer:
		e := b.resolve(r.elem)
		if e.kind == cPointer {
			e = b.resolve(e.elem)
		}
		if e.kind == cTag {
			b.mark(e, false)
		}
	case cArray:
		b.mark(r.elem, byValue)
	}
}

// Marks the structs the fields of [rec] use.
func (b *binder) markFields(rec *record) {
	if rec.fieldsMarked || rec.def == nil {
		return
	}
	rec.fieldsMarked = true
	var unnamed *node
	for _, c := range rec.def.Inner {
		switch c.Kind {
		case "RecordDecl":
			if c.Name == "" {
				unnamed = c
			}
		case "FieldDecl":
			if c.Type != nil {
				b.mark(b.fieldType(c, unnamed), true)
			}
		}
	}
}

// Returns the type of field [f], linking a struct without a name to its
// declaration [unnamed] just before it.
func (b *binder) fieldType(f *node, unnamed *node) *ctype {
	t := parseCType(f.Type.QualType)
	base := t
	for base.kind == cArray {
		base = base.elem
	}
	if base.kind == cTag && base.name == "" && unnamed != nil {
		base.id = unnamed.ID
	}
	return t
}

// Returns how [rec] is bound: as an extern struct when C passes it by
// value or never uses it, and as an extern type when it is only declared
// or only reached through pointers.
func (b *binder) decide(rec *record) recordKind {
	if rec.kind != undecided {
		return rec.kind
	}
	switch {
	case rec.def == nil:
		rec.kind = asHandle
	case rec.byValue:
		rec.kind = asStruct
	case rec.byPointer:
		rec.kind = asHandle
	default:
		rec.kind = asStruct
	}
	return rec.kind
}

// Returns a Vex name for the C name [c] of a type, which no other
// declaration has.
func (b *binder) typeName(c string) string {
	name := upperCamel(c)
	if name == "" || lexer.IsKeyword(name) || types.IsBuiltinName(name) || name == "Pointer" || name == "Bytes" {
		name = "C" + name
	}
	base := name
	for i := 2; b.names[name]; i++ {
		name = base + strconv.Itoa(i)
	}
	b.names[name] = true
	return name
}

// Returns the Vex name of the extern type for [rec], declaring it.
func (b *binder) handleType(rec *record) string {
	if rec.vex != "" {
		return rec.vex
	}
	rec.vex = b.typeName(rec.cName())
	text := "pub extern type " + rec.vex
	if rec.vex != rec.cName() {
		text += " as " + strconv.Quote(rec.cName())
	}
	if fn := b.releaseOf(rec); fn != "" {
		text += " release " + strconv.Quote(fn)
	}
	b.handles = append(b.handles, item{rec.order, text})
	b.bound++
	return rec.vex
}

// Returns the release function [Options.Release] names for [rec], by any
// of its C names, or "".
func (b *binder) releaseOf(rec *record) string {
	for _, name := range []string{rec.cName(), rec.typedef, rec.ptrTypedef, rec.name} {
		if fn := b.release[name]; name != "" && fn != "" {
			b.released[name] = true
			return fn
		}
	}
	return ""
}

// Returns the Vex name of the extern struct or union for [rec], declaring
// it, or why it can't be one.
func (b *binder) structType(rec *record) (string, string) {
	if rec.err != "" {
		return "", rec.err
	}
	if rec.vex != "" {
		return rec.vex, ""
	}
	if rec.building {
		return "", fmt.Sprintf("%s holds itself", rec.describe())
	}
	rec.building = true
	defer func() { rec.building = false }()
	var lines []string
	var unnamed *node
	for _, c := range rec.def.Inner {
		switch c.Kind {
		case "RecordDecl":
			if c.Name == "" {
				unnamed = c
			}
			continue
		case "FieldDecl":
		default:
			continue
		}
		if c.Name == "" {
			rec.err = fmt.Sprintf("%s has a member without a name", rec.describe())
			return "", rec.err
		}
		ft := b.fieldType(c, unnamed)
		vt, why := b.vexType(ft, inField)
		if why != "" {
			rec.err = fmt.Sprintf("field '%s' of %s: %s", c.Name, rec.describe(), why)
			return "", rec.err
		}
		line := "pub " + fieldName(c.Name) + ": " + vt
		if c.IsBitfield {
			width, ok := bitWidth(c)
			if !ok {
				rec.err = fmt.Sprintf("field '%s' of %s is a bitfield without a width of 1 to 64 bits", c.Name, rec.describe())
				return "", rec.err
			}
			if strings.HasPrefix(vt, "[") || strings.HasSuffix(vt, "?") || !isBitfieldType(vt) {
				rec.err = fmt.Sprintf("field '%s' of %s is a bitfield of %s, which Vex can't hold", c.Name, rec.describe(), ft)
				return "", rec.err
			}
			line += " : " + strconv.Itoa(width)
		}
		if r := b.resolve(ft); r.kind == cTag && r.tag == "enum" && rec.tag != "union" {
			if e := b.enumOf(r); e != nil && e.zero != "" {
				line += " = ." + e.zero
			}
		}
		if c := b.opaquePointer(ft); c != "" {
			line += " // " + c
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		rec.err = fmt.Sprintf("%s has no fields", rec.describe())
		return "", rec.err
	}
	rec.vex = b.typeName(rec.cName())
	kw := "struct"
	if rec.tag == "union" {
		kw = "union"
	}
	text := "pub extern " + kw + " " + rec.vex + " {\n    " + strings.Join(lines, "\n    ") + "\n}"
	b.structs = append(b.structs, item{rec.order, text})
	b.bound++
	return rec.vex, ""
}

// Reports whether a bitfield can have the Vex type [vt].
func isBitfieldType(vt string) bool {
	switch vt {
	case "bool", "int", "int8", "int16", "int32", "uint8", "uint16", "uint32", "uint64":
		return true
	}
	return false
}

// Returns the width of bitfield [f], and false when clang gave none or
// one outside 1 to 64 bits.
func bitWidth(f *node) (int, bool) {
	v, _ := intValue(f)
	if v == nil {
		return 0, false
	}
	w := *v
	if w < 1 || w > 64 {
		return 0, false
	}
	return int(w), true
}

// Returns the first integer value clang computed for an expression inside
// [n], or nil, and whether it is an unsigned value above the largest
// int64 (see [exprValue]).
func intValue(n *node) (*int64, bool) {
	for _, c := range n.Inner {
		if v, big := exprValue(c); v != nil {
			return v, big
		}
	}
	return nil, false
}

// Returns the integer value of expression [n], or of the first expression
// inside it with one, or nil. An unsigned value above the largest int64,
// such as UINT64_MAX, is kept as the same 64 bits, and the second result
// is true: the caller binds it to an unsigned 64-bit type and says so.
func exprValue(n *node) (*int64, bool) {
	if len(n.Value) > 0 {
		s := strings.Trim(string(n.Value), `"`)
		if v, err := strconv.ParseInt(s, 10, 64); err == nil {
			return &v, false
		}
		if v, err := strconv.ParseUint(s, 10, 64); err == nil {
			// v is above the largest int64, so its top bit is set: the low
			// 63 bits plus that bit give the same 64 bits as an int64.
			i := int64(v&math.MaxInt64) | math.MinInt64
			return &i, true
		}
	}
	return intValue(n)
}

// Returns the C name of [e].
func (e *enum) cName() string {
	if e.typedef != "" {
		return e.typedef
	}
	return e.name
}

// Returns the Vex name of the extern enum for [e], declaring it, or why
// it can't be one.
func (b *binder) enumType(e *enum) (string, string) {
	if e.err != "" {
		return "", e.err
	}
	if e.done {
		return e.vex, ""
	}
	if e.def == nil {
		e.err = fmt.Sprintf("enum %s is only declared", e.cName())
		return "", e.err
	}
	type cs struct {
		name string
		val  int64
		big  bool // an unsigned value above the largest int64, kept as its 64 bits
	}
	var cases []cs
	var next int64
	nextBig := false
	for _, c := range e.def.Inner {
		if c.Kind != "EnumConstantDecl" {
			continue
		}
		// A value C counts on from a big one is big too, unless it wrapped
		// to 0.
		v, big := next, nextBig
		if iv, isBig := intValue(c); iv != nil {
			v, big = *iv, isBig
		}
		cases = append(cases, cs{c.Name, v, big})
		next = v + 1
		nextBig = big && next != 0
	}
	if len(cases) == 0 {
		e.err = fmt.Sprintf("enum %s has no cases", e.cName())
		return "", e.err
	}
	e.raw = "int32"
	if e.def.FixedUnderlying != nil {
		n := b.number(b.resolve(parseCType(e.def.FixedUnderlying.QualType)))
		if n == "" || strings.HasPrefix(n, "float") {
			e.err = fmt.Sprintf("enum %s has the underlying type %s", e.cName(), e.def.FixedUnderlying.QualType)
			return "", e.err
		}
		e.raw = n
	} else if slices.ContainsFunc(cases, func(c cs) bool { return c.big }) {
		// C gives an enum with a value above the largest int64 an
		// unsigned 64-bit type.
		e.raw = "uint64"
	} else {
		lo, hi := cases[0].val, cases[0].val
		for _, c := range cases {
			lo, hi = min(lo, c.val), max(hi, c.val)
		}
		switch {
		case lo >= -1<<31 && hi < 1<<31:
		case lo >= 0 && hi < 1<<32:
			e.raw = "uint32"
		default:
			e.raw = "int64"
		}
	}
	var names []string
	for _, c := range cases {
		names = append(names, c.name)
	}
	vexNames := caseNames(names)
	var lines []string
	seen := map[int64]string{}
	for i, c := range cases {
		if prev, ok := seen[c.val]; ok {
			b.skip(c.name, fmt.Sprintf("it has the value of %s, and the cases of an extern enum need their own values", prev))
			continue
		}
		if c.val == math.MinInt64 {
			// The smallest int64, or 2^63 unsigned with the same bits: its
			// negation overflows, so no Vex literal writes it.
			b.skip(c.name, "its value, -9223372036854775808 (9223372036854775808 unsigned), has the bits of the smallest int64, which no Vex literal can write")
			continue
		}
		seen[c.val] = c.name
		line := vexNames[i] + " = " + strconv.FormatInt(c.val, 10)
		if c.big {
			// Vex literals stop at the largest int64, so the case holds the
			// same 64 bits as the C value, written as a negative number.
			cv := strconv.FormatUint(uint64(c.val), 10)
			line += " // " + cv + " in C: the same 64 bits"
			b.notes = append(b.notes, fmt.Sprintf("%s: the value %s is above the largest int64, so the case holds the same 64 bits as %d", c.name, cv, c.val))
		}
		lines = append(lines, line)
		if c.val == 0 {
			e.zero = vexNames[i]
		}
	}
	e.vex = b.typeName(e.cName())
	if e.cName() == "" {
		e.vex = b.typeName("Enum")
	}
	raw := ""
	switch e.raw {
	case "int32":
	case "int64":
		raw = ": int"
	default:
		raw = ": " + e.raw
	}
	text := "pub extern enum " + e.vex + raw + " {\n    " + strings.Join(lines, "\n    ") + "\n}"
	b.enums = append(b.enums, item{e.order, text})
	b.bound++
	e.done = true
	return e.vex, ""
}

// Returns the Vex names of the C enum cases [names]: without the prefix
// they share and in lowerCamelCase, so `MODE_READ_WRITE` becomes
// `readWrite`.
func caseNames(names []string) []string {
	cuts := []int{0}
	if len(names) > 1 {
		prefix := names[0]
		for _, n := range names[1:] {
			for !strings.HasPrefix(n, prefix) {
				prefix = prefix[:len(prefix)-1]
			}
		}
		for i := 0; i < len(prefix); i++ {
			if prefix[i] == '_' {
				cuts = append(cuts, i+1)
			}
		}
	}
	for k := len(cuts) - 1; k >= 0; k-- {
		out := make([]string, len(names))
		seen := map[string]bool{}
		ok := true
		for i, n := range names {
			out[i] = lowerCamel(n[cuts[k]:])
			if out[i] == "" || out[i][0] >= '0' && out[i][0] <= '9' || seen[out[i]] {
				ok = false
				break
			}
			seen[out[i]] = true
			if lexer.IsKeyword(out[i]) {
				out[i] += "_"
			}
		}
		if ok {
			return out
		}
	}
	return names
}

// Returns [s] split at underscores and joined in UpperCamelCase, such as
// `GeomPoint` for `geom_point`. Words in capitals keep them.
func upperCamel(s string) string {
	var out strings.Builder
	for _, part := range strings.Split(s, "_") {
		if part == "" {
			continue
		}
		out.WriteString(strings.ToUpper(part[:1]) + part[1:])
	}
	return out.String()
}

// Returns [s] in lowerCamelCase: words in capitals are lowered, so
// `READ_WRITE` becomes `readWrite`.
func lowerCamel(s string) string {
	var out strings.Builder
	for _, part := range strings.Split(s, "_") {
		if part == "" {
			continue
		}
		if strings.ToUpper(part) == part {
			part = strings.ToLower(part)
		}
		if out.Len() == 0 {
			part = strings.ToLower(part[:1]) + part[1:]
		} else {
			part = strings.ToUpper(part[:1]) + part[1:]
		}
		out.WriteString(part)
	}
	return out.String()
}

// Returns the Vex name for the field or parameter [c]: its C name, with
// `_` added to a Vex keyword or built-in type name.
func fieldName(c string) string {
	if lexer.IsKeyword(c) || types.IsBuiltinTypeName(c) {
		return c + "_"
	}
	return c
}

// Returns the Vex name for the function or constant [c] and the `as`
// clause that keeps its C name, when the two differ.
func (b *binder) valueName(c string) (string, string) {
	name := c
	if lexer.IsKeyword(c) || types.IsBuiltinName(c) || strings.HasPrefix(c, "vx_") {
		name = c + "_"
	}
	base := name
	for i := 2; b.names[name] && name != c; i++ {
		name = base + strconv.Itoa(i)
	}
	b.names[name] = true
	if name == c {
		return name, ""
	}
	return name, " as " + strconv.Quote(c)
}

// Writes the declarations as Vex code.
func (b *binder) generate(opts Options) (string, error) {
	// Functions and constants keep their C names, so types are named
	// around them.
	for _, f := range b.funcs {
		if b.wanted(f.Name, f.file) {
			b.names[f.Name] = true
		}
	}
	for _, f := range b.funcs {
		if b.wanted(f.Name, f.file) && f.Type != nil {
			ft := parseCType(f.Type.QualType)
			if ft.kind == cFunc {
				b.mark(ft.elem, true)
				for _, p := range ft.params {
					b.mark(p, true)
				}
			}
		}
	}
	var roots []*record
	for _, r := range b.recordsByID {
		if !contains(roots, r) && (b.wanted(r.name, r.file) || b.wanted(r.typedef, r.file) || b.wanted(r.ptrTypedef, r.file)) && r.owner == nil {
			roots = append(roots, r)
		}
	}
	sort.Slice(roots, func(i, j int) bool { return roots[i].order < roots[j].order })
	for _, r := range roots {
		if r.def != nil && !r.byPointer {
			b.markFields(r)
		}
	}

	b.constants()
	for _, r := range roots {
		if b.decide(r) == asHandle {
			b.handleType(r)
		} else if _, why := b.structType(r); why != "" {
			b.skip(r.cName(), why)
		}
	}
	var enums []*enum
	for _, e := range b.enumsByID {
		if e.cName() != "" && !containsEnum(enums, e) && (b.wanted(e.name, e.file) || b.wanted(e.typedef, e.file)) {
			enums = append(enums, e)
		}
	}
	sort.Slice(enums, func(i, j int) bool { return enums[i].order < enums[j].order })
	for _, e := range enums {
		if _, why := b.enumType(e); why != "" {
			b.skip(e.cName(), why)
		}
	}
	seen := map[string]bool{}
	for i, f := range b.funcs {
		if !b.wanted(f.Name, f.file) || seen[f.Name] {
			continue
		}
		seen[f.Name] = true
		if text, why := b.function(f); why != "" {
			b.skip(f.Name, why)
		} else {
			b.fns = append(b.fns, item{i, text})
			b.bound++
		}
	}

	var out strings.Builder
	section := func(items []item, gap bool) {
		if len(items) == 0 {
			return
		}
		// Structs inside another share its order, so their text decides.
		sort.SliceStable(items, func(i, j int) bool {
			if items[i].order != items[j].order {
				return items[i].order < items[j].order
			}
			return items[i].text < items[j].text
		})
		out.WriteString("\n")
		for i, it := range items {
			// A wrapper of several lines stands apart from the lines
			// around it.
			if i > 0 && (gap || strings.Contains(it.text, "\n") || strings.Contains(items[i-1].text, "\n")) {
				out.WriteString("\n")
			}
			out.WriteString(it.text + "\n")
		}
	}
	section(b.consts, false)
	section(b.handles, false)
	section(b.enums, true)
	section(b.structs, true)
	section(b.fns, false)
	section(b.helpers, true)
	if len(b.skipped) > 0 {
		out.WriteString("\n// Not bound:\n")
		for _, s := range b.skipped {
			out.WriteString("// " + strings.ReplaceAll(s, "\n", " ") + "\n")
		}
	}
	return out.String(), nil
}

func contains(list []*record, r *record) bool {
	for _, x := range list {
		if x == r {
			return true
		}
	}
	return false
}

func containsEnum(list []*enum, e *enum) bool {
	for _, x := range list {
		if x == e {
			return true
		}
	}
	return false
}

// Binds the macros, the constants of enums without a name, and constant
// variables as extern constants.
func (b *binder) constants() {
	for i, m := range b.macros {
		p := b.probes[i]
		if p == nil || p.IsInvalid || b.badLines[i+2] || p.Type == nil {
			b.skip(m.name, "its value isn't a C constant")
			continue
		}
		t := b.resolve(parseCType(p.Type.QualType))
		vt := ""
		switch {
		case t.kind == cPointer && t.elem.kind == cBuiltin && (t.elem.name == "char" || t.elem.name == "signed char"):
			vt = "string"
		case t.kind == cTag && t.tag == "enum":
			vt = "int"
		case t.kind == cBuiltin && t.name == "_Bool":
			vt = "bool"
		default:
			switch n := b.number(t); {
			case n == "float32" || n == "float64":
				vt = "float"
			case n == "uint64":
				vt = "uint64"
			case n != "":
				vt = "int"
			}
		}
		if vt == "" {
			b.skip(m.name, fmt.Sprintf("its value is a %s", t))
			continue
		}
		b.constant(m.name, vt, i)
	}
	for _, e := range b.enumsByID {
		if e.cName() != "" || e.def == nil {
			continue
		}
		for _, c := range e.def.Inner {
			if c.Kind == "EnumConstantDecl" && b.wanted(c.Name, e.file) {
				b.constant(c.Name, "int", len(b.macros)+e.order)
			}
		}
	}
	for _, v := range b.vars {
		if !b.wanted(v.Name, v.file) || v.Type == nil {
			continue
		}
		t := b.resolve(parseCType(v.Type.QualType))
		n := b.number(t)
		if !t.isConst || n == "" && !(t.kind == cBuiltin && t.name == "_Bool") {
			b.skip(v.Name, "global variables are bound only when they are constant numbers")
			continue
		}
		vt, _ := numberIn(n, inField)
		if n == "" {
			vt = "bool"
		}
		b.constant(v.Name, vt, len(b.macros)+b.order)
	}
}

// Declares the extern constant [c] of Vex type [vt].
func (b *binder) constant(c, vt string, order int) {
	name, as := b.valueName(c)
	b.consts = append(b.consts, item{order, "pub extern const " + name + ": " + vt + as})
	b.bound++
}

// How a `char **` parameter of a C function is bound.
type stringsUse int

const (
	notStrings stringsUse = iota
	// An array of strings C reads, `[string]`.
	stringsIn
	// A string C stores, returned by a wrapper.
	stringOut
)

// Returns the extern fn declaring C function [f], or why there is none.
// A function with string out-parameters, or whose string array has a
// count beside it, gets a wrapper that returns the strings and passes the
// count, with the extern fn kept private under another name.
func (b *binder) function(f *node) (string, string) {
	if f.StorageClass == "static" || f.Inline {
		return "", "it is a static or inline function, so there is no symbol to link"
	}
	if f.Type == nil {
		return "", "its type is missing"
	}
	ft := parseCType(f.Type.QualType)
	if ft.kind != cFunc {
		return "", fmt.Sprintf("the C type %q isn't understood", f.Type.QualType)
	}
	var cnames []string
	for _, c := range f.Inner {
		if c.Kind == "ParmVarDecl" {
			cnames = append(cnames, c.Name)
		}
	}
	used := map[string]bool{}
	names := make([]string, len(ft.params))
	for i := range ft.params {
		n := ""
		if i < len(cnames) {
			n = cnames[i]
		}
		if n == "" || used[fieldName(n)] {
			n = "p" + strconv.Itoa(i+1)
		}
		n = fieldName(n)
		used[n] = true
		names[i] = n
	}

	// String arrays, their counts and string out-parameters.
	uses := make([]stringsUse, len(ft.params))
	owned := make([]bool, len(ft.params))
	countOf := map[int]int{}
	counts := map[int]bool{}
	for i, p := range ft.params {
		mid := b.stringPointer(p)
		if mid == nil {
			continue
		}
		raw := ""
		if i < len(cnames) {
			raw = cnames[i]
		}
		if mid.isConst {
			// char *const *: C can't store through it.
			uses[i] = stringsIn
			continue
		}
		if n := b.countBeside(ft.params, cnames, i, counts); n >= 0 {
			uses[i] = stringsIn
			countOf[i] = n
			counts[n] = true
			continue
		}
		if listName(raw) {
			uses[i] = stringsIn
			continue
		}
		if freeName(f.Name) {
			// A function such as sqlite3_free_table takes back what C
			// gave, through a Pointer<Pointer<uint8>>.
			continue
		}
		uses[i] = stringOut
		owned[i] = !b.resolve(mid.elem).isConst
	}

	var params, wparams, args, outs []string
	wrap := false
	for i := 0; i < len(ft.params); i++ {
		p := ft.params[i]
		name := names[i]
		if r := b.resolve(p); r.kind == cPointer && b.resolve(r.elem).kind == cFunc {
			async := b.isAsync(f.Name, name)
			cb, why := b.callback(b.resolve(r.elem), ft.params[i+1:], async)
			if why != "" {
				return "", fmt.Sprintf("parameter '%s': %s", name, why)
			}
			params = append(params, name+": "+cb)
			wparams = append(wparams, name+": "+widen(cb))
			args = append(args, name)
			i++
			continue
		}
		switch {
		case uses[i] == stringsIn:
			params = append(params, name+": [string]")
			wparams = append(wparams, name+": [string]")
			args = append(args, name)
			continue
		case uses[i] == stringOut:
			params = append(params, name+": Pointer<Pointer<uint8>>")
			args = append(args, name)
			outs = append(outs, name)
			wrap = true
			continue
		}
		vt, why := b.vexType(p, inParam)
		if why != "" {
			return "", fmt.Sprintf("parameter '%s': %s", name, why)
		}
		params = append(params, name+": "+vt)
		if counts[i] {
			for arr, n := range countOf {
				if n == i {
					args = append(args, names[arr]+".len")
				}
			}
			wrap = true
			continue
		}
		wparams = append(wparams, name+": "+widen(vt))
		args = append(args, name)
	}
	if ft.variadic {
		if len(params) == 0 {
			return "", "it takes '...' without a parameter before it"
		}
		if wrap {
			return "", "it takes '...', so it can't be wrapped to return its string out-parameters or pass its count"
		}
		params = append(params, "...")
	}
	res, why := b.vexType(ft.elem, inResult)
	if why != "" {
		return "", "its result: " + why
	}
	name, as := b.valueName(f.Name)
	if !wrap {
		text := "pub extern fn " + name + "(" + strings.Join(params, ", ") + ")"
		if res != "" {
			text += " -> " + res
		}
		return text + as, ""
	}

	raw := b.freshName("c_" + f.Name)
	text := "extern fn " + raw + "(" + strings.Join(params, ", ") + ")"
	if res != "" {
		text += " -> " + res
	}
	text += " as " + strconv.Quote(f.Name) + "\n"
	result := ""
	var fields, values []string
	for i, n := range names {
		if uses[i] != stringOut {
			continue
		}
		fields = append(fields, "string? "+n)
		v := n + "[0]?.copyString()"
		if fn := b.release["char"]; owned[i] && fn != "" {
			b.released["char"] = true
			v = b.taker(fn) + "(" + n + "[0])"
		}
		values = append(values, v)
	}
	switch {
	case len(outs) == 0:
		result = widen(res)
	case res == "" && len(outs) == 1:
		result = "string?"
	case res == "":
		result = "({" + strings.Join(fields, ", ") + "})"
	default:
		result = "(" + widen(res) + ", {" + strings.Join(fields, ", ") + "})"
	}
	text += "pub fn " + name + "(" + strings.Join(wparams, ", ") + ")"
	if result != "" {
		text += " -> " + result
	}
	text += " {\n"
	for _, o := range outs {
		text += "    let " + o + " = Pointer<Pointer<uint8>>(count: 1)\n"
		text += "    defer { " + o + ".free() }\n"
	}
	call := raw + "(" + strings.Join(args, ", ") + ")"
	r := "r"
	for used[r] {
		r += "_"
	}
	switch {
	case len(outs) == 0 && res == "":
		text += "    " + call + "\n"
	case len(outs) == 0:
		text += "    return " + call + "\n"
	case res == "":
		text += "    " + call + "\n"
	default:
		text += "    let " + r + " = " + call + "\n"
	}
	var named []string
	for i, o := range outs {
		named = append(named, o+": "+values[i])
	}
	switch {
	case len(outs) == 0:
	case res == "" && len(outs) == 1:
		text += "    return " + values[0] + "\n"
	case res == "":
		text += "    return (" + strings.Join(named, ", ") + ")\n"
	default:
		text += "    return (" + r + ", " + strings.Join(named, ", ") + ")\n"
	}
	return text + "}", ""
}

// Returns the pointer to `char` that [t] points at when it is a `char **`
// or `const char **`, or nil.
func (b *binder) stringPointer(t *ctype) *ctype {
	r := b.resolve(t)
	if r.kind != cPointer {
		return nil
	}
	mid := b.resolve(r.elem)
	if mid.kind != cPointer {
		return nil
	}
	if c := b.resolve(mid.elem); c.kind != cBuiltin || c.name != "char" && c.name != "signed char" {
		return nil
	}
	return mid
}

// Returns the index of the integer parameter beside parameter [i] of
// [params], named like a count, such as `argc`, `n` or `nParam`, or -1.
func (b *binder) countBeside(params []*ctype, names []string, i int, taken map[int]bool) int {
	for _, j := range []int{i - 1, i + 1} {
		if j < 0 || j >= len(params) || j >= len(names) || taken[j] || !countName(names[j]) {
			continue
		}
		if n := b.number(b.resolve(params[j])); n != "" && !strings.HasPrefix(n, "float") {
			return j
		}
	}
	return -1
}

// Reports whether a C parameter named [n] looks like the count of the
// array beside it.
func countName(n string) bool {
	l := strings.ToLower(n)
	switch l {
	case "n", "argc", "count", "len", "length", "size", "num", "nargs", "nitems":
		return true
	}
	if len(n) > 1 && n[0] == 'n' && (n[1] == '_' || n[1] >= 'A' && n[1] <= 'Z') {
		return true
	}
	for _, s := range []string{"count", "len", "length", "num"} {
		if strings.HasSuffix(l, s) {
			return true
		}
	}
	return strings.HasPrefix(l, "num")
}

// Reports whether a `char **` parameter named [n] looks like an array of
// strings rather than an out-parameter: `argv`, `names`, `azParam`.
func listName(n string) bool {
	if len(n) > 2 && strings.HasPrefix(n, "az") && n[2] >= 'A' && n[2] <= 'Z' {
		return true
	}
	l := strings.ToLower(n)
	for _, w := range []string{"argv", "args", "list", "array", "strv", "items", "names", "strings", "values", "keys", "paths", "lines", "words", "options", "envp"} {
		if strings.HasSuffix(l, w) {
			return true
		}
	}
	return false
}

// Reports whether the C function [fn] looks like one that frees what it
// is given, such as `sqlite3_free_table`.
func freeName(fn string) bool {
	l := strings.ToLower(fn)
	for _, w := range []string{"free", "release", "destroy", "dispose", "delete"} {
		if strings.Contains(l, w) {
			return true
		}
	}
	return false
}

// Reports whether callback parameter [param] of C function [fn] is bound
// as an `async fn`, marking the name [Options.Async] gave for it used.
func (b *binder) isAsync(fn, param string) bool {
	for _, key := range []string{fn + "." + param, fn} {
		if _, ok := b.async[key]; ok {
			b.async[key] = true
			return true
		}
	}
	return false
}

// Returns a Vex name for a declaration of the file's own, starting with
// [base], which no other declaration has.
func (b *binder) freshName(base string) string {
	name := base
	for i := 2; b.names[name]; i++ {
		name = base + strconv.Itoa(i)
	}
	b.names[name] = true
	return name
}

// Returns the name of the function that copies a C string a wrapper got
// through an out-parameter and frees it with C function [fn], declaring
// it.
func (b *binder) taker(fn string) string {
	if t := b.takers[fn]; t != "" {
		return t
	}
	release := b.freshName("release_" + fn)
	t := b.freshName("take_" + fn)
	b.takers[fn] = t
	text := "extern fn " + release + "(p: Pointer<uint8>) as " + strconv.Quote(fn) + "\n\n" +
		"/// Returns a copy of the C string [p], which it frees with `" + fn + "`.\n" +
		"fn " + t + "(p: Pointer<uint8>?) -> string? {\n" +
		"    guard let s = p else { return nil }\n" +
		"    defer { " + release + "(s) }\n" +
		"    return s.copyString()\n" +
		"}"
	b.helpers = append(b.helpers, item{len(b.helpers), text})
	return t
}

// The sized numbers, which Vex code outside extern signatures writes as
// `int` and `float`.
var widened = map[string]string{
	"int8": "int", "int16": "int", "int32": "int", "int64": "int",
	"uint8": "int", "uint16": "int", "uint32": "int", "uint64": "int",
	"float32": "float", "float64": "float",
}

// Returns the Vex type [t] of an extern signature as a Vex function takes
// it: sized numbers become `int` and `float`, except the element types of
// pointers.
func widen(t string) string {
	var out strings.Builder
	depth := 0
	isWord := func(c byte) bool {
		return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
	}
	for i := 0; i < len(t); {
		switch {
		case strings.HasPrefix(t[i:], "Pointer<"):
			depth++
			out.WriteString("Pointer<")
			i += len("Pointer<")
		case t[i] == '>' && depth > 0 && (i == 0 || t[i-1] != '-'):
			depth--
			out.WriteByte('>')
			i++
		case isWord(t[i]):
			j := i
			for j < len(t) && isWord(t[j]) {
				j++
			}
			w := t[i:j]
			if n := widened[w]; n != "" && depth == 0 {
				w = n
			}
			out.WriteString(w)
			i = j
		default:
			out.WriteByte(t[i])
			i++
		}
	}
	return out.String()
}

// Returns the Vex function type for the C callback [fn], whose context is
// the first of [rest], or why there is none. C calls a Vex callback with
// its `void *` context first. An [async] callback, which C may call from
// any thread, is an `async fn` and returns nothing.
func (b *binder) callback(fn *ctype, rest []*ctype, async bool) (string, string) {
	isVoidPtr := func(t *ctype) bool {
		r := b.resolve(t)
		if r.kind != cPointer {
			return false
		}
		e := b.resolve(r.elem)
		return e.kind == cBuiltin && e.name == "void"
	}
	if len(rest) == 0 || !isVoidPtr(rest[0]) {
		return "", "a callback must be followed by its void * context parameter"
	}
	if len(fn.params) == 0 || !isVoidPtr(fn.params[0]) {
		return "", "a callback must take its void * context first"
	}
	if fn.variadic {
		return "", "callbacks can't take '...'"
	}
	var ps []string
	for i := 1; i < len(fn.params); i++ {
		p := fn.params[i]
		if i+1 < len(fn.params) && b.bytesPair(p, fn.params[i+1]) {
			ps = append(ps, "Bytes")
			i++
			continue
		}
		vt, why := b.vexType(p, inCallbackParam)
		if why != "" {
			return "", why
		}
		ps = append(ps, vt)
	}
	res, why := b.vexType(fn.elem, inCallbackResult)
	if why != "" {
		return "", why
	}
	if res == "string" {
		return "", "callbacks can't return strings"
	}
	text := "fn(" + strings.Join(ps, ", ") + ")"
	if async {
		if res != "" {
			return "", fmt.Sprintf("it is called from other threads, but returns %s, and C gets nothing back from those calls", fn.elem)
		}
		return "async " + text, ""
	}
	if res != "" {
		text += " -> " + res
	}
	return text, ""
}

// Reports whether the callback parameters [ptr] and [n] are bytes and
// their count, `const void *` or `const uint8_t *` followed by a 64-bit
// integer such as `size_t`, which a callback takes as `Bytes`.
func (b *binder) bytesPair(ptr, n *ctype) bool {
	p := b.resolve(ptr)
	if p.kind != cPointer {
		return false
	}
	e := b.resolve(p.elem)
	if !e.isConst || e.kind != cBuiltin && !(e.kind == cName && e.name == "uint8_t") {
		return false
	}
	if e.kind == cBuiltin && e.name != "void" && e.name != "unsigned char" {
		return false
	}
	switch b.number(b.resolve(n)) {
	case "int64", "uint64":
		return true
	}
	return false
}
