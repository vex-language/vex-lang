package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vex-language/vex-lang/compiler/cc"
)

// Tests for `vex test --archive`: a passing and a failing test, which
// prints the file its test is declared in.
const archiveTests = `import "vex:testing"

fn add(a: int, b: int) -> int => a + b

fn main() {}

test "adds" {
    expect(add(1, 2) == 3)
    println("in {testing.testFile}")
}

test "fails" {
    expect(add(2, 2) == 5)
}
`

// The host of a test library: its main is vex_test_main.
const archiveHost = "#include \"calc.h\"\n\nint main(int argc, char **argv) { return vex_test_main(argc, argv); }\n"

// Returns the output vex_test_main prints for [archiveTests] in [path],
// with only the passing test when [filtered].
func archiveOutput(path string, filtered bool) string {
	out := "in " + path + "\n✓ adds\n"
	if filtered {
		return out + "\n1 test: 1 passed, 0 failed\n"
	}
	return out + "✗ fails\n  " + path + ":13: expect(add(2, 2) == 5)\n    left:  4\n    right: 5\n\n2 tests: 1 passed, 1 failed\n"
}

// Writes [archiveTests] and the host to a temporary folder and builds the
// tests into libcalc.a there with [flags]. Returns the folder, the test
// file and the link arguments vex test printed.
func buildArchiveTests(t *testing.T, flags ...string) (dir, path string, links []string) {
	t.Helper()
	dir = t.TempDir()
	path = filepath.Join(dir, "calc_test.vx")
	if err := os.WriteFile(path, []byte(archiveTests), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "host.c"), []byte(archiveHost), 0o644); err != nil {
		t.Fatal(err)
	}
	args := append([]string{"test", path, "--archive", "-o", filepath.Join(dir, "libcalc.a")}, flags...)
	code, out, errOut := runCLI(args...)
	if code != exitOK || !strings.Contains(out, "Built "+filepath.Join(dir, "libcalc.a")+" and its header "+filepath.Join(dir, "calc.h")) {
		t.Fatalf("vex test --archive: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	_, link, _ := strings.Cut(out, "Link it with: ")
	return dir, path, strings.Fields(link)
}

// Returns the exit status of [cmd] and what it printed to stdout.
func runStatus(t *testing.T, cmd *exec.Cmd) (int, string) {
	t.Helper()
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if exit, ok := err.(*exec.ExitError); ok {
		return exit.ExitCode(), string(out)
	}
	if err != nil {
		t.Fatalf("%v: %v\n%s", cmd.Args, err, stderr.String())
	}
	return 0, string(out)
}

func TestTestArchiveErrors(t *testing.T) {
	path := writeFile(t, "fn main() {}\n\ntest \"t\" {}\n")
	// A Linux target other than this computer.
	other := "linux-arm64"
	if h := cc.Host(); h.OS == "linux" && h.Arch == "arm64" {
		other = "linux-x64"
	}
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"--target", "ios-sim-arm64"}, "vex test can't run tests for ios-sim-arm64: an iOS app is built and launched by Xcode; build them into a static library with vex test --target ios-sim-arm64 --archive"},
		{[]string{"--target", other}, "vex test runs tests on this computer, not " + other + "; build them into a static library with vex test --target " + other + " --archive"},
		{[]string{"--target", "rp2040", "--archive"}, "rp2040 has no operating system to load a library"},
		{[]string{"-o", "x.a"}, "--min-os and -o build a test library; add --archive"},
		{[]string{"--archive", "--update-snapshots"}, "with --archive, -filter, -timeout and --update-snapshots are arguments of vex_test_main"},
		{[]string{"--archive", "-filter", "t"}, "are arguments of vex_test_main"},
		{[]string{"--archive", "--target", other, "--min-os", "18.0"}, "--min-os is for iOS, macOS and Android targets, not " + other},
	} {
		args := append([]string{"test", path}, tt.args...)
		if code, _, errOut := runCLI(args...); code != exitUsage || !strings.Contains(errOut, tt.want) {
			t.Errorf("%v: code %d, stderr %q", tt.args, code, errOut)
		}
	}
}

// A test library for this system runs its tests from a C host, with the
// flags of vex test, and returns the exit status vex test would.
func TestTestArchiveHost(t *testing.T) {
	needCC(t)
	if cc.Host().OS == "windows" {
		t.Skip("the host is linked with the C compiler's Unix-style arguments")
	}
	dir, path, links := buildArchiveTests(t)
	exe := filepath.Join(dir, "host")
	compiler, _ := cc.Command()
	args := append(append(compiler[1:len(compiler):len(compiler)], "-o", exe, filepath.Join(dir, "host.c"), filepath.Join(dir, "libcalc.a")), links...)
	if out, err := exec.Command(compiler[0], append(args, "-lpthread")...).CombinedOutput(); err != nil {
		t.Fatalf("linking the host: %v\n%s", err, out)
	}
	if code, out := runStatus(t, exec.Command(exe)); code != 1 || out != archiveOutput(path, false) {
		t.Errorf("all: code %d, stdout %q", code, out)
	}
	if code, out := runStatus(t, exec.Command(exe, "-filter", "add")); code != 0 || out != archiveOutput(path, true) {
		t.Errorf("filtered: code %d, stdout %q", code, out)
	}
	if code, _ := runStatus(t, exec.Command(exe, "--filter=add", "-timeout", "5")); code != 0 {
		t.Errorf("both flags: code %d", code)
	}
	if code, out := runStatus(t, exec.Command(exe, "-filter", "nothing")); code != 1 || out != "no tests match 'nothing'\n" {
		t.Errorf("no match: code %d, stdout %q", code, out)
	}
	if code, _ := runStatus(t, exec.Command(exe, "--release")); code != 2 {
		t.Errorf("unknown flag: code %d", code)
	}
}

// A runtime error in a test of a library ends the run, after naming the
// test, and a test past its time ends it too. A test that expects a fatal
// error is skipped.
func TestTestArchiveStops(t *testing.T) {
	needCC(t)
	if cc.Host().OS == "windows" {
		t.Skip("the host is linked with the C compiler's Unix-style arguments")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "calc_test.vx")
	src := "fn main() {}\n\ntest \"first\" {}\n\n@expectFatal(\"out of range\")\ntest \"expects\" {\n    let xs = [1]\n    println(xs[3])\n}\n\ntest \"index\" {\n    let xs = [1]\n    println(xs[3])\n}\n\ntest \"spins\" {\n    var i = 0\n    while true { i = i &+ 1 }\n}\n"
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "host.c"), []byte(archiveHost), 0o644)
	lib := filepath.Join(dir, "libcalc.a")
	if code, out, errOut := runCLI("test", "--archive", path, "-o", lib); code != exitOK {
		t.Fatalf("vex test --archive: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	exe := filepath.Join(dir, "host")
	compiler, _ := cc.Command()
	args := append(compiler[1:len(compiler):len(compiler)], "-o", exe, filepath.Join(dir, "host.c"), lib, "-lm", "-lpthread")
	if out, err := exec.Command(compiler[0], args...).CombinedOutput(); err != nil {
		t.Fatalf("linking the host: %v\n%s", err, out)
	}
	cmd := exec.Command(exe)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, _ := cmd.Output()
	if cmd.ProcessState.ExitCode() != 1 || string(out) != "✓ first\n- expects (skipped: it expects a fatal error, which would end this process)\n✗ index\n" || !strings.Contains(stderr.String(), "error: index 3 is out of range") {
		t.Errorf("runtime error: code %d, stdout %q, stderr %q", cmd.ProcessState.ExitCode(), out, stderr.String())
	}
	if code, out := runStatus(t, exec.Command(exe, "-filter", "expects")); code != 0 || out != "- expects (skipped: it expects a fatal error, which would end this process)\n\n1 test: 0 passed, 0 failed, 1 skipped\n" {
		t.Errorf("skipped: code %d, stdout %q", code, out)
	}
	if code, out := runStatus(t, exec.Command(exe, "-filter", "spins", "-timeout", "1")); code != 1 || out != "✗ spins\n  timed out after 1 second; the tests after it didn't run\n" {
		t.Errorf("timeout: code %d, stdout %q", code, out)
	}
}

// A test library built with --release skips the tests marked @debugOnly,
// and one built without it runs them.
func TestTestArchiveDebugOnly(t *testing.T) {
	needCC(t)
	if cc.Host().OS == "windows" {
		t.Skip("the host is linked with the C compiler's Unix-style arguments")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "calc_test.vx")
	src := "import \"vex:os\"\n\nfn main() {}\n\ntest \"first\" {}\n\n@debugOnly\ntest \"debug\" {\n    expect(os.isDebug)\n}\n\n@expectFatal(\"boom\")\n@debugOnly\ntest \"fatal\" {\n    panic(\"boom\")\n}\n"
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "host.c"), []byte(archiveHost), 0o644)
	host := func(release bool) string {
		args := []string{"test", "--archive", path, "-o", filepath.Join(dir, "libcalc.a")}
		if release {
			args = append(args, "--release")
		}
		if code, out, errOut := runCLI(args...); code != exitOK {
			t.Fatalf("vex %v: code %d, stdout %q, stderr %q", args, code, out, errOut)
		}
		exe := filepath.Join(dir, "host")
		compiler, _ := cc.Command()
		link := append(compiler[1:len(compiler):len(compiler)], "-o", exe, filepath.Join(dir, "host.c"), filepath.Join(dir, "libcalc.a"), "-lm", "-lpthread")
		if out, err := exec.Command(compiler[0], link...).CombinedOutput(); err != nil {
			t.Fatalf("linking the host: %v\n%s", err, out)
		}
		return exe
	}
	exe := host(true)
	if code, out := runStatus(t, exec.Command(exe)); code != 0 || out != "✓ first\n- debug (skipped: debug only)\n- fatal (skipped: debug only)\n\n3 tests: 1 passed, 0 failed, 2 skipped\n" {
		t.Errorf("release: code %d, stdout %q", code, out)
	}
	if code, out := runStatus(t, exec.Command(exe, "-filter", "debug")); code != 0 || out != "- debug (skipped: debug only)\n\n1 test: 0 passed, 0 failed, 1 skipped\n" {
		t.Errorf("release filter: code %d, stdout %q", code, out)
	}
	exe = host(false)
	if code, out := runStatus(t, exec.Command(exe)); code != 0 || out != "✓ first\n✓ debug\n- fatal (skipped: it expects a fatal error, which would end this process)\n\n3 tests: 2 passed, 0 failed, 1 skipped\n" {
		t.Errorf("debug: code %d, stdout %q", code, out)
	}
}

// A project with tests in two modules builds a library for each.
func TestTestArchiveFolders(t *testing.T) {
	needCC(t)
	if cc.Host().OS == "windows" {
		t.Skip("a library is linked with ld -r, which the MinGW linker lacks")
	}
	base := t.TempDir()
	writeProject(t, base, map[string]string{
		"app/package.toml":      "[package]\nname = \"app\"\nversion = \"0.1.0\"\n",
		"app/main.vx":           "fn main() {}\n\ntest \"root\" {}\n",
		"app/util/util.vx":      "pub fn one() -> int => 1\n",
		"app/util/util_test.vx": "test \"one\" {\n    expect(one() == 1)\n}\n",
	})
	out := filepath.Join(base, "out")
	if code, _, errOut := runCLI("test", "--archive", filepath.Join(base, "app"), "-o", filepath.Join(out, "x.a")); code != exitUsage || !strings.Contains(errOut, "-o must name a folder") {
		t.Errorf("file output: code %d, stderr %q", code, errOut)
	}
	os.Mkdir(out, 0o755)
	code, stdout, errOut := runCLI("test", "--archive", filepath.Join(base, "app"), "-o", out)
	if code != exitOK {
		t.Fatalf("code %d, stdout %q, stderr %q", code, stdout, errOut)
	}
	for _, f := range []string{"libapp_test.a", "app_test.h", "libapp_util_test.a", "app_util_test.h"} {
		if _, err := os.Stat(filepath.Join(out, f)); err != nil {
			t.Errorf("%s: %v (stdout %q)", f, err, stdout)
		}
	}
}

// A test library for the iOS Simulator, linked into a C host with
// Xcode's clang, runs its tests on [testSimulator].
func TestTestArchiveSimulator(t *testing.T) {
	if testing.Short() {
		t.Skip("runs programs on the simulator")
	}
	needIOSSDK(t, "iphonesimulator")
	udid := bootedSimulator(t)
	target := cc.Target{OS: "ios", Arch: cc.Host().Arch, Simulator: true}
	cpu := map[string]string{"arm64": "arm64", "x64": "x86_64"}[target.Arch]
	dir, path, links := buildArchiveTests(t, "--target", target.String())
	exe := filepath.Join(dir, "host")
	args := append([]string{"--sdk", "iphonesimulator", "clang", "-target", cpu + "-apple-ios" + cc.DefaultIOSMinOS + "-simulator", "-o", exe, filepath.Join(dir, "host.c"), filepath.Join(dir, "libcalc.a")}, links...)
	if out, err := exec.Command("xcrun", args...).CombinedOutput(); err != nil {
		t.Fatalf("building the host: %v\n%s", err, out)
	}
	if code, out := runStatus(t, exec.Command("xcrun", "simctl", "spawn", udid, exe)); code != 1 || out != archiveOutput(path, false) {
		t.Errorf("all: code %d, stdout %q", code, out)
	}
	if code, out := runStatus(t, exec.Command("xcrun", "simctl", "spawn", udid, exe, "-filter", "add")); code != 0 || out != archiveOutput(path, true) {
		t.Errorf("filtered: code %d, stdout %q", code, out)
	}
}
