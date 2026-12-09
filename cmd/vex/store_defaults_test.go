package main

import (
	"os/exec"
	"path/filepath"
	"testing"
)

// Checks that an executable builds and runs when a view's field default
// passes a store to a generic struct of another package, and the store,
// from another module or from that package, has untyped fields whose
// defaults are generic too.
func TestStoreDefaultsAcrossPackages(t *testing.T) {
	needCC(t)
	useCache(t)
	base := t.TempDir()
	writeProject(t, base, map[string]string{
		"ui/package.toml": "[package]\nname = \"ui\"\nversion = \"0.1.0\"\n",
		"ui/ui.vx": `pub struct State<T> {
    pub(init) held: T

    pub get value -> T => held
}

pub struct Text {
    pub text: string
}
`,
		"ui/state/state.vx": `pub interface Store {}

pub struct Cell<T: Equatable> {
    pub(init) held: T
    stamp: int = 0

    pub get value -> T => held
}

pub struct Prefs: Store {
    pub let dark = Cell(false)
    pub let size = Cell(12)
}
`,
		"app/package.toml": "[package]\nname = \"app\"\nversion = \"0.1.0\"\n\n[dependencies]\nui = { path = \"../ui\" }\n",
		"app/lib/state/s.vx": `import "package:ui/state"

pub struct S: Store {
    pub let n = Cell(0)
    pub let label = Cell("count")
}
`,
		"app/lib/views/v.vx": `import "package:ui"
import "package:ui/state" as uistate
import "../state"

pub struct V {
    s = State(S())
    p = State(uistate.Prefs())

    pub fn body() -> Text => Text("{s.value.label.value} {s.value.n.value} {p.value.dark.value} {p.value.size.value}")
}
`,
		"app/main.vx": `import "lib/views"

fn main() {
    println(views.V().body().text)
}
`,
	})
	app := filepath.Join(base, "app")
	exe := filepath.Join(t.TempDir(), "app")
	if code, _, errOut := runCLI("build", app, "-o", exe); code != exitOK {
		t.Fatalf("build: code %d, stderr %q", code, errOut)
	}
	if out, err := exec.Command(exe).Output(); err != nil || string(out) != "count 0 false 12\n" {
		t.Errorf("run: %q, %v", out, err)
	}
}
