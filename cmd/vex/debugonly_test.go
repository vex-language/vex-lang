package main

import (
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// The package of [TestDebugOnlyFields]: a cell that records where it was
// created in debug builds only.
var debugOnlyPackage = map[string]string{
	"ui/package.toml": "[package]\nname = \"ui\"\nversion = \"0.1.0\"\n",
	"ui/lib/ui.vx": `import "vex:os"

pub struct Cell<T: Equatable>: Identity {
    pub held: T
    pub version: int = 0
    @debugOnly internal origin: SourceLocation = #callerLocation

    /// Returns whether the cell was made on [line], always true in a
    /// release build.
    pub fn madeOn(line: int) -> bool {
        guard os.isDebug else { return true }
        return origin.line == line && origin.file == "main.vx"
    }
}

pub fn copied(c: Cell<int>) -> Cell<int> => c.copy(held: c.held + 1)
`,
	"app/package.toml": "[package]\nname = \"app\"\nversion = \"0.1.0\"\n\n[dependencies]\nui = { path = \"../ui\" }\n",
	"app/main.vx": `import "package:ui"
import "vex:os"
import "vex:runtime"

fn main() {
    let c = ui.Cell(held: 5)
    let d = ui.copied(c)
    println(c.held, d.held, c.madeOn(6), d.madeOn(6), c == d)
    var last = c
    let before = runtime.stats()
    for i in 0..1000 {
        last = ui.Cell(held: i)
    }
    let bytes = runtime.stats().since(before).allocatedBytes
    println(last.held)
    os.stderr.writeln("{bytes / 1000}")
}
`,
}

// A struct's debug-only field is stored in debug builds only: both builds
// of a program using it from another package print the same, and the
// release build's cells are smaller. The default `#callerLocation` gives
// the line of the app that created the cell.
func TestDebugOnlyFields(t *testing.T) {
	needCC(t)
	useCache(t)
	base := t.TempDir()
	writeProject(t, base, debugOnlyPackage)
	app := filepath.Join(base, "app")
	want := "5 6 true true false\n999\n"
	size := map[string]int{}
	for _, mode := range []string{"debug", "release"} {
		exe := filepath.Join(base, mode)
		args := []string{"build", "-o", exe, app}
		if mode == "debug" {
			args = []string{"build", "--debug", "-o", exe, app}
		}
		if code, _, errOut := runCLI(args...); code != exitOK {
			t.Fatalf("%s build: code %d, stderr %q", mode, code, errOut)
		}
		cmd := exec.Command(exe)
		var stderr strings.Builder
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil || string(out) != want {
			t.Fatalf("%s: %v, stdout %q, stderr %q", mode, err, out, stderr.String())
		}
		n, err := strconv.Atoi(strings.TrimSpace(stderr.String()))
		if err != nil {
			t.Fatalf("%s: stderr %q", mode, stderr.String())
		}
		size[mode] = n
	}
	if size["debug"] <= size["release"] {
		t.Errorf("a cell takes %d bytes in a debug build and %d in a release build", size["debug"], size["release"])
	}
	if code, out, errOut := runCLI("run", app); code != exitOK || out != want {
		t.Errorf("run: code %d, stdout %q, stderr %q", code, out, errOut)
	}

	writeProject(t, base, map[string]string{"app/main.vx": `import "package:ui"

fn main() {
    let c = ui.Cell(held: 1, origin: SourceLocation(file: "a.vx", line: 1, column: 1))
    println(c.origin)
}
`})
	code, _, errOut := runCLI("check", app)
	for _, want := range []string{
		"'origin' is a debug-only field of ui.Cell<int>, so it isn't a parameter of the initializer",
		"field 'origin' of ui.Cell<int> is internal to its package",
	} {
		if code == exitOK || !strings.Contains(errOut, want) {
			t.Errorf("check: code %d, stderr lacks %q:\n%s", code, want, errOut)
		}
	}
}

// A struct that a loop keeps on the stack as its iterator still gets its
// debug-only fields in debug builds.
func TestDebugOnlyFieldsOfStackIterator(t *testing.T) {
	needCC(t)
	useCache(t)
	path := writeFile(t, `import "vex:os"

struct Count: Iterable<int> {
    fn iterator() -> Iterator<int> => It(n: 2)
}

struct It: Iterator<int> {
    n: int
    @debugOnly made: SourceLocation = #callerLocation

    fn next() -> int? {
        if os.isDebug { println("made at {made.line}") }
        if n == 0 { return nil }
        n -= 1
        return n
    }
}

fn main() {
    for x in Count() {
        println(x)
    }
}
`)
	debug := "made at 4\n1\nmade at 4\n0\nmade at 4\n"
	for _, tt := range []struct {
		args []string
		want string
	}{
		{nil, debug},
		{[]string{"--debug"}, debug},
		{[]string{"--debug", "--sanitize=address,undefined"}, debug},
	} {
		args := append(append([]string{"run"}, tt.args...), path)
		if code, out, errOut := runCLI(args...); code != exitOK || out != tt.want {
			t.Errorf("run %v: code %d, stdout %q, stderr %q", tt.args, code, out, errOut)
		}
	}
}
