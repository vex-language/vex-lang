package tests

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/vex-language/vex-lang/compiler/cc"
)

// An isolate waiting in input() on a stdin that never closes holds the C
// library's lock on stdin. Starting a program, with its stdin piped,
// discarded or inherited, and os.run must not wait for that lock.
func TestStartWhileReadingInput(t *testing.T) {
	if _, err := cc.Command(); err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "reader.vx")
	src := `import "vex:isolate"
import "vex:os"
import "vex:process"
import "vex:time"

async fn main() throws {
    let a = os.args()
    if a[0] == "echo" {
        println(a[1])
        return
    }
    if a[0] == "cat" {
        println(input())
        return
    }
    let me = a[0]
    let reader = isolate.run {
        var n = 0
        while n >= 0 {
            n += input().len
        }
        return n
    }
    await time.sleep(100)
    let echoed = try await process.output([me, "echo", "output"])
    print(echoed.stdout)
    let piped = try await process.output([me, "cat"], stdin: "piped\n".toBytes())
    print(piped.stdout)
    let p = try process.start([me, "echo", "inherited"])
    println(await p.wait())
    println(try os.run("echo run"))
    reader.cancel()
}
`
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	c, opts, err := compileProgram(path)
	if err != nil {
		t.Fatal(err)
	}
	exe := cc.Host().Executable(filepath.Join(dir, "reader"))
	if err := cc.CompileWith(c, exe, opts); err != nil {
		t.Fatal(err)
	}
	// The write end stays open until the test ends, so input() never
	// returns.
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	var out bytes.Buffer
	cmd := exec.Command(exe, exe)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = r, &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	r.Close()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("%v\n%s", err, out.String())
		}
	case <-time.After(30 * time.Second):
		cmd.Process.Kill()
		<-done
		t.Fatalf("still running after 30s, killed; output so far:\n%s", out.String())
	}
	// The shell of os.run is cmd.exe on Windows, whose echo ends lines in
	// \r\n.
	run := "run\n"
	if runtime.GOOS == "windows" {
		run = "run\r\n"
	}
	want := "output\npiped\ninherited\nexit code 0\n" + run + "0\n"
	if out.String() != want {
		reportDiff(t, "output differs", []byte(out.String()), []byte(want), nil)
	}
}

// A program that crashes reads as stopped by its fault's signal, with
// code 128 plus its number, on Windows as on Linux and macOS: there the
// exit code of an access violation, 0xC0000005, reads as SIGSEGV, and
// that of an in-page error, 0xC0000006, as SIGBUS, as on Linux. An
// ordinary exit code stays as it is.
func TestCrashReadsAsSignal(t *testing.T) {
	if _, err := cc.Command(); err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "crash.vx")
	src := `import "vex:os"
import "vex:process"

async fn main() throws {
    let windows = os.target == .windows
    let crash = if windows { ["cmd.exe", "/c", "exit -1073741819"] } else { ["sh", "-c", "kill -SEGV $$"] }
    let bus = if windows { ["cmd.exe", "/c", "exit -1073741818"] } else { ["sh", "-c", "kill -BUS $$"] }
    let plain = if windows { ["cmd.exe", "/c", "exit 3"] } else { ["sh", "-c", "exit 3"] }
    for args in [crash, bus, plain] {
        let s = await (try process.start(args)).wait()
        println("{s}, code {s.code}, signal {s.signal ?? -1}")
    }
}
`
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	c, opts, err := compileProgram(path)
	if err != nil {
		t.Fatal(err)
	}
	exe := cc.Host().Executable(filepath.Join(dir, "crash"))
	if err := cc.CompileWith(c, exe, opts); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd := exec.Command(exe)
	cmd.Stderr = &stderr
	out, err := output(cmd)
	if err != nil {
		t.Fatalf("%v\n%s%s", err, out, stderr.String())
	}
	// SIGBUS is 7 on Linux, and so on Windows; macOS numbers it 10.
	bus := int(syscall.SIGBUS)
	want := fmt.Sprintf("killed by signal 11, code 139, signal 11\nkilled by signal %d, code %d, signal %d\nexit code 3, code 3, signal -1\n", bus, 128+bus, bus)
	if string(out) != want {
		reportDiff(t, "output differs", out, []byte(want), stderr.Bytes())
	}
}

// On Windows, environment names match without case, so of two entries in
// env that differ only in case the child gets one, not both.
func TestEnvNamesWithoutCase(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("environment names keep their case outside Windows")
	}
	if _, err := cc.Command(); err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "envcase.vx")
	src := `import "vex:process"

async fn main() throws {
    let r = try await process.output(["cmd.exe", "/c", "set soakx"], env: ["soakx": "a", "SOAKX": "b"])
    let lines = r.stdout.trim().split("\n")
    println(lines.len)
}
`
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	c, opts, err := compileProgram(path)
	if err != nil {
		t.Fatal(err)
	}
	exe := cc.Host().Executable(filepath.Join(dir, "envcase"))
	if err := cc.CompileWith(c, exe, opts); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd := exec.Command(exe)
	cmd.Stderr = &stderr
	out, err := output(cmd)
	if err != nil {
		t.Fatalf("%v\n%s%s", err, out, stderr.String())
	}
	if string(out) != "1\n" {
		t.Errorf("child saw %s lines, want 1; stderr\n%s", out, stderr.String())
	}
}

// vex:process starts programs the same way on every system it can:
// tests/process/portable.vx starts itself as each child it needs, so it
// runs as it is on Windows too, and prints portable.out.
func TestProcessEverywhere(t *testing.T) {
	if _, err := cc.Command(); err != nil {
		t.Skip(err)
	}
	c, opts, err := compileProgram("process/portable.vx")
	if err != nil {
		t.Fatal(err)
	}
	exe := cc.Host().Executable(filepath.Join(t.TempDir(), "portable"))
	if err := cc.CompileWith(c, exe, opts); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd := exec.Command(exe, exe)
	cmd.Stderr = &stderr
	got, err := output(cmd)
	if err != nil {
		t.Fatalf("%v\n%s%s", err, got, stderr.String())
	}
	want, err := os.ReadFile("process/portable.out")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		reportDiff(t, "output differs from process/portable.out", got, want, stderr.Bytes())
	}
}

// os.run and os.output start the shell holding the lock vex:process holds
// while it makes a child's pipes, so neither inherits the other's. On
// macOS, which marks a new pipe close-on-exec only in a second step, the
// shell also inherits nothing but the standard streams, such as the
// descriptor 47 this program makes without close-on-exec. An interrupt
// stops the command, not the program, as with system().
func TestShellStartsClean(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("os.run uses the C library's system() on Windows")
	}
	if _, err := cc.Command(); err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "shell.vx")
	src := `import "vex:isolate"
import "vex:os"
import "vex:process"

extern fn dup2(fd: int32, to: int32) -> int32

async fn main() throws {
    println(dup2(1, 47))
    let names = try os.output("ls /dev/fd").split("\n")
    println(names.contains("47"))
    println(try os.run("exit 3"), try os.output("printf hi"))
    try os.output("echo hi; exit 4") catch e {
        println(e)
    }
    println(try os.run("kill -INT $$"))
    // Programs started at once from two isolates.
    let other = isolate.run(fn() -> int {
        var n = 0
        for _ in 0..50 {
            n += (try? os.run("true")) ?? 1
        }
        return n
    })
    for _ in 0..50 {
        let p = try process.start(["cat"], stdin: .pipe, stdout: .pipe)
        p.stdin.close()
        let text = try await p.stdout.readAll()
        await p.wait()
        if text.len != 0 {
            println("unexpected output")
        }
    }
    println(await other)
}
`
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	c, opts, err := compileProgram(path)
	if err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "shell")
	if err := cc.CompileWith(c, exe, opts); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd := exec.Command(exe)
	cmd.Stderr = &stderr
	out, err := output(cmd)
	if err != nil {
		t.Fatalf("%v\n%s%s", err, out, stderr.String())
	}
	inherited := "false"
	if runtime.GOOS != "darwin" {
		// Linux makes pipes close-on-exec in one step, and a descriptor
		// made without it is meant to be inherited.
		inherited = "true"
	}
	want := "47\n" + inherited + "\n3 hi\nError(message: \"'echo hi; exit 4' failed with exit status 4\")\n130\n0\n"
	if string(out) != want {
		reportDiff(t, "output differs", out, []byte(want), nil)
	}
}

// When start can't make a thread it needs, it ends the child it began
// and throws, rather than waiting for it here, where a child writing more
// than the pipes hold would wait for this side forever. The runtime is
// built with a define that makes the thread fail: the waiter's everywhere,
// and on Windows also an output stream's relay.
func TestStartWithoutThreads(t *testing.T) {
	if _, err := cc.Command(); err != nil {
		t.Skip(err)
	}
	faults := []string{"VXH_FAULT_NO_WAITER"}
	if runtime.GOOS == "windows" {
		faults = append(faults, "VXH_FAULT_NO_RELAY")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "threads.vx")
	src := `import "vex:os"
import "vex:process"

async fn main() {
    let big = if os.target == .windows {
        ["cmd.exe", "/c", "for /L %i in (1,1,100000) do @echo 0123456789012345678901234567890123456789"]
    } else {
        ["sh", "-c", "head -c 4000000 /dev/zero"]
    }
    for _ in 0..3 {
        let p = try process.start(big, stdout: .pipe) catch e {
            println(e)
            continue
        }
        println("started {p.pid > 0}")
    }
    println("done")
}
`
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, fault := range faults {
		t.Run(fault, func(t *testing.T) {
			c, opts, err := compileProgram(path)
			if err != nil {
				t.Fatal(err)
			}
			opts.Flags = append(opts.Flags, "-D"+fault)
			exe := cc.Host().Executable(filepath.Join(dir, strings.ToLower(fault)))
			if err := cc.CompileWith(c, exe, opts); err != nil {
				t.Fatal(err)
			}
			var stderr bytes.Buffer
			cmd := exec.Command(exe)
			cmd.Stderr = &stderr
			out, err := output(cmd)
			if err != nil {
				t.Fatalf("%v\n%s%s", err, out, stderr.String())
			}
			lines := strings.Split(strings.TrimSpace(string(out)), "\n")
			if len(lines) != 4 || lines[3] != "done" {
				t.Fatalf("got\n%s--- stderr\n%s", out, stderr.String())
			}
			for _, l := range lines[:3] {
				if !strings.Contains(l, "can't start a thread") {
					t.Errorf("start didn't throw: %s", l)
				}
			}
		})
	}
}
