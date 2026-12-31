package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/vex-language/vex-lang/compiler/cc"
	"github.com/vex-language/vex-lang/compiler/modules"
)

func runCLI(args ...string) (code int, stdout, stderr string) {
	var out, errOut bytes.Buffer
	code = run(args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestVersion(t *testing.T) {
	for _, arg := range []string{"version", "--version", "-v"} {
		code, out, _ := runCLI(arg)
		if code != exitOK || out != "vex "+modules.Version()+"\n" {
			t.Errorf("%s: code %d, output %q", arg, code, out)
		}
	}
}

// A program sees the version that `vex version` prints as `runtime.version`,
// in constants too.
func TestRuntimeVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "main.vx")
	src := "import \"vex:runtime\"\n\nconst banner = \"vex {runtime.version}\"\n\nfn main() {\n    println(banner)\n}\n"
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	_, want, _ := runCLI("version")
	if code, out, errOut := runCLI("run", path); code != exitOK || out != want {
		t.Errorf("run: code %d, output %q, want %q, stderr %q", code, out, want, errOut)
	}
	if testing.Short() {
		return
	}
	// A release build, with the version set as the release scripts set it.
	exe := filepath.Join(t.TempDir(), "vex"+exeSuffix())
	build := exec.Command("go", "build", "-ldflags", "-X github.com/vex-language/vex-lang/compiler/modules.release=9.8.7", "-o", exe, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	for _, args := range [][]string{{"version"}, {"run", path}} {
		out, err := exec.Command(exe, args...).Output()
		if err != nil || string(out) != "vex 9.8.7\n" {
			t.Errorf("vex %s: %v, output %q", strings.Join(args, " "), err, out)
		}
	}
}

func TestHelp(t *testing.T) {
	code, out, _ := runCLI("help")
	if code != exitOK || !strings.Contains(out, "Usage: vex <command>") || !strings.Contains(out, "version") {
		t.Errorf("help: code %d, output %q", code, out)
	}
	code, out, _ = runCLI("help", "version")
	if code != exitOK || !strings.HasPrefix(out, "Usage: vex version") {
		t.Errorf("help version: code %d, output %q", code, out)
	}
}

func TestNoArgsShowsUsage(t *testing.T) {
	code, _, errOut := runCLI()
	if code != exitUsage || !strings.Contains(errOut, "Usage:") {
		t.Errorf("no args: code %d, stderr %q", code, errOut)
	}
}

func TestUnknownCommand(t *testing.T) {
	code, _, errOut := runCLI("fly")
	if code != exitUsage || !strings.Contains(errOut, `unknown command "fly"`) {
		t.Errorf("unknown: code %d, stderr %q", code, errOut)
	}
}

func writeFile(t *testing.T, src string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "main.vx")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestTokens(t *testing.T) {
	path := writeFile(t, "let name = \"Vex\"\n")
	code, out, errOut := runCLI("tokens", path)
	if code != exitOK {
		t.Fatalf("code %d, stderr %q", code, errOut)
	}
	for _, want := range []string{"1:1      'let'", "identifier         name", `string             "Vex"`, "end of statement   newline", "end of file"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
}

func TestTokensReportsErrors(t *testing.T) {
	path := writeFile(t, "let s = \"abc\nlet t = a # b\n")
	code, _, errOut := runCLI("tokens", path)
	if code != exitError {
		t.Errorf("code %d, want %d", code, exitError)
	}
	for _, want := range []string{"error: unterminated string", "main.vx:1:9", "^^^^ add a closing \"", "comments start with //", "2 errors"} {
		if !strings.Contains(errOut, want) {
			t.Errorf("stderr missing %q:\n%s", want, errOut)
		}
	}
}

func TestTokensUsage(t *testing.T) {
	if code, _, _ := runCLI("tokens"); code != exitUsage {
		t.Errorf("code %d, want %d", code, exitUsage)
	}
	if code, _, errOut := runCLI("tokens", "missing.vx"); code != exitError || !strings.Contains(errOut, "missing.vx") {
		t.Errorf("missing file: code %d, stderr %q", code, errOut)
	}
}

func TestAST(t *testing.T) {
	path := writeFile(t, "fn main() {\n    let x = 1 + 2\n}\n")
	code, out, errOut := runCLI("ast", path)
	if code != exitOK {
		t.Fatalf("code %d, stderr %q", code, errOut)
	}
	want := "file\n  fn main\n    block\n      let x\n        +\n          1\n          2\n"
	if out != want {
		t.Errorf("output\n got:\n%s\nwant:\n%s", out, want)
	}
}

func TestASTReportsSyntaxErrors(t *testing.T) {
	path := writeFile(t, "fn main() {\n    if a = 1 {}\n}\n")
	code, _, errOut := runCLI("ast", path)
	if code != exitError || !strings.Contains(errOut, "use == to compare in a condition") {
		t.Errorf("code %d, stderr %q", code, errOut)
	}
	if code, _, _ := runCLI("ast"); code != exitUsage {
		t.Errorf("no file: code %d, want %d", code, exitUsage)
	}
}

func TestCheck(t *testing.T) {
	path := writeFile(t, "fn main() {\n    let n = 3\n    println(n + \" items\")\n}\n")
	code, _, errOut := runCLI("check", path)
	if code != exitError || !strings.Contains(errOut, `"{n} items"`) {
		t.Errorf("code %d, stderr %q", code, errOut)
	}
	path = writeFile(t, "fn main() {\n    println(\"hi\")\n}\n")
	if code, out, errOut := runCLI("check", path); code != exitOK || !strings.HasSuffix(out, ": no errors\n") {
		t.Errorf("code %d, stdout %q, stderr %q", code, out, errOut)
	}
}

func needCC(t *testing.T) {
	t.Helper()
	if _, err := cc.Command(); err != nil {
		t.Skip(err)
	}
}

func TestRun(t *testing.T) {
	needCC(t)
	path := writeFile(t, "fn main() {\n    println(\"sum: {1 + 2}\")\n}\n")
	code, out, errOut := runCLI("run", path)
	if code != exitOK || out != "sum: 3\n" {
		t.Errorf("code %d, stdout %q, stderr %q", code, out, errOut)
	}
	path = writeFile(t, "fn main() {\n    let xs = [1]\n    println(xs[3])\n}\n")
	code, _, errOut = runCLI("run", path)
	if code != exitError || !strings.Contains(errOut, "index 3 is out of range") || !strings.Contains(errOut, "main.vx:3") {
		t.Errorf("runtime error: code %d, stderr %q", code, errOut)
	}
	path = writeFile(t, "fn main() {\n    let n = 2;\n    println(n)\n}\n")
	code, out, errOut = runCLI("run", path)
	if code != exitOK || out != "2\n" || !strings.Contains(errOut, "warning: a ; isn't needed at the end of a line") {
		t.Errorf("warning: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	path = writeFile(t, "fn main() {\n    let n: int = \"x\"\n}\n")
	if code, _, errOut := runCLI("run", path); code != exitError || !strings.Contains(errOut, "expected int, found string") {
		t.Errorf("type error: code %d, stderr %q", code, errOut)
	}
	path = writeFile(t, "import \"vex:os\"\nfn main() {\n    println(os.args())\n    os.exit(3)\n}\n")
	for _, args := range [][]string{{"run", path, "a", "b c"}, {"run", path, "--", "a", "b c"}} {
		if code, out, errOut := runCLI(args...); code != 3 || out != "[\"a\", \"b c\"]\n" {
			t.Errorf("%q: code %d, stdout %q, stderr %q", args, code, out, errOut)
		}
	}
}

func TestRunIntoClosedPipe(t *testing.T) {
	needCC(t)
	path := writeFile(t, "fn main() {\n    for i in 0..1000000 { println(i) }\n}\n")
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	r.Close()
	defer w.Close()
	var errOut bytes.Buffer
	if code := run([]string{"run", path}, w, &errOut); code != 128+int(syscall.SIGPIPE) || errOut.Len() > 0 {
		t.Errorf("code %d, stderr %q", code, errOut.String())
	}
}

func TestRunMissingCFunction(t *testing.T) {
	needCC(t)
	path := writeFile(t, "extern fn vx_mylib_init() -> int\nfn main() {\n    println(vx_mylib_init())\n}\n")
	code, _, errOut := runCLI("run", path)
	if code != exitError || !strings.Contains(errOut, "linking failed") || strings.Contains(errOut, "bug in vex") {
		t.Errorf("code %d, stderr %q", code, errOut)
	}
}

func TestBuild(t *testing.T) {
	needCC(t)
	path := writeFile(t, "fn main() {\n    println(\"built\")\n}\n")
	exe := cc.Executable(filepath.Join(t.TempDir(), "app"))
	code, out, errOut := runCLI("build", path, "-o", strings.TrimSuffix(exe, ".exe"))
	if code != exitOK || out != "Built "+exe+"\n" {
		t.Fatalf("code %d, stdout %q, stderr %q", code, out, errOut)
	}
	got, err := exec.Command(exe).Output()
	if err != nil || string(got) != "built\n" {
		t.Errorf("running the binary: %q, %v", got, err)
	}
	if code, _, _ := runCLI("build", path, path); code != exitUsage {
		t.Errorf("two files: code %d", code)
	}
	if code, _, errOut := runCLI("build", t.TempDir()); code != exitError || !strings.Contains(errOut, "no package.toml") {
		t.Errorf("folder without a project file: code %d, stderr %q", code, errOut)
	}
}

func TestEmitC(t *testing.T) {
	path := writeFile(t, "fn main() {\n    println(\"hi\")\n}\n")
	code, out, _ := runCLI("emit-c", path)
	if code != exitOK || !strings.Contains(out, "VX_PFN void fn_main(void)") || !strings.Contains(out, "int main(int argc, char **argv)") {
		t.Errorf("code %d, output:\n%s", code, out)
	}
}

func TestBuildOutputPath(t *testing.T) {
	needCC(t)
	dir := t.TempDir()
	script := filepath.Join(dir, "script")
	src := "fn main() {\n    println(\"hi\")\n}\n"
	if err := os.WriteFile(script, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	// On Windows the program is script.exe, which leaves the source alone.
	if code, _, errOut := runCLI("build", script, "-o", script); cc.Executable(script) == script && (code != exitUsage || !strings.Contains(errOut, "would replace the source file")) {
		t.Errorf("same output as source: code %d, stderr %q", code, errOut)
	}
	if got, _ := os.ReadFile(script); string(got) != src {
		t.Errorf("source was changed: %q", got)
	}

	store := filepath.Join(dir, "store")
	if err := os.MkdirAll(store, 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(store, "package.toml"), []byte("[package]\nname = \"store\"\n"), 0o644)
	os.WriteFile(filepath.Join(store, "main.vx"), []byte(src), 0o644)
	exe := cc.Executable(filepath.Join(store, "store"))
	if code, out, errOut := runCLI("build", store, "-o", store); code != exitOK || out != "Built "+exe+"\n" {
		t.Fatalf("folder output: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	if got, err := exec.Command(exe).Output(); err != nil || string(got) != "hi\n" {
		t.Errorf("running the binary: %q, %v", got, err)
	}
}

func TestTest(t *testing.T) {
	needCC(t)
	dir := t.TempDir()
	files := map[string]string{
		"package.toml": "[package]\nname = \"calc\"\n",
		"main.vx": `fn add(a: int, b: int) -> int => a + b

fn parse(s: string) throws -> int {
    if s == "" {
        throw Error("empty input")
    }
    return 1
}

fn main() {
    println(add(1, 2))
}

test "adds in the same file" {
    expect(add(2, 2) == 4)
}
`,
		"main_test.vx": `test "adds two numbers" {
    expect(add(2, 3) == 5)
}

test "shows both sides" {
    expect(add(2, 3) == 6)
    let name: string? = "vex"
    expect(name == "vax", "names differ")
    expect(add(1, 1) > 2 && true)
}

test "passes an error up" throws {
    let n = try parse("")
    expect(n == 1)
}

test "crashes" {
    let xs: [int] = []
    println(xs[3])
}
`,
	}
	for name, src := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	code, out, errOut := runCLI("test", dir)
	want := `✓ adds in the same file
✓ adds two numbers
✗ shows both sides
  ` + filepath.Join(dir, "main_test.vx") + `:6: expect(add(2, 3) == 6)
    left:  5
    right: 6
  ` + filepath.Join(dir, "main_test.vx") + `:8: expect(name == "vax")
    names differ
    left:  "vex"
    right: "vax"
  ` + filepath.Join(dir, "main_test.vx") + `:9: expect(add(1, 1) > 2 && true)
✗ passes an error up
  error: empty input
✗ crashes

5 tests: 2 passed, 3 failed
`
	if code != exitError || out != want || !strings.Contains(errOut, "index 3 is out of range") {
		t.Errorf("code %d\nstdout:\n%s\nwant:\n%s\nstderr %q", code, out, want, errOut)
	}
	code, out, _ = runCLI("test", dir, "-filter", "adds")
	if code != exitOK || out != "✓ adds in the same file\n✓ adds two numbers\n\n2 tests: 2 passed, 0 failed\n" {
		t.Errorf("filter: code %d, stdout %q", code, out)
	}
	if code, out, _ := runCLI("test", dir, "-filter", "nothing"); code != exitError || out != "no tests match 'nothing'\n" {
		t.Errorf("no match: code %d, stdout %q", code, out)
	}
	// Other builds leave the tests out.
	if code, out, errOut := runCLI("run", dir); code != exitOK || out != "3\n" {
		t.Errorf("run: code %d, stdout %q, stderr %q", code, out, errOut)
	}

	path := writeFile(t, "test \"same\" {\n}\n\ntest \"same\" {\n}\n")
	if code, _, errOut := runCLI("test", path); code != exitError || !strings.Contains(errOut, "a test named 'same' is already on line 1") {
		t.Errorf("duplicate: code %d, stderr %q", code, errOut)
	}
	path = writeFile(t, "fn main() {\n    expect(1 == 1)\n}\n")
	if code, _, errOut := runCLI("run", path); code != exitError || !strings.Contains(errOut, "expect only works in tests") {
		t.Errorf("expect outside tests: code %d, stderr %q", code, errOut)
	}
	path = writeFile(t, "fn main() {}\n")
	if code, out, _ := runCLI("test", path); code != exitOK || out != "no tests\n" {
		t.Errorf("no tests: code %d, stdout %q", code, out)
	}
}

// A test file of a project is tested with the rest of its module, and
// only its own tests run.
func TestTestOneFileOfProject(t *testing.T) {
	needCC(t)
	dir := t.TempDir()
	writeProject(t, dir, map[string]string{
		"package.toml":  "[package]\nname = \"calc\"\n",
		"main.vx":       "fn add(a: int, b: int) -> int => a + b\n\nfn main() {}\n\ntest \"in main\" {\n    expect(add(1, 1) == 2)\n}\n",
		"main_test.vx":  "test \"adds\" {\n    expect(add(2, 3) == 5)\n}\n",
		"other_test.vx": "test \"other\" {\n    expect(add(0, 0) == 0)\n}\n",
	})
	code, out, errOut := runCLI("test", filepath.Join(dir, "main_test.vx"))
	if code != exitOK || out != "✓ adds\n\n1 test: 1 passed, 0 failed\n" {
		t.Errorf("test file: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	code, out, errOut = runCLI("test", filepath.Join(dir, "main.vx"))
	if code != exitOK || out != "✓ in main\n\n1 test: 1 passed, 0 failed\n" {
		t.Errorf("main file: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	if code, out, _ := runCLI("test", dir); code != exitOK || !strings.HasSuffix(out, "3 tests: 3 passed, 0 failed\n") {
		t.Errorf("project: code %d, stdout %q", code, out)
	}
}

// A test marked @expectFatal passes only when it stops with a fatal error
// whose message holds the text.
func TestTestExpectFatal(t *testing.T) {
	needCC(t)
	path := writeFile(t, `import "vex:isolate"

@expectFatal("out of range")
test "index past the end" {
    let xs = [1, 2, 3]
    println(xs[5])
}

@expectFatal
test "any fatal error" {
    assert(1 > 2)
}

@expectFatal("empty stack")
test "another message" {
    panic("boom")
}

@expectFatal("boom")
test "ends normally" {
    expect(true)
}

@expectFatal("boom")
test "fails an expect first" {
    expect(1 == 2)
    panic("boom")
}

@expectFatal("from an isolate")
test "in another isolate" {
    let n = run(isolate.run(fn() -> int {
        panic("from an isolate")
    }))
    expect(n == 1)
}
`)
	code, out, errOut := runCLI("test", path)
	want := `✓ index past the end
✓ any fatal error
✗ another message
  expected a fatal error containing "empty stack"
✗ ends normally
  expected a fatal error containing "boom", but the test ended without one
✗ fails an expect first
  ` + path + `:26: expect(1 == 2)
    left:  1
    right: 2
✓ in another isolate

6 tests: 3 passed, 3 failed
`
	if code != exitError || out != want || !strings.Contains(errOut, "error: boom") {
		t.Errorf("code %d\nstdout:\n%s\nwant:\n%s\nstderr %q", code, out, want, errOut)
	}
	if code, out, _ := runCLI("test", path, "-filter", "index"); code != exitOK || out != "✓ index past the end\n\n1 test: 1 passed, 0 failed\n" {
		t.Errorf("filter: code %d, stdout %q", code, out)
	}
	for _, tt := range []struct{ src, want string }{
		{"@expectFatal(\"x\")\nfn f() {}\n", "@expectFatal can't be used here"},
		{"@expectFatal(1)\ntest \"t\" {}\n", "expected a message in quotes"},
		{"@expectFatal @expectFatal\ntest \"t\" {}\n", "@expectFatal is written twice"},
		{"struct S {\n    @expectFatal\n    fn f() {}\n}\n", "@expectFatal can't be used here"},
	} {
		if code, _, errOut := runCLI("test", writeFile(t, tt.src)); code != exitError || !strings.Contains(errOut, tt.want) {
			t.Errorf("%q: code %d, stderr %q", tt.src, code, errOut)
		}
	}
}

// A test marked @debugOnly runs in a debug build and is skipped with
// --release, where os.isDebug is false.
func TestTestDebugOnly(t *testing.T) {
	needCC(t)
	path := writeFile(t, `import "vex:os"

test "always" {
    expect(true)
}

@debugOnly
test "checks a debug value" {
    expect(os.isDebug)
}

@debugOnly
@expectFatal("boom")
test "fatal in debug" {
    panic("boom")
}

@expectFatal("boom")
@debugOnly
test "fails in debug" {
    expect(1 == 2)
}
`)
	code, out, _ := runCLI("test", path)
	want := "✓ always\n✓ checks a debug value\n✓ fatal in debug\n✗ fails in debug\n  " + path + ":21: expect(1 == 2)\n    left:  1\n    right: 2\n\n4 tests: 3 passed, 1 failed\n"
	if code != exitError || out != want {
		t.Errorf("debug: code %d\nstdout:\n%s\nwant:\n%s", code, out, want)
	}
	code, out, errOut := runCLI("test", "--release", path)
	want = "✓ always\n- checks a debug value (skipped: debug only)\n- fatal in debug (skipped: debug only)\n- fails in debug (skipped: debug only)\n\n4 tests: 1 passed, 0 failed, 3 skipped\n"
	if code != exitOK || out != want {
		t.Errorf("release: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	if code, out, _ := runCLI("test", "--release", path, "-filter", "debug value"); code != exitOK || out != "- checks a debug value (skipped: debug only)\n\n1 test: 0 passed, 0 failed, 1 skipped\n" {
		t.Errorf("release filter: code %d, stdout %q", code, out)
	}
	if code, out, _ := runCLI("test", path, "-filter", "debug value"); code != exitOK || out != "✓ checks a debug value\n\n1 test: 1 passed, 0 failed\n" {
		t.Errorf("debug filter: code %d, stdout %q", code, out)
	}
	for _, tt := range []struct{ src, want string }{
		{"@debugOnly\nfn f() {}\n", "@debugOnly can't be used here"},
		{"@debugOnly\nenum E {\n    a\n}\n", "@debugOnly can't be used here"},
		{"@debugOnly(\"x\")\ntest \"t\" {}\n", "@debugOnly takes no arguments"},
		{"@debugOnly @debugOnly\ntest \"t\" {}\n", "@debugOnly is written twice"},
		{"struct S {\n    @debugOnly\n    fn f() {}\n}\n", "@debugOnly can't be used here"},
	} {
		if code, _, errOut := runCLI("test", writeFile(t, tt.src)); code != exitError || !strings.Contains(errOut, tt.want) {
			t.Errorf("%q: code %d, stderr %q", tt.src, code, errOut)
		}
	}
}

// A build leaves stack traces out unless asked; vex run keeps them.
func TestTestTimeout(t *testing.T) {
	needCC(t)
	path := writeFile(t, `test "first" { expect(true) }
fn spin() -> int {
    var x = 0
    while true { x += 1 }
}
test "spins" {
    print("partial")
    let _ = spin()
}
test "last" { expect(true) }
`)
	code, out, errOut := runCLI("test", path, "-timeout", "1")
	want := "\u2713 first\n\u2717 spins\n  timed out after 1 second\n\u2713 last\n\n3 tests: 2 passed, 1 failed\n"
	if code != exitError || out != want {
		t.Errorf("code %d, stdout %q", code, out)
	}
	// Windows has no signal to ask for the stacks.
	if runtime.GOOS != "windows" {
		for _, want := range []string{"SIGQUIT: the stacks of every task", "at spin (", "at test \"spins\""} {
			if !strings.Contains(errOut, want) {
				t.Errorf("stderr lacks %q:\n%s", want, errOut)
			}
		}
	}
	if code, _, _ := runCLI("test", path, "-timeout", "0"); code != exitUsage {
		t.Errorf("-timeout 0: code %d", code)
	}
}

func TestAwaitInTestPointsToRun(t *testing.T) {
	path := writeFile(t, "async fn one() -> int => 1\n\ntest \"one\" {\n    let v = await one()\n}\n")
	code, _, errOut := runCLI("test", path)
	if code == 0 || !strings.Contains(errOut, "tests can't be async; wait with run(future) instead") {
		t.Errorf("code %d, stderr %q", code, errOut)
	}
}

func TestBuildTraces(t *testing.T) {
	needCC(t)
	path := writeFile(t, "fn half(n: int) -> int {\n    return 10 / n\n}\n\nfn main() {\n    println(half(0))\n}\n")
	at := "--> " + path + ":2\n"
	trace := "  at half (" + path + ":2)\n  at main (" + path + ":6)\n"
	out := filepath.Join(t.TempDir(), "app")
	for _, tt := range []struct {
		flags []string
		trace bool
	}{{nil, false}, {[]string{"--traces"}, true}, {[]string{"--debug"}, true}} {
		args := append([]string{"build", path, "-o", out}, tt.flags...)
		if code, _, errOut := runCLI(args...); code != exitOK {
			t.Fatalf("build %v: code %d, stderr %q", tt.flags, code, errOut)
		}
		var errOut bytes.Buffer
		cmd := exec.Command(out)
		cmd.Stderr = &errOut
		cmd.Run()
		want := "error: division by zero\n " + at
		if tt.trace {
			want += trace
		}
		if errOut.String() != want {
			t.Errorf("build %v: stderr %q, want %q", tt.flags, errOut.String(), want)
		}
	}
	if code, _, errOut := runCLI("run", path); code != 1 || !strings.HasSuffix(errOut, trace) {
		t.Errorf("run: code %d, stderr %q", code, errOut)
	}
}

func TestBuildModes(t *testing.T) {
	needCC(t)
	path := writeFile(t, "import \"vex:os\"\nfn main() {\n    println(\"hi\", os.args())\n}\n")
	out := filepath.Join(filepath.Dir(path), "app")
	code, stdout, errOut := runCLI("build", path, "-o", out, "--debug")
	if code != exitOK || !strings.Contains(stdout, "Kept the C code in "+out+".c") {
		t.Fatalf("build --debug: code %d, stdout %q, stderr %q", code, stdout, errOut)
	}
	if c, err := os.ReadFile(out + ".c"); err != nil || !strings.Contains(string(c), "int main(") {
		t.Errorf("kept C: %v", err)
	}
	if got, err := exec.Command(out).Output(); err != nil || string(got) != "hi []\n" {
		t.Errorf("debug program: %q, %v", got, err)
	}
	code, stdout, errOut = runCLI("run", "--debug", "--sanitize=address,undefined", path, "a")
	if code != exitOK || stdout != "hi [\"a\"]\n" {
		t.Errorf("run with flags: code %d, stdout %q, stderr %q", code, stdout, errOut)
	}
	for _, tt := range []struct{ arg, want string }{
		{"--sanitize=memory", `unknown sanitizer "memory"`},
		{"--sanitize=thread,address", "can't be combined with address"},
	} {
		if code, _, errOut := runCLI("build", path, "-o", out, tt.arg); code != exitUsage || !strings.Contains(errOut, tt.want) {
			t.Errorf("%s: code %d, stderr %q", tt.arg, code, errOut)
		}
	}
	code, stdout, _ = runCLI("help", "build")
	for _, want := range []string{"--debug", "--sanitize=list", "--traces", "VEX_CFLAGS", "<out>.c",
		"iOS builds a library\n                    only", "By platform design an iOS app"} {
		if code != exitOK || !strings.Contains(stdout, want) {
			t.Errorf("help build lacks %q:\n%s", want, stdout)
		}
	}
}

// A debug build points the C of each statement at its Vex line, and any
// C after them from no Vex source back at the kept C file.
func TestBuildLineInfo(t *testing.T) {
	needCC(t)
	path := writeFile(t, "fn half(n: int) -> int {\n    let x = 10\n    return x / n\n}\n\nfn main() {\n    for i in 0..2 {\n        println(half(i + 1))\n    }\n    println(\"done\")\n}\n")
	out := filepath.Join(filepath.Dir(path), "app")
	if code, _, errOut := runCLI("build", path, "-o", out, "--debug"); code != exitOK {
		t.Fatalf("build --debug: code %d, stderr %q", code, errOut)
	}
	src, err := os.ReadFile(out + ".c")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(src), "\n")
	first := slices.Index(lines, "#line 1 "+strconv.Quote(path))
	if first < 0 {
		t.Fatalf("no directive naming %s", path)
	}
	for _, tt := range []struct {
		code string
		line int
	}{
		{"VX_PFN int64_t fn_half(", 1},
		{"int64_t v_x = INT64_C(10);", 2},
		{"vx_div(v_x, v_n", 3},
		{"VX_PFN void fn_main(", 6},
		{"vx_int_str(", 8},
		{`VX_LIT("done")`, 10},
	} {
		found := false
		// Only lines from the program's own file count, not those of the
		// standard library's functions, such as SourceLocation.toString.
		inFile := true
		for i := first + 1; i < len(lines); i++ {
			if strings.HasPrefix(lines[i], "#line ") && strings.Contains(lines[i], " \"") {
				inFile = strings.HasSuffix(lines[i], " "+strconv.Quote(path))
			}
			if !inFile || !strings.Contains(lines[i], tt.code) {
				continue
			}
			found = true
			want := fmt.Sprintf("#line %d", tt.line)
			if prev := lines[i-1]; prev != want && !strings.HasPrefix(prev, want+" ") {
				t.Errorf("%s: preceded by %q, want %q", tt.code, prev, want)
			}
		}
		if !found {
			t.Errorf("no C line holds %s", tt.code)
		}
	}
	// The program's own units come last and are mapped to the end, so
	// directives pointing back may be few or none.
	for i, l := range lines {
		var n int
		if _, err := fmt.Sscanf(l, "#line %d "+strconv.Quote(out+".c"), &n); err == nil && n != i+2 {
			t.Errorf("line %d points back at line %d, want %d", i+1, n, i+2)
		}
	}
	if got, err := exec.Command(out).Output(); err != nil || string(got) != "10\n5\ndone\n" {
		t.Errorf("debug program: %q, %v", got, err)
	}
	if code, c, _ := runCLI("emit-c", path); code != exitOK || strings.Contains(c, "#line") {
		t.Errorf("emit-c: code %d, has #line: %v", code, strings.Contains(c, "#line"))
	}

	lldb, err := exec.LookPath("lldb")
	if err != nil || runtime.GOOS == "windows" {
		t.Skip("no lldb to set a breakpoint with")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, lldb, "-b", "-o", "breakpoint set --file main.vx --line 3", out)
	got, err := cmd.CombinedOutput()
	if err != nil {
		t.Skipf("lldb: %v\n%s", err, got)
	}
	if !strings.Contains(string(got), "fn_half") || !strings.Contains(string(got), "main.vx:3") {
		t.Errorf("breakpoint at main.vx:3:\n%s", got)
	}
}

func TestDoc(t *testing.T) {
	path := writeFile(t, "/// Adds [a] and [b].\npub fn add(a: int, b: int) -> int => a + b\n\nfn main() {}\n")
	code, out, errOut := runCLI("doc", path, "add")
	if want := "fn add(a: int, b: int) -> int\n\n    Adds [a] and [b].\n"; code != exitOK || out != want {
		t.Errorf("doc add: code %d, output %q, stderr %q", code, out, errOut)
	}
	code, out, _ = runCLI("doc", "--text", path)
	if code != exitOK || !strings.HasPrefix(out, "module main\n\nFunctions:\n    fn add(a: int, b: int) -> int\n") {
		t.Errorf("doc --text: code %d, output %q", code, out)
	}
	code, _, errOut = runCLI("doc", path, "sub")
	if code != exitError || !strings.Contains(errOut, "no public declaration called 'sub'") {
		t.Errorf("doc sub: code %d, stderr %q", code, errOut)
	}
	dir := filepath.Join(t.TempDir(), "site")
	code, out, errOut = runCLI("doc", path, "-o", dir)
	if code != exitOK || !strings.HasPrefix(out, "Wrote the documentation of 1 module") {
		t.Fatalf("doc -o: code %d, output %q, stderr %q", code, out, errOut)
	}
	page, err := os.ReadFile(filepath.Join(dir, "main.html"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(page), "<pre class=\"sig\"><code>fn add(a: int, b: int) -&gt; int</code></pre>") {
		t.Errorf("page:\n%s", page)
	}
	if _, err := os.Stat(filepath.Join(dir, "index.html")); err != nil {
		t.Error(err)
	}
}

func TestDocStd(t *testing.T) {
	code, out, errOut := runCLI("doc", "vex:math", "abs")
	if code != exitOK || !strings.HasPrefix(out, "fn abs(x: int) -> int\n") {
		t.Errorf("doc vex:math abs: code %d, output %q, stderr %q", code, out, errOut)
	}
	code, _, errOut = runCLI("doc", "vex:nothing")
	if code != exitError || !strings.Contains(errOut, "unknown module 'vex:nothing'") {
		t.Errorf("doc vex:nothing: code %d, stderr %q", code, errOut)
	}
	code, _, _ = runCLI("doc", "a", "b", "c")
	if code != exitUsage {
		t.Errorf("doc a b c: code %d", code)
	}
}

func TestStackOverflowOffTheMainStack(t *testing.T) {
	needCC(t)
	if strings.Contains(os.Getenv("VEX_CFLAGS"), "sanitize") {
		t.Skip("sanitizers report stack overflows themselves")
	}
	depth := `
fn depth(n: int) -> int {
    if n < 0 { return 0 }
    return depth(n + 1) + depth(n - 1)
}
`
	tests := map[string]string{
		"task": `import "vex:time"
` + depth + `
async fn deep() -> int {
    await time.sleep(1)
    return depth(0)
}

async fn main() {
    println("start")
    println(await deep())
}
`,
		"isolate": `import "vex:isolate"
` + depth + `
async fn main() {
    println("start")
    println(await isolate.run(fn() -> int => depth(0)))
}
`,
	}
	stack := "4 MB"
	if runtime.GOOS == "windows" {
		stack = "1 MB"
	}
	wants := map[string]string{
		"task":    "error: stack overflow: too many nested function calls for a task's " + stack + " stack, probably a function that calls itself without stopping\n",
		"isolate": "error: stack overflow: too many nested function calls, probably a function that calls itself without stopping\n",
	}
	for name, src := range tests {
		t.Run(name, func(t *testing.T) {
			code, out, errOut := runCLI("run", writeFile(t, src))
			if want := wants[name]; code != exitError || out != "start\n" || errOut != want {
				t.Errorf("code %d, stdout %q, stderr %q", code, out, errOut)
			}
		})
	}
}
