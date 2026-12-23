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
// have doubled and grown by at least the step, 8 MB on desktop, so one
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
    // After a major that left 4 MB, a heap that doubles to 8 MB takes
    // none; at 12 MB it does. After one that left 64 MB, the doubling
    // rules.
    int64_t small = vex_test_major_next(4 * mb), large = vex_test_major_next(64 * mb);
    printf("majors at 8 MB %d, 11 MB %d, 12 MB %d; after 64 MB at %lld MB\n",
           8 * mb >= small, 11 * mb >= small, 12 * mb >= small, (long long)(large / mb));
    vex_stop();
    return 0;
}
`, lib, "-lm")
	out, err := exec.Command(exe).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if got, want := lines[len(lines)-1], "majors at 8 MB 0, 11 MB 0, 12 MB 1; after 64 MB at 128 MB"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// Runs the C host [main] against a library built with VX_TEST_HOOKS and
// the flags in $VEX_TEST_GC_FLAGS, and returns its last line.
func runHookHost(t *testing.T, main string) string {
	t.Helper()
	needCC(t)
	if runtime.GOOS == "windows" {
		t.Skip("the C host uses POSIX calls")
	}
	t.Setenv("VEX_CFLAGS", strings.TrimSpace(os.Getenv("VEX_CFLAGS")+" -DVX_TEST_HOOKS "+os.Getenv("VEX_TEST_GC_FLAGS")))
	dir := t.TempDir()
	lib := buildLibrary(t, dir, libraryApp, "--archive")
	exe := buildHost(t, dir, "host", `#include <stdint.h>
#include <stdio.h>
#include "app.h"

int64_t vex_test_young_note(int64_t trace_ns, int64_t survived, int64_t fixed_ns);
int64_t vex_test_stall_note(int64_t live, int64_t before, int64_t after, int stalled);
int vex_test_stalled(int64_t live, int64_t alloc, int64_t base);

`+main, lib, "-lm")
	out, err := exec.Command(exe).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	return lines[len(lines)-1]
}

// Collections with few survivors note no rate but still a fixed cost, so
// the two samples fill their rings at different paces: slow collections
// between such ones still shrink the budget within 8 of them. With one
// write index for both rings, three such collections between slow ones
// make the slow rates overwrite only 2 of the 8 slots, and the budget
// stays as it was.
func TestYoungBudgetWithFewSurvivorsBetween(t *testing.T) {
	got := runHookHost(t, `int main(void) {
    vex_start();
    const int64_t mb4 = 4 << 20;
    int64_t normal = 0, slow = 0;
    for (int i = 0; i < 8; i++) normal = vex_test_young_note(1000000, mb4, 200000);
    int dropped_at = 0;
    for (int i = 1; i <= 8; i++) {
        slow = vex_test_young_note(10000000, mb4, 200000);
        if (!dropped_at && slow < normal) dropped_at = i;
        // 64 KB survived, three times: below the rate's threshold.
        for (int j = 0; j < 3; j++) vex_test_young_note(100000, 64 << 10, 200000);
    }
    printf("normal %lld KB, after eight slow %lld KB, dropped within eight %d\n", (long long)(normal >> 10), (long long)(slow >> 10), dropped_at > 0);
    vex_stop();
    return 0;
}
`)
	if want := "normal 9420 KB, after eight slow 2048 KB, dropped within eight 1"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// Each stalled major that frees less than an eighth of the old objects
// doubles the stalled rule's multiple of the live heap, from 16 up to
// 256; one that isn't stalled leaves it. VEX_TEST_GC_FLAGS set to
// -DVX_GC_PLANT_NO_BACKOFF makes it fail.
func TestStalledRuleBacksOff(t *testing.T) {
	got := runHookHost(t, `int main(void) {
    vex_start();
    const int64_t mb = 1 << 20, live = 14 * mb;
    int64_t f[6];
    for (int i = 0; i < 6; i++) f[i] = vex_test_stall_note(live, live + mb, live, 1);
    int64_t doubling = vex_test_stall_note(live, live + mb, live, 0);
    // At 64 times, 16 or 63 times the live heap is too little.
    int64_t live2 = 20 * mb;
    vex_test_stall_note(live2, 2 * live2, live2, 1);
    vex_test_stall_note(live2, live2, live2, 1);
    vex_test_stall_note(live2, live2, live2, 1);
    printf("factors %lld %lld %lld %lld %lld %lld, unstalled %lld; at 64 times: 16x %d, 63x %d, 64x %d\n",
           (long long)f[0], (long long)f[1], (long long)f[2], (long long)f[3], (long long)f[4], (long long)f[5], (long long)doubling,
           vex_test_stalled(live2, 16 * live2, live2), vex_test_stalled(live2, 63 * live2, live2), vex_test_stalled(live2, 64 * live2, live2));
    vex_stop();
    return 0;
}
`)
	if want := "factors 32 64 128 256 256 256, unstalled 256; at 64 times: 16x 0, 63x 0, 64x 1"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// Any major that frees at least an eighth of the old objects sets the
// multiple back to 16, a doubling major too. VEX_TEST_GC_FLAGS set to
// -DVX_GC_PLANT_NO_RESET makes it fail.
func TestStalledRuleResets(t *testing.T) {
	got := runHookHost(t, `int main(void) {
    vex_start();
    const int64_t mb = 1 << 20, live = 16 * mb;
    for (int i = 0; i < 3; i++) vex_test_stall_note(live, live, live, 1);
    int64_t backed = vex_test_stall_note(live, live, live, 0);
    // An eighth exactly is productive; just under it isn't.
    int64_t under = vex_test_stall_note(live, live, live - 2 * mb + 1, 1);
    int64_t reset = vex_test_stall_note(live, live, live - 2 * mb, 0);
    printf("backed off to %lld, under an eighth %lld, reset by a doubling major to %lld\n", (long long)backed, (long long)under, (long long)reset);
    vex_stop();
    return 0;
}
`)
	if want := "backed off to 128, under an eighth 256, reset by a doubling major to 16"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// The stalled rule divides the allocation rather than multiplying the
// live heap, so a huge live heap can't wrap the product and start majors
// at once. VEX_TEST_GC_FLAGS set to -DVX_GC_PLANT_MULTIPLY makes it fail.
func TestStalledRuleCantWrap(t *testing.T) {
	got := runHookHost(t, `int main(void) {
    vex_start();
    // Reset to 16 by a productive major.
    vex_test_stall_note(1 << 20, 1 << 20, 0, 0);
    // 16 times 2^60 wraps a 64-bit size to 0, as 16 times 256 MB wraps
    // a 32-bit one.
    const int64_t huge = (int64_t)1 << 60;
    printf("1 MB allocated after a 2^60-byte heap: stalled %d\n", vex_test_stalled(huge, 1 << 20, huge));
    vex_stop();
    return 0;
}
`)
	if want := "1 MB allocated after a 2^60-byte heap: stalled 0"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
