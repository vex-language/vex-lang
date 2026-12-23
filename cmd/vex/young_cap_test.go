package main

import (
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
)

// The young budget follows the median of the last 8 minor collections
// (docs/design/gc.md, section 6): one slow collection, as when the system
// preempts the thread, leaves it as it was, while 8 slow ones in a row
// shrink it, never below 2 MB. The library is built with VX_TEST_HOOKS,
// which exports the function the host feeds measurements through.
func TestYoungBudgetFollowsTheMedian(t *testing.T) {
	needCC(t)
	if runtime.GOOS == "windows" {
		t.Skip("the C host uses POSIX calls")
	}
	t.Setenv("VEX_CFLAGS", strings.TrimSpace(os.Getenv("VEX_CFLAGS")+" -DVX_TEST_HOOKS"))
	dir := t.TempDir()
	lib := buildLibrary(t, dir, libraryApp, "--archive")
	exe := buildHost(t, dir, "host", `#include <stdint.h>
#include <stdio.h>
#include "app.h"

int64_t vex_test_young_note(int64_t trace_ns, int64_t survived, int64_t fixed_ns);

int main(void) {
    vex_start();
    const int64_t mb4 = 4 << 20;
    int64_t normal = 0, one = 0, eight = 0;
    // 0.24 ns a byte, and 0.2 ms of other work.
    for (int i = 0; i < 8; i++) normal = vex_test_young_note(1000000, mb4, 200000);
    // Ten times slower.
    one = vex_test_young_note(10000000, mb4, 200000);
    for (int i = 0; i < 7; i++) eight = vex_test_young_note(10000000, mb4, 200000);
    printf("normal %lld KB, after one slow %d, after eight slow %lld KB\n", (long long)(normal >> 10), one == normal, (long long)(eight >> 10));
    vex_stop();
    return 0;
}
`, lib, "-lm")
	out, err := exec.Command(exe).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	// (2.5 ms - 0.2 ms) / 0.238 ns a byte is about 9.4 MB; at ten times the
	// rate, 0.94 MB, which the floor raises to 2 MB.
	if got, want := lines[len(lines)-1], "normal 9420 KB, after one slow 1, after eight slow 2048 KB"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
