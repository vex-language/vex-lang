package tests

import (
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/vex-language/vex-lang/compiler/cc"
)

// Checks that run/cancel_many.vx, which cancels 100,000 timers and 20,000
// tasks, finishes in well under the minutes that work growing with the
// square of their number took.
func TestCancelManyIsFast(t *testing.T) {
	if _, err := cc.Command(); err != nil {
		t.Skip(err)
	}
	src, opts, err := compileProgram("run/cancel_many.vx")
	if err != nil {
		t.Fatalf("compile errors:\n%v", err)
	}
	exe := filepath.Join(t.TempDir(), "cancel_many")
	if err := cc.CompileWith(src, exe, opts); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if out, err := output(exec.Command(exe)); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if took := time.Since(start); took > 30*time.Second {
		t.Errorf("took %v", took)
	}
}
