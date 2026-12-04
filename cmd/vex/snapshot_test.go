package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The program whose state the snapshot tests carry from one build to the
// next: `save <file>` writes a snapshot of its state and `load <file>`
// restores it, printing nil when the bytes don't fit this build.
const snapshotApp = `import "vex:fs"
import "vex:os"
import "vex:runtime/reload"

struct Item {
    name: string
    done: bool
}

enum Filter {
    all
    matching(text: string)
}

struct Node {
    label: string
    next: Node?
}

struct State {
    count: int
    items: [Item]
    filter: Filter
    loop: Node
}

fn main() throws {
    let args = os.args()
    if args[0] == "save" {
        let a = Node(label: "a", next: nil)
        a.next = Node(label: "b", next: a)
        let first = Item(name: "milk", done: true)
        let s = State(count: 2, items: [first, first, Item(name: "eggs", done: false)], filter: Filter.matching(text: "m"), loop: a)
        guard let bytes = reload.snapshot(s) else {
            println("refused")
            return
        }
        try fs.writeBytes(args[1], bytes)
        println("saved")
        return
    }
    guard let s = reload.restore<State>(try fs.readBytes(args[1])) else {
        println("nil")
        return
    }
    let b = s.loop.next ?? s.loop
    println(s.count, s.items.len, s.items[0].name, s.items[0] === s.items[1], s.filter, b.label, b.next === s.loop)
}
`

// Builds [src] as a debug program and returns the executable's path.
func buildSnapshotApp(t *testing.T, dir, name, src string) string {
	t.Helper()
	path := filepath.Join(dir, name+".vx")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, name)
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	if code, out, errOut := runCLI("build", path, "--debug", "-o", exe); code != exitOK {
		t.Fatalf("%s: code %d, stdout %q, stderr %q", name, code, out, errOut)
	}
	return exe
}

// Runs a program built by [buildSnapshotApp] with [args] and the
// collector running at every allocation, and returns its output.
func runSnapshotApp(t *testing.T, exe string, args ...string) string {
	t.Helper()
	cmd := exec.Command(exe, args...)
	cmd.Env = append(os.Environ(), "VEX_GC_STRESS=1", "VEX_GC_VERIFY=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %q: %v\n%s", exe, args, err, out)
	}
	return string(out)
}

// A snapshot written by one build restores in another build of the same
// types, whatever else changed, and gives nil once a type it holds has
// changed shape.
func TestSnapshotAcrossBuilds(t *testing.T) {
	needCC(t)
	dir := t.TempDir()
	snap := filepath.Join(dir, "state.snap")
	if got := runSnapshotApp(t, buildSnapshotApp(t, dir, "a", snapshotApp), "save", snap); got != "saved\n" {
		t.Fatalf("save: %q", got)
	}
	restored := "2 3 milk true Filter.matching(text: \"m\") b true\n"
	for _, tt := range []struct {
		name, from, to, want string
	}{
		{"same", "", "", restored},
		{"unrelated", "fn main() throws {", "fn helper() -> int => 1\n\nfn main() throws {", restored},
		{"renamed", "name", "title", "nil\n"},
		{"added", "    done: bool\n", "    done: bool\n    due: int = 0\n", "nil\n"},
		{"reordered", "    name: string\n    done: bool\n", "    done: bool\n    name: string\n", "nil\n"},
		{"retyped", "    count: int\n", "    count: float\n", "nil\n"},
		{"case", "matching", "containing", "nil\n"},
		{"deep", "    label: string\n", "    label: string\n    weight: int = 1\n", "nil\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			src := snapshotApp
			if tt.from != "" {
				if !strings.Contains(src, tt.from) {
					t.Fatalf("the program has no %q", tt.from)
				}
				src = strings.ReplaceAll(src, tt.from, tt.to)
			}
			if got := runSnapshotApp(t, buildSnapshotApp(t, dir, tt.name, src), "load", snap); got != tt.want {
				t.Errorf("load: %q, want %q", got, tt.want)
			}
		})
	}
}

// A release build compiles the calls to stubs, so a framework that only
// calls them under os.isDebug still builds for release.
func TestSnapshotReleaseStubs(t *testing.T) {
	needCC(t)
	src := "import \"vex:runtime/reload\"\n\nfn main() {\n    let b = reload.snapshot([1, 2])\n    let r: [int]? = reload.restore(Bytes([1]))\n    println(reload.shapeOf<int>(), b == nil, r == nil)\n}\n"
	path := writeFile(t, src)
	exe := filepath.Join(t.TempDir(), "app")
	if code, _, errOut := runCLI("build", path, "-o", exe); code != exitOK {
		t.Fatalf("release build: code %d, stderr %q", code, errOut)
	}
	if out, err := exec.Command(exe).Output(); err != nil || string(out) != "0 true true\n" {
		t.Errorf("release: %q, %v", out, err)
	}
	if code, out, errOut := runCLI("run", path); code != exitOK || strings.HasPrefix(out, "0 ") || !strings.HasSuffix(out, " false true\n") {
		t.Errorf("debug: code %d, stdout %q, stderr %q", code, out, errOut)
	}
}

// The library both reloadable builds come from: the second build adds a
// function, as an edit during hot reload would.
const snapshotLib = `import "vex:fs"
import "vex:os"
import "vex:runtime/reload"

struct Counter {
    taps: int
    history: [int]
}

var counter = Counter(taps: 0, history: [])

export fn app_tap() -> int {
    counter.taps += 1
    counter.history.push(counter.taps * 10)
    return counter.taps
}

export fn app_save() -> bool {
    guard let bytes = reload.snapshot(counter), let path = os.env("SNAPSHOT") else {
        return false
    }
    return (try? write(path, bytes)) ?? false
}

fn write(path: string, bytes: Bytes) throws -> bool {
    try fs.writeBytes(path, bytes)
    return true
}

export fn app_restore() -> bool {
    guard let path = os.env("SNAPSHOT"), let bytes = try? fs.readBytes(path), let c = reload.restore<Counter>(bytes) else {
        return false
    }
    counter = c
    return true
}

export fn app_history() -> int => counter.history.len

fn main() {}
`

// Hot reload as an app does it: the first library saves its state and
// stops, and the second, a later build loaded into the same process,
// restores it.
const snapshotHost = `#include <dlfcn.h>
#include <stdbool.h>
#include <stdint.h>
#include <stdio.h>

static void *load(const char *path) {
    void *lib = dlopen(path, RTLD_NOW | RTLD_LOCAL);
    if (!lib) printf("dlopen: %s\n", dlerror());
    return lib;
}

int main(int argc, char **argv) {
    void *one = load(argv[1]);
    if (!one) return 1;
    ((void (*)(void))dlsym(one, "vex_start"))();
    int64_t (*tap)(void) = (int64_t (*)(void))dlsym(one, "app_tap");
    tap();
    tap();
    printf("taps %lld\n", (long long)tap());
    printf("saved %d\n", ((bool (*)(void))dlsym(one, "app_save"))());
    ((void (*)(void))dlsym(one, "vex_stop"))();
    dlclose(one);

    void *two = load(argv[2]);
    if (!two) return 1;
    ((void (*)(void))dlsym(two, "vex_start"))();
    printf("restored %d\n", ((bool (*)(void))dlsym(two, "app_restore"))());
    printf("taps %lld\n", (long long)((int64_t (*)(void))dlsym(two, "app_tap"))());
    printf("history %lld\n", (long long)((int64_t (*)(void))dlsym(two, "app_history"))());
    ((void (*)(void))dlsym(two, "vex_stop"))();
    return 0;
}
`

func TestSnapshotReloadableLibraries(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("reloadable libraries are for macOS and iOS")
	}
	needCC(t)
	useCache(t)
	t.Setenv("VEX_BUILD_CACHE", filepath.Join(t.TempDir(), "build"))
	var libs []string
	for i, src := range []string{snapshotLib, strings.Replace(snapshotLib, "fn main() {}", "fn unused() -> int => 2\n\nfn main() {}", 1)} {
		base := filepath.Join(t.TempDir(), "app")
		writeProject(t, base, map[string]string{
			"package.toml": "[package]\nname = \"app\"\nversion = \"0.1.0\"\n",
			"main.vx":      src,
		})
		out := t.TempDir()
		if code, stdout, errOut := runCLI("build", base, "--reloadable", "--debug", "-o", out); code != exitOK {
			t.Fatalf("build %d: code %d, stdout %q, stderr %q", i+1, code, stdout, errOut)
		}
		libs = append(libs, filepath.Join(out, "libapp.dylib"))
	}
	dir := t.TempDir()
	exe := buildHost(t, dir, "host", snapshotHost, "-force_load", filepath.Join(filepath.Dir(libs[0]), "libapp-host.a"))
	cmd := exec.Command(exe, libs[0], libs[1])
	cmd.Env = append(os.Environ(), "SNAPSHOT="+filepath.Join(dir, "state.snap"), "VEX_GC_STRESS=1")
	if got, err := cmd.CombinedOutput(); err != nil || string(got) != "taps 3\nsaved 1\nrestored 1\ntaps 4\nhistory 4\n" {
		t.Errorf("host: %v\n%s", err, got)
	}
}
