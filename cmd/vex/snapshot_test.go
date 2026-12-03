package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A project whose tests, one beside its source and one mirrored under
// test/, print what vex:testing tells them and check a snapshot through a
// test support module.
var snapProject = map[string]string{
	"snap/package.toml":         "[package]\nname = \"snap\"\nversion = \"0.1.0\"\n",
	"snap/snap.vx":              "pub fn render(n: int) -> string => \"count: {n}\\n\"\n",
	"snap/snap_test.vx":         "import \"test/support\"\n\ntest \"beside\" throws {\n    support.record()\n    expect(try support.matchSnapshot(render(1)))\n}\n",
	"snap/test/snap_test.vx":    "import \"vex:testing\"\nimport \"test/support\"\n\ntest \"mirrored\" throws {\n    support.record()\n    expect(testing.testName == \"mirrored\")\n    expect(try support.matchSnapshot(render(2)))\n}\n",
	"snap/test/support/snap.vx": "import \"vex:fs\"\nimport \"vex:testing\"\n\n// Prints the running test's name and file, and whether snapshots are\n// being updated.\npub fn record() {\n    println(\"{testing.testName}|{testing.testFile}|{testing.updateSnapshots}\")\n}\n\n// Compares [actual] with the running test's snapshot beside its file, or\n// writes it when snapshots are being updated.\npub fn matchSnapshot(actual: string) throws -> bool {\n    let file = testing.testFile\n    let cut = file.lastIndexOf(\"/\") ?? file.lastIndexOf(\"\\\\\") ?? 0\n    let path = file[..cut] + \"/{testing.testName}.snap\"\n    if testing.updateSnapshots {\n        try fs.write(path, actual)\n        return true\n    }\n    return try fs.read(path) == actual\n}\n",
	"solo/solo.vx":              "import \"vex:testing\"\n\nfn main() {}\n\ntest \"alone\" {\n    println(\"{testing.testName}|{testing.testFile}|{testing.updateSnapshots}\")\n}\n",
}

func TestSnapshots(t *testing.T) {
	needCC(t)
	useCache(t)
	base := t.TempDir()
	writeProject(t, base, snapProject)
	snap := filepath.Join(base, "snap")
	beside := filepath.Join(snap, "snap_test.vx")
	mirrored := filepath.Join(snap, "test", "snap_test.vx")
	records := func(update string) []string {
		return []string{"beside|" + beside + "|" + update + "\n", "mirrored|" + mirrored + "|" + update + "\n"}
	}
	check := func(name string, wantCode int, args []string, want []string) {
		t.Helper()
		code, out, errOut := runCLI(append([]string{"test"}, args...)...)
		if code != wantCode {
			t.Errorf("%s: code %d, stdout %q, stderr %q", name, code, out, errOut)
		}
		for _, w := range want {
			if !strings.Contains(out, w) {
				t.Errorf("%s: stdout lacks %q:\n%s", name, w, out)
			}
		}
	}

	// With no snapshots written yet, both tests fail.
	check("no snapshots", exitError, []string{snap}, append(records("false"), "2 tests: 0 passed, 2 failed"))
	check("update", exitOK, []string{snap, "--update-snapshots"}, append(records("true"), "2 tests: 2 passed"))
	for p, want := range map[string]string{"beside.snap": "count: 1\n", "test/mirrored.snap": "count: 2\n"} {
		if got, err := os.ReadFile(filepath.Join(snap, filepath.FromSlash(p))); err != nil || string(got) != want {
			t.Errorf("%s: %q, %v", p, got, err)
		}
	}
	check("compare", exitOK, []string{snap}, append(records("false"), "2 tests: 2 passed"))

	// A changed snapshot fails its test until it is updated again.
	writeProject(t, base, map[string]string{"snap/test/mirrored.snap": "count: 9\n"})
	check("changed", exitError, []string{snap, "-filter", "mirrored"}, []string{"✗ mirrored"})
	check("recursive update", exitOK, []string{base + "/...", "-filter", "mirrored", "--update-snapshots"}, []string{records("true")[1], "ok    snap"})
	check("compare again", exitOK, []string{snap}, []string{"2 tests: 2 passed"})

	solo := filepath.Join(base, "solo", "solo.vx")
	check("file", exitOK, []string{solo, "--update-snapshots"}, []string{"alone|" + solo + "|true\n"})

	// Code that vex test doesn't build can't import vex:testing.
	writeProject(t, base, map[string]string{"snap/extra.vx": "import \"vex:testing\"\n\npub fn name() -> string => testing.testName\n"})
	if code, _, errOut := runCLI("check", snap); code == exitOK || !strings.Contains(errOut, "vex:testing is only for tests") {
		t.Errorf("check: code %d, stderr %q", code, errOut)
	}
}

// A package whose public testing module imports vex:testing, with an app
// that depends on it.
var testOnlyProject = map[string]string{
	"ui/package.toml":       "[package]\nname = \"ui\"\nversion = \"0.1.0\"\n",
	"ui/lib/ui.vx":          "pub fn hello() -> string => \"hi\"\n",
	"ui/lib/testing/t.vx":   "import \"vex:testing\"\n\npub fn current() -> string => testing.testName\n",
	"ui/test/ui_test.vx":    "import \"package:ui/testing\"\n\ntest \"named\" {\n    expect(testing.current() == \"named\")\n}\n",
	"ui/bench/b.vx":         "import \"package:ui/testing\"\n\nfn main() {\n    println(\"name '{testing.current()}'\")\n}\n",
	"app/package.toml":      "[package]\nname = \"app\"\nversion = \"0.1.0\"\n\n[dependencies]\nui = { path = \"../ui\" }\n",
	"app/main.vx":           "import \"package:ui/testing\"\n\nfn main() {\n    println(testing.current())\n}\n",
	"ui2/package.toml":      "[package]\nname = \"ui2\"\nversion = \"0.1.0\"\n",
	"ui2/lib/ui2.vx":        "import \"src/core\"\n\npub fn hello() -> string {\n    core.touch()\n    return \"hi\"\n}\n",
	"ui2/lib/src/core/c.vx": "import \"vex:testing\"\n\npub fn touch() {}\n",
}

func TestTestOnlyModules(t *testing.T) {
	needCC(t)
	base := t.TempDir()
	writeProject(t, base, testOnlyProject)
	ui := filepath.Join(base, "ui")
	if code, out, errOut := runCLI("check", ui); code != exitOK {
		t.Errorf("check: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	if code, out, errOut := runCLI("test", ui); code != exitOK || !strings.Contains(out, "1 passed") {
		t.Errorf("test: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	// Bench programs may use test support too; outside a test its values are empty.
	if code, out, errOut := runCLI("run", filepath.Join(ui, "bench", "b.vx")); code != exitOK || out != "name ''\n" {
		t.Errorf("bench: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	if code, _, errOut := runCLI("check", filepath.Join(base, "app")); code == exitOK || !strings.Contains(errOut, "package:ui/testing uses vex:testing, so only tests can import it") {
		t.Errorf("app: code %d, stderr %q", code, errOut)
	}
	if code, _, errOut := runCLI("check", filepath.Join(base, "ui2")); code == exitOK || !strings.Contains(errOut, "vex:testing is only for tests") {
		t.Errorf("lib/src: code %d, stderr %q", code, errOut)
	}
}
