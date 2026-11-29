package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Fails unless the file at [path] still holds [src].
func unchanged(t *testing.T, path, src string) {
	t.Helper()
	if got, err := os.ReadFile(path); err != nil || string(got) != src {
		t.Errorf("%s was changed: %q, %v", path, got, err)
	}
}

func TestBuildKeepsSourceFiles(t *testing.T) {
	files := map[string]string{
		"package.toml":   "[package]\nname = \"app\"\n\n[c]\nsources = [\"native/app.c\"]\n",
		"main.vx":        "import \"models\"\nfn main() { println(models.m()) }\n",
		"models/m.vx":    "pub fn m() -> int => 3\n",
		"native/app.c":   "int app_helper(void) { return 1; }\n",
		"models/note.md": "notes\n",
	}
	dir := t.TempDir()
	writeProject(t, dir, files)
	path := func(name string) string { return filepath.Join(dir, filepath.FromSlash(name)) }
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{dir, "-o", path("main.vx")}, "would replace the source file"},
		{[]string{path("main.vx"), "-o", path("models/m.vx")}, "would replace the source file"},
		{[]string{dir, "-o", path("package.toml")}, "would replace the source file"},
		{[]string{dir, "-o", path("native/app"), "--debug"}, "keeping the C would replace the source file"},
	} {
		if runtime.GOOS == "windows" && !strings.Contains(tt.want, "keeping") {
			// The program gets an .exe name there, which leaves the source alone.
			continue
		}
		code, _, errOut := runCLI(append([]string{"build"}, tt.args...)...)
		if code != exitUsage || !strings.Contains(errOut, tt.want) {
			t.Errorf("%v: code %d, stderr %q", tt.args, code, errOut)
		}
	}
	for name, src := range files {
		unchanged(t, path(name), src)
	}
}

func TestBuildDebugKeepsOtherCFiles(t *testing.T) {
	path := writeFile(t, "fn main() { println(\"hi\") }\n")
	out := filepath.Join(filepath.Dir(path), "tool")
	mine := "// my C\n"
	os.WriteFile(out+".c", []byte(mine), 0o644)
	code, _, errOut := runCLI("build", path, "-o", out, "--debug")
	if code != exitUsage || !strings.Contains(errOut, "which an earlier debug build didn't write") {
		t.Errorf("code %d, stderr %q", code, errOut)
	}
	unchanged(t, out+".c", mine)

	needCC(t)
	os.Remove(out + ".c")
	for i := range 2 {
		if code, _, errOut := runCLI("build", path, "-o", out, "--debug"); code != exitOK {
			t.Fatalf("debug build %d: code %d, stderr %q", i+1, code, errOut)
		}
	}
}
