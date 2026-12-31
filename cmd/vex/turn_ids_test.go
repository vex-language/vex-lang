package main

import (
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
)

// The task a thread runs, as vex:sqlite's write turns read it, is never
// shown by the same id twice, also when an embedding host stops Vex and
// starts it again on the same thread: a turn taken before the stop can't
// look as if its task were still running (docs/design/sqlite-turns.md).
// The library is built with VX_TEST_HOOKS, which exports the one function
// the host reads the slot through.
func TestTurnIdsAcrossRestart(t *testing.T) {
	needCC(t)
	if runtime.GOOS == "windows" {
		t.Skip("Windows keeps no task slots; its write turns don't use them")
	}
	t.Setenv("VEX_CFLAGS", strings.TrimSpace(os.Getenv("VEX_CFLAGS")+" -DVX_TEST_HOOKS"))
	dir := t.TempDir()
	lib := buildLibrary(t, dir, libraryApp, "--archive")
	exe := buildHost(t, dir, "host", `#include <stdint.h>
#include <stdio.h>
#include "app.h"

uint64_t vex_test_turn_id(void);

int main(void) {
    vex_start();
    uint64_t first = vex_test_turn_id();
    vex_stop();
    uint64_t stopped = vex_test_turn_id();
    vex_start();
    uint64_t again = vex_test_turn_id();
    vex_stop();
    printf("first %d, none while stopped %d, a new one after the restart %d\n", first != 0, stopped == 0, again != 0 && again != first);
    return 0;
}
`, lib, "-lm")
	out, err := exec.Command(exe).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if got, want := lines[len(lines)-1], "first 1, none while stopped 1, a new one after the restart 1"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
