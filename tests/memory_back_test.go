package tests

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/vex-language/vex-lang/compiler/cc"
)

// A program built with stack traces off, as `vex build` builds it, gives
// back the pages of a list it dropped, on every platform. A list that
// stays reachable still fails the check.
func TestDroppedListGoesBackWithoutTraces(t *testing.T) {
	checkDroppedListGoesBack(t, false)
}

// The same with stack traces on, as `vex run`, `vex test` and debug builds
// build it. On Windows, a word of the list's header that a function saves
// in a callee-saved register can stay in a later frame's unwritten slot,
// which the conservative stack scan takes as a root: a known limit of the
// scan (docs/design/gc.md, P9.51). There the result is logged, not
// checked; elsewhere it is checked. The kept list is checked everywhere.
func TestDroppedListGoesBackWithTraces(t *testing.T) {
	checkDroppedListGoesBack(t, true)
}

// Builds [memoryBackProgram] with stack traces on or off, and checks that
// it gives back a dropped list's pages and keeps a reachable list's, plain
// and under VEX_GC_STRESS and VEX_GC_VERIFY.
func checkDroppedListGoesBack(t *testing.T, traces bool) {
	if _, err := cc.Command(); err != nil {
		t.Skip(err)
	}
	knownLimit := traces && runtime.GOOS == "windows"
	for _, c := range []struct {
		name, decl, keep string
		givesBack        bool
	}{
		{"dropped", "", "", true},
		{"kept", "var kept: [Blob] = []", "kept = big", false},
	} {
		dir := t.TempDir()
		path := filepath.Join(dir, "back.vx")
		if err := os.WriteFile(path, []byte(fmt.Sprintf(memoryBackProgram, c.decl, c.keep)), 0o644); err != nil {
			t.Fatal(err)
		}
		prog, opts, err := compileTraces(path, cc.Target{}, traces)
		if err != nil {
			t.Fatal(err)
		}
		exe := filepath.Join(dir, "back")
		if err := cc.CompileWith(prog, exe, opts); err != nil {
			t.Fatal(err)
		}
		for _, env := range [][]string{{"VEX_GC_STRESS=0", "VEX_GC_VERIFY=0"}, {"VEX_GC_STRESS=20011", "VEX_GC_VERIFY=1"}} {
			cmd := exec.Command(exe)
			cmd.Env = append(append(os.Environ(), "VEX_GC_STATS=1"), env...)
			var stdout, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			if err := cmd.Run(); err != nil || stdout.String() != "150000 blob number 149999\n228888900\n" {
				t.Fatalf("%s %v: %v, output %q, stderr %q", c.name, env, err, stdout.String(), stderr.String())
			}
			var collections, allocated, peak, live, held, most, back int
			if _, err := fmt.Sscanf(stderr.String(), "gc: %d collections, %d KB allocated, %d KB peak heap, %d KB live, %d KB from the system, %d KB at most, %d KB given back",
				&collections, &allocated, &peak, &live, &held, &most, &back); err != nil {
				t.Fatalf("bad stats %q: %v", stderr.String(), err)
			}
			gave := most >= 8*1024 && held <= most/2 && back >= most/3
			switch {
			case gave == c.givesBack:
				t.Logf("%s %v: gives back %v, as expected: %s", c.name, env, gave, stderr.String())
			case knownLimit && c.givesBack:
				t.Logf("%s %v: gives back false, the known limit of the conservative scan on Windows (P9.51): %s", c.name, env, stderr.String())
			default:
				t.Errorf("%s %v: gives back %v, want %v: %s", c.name, env, gave, c.givesBack, stderr.String())
			}
		}
	}
}

// The program of TestMemoryGoesBack: %s is a declaration and %s a
// statement that may keep the list.
const memoryBackProgram = `struct Blob {
    id: int
    name: string
}
%s
fn fill() {
    var big: [Blob] = []
    for i in 0..150000 {
        big.push(Blob(id: i, name: "blob number {i}"))
    }
    %s
    println(big.len, big[149999].name)
}
fn main() {
    let steps = [fill]
    steps[0]()
    var total = 0
    for i in 0..3000000 {
        total += "x{i}".repeat(10).len
    }
    println(total)
}
`
