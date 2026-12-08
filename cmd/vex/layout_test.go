package main

import (
	"path/filepath"
	"strings"
	"testing"
)

// The files of a package `ui` with the `lib/` layout: lib/ui.vx exports
// two modules under lib/src, the second using the first's public names,
// and lib/testing is a module of its own.
var uiPackage = map[string]string{
	"ui/package.toml": "[package]\nname = \"ui\"\nversion = \"0.1.0\"\n",
	"ui/README.md":    "# ui\n",
	"ui/lib/ui.vx":    "export \"src/a\"\nexport \"src/b\"\n\npub fn version() -> string => \"1\"\n",
	"ui/lib/src/a/a.vx": "pub struct State {\n    pub count: int = 0\n    hidden: int = 1\n\n    pub fn bump() { count += 1 }\n}\n\n" +
		"pub fn start() -> int => 40\n\nfn secret() -> int => 2\n",
	"ui/lib/src/b/b.vx":         "import \"../a\"\n\npub struct View {\n    pub state: a.State\n}\n\npub fn total(v: View) -> int => a.start() + v.state.count\n",
	"ui/lib/testing/testing.vx": "import \"..\" as ui\n\npub fn fake() -> string => \"fake \" + ui.version()\n",
}

func TestLibLayoutPackage(t *testing.T) {
	needCC(t)
	useCache(t)
	base := t.TempDir()
	files := map[string]string{
		"app/package.toml": "[package]\nname = \"app\"\nversion = \"0.1.0\"\n\n[dependencies]\nui = { path = \"../ui\" }\n",
		"app/main.vx": "import \"package:ui\"\nimport \"package:ui/testing\"\n\n" +
			"fn main() {\n    var s = ui.State()\n    s.bump()\n    s.bump()\n    let v = ui.View(state: s)\n" +
			"    println(ui.total(v), testing.fake())\n}\n",
	}
	for k, v := range uiPackage {
		files[k] = v
	}
	writeProject(t, base, files)
	app := filepath.Join(base, "app")
	if code, out, errOut := runCLI("run", app); code != exitOK || out != "42 fake 1\n" {
		t.Fatalf("run: code %d, stdout %q, stderr %q", code, out, errOut)
	}

	// Modules under lib/src are private to the package.
	writeProject(t, base, map[string]string{"app/main.vx": "import \"package:ui/src/a\"\n\nfn main() {\n    println(a.start())\n}\n"})
	code, _, errOut := runCLI("check", app)
	if code == exitOK || !strings.Contains(errOut, "module 'src/a' is private to package 'ui'") || !strings.Contains(errOut, "import \"package:ui\" and use what it exports") {
		t.Errorf("private import: code %d, stderr %q", code, errOut)
	}

	// Names that aren't pub stay private to their module.
	writeProject(t, base, map[string]string{"app/main.vx": "import \"package:ui\"\n\nfn main() {\n    println(ui.secret(), ui.State().hidden)\n}\n"})
	code, _, errOut = runCLI("check", app)
	if code == exitOK || !strings.Contains(errOut, "package:ui has no 'secret'") || !strings.Contains(errOut, "field 'hidden' of ui.State is private to src/a") {
		t.Errorf("private names: code %d, stderr %q", code, errOut)
	}

	// The package's own docs list what it exports, and not lib/src.
	code, out, errOut := runCLI("doc", "--text", filepath.Join(base, "ui"))
	if code != exitOK || !strings.Contains(out, "module ui") || !strings.Contains(out, "struct State") || !strings.Contains(out, "fn total(v: View) -> int") || strings.Contains(out, "module a") {
		t.Errorf("doc: code %d, stdout %q, stderr %q", code, out, errOut)
	}
}

func TestLibLayoutTests(t *testing.T) {
	needCC(t)
	useCache(t)
	base := t.TempDir()
	files := map[string]string{
		"ui/lib/ui_test.vx": "test \"exports\" {\n    expect(total(View(state: State())) == 40)\n}\n",
	}
	for k, v := range uiPackage {
		files[k] = v
	}
	writeProject(t, base, files)
	code, out, errOut := runCLI("test", filepath.Join(base, "ui"))
	if code != exitOK || !strings.Contains(out, "1 test: 1 passed") {
		t.Errorf("test: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	code, out, errOut = runCLI("test", filepath.Join(base, "..."))
	if code != exitOK || !strings.Contains(out, "ok    ui") {
		t.Errorf("test ./...: code %d, stdout %q, stderr %q", code, out, errOut)
	}

	// Tests in test/ mirror lib/ and see the private names of their module.
	writeProject(t, base, map[string]string{
		"ui/test/src/a/a_test.vx": "test \"private\" {\n    var s = State()\n    s.bump()\n    expect(secret() + s.hidden + s.count == 4)\n}\n",
		"ui/test/ui_test.vx":      "test \"version\" {\n    expect(version() == \"1\")\n}\n",
	})
	code, out, errOut = runCLI("test", filepath.Join(base, "ui"))
	if code != exitOK || !strings.Contains(out, "=== .\n✓ exports\n✓ version\n") || !strings.Contains(out, "=== lib/src/a\n✓ private\n") || !strings.Contains(out, "2 folders: 2 passed, 0 failed") {
		t.Errorf("test with test/: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	code, out, errOut = runCLI("test", filepath.Join(base, "ui", "lib", "src", "a"))
	if code != exitOK || out != "✓ private\n\n1 test: 1 passed, 0 failed\n" {
		t.Errorf("test lib/src/a: code %d, stdout %q, stderr %q", code, out, errOut)
	}
}

func TestTestSupport(t *testing.T) {
	needCC(t)
	useCache(t)
	base := t.TempDir()
	files := map[string]string{
		"ui/lib/src/a/shared.vx":     "internal fn seed() -> int => 1\n",
		"ui/test/support/support.vx": "import \"../../lib/src/a\"\n\n// Reaches the package's internal names.\npub fn fresh() -> a.State {\n    var s = a.State()\n    s.count = a.seed()\n    return s\n}\n",
		"ui/test/src/a/a_test.vx":    "import \"test/support\"\n\ntest \"mirrored\" {\n    expect(support.fresh().count + secret() == 3)\n}\n",
		"ui/lib/src/b/b_test.vx":     "import \"test/support\"\n\ntest \"beside\" {\n    expect(total(View(state: support.fresh())) == 41)\n}\n",
	}
	for k, v := range uiPackage {
		files[k] = v
	}
	writeProject(t, base, files)
	ui := filepath.Join(base, "ui")
	code, out, errOut := runCLI("test", ui)
	if code != exitOK || !strings.Contains(out, "ok    lib/src/a\nok    lib/src/b\n") {
		t.Errorf("test: code %d, stdout %q, stderr %q", code, out, errOut)
	}

	// The support module is never part of the package itself.
	writeProject(t, base, map[string]string{"ui/lib/src/b/extra.vx": "import \"../../../test/support\"\n\npub fn extra() -> int => support.fresh().count\n"})
	code, _, errOut = runCLI("check", ui)
	if code == exitOK || !strings.Contains(errOut, "only tests can import '../../../test/support'") {
		t.Errorf("check: code %d, stderr %q", code, errOut)
	}
}

// The files of a package `ui` whose modules share internal names, extend
// each other's types and implement a sealed interface of another of its
// modules, and of an app that uses it by path.
var internalPackage = map[string]string{
	"ui/package.toml":               "[package]\nname = \"ui\"\nversion = \"0.1.0\"\n",
	"ui/lib/ui.vx":                  "export \"src/core\"\nexport \"src/widgets\"\n",
	"ui/lib/src/core/core.vx":       "pub interface View {\n    fn body() -> string\n}\n\npub interface Binding<T> {\n    fn get() -> T\n}\n\npub struct Box<T>: Binding<T> {\n    pub value: T\n\n    fn get() -> T => value\n}\n\npub struct ForEach<T, K> {\n    pub items: [T]\n    pub key: K\n}\n\npub sealed interface Primitive {}\n\npub var counter = 0\n\ninternal fn helper() -> int => 7\n\npub struct Node {\n    pub name: string\n    internal tag: int = 1\n    pub internal(set) count: int = 0\n\n    internal fn bump() { count += 1 }\n}\n\npub extern type Handle\n\npub extern enum Mode: int32 {\n    fast = 1\n    slow = 2\n}\n\npub extension View {\n    fn id() -> string => \"id:\" + body()\n}\n\npub extension Binding {\n    fn twice() -> [T] => [get(), get()]\n}\n\npub extension Node {\n    fn shout() -> string => name.upper()\n}\n",
	"ui/lib/src/widgets/widgets.vx": "import \"../core\"\n\npub struct Text: core.Primitive, core.View {\n    pub s: string\n\n    fn body() -> string => s\n}\n\npub struct Spacer: core.Primitive {}\n\npub fn describe(p: core.Primitive) -> string => match p {\n    t: Text => \"text \" + t.s,\n    s: Spacer => \"spacer\",\n}\n\npub fn poke(n: core.Node) -> int {\n    var m = n\n    m.bump()\n    m.count += 1\n    return core.helper() + m.tag + m.count\n}\n",
	"app/package.toml":              "[package]\nname = \"app\"\nversion = \"0.1.0\"\n\n[dependencies]\nui = { path = \"../ui\" }\n",
	"app/main.vx":                   "import \"package:ui\"\n\nfn none(h: ui.Handle?) -> bool => h == nil\n\nfn main() {\n    let t = ui.Text(s: \"hi\")\n    println(t.id(), ui.describe(t), ui.describe(ui.Spacer()))\n    let b: ui.Binding<int> = ui.Box<int>(value: 4)\n    println(b.twice())\n    let f = ui.ForEach<string, int>(items: [\"a\"], key: 1)\n    println(f.items, f.key)\n    ui.counter += 2\n    println(ui.counter)\n    let n = ui.Node(name: \"x\")\n    println(ui.poke(n), n.shout(), n.count)\n    let m: ui.Mode = .slow\n    println(m == ui.Mode.slow, none(nil))\n}\n",
}

func TestInternalAcrossPackages(t *testing.T) {
	needCC(t)
	useCache(t)
	base := t.TempDir()
	writeProject(t, base, internalPackage)
	app := filepath.Join(base, "app")
	want := "id:hi text hi spacer\n[4, 4]\n[\"a\"] 1\n2\n10 X 2\ntrue true\n"
	if code, out, errOut := runCLI("run", app); code != exitOK || out != want {
		t.Fatalf("run: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	writeProject(t, base, map[string]string{"app/main.vx": "import \"package:ui\"\n\nstruct Mine: ui.Primitive {}\n\nfn main() {\n    println(ui.helper())\n    var n = ui.Node(name: \"x\")\n    println(n.tag)\n    n.count = 3\n    n.bump()\n}\n"})
	code, _, errOut := runCLI("check", app)
	for _, want := range []string{
		"ui.Primitive is sealed, so only types in package ui can implement it",
		"package:ui has no 'helper'",
		"field 'tag' of ui.Node is internal to its package",
		"can't set 'count' outside the package of ui.Node: it's internal(set)",
		"method 'bump' of ui.Node is internal to its package",
	} {
		if code == exitOK || !strings.Contains(errOut, want) {
			t.Errorf("check: code %d, stderr lacks %q:\n%s", code, want, errOut)
		}
	}
}

// Outside its package, a struct's internal fields aren't parameters of its
// memberwise initializer: they take their defaults, and a struct with an
// internal field without one can't be created there. Inside the package,
// they are set as usual.
func TestInternalFieldsInInitializer(t *testing.T) {
	needCC(t)
	useCache(t)
	base := t.TempDir()
	writeProject(t, base, map[string]string{
		"ui/package.toml": "[package]\nname = \"ui\"\nversion = \"0.1.0\"\n",
		"ui/lib/ui.vx":    "export \"src/core\"\nexport \"src/rows\"\n",
		"ui/lib/src/core/core.vx": "pub struct ForEach<T> {\n    pub items: [T]\n    internal origin: SourceLocation = #callerLocation\n\n    pub fn line() -> int => origin.line\n}\n\n" +
			"pub struct Node {\n    pub name: string\n    internal tag: int = 1\n    pub internal(set) count: int = 0\n\n    pub fn tagged() -> int => tag\n}\n\n" +
			"pub struct Key {\n    pub name: string\n    internal id: int\n}\n",
		"ui/lib/src/rows/rows.vx": "import \"../core\"\n\npub fn rows() -> core.ForEach<int> => core.ForEach(items: [1], origin: SourceLocation(file: \"x.vx\", line: 9, column: 1))\n\npub fn key() -> core.Key => core.Key(name: \"k\", id: 3)\n\npub fn node() -> core.Node => core.Node(name: \"n\", tag: 5)\n",
		"app/package.toml":        "[package]\nname = \"app\"\nversion = \"0.1.0\"\n\n[dependencies]\nui = { path = \"../ui\" }\n",
		"app/main.vx": "import \"package:ui\"\n\nfn main() {\n    let f = ui.ForEach(items: [\"a\"])\n    let n = ui.Node(name: \"x\", count: 2)\n" +
			"    println(f.items, f.line(), n.tagged(), n.count, ui.rows().line(), ui.node().tagged(), ui.key().name)\n}\n",
	})
	app := filepath.Join(base, "app")
	want := "[\"a\"] 4 1 2 9 5 k\n"
	if code, out, errOut := runCLI("run", app); code != exitOK || out != want {
		t.Fatalf("run: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	writeProject(t, base, map[string]string{"app/main.vx": "import \"package:ui\"\n\nfn main() {\n    let f = ui.ForEach(items: [1], origin: SourceLocation(file: \"a.vx\", line: 1, column: 1))\n" +
		"    let g = ui.ForEach<int>(items: [1], origin: f.origin)\n    let n = ui.Node(name: \"x\", tag: 2)\n    let k = ui.Key(name: \"k\")\n    let m = ui.Node(\"x\", 2, 3)\n    let c = n.copy(tag: 3)\n}\n"})
	code, _, errOut := runCLI("check", app)
	for _, want := range []string{
		"field 'origin' of ui.ForEach<int> is internal to its package, so it isn't a parameter of the initializer here\n --> " + filepath.Join(app, "main.vx") + ":4:36",
		"field 'origin' of ui.ForEach<int> is internal to its package, so it isn't a parameter of the initializer here\n --> " + filepath.Join(app, "main.vx") + ":5:41",
		"field 'tag' of ui.Node is internal to its package, so it isn't a parameter of the initializer here\n --> " + filepath.Join(app, "main.vx") + ":6:32",
		"leave it out: only code in its own package can set it",
		"ui.Key can't be created outside its package because field 'id' is internal and has no default\n --> " + filepath.Join(app, "main.vx") + ":7:13",
		"give 'id' a default or mark it pub(init), or add a pub static fn to src/core that creates it",
		"too many arguments: ui.Node takes 2 arguments",
		"field 'tag' of ui.Node is internal to its package, so it isn't a parameter of copy here",
	} {
		if code == exitOK || !strings.Contains(errOut, want) {
			t.Errorf("check: code %d, stderr lacks %q:\n%s", code, want, errOut)
		}
	}
}

// Structs with untyped internal fields implement their interfaces when
// another struct's default infers those fields first, in the package, in
// another of its modules and in the app using it (V-936).
func TestInferredFieldsConformance(t *testing.T) {
	needCC(t)
	useCache(t)
	base := t.TempDir()
	writeProject(t, base, map[string]string{
		"ui/package.toml": "[package]\nname = \"ui\"\nversion = \"0.1.0\"\n",
		"ui/lib/ui.vx":    "export \"src/core\"\nexport \"src/w\"\n",
		"ui/lib/src/core/core.vx": "pub struct Style {\n    pub v: int = 3\n}\n\n" +
			"pub interface View {\n    fn body() -> string\n    get size -> int\n    fn show() -> string => body() + \"/{size}\"\n}\n\n" +
			"pub fn describe(v: View) -> string => v.show()\n\n" +
			"pub struct Holder {\n    pub text = describe(Core())\n}\n\n" +
			"pub struct Core: View {\n    internal style = Style()\n    internal size = 2\n    fn body() -> string => \"core{style.v}\"\n}\n",
		"ui/lib/src/w/w.vx": "import \"../core\"\n\n" +
			"pub struct Screen {\n    pub child = Text(s: \"s\")\n    pub base = core.Core()\n}\n\n" +
			"pub struct Text: core.View {\n    pub s: string\n    internal style = core.Style(v: 5)\n    internal size = 4\n    fn body() -> string => s + \"{style.v}\"\n}\n\n" +
			"pub struct Pair<T> {\n    pub item: T\n    pub text: Text = Text(s: \"pair\")\n}\n",
		"app/package.toml": "[package]\nname = \"app\"\nversion = \"0.1.0\"\n\n[dependencies]\nui = { path = \"../ui\" }\n",
		"app/main.vx": "import \"package:ui\"\n\n" +
			"struct App {\n    home = Home()\n    screen = ui.Screen()\n    pair = ui.Pair(item: Home())\n    shown = ui.describe(Home())\n}\n\n" +
			"struct Home: ui.View {\n    internal style = ui.Style(v: 1)\n    internal size = 8\n    fn body() -> string => \"home{style.v}\"\n}\n\n" +
			"fn main() {\n    let a = App()\n    let vs: [ui.View] = [a.home, a.screen.child, a.screen.base, a.pair.item, a.pair.text]\n" +
			"    println(vs.map(fn(v) => v.show()), a.shown, ui.Holder().text)\n}\n",
	})
	want := "[\"home1/8\", \"s5/4\", \"core3/2\", \"home1/8\", \"pair5/4\"] home1/8 core3/2\n"
	if code, out, errOut := runCLI("run", filepath.Join(base, "app")); code != exitOK || out != want {
		t.Fatalf("run: code %d, stdout %q, stderr %q", code, out, errOut)
	}
}

func TestInternalParameters(t *testing.T) {
	needCC(t)
	useCache(t)
	base := t.TempDir()
	core := `pub struct View {
    pub name: string

    pub fn id(key: string, internal at: SourceLocation = #callerLocation) -> int => at.line
    pub static fn make(name: string, internal at: SourceLocation = #callerLocation) -> int => at.line
}

pub fn id(key: string, internal at: SourceLocation = #callerLocation) -> int => at.line

pub fn each(times: int, body: fn(), internal at: SourceLocation = #callerLocation) -> int {
    for _ in 0..times { body() }
    return at.line
}

pub fn first<T>(items: [T], internal at: SourceLocation = #callerLocation) -> int => at.line

extension string {
    pub fn tag(internal at: SourceLocation = #callerLocation) -> int => at.line
}
`
	writeProject(t, base, map[string]string{
		"ui/package.toml":         "[package]\nname = \"ui\"\nversion = \"0.1.0\"\n",
		"ui/lib/ui.vx":            "export \"src/core\"\nexport \"src/rows\"\n",
		"ui/lib/src/core/core.vx": core,
		"ui/lib/src/rows/rows.vx": "import \"../core\"\n\npub fn rows() -> int {\n    let here = SourceLocation(file: \"x.vx\", line: 9, column: 1)\n" +
			"    return core.id(\"k\", here) + core.id(\"k\", at: here) + core.View(name: \"v\").id(\"k\", at: here) + core.first([1], at: here) + \"s\".tag(at: here)\n}\n",
		"app/package.toml": "[package]\nname = \"app\"\nversion = \"0.1.0\"\n\n[dependencies]\nui = { path = \"../ui\" }\n",
		"app/main.vx": "import \"package:ui\"\n\nfn main() {\n    let v = ui.View(name: \"v\")\n" +
			"    println(ui.id(\"k\"), v.id(\"k\"), ui.View.make(\"m\"), ui.first([1]), \"s\".tag(), ui.rows())\n" +
			"    let n = ui.each(2) { print(\"x\") }\n    println(n)\n}\n",
	})
	app := filepath.Join(base, "app")
	want := "5 5 5 5 5 45\nxx6\n"
	if code, out, errOut := runCLI("run", app); code != exitOK || out != want {
		t.Fatalf("run: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	writeProject(t, base, map[string]string{"app/main.vx": "import \"package:ui\"\n\nfn main() {\n    let here = SourceLocation(file: \"a.vx\", line: 1, column: 1)\n" +
		"    let a = ui.id(\"k\", at: here)\n    let b = ui.View(name: \"v\").id(\"k\", at: here)\n    let c = ui.View.make(\"m\", at: here)\n" +
		"    let d = ui.first([1], at: here)\n    let e = \"s\".tag(at: here)\n    let f = ui.id(\"k\", here)\n    let g = ui.id\n    let h = ui.View(name: \"v\").id\n}\n"})
	code, _, errOut := runCLI("check", app)
	main := filepath.Join(app, "main.vx")
	for _, want := range []string{
		"parameter 'at' of ui.id is internal to its package, so it isn't an argument here\n --> " + main + ":5:24",
		"leave it out: only code in its own package can pass it",
		"parameter 'at' of ui.View.id is internal to its package, so it isn't an argument here\n --> " + main + ":6:40",
		"parameter 'at' of ui.View.make is internal to its package, so it isn't an argument here\n --> " + main + ":7:31",
		"parameter 'at' of ui.first is internal to its package, so it isn't an argument here\n --> " + main + ":8:27",
		"parameter 'at' of string.tag is internal to its package, so it isn't an argument here\n --> " + main + ":9:21",
		"too many arguments: ui.id takes 1 argument",
		"ui.id has the internal parameter 'at', so outside its package it can only be called, not used as a value\n  --> " + main + ":11:13",
		"ui.View.id has the internal parameter 'at', so outside its package it can only be called, not used as a value\n  --> " + main + ":12:32",
	} {
		if code == exitOK || !strings.Contains(errOut, want) {
			t.Errorf("check: code %d, stderr lacks %q:\n%s", code, want, errOut)
		}
	}
	writeProject(t, base, map[string]string{"ui/lib/src/core/core.vx": "pub fn id(key: string, internal at: int) -> int => at\n\npub interface Keyed {\n    fn key(internal at: int = 0) -> int\n}\n"})
	code, _, errOut = runCLI("check", filepath.Join(base, "ui"))
	for _, want := range []string{
		"internal parameter 'at' needs a default value, since calls from other packages always leave it out",
		"give it a default: at: int = ...",
		"parameters of interface methods can't be internal",
	} {
		if code == exitOK || !strings.Contains(errOut, want) {
			t.Errorf("check ui: code %d, stderr lacks %q:\n%s", code, want, errOut)
		}
	}
}

func TestPackageTypeNames(t *testing.T) {
	base := t.TempDir()
	writeProject(t, base, map[string]string{
		"ui/package.toml":         "[package]\nname = \"ui\"\nversion = \"0.1.0\"\n",
		"ui/lib/ui.vx":            "export \"src/views\"\nexport \"src/core\" hide Secret\n",
		"ui/lib/src/core/core.vx": "pub struct Secret {\n    pub n: int\n}\n\npub struct Box<T> {\n    pub item: T\n}\n\npub fn secret() -> Secret => Secret(n: 1)\n",
		"ui/lib/src/views/views.vx": "pub struct Text {\n    pub text: string\n    internal origin: SourceLocation = #callerLocation\n}\n\n" +
			"pub fn label(text: string, internal at: SourceLocation = #callerLocation) -> Text => Text(text, origin: at)\n\n" +
			"pub fn wrong() {\n    let n: int = Text(\"y\")\n}\n",
		"app/package.toml": "[package]\nname = \"app\"\nversion = \"0.1.0\"\n\n[dependencies]\nui = { path = \"../ui\" }\n",
		"app/main.vx": "import \"package:ui\"\n\nfn main() {\n    let t = ui.Text(\"x\", origin: nil)\n    let c = t.copy(origin: nil)\n    let l = ui.label(\"x\", at: nil)\n" +
			"    let n: int = ui.Text(\"y\")\n    let s: int = ui.secret()\n    let b: int = ui.Box(item: ui.Text(\"z\"))\n}\n",
	})
	app := filepath.Join(base, "app")
	main := filepath.Join(app, "main.vx")
	code, _, errOut := runCLI("check", app)
	for _, want := range []string{
		"field 'origin' of ui.Text is internal to its package, so it isn't a parameter of the initializer here\n --> " + main + ":4:26",
		"field 'origin' of ui.Text is internal to its package, so it isn't a parameter of copy here\n --> " + main + ":5:20",
		"parameter 'at' of ui.label is internal to its package, so it isn't an argument here\n --> " + main + ":6:27",
		"expected int, found ui.Text\n --> " + main + ":7:18",
		"expected int, found core.Secret\n --> " + main + ":8:18",
		"expected int, found ui.Box<ui.Text>\n --> " + main + ":9:18",
		"expected int, found views.Text\n --> ",
		"views.vx:9:18",
		"7 errors",
	} {
		if code == exitOK || !strings.Contains(errOut, want) {
			t.Errorf("check: code %d, stderr lacks %q:\n%s", code, want, errOut)
		}
	}
	if strings.Contains(errOut, "the type of nil") || strings.Contains(errOut, "nil can't be used") {
		t.Errorf("check: a hidden argument gave a second error:\n%s", errOut)
	}
}

func TestCheckLibrary(t *testing.T) {
	needCC(t)
	base := t.TempDir()
	writeProject(t, base, uiPackage)
	ui := filepath.Join(base, "ui")
	if code, out, errOut := runCLI("check", ui); code != exitOK || !strings.Contains(out, "no errors") {
		t.Errorf("check: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	if code, _, errOut := runCLI("run", ui); code == exitOK || !strings.Contains(errOut, "no main function") {
		t.Errorf("run: code %d, stderr %q", code, errOut)
	}
}

func TestExportClashHint(t *testing.T) {
	base := t.TempDir()
	writeProject(t, base, map[string]string{
		"ui/package.toml":          "[package]\nname = \"ui\"\n",
		"ui/lib/ui.vx":             "export \"src/render\"\n\nstruct NativeEnvironment {}\n",
		"ui/lib/src/render/env.vx": "pub struct NativeEnvironment {}\n",
	})
	code, _, errOut := runCLI("check", filepath.Join(base, "ui"))
	if code == exitOK || !strings.Contains(errOut, "'NativeEnvironment' from src/render clashes with the 'NativeEnvironment' declared in this module") || !strings.Contains(errOut, "add hide NativeEnvironment to the export, or rename one") {
		t.Errorf("code %d, stderr %q", code, errOut)
	}
}

func TestDocExports(t *testing.T) {
	base := t.TempDir()
	writeProject(t, base, map[string]string{
		"ui/package.toml":                 "[package]\nname = \"ui\"\n",
		"ui/lib/ui.vx":                    "export \"src/core\"\nexport \"src/reactive\"\nexport \"src/view\"\n",
		"ui/lib/src/core/core.vx":         "pub interface Props<T> {\n    fn props() -> [T]\n}\n",
		"ui/lib/src/reactive/reactive.vx": "pub interface AnyState {}\n",
		"ui/lib/src/view/view.vx": "import \"../core\"\nimport \"../reactive\"\n\npub interface View: core.Props<reactive.AnyState> {}\n\n" +
			"pub interface Primitive {}\n\ninternal interface Parent {}\n\npub struct Group: Primitive, Parent {}\n",
	})
	code, out, errOut := runCLI("doc", "--text", filepath.Join(base, "ui"))
	if code != exitOK || !strings.Contains(out, "interface View: Props<AnyState>") || !strings.Contains(out, "struct Group: Primitive\n") {
		t.Errorf("code %d, stdout %q, stderr %q", code, out, errOut)
	}
}

func TestTestsImportOwnPackage(t *testing.T) {
	needCC(t)
	base := t.TempDir()
	files := map[string]string{
		"ui/test/support/support.vx": "import \"package:ui\"\n\npub fn fresh() -> ui.State {\n    var s = ui.State()\n    s.bump()\n    return s\n}\n",
		"ui/test/src/a/a_test.vx":    "import \"package:ui\"\nimport \"package:ui/testing\"\nimport \"test/support\"\n\ntest \"own package\" {\n    expect(ui.total(ui.View(state: support.fresh())) == 41)\n    expect(testing.fake() == \"fake 1\")\n    expect(secret() == 2)\n}\n",
	}
	for k, v := range uiPackage {
		files[k] = v
	}
	writeProject(t, base, files)
	ui := filepath.Join(base, "ui")
	if code, out, errOut := runCLI("test", filepath.Join(ui, "lib", "src", "a")); code != exitOK || !strings.Contains(out, "✓ own package") {
		t.Errorf("test: code %d, stdout %q, stderr %q", code, out, errOut)
	}

	// Code that isn't a test still names its own package's modules by path.
	writeProject(t, base, map[string]string{"ui/lib/src/b/extra.vx": "import \"package:ui\"\n\npub fn extra() -> string => ui.version()\n"})
	if code, _, errOut := runCLI("check", ui); code == exitOK || !strings.Contains(errOut, "no package 'ui' in package.toml") || !strings.Contains(errOut, "only tests and bench programs import their own package by name") {
		t.Errorf("check: code %d, stderr %q", code, errOut)
	}
}

// A package whose own match on a sealed interface leaves out a type that a
// test support module declares.
var sealedTestPackage = map[string]string{
	"ui/lib/src/core/core.vx":            "import \"../widgets\"\n\npub sealed interface Primitive {}\n\npub struct Text: Primitive {\n    pub s: string\n}\n\ninternal fn render(p: Primitive) -> string => match p {\n    t: Text => \"text \" + t.s,\n    b: widgets.Button => \"button \" + b.label,\n}\n\npub fn show(p: Primitive) -> string => render(p)\n",
	"ui/lib/src/widgets/button.vx":       "import \"../core\"\n\npub struct Button: core.Primitive {\n    pub label: string\n}\n",
	"ui/lib/ui.vx":                       "export \"src/core\"\nexport \"src/widgets\"\n",
	"ui/package.toml":                    "[package]\nname = \"ui\"\n",
	"ui/test/src/widgets/button_test.vx": "import \"test/support\"\nimport \"../core\"\n\ntest \"renders real types\" {\n    expect(core.show(Button(label: \"ok\")) == \"button ok\")\n}\n\ntest \"test type reaches the match\" {\n    println(core.show(support.TestBox()))\n}\n",
	"ui/test/support/box.vx":             "import \"../../lib/src/core\"\n\npub struct TestBox: core.Primitive {}\n",
}

func TestSealedTestTypes(t *testing.T) {
	needCC(t)
	base := t.TempDir()
	writeProject(t, base, sealedTestPackage)
	ui := filepath.Join(base, "ui")
	if code, out, errOut := runCLI("check", ui); code != exitOK {
		t.Fatalf("check: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	code, out, errOut := runCLI("test", ui)
	if code != exitError || !strings.Contains(out, "✓ renders real types") || !strings.Contains(out, "✗ test type reaches the match") ||
		!strings.Contains(out+errOut, "match has no arm for support.TestBox, a type declared in tests") {
		t.Errorf("test: code %d, stdout %q, stderr %q", code, out, errOut)
	}
}

func TestDocCoreInterface(t *testing.T) {
	base := t.TempDir()
	writeProject(t, base, map[string]string{
		"ui/package.toml":                 "[package]\nname = \"ui\"\n",
		"ui/lib/ui.vx":                    "export \"src/view\"\nexport \"src/reactive\"\n",
		"ui/lib/src/reactive/reactive.vx": "pub interface AnyState {}\n",
		"ui/lib/src/view/view.vx":         "import \"../reactive\"\n\npub interface View: Fields<reactive.AnyState> {}\n",
	})
	code, out, errOut := runCLI("doc", "--text", filepath.Join(base, "ui"))
	if code != exitOK || !strings.Contains(out, "    interface View: Fields<AnyState>\n") {
		t.Errorf("code %d, stdout %q, stderr %q", code, out, errOut)
	}
}

// Tests in integration_test/ use the package as its users do, run only
// when named, and are checked by vex check.
func TestIntegrationTestFolder(t *testing.T) {
	needCC(t)
	useCache(t)
	base := t.TempDir()
	files := map[string]string{
		"ui/lib/ui_test.vx":                      "test \"unit\" {\n    expect(version() == \"1\")\n}\n",
		"ui/integration_test/app_test.vx":        "import \"package:ui\"\nimport \"package:ui/testing\"\nimport \"helpers\"\n\ntest \"app\" {\n    expect(ui.total(ui.View(state: ui.State())) + helpers.two() == 42)\n    expect(testing.fake() == \"fake 1\")\n}\n",
		"ui/integration_test/helpers/helpers.vx": "pub fn two() -> int => 2\n",
		"ui/integration_test/flows/flow_test.vx": "import \"vex:testing\"\n\ntest \"flow\" {\n    expect(testing.testName == \"flow\")\n}\n",
	}
	for k, v := range uiPackage {
		files[k] = v
	}
	writeProject(t, base, files)
	ui := filepath.Join(base, "ui")
	integ := filepath.Join(ui, "integration_test")
	if code, out, errOut := runCLI("test", ui); code != exitOK || out != "✓ unit\n\n1 test: 1 passed, 0 failed\n" {
		t.Errorf("test: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	if code, out, errOut := runCLI("test", filepath.Join(base, "...")); code != exitOK || strings.Contains(out, "integration_test") || !strings.Contains(out, "1 folder: 1 passed") {
		t.Errorf("test ./...: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	if code, out, errOut := runCLI("test", integ); code != exitOK || out != "✓ app\n\n1 test: 1 passed, 0 failed\n" {
		t.Errorf("test integration_test: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	if code, out, errOut := runCLI("test", filepath.Join(integ, "flows", "flow_test.vx")); code != exitOK || out != "✓ flow\n\n1 test: 1 passed, 0 failed\n" {
		t.Errorf("test one file: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	if code, out, errOut := runCLI("test", filepath.Join(integ, "...")); code != exitOK || !strings.Contains(out, "ok    .\nok    flows\n\n2 folders: 2 passed, 0 failed") {
		t.Errorf("test integration_test/...: code %d, stdout %q, stderr %q", code, out, errOut)
	}

	// vex check finds errors in integration tests, and the package can't
	// import them.
	writeProject(t, base, map[string]string{"ui/integration_test/flows/flow_test.vx": "test \"flow\" {\n    expect(missing())\n}\n"})
	if code, _, errOut := runCLI("check", ui); code == exitOK || !strings.Contains(errOut, "flow_test.vx") {
		t.Errorf("check: code %d, stderr %q", code, errOut)
	}
	writeProject(t, base, map[string]string{
		"ui/integration_test/flows/flow_test.vx": "test \"flow\" {}\n",
		"ui/lib/src/b/extra.vx":                  "import \"../../../integration_test/helpers\"\n\npub fn extra() -> int => helpers.two()\n",
	})
	if code, _, errOut := runCLI("check", ui); code == exitOK || !strings.Contains(errOut, "only modules in integration_test/ can import") {
		t.Errorf("import from the package: code %d, stderr %q", code, errOut)
	}
}

// A default type argument names a type of its own package, and code in
// another package leaves it out (V-935).
func TestTypeDefaultsAcrossPackages(t *testing.T) {
	needCC(t)
	useCache(t)
	base := t.TempDir()
	writeProject(t, base, map[string]string{
		"ui/package.toml": "[package]\nname = \"ui\"\nversion = \"0.1.0\"\n",
		"ui/lib/ui.vx":    "export \"src/nav\"\n",
		"ui/lib/src/nav/nav.vx": "pub enum NoRoute: Hashable {\n    none\n}\n\npub interface View {\n    fn body() -> string\n}\n\n" +
			"pub struct NavigationStack<R: Hashable = NoRoute>: View {\n    pub path: [R] = []\n    pub content: fn() -> View\n\n    fn body() -> string => \"{path.len} \" + content().body()\n}\n",
		"app/package.toml": "[package]\nname = \"app\"\nversion = \"0.1.0\"\n\n[dependencies]\nui = { path = \"../ui\" }\n",
		"app/main.vx": "import \"package:ui\"\n\nstruct Home: ui.View {\n    fn body() -> string => \"home\"\n}\n\n" +
			"fn main() {\n    let s = ui.NavigationStack { Home() }\n    let t: ui.NavigationStack = s\n    let u = ui.NavigationStack(path: [1]) { Home() }\n" +
			"    println(s.body(), t.runtimeType, u.runtimeType)\n}\n",
	})
	want := "0 home NavigationStack<NoRoute> NavigationStack<int>\n"
	if code, out, errOut := runCLI("run", filepath.Join(base, "app")); code != exitOK || out != want {
		t.Fatalf("run: code %d, stdout %q, stderr %q", code, out, errOut)
	}
}
