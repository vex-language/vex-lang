package tests

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Returns the lines of the job [job] in the workflow [text], up to the
// next job.
func workflowJob(t *testing.T, text, job string) string {
	t.Helper()
	start := strings.Index(text, "\n  "+job+":\n")
	if start < 0 {
		t.Fatalf("no job %s", job)
	}
	rest := text[start+1:]
	end := len(rest)
	for i, line := range strings.SplitAfter(rest, "\n")[1:] {
		if strings.HasPrefix(line, "  ") && !strings.HasPrefix(line, "   ") && strings.HasSuffix(strings.TrimSpace(line), ":") {
			end = len(strings.Join(strings.SplitAfter(rest, "\n")[:i+1], ""))
			break
		}
	}
	return rest[:end]
}

// Returns the run script of the step named [step] in [job], unindented.
func workflowScript(t *testing.T, job, step string) string {
	t.Helper()
	start := strings.Index(job, "- name: "+step+"\n")
	if start < 0 {
		t.Fatalf("no step %q", step)
	}
	lines := strings.Split(job[start:], "\n")
	var script []string
	in := false
	for _, line := range lines[1:] {
		if strings.TrimSpace(line) == "run: |" {
			in = true
			continue
		}
		if !in {
			continue
		}
		if !strings.HasPrefix(line, "          ") && strings.TrimSpace(line) != "" {
			break
		}
		script = append(script, strings.TrimPrefix(line, "          "))
	}
	return strings.Join(script, "\n")
}

// A release candidate tag such as v1.0.0-rc.1 makes a prerelease on GitHub
// and skips the Homebrew and winget jobs, which carry stable versions; a
// plain tag makes a normal release and runs them.
func TestReleaseCandidateTags(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the release scripts run on Linux")
	}
	b, err := os.ReadFile("../.github/workflows/release.yml")
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	for _, job := range []string{"homebrew", "winget"} {
		want := "    if: github.ref_type == 'tag' && !contains(github.ref_name, '-')\n"
		if !strings.Contains(workflowJob(t, text, job), want) {
			t.Errorf("%s job lacks %q", job, want)
		}
	}
	script := workflowScript(t, workflowJob(t, text, "release"), "Attach to the GitHub release")
	bin := t.TempDir()
	log := filepath.Join(bin, "gh.log")
	fake := "#!/bin/sh\necho \"$@\" >> " + log + "\n"
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		tag        string
		prerelease bool
	}{
		{"v1.0.0-rc.1", true},
		{"v1.0.0", false},
		{"v0.3.1", false},
	} {
		os.Remove(log)
		cmd := exec.Command("sh", "-eu", "-c", script)
		cmd.Dir = t.TempDir()
		os.Mkdir(filepath.Join(cmd.Dir, "dist"), 0o755)
		os.WriteFile(filepath.Join(cmd.Dir, "dist", "SHA256SUMS"), nil, 0o644)
		cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "GITHUB_REF_NAME="+c.tag, "GITHUB_REPOSITORY=vex-language/vex-lang")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", c.tag, err, out)
		}
		got, _ := os.ReadFile(log)
		if strings.Contains(string(got), "--prerelease") != c.prerelease || !strings.HasPrefix(string(got), "release create "+c.tag+" ") {
			t.Errorf("%s: gh ran %q, want a prerelease: %v", c.tag, got, c.prerelease)
		}
	}
}
