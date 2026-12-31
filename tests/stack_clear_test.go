package tests

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vex-language/vex-lang/compiler/cc"
)

// A pointer that a returned call left in the dead stack doesn't keep a
// dropped list alive once allocations in a shallower frame have run: the
// allocator zeroes the stack below at each page's end. The program plants
// a pointer to the list's buffer 1.5 KB below drop's caller, allocates
// objects in main, then collects from a frame whose 3 KB over the planted
// word it never writes. With the clearing switched off
// (VX_NO_DEAD_STACK_CLEAR), the list stays alive.
func TestDeadStackIsCleared(t *testing.T) {
	checkDroppedListFreed(t, deadStackProgram, "-DVX_NO_DEAD_STACK_CLEAR")
}

// The collector's own frames aren't roots: a list dropped by a call that
// just returned is freed by the next collection, though the collector's
// working values point at it. With the stack scanned from the collector's
// innermost frame instead (VX_SCAN_COLLECTOR_FRAMES), it stays alive.
func TestCollectorFramesAreNotRoots(t *testing.T) {
	checkDroppedListFreed(t, collectorFramesProgram, "-DVX_SCAN_COLLECTOR_FRAMES")
}

// Builds [src] with the stack residue test hooks, and with them plus
// [control], and checks that the list it drops is freed in the first
// build and kept alive in the second.
func checkDroppedListFreed(t *testing.T, src, control string) {
	if _, err := cc.Command(); err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "residue.vx")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	prog, opts, err := compileTraces(path, cc.Target{}, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, off := range []bool{false, true} {
		exe := filepath.Join(dir, fmt.Sprintf("residue-%v", off))
		o := opts
		o.Flags = append(append([]string{}, opts.Flags...), "-DVX_TEST_STACK_RESIDUE")
		if off {
			o.Flags = append(o.Flags, control)
		}
		if err := cc.CompileWith(prog, exe, o); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(exe)
		cmd.Env = append(os.Environ(), "VEX_GC_STRESS=0", "VEX_GC_VERIFY=0")
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); err != nil {
			t.Fatalf("%s %v: %v\n%s", control, off, err, stderr.String())
		}
		var made, live int
		if _, err := fmt.Sscanf(strings.TrimSpace(stdout.String()), "made %d MB live %d MB", &made, &live); err != nil {
			t.Fatalf("%s %v: bad output %q", control, off, stdout.String())
		}
		kept := live*2 > made
		t.Logf("%s %v: made %d MB, %d MB live after the collection", control, off, made, live)
		if kept != off {
			t.Errorf("%s %v: the dropped list kept alive %v, want %v (made %d MB, %d MB live)", control, off, kept, off, made, live)
		}
	}
}

const deadStackProgram = `import "vex:runtime"

extern fn plantLargest() as "vx_test_plant_largest"
extern fn collectInUnwritten() as "vx_test_collect_in_unwritten"

struct Blob {
    id: int
}

fn drop() -> int {
    let before = runtime.stats().liveBytes
    var big: [Blob] = []
    for i in 0..300000 {
        big.push(Blob(id: i))
    }
    plantLargest()
    return (runtime.stats().liveBytes - before) / 1048576
}

fn main() {
    let steps = [drop]
    let made = steps[0]()
    var n = 0
    for i in 0..20000 {
        let b = Blob(id: i)
        n += b.id
    }
    collectInUnwritten()
    println("made {made} MB live {runtime.stats().liveBytes / 1048576 + n % 1} MB")
}
`

const collectorFramesProgram = `import "vex:runtime"

struct Blob {
    id: int
}

fn drop() -> int {
    let before = runtime.stats().liveBytes
    var big: [Blob] = []
    for i in 0..300000 {
        big.push(Blob(id: i))
    }
    return (runtime.stats().liveBytes - before) / 1048576
}

fn main() {
    let steps = [drop]
    let made = steps[0]()
    runtime.collect()
    println("made {made} MB live {runtime.stats().liveBytes / 1048576} MB")
}
`
