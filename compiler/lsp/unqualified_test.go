package lsp

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

const appMain = `import "vex:math"
import "models"
import "package:widgets"
import "util" as u

fn total(items: [Item]) -> int {
    var sum = 0
    for item in items {
        sum += item.price
    }
    return sum + LIMIT
}

fn paint(c: Color) -> string {
    return match c {
        red => "red"
        blue => "blue"
    }
}

fn main() {
    let items = [Item(name: "pen", price: 3), makeItem("ink")]
    let c: Color = Color.red
    let w: Widget = Widget(size: 2)
    println(total(items), boxed("x"), paint(c), u.twice(2), sqrt(4.0))
    println(w.size, models.makeItem("a").price)
}
`

const appModels = `/// Something the shop sells.
pub struct Item {
    pub name: string
    pub price: int
}

/// A paint color.
pub enum Color {
    red
    blue
}

/// Returns an item that costs one cent.
pub fn makeItem(name: string) -> Item => Item(name: name, price: 1)

/// The most items in a cart.
pub const LIMIT = 10
`

const appWidgets = `/// A box drawn on the screen.
pub struct Widget {
    pub size: int
}

/// Returns [s] in brackets.
pub fn boxed(s: string) -> string => "[" + s + "]"
`

// Writes a project, app, that uses a module of its own, models, and a
// package next to it, widgets, without prefixes.
func appProject(t *testing.T) (main, models, widgets string) {
	base := writeFiles(t, map[string]string{
		"app/package.toml":     "[package]\nname = \"app\"\n\n[dependencies]\nwidgets = { path = \"../widgets\" }\n",
		"app/main.vx":          appMain,
		"app/models/models.vx": appModels,
		"app/util/util.vx":     "pub fn twice(n: int) -> int => n * 2\n",
		"widgets/package.toml": "[package]\nname = \"widgets\"\nversion = \"0.1.0\"\n",
		"widgets/widgets.vx":   appWidgets,
	})
	return filepath.Join(base, "app", "main.vx"), filepath.Join(base, "app", "models", "models.vx"), filepath.Join(base, "widgets", "widgets.vx")
}

func TestUnqualifiedImports(t *testing.T) {
	main, models, widgets := appProject(t)
	c := start(t)
	uri := c.open(main)
	if ds := c.diagnostics(uri); len(ds) != 0 {
		t.Fatalf("diagnostics: %+v", ds)
	}
	files := map[string]string{pathToURI(models): appModels, pathToURI(widgets): appWidgets}

	// Each name written alone, and the declaration it opens.
	defs := []struct {
		use        string
		n, shift   int
		file, decl string
	}{
		{"[Item]", 0, 1, models, "Item {"},
		{"Item(name: \"pen\"", 0, 0, models, "Item {"},
		{"makeItem(\"ink\")", 0, 0, models, "makeItem"},
		{"LIMIT", 0, 0, models, "LIMIT"},
		{"c: Color", 0, 3, models, "Color {"},
		{"c: Color", 1, 3, models, "Color {"},
		{"Color.red", 0, 0, models, "Color {"},
		{"Color.red", 0, 6, models, "red"},
		{"red =>", 0, 0, models, "red"},
		{"w: Widget", 0, 3, widgets, "Widget {"},
		{"Widget(size", 0, 0, widgets, "Widget {"},
		{"size: 2", 0, 0, widgets, "size"},
		{"boxed(", 0, 0, widgets, "boxed"},
		{"models.makeItem(\"a\")", 0, 7, models, "makeItem"},
	}
	for _, d := range defs {
		var loc Location
		decodeInto(t, c.request("textDocument/definition", params(uri, at(t, appMain, d.use, d.n, d.shift))), &loc)
		want := pathToURI(d.file)
		if loc.URI != want || loc.Range.Start != at(t, files[want], d.decl, 0, 0) {
			t.Errorf("definition of %q (%d): %+v", d.use, d.n, loc)
		}
	}
	var loc Location
	decodeInto(t, c.request("textDocument/definition", params(uri, at(t, appMain, "sqrt(", 0, 0))), &loc)
	if !strings.HasSuffix(loc.URI, "math.vx") {
		t.Errorf("definition of sqrt: %+v", loc)
	}

	hovers := []struct {
		use  string
		want string
	}{
		{"[Item]", "Something the shop sells."},
		{"makeItem(\"ink\")", "fn makeItem(name: string)"},
		{"LIMIT", "The most items in a cart."},
		{"Color.red", "A paint color."},
		{"boxed(", "Returns [s] in brackets."},
	}
	for _, h := range hovers {
		var got hover
		decodeInto(t, c.request("textDocument/hover", params(uri, at(t, appMain, h.use, 0, 1))), &got)
		if !strings.Contains(got.Contents.Value, h.want) {
			t.Errorf("hover on %q: %q", h.use, got.Contents.Value)
		}
	}

	// References and highlights find the bare and the prefixed uses.
	var locs []Location
	p := referenceParams{positionParams: params(uri, at(t, appMain, "makeItem(\"ink\")", 0, 0))}
	p.Context.IncludeDeclaration = true
	decodeInto(t, c.request("textDocument/references", p), &locs)
	got := map[string]int{}
	for _, l := range locs {
		got[l.URI]++
	}
	if got[uri] != 2 || got[pathToURI(models)] != 1 {
		t.Errorf("references to makeItem: %+v", locs)
	}
	var hs []documentHighlight
	decodeInto(t, c.request("textDocument/documentHighlight", params(uri, at(t, appMain, "c: Color", 0, 3))), &hs)
	if len(hs) != 3 {
		t.Errorf("highlights of Color: %+v", hs)
	}

	// Renaming a type renames its bare uses.
	var edit WorkspaceEdit
	decodeInto(t, c.request("textDocument/rename", renameParams{positionParams: params(uri, at(t, appMain, "[Item]", 0, 1)), NewName: "Product"}), &edit)
	after := applyEdits(appMain, edit.Changes[uri])
	if strings.Count(after, "Product") != 2 || !strings.Contains(after, "[Product(name: \"pen\"") {
		t.Errorf("main after rename:\n%s", after)
	}
	if got := applyEdits(appModels, edit.Changes[pathToURI(models)]); strings.Count(got, "Product") != 3 {
		t.Errorf("models after rename:\n%s", got)
	}

	// Semantic tokens color the bare names by what they are.
	toks := tokenTexts(t, c, uri, appMain)
	for _, w := range []string{"6 Item struct", "11 LIMIT variable", "14 Color enum", "22 makeItem function", "24 Widget struct", "25 boxed function", "25 sqrt function"} {
		if !toks[w] {
			t.Errorf("missing token %q", w)
		}
	}
}

// Returns the semantic tokens of [uri], whose text is [src], as
// `line text kind` strings.
func tokenTexts(t *testing.T, c *client, uri, src string) map[string]bool {
	t.Helper()
	var res struct {
		Data []int `json:"data"`
	}
	decodeInto(t, c.request("textDocument/semanticTokens/full", documentParams{TextDocument: textDocumentIdentifier{URI: uri}}), &res)
	lines := strings.Split(src, "\n")
	got := map[string]bool{}
	line, col := 0, 0
	for i := 0; i+4 < len(res.Data); i += 5 {
		if res.Data[i] > 0 {
			line += res.Data[i]
			col = 0
		}
		col += res.Data[i+1]
		got[fmt.Sprintf("%d %s %s", line+1, lines[line][col:col+res.Data[i+2]], tokenTypes[res.Data[i+3]])] = true
	}
	return got
}

func TestUnqualifiedCompletion(t *testing.T) {
	main, _, _ := appProject(t)
	c := start(t)
	uri := c.open(main)

	// Imported names are offered alone; names of a renamed import aren't.
	items := labels(t, c.request("textDocument/completion", params(uri, at(t, appMain, "    println(w.size", 0, 4))))
	for _, w := range []string{"Item", "makeItem", "Color", "LIMIT", "Widget", "boxed", "sqrt", "u", "models"} {
		if _, ok := items[w]; !ok {
			t.Errorf("completion lacks %s", w)
		}
	}
	if it := items["makeItem"]; !strings.Contains(it.Detail, "makeItem(name: string)") {
		t.Errorf("makeItem item: %+v", it)
	}
	if _, ok := items["twice"]; ok {
		t.Errorf("completion offers a name of a renamed import")
	}

	// The cases of an imported enum, after its bare name.
	src := strings.Replace(appMain, "    println(w.size", "    let d = Color.\n    println(w.size", 1)
	c.change(uri, 2, src)
	items = labels(t, c.request("textDocument/completion", params(uri, at(t, src, "Color.\n", 0, 6))))
	for _, w := range []string{"red", "blue"} {
		if _, ok := items[w]; !ok {
			t.Errorf("enum completion lacks %s: %v", w, items)
		}
	}
}

func TestRenamedImportFix(t *testing.T) {
	src := "import \"util\" as u\n\nfn main() {\n    println(twice(2))\n}\n"
	dir := writeFiles(t, map[string]string{
		"package.toml": "[package]\nname = \"app\"\n",
		"main.vx":      src,
		"util/util.vx": "pub fn twice(n: int) -> int => n * 2\n",
	})
	c := start(t)
	uri := c.open(filepath.Join(dir, "main.vx"))
	if ds := c.diagnostics(uri); len(ds) == 0 || ds[0].Message != "unknown function 'twice'" {
		t.Fatalf("diagnostics: %+v", ds)
	}
	var actions []codeAction
	decodeInto(t, c.request("textDocument/codeAction", codeActionParams{TextDocument: textDocumentIdentifier{URI: uri}, Range: Range{End: Position{Line: 9}}}), &actions)
	for _, a := range actions {
		if a.Title == "Change to 'u.twice'" {
			if got := applyEdits(src, a.Edit.Changes[uri]); !strings.Contains(got, "println(u.twice(2))") {
				t.Errorf("after the fix:\n%s", got)
			}
			return
		}
	}
	t.Errorf("actions: %+v", actions)
}

// A toolchain the project doesn't accept is reported at the constraint.
func TestToolchainConstraintDiagnostic(t *testing.T) {
	dir := writeFiles(t, map[string]string{
		"package.toml": "[package]\nname = \"app\"\nvex = \">=99.0.0\"\n",
		"main.vx":      "fn main() {}\n",
	})
	c := start(t)
	// package.toml isn't open, so asking about main.vx is what waits for
	// the check that publishes its diagnostics.
	c.diagnostics(c.open(filepath.Join(dir, "main.vx")))
	ds := c.diags[pathToURI(filepath.Join(dir, "package.toml"))]
	if len(ds) != 1 || !strings.HasPrefix(ds[0].Message, "package:app needs vex >=99.0.0, but this is vex ") || ds[0].Range.Start != (Position{Line: 2, Character: 6}) {
		t.Errorf("diagnostics: %+v", ds)
	}
}

// A section a package owns has no diagnostic; one nothing owns does.
func TestOwnedSectionDiagnostic(t *testing.T) {
	dir := writeFiles(t, map[string]string{
		"app/package.toml": "[package]\nname = \"app\"\n\n[dependencies]\nui = { path = \"../ui\" }\n\n[assets]\nimages = [\"images\"]\n\n[asets]\n",
		"app/main.vx":      "import \"package:ui\"\nfn main() { ui.f() }\n",
		"ui/package.toml":  "[package]\nname = \"ui\"\nowns = [\"assets\"]\n",
		"ui/ui.vx":         "pub fn f() {}\n",
	})
	c := start(t)
	c.diagnostics(c.open(filepath.Join(dir, "app", "main.vx")))
	ds := c.diags[pathToURI(filepath.Join(dir, "app", "package.toml"))]
	if len(ds) != 1 || ds[0].Message != "unknown section [asets]" || ds[0].Range.Start != (Position{Line: 9, Character: 0}) {
		t.Errorf("diagnostics: %+v", ds)
	}
}
