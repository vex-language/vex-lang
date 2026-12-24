package tests

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/vex-language/vex-lang/compiler/cc"
	"github.com/vex-language/vex-lang/compiler/codegen"
	"github.com/vex-language/vex-lang/compiler/modules"
	"github.com/vex-language/vex-lang/compiler/types"
)

// Runs each fatal/NAME.vx, a program that stops with a runtime error after
// registering a fatal error hook, built plainly and with traces. What it
// writes to standard output and standard error together, then its exit
// status, must match NAME.out for the plain build and NAME.traces.out for
// the traced one, so the hook's output is checked to come before the
// usual message and the status to be the usual one.
func TestFatalHook(t *testing.T) {
	if _, err := cc.Command(); err != nil {
		t.Skip(err)
	}
	paths, _ := filepath.Glob("fatal/*.vx")
	if len(paths) == 0 {
		t.Fatal("no fatal error tests found")
	}
	for _, path := range paths {
		name := strings.TrimSuffix(filepath.Base(path), ".vx")
		base := strings.TrimSuffix(path, ".vx")
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if runtime.GOOS == "windows" && name == "crash" {
				t.Skip("a crash ends a Windows program with an exception code, not a signal")
			}
			if (name == "overflow" || name == "hook_overflow") && strings.Contains(os.Getenv("VEX_CFLAGS"), "sanitize") {
				t.Skip("sanitizers report stack overflows themselves")
			}
			prog, err := modules.Load(path)
			if err != nil {
				t.Fatal(err)
			}
			info, err := types.CheckProgram(prog)
			if err != nil {
				t.Fatalf("compile errors:\n%v", err)
			}
			for _, traces := range []bool{false, true} {
				src := codegen.GenerateWith(info, filepath.Base(path), codegen.Options{Traces: traces})
				exe := filepath.Join(t.TempDir(), name)
				if err := cc.CompileWith(src, exe, prog.CCOptions()); err != nil {
					t.Fatal(err)
				}
				var out bytes.Buffer
				cmd := exec.Command(exe)
				cmd.Stdout, cmd.Stderr = &out, &out
				err := cmd.Run()
				var exit *exec.ExitError
				if !errors.As(err, &exit) {
					t.Fatalf("traces %v: got %v, want a failing exit status\n%s", traces, err, out.String())
				}
				// Linux adds "(core dumped)" when the system keeps core files.
				fmt.Fprintf(&out, "%s\n", strings.TrimSuffix(exit.ProcessState.String(), " (core dumped)"))
				got := strings.ReplaceAll(out.String(), `\`, "/")
				file := base + ".out"
				if traces {
					file = base + ".traces.out"
				}
				if *update {
					if err := os.WriteFile(file, []byte(got), 0o644); err != nil {
						t.Fatal(err)
					}
					continue
				}
				want, err := os.ReadFile(file)
				if err != nil {
					t.Fatalf("missing expected output; run go test ./tests -run TestFatalHook -update")
				}
				if got != string(want) {
					reportDiff(t, fmt.Sprintf("traces %v: output differs from %s", traces, filepath.Base(file)), []byte(got), want, nil)
				}
			}
		})
	}
}
