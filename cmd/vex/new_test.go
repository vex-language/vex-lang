package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vex-language/vex-lang/compiler/cc"
	"github.com/vex-language/vex-lang/compiler/extensions"
	"github.com/vex-language/vex-lang/compiler/modules"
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

func TestNewAppWithoutUI(t *testing.T) {
	for _, flag := range []string{"--app", "-app", "--app=1", "-app=true"} {
		dir := filepath.Join(t.TempDir(), "myapp")
		code, _, errOut := runCLI("new", flag, dir)
		if code != exitUsage || !strings.Contains(errOut, "Vex UI, which isn't installed") {
			t.Errorf("new %s: code %d, stderr %q", flag, code, errOut)
		}
		if _, err := os.Stat(dir); err == nil {
			t.Errorf("new %s left %s behind", flag, dir)
		}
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

// Runs git with [args] in [dir] and returns its trimmed output.
func gitOut(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// A new project is a git repository with nothing committed, unless
// --no-git is given or it is inside a repository already.
func TestNewGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git isn't installed")
	}
	t.Setenv(extensionEnv, "")
	for _, k := range gitRepoEnv {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}
	base := t.TempDir()
	isRepo := func(dir string) bool {
		_, err := os.Stat(filepath.Join(dir, ".git"))
		return err == nil
	}
	for _, args := range [][]string{{"new"}, {"new", "--lib"}} {
		dir := filepath.Join(base, fmt.Sprintf("p%d", len(args)))
		if code, _, errOut := runCLI(append(args, dir)...); code != exitOK {
			t.Fatalf("%v: %d %q", args, code, errOut)
		}
		if !isRepo(dir) {
			t.Errorf("%v: no repository in %s", args, dir)
		}
		if _, err := gitOut(t, dir, "rev-parse", "--verify", "HEAD"); err == nil {
			t.Errorf("%v: made a commit", args)
		}
		// The .gitignore leaves only the sources untracked after a build.
		if _, err := cc.Command(); err == nil && len(args) == 1 {
			if code, _, errOut := runCLI("build", dir, "-o", dir, "--debug"); code != exitOK {
				t.Fatalf("build: %d %q", code, errOut)
			}
			status, _ := gitOut(t, dir, "status", "--porcelain", "--untracked-files=all")
			want := "?? .gitignore\n?? README.md\n?? main.vx\n?? main_test.vx\n?? package.toml"
			if status != want {
				t.Errorf("status after build:\n%s\nwant:\n%s", status, want)
			}
		}
	}
	if code, _, errOut := runCLI("new", "--no-git", filepath.Join(base, "plain")); code != exitOK || isRepo(filepath.Join(base, "plain")) {
		t.Errorf("--no-git: %d %q, repository %v", code, errOut, isRepo(filepath.Join(base, "plain")))
	}
	if _, err := os.Stat(filepath.Join(base, "plain", ".gitignore")); err != nil {
		t.Errorf("--no-git: %v", err)
	}

	// Inside a repository the project is left to it, and the repository
	// is untouched.
	outer := filepath.Join(base, "outer")
	if out, err := gitOut(t, base, "init", "--quiet", outer); err != nil {
		t.Fatal(out)
	}
	before, _ := gitOut(t, outer, "status", "--porcelain")
	if code, _, errOut := runCLI("new", filepath.Join(outer, "tools", "inner")); code != exitOK {
		t.Fatalf("nested: %d %q", code, errOut)
	}
	if isRepo(filepath.Join(outer, "tools", "inner")) {
		t.Error("nested: made a repository inside one")
	}
	if after, _ := gitOut(t, outer, "status", "--porcelain", "--untracked-files=no"); after != before {
		t.Errorf("nested: outer status %q, was %q", after, before)
	}
	if _, err := gitOut(t, outer, "rev-parse", "--verify", "HEAD"); err == nil {
		t.Error("nested: committed to the outer repository")
	}

	// Without git on PATH the project is made without a repository.
	t.Run("no git", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		dir := filepath.Join(base, "nogit")
		if code, _, errOut := runCLI("new", dir); code != exitOK || isRepo(dir) {
			t.Errorf("%d %q, repository %v", code, errOut, isRepo(dir))
		}
	})

	// A template's own .gitignore is kept; one without gets a program's.
	root := fakeSDK(t, "ui", modules.Version(), "devices")
	tmpl := filepath.Join(root, extensions.Folder, "ui", "templates", "app")
	if code, _, errOut := runCLI("new", "--app", filepath.Join(base, "app_one")); code != exitOK {
		t.Fatalf("new --app: %d %q", code, errOut)
	}
	if b, _ := os.ReadFile(filepath.Join(base, "app_one", ".gitignore")); !strings.Contains(string(b), "/app_one.exe\n") {
		t.Errorf("template without .gitignore got:\n%s", b)
	}
	if !isRepo(filepath.Join(base, "app_one")) {
		t.Error("new --app: no repository")
	}
	if err := os.WriteFile(filepath.Join(tmpl, ".gitignore"), []byte("/build/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := runCLI("new", "--app", "--no-git", filepath.Join(base, "app_two")); code != exitOK {
		t.Fatalf("new --app: %d %q", code, errOut)
	}
	if b, _ := os.ReadFile(filepath.Join(base, "app_two", ".gitignore")); string(b) != "/build/\n" {
		t.Errorf("template's .gitignore became:\n%s", b)
	}
	if isRepo(filepath.Join(base, "app_two")) {
		t.Error("new --app --no-git: made a repository")
	}
}
