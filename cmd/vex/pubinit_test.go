package main

import (
	"path/filepath"
	"strings"
	"testing"
)

// Checks that another package creates a struct through its pub(init)
// fields, an internal one included, but can't read them or change them
// with copy.
func TestPubInitFromPackage(t *testing.T) {
	needCC(t)
	useCache(t)
	base := t.TempDir()
	files := map[string]string{
		"state/package.toml": "[package]\nname = \"state\"\nversion = \"0.1.0\"\n",
		"state/lib/state.vx": `pub struct Cell<T: Equatable> {
    reads: int = 0
    pub(init) held: T
    internal pub(init) tag: string = "none"

    pub get value -> T {
        reads += 1
        return held
    }
    pub fn set(next: T) { held = next }
    pub fn show() -> string => "{held} {tag} {reads}"
}
`,
		"app/package.toml": "[package]\nname = \"app\"\nversion = \"0.1.0\"\n\n[dependencies]\nstate = { path = \"../state\" }\n",
		"app/main.vx": `import "package:state"

struct Counter {
    count = Cell(0)
}

fn main() {
    let c = Counter()
    c.count.set(c.count.value + 1)
    println(c.count.show(), c.count.copy().value)
    println(Cell("a", tag: "t").show(), state.Cell(held: [1]).value)
}
`,
	}
	writeProject(t, base, files)
	app := filepath.Join(base, "app")
	code, out, errOut := runCLI("run", app)
	if want := "1 none 1 1\na t 0 [1]\n"; code != exitOK || out != want {
		t.Fatalf("exit %d, got %q, want %q\n%s", code, out, want, errOut)
	}
	writeProject(t, base, map[string]string{"app/main.vx": `import "package:state"

fn main() {
    let c = Cell(0)
    println(c.held, c.tag, c.copy(held: 1).value)
}
`})
	code, _, errOut = runCLI("check", app)
	if code == exitOK {
		t.Fatal("reading pub(init) fields of another package passed the check")
	}
	for _, want := range []string{"5:15", "5:23", "5:35"} {
		if !strings.Contains(errOut, "main.vx:"+want) {
			t.Errorf("no error at %s in:\n%s", want, errOut)
		}
	}
}
