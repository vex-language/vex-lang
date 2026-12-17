package tests

import (
	"os/exec"
	"runtime"
	"strings"
	"testing"
)

// A timed-out program's error shows its threads: the sampler finds the
// thread of a sleeping process.
func TestThreadStacks(t *testing.T) {
	tool := map[string]string{"darwin": "sample", "linux": "gdb"}[runtime.GOOS]
	if tool == "" {
		t.Skip("no stack sampler on " + runtime.GOOS)
	}
	if _, err := exec.LookPath(tool); err != nil {
		t.Skip(err)
	}
	cmd := exec.Command("sleep", "60")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	got := threadStacks(cmd.Process.Pid)
	want := map[string]string{"darwin": "Thread_", "linux": "Thread 1"}[runtime.GOOS]
	if !strings.Contains(got, want) {
		t.Fatalf("no %q in the stacks:\n%s", want, got)
	}
	t.Logf("%.600s", got)
}
