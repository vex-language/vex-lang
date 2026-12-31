package main

import (
	"bytes"
	"os/exec"
	"runtime"
	"strings"
	"testing"
)

// A library whose frames each allocate about 2.4 MB that dies at once,
// half the collector's smallest trigger, and keep one node.
const collectIdleApp = `import "vex:runtime"

struct Node {
    value: int
    next: Node?
}

var kept: [Node] = []

export fn app_frame(i: int) -> int {
    var total = 0
    for _ in 0..300 {
        total += Bytes(count: 8192).len
    }
    kept.push(Node(value: i, next: kept.last))
    return total
}

export fn app_chain_ok() -> bool {
    var n = kept.last
    var want = kept.len - 1
    while let node = n {
        if node.value != want {
            return false
        }
        want -= 1
        n = node.next
    }
    return want == -1
}

export fn app_idle() -> int => runtime.stats().idleCollections

export fn app_triggered() -> int => runtime.stats().triggeredCollections

fn main() {}
`

// The host runs frames, giving the collector a generous deadline between
// them, then deadlines already past and too close to fit a collection.
const collectIdleHost = `#include <stdio.h>
#include "app.h"

int main(void) {
    vex_start();
    int collected = 0;
    for (int i = 0; i < 40; i++) {
        app_frame(i);
        int r = vex_collect_idle(vex_now_ns() + 1000000000);
        if (r != 0 && r != 1) printf("frame %d returned %d\n", i, r);
        collected += r;
    }
    printf("idle %s, counted %s, triggered %lld\n", collected > 0 ? "yes" : "no",
        app_idle() == collected ? "yes" : "no", (long long)app_triggered());
    int late = 0, close = 0;
    for (int i = 40; i < 50; i++) {
        app_frame(i);
        late += vex_collect_idle(vex_now_ns() - 1);
        close += vex_collect_idle(vex_now_ns() + 1000);
    }
    printf("late %d, too close %d, idle still %s\n", late, close, app_idle() == collected ? "yes" : "no");
    printf("chain %s\n", app_chain_ok() ? "yes" : "no");
    vex_stop();
    return 0;
}
`

// vex_collect_idle collects between frames when the deadline leaves room,
// which keeps allocations from starting collections, and never once the
// deadline has passed or is too close.
func TestLibraryCollectIdle(t *testing.T) {
	needCC(t)
	// Stands for a suite run under stress, which each run below overrides.
	t.Setenv("VEX_GC_STRESS", "1")
	if runtime.GOOS == "windows" {
		t.Skip("static libraries aren't built for Windows")
	}
	dir := t.TempDir()
	lib, links := buildLibraryLinks(t, dir, collectIdleApp, "--archive")
	exe := buildHost(t, dir, "host", collectIdleHost, append([]string{lib}, links...)...)
	want := "idle yes, counted yes, triggered 0\nlate 0, too close 0, idle still yes\nchain yes\n"
	// Stress collections come every 5000 allocations, more than a frame
	// makes, and an idle collection restarts their countdown.
	for _, env := range [][]string{{"VEX_GC_STRESS=0", "VEX_GC_VERIFY=0"}, {"VEX_GC_STRESS=5000", "VEX_GC_VERIFY=1"}} {
		var out, errOut bytes.Buffer
		cmd := exec.Command(exe)
		cmd.Env = append(cmd.Environ(), env...)
		cmd.Stdout, cmd.Stderr = &out, &errOut
		if err := cmd.Run(); err != nil {
			t.Fatalf("%v: %v: stdout %q, stderr %q", env, err, out.String(), errOut.String())
		}
		if got := out.String(); got != want {
			t.Errorf("%v: stdout %q, want %q; stderr %q", env, got, want, errOut.String())
		}
		if strings.TrimSpace(errOut.String()) != "" {
			t.Errorf("%v: stderr %q", env, errOut.String())
		}
	}
}
