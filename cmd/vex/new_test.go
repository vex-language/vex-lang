package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A new program runs, tests and builds as it is.
func TestNew(t *testing.T) {
	needCC(t)
	dir := filepath.Join(t.TempDir(), "hello")
	code, out, errOut := runCLI("new", dir)
	if code != exitOK || !strings.Contains(out, "Created the program hello") {
		t.Fatalf("new: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	for _, name := range []string{"package.toml", "main.vx", "main_test.vx", "README.md", ".gitignore"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("missing %s: %v", name, err)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "package.toml")); !strings.Contains(string(b), `name = "hello"`) {
		t.Errorf("package.toml:\n%s", b)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, ".gitignore")); !strings.Contains(string(b), "/hello\n") {
		t.Errorf(".gitignore:\n%s", b)
	}
	if code, out, errOut := runCLI("run", dir); code != exitOK || out != "Hello, world!\n" || errOut != "" {
		t.Errorf("run: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	if code, out, errOut := runCLI("test", dir); code != exitOK || !strings.Contains(out, "1 test: 1 passed, 0 failed") || errOut != "" {
		t.Errorf("test: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	// Building the folder puts the program inside it, where .gitignore
	// names it.
	if code, out, errOut := runCLI("build", dir, "-o", dir); code != exitOK || !strings.Contains(out, filepath.Join(dir, "hello")) {
		t.Errorf("build: code %d, stdout %q, stderr %q", code, out, errOut)
	}
}

// A new package has no main, and its test passes.
func TestNewLib(t *testing.T) {
	needCC(t)
	dir := filepath.Join(t.TempDir(), "greeter")
	if code, out, errOut := runCLI("new", dir, "--lib"); code != exitOK || !strings.Contains(out, "Created the package greeter") {
		t.Fatalf("new --lib: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	src, err := os.ReadFile(filepath.Join(dir, "greeter.vx"))
	if err != nil || !strings.Contains(string(src), "pub fn greet(") || strings.Contains(string(src), "fn main") {
		t.Errorf("greeter.vx: %v\n%s", err, src)
	}
	if code, out, errOut := runCLI("test", dir); code != exitOK || !strings.Contains(out, "1 test: 1 passed, 0 failed") || errOut != "" {
		t.Errorf("test: code %d, stdout %q, stderr %q", code, out, errOut)
	}
}

func TestNewRefuses(t *testing.T) {
	base := t.TempDir()
	empty := filepath.Join(base, "empty")
	if err := os.Mkdir(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := runCLI("new", empty); code != exitOK {
		t.Errorf("empty folder: code %d, stderr %q", code, errOut)
	}
	mainFile := filepath.Join(empty, "main.vx")
	before, _ := os.ReadFile(mainFile)
	os.WriteFile(mainFile, []byte("// mine\n"), 0o644)
	if code, _, errOut := runCLI("new", empty); code != exitError || !strings.Contains(errOut, "isn't empty") {
		t.Errorf("non-empty folder: code %d, stderr %q", code, errOut)
	}
	if after, _ := os.ReadFile(mainFile); string(after) != "// mine\n" || len(before) == 0 {
		t.Errorf("main.vx was replaced: %q", after)
	}
	file := filepath.Join(base, "taken")
	os.WriteFile(file, nil, 0o644)
	if code, _, errOut := runCLI("new", file); code != exitError || !strings.Contains(errOut, "isn't a folder") {
		t.Errorf("file: code %d, stderr %q", code, errOut)
	}
	for _, tt := range []struct{ name, want string }{
		{"my-app", "such as my_app"},
		{"fn", "such as my_fn"},
		{"9lives", "such as my_9lives"},
	} {
		if code, _, errOut := runCLI("new", filepath.Join(base, tt.name)); code != exitUsage || !strings.Contains(errOut, tt.want) {
			t.Errorf("%s: code %d, stderr %q", tt.name, code, errOut)
		}
	}
	if code, _, _ := runCLI("new"); code != exitUsage {
		t.Errorf("no name: code %d", code)
	}
	if code, out, _ := runCLI("help", "new"); code != exitOK || !strings.Contains(out, "--lib") {
		t.Errorf("help new: code %d, stdout %q", code, out)
	}
}

// A release asks for itself or newer; a dev build asks for nothing.
func TestNewManifest(t *testing.T) {
	tests := []struct{ version, want string }{
		{"0.2.0", "[package]\nname = \"app\"\nversion = \"0.1.0\"\nvex = \">=0.2.0\"\n"},
		{"0.2.0-dev+d7be702", "[package]\nname = \"app\"\nversion = \"0.1.0\"\n"},
		{"0.2.0-dev", "[package]\nname = \"app\"\nversion = \"0.1.0\"\n"},
	}
	for _, tt := range tests {
		if got := newManifest("app", tt.version); got != tt.want {
			t.Errorf("%s:\n%s", tt.version, got)
		}
	}
}
