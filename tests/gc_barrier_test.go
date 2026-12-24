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

// Checks the pairing check of VEX_GC_VERIFY, completeness check 3 of
// docs/design/gc.md: a program whose list element stores lose their
// pre-write, through VX_GC_PLANT_MISSING_BARRIER, stops at the first one,
// and the same program built normally runs to the end.
func TestBarrierPairingCheck(t *testing.T) {
	if _, err := cc.Command(); err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "elems.vx")
	src := `struct Box {
    name: string
}

fn main() {
    var xs: [Box] = []
    for i in 0..10 {
        xs.push(Box(name: "b{i}"))
    }
    for i in 0..10 {
        xs[i] = Box(name: "c{i}")
    }
    println(xs[9].name)
}
`
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := compile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, planted := range []bool{false, true} {
		exe := filepath.Join(dir, "elems")
		var opts cc.Options
		if planted {
			exe += "_planted"
			opts.Flags = []string{"-DVX_GC_PLANT_MISSING_BARRIER"}
		}
		if err := cc.CompileWith(c, exe, opts); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(exe)
		cmd.Env = append(os.Environ(), "VEX_GC_VERIFY=1")
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		missing := strings.Contains(stderr.String(), "a write barrier is missing")
		switch {
		case planted && (err == nil || !missing):
			t.Errorf("with a list store's pre-write removed, VEX_GC_VERIFY didn't stop the program: %v\n%s", err, stderr.String())
		case !planted && (err != nil || strings.TrimSpace(stdout.String()) != "c9"):
			t.Errorf("the program failed under VEX_GC_VERIFY: %v\n--- stdout\n%s--- stderr\n%s", err, stdout.String(), stderr.String())
		}
	}
}

// A minor collection scans only the written cards of an old large list.
// Young objects stored at scattered indices must survive it: with the
// wrong card scanned instead, through VX_GC_PLANT_WRONG_CARD, they are
// freed, their memory reused, and the names read back are wrong.
func TestCardsKeepYoungObjects(t *testing.T) {
	if _, err := cc.Command(); err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "cards.vx")
	src := `struct Box {
    name: string
}

fn main() {
    var xs: [Box] = []
    for i in 0..5000 {
        xs.push(Box(name: "old {i}"))
    }
    var seed = 7
    var junk = 0
    for round in 0..40 {
        for _ in 0..50 {
            seed = (seed * 1103515245 + 12345) % 2147483648
            let i = seed % xs.len
            xs[i] = Box(name: "new {i}")
        }
        for j in 0..2000 {
            junk += "{j} {round}".len
        }
    }
    var wrong = 0
    for i in 0..xs.len {
        let n = xs[i].name
        if n != "old {i}" && n != "new {i}" {
            wrong += 1
        }
    }
    println("wrong {wrong}", junk > 0)
}
`
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	prog, err := compile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, planted := range []bool{false, true} {
		exe := filepath.Join(dir, "cards")
		var opts cc.Options
		if planted {
			exe += "_planted"
			opts.Flags = []string{"-DVX_GC_PLANT_WRONG_CARD"}
		}
		if err := cc.CompileWith(prog, exe, opts); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(exe)
		cmd.Env = append(os.Environ(), "VEX_GC_STRESS=200")
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		ok := err == nil && strings.TrimSpace(stdout.String()) == "wrong 0 true"
		if planted && ok {
			t.Errorf("with the wrong card scanned, young objects in an old large list still survived")
		}
		if !planted && !ok {
			t.Errorf("young objects stored into an old large list were lost: %v\n--- stdout\n%s--- stderr\n%s", err, stdout.String(), stderr.String())
		}
	}
}

// Young objects stored into an old large list survive the operations that
// move its elements, insert, remove, sort and removeWhere, each followed
// by minor collections that scan only written cards. The young ones sit at
// the end of every other card, so a one-element shift moves them into a
// card nothing wrote. With
// the push inside insert recording only its own element, through
// VX_GC_PLANT_PUSH_REMEMBERS_SLOT, the moved objects are lost.
func TestCardsSurviveMoves(t *testing.T) {
	if _, err := cc.Command(); err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "moves.vx")
	src := `struct Box {
    name: string
}

// Churns, and checks every name.
fn churn(xs: [Box], label: string) -> int {
    var junk = 0
    for j in 0..3000 {
        junk += "{j} {label}".len
    }
    var wrong = 0
    for b in xs {
        if !b.name.startsWith("old ") && !b.name.startsWith("new ") && b.name != "front" {
            wrong += 1
        }
    }
    return wrong + (if junk > 0 { 0 } else { 1 })
}

// Stores young boxes at the last element of every other card, so that a
// one-element shift moves each into a card nothing wrote.
fn fill(xs: [Box], tag: string) {
    var i = 63
    while i < xs.len {
        xs[i] = Box(name: "new {tag} {i}")
        i += 128
    }
}

fn main() {
    var xs: [Box] = []
    for i in 0..5000 {
        xs.push(Box(name: "old {i}"))
    }
    var w = churn(xs, "warm")
    fill(xs, "a")
    xs.insert(Box(name: "front"), at: 0)
    w += churn(xs, "insert")
    fill(xs, "b")
    let _ = xs.remove(at: 0)
    w += churn(xs, "remove")
    fill(xs, "c")
    xs.sort(by: fn(a, b) => a.name < b.name)
    w += churn(xs, "sort")
    fill(xs, "d")
    xs.removeWhere(fn(b) => b.name == "old 0")
    w += churn(xs, "removeWhere")
    println("wrong {w}")
}
`
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	prog, err := compile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, planted := range []bool{false, true} {
		exe := filepath.Join(dir, "moves")
		var opts cc.Options
		if planted {
			exe += "_planted"
			opts.Flags = []string{"-DVX_GC_PLANT_PUSH_REMEMBERS_SLOT"}
		}
		if err := cc.CompileWith(prog, exe, opts); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(exe)
		cmd.Env = append(os.Environ(), "VEX_GC_STRESS=200")
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		ok := err == nil && strings.TrimSpace(stdout.String()) == "wrong 0"
		if planted && ok {
			t.Errorf("with insert's moves unrecorded, the moved young objects still survived")
		}
		if !planted && !ok {
			t.Errorf("young objects in an old large list were lost to a move: %v\n--- stdout\n%s--- stderr\n%s", err, stdout.String(), stderr.String())
		}
	}
}

// Checks the write check of VEX_GC_VERIFY: a program whose list element
// stores lose their write barrier, through VX_GC_PLANT_MISSING_REMEMBER,
// stops at the next minor collection, for a list in a page and for one
// large enough to be a large object, at every collection and at every
// thousandth; the same program built normally runs to the end.
func TestVerifierCatchesMissedWrite(t *testing.T) {
	if _, err := cc.Command(); err != nil {
		t.Skip(err)
	}
	// Each case allocates enough for several collections at every
	// thousandth allocation.
	for _, c := range []struct{ n, rounds int }{{8, 400}, {5000, 4}} {
		n := c.n
		dir := t.TempDir()
		path := filepath.Join(dir, "stores.vx")
		src := fmt.Sprintf(`struct Box {
    name: string
}

fn main() {
    var xs: [Box] = []
    for i in 0..%d {
        xs.push(Box(name: "b{i}"))
    }
    for round in 0..%d {
        for i in 0..xs.len {
            xs[i] = Box(name: "c{round}")
        }
    }
    println(xs[xs.len - 1].name)
}
`, n, c.rounds)
		if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		prog, err := compile(path)
		if err != nil {
			t.Fatal(err)
		}
		want := fmt.Sprintf("c%d", c.rounds-1)
		for _, planted := range []bool{false, true} {
			exe := filepath.Join(dir, "stores")
			var opts cc.Options
			if planted {
				exe += "_planted"
				opts.Flags = []string{"-DVX_GC_PLANT_MISSING_REMEMBER"}
			}
			if err := cc.CompileWith(prog, exe, opts); err != nil {
				t.Fatal(err)
			}
			for _, stress := range []string{"1", "1000"} {
				cmd := exec.Command(exe)
				cmd.Env = append(os.Environ(), "VEX_GC_STRESS="+stress, "VEX_GC_VERIFY=1")
				var stdout, stderr bytes.Buffer
				cmd.Stdout, cmd.Stderr = &stdout, &stderr
				err := cmd.Run()
				missed := strings.Contains(stderr.String(), "the collector missed a write")
				switch {
				case planted && (err == nil || !missed):
					t.Errorf("%d elements, VEX_GC_STRESS=%s: with list stores' write barrier removed, VEX_GC_VERIFY didn't stop the program: %v\n%s", n, stress, err, stderr.String())
				case !planted && (err != nil || strings.TrimSpace(stdout.String()) != want):
					t.Errorf("%d elements, VEX_GC_STRESS=%s: the program failed under VEX_GC_VERIFY: %v\n--- stdout\n%s--- stderr\n%s", n, stress, err, stdout.String(), stderr.String())
				}
			}
		}
	}
}
