package main

import (
	"path/filepath"
	"strings"
	"testing"
)

// The files of a package `ui` with the `lib/` layout: lib/ui.vx exports
// two modules under lib/src, the second using the first's public names,
// and lib/testing is a module of its own.
var uiPackage = map[string]string{
	"ui/package.toml": "[package]\nname = \"ui\"\nversion = \"0.1.0\"\n",
	"ui/README.md":    "# ui\n",
	"ui/lib/ui.vx":    "export \"src/a\"\nexport \"src/b\"\n\npub fn version() -> string => \"1\"\n",
	"ui/lib/src/a/a.vx": "pub struct State {\n    pub count: int = 0\n    hidden: int = 1\n\n    pub fn bump() { count += 1 }\n}\n\n" +
		"pub fn start() -> int => 40\n\nfn secret() -> int => 2\n",
	"ui/lib/src/b/b.vx":         "import \"../a\"\n\npub struct View {\n    pub state: a.State\n}\n\npub fn total(v: View) -> int => a.start() + v.state.count\n",
	"ui/lib/testing/testing.vx": "import \"..\" as ui\n\npub fn fake() -> string => \"fake \" + ui.version()\n",
}

func TestLibLayoutPackage(t *testing.T) {
	needCC(t)
	useCache(t)
	base := t.TempDir()
	files := map[string]string{
		"app/package.toml": "[package]\nname = \"app\"\nversion = \"0.1.0\"\n\n[dependencies]\nui = { path = \"../ui\" }\n",
		"app/main.vx": "import \"package:ui\"\nimport \"package:ui/testing\"\n\n" +
			"fn main() {\n    var s = ui.State()\n    s.bump()\n    s.bump()\n    let v = ui.View(state: s)\n" +
			"    println(ui.total(v), testing.fake())\n}\n",
	}
	for k, v := range uiPackage {
		files[k] = v
	}
	writeProject(t, base, files)
	app := filepath.Join(base, "app")
	if code, out, errOut := runCLI("run", app); code != exitOK || out != "42 fake 1\n" {
		t.Fatalf("run: code %d, stdout %q, stderr %q", code, out, errOut)
	}

	// Modules under lib/src are private to the package.
	writeProject(t, base, map[string]string{"app/main.vx": "import \"package:ui/src/a\"\n\nfn main() {\n    println(a.start())\n}\n"})
	code, _, errOut := runCLI("check", app)
	if code == exitOK || !strings.Contains(errOut, "module 'src/a' is private to package 'ui'") || !strings.Contains(errOut, "import \"package:ui\" and use what it exports") {
		t.Errorf("private import: code %d, stderr %q", code, errOut)
	}

	// Names that aren't pub stay private to their module.
	writeProject(t, base, map[string]string{"app/main.vx": "import \"package:ui\"\n\nfn main() {\n    println(ui.secret(), ui.State().hidden)\n}\n"})
	code, _, errOut = runCLI("check", app)
	if code == exitOK || !strings.Contains(errOut, "package:ui has no 'secret'") || !strings.Contains(errOut, "field 'hidden' of a.State is private to src/a") {
		t.Errorf("private names: code %d, stderr %q", code, errOut)
	}

	// The package's own docs list what it exports, and not lib/src.
	code, out, errOut := runCLI("doc", "--text", filepath.Join(base, "ui"))
	if code != exitOK || !strings.Contains(out, "module ui") || !strings.Contains(out, "struct State") || !strings.Contains(out, "fn total(v: View) -> int") || strings.Contains(out, "module a") {
		t.Errorf("doc: code %d, stdout %q, stderr %q", code, out, errOut)
	}
}

func TestLibLayoutTests(t *testing.T) {
	needCC(t)
	useCache(t)
	base := t.TempDir()
	files := map[string]string{
		"ui/lib/ui_test.vx": "test \"exports\" {\n    expect(total(View(state: State())) == 40)\n}\n",
	}
	for k, v := range uiPackage {
		files[k] = v
	}
	writeProject(t, base, files)
	code, out, errOut := runCLI("test", filepath.Join(base, "ui"))
	if code != exitOK || !strings.Contains(out, "1 test: 1 passed") {
		t.Errorf("test: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	code, out, errOut = runCLI("test", filepath.Join(base, "..."))
	if code != exitOK || !strings.Contains(out, "ok    ui") {
		t.Errorf("test ./...: code %d, stdout %q, stderr %q", code, out, errOut)
	}

	// Tests in test/ mirror lib/ and see the private names of their module.
	writeProject(t, base, map[string]string{
		"ui/test/src/a/a_test.vx": "test \"private\" {\n    var s = State()\n    s.bump()\n    expect(secret() + s.hidden + s.count == 4)\n}\n",
		"ui/test/ui_test.vx":      "test \"version\" {\n    expect(version() == \"1\")\n}\n",
	})
	code, out, errOut = runCLI("test", filepath.Join(base, "ui"))
	if code != exitOK || !strings.Contains(out, "=== .\n✓ exports\n✓ version\n") || !strings.Contains(out, "=== lib/src/a\n✓ private\n") || !strings.Contains(out, "2 folders: 2 passed, 0 failed") {
		t.Errorf("test with test/: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	code, out, errOut = runCLI("test", filepath.Join(base, "ui", "lib", "src", "a"))
	if code != exitOK || out != "✓ private\n\n1 test: 1 passed, 0 failed\n" {
		t.Errorf("test lib/src/a: code %d, stdout %q, stderr %q", code, out, errOut)
	}
}

func TestTestSupport(t *testing.T) {
	needCC(t)
	useCache(t)
	base := t.TempDir()
	files := map[string]string{
		"ui/test/support/support.vx": "import \"../../lib/src/a\"\n\npub fn fresh() -> a.State {\n    var s = a.State()\n    s.bump()\n    return s\n}\n",
		"ui/test/src/a/a_test.vx":    "import \"test/support\"\n\ntest \"mirrored\" {\n    expect(support.fresh().count + secret() == 3)\n}\n",
		"ui/lib/src/b/b_test.vx":     "import \"test/support\"\n\ntest \"beside\" {\n    expect(total(View(state: support.fresh())) == 41)\n}\n",
	}
	for k, v := range uiPackage {
		files[k] = v
	}
	writeProject(t, base, files)
	ui := filepath.Join(base, "ui")
	code, out, errOut := runCLI("test", ui)
	if code != exitOK || !strings.Contains(out, "ok    lib/src/a\nok    lib/src/b\n") {
		t.Errorf("test: code %d, stdout %q, stderr %q", code, out, errOut)
	}

	// The support module is never part of the package itself.
	writeProject(t, base, map[string]string{"ui/lib/src/b/extra.vx": "import \"../../../test/support\"\n\npub fn extra() -> int => support.fresh().count\n"})
	code, _, errOut = runCLI("check", ui)
	if code == exitOK || !strings.Contains(errOut, "only tests can import '../../../test/support'") {
		t.Errorf("check: code %d, stderr %q", code, errOut)
	}
}
