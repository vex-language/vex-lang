package tests

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/vex-language/vex-lang/compiler/cc"
)

// Runs run/isolates_deep.vx with every isolate.run result copied rather
// than moved, which must print the same, and a shorter version built with
// the address and undefined behaviour sanitizers, both ways.
func TestIsolateDeepValues(t *testing.T) {
	if _, err := cc.Command(); err != nil {
		t.Skip(err)
	}
	path := "run/isolates_deep.vx"
	src, opts, err := compileProgram(path)
	if err != nil {
		t.Fatalf("compile errors:\n%v", err)
	}
	want, err := os.ReadFile(strings.TrimSuffix(path, ".vx") + ".out")
	if err != nil {
		t.Fatal(err)
	}
	// Returns what [exe] prints with [env] besides the environment.
	run := func(exe string, env ...string) string {
		t.Helper()
		cmd := exec.Command(exe)
		cmd.Env = append(append(os.Environ(), plainEnv()...), env...)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		got, err := output(cmd)
		if err != nil {
			t.Fatalf("%v with %v\n%s", err, env, stderr.String())
		}
		return string(got)
	}
	exe := filepath.Join(t.TempDir(), "deep")
	if err := cc.CompileWith(src, exe, opts); err != nil {
		t.Fatal(err)
	}
	if got := run(exe, "VEX_ISOLATE_COPY=1"); got != string(want) {
		reportDiff(t, "with results copied", []byte(got), want, nil)
	}

	if runtime.GOOS == "windows" {
		return
	}
	opts.Sanitize = []string{"address", "undefined"}
	sanitized := filepath.Join(t.TempDir(), "deep-sanitized")
	if err := cc.CompileWith(src, sanitized, opts); err != nil {
		// CI sets VEX_ASAN_REQUIRED where ASan must work, so that the
		// sanitized runs below can't be skipped there unnoticed.
		if os.Getenv("VEX_ASAN_REQUIRED") != "" {
			t.Fatalf("VEX_ASAN_REQUIRED is set, but the sanitized build failed: %v", err)
		}
		t.Skipf("no sanitizers: %v", err)
	}
	moved := run(sanitized, "VEX_DEEP_COUNT=30000")
	if !strings.Contains(moved, "ring true 30000\n") {
		t.Errorf("sanitized build printed\n%s", moved)
	}
	if copied := run(sanitized, "VEX_DEEP_COUNT=30000", "VEX_ISOLATE_COPY=1"); copied != moved {
		reportDiff(t, "sanitized build with results copied", []byte(copied), []byte(moved), nil)
	}
	// The heap verifier copies the heaps it adopts from ended isolates,
	// and then the heap grows on: with the full count, a copy that didn't
	// keep its arrays in step wrote past their end (#472). It takes more
	// than the 3 minute limit on Intel macOS runners, so it runs only
	// where CI sets VEX_ASAN_REQUIRED: the Linux clang jobs. The gcc job
	// doesn't set it and relies on theirs for this case.
	if os.Getenv("VEX_ASAN_REQUIRED") == "" {
		t.Logf("the sanitized build didn't run under VEX_GC_STRESS and VEX_GC_VERIFY: VEX_ASAN_REQUIRED isn't set")
		return
	}
	if got := run(sanitized, "VEX_GC_STRESS=400000", "VEX_GC_VERIFY=1"); got != string(want) {
		t.Errorf("sanitized build under VEX_GC_STRESS and VEX_GC_VERIFY\n--- got\n%s--- want\n%s", got, want)
	} else {
		t.Logf("the sanitized build ran under VEX_GC_STRESS and VEX_GC_VERIFY")
	}
}
