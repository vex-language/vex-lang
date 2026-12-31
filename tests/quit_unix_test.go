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

// Loops that do nothing the C compiler can see, whose frames it may leave
// unfilled when it optimizes.
const emptyLoopProgram = `fn forever() {
    while true {}
}

fn again() {
    repeat {} while true
}

fn flagged(go: bool) {
    while go {}
}

fn main() {
    println("started")
    CALL
}
`

// Builds [program] at the optimization level [opt], with its C changed by
// [edit], runs it until it prints "started", asks for its stacks, and
// returns them. Fails unless the dump ends the program.
func optimizedDump(t *testing.T, program, opt string, edit func(string) string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "spin.vx")
	if err := os.WriteFile(path, []byte(program), 0o644); err != nil {
		t.Fatal(err)
	}
	src, opts, err := compileFor(path, cc.Host())
	if err != nil {
		t.Fatalf("compile errors:\n%v", err)
	}
	opts.Opt = opt
	exe := filepath.Join(dir, "spin")
	if err := cc.CompileWith(edit(src), exe, opts); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe)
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
	time.Sleep(200 * time.Millisecond)
	stopWithDump(cmd.Process)
	err = cmd.Wait()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 2 {
		t.Errorf("ended with %v, want exit status 2 from the dump\n%s", err, stderr.String())
	}
	return strings.ReplaceAll(stderr.String(), dir+string(filepath.Separator), "")
}

func TestQuitInAnEmptyLoop(t *testing.T) {
	if _, err := cc.Command(); err != nil {
		t.Skip(err)
	}
	if *target != "" {
		t.Skip("runs on this computer")
	}
	for _, opt := range []string{"2", "3"} {
		for call, name := range map[string]string{"forever()": "forever", "again()": "again", "flagged(true)": "flagged"} {
			t.Run("O"+opt+" "+name, func(t *testing.T) {
				dump := optimizedDump(t, strings.Replace(emptyLoopProgram, "CALL", call, 1), opt, func(c string) string { return c })
				want := "  task 0, running:\n      at " + name + " (spin.vx)\n      at main (spin.vx:15)\n"
				if !strings.Contains(dump, want) {
					t.Errorf("the dump lacks %q:\n%s", want, dump)
				}
			})
		}
	}
}

// Frames that point nowhere are left out of the dump rather than read.
func TestQuitSurvivesDamagedFrames(t *testing.T) {
	if _, err := cc.Command(); err != nil {
		t.Skip(err)
	}
	if *target != "" {
		t.Skip("runs on this computer")
	}
	damage := `static vx_frame vx_damaged = {(vx_frame *)8, (const char *)16, (2000 << 20) | 7};
    vx_top = &vx_damaged;
    puts("started");
    fflush(stdout);
    for (;;) pause();
`
	dump := optimizedDump(t, "fn main() {}\n", "2", func(c string) string {
		return strings.Replace(c, "    fn_main();\n", damage, 1)
	})
	// The file index is past the table, so what it names is anyone's guess.
	for _, want := range []string{"      at ? (", ":7)\n      at ?\n"} {
		if !strings.Contains(dump, want) {
			t.Errorf("the dump lacks %q:\n%s", want, dump)
		}
	}
}
