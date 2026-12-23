package tests

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/vex-language/vex-lang/compiler/cc"
)

// A program built as `vex build` builds it, with no stack clearing of its
// own, gives back the pages of a list it dropped, as TestMemoryGoesBack in
// compiler/codegen checks under its harness. A list that stays reachable
// still fails the check.
func TestDroppedListGoesBackInAProgram(t *testing.T) {
	if _, err := cc.Command(); err != nil {
		t.Skip(err)
	}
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
		prog, opts, err := compileProgram(path)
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
			if gave != c.givesBack {
				t.Errorf("%s %v: gives back %v, want %v: %s", c.name, env, gave, c.givesBack, stderr.String())
			}
		}
	}
}

// The program of TestMemoryGoesBack, without its stack clearing: %s is a
// declaration and %s a statement that may keep the list.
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
