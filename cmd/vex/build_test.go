package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/vex-language/vex-lang/compiler/cc"
	"github.com/vex-language/vex-lang/compiler/codegen"
	"github.com/vex-language/vex-lang/compiler/modules"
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

// Every kind of output goes into folders that don't exist yet, which the
// build creates, and an output ending in a separator names a new folder.
func TestBuildCreatesOutputFolders(t *testing.T) {
	needCC(t)
	path := writeFile(t, "fn main() { println(\"hi\") }\n")
	dir := t.TempDir()
	kinds := []struct {
		flag, file string
	}{
		{"", cc.Executable("app")},
		{"--shared", "libapp.so"},
	}
	if runtime.GOOS != "windows" {
		kinds = append(kinds, struct{ flag, file string }{"--archive", "libapp.a"})
	}
	if runtime.GOOS == "darwin" {
		kinds = append(kinds, struct{ flag, file string }{"--reloadable", "libapp.dylib"})
	}
	for _, k := range kinds {
		out := filepath.Join(dir, "out"+k.flag, "nested", k.file)
		args := []string{"build", path, "-o", out}
		if k.flag != "" {
			args = append(args, k.flag)
		}
		if code, _, errOut := runCLI(args...); code != exitOK {
			t.Errorf("%q: code %d, stderr %q", k.flag, code, errOut)
			continue
		}
		if _, err := os.Stat(out); err != nil {
			t.Errorf("%q: %v", k.flag, err)
		}
	}
	folder := filepath.Join(dir, "newdir", "bin") + string(filepath.Separator)
	if code, _, errOut := runCLI("build", path, "-o", folder); code != exitOK {
		t.Fatalf("folder: code %d, stderr %q", code, errOut)
	}
	name := strings.TrimSuffix(filepath.Base(path), ".vx")
	if _, err := os.Stat(filepath.Join(folder, cc.Executable(name))); err != nil {
		t.Errorf("folder: %v", err)
	}
}

// A static library for Windows is refused with the reason, since the
// MinGW linker can't link it into one object.
func TestBuildWindowsArchive(t *testing.T) {
	needCC(t)
	path := writeFile(t, "fn main() { println(\"hi\") }\n")
	out := filepath.Join(t.TempDir(), "libapp.a")
	code, _, errOut := runCLI("build", path, "-o", out, "--target", "windows-x64", "--archive")
	if code != exitError || !strings.Contains(errOut, "a static library for windows-x64 can't be built yet") || strings.Contains(errOut, "bug in vex") {
		t.Errorf("code %d, stderr %q", code, errOut)
	}
}

func TestBuildOutputFolder(t *testing.T) {
	src := "fn main() { println(\"hi\") }\n"
	dir := t.TempDir()
	writeProject(t, dir, map[string]string{
		"p2/package.toml": "[package]\nname = \"p2\"\n",
		"p2/main.vx":      "import \"p2\" as inner\nfn main() { println(inner.q()) }\n",
		"p2/p2/q.vx":      "pub fn q() -> int => 1\n",
		"ro/keep":         "",
		"script.vx":       src,
	})
	project := filepath.Join(dir, "p2")
	script := filepath.Join(dir, "script.vx")
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{project, "-o", filepath.Join(project, "p2")}, "is a folder"},
		{[]string{script, "-o", filepath.Join(dir, "ro", "keep", "out")}, "can't create the folder"},
	} {
		code, _, errOut := runCLI(append([]string{"build"}, tt.args...)...)
		if code != exitUsage || !strings.Contains(errOut, tt.want) {
			t.Errorf("%v: code %d, stderr %q", tt.args, code, errOut)
		}
	}
	if runtime.GOOS != "windows" && os.Getuid() != 0 {
		ro := filepath.Join(dir, "ro")
		os.Chmod(ro, 0o555)
		defer os.Chmod(ro, 0o755)
		code, _, errOut := runCLI("build", script, "-o", filepath.Join(ro, "x"))
		if code != exitUsage || !strings.Contains(errOut, "isn't writable") {
			t.Errorf("read-only folder: code %d, stderr %q", code, errOut)
		}
	}

	// From inside the project, the default output names the module folder.
	wd, _ := os.Getwd()
	if err := os.Chdir(project); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(wd)
	if code, _, errOut := runCLI("build"); code != exitUsage || !strings.Contains(errOut, "p2 is a folder") {
		t.Errorf("build in the project: code %d, stderr %q", code, errOut)
	}
	if _, err := os.Stat(cc.Executable(filepath.Join(project, "p2", "p2"))); err == nil {
		t.Errorf("the program was written into the module folder")
	}
}

func TestRunDecodesFieldDefaultCalls(t *testing.T) {
	needCC(t)
	path := writeFile(t, "import \"vex:json\"\nfn seven() -> int => 7\nstruct S: Codable {\n    n: int = seven()\n    b: Bytes = Bytes()\n}\nfn main() throws {\n    let s: S = try json.decode(\"\\{\\}\")\n    println(s.n, s.b.len)\n}\n")
	if code, out, errOut := runCLI("run", path); code != exitOK || out != "7 0\n" {
		t.Errorf("code %d, stdout %q, stderr %q", code, out, errOut)
	}
}

func TestRunFileWithoutExtension(t *testing.T) {
	needCC(t)
	dir := t.TempDir()
	writeProject(t, dir, map[string]string{"script": "import \"vex:os\"\nfn main() { println(os.args()) }\n"})
	wd, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(wd)
	if code, out, errOut := runCLI("run", "script", "a"); code != exitOK || out != "[\"a\"]\n" {
		t.Errorf("code %d, stdout %q, stderr %q", code, out, errOut)
	}
}

func TestExpectComparesConvertedSides(t *testing.T) {
	needCC(t)
	path := writeFile(t, "fn main() {}\ntest \"converts\" {\n    let k: AnyHashable = 7\n    let o: AnyHashable? = 7\n    expect(k == 7)\n    expect(o == 7)\n    assert(k == 7)\n    expect(k == 8)\n}\n")
	_, out, errOut := runCLI("test", path)
	if !strings.Contains(out, "left:  7\n    right: 8\n") {
		t.Errorf("stdout %q, stderr %q", out, errOut)
	}
}

func TestTestEndsOpenLines(t *testing.T) {
	needCC(t)
	path := writeFile(t, "fn main() {}\ntest \"prints\" {\n    print(\"no newline\")\n}\ntest \"fails\" {\n    print(\"partial\")\n    expect(false)\n}\n")
	_, out, _ := runCLI("test", path)
	for _, want := range []string{"no newline\n\u2713 prints\n", "partial\n\u2717 fails\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

// A program whose output and C depend on `os.isDebug`, through `if`,
// `!`, `&&`, `||` and `guard`. Only debug builds can print the markers.
const isDebugProgram = `import "vex:os"

fn twice(n: int) -> int {
    guard !os.isDebug else {
        println("debug marker guard")
        return n * 2
    }
    return n
}

fn main() {
    var verbose = false
    if os.isDebug {
        println("debug marker if")
    } else {
        println("release")
    }
    if !os.isDebug && !verbose {
        println("release and quiet")
    }
    if os.isDebug && verbose {
        println("debug marker and")
    }
    if os.isDebug || verbose {
        println("debug or verbose")
    }
    println(twice(21))
}

test "is debug" {
    expect(os.isDebug)
}
`

func TestIsDebug(t *testing.T) {
	path := writeFile(t, isDebugProgram)
	debugOut := "debug marker if\ndebug or verbose\ndebug marker guard\n42\n"
	releaseOut := "release\nrelease and quiet\n21\n"

	// The release C leaves out the debug branches entirely.
	for _, release := range []bool{false, true} {
		var errOut strings.Builder
		prog, info, code := loadWith(modules.Options{Release: release}, path, &errOut)
		if code != exitOK {
			t.Fatalf("release %v: code %d, stderr %q", release, code, errOut.String())
		}
		src := generate(prog, info, codegen.Options{})
		if got := strings.Count(src, "debug marker"); release && got != 0 || !release && got != 3 {
			t.Errorf("release %v: the C has %d debug markers", release, got)
		}
	}

	needCC(t)
	if code, out, errOut := runCLI("run", path); code != exitOK || out != debugOut {
		t.Errorf("run: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	if code, out, errOut := runCLI("test", path); code != exitOK || !strings.Contains(out, "✓ is debug") {
		t.Errorf("test: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	dir := t.TempDir()
	for _, tt := range []struct {
		args []string
		want string
	}{
		{nil, releaseOut},
		{[]string{"--traces"}, releaseOut},
		{[]string{"--debug"}, debugOut},
	} {
		out := filepath.Join(dir, "app")
		args := append([]string{"build", path, "-o", out}, tt.args...)
		if code, _, errOut := runCLI(args...); code != exitOK {
			t.Fatalf("%v: code %d, stderr %q", tt.args, code, errOut)
		}
		got, err := exec.Command(cc.Executable(out)).Output()
		if err != nil || string(got) != tt.want {
			t.Errorf("%v: output %q, %v", tt.args, got, err)
		}
		os.Remove(out + ".c")
	}
}

// A release build gives nil for every `declaredAt` and writes no source
// locations of types into the C.
func TestDeclaredAtRelease(t *testing.T) {
	src := "struct Point {\n    x: int\n}\n\nfn main() {\n    let at = Point(x: 1).runtimeType.declaredAt\n    println(at == nil, at?.line ?? 0)\n}\n"
	path := writeFile(t, src)
	for _, release := range []bool{false, true} {
		var errOut strings.Builder
		prog, info, code := loadWith(modules.Options{Release: release}, path, &errOut)
		if code != exitOK {
			t.Fatalf("release %v: code %d, stderr %q", release, code, errOut.String())
		}
		c := generate(prog, info, codegen.Options{})
		if got := strings.Contains(c, "tyat_"); got == release {
			t.Errorf("release %v: the C has type locations: %v", release, got)
		}
	}
	needCC(t)
	exe := filepath.Join(t.TempDir(), "app")
	if code, _, errOut := runCLI("build", path, "-o", exe); code != exitOK {
		t.Fatalf("release build: code %d, stderr %q", code, errOut)
	}
	if out, err := exec.Command(exe).Output(); err != nil || string(out) != "true 0\n" {
		t.Errorf("release: %q, %v", out, err)
	}
	if code, out, errOut := runCLI("run", path); code != exitOK || out != "false 1\n" {
		t.Errorf("debug: code %d, stdout %q, stderr %q", code, out, errOut)
	}
}

// --opt sets the C optimization level of the program's own C, its
// project's C and its packages' C apart from --debug, which still decides
// os.isDebug.
func TestOptLevel(t *testing.T) {
	needCC(t)
	useCache(t)
	t.Setenv("VEX_BUILD_CACHE", filepath.Join(t.TempDir(), "build"))
	base := t.TempDir()
	probe := "#include <stdint.h>\nint64_t %s_optimized(void) {\n#ifdef __OPTIMIZE__\n    return 1;\n#else\n    return 0;\n#endif\n}\n"
	writeProject(t, base, map[string]string{
		"probe/package.toml": "[package]\nname = \"probe\"\nversion = \"0.1.0\"\n\n[c]\nsources = [\"probe.c\"]\n",
		"probe/probe.c":      fmt.Sprintf(probe, "pkg"),
		"probe/probe.vx":     "extern fn pkg_optimized() -> int\n\npub fn optimized() -> int => pkg_optimized()\n",
		"app/package.toml":   "[package]\nname = \"app\"\nversion = \"0.1.0\"\n\n[c]\nsources = [\"app.c\"]\n\n[dependencies]\nprobe = { path = \"../probe\" }\n",
		"app/app.c":          fmt.Sprintf(probe, "app"),
		"app/main.vx":        "import \"package:probe\"\nimport \"vex:os\"\n\nextern fn app_optimized() -> int\n\nfn main() {\n    println(\"{os.isDebug} {app_optimized()} {probe.optimized()}\")\n}\n",
	})
	app := filepath.Join(base, "app")
	exe := filepath.Join(t.TempDir(), "app")
	for _, tt := range []struct {
		args []string
		want string
	}{
		{nil, "false 1 1\n"},
		{[]string{"--opt", "0"}, "false 0 0\n"},
		{[]string{"--debug"}, "true 0 0\n"},
		{[]string{"--debug", "--opt", "2"}, "true 1 1\n"},
	} {
		args := append([]string{"build", app, "-o", exe}, tt.args...)
		if code, out, errOut := runCLI(args...); code != exitOK {
			t.Fatalf("%v: code %d, stdout %q, stderr %q", tt.args, code, out, errOut)
		}
		got, err := exec.Command(cc.Executable(exe)).Output()
		if err != nil || string(got) != tt.want {
			t.Errorf("%v: output %q, %v", tt.args, got, err)
		}
	}
	if code, out, errOut := runCLI("run", "--opt", "1", app); code != exitOK || out != "true 1 1\n" {
		t.Errorf("run --opt 1: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	for _, args := range [][]string{{"build", "--opt", "4", app}, {"run", "--opt", "fast", app}, {"test", "--opt", "-1", app}} {
		if code, _, errOut := runCLI(args...); code != exitUsage || !strings.Contains(errOut, "use 0, 1, 2 or 3") {
			t.Errorf("%q: code %d, stderr %q", args, code, errOut)
		}
	}
}

// Tests built with `vex test --release` see `os.isDebug` false, with or
// without sanitizers, and still report a failing test.
func TestTestRelease(t *testing.T) {
	needCC(t)
	path := writeFile(t, "import \"vex:os\"\n\nfn main() {}\n\ntest \"mode\" {\n    println(\"isDebug:\", os.isDebug)\n}\n\nfn check(n: int) {\n    expect(n == 2)\n}\n\ntest \"fails\" {\n    check(3)\n}\n")
	for _, tt := range []struct {
		args []string
		want string
	}{
		{nil, "isDebug: true\n"},
		{[]string{"--release"}, "isDebug: false\n"},
		{[]string{"--sanitize=address,undefined", "--release"}, "isDebug: false\n"},
	} {
		args := append(append([]string{"test"}, tt.args...), path)
		code, out, errOut := runCLI(args...)
		if code != exitError || !strings.HasPrefix(out, tt.want+"✓ mode\n") {
			t.Errorf("%v: code %d, stdout %q, stderr %q", tt.args, code, out, errOut)
		}
		for _, want := range []string{"✗ fails\n", ".vx:10: expect(n == 2)\n    left:  3\n", "2 tests: 1 passed, 1 failed"} {
			if !strings.Contains(out, want) {
				t.Errorf("%v: output lacks %q:\n%s", tt.args, want, out)
			}
		}
	}
	if code, out, _ := runCLI("test", "--release", "-filter", "mode", path); code != exitOK || out != "isDebug: false\n✓ mode\n\n1 test: 1 passed, 0 failed\n" {
		t.Errorf("filtered: code %d, stdout %q", code, out)
	}
	if code, _, errOut := runCLI("test", "--release", "--debug", path); code != exitUsage || !strings.Contains(errOut, "--release and --debug") {
		t.Errorf("--release --debug: code %d, stderr %q", code, errOut)
	}

	root := t.TempDir()
	writeProject(t, root, map[string]string{
		"package.toml":          "[package]\nname = \"app\"\n",
		"main.vx":               "fn main() {}\n",
		"app_test.vx":           "import \"vex:os\"\n\ntest \"root\" {\n    expect(!os.isDebug)\n}\n",
		"util/package.toml":     "[package]\nname = \"util\"\n",
		"util/util.vx":          "import \"vex:os\"\n\ntest \"nested\" {\n    expect(!os.isDebug)\n}\n",
		"models/models.vx":      "pub fn one() -> int => 1\n",
		"test/models/m_test.vx": "import \"vex:os\"\n\ntest \"module\" {\n    expect(!os.isDebug)\n}\n",
	})
	if code, out, errOut := runCLI("test", "--release", filepath.Join(root, "...")); code != exitOK || !strings.Contains(out, "3 folders: 3 passed, 0 failed") {
		t.Errorf("./...: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	if code, out, errOut := runCLI("test", "--release", filepath.Join(root, "models")); code != exitOK || !strings.Contains(out, "✓ module") {
		t.Errorf("module: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	if code, out, _ := runCLI("test", filepath.Join(root, "...")); code != exitError || !strings.Contains(out, "✗ root") {
		t.Errorf("debug ./...: code %d, stdout %q", code, out)
	}
	code, out, _ := runCLI("help", "test")
	if code != exitOK || !strings.Contains(out, "--release") {
		t.Errorf("help test lacks --release:\n%s", out)
	}
}
