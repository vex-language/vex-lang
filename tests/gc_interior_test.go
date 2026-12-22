package tests

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vex-language/vex-lang/compiler/cc"
)

// Checks that a pointer into the middle of an object keeps it alive, the
// property the runtime and generated C rely on wherever they hold only a
// pointer to string bytes, list items or map entries across a call that
// can collect. Each substring below points into the middle of the text it
// was cut from, and nothing else points at that text: one is held in a
// local, one in a list. Under VEX_GC_STRESS the program prints "bad 0";
// built with VX_GC_PLANT_START_ONLY, where a pointer keeps only the
// object it points to the start of, the texts are reused and it doesn't.
func TestInteriorRoots(t *testing.T) {
	if _, err := cc.Command(); err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "interior.vx")
	src := `fn cut(i: int) -> string {
    let whole = "x{i}:" + "interior-{i}-roots"
    return whole.substring(1, whole.len)
}

fn churn(i: int) -> int {
    var n = 0
    for j in 0..20 {
        n += "churn {i} {j} -------------------------".len
    }
    return n
}

fn main() {
    var bad = 0
    var kept: [string] = []
    for i in 0..300 {
        let s = cut(i)
        kept.push(cut(i + 1000))
        assert(churn(i) > 0)
        if s != "{i}:interior-{i}-roots" {
            bad += 1
        }
    }
    for i in 0..300 {
        if kept[i] != "{i + 1000}:interior-{i + 1000}-roots" {
            bad += 1
        }
    }
    println("bad {bad}")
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
		exe := filepath.Join(dir, "interior")
		var opts cc.Options
		if planted {
			exe += "_planted"
			opts.Flags = []string{"-DVX_GC_PLANT_START_ONLY"}
		}
		if err := cc.CompileWith(c, exe, opts); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(exe)
		cmd.Env = append(os.Environ(), "VEX_GC_STRESS=1")
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		ok := err == nil && strings.TrimSpace(stdout.String()) == "bad 0"
		switch {
		case planted && ok:
			t.Errorf("with interior pointers ignored by the collector, the substrings survived, so the test can't see the property")
		case !planted && !ok:
			t.Errorf("a substring lost its text under VEX_GC_STRESS: %v\n--- stdout\n%s--- stderr\n%s", err, stdout.String(), stderr.String())
		}
		if planted {
			t.Logf("planted: %v, stdout %q", err, strings.TrimSpace(stdout.String()))
		}
	}
}
