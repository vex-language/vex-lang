package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vex-language/vex-lang/compiler/modules"
)

// Writes an app whose package.toml asks for vex [constraint], with a path
// dependency on package ui asking for [uiConstraint], and returns its
// folder.
func toolchainApp(t *testing.T, constraint, uiConstraint string) string {
	t.Helper()
	dir := t.TempDir()
	writeProject(t, dir, map[string]string{
		"package.toml":    "[package]\nname = \"app\"\nversion = \"1.0.0\"\nvex = \"" + constraint + "\"\n\n[dependencies]\nui = { path = \"ui\" }\n",
		"main.vx":         "import \"package:ui\"\n\nfn main() {\n    println(ui.answer())\n}\n",
		"main_test.vx":    "test \"answer\" {\n    assert(1 == 1)\n}\n",
		"ui/package.toml": "[package]\nname = \"ui\"\nversion = \"0.3.0\"\nvex = \"" + uiConstraint + "\"\n",
		"ui/ui.vx":        "pub fn answer() -> int => 42\n",
	})
	// Messages name a path dependency by its real path, which on Windows
	// spells out short folder names such as RUNNER~1.
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	return real
}

func TestToolchainConstraint(t *testing.T) {
	version := modules.Version()
	root := modules.ToolchainRoot()
	base, _, _ := strings.Cut(strings.SplitN(version, "+", 2)[0], "-")

	app := toolchainApp(t, ">=0.0.1", "<99.0")
	if code, _, errOut := runCLI("check", app); code != exitOK || errOut != "" {
		t.Errorf("satisfied: code %d, stderr %q", code, errOut)
	}

	app = toolchainApp(t, ">=99.0.0", ">=0.0.1")
	want := "package:app 1.0.0 needs vex >=99.0.0, but this is vex " + version + " (" + root + "); install a matching toolchain"
	for _, args := range [][]string{{"check", app}, {"run", app}, {"test", app}, {"build", "--print-app-info", "--json", app}} {
		code, _, errOut := runCLI(args...)
		if code != exitError || !strings.Contains(errOut, want) || !strings.Contains(errOut, filepath.Join(app, "package.toml")+":4:7") {
			t.Errorf("%q: code %d, stderr %q", args, code, errOut)
		}
	}

	app = toolchainApp(t, ">=0.0.1", ">=0.1.0 <0.0.5")
	want = "package:ui 0.3.0 needs vex >=0.1.0 <0.0.5, but this is vex " + version
	if code, _, errOut := runCLI("check", app); code != exitError || !strings.Contains(errOut, want) || !strings.Contains(errOut, filepath.Join(app, "ui", "package.toml")+":4:7") {
		t.Errorf("dependency: code %d, stderr %q", code, errOut)
	}

	if strings.Contains(version, "-") {
		// A dev build meets constraints against its release, with a note.
		app = toolchainApp(t, ">="+base, ">=0.0.1")
		note := "note: package:app 1.0.0 needs vex >=" + base + "; vex " + version + " is a dev build, so it counts as " + base + "\n"
		if code, _, errOut := runCLI("check", app); code != exitOK || errOut != note {
			t.Errorf("dev build: code %d, stderr %q", code, errOut)
		}
	}

	app = toolchainApp(t, ">=0.2.0, <1", ">=0.0.1")
	if code, _, errOut := runCLI("check", app); code != exitError || !strings.Contains(errOut, "'>=0.2.0, <1' isn't a vex version constraint") || !strings.Contains(errOut, "package.toml:4:7") {
		t.Errorf("invalid: code %d, stderr %q", code, errOut)
	}
}

// Under --xcode the message names the toolchain Generated.xcconfig pins,
// which is what Xcode runs.
func TestXcodeToolchainConstraint(t *testing.T) {
	for k, v := range map[string]string{
		"PLATFORM_NAME": "iphonesimulator", "ARCHS": "arm64", "CONFIGURATION": "Debug", "SRCROOT": "",
		"ENABLE_USER_SCRIPT_SANDBOXING": "NO", "IS_MACCATALYST": "NO", "VEX_OPT": "",
	} {
		t.Setenv(k, v)
	}
	app, _ := filepath.EvalSymlinks(toolchainApp(t, ">=0.0.1", ">=99.0.0"))
	config := filepath.Join(app, "ios", "Vex", "Generated.xcconfig")
	writeProject(t, app, map[string]string{"ios/Vex/Generated.xcconfig": "// Written by vex build --xcode. Edits are replaced.\nVEX_ROOT = /opt/vex-0.1.0\n"})
	code, _, errOut := runCLI("build", "--xcode", app)
	toml := filepath.Join(app, "ui", "package.toml")
	want := toml + ":4:7: error: package:ui 0.3.0 needs vex >=99.0.0, but this is vex " + modules.Version() + " (" + modules.ToolchainRoot() + "); install a matching toolchain\n" +
		toml + ":4:7: note: Xcode runs the vex in VEX_ROOT = /opt/vex-0.1.0, which " + config + " pins; run vex build --xcode once with the newer toolchain to update it\n"
	if code != exitError || errOut != want {
		t.Errorf("code %d, stderr:\n%s\nwant:\n%s", code, errOut, want)
	}
	if _, err := os.Stat(filepath.Join(app, "ios", "Vex", "libapp.a")); err == nil {
		t.Error("built the library")
	}
}
