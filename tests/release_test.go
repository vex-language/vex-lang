package tests

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/vex-language/vex-lang/compiler/cc"
)

// The runtime releases a value of an extern type through a function of
// type void (*)(void *), while the release function C declares takes a
// pointer to its own type. Calling it through the wrong type is undefined
// behavior that UndefinedBehaviorSanitizer's function check stops, so the program goes through a
// thunk of the right type. vex:process's and vex:net's handles have such
// releases.
func TestReleaseThroughThunk(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the program starts true")
	}
	compiler, err := cc.Command()
	if err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	// The flags of the sanitizers job in ci.yml, which caught it first.
	flags := []string{"-fsanitize=address,undefined", "-fno-sanitize-recover=all", "-fno-omit-frame-pointer"}
	t.Setenv("ASAN_OPTIONS", "detect_stack_use_after_return=0:detect_leaks=0")

	// Only a compiler that checks the type of each call through a pointer
	// can tell; Apple's clang accepts the flag for C and checks nothing.
	probe := filepath.Join(dir, "probe.c")
	os.WriteFile(probe, []byte("typedef struct T T;\nvoid rel(T *p) { (void)p; }\nint main(void) { void (*f)(void *) = (void (*)(void *))rel; f(0); return 0; }\n"), 0o644)
	probeExe := filepath.Join(dir, "probe")
	args := append(append([]string{}, compiler[1:]...), append(flags, probe, "-o", probeExe)...)
	if out, err := exec.Command(compiler[0], args...).CombinedOutput(); err != nil {
		t.Skipf("the compiler can't build with %v: %v\n%s", flags, err, out)
	}
	if exec.Command(probeExe).Run() == nil {
		t.Skip("the compiler doesn't check the type of calls through pointers")
	}

	path := filepath.Join(dir, "release.vx")
	// Handles dropped in a function, then collections on every allocation,
	// which run the releases due; and one in an isolate, whose end releases
	// what its values still own. Either way the releases surely run.
	src := `import "vex:isolate"
import "vex:net"
import "vex:process"

async fn once() throws {
    let p = try process.start(["true"])
    await p.wait()
    let l = try await net.listen("127.0.0.1", 0)
    if l.address.port == 0 {
        println("no port")
    }
}

async fn main() throws {
    for _ in 0..20 {
        try await once()
    }
    var junk: [string] = []
    for i in 0..20000 {
        junk.push("x{i}")
        if junk.len > 100 {
            junk = []
        }
    }
    let port = try await isolate.run(async fn() throws -> int {
        let l = try await net.listen("127.0.0.1", 0)
        return l.address.port
    })
    println("released: {port > 0}")
}
`
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	// VEX_CFLAGS reaches every compile, the release functions' C included:
	// the check is made in the function called, so it must be built with
	// it too.
	t.Setenv("VEX_CFLAGS", strings.Join(flags, " "))
	c, opts, err := compileProgram(path)
	if err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "release")
	if err := cc.CompileWith(c, exe, opts); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd := exec.Command(exe)
	cmd.Env = append(os.Environ(), "VEX_GC_STRESS=1")
	cmd.Stderr = &stderr
	out, err := output(cmd)
	if err != nil || string(out) != "released: true\n" || strings.Contains(stderr.String(), "runtime error") {
		t.Errorf("%v\n%s--- standard error\n%s", err, out, stderr.String())
	}
}
