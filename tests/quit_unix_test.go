//go:build !windows

package tests

import (
	"bufio"
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vex-language/vex-lang/compiler/cc"
)

// A program that never ends: the main task and another isolate spin,
// and two tasks wait.
const hangProgram = `import "vex:isolate"
import "vex:time"

async fn sleeper(n: int) {
    await time.sleep(100000 + n)
}

fn spin() -> int {
    var x = 0
    while true { x += 1 }
    return x
}

async fn main() {
    let _a = sleeper(1)
    let _b = sleeper(2)
    isolate.spawn(fn() { let _ = spin() })
    println("started")
    let _ = spin()
}
`

// A program that runs too long gets SIGQUIT before it is killed, and
// prints the stack of every task of every isolate, so the failure shows
// where it was. With -target and -runner, such as linux-armv7 and
// qemu-arm, it runs there.
func TestQuitPrintsStacks(t *testing.T) {
	if _, err := cc.Command(); err != nil {
		t.Skip(err)
	}
	system := cc.Host()
	if *target != "" {
		var err error
		if system, err = cc.ParseTarget(*target); err != nil {
			t.Fatal(err)
		}
		if system.OS == "android" || *runner == "" && system != cc.Host() {
			t.Skip("runs here or through -runner")
		}
	}
	path := filepath.Join(t.TempDir(), "hang.vx")
	if err := os.WriteFile(path, []byte(hangProgram), 0o644); err != nil {
		t.Fatal(err)
	}
	src, opts, err := compileFor(path, system)
	if err != nil {
		t.Fatalf("compile errors:\n%v", err)
	}
	exe := filepath.Join(t.TempDir(), "hang")
	if err := cc.CompileWith(src, exe, opts); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe)
	if *runner != "" {
		cmd = exec.Command(*runner, exe)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill() })
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil || line != "started\n" {
		t.Fatalf("the program printed %q, %v", line, err)
	}
	// The other isolate starts its loop meanwhile.
	time.Sleep(500 * time.Millisecond)
	stopWithDump(cmd.Process)
	err = cmd.Wait()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 2 {
		t.Errorf("ended with %v, want exit status 2 from the dump", err)
	}
	dump := strings.ReplaceAll(stderr.String(), filepath.Dir(path)+string(filepath.Separator), "")
	for _, want := range []string{
		"SIGQUIT: the stacks of every task",
		"thread 1 (main isolate):\n  task 1, running:\n      at spin (hang.vx)\n      at main (hang.vx:19)",
		"waiting for a future, started by main (hang.vx:15):\n      at sleeper (hang.vx:5)",
		"waiting for a future, started by main (hang.vx:16):\n      at sleeper (hang.vx:5)",
		"thread 2:\n  task 0, running:\n      at spin (hang.vx)\n      at closure in main (hang.vx:17)",
	} {
		if !strings.Contains(dump, want) {
			t.Errorf("the dump lacks %q:\n%s", want, dump)
		}
	}
}
