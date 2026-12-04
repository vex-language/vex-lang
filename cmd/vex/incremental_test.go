package main

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/vex-language/vex-lang/compiler/cc"
)

// A project of three modules: main, prices and labels.
var shopProject = map[string]string{
	"package.toml":     "[package]\nname = \"shop\"\nversion = \"0.1.0\"\n",
	"main.vx":          "import \"prices\"\nimport \"labels\"\n\nfn main() {\n    println(labels.label(prices.total([3, 4])))\n}\n",
	"prices/prices.vx": "/// Returns the sum of [items].\npub fn total(items: [int]) -> int {\n    var sum = 0\n    for i in items {\n        sum += i\n    }\n    return sum\n}\n",
	"labels/labels.vx": "/// Returns the label showing [n].\npub fn label(n: int) -> string => \"total {n}\"\n",
}

// Builds the project in [dir] as `vex build --debug` does, runs it and
// returns what it printed and how many translation units the build
// compiled and reused.
func buildShop(t *testing.T, dir string) (string, cc.UnitStats) {
	t.Helper()
	prog, info, code := load(dir, io.Discard)
	if code != exitOK {
		t.Fatalf("loading the project: code %d", code)
	}
	opts := prog.CCOptions()
	opts.Debug = true
	var stats cc.UnitStats
	opts.Stats = &stats
	exe := filepath.Join(t.TempDir(), "shop")
	src := generateUnits(prog, info, genOptions(prog, info, true, opts), &opts)
	if err := cc.CompileWith(src, exe, opts); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(exe).Output()
	if err != nil {
		t.Fatalf("running the program: %v", err)
	}
	return string(out), stats
}

// A debug build compiles the unit of the module that changed and reuses
// the objects of the others.
func TestIncrementalBuild(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("debug builds compile units on their own on macOS and iOS")
	}
	needCC(t)
	t.Setenv("VEX_BUILD_CACHE", filepath.Join(t.TempDir(), "build"))
	t.Setenv("VEX_INCREMENTAL", "")
	t.Setenv("VEX_CFLAGS", "")
	dir := t.TempDir()
	writeProject(t, dir, shopProject)
	out, first := buildShop(t, dir)
	if out != "total 7\n" || first.Reused != 0 || first.Compiled < 4 {
		t.Fatalf("first build: %q, %+v", out, first)
	}
	if out, stats := buildShop(t, dir); out != "total 7\n" || stats.Compiled != 0 || stats.Reused != first.Compiled {
		t.Errorf("unchanged: %q, %+v", out, stats)
	}

	// Changing a function's body changes only its module's unit.
	path := filepath.Join(dir, "labels", "labels.vx")
	src, _ := os.ReadFile(path)
	if err := os.WriteFile(path, []byte(strings.Replace(string(src), "total {n}", "sum {n}", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, stats := buildShop(t, dir); out != "sum 7\n" || stats.Compiled != 1 || stats.Reused != first.Compiled-1 {
		t.Errorf("after editing labels: %q, %+v", out, stats)
	}

	// The flags are part of each object's key.
	t.Setenv("VEX_CFLAGS", "-DSHOP_EXTRA=1")
	if out, stats := buildShop(t, dir); out != "sum 7\n" || stats.Reused != 0 {
		t.Errorf("with other flags: %q, %+v", out, stats)
	}
}

// The C of a program's units is the same from one build to the next.
func TestUnitsAreDeterministic(t *testing.T) {
	dir := t.TempDir()
	writeProject(t, dir, shopProject)
	units := func() *cc.Units {
		prog, info, code := load(dir, io.Discard)
		if code != exitOK {
			t.Fatalf("loading the project: code %d", code)
		}
		opts := prog.CCOptions()
		generateUnits(prog, info, genOptions(prog, info, true, opts), &opts)
		return opts.Split
	}
	a, b := units(), units()
	if a.Header != b.Header || len(a.Units) != len(b.Units) {
		t.Fatal("the declarations or the units differ")
	}
	for i := range a.Units {
		if a.Units[i] != b.Units[i] {
			t.Errorf("unit %s differs", a.Units[i].Name)
		}
	}
}

// A static library built from translation units keeps the program's and
// the runtime's own symbols hidden, as one built from one unit does, so
// they can't clash with the app's.
func TestIncrementalArchiveSymbols(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("debug builds compile units on their own on macOS and iOS")
	}
	needCC(t)
	t.Setenv("VEX_BUILD_CACHE", filepath.Join(t.TempDir(), "build"))
	t.Setenv("VEX_INCREMENTAL", "")
	path := writeFile(t, "export fn twice(n: int) -> int => n * 2\n\nfn main() {}\n")
	var libs [2][]string
	for i, mode := range []string{"--debug", "--opt=3"} {
		out := filepath.Join(t.TempDir(), "lib")
		if code, stdout, errOut := runCLI("build", path, "--archive", mode, "-o", out); code != exitOK {
			t.Fatalf("%s: code %d, stdout %q, stderr %q", mode, code, stdout, errOut)
		}
		libs[i] = symbols(t, "-gU", out+".a")
	}
	if !slices.Equal(libs[0], libs[1]) || !slices.Contains(libs[0], "_twice") {
		t.Errorf("the debug library defines %q, the optimized one %q", libs[0], libs[1])
	}
}
