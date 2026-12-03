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
