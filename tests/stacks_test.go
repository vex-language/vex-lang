package tests

import (
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"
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
	if runtime.GOOS == "linux" && os.Geteuid() != 0 {
		if err := exec.Command("sudo", "-n", "true").Run(); err != nil {
			t.Skip("gdb can't attach without root, and sudo asks for a password")
		}
	}
	cmd := exec.Command("sleep", "60")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	got := threadStacks(cmd.Process.Pid)
	want := map[string]string{"darwin": "Thread_", "linux": "Thread 1"}[runtime.GOOS]
	if runtime.GOOS == "linux" && (strings.Contains(got, "ptrace") || strings.Contains(got, "Operation not permitted")) {
		t.Skip("attaching is not permitted here:\n" + got)
	}
	if !strings.Contains(got, want) {
		t.Fatalf("no %q in the stacks:\n%s", want, got)
	}
	t.Logf("%.600s", got)
}

// A sampler stopped at its limit is tried once more, and both tries are
// reported, so a cut-off sample reads as one (flake ledger row 64). A
// sampler that never finishes stands in for the real one, so both tries
// are always killed; TestThreadStacks covers the real sampler.
func TestThreadStacksReportsAKilledSampler(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("no stack sampler on " + runtime.GOOS)
	}
	testSampler = []string{"sleep", "30"}
	// 100 ms for each try whatever the first one's kill took: on a slow
	// runner it once took 499 ms, which left nothing of the total for a
	// second try (flake ledger row 64). TestStackTriesStayWithinTheTotal
	// covers how tryLimit shares the total.
	testTryLimits = []time.Duration{100 * time.Millisecond, 100 * time.Millisecond}
	defer func() { testSampler, testTryLimits = nil, nil }()
	cmd := exec.Command("sleep", "60")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	// The total no longer decides the tries; each gets its fixed limit.
	got := threadStacksWithin(cmd.Process.Pid, 200*time.Millisecond)
	for _, want := range []string{"try 1: the sampler was killed", "try 2: the sampler was killed", "killed on every try (2)"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in:\n%s", want, got)
		}
	}
}

// A process that already exited has no stacks, and says so rather than
// waiting for a sampler.
func TestThreadStacksOfAnExitedProcess(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("no stack sampler on " + runtime.GOOS)
	}
	cmd := exec.Command("true")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	if got := threadStacks(cmd.Process.Pid); !strings.Contains(got, "had already exited") {
		t.Errorf("got:\n%s", got)
	}
}

// Both tries together stay within the total, however long the first took.
func TestStackTriesStayWithinTheTotal(t *testing.T) {
	total := 3 * time.Minute
	for _, spent := range []time.Duration{0, time.Second, total / 2, total/2 + time.Second, total - time.Millisecond, total, 2 * total} {
		first := tryLimit(total, 1, 0)
		// The first try ran [spent], at most its limit when killed.
		ran := min(spent, first)
		second := tryLimit(total, 2, ran)
		if ran+second > total || first > total {
			t.Errorf("first try ran %v: limits %v and %v exceed %v", ran, first, second, total)
		}
	}
	if tryLimit(total, 2, total+time.Second) != 0 {
		t.Error("a second try was given time past the total")
	}
}
