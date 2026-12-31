package tests

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/vex-language/vex-lang/compiler/cc"
)

// Checks that a plain run prints its usual output when VEX_GC_STRESS and
// VEX_GC_VERIFY are set for the whole suite: gc_phases counts collections,
// and value_structs_strings does less work under stress.
func TestPlainRunIgnoresInheritedStress(t *testing.T) {
	if _, err := cc.Command(); err != nil {
		t.Skip(err)
	}
	t.Setenv("VEX_GC_STRESS", "1")
	t.Setenv("VEX_GC_VERIFY", "1")
	for _, name := range []string{"gc_phases", "value_structs_strings"} {
		src, opts, err := compileProgram("run/" + name + ".vx")
		if err != nil {
			t.Fatalf("compile errors:\n%v", err)
		}
		exe := filepath.Join(t.TempDir(), name)
		if err := cc.CompileWith(src, exe, opts); err != nil {
			t.Fatal(err)
		}
		want, err := os.ReadFile("run/" + name + ".out")
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(exe)
		cmd.Env = append(os.Environ(), plainEnv()...)
		got, err := output(cmd)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !bytes.Equal(got, want) {
			reportDiff(t, name+": output differs under an inherited VEX_GC_STRESS", got, want, nil)
		}
	}
}
