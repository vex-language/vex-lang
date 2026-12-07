package main

import (
	"path/filepath"
	"testing"
)

// Checks that a generic struct of another package freezes the collection
// it holds in debug builds, and nothing in others.
func TestFreezeFromPackage(t *testing.T) {
	needCC(t)
	useCache(t)
	base := t.TempDir()
	writeProject(t, base, map[string]string{
		"state/package.toml": "[package]\nname = \"state\"\nversion = \"0.1.0\"\n",
		"state/lib/state.vx": `import "vex:os"

pub struct Cell<T: Equatable> {
    pub private(set) value: T

    init {
        if os.isDebug {
            freeze(value)
        }
    }
}
`,
		"app/package.toml": "[package]\nname = \"app\"\nversion = \"0.1.0\"\n\n[dependencies]\nstate = { path = \"../state\" }\n",
		"app/main.vx": `import "package:state"

struct Freezable: Equatable {
    xs: [int]
}

fn main() {
    let some: [int]? = [1]
    println(Cell([1]).value.isFrozen, Cell(["a": 1]).value.isFrozen, Cell(some).value?.isFrozen ?? false)
    println(Cell(1).value, Cell("s").value, Cell(Freezable(xs: [2])).value.xs.isFrozen)
}
`,
	})
	app := filepath.Join(base, "app")
	if code, out, errOut := runCLI("run", app); code != exitOK || out != "true true true\n1 s false\n" {
		t.Errorf("debug: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	exe := filepath.Join(base, "app.exe")
	if code, _, errOut := runCLI("build", "-o", exe, app); code != exitOK {
		t.Fatalf("build: code %d, stderr %q", code, errOut)
	}
	if out, _, code := runHost(t, exe); code != 0 || out != "false false false\n1 s false\n" {
		t.Errorf("release: code %d, stdout %q", code, out)
	}
}
