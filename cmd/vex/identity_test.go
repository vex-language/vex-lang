package main

import (
	"path/filepath"
	"testing"
)

// Checks that a package's state types that list Identity, one generic
// over an unconstrained T, give an app's views a derived == that compares
// them by identity.
func TestIdentityAcrossPackages(t *testing.T) {
	needCC(t)
	useCache(t)
	base := t.TempDir()
	writeProject(t, base, map[string]string{
		"ui/package.toml": "[package]\nname = \"ui\"\nversion = \"0.1.0\"\n",
		"ui/ui.vx": `pub interface AnyState: Identity {
    fn reset()
}

pub struct State<T>: AnyState {
    pub value: T
    pub(init) initial: T

    pub static fn of(v: T) -> State<T> => State(value: v, initial: v)

    pub fn reset() { value = initial }
}

pub struct Binding<T>: Identity {
    pub get: fn() -> T
}

pub fn same<T: Identity>(a: T, b: T) -> bool => a == b
`,
		"app/package.toml": "[package]\nname = \"app\"\nversion = \"0.1.0\"\n\n[dependencies]\nui = { path = \"../ui\" }\n",
		"app/main.vx": `import "package:ui"

struct Thing {
    name: string
}

struct Row: Equatable {
    label: string
    thing: ui.State<Thing>
    pick: ui.Binding<Thing>
    any: ui.AnyState
}

fn main() {
    let s = ui.State.of(Thing(name: "a"))
    let other = ui.State.of(Thing(name: "a"))
    let b = ui.Binding(get: fn() -> Thing => s.value)
    let r1 = Row(label: "x", thing: s, pick: b, any: s)
    var r2 = Row(label: "x", thing: s, pick: b, any: s)
    println(r1 == r2, s == other, ui.same(s, s), ui.same(b, b))
    r2.any = other
    println(r1 == r2)
    var seen: [ui.AnyState: int] = [s: 1]
    seen[other] = 2
    println(seen[s] ?? 0, seen[other] ?? 0, seen.len)
}
`,
	})
	app := filepath.Join(base, "app")
	want := "true false true true\nfalse\n1 2 2\n"
	if code, out, errOut := runCLI("run", app); code != exitOK || out != want {
		t.Fatalf("run: code %d, stdout %q, stderr %q", code, out, errOut)
	}
}
