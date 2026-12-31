package bind

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/vex-language/vex-lang/compiler/cc"
	"github.com/vex-language/vex-lang/compiler/codegen"
	"github.com/vex-language/vex-lang/compiler/diag"
	"github.com/vex-language/vex-lang/compiler/modules"
	"github.com/vex-language/vex-lang/compiler/types"
)

// Skips the test unless the C compiler is clang and prints syntax trees
// as JSON.
func needClang(t *testing.T) {
	t.Helper()
	if err := Available(); err != nil {
		t.Skip(err)
	}
}

// Binds the header [src] with [prefixes] and returns the Vex code, after
// checking that it compiles.
func bindHeader(t *testing.T, src string, prefixes ...string) string {
	t.Helper()
	return bindWith(t, src, Options{Prefixes: prefixes})
}

// Like [bindHeader], with the options [opts].
func bindWith(t *testing.T, src string, opts Options) string {
	t.Helper()
	needClang(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "lib.h"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	opts.Header, opts.Dir = "lib.h", dir
	res, err := Generate(opts)
	if err != nil {
		t.Fatal(err)
	}
	out := string(res.Source)
	fsys := fstest.MapFS{
		"app/package.toml": {Data: []byte("[package]\nname = \"app\"\n")},
		"app/lib.vx":       {Data: res.Source},
		"app/main.vx":      {Data: []byte("fn main() {}\n")},
	}
	prog, err := modules.LoadFS(fsys, "app", "app", true)
	if err != nil {
		t.Fatalf("load: %v\n%s", err, out)
	}
	if _, err := types.CheckProgram(prog); err != nil {
		var list diag.List
		errors.As(err, &list)
		t.Fatalf("the generated code doesn't compile: %v\n%s", err, out)
	}
	return out
}

// Reports each line of [want] that [got] lacks.
func expectLines(t *testing.T, got string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(got, w+"\n") {
			t.Errorf("missing %q in:\n%s", w, got)
		}
	}
}

func TestFunctions(t *testing.T) {
	out := bindHeader(t, `
#include <stdint.h>
#include <stddef.h>
#include <stdbool.h>
int lib_add(int a, int b);
int64_t lib_big(uint8_t small, unsigned long long wide, size_t n);
double lib_scale(float f, double d);
bool lib_ok(void);
void lib_reset();
int lib_log(const char *format, ...);
int lib_match(int match, int type);
int lib_read(int input, int str, int string, int Error);
void print(int x);
long double lib_precise(void);
static inline int lib_twice(int x) { return 2 * x; }
int other(int x);
`, "lib_", "print")
	expectLines(t, out,
		"pub extern fn lib_add(a: int32, b: int32) -> int32",
		"pub extern fn lib_big(small: uint8, wide: uint64, n: uint64) -> int",
		"pub extern fn lib_scale(f: float32, d: float) -> float",
		"pub extern fn lib_ok() -> bool",
		"pub extern fn lib_reset()",
		"pub extern fn lib_log(format: string, ...) -> int32",
		"pub extern fn lib_match(match_: int32, type: int32) -> int32",
		"pub extern fn lib_read(input: int32, str: int32, string_: int32, Error_: int32) -> int32",
		`pub extern fn print_(x: int32) as "print"`,
		"// lib_precise: its result: long double has no Vex type",
		"// lib_twice: it is a static or inline function, so there is no symbol to link",
	)
	if strings.Contains(out, "other") {
		t.Errorf("a name without the prefix was bound:\n%s", out)
	}
}

func TestPointersAndStrings(t *testing.T) {
	out := bindHeader(t, `
#include <stdint.h>
const char *lib_name(void);
char *lib_dup(const char *s);
void lib_fill(char *buf, int32_t *nums, const double *ds, void *data);
void *lib_alloc(int64_t n);
uint16_t *lib_table(void);
void lib_strings(const char **list);
void lib_flags(_Bool *b);
`, "lib_")
	expectLines(t, out,
		"pub extern fn lib_name() -> string",
		"pub extern fn lib_dup(s: string) -> Pointer<uint8>?",
		"pub extern fn lib_fill(buf: Pointer<uint8>, nums: Pointer<int32>, ds: Pointer<float64>, data: Pointer<uint8>)",
		"pub extern fn lib_alloc(n: int) -> Pointer<uint8>?",
		"pub extern fn lib_table() -> Pointer<uint16>?",
		"pub extern fn lib_strings(list: [string])",
		"// lib_flags: parameter 'b': pointers to bool aren't supported",
	)
}

func TestHandles(t *testing.T) {
	out := bindHeader(t, `
typedef struct lib_db lib_db;
struct lib_stmt;
typedef struct lib_conf { int verbose; } lib_conf;
typedef struct impl *lib_handle;
lib_db *lib_open(const char *path);
void lib_close(lib_db *db);
struct lib_stmt *lib_prepare(lib_db *db, const char *sql);
void lib_configure(lib_db *db, const lib_conf *conf);
lib_handle lib_handle_new(void);
int lib_open2(const char *path, lib_db **out);
`, "lib_")
	expectLines(t, out,
		`pub extern type LibDb as "lib_db"`,
		`pub extern type LibStmt as "lib_stmt"`,
		`pub extern type LibConf as "lib_conf"`,
		`pub extern type LibHandle as "lib_handle"`,
		"pub extern fn lib_open(path: string) -> LibDb?",
		"pub extern fn lib_close(db: LibDb)",
		"pub extern fn lib_prepare(db: LibDb, sql: string) -> LibStmt?",
		"pub extern fn lib_configure(db: LibDb, conf: LibConf)",
		"pub extern fn lib_handle_new() -> LibHandle?",
		"pub extern fn lib_open2(path: string, out: Pointer<LibDb>) -> int32",
	)
}

func TestRelease(t *testing.T) {
	src := `
#include <stdint.h>
typedef struct lib_db lib_db;
typedef struct lib_stmt lib_stmt;
typedef struct { lib_db *db; int32_t n; } lib_info;
int32_t lib_open(const char *path, lib_db **out);
void lib_close(lib_db *db);
lib_stmt *lib_prepare(lib_db *db, const char *sql);
lib_info lib_info_of(lib_db *db);
void lib_each(void (*cb)(void *ctx, lib_db *db), void *ctx);
`
	out := bindWith(t, src, Options{Prefixes: []string{"lib_"}, Release: map[string]string{"lib_db": "lib_close"}})
	expectLines(t, out,
		"// Generated by `vex bind c lib.h --prefix lib_ --release lib_db=lib_close`; do not edit.",
		`pub extern type LibDb as "lib_db" release "lib_close"`,
		`pub extern type LibStmt as "lib_stmt"`,
		"pub extern fn lib_open(path: string, out: Pointer<LibDb>) -> int32",
		"pub extern fn lib_close(db: LibDb)",
		"pub extern fn lib_prepare(db: LibDb, sql: string) -> LibStmt?",
		"    pub db: Pointer<uint8>? // lib_db *",
		"// lib_each: parameter 'cb': lib_db is released by lib_close, so callbacks can't pass it",
	)
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "lib.h"), []byte(src), 0o644)
	_, err := Generate(Options{Header: "lib.h", Dir: dir, Prefixes: []string{"lib_"}, Release: map[string]string{"lib_info": "lib_close"}})
	if err == nil || !strings.Contains(err.Error(), "lib_info isn't bound as an extern type") {
		t.Errorf("got %v", err)
	}
}

func TestStructs(t *testing.T) {
	out := bindHeader(t, `
#include <stdint.h>
#include <stdbool.h>
typedef enum { LIB_MODE_OFF, LIB_MODE_ON } lib_mode;
typedef struct { int32_t x, y; } lib_point;
typedef struct lib_node { int32_t value; struct lib_node *next; lib_point *where; } lib_node;
typedef struct {
    lib_point corners[2];
    int16_t grid[2][3];
    bool ready : 1;
    uint32_t kind : 3;
    lib_mode mode;
    struct { float w, h; } size;
    const char *label;
} lib_shape;
typedef union { int64_t i; double d; lib_point p; } lib_value;
struct lib_flex { int32_t n; int32_t items[]; };
struct lib_cb { void (*fn)(void); };
lib_shape lib_make(lib_point at, lib_value v);
lib_node lib_first(void);
`, "lib_")
	expectLines(t, out,
		"pub extern struct LibPoint {\n    pub x: int32\n    pub y: int32\n}",
		"pub extern struct LibShapeSize {\n    pub w: float32\n    pub h: float32\n}",
		"    pub corners: [2 of LibPoint]",
		"    pub grid: [2 of [3 of int16]]",
		"    pub ready: bool : 1",
		"    pub kind: uint32 : 3",
		"    pub mode: LibMode = .off",
		"    pub size: LibShapeSize",
		"    pub label: Pointer<uint8>?",
		"    pub next: Pointer<uint8>?  // lib_node *",
		"    pub where: Pointer<uint8>? // lib_point *",
		"pub extern union LibValue {\n    pub i: int\n    pub d: float\n    pub p: LibPoint\n}",
		"pub extern fn lib_make(at: LibPoint, v: LibValue) -> LibShape",
		"pub extern fn lib_first() -> LibNode",
		"// lib_flex: field 'items' of struct lib_flex: a flexible array member has no fixed size",
		"// lib_cb: field 'fn' of struct lib_cb: function pointers are bound only as callback parameters followed by a void * context",
	)
}

func TestEnums(t *testing.T) {
	out := bindHeader(t, `
typedef enum { LIB_COLOR_RED, LIB_COLOR_DARK_GREEN = 4, LIB_COLOR_BLUE } lib_color;
enum lib_size : unsigned char { LIB_SIZE_S = 1, LIB_SIZE_M, LIB_SIZE_L };
enum lib_flow { LIB_FLOW_IF, LIB_FLOW_FOR, LIB_FLOW_LAST = 1 };
enum lib_big { LIB_BIG_A = 0, LIB_BIG_B = 0x80000000u };
enum lib_digits { LIB_D_2D, LIB_D_3D };
lib_color lib_next(lib_color c);
enum lib_size lib_grow(enum lib_size s, enum lib_flow f, enum lib_big b, enum lib_digits d);
`, "lib_")
	expectLines(t, out,
		"pub extern enum LibColor {\n    red = 0\n    darkGreen = 4\n    blue = 5\n}",
		"pub extern enum LibSize: uint8 {\n    s = 1\n    m = 2\n    l = 3\n}",
		"pub extern enum LibFlow {\n    if_ = 0\n    for_ = 1\n}",
		"pub extern enum LibBig: uint32 {",
		"pub extern enum LibDigits {\n    d2d = 0\n    d3d = 1\n}",
		"pub extern fn lib_next(c: LibColor) -> LibColor",
		"// LIB_FLOW_LAST: it has the value of LIB_FLOW_FOR, and the cases of an extern enum need their own values",
	)
}

func TestConstants(t *testing.T) {
	out := bindHeader(t, `
#include <stdint.h>
#define LIB_MAX 64
#define LIB_NEG (-3)
#define LIB_MASK 0xFFFFFFFFFFFFFFFFull
#define LIB_SCALE 2.5
#define LIB_HALF 0.5f
#define LIB_NAME "lib"
#define LIB_SHIFT (1 << 4)
#define LIB_SQUARE(x) ((x) * (x))
#define LIB_EMPTY
#define LIB_TYPE int
#define LIB_CALL lib_count()
enum { LIB_A = 1, LIB_B = 2 };
extern const int32_t lib_version;
extern int lib_counter;
int lib_count(void);
`, "lib_", "LIB_")
	expectLines(t, out,
		"pub extern const LIB_MAX: int",
		"pub extern const LIB_NEG: int",
		"pub extern const LIB_MASK: uint64",
		"pub extern const LIB_SCALE: float",
		"pub extern const LIB_HALF: float",
		"pub extern const LIB_NAME: string",
		"pub extern const LIB_SHIFT: int",
		"pub extern const LIB_A: int",
		"pub extern const LIB_B: int",
		"pub extern const lib_version: int32",
		"// LIB_SQUARE: it is a macro with parameters",
		"// LIB_EMPTY: it is a macro without a value",
		"// LIB_TYPE: its value isn't a C constant",
		"// LIB_CALL: its value isn't a C constant",
		"// lib_counter: global variables are bound only when they are constant numbers",
	)
}

func TestCallbacks(t *testing.T) {
	out := bindHeader(t, `
#include <stdint.h>
#include <stdbool.h>
typedef struct lib_db lib_db;
typedef bool (*lib_filter)(void *ctx, const char *name, int64_t size, double weight);
void lib_each(lib_db *db, void (*cb)(void *ctx, lib_db *db, int64_t i), void *ctx);
void lib_find(lib_filter keep, void *ctx);
void lib_sorted(int (*cmp)(const void *, const void *));
void lib_late(void *ctx, void (*cb)(void *ctx));
void lib_narrow(void (*cb)(void *ctx, int32_t n), void *ctx);
typedef struct { int32_t x, y; } lib_point;
typedef enum { LIB_MODE_A, LIB_MODE_B } lib_mode;
#include <stddef.h>
uint8_t lib_typed(lib_point (*cb)(void *ctx, lib_point p, lib_mode m, uint16_t *counts, char **names), void *ctx);
void lib_data(void (*cb)(void *ctx, const void *data, size_t len, const char *text, int32_t n), void *ctx);
void lib_watch(void (*changed)(void *ctx, int32_t n), void *ctx, void (*done)(void *ctx), void *done_ctx);
void lib_answer(int32_t (*cb)(void *ctx), void *ctx);
`, "lib_")
	expectLines(t, out,
		"pub extern fn lib_each(db: LibDb, cb: fn(LibDb, int))",
		"pub extern fn lib_find(keep: fn(string, int, float) -> bool)",
		"// lib_sorted: parameter 'cmp': a callback must be followed by its void * context parameter",
		"// lib_late: parameter 'cb': a callback must be followed by its void * context parameter",
		"pub extern fn lib_narrow(cb: fn(int32))",
		"pub extern fn lib_typed(cb: fn(LibPoint, LibMode, Pointer<uint16>, Pointer<Pointer<uint8>>) -> LibPoint) -> uint8",
		"pub extern fn lib_data(cb: fn(Bytes, string, int32))",
		"pub extern fn lib_answer(cb: fn() -> int32)",
	)

	// Callbacks C calls from its own threads.
	src := `
#include <stdint.h>
void lib_watch(void (*changed)(void *ctx, int32_t n), void *ctx, void (*done)(void *ctx), void *done_ctx);
void lib_answer(int32_t (*cb)(void *ctx), void *ctx);
`
	out = bindWith(t, src, Options{Prefixes: []string{"lib_"}, Async: []string{"lib_watch.done", "lib_answer"}})
	expectLines(t, out,
		"// Generated by `vex bind c lib.h --prefix lib_ --async lib_watch.done --async lib_answer`; do not edit.",
		"pub extern fn lib_watch(changed: fn(int32), done: async fn())",
		"// lib_answer: parameter 'cb': it is called from other threads, but returns int32_t, and C gets nothing back from those calls",
	)
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "lib.h"), []byte(src), 0o644)
	_, err := Generate(Options{Header: "lib.h", Dir: dir, Prefixes: []string{"lib_"}, Async: []string{"lib_watch.nothing"}})
	if err == nil || !strings.Contains(err.Error(), "--async lib_watch.nothing: no bound function has a callback of that name") {
		t.Errorf("got %v", err)
	}
}

// String arrays become [string], with their count passed by a wrapper,
// and string out-parameters are returned by one.
func TestStringParams(t *testing.T) {
	src := `
#include <stdint.h>
#include <stddef.h>
int32_t lib_run(int32_t argc, const char **argv);
void lib_exec(const char *path, char *const *argv);
size_t lib_count(const char **names);
void lib_set(const char **items, size_t n_items, int32_t flags);
int32_t lib_exec_sql(const char *sql, char **errmsg);
void lib_tail(const char *sql, const char **tail);
void lib_two(char **first, const char **second);
void lib_free_list(char **list_or_not);
char **lib_split(const char *s);
int32_t lib_printf(char **out, const char *fmt, ...);
void lib_str_free(char *s);
`
	out := bindWith(t, src, Options{Prefixes: []string{"lib_"}, Release: map[string]string{"char": "lib_str_free"}})
	expectLines(t, out,
		`extern fn c_lib_run(argc: int32, argv: [string]) -> int32 as "lib_run"`,
		"pub fn lib_run(argv: [string]) -> int {",
		"    return c_lib_run(argv.len, argv)",
		"pub extern fn lib_exec(path: string, argv: [string])",
		"pub extern fn lib_count(names: [string]) -> uint64",
		"pub fn lib_set(items: [string], flags: int) {",
		"    c_lib_set(items, items.len, flags)",
		"pub fn lib_exec_sql(sql: string) -> (int, {string? errmsg}) {",
		"    let errmsg = Pointer<Pointer<uint8>>(count: 1)",
		"    defer { errmsg.free() }",
		"    let r = c_lib_exec_sql(sql, errmsg)",
		"    return (r, errmsg: take_lib_str_free(errmsg[0]))",
		"pub fn lib_tail(sql: string) -> string? {",
		"    return tail[0]?.copyString()",
		"pub fn lib_two() -> ({string? first, string? second}) {",
		"    return (first: take_lib_str_free(first[0]), second: second[0]?.copyString())",
		"pub extern fn lib_free_list(list_or_not: Pointer<Pointer<uint8>>)",
		"pub extern fn lib_split(s: string) -> Pointer<Pointer<uint8>>?",
		`extern fn release_lib_str_free(p: Pointer<uint8>) as "lib_str_free"`,
		"fn take_lib_str_free(p: Pointer<uint8>?) -> string? {",
		"// lib_printf: it takes '...', so it can't be wrapped to return its string out-parameters or pass its count",
	)

	// Without a release function, strings C hands over are copied only.
	out = bindHeader(t, src, "lib_exec_sql")
	expectLines(t, out, "    return (r, errmsg: errmsg[0]?.copyString())")

	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "lib.h"), []byte("void lib_none(void);\n"), 0o644)
	_, err := Generate(Options{Header: "lib.h", Dir: dir, Release: map[string]string{"char": "free"}})
	if err == nil || !strings.Contains(err.Error(), "no char ** out-parameter is bound") {
		t.Errorf("got %v", err)
	}
}

func TestNamesClash(t *testing.T) {
	out := bindHeader(t, `
typedef struct lib_point { int x; } LibPoint2;
struct lib_x { int a; };
typedef struct lib_x LibX;
typedef struct { int b; } lib_X;
void lib_use(LibPoint2 p, LibX x, lib_X y);
`, "lib_")
	expectLines(t, out,
		"pub extern struct LibPoint2 {",
		"pub extern struct LibX {",
		"pub extern struct LibX2 {",
	)
}

func TestWithoutPrefix(t *testing.T) {
	needClang(t)
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "base.h"), []byte("#define BASE_MAX 3\nint base_fn(void);\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "lib.h"), []byte("#include \"base.h\"\n#define LIB_MAX 4\nint lib_fn(void);\n"), 0o644)
	res, err := Generate(Options{Header: "lib.h", Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	out := string(res.Source)
	expectLines(t, out, "pub extern const LIB_MAX: int", "pub extern fn lib_fn() -> int32")
	if strings.Contains(out, "base_fn") || strings.Contains(out, "BASE_MAX") {
		t.Errorf("declarations of an included header were bound:\n%s", out)
	}
	if got := strings.Join(res.Inputs, " "); got != "base.h lib.h" {
		t.Errorf("inputs %q", got)
	}
	if !strings.HasPrefix(out, "// Generated by `vex bind c lib.h`; do not edit.\n// vex-bind: ") {
		t.Errorf("header:\n%s", out)
	}
}

func TestIncludeFlags(t *testing.T) {
	needClang(t)
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "inc"), 0o755)
	os.WriteFile(filepath.Join(dir, "inc", "dep.h"), []byte("#ifndef LIB_N\n#error no LIB_N\n#endif\ntypedef int lib_int;\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "lib.h"), []byte("#include <dep.h>\nlib_int lib_get(void);\n"), 0o644)
	if _, err := Generate(Options{Header: "lib.h", Dir: dir, Prefixes: []string{"lib_"}}); err == nil {
		t.Error("a header that doesn't compile was bound")
	}
	res, err := Generate(Options{Header: "lib.h", Dir: dir, Prefixes: []string{"lib_"}, Flags: []string{"-Iinc", "-DLIB_N=1"}})
	if err != nil {
		t.Fatal(err)
	}
	expectLines(t, string(res.Source), "pub extern fn lib_get() -> int32")
}

func TestUpdate(t *testing.T) {
	needClang(t)
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "native"), 0o755)
	write := func(name, src string) {
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(name)), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("native/types.h", "typedef int lib_int;\n")
	write("native/lib.h", "#include \"types.h\"\nlib_int lib_one(void);\n")
	proj := &modules.Project{CBinds: []modules.CBind{{Header: "native/lib.h", Prefixes: []string{"lib_"}, Out: "gen/lib.vx"}}}
	update := func() string {
		t.Helper()
		wrote, err := Update(dir, proj, nil)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(wrote, " ")
	}
	if got := update(); got != "gen/lib.vx" {
		t.Fatalf("first update wrote %q", got)
	}
	if got := update(); got != "" {
		t.Errorf("an unchanged header wrote %q", got)
	}
	write("native/lib.h", "#include \"types.h\"\nlib_int lib_one(void);\nlib_int lib_two(void);\n")
	if got := update(); got != "gen/lib.vx" {
		t.Errorf("a changed header wrote %q", got)
	}
	src, _ := os.ReadFile(filepath.Join(dir, "gen", "lib.vx"))
	expectLines(t, string(src), "pub extern fn lib_two() -> int32")
	write("native/types.h", "typedef long long lib_int;\n")
	if got := update(); got != "gen/lib.vx" {
		t.Errorf("a changed included header wrote %q", got)
	}
	src, _ = os.ReadFile(filepath.Join(dir, "gen", "lib.vx"))
	expectLines(t, string(src), "pub extern fn lib_two() -> int")
	// Line endings don't count, as git may change them.
	write("native/types.h", "typedef long long lib_int;\r\n")
	if got := update(); got != "" {
		t.Errorf("a header with other line endings wrote %q", got)
	}
}

// The declarations of the run test are those vex bind c writes now.
func TestRunTestIsCurrent(t *testing.T) {
	needClang(t)
	dir := filepath.Join("..", "..", "tests", "run", "cbind")
	res, err := Generate(Options{Header: "native/geom.h", Prefixes: []string{"geom_", "GEOM_"}, Dir: dir, Release: map[string]string{"geom_shape": "geom_free", "char": "geom_string_free"}, Async: []string{"geom_later"}})
	if err != nil {
		t.Fatal(err)
	}
	old, err := os.ReadFile(filepath.Join(dir, "geom.vx"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.ReplaceAll(string(old), "\r\n", "\n") != string(res.Source) {
		t.Errorf("tests/run/cbind/geom.vx is out of date; run vex run tests/run/cbind. It should be:\n%s", res.Source)
	}
}

// A bitfield's width is taken only from 1 to 64 bits; anything else,
// which clang wouldn't give for valid C, is refused rather than cut down.
func TestBitWidth(t *testing.T) {
	field := func(value string) *node {
		return &node{Inner: []*node{{Kind: "ConstantExpr", Value: json.RawMessage(value)}}}
	}
	for _, c := range []struct {
		value string
		width int
		ok    bool
	}{
		{`"1"`, 1, true},
		{`"64"`, 64, true},
		{`"0"`, 0, false},
		{`"65"`, 0, false},
		{`"-1"`, 0, false},
		{`"4294967297"`, 0, false},
		{`"1099511627776"`, 0, false},
		{`"18446744073709551615"`, 0, false},
	} {
		w, ok := bitWidth(field(c.value))
		if w != c.width || ok != c.ok {
			t.Errorf("bitWidth(%s) = %d, %v; want %d, %v", c.value, w, ok, c.width, c.ok)
		}
	}
	if w, ok := bitWidth(&node{}); w != 0 || ok {
		t.Errorf("bitWidth without a value = %d, %v", w, ok)
	}
}

// Enum values above the largest int64, such as UINT64_MAX or a top-bit
// flag, are bound to an unsigned 64-bit enum with the same 64 bits, and
// the binding says so.
func TestBigEnumValues(t *testing.T) {
	src := `
#include <stdint.h>
enum lib_mask : uint64_t { LIB_MASK_NONE = 0, LIB_MASK_ALL = UINT64_MAX, LIB_MASK_HIGH = 0xFFFFFFFF00000000ull, LIB_MASK_TOP = 0x8000000000000000ull };
enum lib_wide { LIB_WIDE_LOW = 1, LIB_WIDE_HIGH = 0xF000000000000000ull };
enum lib_small64 : uint64_t { LIB_SMALL64_A = 1, LIB_SMALL64_B = 2 };
enum lib_after { LIB_AFTER_A = 0xF000000000000000ull, LIB_AFTER_B };
enum lib_low : int64_t { LIB_LOW_MIN = INT64_MIN, LIB_LOW_ZERO = 0 };
void lib_use(enum lib_mask m, enum lib_wide w, enum lib_small64 s, enum lib_after a, enum lib_low l);
`
	out := bindHeader(t, src, "lib_")
	expectLines(t, out,
		"pub extern enum LibMask: uint64 {\n    none = 0\n    all = -1                   // 18446744073709551615 in C: the same 64 bits\n    high = -4294967296         // 18446744069414584320 in C: the same 64 bits\n    top = -9223372036854775808 // 9223372036854775808 in C: the same 64 bits\n}",
		"pub extern enum LibWide: uint64 {\n    low = 1\n    high = -1152921504606846976 // 17293822569102704640 in C: the same 64 bits\n}",
		"pub extern enum LibSmall64: uint64 {\n    a = 1\n    b = 2\n}",
		"pub extern enum LibAfter: uint64 {\n    a = -1152921504606846976 // 17293822569102704640 in C: the same 64 bits\n    b = -1152921504606846975 // 17293822569102704641 in C: the same 64 bits\n}",
		"pub extern enum LibLow: int {\n    min = -9223372036854775808\n    zero = 0\n}",
	)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "lib.h"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := Generate(Options{Header: "lib.h", Dir: dir, Prefixes: []string{"lib_"}})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"LIB_MASK_ALL: the value 18446744073709551615 is above the largest int64, so the case holds the same 64 bits as -1",
		"LIB_MASK_HIGH: the value 18446744069414584320 is above the largest int64, so the case holds the same 64 bits as -4294967296",
		"LIB_MASK_TOP: the value 9223372036854775808 is above the largest int64, so the case holds the same 64 bits as -9223372036854775808",
		"LIB_WIDE_HIGH: the value 17293822569102704640 is above the largest int64, so the case holds the same 64 bits as -1152921504606846976",
		"LIB_AFTER_A: the value 17293822569102704640 is above the largest int64, so the case holds the same 64 bits as -1152921504606846976",
		"LIB_AFTER_B: the value 17293822569102704641 is above the largest int64, so the case holds the same 64 bits as -1152921504606846975",
	}
	if strings.Join(res.Notes, "\n") != strings.Join(want, "\n") {
		t.Errorf("notes:\n%s\nwant:\n%s", strings.Join(res.Notes, "\n"), strings.Join(want, "\n"))
	}
	runSmallestCases(t)
}

// Builds and runs a program passing the bound smallest int64 cases to C
// and back.
func runSmallestCases(t *testing.T) {
	t.Helper()
	header := `
#include <stdint.h>
enum lib_mask : uint64_t { LIB_MASK_NONE = 0, LIB_MASK_TOP = 0x8000000000000000ull };
enum lib_low : int64_t { LIB_LOW_MIN = INT64_MIN, LIB_LOW_ZERO = 0 };
int lib_is_top(enum lib_mask m);
int lib_is_min(enum lib_low l);
enum lib_mask lib_top(void);
enum lib_low lib_min(void);
`
	dir := t.TempDir()
	write := func(name, text string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("lib.h", header)
	write("lib.c", `#include "lib.h"
int lib_is_top(enum lib_mask m) { return m == LIB_MASK_TOP; }
int lib_is_min(enum lib_low l) { return l == LIB_LOW_MIN; }
enum lib_mask lib_top(void) { return LIB_MASK_TOP; }
enum lib_low lib_min(void) { return LIB_LOW_MIN; }
`)
	res, err := Generate(Options{Header: "lib.h", Dir: dir, Prefixes: []string{"lib_", "LIB_"}})
	if err != nil {
		t.Fatal(err)
	}
	write("lib.vx", string(res.Source))
	write("package.toml", "[package]\nname = \"app\"\n\n[c]\nsources = [\"lib.c\"]\n")
	write("main.vx", `fn main() {
    println(LibMask.top.rawValue, LibLow.min.rawValue)
    println(lib_is_top(.top), lib_is_min(.min), lib_is_top(.none), lib_is_min(.zero))
    println(lib_top(), lib_min())
}
`)
	prog, err := modules.Load(dir)
	if err != nil {
		t.Fatalf("load: %v\n%s", err, res.Source)
	}
	info, err := types.CheckProgram(prog)
	if err != nil {
		t.Fatalf("check: %v\n%s", err, res.Source)
	}
	exe := filepath.Join(t.TempDir(), "app.exe")
	if err := cc.CompileWith(codegen.Generate(info, "app"), exe, prog.CCOptions()); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(exe).CombinedOutput()
	if err != nil {
		t.Fatalf("run: %v\n%s", err, out)
	}
	want := "-9223372036854775808 -9223372036854775808\n1 1 0 0\nLibMask.top LibLow.min\n"
	if got := strings.ReplaceAll(string(out), "\r\n", "\n"); got != want {
		t.Errorf("output:\n%s\nwant:\n%s\n%s", got, want, res.Source)
	}
}
