package main

import (
	"maps"
	"regexp"
	"strings"
	"testing"
)

// The views of a project with a module of its own, whose types get
// dynamic type ids.
var typeIDProject = map[string]string{
	"package.toml": "[package]\nname = \"app\"\nversion = \"0.1.0\"\n",
	"views/views.vx": `pub interface View { fn body() -> View }
pub struct Text: View {
    pub s: string
    pub fn body() -> View => self
}
pub struct ForEach<T, K: Hashable>: View {
    pub items: [T]
    pub id: fn(T) -> K
    pub fn body() -> View => Text(s: "x")
}
`,
	"main.vx": `import "views"

struct Card: View {
    fn body() -> View => Text(s: "card")
}
enum Shape: View {
    circle
    fn body() -> View => Text(s: "c")
}
fn main() {
    let all: [View] = [Card(), Shape.circle, Text(s: "t"), ForEach(items: [1], id: fn(x) => x), ForEach(items: ["a"], id: fn(x) => x)]
    for v in all {
        println(v.runtimeType)
    }
}
`,
}

// Matches the type identity of one type in the generated C: its name,
// id and family id.
var tyinfoLine = regexp.MustCompile(`VX_DATA const vx_tyinfo ty_\w+ VX_INIT\(\{ VX_LIT\("([^"]*)"\), (\w+), (\w+) \}\);`)

// Returns the type ids of the project [files] by type name, from the C
// that vex emit-c writes.
func typeIDs(t *testing.T, files map[string]string) map[string]string {
	t.Helper()
	dir := t.TempDir()
	writeProject(t, dir, files)
	code, out, errOut := runCLI("emit-c", dir)
	if code != exitOK {
		t.Fatalf("emit-c: code %d, stderr %q", code, errOut)
	}
	ids := map[string]string{}
	for _, m := range tyinfoLine.FindAllStringSubmatch(out, -1) {
		ids[m[1]] = m[2] + " " + m[3]
	}
	return ids
}

// Type ids come from qualified names, so two builds of one program give
// each type the same id, and so does a build with unrelated code added,
// even declarations placed before the types: a reloaded library keeps
// the ids of the types it shares with the one it replaces.
func TestTypeIDsAcrossBuilds(t *testing.T) {
	first := typeIDs(t, typeIDProject)
	for _, name := range []string{"Card", "Shape", "Text", "ForEach<int, int>", "ForEach<string, string>"} {
		if first[name] == "" {
			t.Fatalf("no type id for %s: %v", name, first)
		}
	}
	if again := typeIDs(t, typeIDProject); !maps.Equal(first, again) {
		t.Errorf("a second build changed the ids:\n%v\n%v", first, again)
	}
	changed := maps.Clone(typeIDProject)
	main := strings.Replace(typeIDProject["main.vx"], "fn main() {\n", "fn main() {\n    println(helper(), Unrelated().runtimeType)\n", 1)
	changed["main.vx"] = strings.Replace(main, "import \"views\"\n\n", "import \"views\"\n\nstruct Unrelated: View {\n    fn body() -> View => Text(s: \"u\")\n}\n\nfn helper() -> int => 7\n\n", 1)
	changed["views/views.vx"] = "pub struct Spacer: View {\n    pub fn body() -> View => self\n}\n" + typeIDProject["views/views.vx"]
	later := typeIDs(t, changed)
	for name, id := range first {
		if later[name] != id {
			t.Errorf("%s: id %s, then %s after unrelated code was added", name, id, later[name])
		}
	}
	if later["Unrelated"] == "" || later["Unrelated"] == later["Card"] {
		t.Errorf("Unrelated has id %q", later["Unrelated"])
	}
}
