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

// After stalled majors that freed little have backed the stalled rule off,
// an old structure that is dropped is still freed, within the allocation
// the backed-off rule allows, and its memory goes back to the system
// (docs/design/gc.md). Built with VX_GC_PLANT_NO_STALL, which turns the
// stalled rule off as the rejected alternative did, the structure is
// never freed: the old objects never double. When the last major ran
// before the live heap was built, the rule's window starts again from the
// old objects' size; built with VX_GC_PLANT_NO_RESTART, it stays off.
// Built with VX_GC_PLANT_NO_RELEASE, which keeps empty pages, the memory
// isn't given back. The young budget is fixed, so that the collections,
// and so the result, don't depend on how fast the machine traces.
func TestDroppedAfterBackoffIsFreed(t *testing.T) {
	if _, err := cc.Command(); err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "dropped.vx")
	if err := os.WriteFile(path, []byte(droppedAfterBackoff), 0o644); err != nil {
		t.Fatal(err)
	}
	prog, err := compile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ mode, plant string }{
		{"fresh", ""},
		{"fresh", "VX_GC_PLANT_NO_STALL"},
		{"fresh", "VX_GC_PLANT_NO_RELEASE"},
		{"stale", ""},
		{"stale", "VX_GC_PLANT_NO_RESTART"},
	} {
		planted := c.plant != ""
		exe := filepath.Join(dir, "dropped")
		opts := cc.Options{Flags: []string{"-DVX_GC_LOG", fmt.Sprintf("-DVX_TEST_YOUNG_CAP=((size_t)%d << 20)", backoffYoungMB)}}
		if planted {
			exe += "_" + c.plant
			opts.Flags = append(opts.Flags, "-D"+c.plant)
		}
		if err := cc.CompileWith(prog, exe, opts); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(exe, c.mode)
		cmd.Env = append(os.Environ(), "VEX_GC_STATS=1", "VEX_GC_STRESS=0", "VEX_GC_VERIFY=0")
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); err != nil {
			t.Fatalf("%s %s: %v\n%s%s", c.mode, c.plant, err, stdout.String(), majorLines(stderr.String()))
		}
		why := droppedNotFreed(stdout.String(), stderr.String())
		if planted {
			t.Logf("%s with %s fails as it should: %s", c.mode, c.plant, why)
			stepSummary(fmt.Sprintf("TestDroppedAfterBackoffIsFreed %s with %s: %s", c.mode, c.plant, or(why, "freed in time (the control didn't fail)")))
		}
		if planted && why == "" {
			t.Errorf("%s with %s, the dropped structure was still freed in time:\n%s%s", c.mode, c.plant, stdout.String(), majorLines(stderr.String()))
		}
		if !planted && why != "" {
			t.Errorf("%s: %s\n%s%s", c.mode, why, stdout.String(), majorLines(stderr.String()))
		}
		if !planted {
			t.Logf("%s: %s", c.mode, strings.ReplaceAll(strings.TrimSpace(stdout.String()), "\n", "; "))
			stepSummary(fmt.Sprintf("TestDroppedAfterBackoffIsFreed %s: %s", c.mode, or(why, "freed in time and given back")))
		}
	}
}

// Adds [line], with the platform and C flags, to the job summary when the
// tests run on GitHub Actions, so that each job shows what a test's
// planted defects did.
func stepSummary(line string) {
	path := os.Getenv("GITHUB_STEP_SUMMARY")
	if path == "" {
		return
	}
	if f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
		fmt.Fprintf(f, "- %s/%s, CC %q, VEX_CFLAGS %q: %s\n", runtime.GOOS, runtime.GOARCH, os.Getenv("CC"), os.Getenv("VEX_CFLAGS"), line)
		f.Close()
	}
}

// Returns [s], or [empty] when [s] is "".
func or(s, empty string) string {
	if s == "" {
		return empty
	}
	return s
}

// The young budget, in MB, that [TestDroppedAfterBackoffIsFreed] fixes.
const backoffYoungMB = 8

// Reports why the run of [droppedAfterBackoff] with output [out] and log
// [errOut] shows the dropped structure kept, or "" when it was freed in
// time and the heap then held no more than the live objects, a young
// budget and 4 MB of empty or partly used pages.
func droppedNotFreed(out, errOut string) string {
	var dropAt, liveBefore, heapBefore int
	if _, err := fmt.Sscanf(out, "drop at collection %d, live %d MB, heap %d MB", &dropAt, &liveBefore, &heapBefore); err != nil {
		return fmt.Sprintf("bad output: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	var freedAfter, freedAt, liveAfter, heapAfter, parity int
	if len(lines) < 2 {
		return "no result line"
	}
	if _, err := fmt.Sscanf(lines[1], "freed after %d MB, at collection %d, live %d MB, heap %d MB %d", &freedAfter, &freedAt, &liveAfter, &heapAfter, &parity); err != nil {
		return "the dropped structure isn't freed: " + lines[1]
	}
	// The rule in force at the drop: the multiple the last major before it
	// left, times the live heap it found.
	factor, liveKB := 0, 0
	for _, l := range strings.Split(errOut, "\n") {
		var n, old, after, freed, live, alloc, threshold, f, next int
		var why string
		if _, err := fmt.Sscanf(l, "gc-log: major %d why %s old_kb %d after_kb %d freed_kb %d live_kb %d alloc_kb %d threshold_kb %d factor %d next_factor %d",
			&n, &why, &old, &after, &freed, &live, &alloc, &threshold, &f, &next); err != nil || n >= dropAt {
			continue
		}
		factor, liveKB = next, after
	}
	// One young budget, at most 16 MB, may pass before the collection
	// that crosses the threshold.
	if bound := (factor*liveKB)>>10 + 16; freedAfter > bound {
		return fmt.Sprintf("freed after %d MB, past the %d MB the rule allows at %d times", freedAfter, bound, factor)
	}
	if factor < 32 {
		return fmt.Sprintf("the stalled rule hadn't backed off before the drop (multiple %d)", factor)
	}
	if bound := liveAfter + backoffYoungMB + 4; heapAfter > bound {
		return fmt.Sprintf("the memory isn't given back: heap %d MB with %d MB live, past %d MB (it was %d MB before the drop)", heapAfter, liveAfter, bound, heapBefore)
	}
	return ""
}

// Returns the major collection lines of the log [errOut].
func majorLines(errOut string) string {
	var b strings.Builder
	for _, l := range strings.Split(errOut, "\n") {
		if strings.HasPrefix(l, "gc-log: major") || strings.HasPrefix(l, "gc:") {
			b.WriteString(l + "\n")
		}
	}
	return b.String()
}

// Keeps a live heap, backs the stalled rule off with allocation that dies
// young, then drops an old structure and allocates until it is freed.
const droppedAfterBackoff = `import "vex:os"
import "vex:runtime"

struct Node {
    left: Node?
    right: Node?
    value: int
}

fn build(depth: int) -> Node {
    if depth == 0 {
        return Node(left: nil, right: nil, value: 0)
    }
    return Node(left: build(depth - 1), right: build(depth - 1), value: depth)
}

fn count(node: Node) -> int {
    var n = 1
    if let l = node.left {
        n += count(l)
    }
    if let r = node.right {
        n += count(r)
    }
    return n
}

// Allocates about [bytes] bytes in small trees that die at once.
fn churn(bytes: int) -> int {
    var n = 0
    let start = runtime.stats().allocatedBytes
    while runtime.stats().allocatedBytes - start < bytes {
        for _ in 0..64 {
            n += count(build(6))
        }
    }
    return n
}

// The live trees and the structure that is dropped. Both are built in
// [fill], called through [filling] so that it isn't inlined into main, the
// dropped one first: a conservative stack scan finds what a call's frame
// left on the stack, even in the padding of a later frame, and the live
// trees' calls write the same words again.
var live: [Node] = []
var dropped: [Node] = []

fn fill(n: int, keep: bool) {
    for _ in 0..n {
        let tree = build(15)
        if keep {
            live.push(tree)
        } else {
            dropped.push(tree)
        }
    }
}

var filling: fn(int, bool) = fill

fn droppedCount() -> int {
    return dropped.len
}

// With "stale", no major runs after the live heap is built, so the last
// one found less than is live.
fn main() {
    let stale = os.args()[0] == "stale"
    let parts = if stale { 2 } else { 6 }
    filling(parts, false)
    filling(3, true)
    // A major now finds the live heap; then the old objects stop growing,
    // so stalled majors find little and back off.
    if !stale {
        runtime.collect()
    }
    let mb = 1048576
    var n = churn(1500 * mb)
    let before = runtime.stats()
    println("drop at collection {before.collections}, live {before.liveBytes / mb} MB, heap {before.heapBytes / mb} MB, {droppedCount()} parts")
    dropped = []
    var since = 0
    var freed = false
    while since < 3000 * mb {
        n += churn(16 * mb)
        since += 16 * mb
        let s = runtime.stats()
        if s.liveBytes < before.liveBytes - parts * mb {
            freed = true
            break
        }
    }
    let after = runtime.stats()
    let allocated = after.since(before).allocatedBytes
    if freed {
        n += churn(200 * mb)
        let s = runtime.stats()
        println("freed after {allocated / mb} MB, at collection {after.collections}, live {after.liveBytes / mb} MB, heap {s.heapBytes / mb} MB {n % 2}")
    } else {
        println("never freed in {allocated / mb} MB, live {after.liveBytes / mb} MB {n % 2}")
    }
    println(live.len)
}
`
