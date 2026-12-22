package tests

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The macOS fallback runs only when the macos-latest job never got a
// runner. The jobs and annotations files in testdata/macos-gate were
// recorded from CI: run 50080241204 (no runner acquired), 50060435714
// (green) and 50008236511 (a test failed), trimmed to the fields the
// script reads and a few more.
func TestMacOSFallbackDecision(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the gate script runs on Linux")
	}
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip(err)
	}
	script, err := filepath.Abs("../tools/ci/primary-not-started.sh")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join("testdata", "macos-gate")
	started := filepath.Join(t.TempDir(), "started-jobs.json")
	// A job that got a runner and was then cancelled, as a hung test is
	// at its timeout, must not be retried.
	b, err := exec.Command("jq", `(.jobs[] | select(.name == "test (macos-latest, clang)")).steps = [{"name": "Set up job", "status": "completed", "conclusion": "success", "number": 1}]`, filepath.Join(dir, "not-acquired-jobs.json")).Output()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(started, b, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, jobs, annotations string
		run                     bool
	}{
		{"not acquired", "not-acquired-jobs.json", "not-acquired-annotations.json", true},
		{"green", "green-jobs.json", "green-annotations.json", false},
		{"failed", "failed-jobs.json", "failed-annotations.json", false},
		{"cancelled after starting", started, "not-acquired-annotations.json", false},
		{"cancelled without the annotation", "not-acquired-jobs.json", "green-annotations.json", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			jobs := c.jobs
			if !filepath.IsAbs(jobs) {
				jobs = filepath.Join(dir, jobs)
			}
			out, err := exec.Command("sh", script, "test (macos-latest, clang)", jobs, filepath.Join(dir, c.annotations)).CombinedOutput()
			if ran := err == nil; ran != c.run {
				t.Errorf("fallback runs: %v, want %v\n%s", ran, c.run, out)
			}
			if c.run && !strings.Contains(string(out), "never got a runner") {
				t.Errorf("output %q doesn't say why", out)
			}
		})
	}
}
