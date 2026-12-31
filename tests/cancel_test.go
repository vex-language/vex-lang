package tests

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/vex-language/vex-lang/compiler/cc"
)

// Checks that run/cancel_many.vx, set to cancel 100,000 timers and 20,000
// tasks, finishes in well under the minutes that work growing with the
// square of their number took.
func TestCancelManyIsFast(t *testing.T) {
	if _, err := cc.Command(); err != nil {
		t.Skip(err)
	}
	if strconv.IntSize == 32 {
		t.Skip("a 32-bit system runs out of memory for that many tasks")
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
	cmd := exec.Command(exe)
	cmd.Env = append(append(os.Environ(), plainEnv()...), "COUNT=100000")
	out, err := output(cmd)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	want := "100000 timers cancelled\n10000 tasks\n10000 tasks cancelled 0 left\n"
	if string(out) != want {
		reportDiff(t, "output differs", out, []byte(want), nil)
	}
	if took := time.Since(start); took > 30*time.Second {
		t.Errorf("took %v", took)
	}
}
