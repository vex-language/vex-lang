package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Puts an xcrun first on PATH that lists one shut down device, "mine", has
// one iOS runtime and records its arguments in the returned file.
func fakeXcrun(t *testing.T) (log string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake xcrun is a shell script")
	}
	dir := t.TempDir()
	log = filepath.Join(dir, "log")
	script := `#!/bin/sh
echo "$@" >> '` + log + `'
[ "$2" = "$FAKE_XCRUN_FAIL" ] && exit 1
case "$*" in
"simctl list devices --json") echo '{"devices":{"iOS-18-4":[{"name":"mine","udid":"U1","state":"Shutdown"}]}}' ;;
"simctl list runtimes --json") echo '{"runtimes":[{"identifier":"com.apple.CoreSimulator.SimRuntime.iOS-18-4","platform":"iOS","isAvailable":true}]}' ;;
"simctl create "*) echo 00000000-0000-0000-0000-000000000000 ;;
esac
`
	fake := filepath.Join(dir, "xcrun")
	if err := os.WriteFile(fake, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if found, err := exec.LookPath("xcrun"); err != nil || found != fake {
		t.Fatalf("xcrun is %q, %v; want the fake", found, err)
	}
	return log
}

func TestSimulatorIsNotCreated(t *testing.T) {
	log := fakeXcrun(t)
	t.Setenv("VEX_TEST_SIMULATOR", "")
	skipped := false
	t.Run("needs a simulator", func(t *testing.T) {
		defer func() { skipped = t.Skipped() }()
		bootedSimulator(t)
	})
	if !skipped {
		t.Error("the test ran without $VEX_TEST_SIMULATOR")
	}
	if calls, _ := os.ReadFile(log); len(calls) != 0 {
		t.Errorf("xcrun was called:\n%s", calls)
	}
}

func TestNamedSimulatorIsUsed(t *testing.T) {
	log := fakeXcrun(t)
	t.Setenv("VEX_TEST_SIMULATOR", "mine")
	if udid := bootedSimulator(t); udid != "U1" {
		t.Errorf("udid %q, want U1", udid)
	}
	calls, _ := os.ReadFile(log)
	if want := "simctl list devices --json\nsimctl bootstatus U1 -b\n"; string(calls) != want {
		t.Errorf("xcrun calls:\n%s\nwant:\n%s", calls, want)
	}
}

// A simulator the run was given must work: failing to list or boot it fails
// the test, in a copy of this test binary, rather than skipping it.
func TestNamedSimulatorFailures(t *testing.T) {
	if os.Getenv("FAKE_XCRUN_FAIL") != "" {
		bootedSimulator(t)
		return
	}
	fakeXcrun(t)
	for _, c := range []struct{ call, want string }{
		{"list", "simctl can't list simulators"},
		{"bootstatus", "booting simulator mine"},
	} {
		cmd := exec.Command(os.Args[0], "-test.run=^TestNamedSimulatorFailures$", "-test.v")
		cmd.Env = append(os.Environ(), "VEX_TEST_SIMULATOR=mine", "FAKE_XCRUN_FAIL="+c.call)
		out, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(out), "--- FAIL") || !strings.Contains(string(out), c.want) {
			t.Errorf("%s fails: %v\n%s", c.call, err, out)
		}
	}
}

func TestChooseSimulator(t *testing.T) {
	list := []byte(`{"devices":{
"com.apple.CoreSimulator.SimRuntime.iOS-18-4":[
 {"name":"mine","udid":"OLD","state":"Booted"},
 {"name":"twice","udid":"A","state":"Shutdown"}],
"com.apple.CoreSimulator.SimRuntime.iOS-26-0":[
 {"name":"mine","udid":"NEW","state":"Shutdown"},
 {"name":"twice","udid":"B","state":"Shutdown"}]}}`)
	for _, c := range []struct {
		want, udid string
		booted     bool
	}{
		{"mine", "OLD", true},
		{"twice", "B", false},
		{"NEW", "NEW", false},
		{"OLD", "OLD", true},
	} {
		udid, booted, err := chooseSimulator(c.want, list)
		if err != nil || udid != c.udid || booted != c.booted {
			t.Errorf("chooseSimulator(%q) = %q, %v, %v; want %q, %v", c.want, udid, booted, err, c.udid, c.booted)
		}
	}
	if _, _, err := chooseSimulator("gone", list); err == nil || !strings.Contains(err.Error(), `$VEX_TEST_SIMULATOR is "gone", which names no simulator`) {
		t.Errorf("missing device: %v", err)
	}
	if _, _, err := chooseSimulator("mine", []byte("no")); err == nil {
		t.Error("bad list: no error")
	}
}
