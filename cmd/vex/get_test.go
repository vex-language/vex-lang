package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vex-language/vex-lang/compiler/packages"
)

// Creates a bare git repository holding [files], tagged [tag], and
// returns its file:// URL.
func gitRepo(t *testing.T, tag string, files map[string]string) string {
	t.Helper()
	base := t.TempDir()
	work, bare := filepath.Join(base, "work"), filepath.Join(base, "repo.git")
	writeProject(t, work, files)
	for _, args := range [][]string{
		{"init", "-q", "-b", "main", work},
		{"init", "-q", "--bare", bare},
		{"-C", work, "add", "-A"},
		{"-C", work, "-c", "user.name=test", "-c", "user.email=test@example.com", "commit", "-q", "-m", "release"},
		{"-C", work, "tag", tag},
		{"-C", work, "push", "-q", bare, "HEAD:refs/heads/main", "refs/tags/" + tag},
	} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	return "file://" + filepath.ToSlash(bare)
}

// Points the package cache at a new folder for the rest of the test, and
// empties it afterwards, since cached packages are read-only.
func useCache(t *testing.T) {
	t.Helper()
	t.Setenv("VEX_CACHE", filepath.Join(t.TempDir(), "cache"))
	t.Cleanup(func() { packages.CleanCache() })
}

func writeProject(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, src := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestGetAndRun(t *testing.T) {
	needCC(t)
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not found")
	}
	config := filepath.Join(t.TempDir(), "gitconfig")
	os.WriteFile(config, nil, 0o644)
	t.Setenv("GIT_CONFIG_GLOBAL", config)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	useCache(t)

	fmtURL := gitRepo(t, "v0.1.0", map[string]string{
		"package.toml": "[package]\nname = \"fmt\"\n",
		"fmt.vx":       "pub fn shout(s: string) -> string => s + \"!\"\n",
	})
	chartsURL := gitRepo(t, "v0.2.0", map[string]string{
		"package.toml":   "[package]\nname = \"charts\"\n\n[dependencies]\nfmt = { git = \"" + fmtURL + "\", version = \"0.1\" }\n",
		"charts.vx":      "import \"package:fmt\"\nimport \"line\"\n\npub fn title(s: string) -> string => fmt.shout(line.draw(s))\n",
		"line/line.vx":   "pub fn draw(s: string) -> string => \"~\" + s\n",
		"charts_test.vx": "not loaded\n",
	})
	app := t.TempDir()
	writeProject(t, app, map[string]string{
		"package.toml": "[package]\nname = \"app\"\n",
		"main.vx":      "import \"package:charts\"\nimport \"package:charts/line\"\n\nfn main() {\n    println(charts.title(\"sales\"))\n    println(line.draw(\"x\"))\n}\n",
	})
	wd, _ := os.Getwd()
	if err := os.Chdir(app); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(wd)

	code, out, errOut := runCLI("get", chartsURL)
	if code != exitOK {
		t.Fatalf("get: code %d, stderr %q", code, errOut)
	}
	if !strings.Contains(out, "Added charts 0.2.0\n") || !strings.HasSuffix(out, "Locked 2 packages in package.lock\n") {
		t.Errorf("get output %q", out)
	}
	code, out, errOut = runCLI("run")
	if code != exitOK || out != "~sales!\n~x\n" {
		t.Fatalf("run: code %d, stdout %q, stderr %q", code, out, errOut)
	}

	// A changed file in the cache stops the build.
	filepath.WalkDir(os.Getenv("VEX_CACHE"), func(p string, d os.DirEntry, err error) error {
		if err == nil && d.Name() == "fmt.vx" {
			os.Chmod(p, 0o644)
			os.WriteFile(p, []byte("pub fn shout(s: string) -> string => s\n"), 0o644)
		}
		return nil
	})
	code, _, errOut = runCLI("check")
	if code != exitError || !strings.Contains(errOut, "doesn't match package.lock") {
		t.Errorf("tampered: code %d, stderr %q", code, errOut)
	}

	code, _, errOut = runCLI("get", "--path")
	if code != exitUsage {
		t.Errorf("get --path without a value: code %d, stderr %q", code, errOut)
	}
}

func TestPackageImportWithoutDependency(t *testing.T) {
	app := t.TempDir()
	writeProject(t, app, map[string]string{
		"package.toml": "[package]\nname = \"app\"\n",
		"main.vx":      "import \"package:ui\"\nfn main() {}\n",
	})
	code, _, errOut := runCLI("check", app)
	if code != exitError || !strings.Contains(errOut, "no package 'ui' in package.toml") || !strings.Contains(errOut, "vex get") {
		t.Errorf("code %d, stderr %q", code, errOut)
	}
}

func TestCleanCache(t *testing.T) {
	useCache(t)
	build := filepath.Join(t.TempDir(), "build")
	t.Setenv("VEX_BUILD_CACHE", build)
	fill := func() {
		os.MkdirAll(build, 0o755)
		os.WriteFile(filepath.Join(build, "sqlite-abc.o"), []byte("x"), 0o644)
	}
	gone := func() bool {
		_, err := os.Stat(build)
		return os.IsNotExist(err)
	}

	fill()
	if code, out, errOut := runCLI("clean", "--packages"); code != exitOK || out != "Removed the packages in "+os.Getenv("VEX_CACHE")+"\n" || gone() {
		t.Errorf("clean --packages: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	if code, out, errOut := runCLI("clean", "--cache"); code != exitOK || !strings.HasPrefix(out, "Removed the packages in ") || gone() {
		t.Errorf("clean --cache: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	if code, out, errOut := runCLI("clean", "--build"); code != exitOK || out != "Removed the build cache in "+build+"\n" || !gone() {
		t.Errorf("clean --build: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	fill()
	if code, out, errOut := runCLI("clean"); code != exitOK || !strings.Contains(out, "Nothing to remove") || gone() {
		t.Errorf("clean: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	if code, out, errOut := runCLI("clean", "--build", "--packages"); code != exitOK || !strings.Contains(out, "build cache") || !strings.Contains(out, "packages") || !gone() {
		t.Errorf("clean --build --packages: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	if code, _, errOut := runCLI("clean", "extra"); code != exitUsage || !strings.Contains(errOut, "Usage: vex clean [--build] [--packages]") {
		t.Errorf("clean extra: code %d, stderr %q", code, errOut)
	}
}

func TestPathDependencyRun(t *testing.T) {
	needCC(t)
	useCache(t)
	// An example inside the ui package uses it by path, and ui uses
	// widgets, a folder next to it, by path too.
	base := t.TempDir()
	writeProject(t, base, map[string]string{
		"ui/package.toml":                  "[package]\nname = \"ui\"\nversion = \"0.1.0\"\n\n[dependencies]\nwidgets = { path = \"../widgets\" }\n",
		"ui/ui.vx":                         "import \"package:widgets\"\n\npub fn greet(name: string) -> string => widgets.boxed(\"Hello, {name}!\")\n",
		"ui/state/state.vx":                "pub fn count() -> int => 3\n",
		"widgets/package.toml":             "[package]\nname = \"widgets\"\nversion = \"0.1.0\"\n",
		"widgets/widgets.vx":               "pub fn boxed(s: string) -> string => \"[\" + s + \"]\"\n",
		"ui/examples/counter/package.toml": "[package]\nname = \"counter\"\nversion = \"0.1.0\"\n\n[dependencies]\nui = { path = \"../..\" }\n",
		"ui/examples/counter/main.vx":      "import \"package:ui\"\nimport \"package:ui/state\"\n\nfn main() {\n    println(ui.greet(\"x\"), state.count())\n}\n",
	})
	counter := filepath.Join(base, "ui", "examples", "counter")
	code, out, errOut := runCLI("run", counter)
	if code != exitOK || out != "[Hello, x!] 3\n" {
		t.Fatalf("run: code %d, stdout %q, stderr %q", code, out, errOut)
	}

	// Edits in a path package show up in the next build.
	writeProject(t, base, map[string]string{"widgets/widgets.vx": "pub fn boxed(s: string) -> string => \"<\" + s + \">\"\n"})
	code, out, errOut = runCLI("run", counter)
	if code != exitOK || out != "<Hello, x!> 3\n" {
		t.Fatalf("run after an edit: code %d, stdout %q, stderr %q", code, out, errOut)
	}

	wd, _ := os.Getwd()
	if err := os.Chdir(counter); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(wd)
	if code, _, errOut := runCLI("get"); code != exitOK {
		t.Fatalf("get: code %d, stderr %q", code, errOut)
	}
	lock, _ := os.ReadFile("package.lock")
	if !strings.Contains(string(lock), "name = \"ui\"\npath = \"../..\"\n") || !strings.Contains(string(lock), "name = \"widgets\"\npath = \"../../../widgets\"\n") {
		t.Errorf("lock file:\n%s", lock)
	}
	if code, _, errOut := runCLI("check"); code != exitOK {
		t.Errorf("check: code %d, stderr %q", code, errOut)
	}
}
