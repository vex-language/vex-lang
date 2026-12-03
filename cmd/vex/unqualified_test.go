package main

import (
	"path/filepath"
	"strings"
	"testing"
)

// The files of two packages and an app: `ui` exports the modules under
// its lib/src, narrowing them with show and hide, and `widgets` declares
// a `Text` of its own, which clashes with ui's.
var unqualifiedPackages = map[string]string{
	"ui/package.toml": "[package]\nname = \"ui\"\nversion = \"0.1.0\"\n",
	"ui/lib/ui.vx":    "export \"src/core\"\nexport \"src/layout\" show Column\nexport \"src/debug\" hide Inspector\n\npub fn version() -> string => \"1.0\"\n",
	"ui/lib/src/core/core.vx": `pub interface View {
    fn render() -> string
}

pub struct Text: View {
    pub text: string

    pub fn render() -> string => text
}

pub enum Color { primary, error }

pub struct State<T> {
    pub value: T
}

pub fn label(color: Color) -> string {
    return match color {
        primary => "primary"
        error => "error"
    }
}

pub extension View {
    fn padded() -> string => "[" + render() + "]"
}
`,
	"ui/lib/src/layout/layout.vx": `import "../core"

pub struct Column: core.View {
    pub children: [core.View]

    pub fn render() -> string {
        var out = ""
        for child in children {
            out += child.render() + ";"
        }
        return out
    }
}

pub struct Row: core.View {
    pub fn render() -> string => "row"
}
`,
	"ui/lib/src/debug/debug.vx": "pub fn inspect() -> string => \"inspect\"\n\npub fn Inspector() -> string => \"inspector\"\n",
	"widgets/package.toml":      "[package]\nname = \"widgets\"\nversion = \"0.1.0\"\n",
	"widgets/widgets.vx":        "pub struct Text {\n    pub text: string\n}\n\npub fn badge() -> string => \"badge\"\n",
	"app/package.toml":          "[package]\nname = \"app\"\nversion = \"0.1.0\"\n\n[dependencies]\nui = { path = \"../ui\" }\nwidgets = { path = \"../widgets\" }\n",
}

// Checks that `import "package:ui"` makes the names ui exports usable
// without a prefix, and the qualified ones still work.
func TestUnqualifiedPackageImports(t *testing.T) {
	needCC(t)
	useCache(t)
	base := t.TempDir()
	files := map[string]string{
		"app/main.vx": `import "package:ui"
import "package:widgets" hide Text

struct Badge: View {
    fn render() -> string => badge()
}

fn color(c: Color) -> string => label(c)

fn main() {
    let col = Column {
        Text(text: "Hi")
        ui.Text(text: "there")
        Badge()
    }
    println(col.render(), color(.error), color(Color.primary))
    let s = State(value: 3)
    let t = State<string>(value: "x")
    println(s.value, t.value, ui.version(), version(), inspect())
    let v: View = col
    if v is Column {
        println("column", v.padded())
    }
}
`,
	}
	for k, v := range unqualifiedPackages {
		files[k] = v
	}
	writeProject(t, base, files)
	app := filepath.Join(base, "app")
	want := "Hi;there;badge; error primary\n3 x 1.0 1.0 inspect\ncolumn [Hi;there;badge;]\n"
	if code, out, errOut := runCLI("run", app); code != exitOK || out != want {
		t.Fatalf("run: code %d, stdout %q, stderr %q", code, out, errOut)
	}

	// A clash is an error only where the name is used alone; hide settles
	// it, and so does a local declaration.
	writeProject(t, base, map[string]string{"app/main.vx": "import \"package:ui\"\nimport \"package:widgets\"\n\nfn main() {\n    println(Text(text: \"a\").text)\n}\n"})
	code, _, errOut := runCLI("check", app)
	for _, want := range []string{
		"'Text' is ambiguous: it comes from package:ui and package:widgets",
		"write ui.Text or widgets.Text, or hide Text in one of the imports",
	} {
		if code == exitOK || !strings.Contains(errOut, want) {
			t.Errorf("clash: code %d, stderr lacks %q:\n%s", code, want, errOut)
		}
	}
	writeProject(t, base, map[string]string{"app/main.vx": "import \"package:ui\"\nimport \"package:widgets\" hide Text\n\nfn main() {\n    println(Text(text: \"a\").render(), badge())\n}\n"})
	if code, out, errOut := runCLI("run", app); code != exitOK || out != "a badge\n" {
		t.Errorf("hide: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	writeProject(t, base, map[string]string{"app/main.vx": "import \"package:ui\"\nimport \"package:widgets\"\n\nstruct Text {\n    text: string\n}\n\nfn main() {\n    println(Text(text: \"mine\").text)\n}\n"})
	if code, out, errOut := runCLI("run", app); code != exitOK || out != "mine\n" {
		t.Errorf("own declaration: code %d, stdout %q, stderr %q", code, out, errOut)
	}

	// `as` gives only the prefixed names, and show narrows the import.
	writeProject(t, base, map[string]string{"app/main.vx": "import \"package:ui\" as u\nimport \"package:widgets\" show badge\n\nfn main() {\n    println(u.version(), badge())\n    println(version())\n    println(widgets.Text(text: \"x\").text)\n}\n"})
	code, _, errOut = runCLI("check", app)
	for _, want := range []string{"unknown function 'version'", "the import of package:widgets leaves out 'Text'"} {
		if code == exitOK || !strings.Contains(errOut, want) {
			t.Errorf("as and show: code %d, stderr lacks %q:\n%s", code, want, errOut)
		}
	}

	// Names the package's exports leave out stay out.
	writeProject(t, base, map[string]string{"app/main.vx": "import \"package:ui\"\n\nfn main() {\n    println(Row().render(), Inspector())\n}\n"})
	code, _, errOut = runCLI("check", app)
	if code == exitOK || !strings.Contains(errOut, "unknown function 'Row'") {
		t.Errorf("exports: code %d, stderr %q", code, errOut)
	}
}
