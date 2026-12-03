package main

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestTestRecursive(t *testing.T) {
	needCC(t)
	root := t.TempDir()
	writeProject(t, root, map[string]string{
		"package.toml":          "[package]\nname = \"app\"\n",
		"main.vx":               "fn main() {}\n",
		"app_test.vx":           "test \"root\" {\n    expect(1 + 1 == 2)\n}\n",
		"math/package.toml":     "[package]\nname = \"math\"\n",
		"math/math.vx":          "pub fn add(a: int, b: int) -> int => a + b\n\ntest \"adds\" {\n    expect(add(2, 2) == 5)\n}\n",
		"plain/package.toml":    "[package]\nname = \"plain\"\n",
		"plain/plain.vx":        "pub fn f() {}\n",
		"lib/lib_test.vx":       "test \"not a project\" {\n    expect(false)\n}\n",
		"_skip/skip_test.vx":    "test \"skipped\" {\n    expect(false)\n}\n",
		"testdata/data_test.vx": "test \"skipped\" {\n    expect(false)\n}\n",
	})
	code, out, errOut := runCLI("test", "-timeout", "60", filepath.Join(root, "..."))
	if code != exitError {
		t.Fatalf("code %d, stdout %q, stderr %q", code, out, errOut)
	}
	for _, want := range []string{"=== .\n✓ root\n", "=== math\n✗ adds\n", "ok    .\nFAIL  math\n-     plain (no tests)\n\n2 folders: 1 passed, 1 failed\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "=== plain") || strings.Contains(out, "skipped") || strings.Contains(out, "not a project") {
		t.Errorf("ran folders without tests or skipped folders:\n%s", out)
	}

	code, out, _ = runCLI("test", filepath.Join(root, "math", "..."), "-filter", "adds")
	if code != exitError || !strings.Contains(out, "✗ adds") || !strings.Contains(out, "1 folder: 0 passed, 1 failed") {
		t.Errorf("filtered: code %d, stdout %q", code, out)
	}
	if code, _, _ := runCLI("test", filepath.Join(root, "..."), "-timeout", "0"); code != exitUsage {
		t.Errorf("bad flag: code %d", code)
	}
	if code, out, _ := runCLI("test", filepath.Join(root, "plain", "...")); code != exitOK || !strings.Contains(out, "no tests in") {
		t.Errorf("no tests: code %d, stdout %q", code, out)
	}
}

func TestRecursiveTarget(t *testing.T) {
	tests := []struct {
		args []string
		i    int
		root string
		ok   bool
	}{
		{[]string{"./..."}, 0, ".", true},
		{[]string{"..."}, 0, ".", true},
		{[]string{"-filter", "x", "pkg/..."}, 2, "pkg", true},
		{[]string{"-filter", "...", "pkg"}, 0, "", false},
		{[]string{"--debug", "a/b/..."}, 1, "a/b", true},
		{[]string{"app.vx"}, 0, "", false},
	}
	for _, tt := range tests {
		i, root, ok := recursiveTarget(tt.args)
		if i != tt.i || root != tt.root || ok != tt.ok {
			t.Errorf("%v: got %d %q %v", tt.args, i, root, ok)
		}
	}
}

func TestTestModules(t *testing.T) {
	needCC(t)
	root := t.TempDir()
	writeProject(t, root, map[string]string{
		"package.toml":             "[package]\nname = \"app\"\n",
		"main.vx":                  "import \"models\"\n\nfn main() {}\n\ntest \"root\" {\n    expect(models.total() == 3)\n}\n",
		"models/models.vx":         "import \"../util\"\n\npub fn total() -> int => secret() + util.one()\n\nfn secret() -> int => 2\n\ntest \"beside\" {\n    expect(secret() == 2)\n}\n",
		"util/util.vx":             "pub fn one() -> int => 1\n\nfn hidden() -> int => 5\n",
		"test/models/more_test.vx": "import \"../util\"\n\ntest \"mirrored\" {\n    expect(secret() + util.one() == 3)\n}\n",
		"test/util/util_test.vx":   "test \"fails\" {\n    expect(hidden() == 6)\n}\n",
		"test/app_test.vx":         "import \"models\"\n\ntest \"root mirror\" {\n    expect(models.total() == 3)\n}\n",
		"docs/notes_test.vx":       "test \"not a module\" {\n    expect(false)\n}\n",
	})
	code, out, errOut := runCLI("test", root)
	if code != exitError {
		t.Fatalf("code %d, stdout %q, stderr %q", code, out, errOut)
	}
	for _, want := range []string{"=== .\n✓ root\n✓ root mirror\n", "=== models\n✓ beside\n✓ mirrored\n", "=== util\n✗ fails\n", "ok    .\nok    models\nFAIL  util\n\n3 folders: 2 passed, 1 failed\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "not a module") {
		t.Errorf("ran a folder of test files only:\n%s", out)
	}

	// One module folder, with a filter.
	code, out, errOut = runCLI("test", filepath.Join(root, "models"), "-filter", "mirror")
	if code != exitOK || out != "✓ mirrored\n\n1 test: 1 passed, 0 failed\n" {
		t.Errorf("module folder: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	if code, _, errOut := runCLI("test", filepath.Join(root, "test", "util")); code == exitOK || !strings.Contains(errOut, "isn't a module folder of the project") {
		t.Errorf("test folder: code %d, stderr %q", code, errOut)
	}

	// ./... lists each module.
	code, out, _ = runCLI("test", filepath.Join(root, "..."), "-filter", "beside")
	if code != exitOK || !strings.Contains(out, "-     . (no tests match)\nok    models\n-     util (no tests match)\n\n1 folder: 1 passed, 0 failed\n") {
		t.Errorf("recursive: code %d, stdout %q", code, out)
	}
}
