package types

import (
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/vex-language/vex-lang/compiler/diag"
	"github.com/vex-language/vex-lang/compiler/modules"
)

// Checks the project in [files] and returns its warnings and errors as
// `file:line:col: message` lines, each list in the order it is shown.
func checkProject(t *testing.T, files map[string]string) (warnings, errs string) {
	t.Helper()
	fsys := fstest.MapFS{"app/package.toml": {Data: []byte("[package]\nname = \"app\"\n")}}
	for name, src := range files {
		fsys["app/"+name] = &fstest.MapFile{Data: []byte(src)}
	}
	prog, err := modules.LoadFS(fsys, "app", "app", true)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	info, err := CheckProgram(prog)
	lines := func(l diag.List) string {
		l.Sort()
		var out []string
		for _, d := range l {
			out = append(out, fmt.Sprintf("%s:%s: %s", filepath.ToSlash(d.File.Name), d.Pos, d.Message))
		}
		return strings.Join(out, "\n")
	}
	var list diag.List
	if err != nil && !errors.As(err, &list) {
		t.Fatal(err)
	}
	return lines(info.Warnings), lines(list)
}

func TestUnusedImports(t *testing.T) {
	lib := "pub struct User {\n    pub name: string\n}\n\npub fn hello() -> string => \"hi\"\n"
	ext := "pub extension string {\n    fn shout() -> string => upper()\n}\n"
	tests := []struct {
		main, want string
	}{
		{"import \"vex:math\"\n\nfn main() {}\n", "app/main.vx:1:1: 'vex:math' is imported but never used"},
		{"import \"vex:math\"\n\nfn main() {\n    println(math.abs(-1))\n}\n", ""},
		{"import \"vex:math\" as m\n\nfn main() {}\n", "app/main.vx:1:1: 'vex:math' is imported but never used"},
		{"import \"vex:math\" as m\n\nfn main() {\n    println(m.abs(-1))\n}\n", ""},
		{"import \"lib\"\n\nfn greet(u: lib.User) {}\n\nfn main() {}\n", ""},
		{"import \"lib\"\n\nfn main() {\n    println(\"{lib.hello()}\")\n}\n", ""},
		{"import \"ext\"\n\nfn main() {\n    println(\"a\".shout())\n}\n", ""},
		{"import \"ext\"\nimport \"lib\"\n\nfn main() {}\n",
			"app/main.vx:1:1: 'ext' is imported but never used\napp/main.vx:2:1: 'lib' is imported but never used"},
		{"for x in [1] {}\n", ""},
	}
	for _, tt := range tests {
		main := tt.main
		if !strings.Contains(main, "fn main") {
			main = "fn main() {\n    " + main + "}\n"
		}
		got, errs := checkProject(t, map[string]string{"main.vx": main, "lib/lib.vx": lib, "ext/ext.vx": ext})
		if errs != "" {
			t.Errorf("%q: errors:\n%s", tt.main, errs)
			continue
		}
		if got != tt.want {
			t.Errorf("%q:\n got %q\nwant %q", tt.main, got, tt.want)
		}
	}
}

func TestUnusedImportsInModules(t *testing.T) {
	got, errs := checkProject(t, map[string]string{
		"main.vx":    "import \"lib\"\n\nfn main() {\n    lib.hello()\n}\n",
		"lib/lib.vx": "import \"vex:strings\"\n\npub fn hello() {}\n",
	})
	if errs != "" {
		t.Fatal(errs)
	}
	if want := "app/lib/lib.vx:1:1: 'vex:strings' is imported but never used"; got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

func TestExposedPrivateTypes(t *testing.T) {
	tests := []struct{ src, want string }{
		{"struct S {}\npub fn f() -> S => S()", "2:15: pub function 'f' exposes private struct 'S'"},
		{"struct S {}\npub fn f(s: [S?]) {}", "2:14: pub function 'f' exposes private struct 'S'"},
		{"struct S {}\nfn f() -> S => S()", ""},
		{"pub struct S {}\npub fn f() -> S => S()", ""},
		{"enum E { a }\npub struct P {\n    pub e: E\n    f: E = E.a\n}", "3:12: pub field 'e' of P exposes private enum 'E'"},
		{"enum E { a }\nstruct P {\n    pub e: E\n}", ""},
		{"struct S {}\npub struct P {\n    pub fn get() -> S => S()\n    fn hidden() -> S => S()\n}", "3:21: pub method 'get' of P exposes private struct 'S'"},
		{"struct S {}\npub enum E {\n    a(s: S)\n}", "3:10: case 'a' of pub enum E exposes private struct 'S'"},
		{"interface I {}\npub interface J: I {}", "2:18: pub interface 'J' exposes private interface 'I'"},
		{"struct S {}\npub interface J {\n    fn make() -> S\n}", "3:18: method 'make' of pub interface J exposes private struct 'S'"},
		{"struct S {}\npub typedef T = (S, int)", "2:18: pub typedef 'T' exposes private struct 'S'"},
		{"typedef T = int\npub fn f(t: T) {}", "2:13: pub function 'f' exposes private typedef 'T'"},
		{"struct Box<T> {}\npub fn f<T>(x: T) -> T => x", ""},
		{"struct S {}\npub fn f(g: fn(S) -> int) {}", "2:16: pub function 'f' exposes private struct 'S'"},
		{"struct S {}\npub extension string {\n    fn s() -> S => S()\n}", "3:15: pub method 's' of the extension exposes private struct 'S'"},
		{"struct S {}\nextension S {\n    pub fn me() -> S => self\n}", ""},
	}
	for _, tt := range tests {
		_, errs := check(t, tt.src+"\n\nfn main() {}\n")
		var got []string
		for _, d := range errs {
			got = append(got, d.Error())
		}
		sort.Strings(got)
		if g := strings.Join(got, "\n"); g != tt.want {
			t.Errorf("%q:\n got %q\nwant %q", tt.src, g, tt.want)
		}
	}
}

func TestErrorsSortedByModule(t *testing.T) {
	_, errs := checkProject(t, map[string]string{
		"main.vx":    "import \"b\"\nimport \"a\"\n\nfn main() {\n    a.f()\n    b.f()\n    let x: int = \"no\"\n}\n",
		"zeta.vx":    "fn z() -> int => \"no\"\n",
		"a/a.vx":     "pub fn f() -> int => \"no\"\n",
		"b/b.vx":     "pub fn f() -> int => \"no\"\n",
		"b/extra.vx": "fn g() -> int => \"no\"\n",
	})
	want := strings.Join([]string{
		"app/main.vx:7:18: expected int, found string",
		"app/zeta.vx:1:18: result of z: expected int, found string",
		"app/b/b.vx:1:22: result of f: expected int, found string",
		"app/b/extra.vx:1:18: result of g: expected int, found string",
		"app/a/a.vx:1:22: result of f: expected int, found string",
	}, "\n")
	if errs != want {
		t.Errorf("got\n%s\nwant\n%s", errs, want)
	}
}

func TestDeprecatedUses(t *testing.T) {
	lib := "@deprecated(\"use b()\")\npub fn a() {}\n\npub fn b() {\n    a()\n}\n\npub struct S {\n    @deprecated\n    pub x: int = 0\n}\n"
	got, errs := checkProject(t, map[string]string{
		"main.vx":    "import \"lib\"\n\nfn main() {\n    lib.a()\n    println(lib.S().x)\n}\n",
		"lib/lib.vx": lib,
	})
	if errs != "" {
		t.Fatalf("errors:\n%s", errs)
	}
	want := "app/main.vx:4:5: 'a' is deprecated: use b()\napp/main.vx:5:21: 'x' is deprecated"
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestSealedTestTypes(t *testing.T) {
	core := "pub sealed interface Shape {}\n\npub struct Dot: Shape {}\n\npub struct Line: Shape {}\n\n"
	load := func(files map[string]string) (*Info, string) {
		t.Helper()
		fsys := fstest.MapFS{"app/package.toml": {Data: []byte("[package]\nname = \"app\"\n")}}
		for name, src := range files {
			fsys["app/"+name] = &fstest.MapFile{Data: []byte(src)}
		}
		prog, err := modules.LoadTestsFS(fsys, "app", "app", true)
		if err != nil {
			t.Fatalf("load: %v", err)
		}
		info, err := CheckProgram(prog)
		var list diag.List
		errors.As(err, &list)
		var out []string
		for _, d := range list {
			out = append(out, fmt.Sprintf("%s: %s", d.Pos, d.Message))
		}
		return info, strings.Join(out, "\n")
	}

	// A type declared in a test implements the sealed interface without
	// making the package's own match incomplete.
	info, errs := load(map[string]string{
		"main.vx":      core + "fn name(s: Shape) -> string => match s {\n    d: Dot => \"dot\",\n    l: Line => \"line\",\n}\n\nfn main() {}\n",
		"main_test.vx": "struct Fake: Shape {}\n\ntest \"fake\" {\n    expect(name(Dot()) == \"dot\")\n}\n",
	})
	if errs != "" {
		t.Fatalf("errors:\n%s", errs)
	}
	found := false
	for _, m := range info.Matches {
		if len(m.TestTypes) == 1 && m.TestTypes[0].String() == "Fake" {
			found = true
		}
	}
	if !found {
		t.Error("the match doesn't record Fake as a test type")
	}

	// A _ arm stays unreachable in the test build too.
	_, errs = load(map[string]string{
		"main.vx":      core + "fn name(s: Shape) -> string => match s {\n    d: Dot => \"dot\",\n    l: Line => \"line\",\n    _ => \"other\",\n}\n\nfn main() {}\n",
		"main_test.vx": "struct Fake: Shape {}\n\ntest \"fake\" {\n    expect(name(Dot()) == \"dot\")\n}\n",
	})
	if !strings.Contains(errs, "10:5: this arm is never reached: earlier arms match everything it does") {
		t.Errorf("errors:\n%s", errs)
	}
}

func TestRenamedImportHint(t *testing.T) {
	fsys := fstest.MapFS{
		"app/package.toml": {Data: []byte("[package]\nname = \"app\"\n")},
		"app/main.vx": {Data: []byte(`import "util" as u

fn take(p: Point) {}

fn main() {
    println(twice(2), limit, u.twice(1))
}
`)},
		"app/util/util.vx": {Data: []byte("pub struct Point {}\n\npub fn twice(n: int) -> int => n * 2\n\npub let limit = 3\n")},
	}
	prog, err := modules.LoadFS(fsys, "app", "app", true)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	_, err = CheckProgram(prog)
	var list diag.List
	if !errors.As(err, &list) {
		t.Fatalf("want errors, got %v", err)
	}
	list.Sort()
	var got []string
	for _, d := range list {
		got = append(got, fmt.Sprintf("%s: %s (%s)", d.Pos, d.Message, d.Hint))
	}
	want := []string{
		"3:12: unknown type 'Point' (write u.Point: names of a renamed import need the prefix)",
		"6:13: unknown function 'twice' (write u.twice: names of a renamed import need the prefix)",
		"6:23: unknown name 'limit' (write u.limit: names of a renamed import need the prefix)",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestHiddenImportHint(t *testing.T) {
	fsys := fstest.MapFS{
		"app/package.toml": {Data: []byte("[package]\nname = \"app\"\n")},
		"app/main.vx": {Data: []byte(`import "box"

struct Box {
    w: string
}

struct Plain<T> {
    v: T
}

struct Pair<T> {
    a: T
}

enum Slot {
    none
}

fn main() {
    let g = Box<int>(v: 2)
    let t: Box<int> = box.Box<int>(v: 1)
    let p: Plain = Plain<int>(v: 1)
    let q: Pair<int, int> = Pair<int>(a: 1)
    let s = Slot.full(value: 1)
    let n = Box(nope: "x")
    println(g, t, p, q, s, n)
}
`)},
		"app/box/box.vx": {Data: []byte(`pub struct Box<T> {
    pub v: T
}

pub struct Plain {
    pub v: int
}

pub struct Pair<A, B> {
    pub a: A
    pub b: B
}

pub enum Slot<T> {
    empty
    full(value: T)
}
`)},
	}
	prog, err := modules.LoadFS(fsys, "app", "app", true)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	_, err = CheckProgram(prog)
	var list diag.List
	if !errors.As(err, &list) {
		t.Fatalf("want errors, got %v", err)
	}
	list.Sort()
	var got []string
	for _, d := range list {
		got = append(got, fmt.Sprintf("%s: %s (%s)", d.Pos, d.Message, d.Hint))
	}
	want := []string{
		"20:17: 'Box' is not generic, so it takes no type arguments (struct Box in this module hides Box from box; write box.Box for the imported one)",
		"20:22: Box has no parameter 'v' (struct Box in this module hides Box from box; write box.Box for the imported one)",
		"21:12: 'Box' is not generic, so it takes no type arguments (struct Box in this module hides Box from box; write box.Box for the imported one)",
		"22:12: Plain is generic, so it needs type arguments (struct Plain in this module hides Plain from box; write box.Plain for the imported one)",
		"23:12: Pair takes 1 type argument, found 2 (struct Pair in this module hides Pair from box; write box.Pair for the imported one)",
		"24:18: Slot has no case 'full' (enum Slot in this module hides Slot from box; write box.Slot for the imported one)",
		"25:17: Box has no parameter 'nope' ()",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestGlobalsReachedFromGenericCalls(t *testing.T) {
	fsys := fstest.MapFS{
		"app/package.toml": {Data: []byte("[package]\nname = \"app\"\n")},
		"app/lay/lay.vx":   {Data: []byte("pub let big = [1, 2]\n")},
		"app/main.vx":      {Data: []byte("import \"lay\"\n\nstruct Key<T> {\n    value: T\n}\n\nlet key = Key(lay.big)\n\nfn main() {\n    println(key.value)\n}\n")},
	}
	prog, err := modules.LoadFS(fsys, "app", "app", true)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	info, err := CheckProgram(prog)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[*Const]bool{}
	for _, k := range info.Consts {
		if seen[k] {
			t.Errorf("%s is listed twice", k.Name)
		}
		seen[k] = true
		if info.Types[k.Decl.Value] == nil {
			t.Errorf("the value of %s has no type", k.Name)
		}
	}
	if len(seen) != 2 {
		t.Errorf("got %d globals, want 2", len(seen))
	}
}
