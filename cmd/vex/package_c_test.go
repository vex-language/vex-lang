package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vex-language/vex-lang/compiler/bind"
	"github.com/vex-language/vex-lang/compiler/cc"
	"github.com/vex-language/vex-lang/compiler/modules"
)

// Returns the names of the files in the build cache [dir] matching
// [pattern].
func cached(t *testing.T, dir, pattern string) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, pattern))
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// The C code of path packages, with a bind entry, flags, a target section
// and a package of their own with C, is built into the program and kept
// in the build cache.
func TestPathDependencyC(t *testing.T) {
	needCC(t)
	if err := bind.Available(); err != nil {
		t.Skip(err)
	}
	useCache(t)
	build := filepath.Join(t.TempDir(), "build")
	t.Setenv("VEX_BUILD_CACHE", build)
	base := t.TempDir()
	// The source for the host is Objective-C on a Mac.
	host, hostSrc, hostExtra := "host.c", "#include \"ui.h\"\nint64_t ui_host(void) { return 1; }\n", ""
	if modules.Host().OS == "macos" {
		host, hostExtra = "host.m", "frameworks = [\"Foundation\"]\n"
		hostSrc = "#import <Foundation/Foundation.h>\n#include \"ui.h\"\nint64_t ui_host(void) { return [@[@1] count]; }\n"
	}
	files := map[string]string{
		"ui/package.toml": "[package]\nname = \"ui\"\nversion = \"0.1.0\"\n\n[dependencies]\nwidgets = { path = \"../widgets\" }\n\n" +
			"[c]\nsources = [\"native/util.c\"]\nflags = [\"-Inative/include\", \"-DUI_SCALE=3\"]\n" +
			"bind = [{ header = \"native/include/ui.h\", prefix = \"ui_,UI_\", out = \"bound.vx\" }]\n\n" +
			"[c." + modules.Host().OS + "]\nsources = [\"native/" + host + "\"]\n" + hostExtra,
		"ui/native/include/ui.h":   "#include <stdint.h>\n#define UI_VERSION 7\nint64_t ui_scale(int64_t x);\nint64_t ui_version(void);\nint64_t ui_host(void);\n",
		"ui/native/include/conf.h": "#define UI_EXTRA 0\n",
		"ui/native/util.c":         "#include \"ui.h\"\n#include \"conf.h\"\nstatic int64_t twice(int64_t x) { return 2 * x; }\nint64_t ui_scale(int64_t x) { return twice(x) * UI_SCALE + UI_EXTRA; }\nint64_t ui_version(void) { return UI_VERSION; }\n",
		"ui/native/" + host:        hostSrc,
		"ui/ui.vx":                 "import \"package:widgets\"\n\npub fn show(x: int) -> string => widgets.boxed(\"{ui_scale(x)} v{ui_version()}/{UI_VERSION} host {ui_host()}\")\n",
		// Another util.c, whose static function has the same name.
		"widgets/package.toml": "[package]\nname = \"widgets\"\nversion = \"0.1.0\"\n\n[c]\nsources = [\"util.c\"]\nflags = [\"-O1\"]\n",
		"widgets/util.c":       "#include <stdint.h>\nstatic int64_t twice(int64_t x) { return x + x + 1; }\nint64_t widgets_pad(int64_t x) { return twice(x); }\n",
		"widgets/widgets.vx":   "extern fn widgets_pad(x: int) -> int\n\npub fn boxed(s: string) -> string => \"[{widgets_pad(1)}] \" + s\n",
		"app/package.toml":     "[package]\nname = \"app\"\nversion = \"0.1.0\"\n\n[dependencies]\nui = { path = \"../ui\" }\n\n[c]\nflags = [\"-DUI_SCALE=100\"]\n",
		"app/main.vx":          "import \"package:ui\"\n\nfn main() {\n    println(ui.show(5))\n}\n",
	}
	writeProject(t, base, files)
	app := filepath.Join(base, "app")
	code, out, errOut := runCLI("run", app)
	if code != exitOK || out != "[3] 30 v7/7 host 1\n" {
		t.Fatalf("run: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	if !strings.Contains(errOut, filepath.Join("ui", "bound.vx")+" from its C header") {
		t.Errorf("stderr %q", errOut)
	}
	if gen, err := os.ReadFile(filepath.Join(base, "ui", "bound.vx")); err != nil || !strings.Contains(string(gen), "pub extern fn ui_scale(x: int) -> int\n") {
		t.Errorf("bound.vx: %v\n%s", err, gen)
	}
	ui, widgets := cached(t, build, "pkg-ui-util-*.o"), cached(t, build, "pkg-widgets-util-*.o")
	if len(ui) != 1 || len(widgets) != 1 || len(cached(t, build, "pkg-ui-host-*.o")) != 1 {
		t.Fatalf("objects: %q %q", ui, widgets)
	}
	info, _ := os.Stat(ui[0])

	// A second build reuses the objects and the bound file.
	code, out, errOut = runCLI("run", app)
	if code != exitOK || out != "[3] 30 v7/7 host 1\n" || strings.Contains(errOut, "wrote") {
		t.Fatalf("second run: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	if again, _ := os.Stat(ui[0]); len(cached(t, build, "pkg-ui-util-*.o")) != 1 || !again.ModTime().Equal(info.ModTime()) {
		t.Errorf("the object was compiled again")
	}

	// A header that only the C includes still makes a new object.
	writeProject(t, base, map[string]string{"ui/native/include/conf.h": "#define UI_EXTRA 1\n"})
	code, out, errOut = runCLI("run", app)
	if code != exitOK || out != "[3] 31 v7/7 host 1\n" || strings.Contains(errOut, "wrote") {
		t.Fatalf("after a header edit: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	// The bound header changes the declarations too.
	writeProject(t, base, map[string]string{"ui/native/include/ui.h": strings.Replace(files["ui/native/include/ui.h"], "7", "8", 1)})
	code, out, errOut = runCLI("run", app)
	if code != exitOK || out != "[3] 31 v8/8 host 1\n" || !strings.Contains(errOut, "wrote") {
		t.Fatalf("after a bound header edit: code %d, stdout %q, stderr %q", code, out, errOut)
	}

	// A missing source names the package.
	os.Remove(filepath.Join(base, "widgets", "util.c"))
	code, _, errOut = runCLI("check", app)
	if code != exitError || !strings.Contains(errOut, "C source 'util.c' of package 'widgets' not found") {
		t.Errorf("missing source: code %d, stderr %q", code, errOut)
	}
}

// A package from git with C code and a bind entry whose file it doesn't
// hold gets the file in the build cache, leaving the package cache as
// it was.
func TestGitDependencyC(t *testing.T) {
	needCC(t)
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not found")
	}
	if err := bind.Available(); err != nil {
		t.Skip(err)
	}
	config := filepath.Join(t.TempDir(), "gitconfig")
	os.WriteFile(config, nil, 0o644)
	t.Setenv("GIT_CONFIG_GLOBAL", config)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	useCache(t)
	build := filepath.Join(t.TempDir(), "build")
	t.Setenv("VEX_BUILD_CACHE", build)

	mathURL := gitRepo(t, "v0.1.0", map[string]string{
		"package.toml": "[package]\nname = \"cmath\"\n\n[c]\nsources = [\"src/cmath.c\"]\nheaders = [\"src/cmath.h\"]\n",
		"src/cmath.h":  "#define CMATH_BASE 40\n",
		"src/cmath.c":  "#include <stdint.h>\n#include \"cmath.h\"\nint64_t cmath_base(void) { return CMATH_BASE; }\n",
		"cmath.vx":     "extern fn cmath_base() -> int\nextern const CMATH_BASE: int\n\npub fn base() -> int => cmath_base() + CMATH_BASE - 40\n",
	})
	geomURL := gitRepo(t, "v0.2.0", map[string]string{
		"package.toml": "[package]\nname = \"geom\"\n\n[dependencies]\ncmath = { git = \"" + mathURL + "\", version = \"0.1\" }\n\n" +
			"[c]\nsources = [\"native/geom.c\"]\nbind = [{ header = \"native/geom.h\", prefix = \"geom_\", out = \"gen/geom.vx\" }]\n",
		"native/geom.h": "#include <stdint.h>\nint64_t geom_area(int64_t w, int64_t h);\n",
		"native/geom.c": "#include \"geom.h\"\nint64_t geom_area(int64_t w, int64_t h) { return w * h; }\n",
		"geom.vx":       "import \"package:cmath\"\nimport \"gen\"\n\npub fn area(w: int, h: int) -> int => gen.geom_area(w, h) + cmath.base()\n",
		"gen/keep.vx":   "",
	})
	app := t.TempDir()
	writeProject(t, app, map[string]string{
		"package.toml": "[package]\nname = \"app\"\n",
		"main.vx":      "import \"package:geom\"\n\nfn main() {\n    println(geom.area(2, 3))\n}\n",
	})
	wd, _ := os.Getwd()
	if err := os.Chdir(app); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(wd)
	if code, _, errOut := runCLI("get", geomURL); code != exitOK {
		t.Fatalf("get: code %d, stderr %q", code, errOut)
	}
	for i := 0; i < 2; i++ {
		code, out, errOut := runCLI("run")
		if code != exitOK || out != "46\n" || strings.Contains(errOut, "wrote") {
			t.Fatalf("run %d: code %d, stdout %q, stderr %q", i, code, out, errOut)
		}
	}
	if kept := cached(t, build, "bind-*-geom.vx"); len(kept) != 1 {
		t.Errorf("bound files in the build cache: %q", kept)
	}
	filepath.WalkDir(os.Getenv("VEX_CACHE"), func(p string, d os.DirEntry, err error) error {
		if err == nil && d.Name() == "geom.vx" && filepath.Base(filepath.Dir(p)) == "gen" {
			t.Errorf("the bound file was written into the package cache: %s", p)
		}
		return nil
	})
	if len(cached(t, build, "pkg-geom-geom-*.o")) != 1 || len(cached(t, build, "pkg-cmath-cmath-*.o")) != 1 {
		t.Errorf("objects: %q", cached(t, build, "pkg-*.o"))
	}
}

// Package C, the project's C and the generated C see VEX_DEBUG exactly
// when `os.isDebug` is true, and debug and release objects of a package
// are kept apart in the build cache.
func TestPackageCDebug(t *testing.T) {
	needCC(t)
	useCache(t)
	build := filepath.Join(t.TempDir(), "build")
	t.Setenv("VEX_BUILD_CACHE", build)
	base := t.TempDir()
	check := "#include <stdint.h>\n#ifdef VEX_DEBUG\n#define ON VEX_DEBUG\n#else\n#define ON 0\n#endif\n"
	writeProject(t, base, map[string]string{
		"dbg/package.toml": "[package]\nname = \"dbg\"\nversion = \"0.1.0\"\n\n[c]\nsources = [\"dbg.c\"]\n",
		"dbg/dbg.c":        check + "int64_t dbg_on(void) { return ON; }\n",
		"dbg/dbg.vx":       "extern fn dbg_on() -> int\n\npub fn on() -> int => dbg_on()\n",
		"app/package.toml": "[package]\nname = \"app\"\nversion = \"0.1.0\"\n\n[dependencies]\ndbg = { path = \"../dbg\" }\n\n[c]\nsources = [\"app.c\"]\n",
		"app/app.c":        check + "int64_t app_on(void) { return ON; }\n",
		"app/main.vx": "import \"package:dbg\"\n\nextern fn app_on() -> int\n\nfn main() {\n    println(\"{dbg.on()} {app_on()}\")\n}\n\n" +
			"test \"debug\" {\n    println(\"debug {dbg.on()} {app_on()}\")\n}\n",
	})
	app := filepath.Join(base, "app")
	if code, out, errOut := runCLI("run", app); code != exitOK || out != "1 1\n" {
		t.Fatalf("run: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	exe := filepath.Join(t.TempDir(), "app")
	if code, _, errOut := runCLI("build", app, "-o", exe); code != exitOK {
		t.Fatalf("build: code %d, stderr %q", code, errOut)
	}
	if out, err := exec.Command(cc.Executable(exe)).Output(); err != nil || string(out) != "0 0\n" {
		t.Errorf("build: output %q, %v", out, err)
	}
	if code, out, errOut := runCLI("test", app); code != exitOK || !strings.Contains(out, "debug 1 1\n") {
		t.Errorf("test: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	if code, out, errOut := runCLI("test", "--release", app); code != exitOK || !strings.Contains(out, "debug 0 0\n") {
		t.Errorf("test --release: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	if objs := cached(t, build, "pkg-dbg-dbg-*.o"); len(objs) != 2 {
		t.Errorf("objects: %q", objs)
	}
}

// A package's object is compiled again when a file its C includes
// changes, whatever the file's name or folder, and the program sees the
// change.
func TestPackageCIncludedFiles(t *testing.T) {
	needCC(t)
	useCache(t)
	build := filepath.Join(t.TempDir(), "build")
	t.Setenv("VEX_BUILD_CACHE", build)
	base := t.TempDir()
	files := map[string]string{
		"table/package.toml": "[package]\nname = \"table\"\nversion = \"0.1.0\"\n\n[c]\nsources = [\"native/table.c\"]\n",
		"table/native/table.c": "#include <stdint.h>\n#include \"include/sub/scale.h\"\n" +
			"static const int64_t rows[] = {\n#include \"table.def\"\n};\n" +
			"int64_t table_sum(void) {\n    int64_t s = 0;\n    for (unsigned i = 0; i < sizeof rows / sizeof rows[0]; i++) s += rows[i];\n    return s * SCALE + EXTRA;\n}\n" +
			"#include \"extra.inc\"\n",
		"table/native/table.def":           "1,\n2,\n",
		"table/native/extra.inc":           "int64_t table_extra(void) { return 5; }\n",
		"table/native/include/sub/scale.h": "#define SCALE 10\n#define EXTRA 0\n",
		"table/table.vx":                   "extern fn table_sum() -> int\nextern fn table_extra() -> int\n\npub fn show() -> string => \"{table_sum()} {table_extra()}\"\n",
		"app/package.toml":                 "[package]\nname = \"app\"\nversion = \"0.1.0\"\n\n[dependencies]\ntable = { path = \"../table\" }\n",
		"app/main.vx":                      "import \"package:table\"\n\nfn main() {\n    println(table.show())\n}\n",
	}
	writeProject(t, base, files)
	app := filepath.Join(base, "app")
	steps := []struct{ file, text, want string }{
		{"", "", "30 5\n"},
		{"table/native/table.def", "1,\n2,\n4,\n", "70 5\n"},
		{"table/native/extra.inc", "int64_t table_extra(void) { return 6; }\n", "70 6\n"},
		{"table/native/include/sub/scale.h", "#define SCALE 100\n#define EXTRA 1\n", "701 6\n"},
	}
	for _, s := range steps {
		if s.file != "" {
			writeProject(t, base, map[string]string{s.file: s.text})
		}
		code, out, errOut := runCLI("run", app)
		if code != exitOK || out != s.want {
			t.Fatalf("after writing %q: code %d, stdout %q, stderr %q", s.file, code, out, errOut)
		}
	}
	if objs := cached(t, build, "pkg-table-table-*.o"); len(objs) != len(steps) {
		t.Errorf("objects %q", objs)
	}
}
