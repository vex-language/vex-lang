package tests

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/vex-language/vex-lang/compiler/cc"
)

// An isolate waiting in input() on a stdin that never closes holds the C
// library's lock on stdin. Starting a program, with its stdin piped,
// discarded or inherited, and os.run must not wait for that lock.
func TestStartWhileReadingInput(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("vex:process can't start programs on Windows yet")
	}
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
    let reader = isolate.run {
        var n = 0
        while n >= 0 {
            n += input().len
        }
        return n
    }
    await time.sleep(100)
    let echoed = try await process.output(["echo", "output"])
    print(echoed.stdout)
    let piped = try await process.output(["cat"], stdin: "piped\n".toBytes())
    print(piped.stdout)
    let p = try process.start(["echo", "inherited"])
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
	exe := filepath.Join(dir, "reader")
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
	cmd := exec.Command(exe)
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
	want := "output\npiped\ninherited\nexit code 0\nrun\n0\n"
	if out.String() != want {
		t.Errorf("got\n%s--- want\n%s", out.String(), want)
	}
}
