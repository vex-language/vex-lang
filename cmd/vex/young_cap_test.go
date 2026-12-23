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

// A heap that keeps growing takes a major collection once its old objects
// have doubled and grown by at least the step, 16 MB on desktop, so one
// smaller than the step doesn't take one at each doubling, which a small
// young budget would otherwise make it reach one by one. Built with the
// step set to 0, the old rule, a major comes at each doubling and the
// test fails.
func TestMajorStepWhileGrowing(t *testing.T) {
	needCC(t)
	if runtime.GOOS == "windows" {
		t.Skip("the C host uses POSIX calls")
	}
	flags := strings.TrimSpace(os.Getenv("VEX_CFLAGS") + " -DVX_TEST_HOOKS " + os.Getenv("VEX_TEST_MAJOR_STEP_FLAGS"))
	t.Setenv("VEX_CFLAGS", flags)
	dir := t.TempDir()
	lib := buildLibrary(t, dir, libraryApp, "--archive")
	exe := buildHost(t, dir, "host", `#include <stdint.h>
#include <stdio.h>
#include "app.h"

int64_t vex_test_major_next(int64_t heap);

int main(void) {
    vex_start();
    const int64_t mb = 1 << 20;
    // After a major that left 4 MB, a heap that doubles to 8 and 16 MB
    // takes none; at 20 MB it does. After one that left 64 MB, the
    // doubling rules.
    int64_t small = vex_test_major_next(4 * mb), large = vex_test_major_next(64 * mb);
    printf("majors at 8 MB %d, 16 MB %d, 20 MB %d; after 64 MB at %lld MB\n",
           8 * mb >= small, 16 * mb >= small, 20 * mb >= small, (long long)(large / mb));
    vex_stop();
    return 0;
}
`, lib, "-lm")
	out, err := exec.Command(exe).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if got, want := lines[len(lines)-1], "majors at 8 MB 0, 16 MB 0, 20 MB 1; after 64 MB at 128 MB"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
