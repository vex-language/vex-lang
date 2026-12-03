package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// A package `ui` with internal names, a sealed interface, a test support
// module and tests, and bench programs that use all of them.
var benchPackage = map[string]string{
	"ui/package.toml":            "[package]\nname = \"ui\"\nversion = \"0.1.0\"\n",
	"ui/lib/ui.vx":               "export \"src/core\"\n",
	"ui/lib/src/core/core.vx":    "pub sealed interface Primitive {}\n\npub struct Text: Primitive {\n    pub s: string\n}\n\ninternal fn render(p: Primitive) -> string => match p {\n    t: Text => \"text \" + t.s,\n}\n\npub fn show(p: Primitive) -> string => render(p)\n\ninternal fn seed() -> int => 5\n",
	"ui/lib/testing/testing.vx":  "import \"..\" as ui\n\npub fn fake() -> ui.Text => ui.Text(s: \"fake\")\n",
	"ui/lib/ui_test.vx":          "test \"shows text\" {\n    expect(show(Text(s: \"a\")) == \"text a\")\n}\n",
	"ui/test/support/support.vx": "import \"../../lib/src/core\"\n\npub fn seeded() -> int => core.seed() + 1\n",
	"ui/bench/layout.vx": "import \"package:ui\"\nimport \"package:ui/testing\"\nimport \"test/support\"\nimport \"vex:os\"\nimport \"../lib/src/core\"\n\n" +
		"struct Box: ui.Primitive {}\n\nfn main() {\n    println(ui.show(testing.fake()), core.seed(), support.seeded(), os.isDebug)\n    println(ui.show(Box()))\n}\n",
	"ui/bench/multi/main.vx":   "fn main() {\n    println(helper())\n}\n",
	"ui/bench/multi/helper.vx": "import \"../../lib/src/core\"\n\nfn helper() -> string => core.show(core.Text(s: \"multi\"))\n\ntest \"never run\" {\n    expect(false)\n}\n",
}

func TestBenchPrograms(t *testing.T) {
	needCC(t)
	useCache(t)
	base := t.TempDir()
	writeProject(t, base, benchPackage)
	ui := filepath.Join(base, "ui")
	layout := filepath.Join(ui, "bench", "layout.vx")

	// A bench type the package's match doesn't handle stops the program.
	code, out, errOut := runCLI("run", layout)
	if code == exitOK || out != "text fake 5 6 false\n" || !strings.Contains(errOut, "match has no arm for Box, a type declared in bench programs") {
		t.Errorf("run: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	if code, out, errOut := runCLI("run", "--debug", layout); code == exitOK || !strings.HasPrefix(out, "text fake 5 6 true\n") {
		t.Errorf("run --debug: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	if code, out, errOut := runCLI("run", filepath.Join(ui, "bench", "multi")); code != exitOK || out != "text multi\n" {
		t.Errorf("run folder: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	exe := filepath.Join(base, "multi")
	if code, _, errOut := runCLI("build", filepath.Join(ui, "bench", "multi"), "-o", exe); code != exitOK {
		t.Errorf("build: code %d, stderr %q", code, errOut)
	} else if _, err := os.Stat(exe + exeSuffix()); err != nil {
		t.Errorf("build: %v", err)
	}

	// vex test runs the package's tests only.
	if code, out, errOut := runCLI("test", ui); code != exitOK || !strings.Contains(out, "✓ shows text") || strings.Contains(out, "never run") {
		t.Errorf("test: code %d, stdout %q, stderr %q", code, out, errOut)
	}

	// vex check checks the bench programs too.
	if code, out, errOut := runCLI("check", ui); code != exitOK || !strings.Contains(out, "no errors") {
		t.Errorf("check: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	broken := filepath.Join(ui, "bench", "broken.vx")
	writeProject(t, base, map[string]string{"ui/bench/broken.vx": "fn main() {\n    let n: int = \"text\"\n}\n"})
	code, _, errOut = runCLI("check", ui)
	if code == exitOK || !strings.Contains(errOut, filepath.Join("bench", "broken.vx")) {
		t.Errorf("check broken: code %d, stderr %q", code, errOut)
	}
	if code, out, errOut := runCLI("test", ui); code != exitOK || !strings.Contains(out, "1 test: 1 passed") {
		t.Errorf("test broken: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	os.Remove(broken)

	// Code outside bench/ can't import its modules.
	writeProject(t, base, map[string]string{"ui/lib/src/core/extra.vx": "import \"../../../bench/multi\"\n"})
	code, _, errOut = runCLI("check", ui)
	if code == exitOK || !strings.Contains(errOut, "only programs in bench/ can import '../../../bench/multi'") {
		t.Errorf("import from lib: code %d, stderr %q", code, errOut)
	}
}

// Returns the suffix `vex build` gives programs on this system.
func exeSuffix() string {
	if runtime.GOOS == "windows" {
		return ".exe"
	}
	return ""
}
