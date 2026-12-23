package tests

import (
	"bytes"
	"fmt"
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
// thunk of the right type. vex:process's handle has such a release.
//
// With VEX_RELEASE_THUNK_REQUIRED set, as CI sets it where the check is
// known to work, a reason to skip is a failure instead.
func TestReleaseThroughThunk(t *testing.T) {
	skip := t.Skip
	if os.Getenv("VEX_RELEASE_THUNK_REQUIRED") != "" {
		skip = func(args ...any) {
			t.Helper()
			t.Fatal(append([]any{"VEX_RELEASE_THUNK_REQUIRED is set, but:"}, args...)...)
		}
	}
	if runtime.GOOS == "windows" {
		skip("the program starts POSIX shell commands")
	}
	compiler, err := cc.Command()
	if err != nil {
		skip(err)
	}
	dir := t.TempDir()
	// The flags of the sanitizers job in ci.yml, which caught it first.
	flags := []string{"-fsanitize=address,undefined", "-fno-sanitize-recover=all", "-fno-omit-frame-pointer"}
	t.Setenv("ASAN_OPTIONS", "detect_stack_use_after_return=0:detect_leaks=0")
	t.Setenv("UBSAN_OPTIONS", "halt_on_error=1:print_stacktrace=1")

	// Only a compiler that checks the type of each call through a pointer
	// can tell; Apple's clang accepts the flag for C and checks nothing.
	probe := filepath.Join(dir, "probe.c")
	os.WriteFile(probe, []byte("typedef struct T T;\nvoid rel(T *p) { (void)p; }\nint main(void) { void (*f)(void *) = (void (*)(void *))rel; f(0); return 0; }\n"), 0o644)
	probeExe := filepath.Join(dir, "probe")
	args := append(append([]string{}, compiler[1:]...), append(flags, probe, "-o", probeExe)...)
	if out, err := exec.Command(compiler[0], args...).CombinedOutput(); err != nil {
		skip(fmt.Sprintf("the compiler can't build with %v: %v\n%s", flags, err, out))
	}
	if exec.Command(probeExe).Run() == nil {
		skip("the compiler doesn't check the type of calls through pointers")
	}

	path := filepath.Join(dir, "release.vx")
	// The program whose releases the sanitizers job caught going through
	// the wrong type: shell commands and children with piped output,
	// started from two isolates at once. Its timing doesn't matter here.
	src := `import "vex:isolate"
import "vex:os"
import "vex:process"
import "vex:time"

/// Starts short children until [end] and reads each one's output to its
/// end; returns the longest that took, in nanoseconds.
async fn starter(quick: [string], end: int) throws -> int {
    var slowest = 0
    while time.nanos() < end {
        let t0 = time.nanos()
        let p = try process.start(quick, stdout: .pipe)
        let text = try await p.stdout.readAll()
        await p.wait()
        let took = time.nanos() - t0
        if took > slowest {
            slowest = took
        }
        if text.decodeUtf8()?.trim() != "x" {
            println("unexpected output")
        }
    }
    return slowest
}

async fn main() throws {
    let windows = os.target == .windows
    let rounds = if windows { 12 } else { 3 }
    let slow = if windows { "ping -n 5 127.0.0.1 >NUL" } else { "sleep 4" }
    let slowArgs = if windows { ["ping", "-n", "5", "127.0.0.1"] } else { ["sleep", "4"] }
    let quick = if windows { ["cmd.exe", "/c", "echo x"] } else { ["sh", "-c", "echo x"] }
    let shells = isolate.run(async fn() -> int {
        var failed = 0
        for i in 0..rounds {
            if i % 3 == 0 {
                if (try? os.run(slow)) != 0 {
                    failed += 1
                }
            } else if i % 3 == 1 {
                if (try? os.output(slow)) == nil {
                    failed += 1
                }
            } else {
                let p = try process.start(slowArgs, stdout: .pipe) catch {
                    failed += 1
                    continue
                }
                let _ = try? await p.stdout.readAll()
                if !(await p.wait()).success {
                    failed += 1
                }
            }
        }
        return failed
    })
    // Four at once, so a child's pipe is being handed over most of the
    // time the other isolate starts its programs.
    let end = time.nanos() + (rounds * 4 + 1) * 1_000_000_000
    let slowest = try await all([starter(quick, end), starter(quick, end), starter(quick, end), starter(quick, end)])
    var worst = 0
    for s in slowest {
        if s > worst {
            worst = s
        }
    }
    println("shell commands failed: {await shells}")
    println("slowest under 2 s: {worst < 2_000_000_000}")
    if worst >= 2_000_000_000 {
        eprintln("slowest read to the end: {worst / 1_000_000} ms")
    }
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
	cmd.Stderr = &stderr
	out, err := output(cmd)
	if err != nil || strings.Contains(stderr.String(), "runtime error") {
		t.Errorf("%v\n%s--- standard error\n%s", err, out, stderr.String())
	}
}
