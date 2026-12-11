package main

import (
	"debug/elf"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vex-language/vex-lang/compiler/adb/adbtest"
)

const deviceTests = "fn main() {}\n\ntest \"adds\" {\n    expect(1 + 1 == 2)\n}\n"

// Writes a project with a test and a data file for the device tests.
func deviceProject(t *testing.T) string {
	dir := t.TempDir()
	writeProject(t, dir, map[string]string{
		"package.toml":      "[package]\nname = \"droid\"\n",
		"main.vx":           deviceTests,
		"testdata/data.txt": "hello\n",
		".git/config":       "hidden\n",
	})
	return dir
}

// Lists the calls to the fake adb that aren't `devices`.
func serialCalls(f *adbtest.Fake) []string {
	var calls []string
	for _, c := range f.Calls() {
		if c != "[devices]" && c != "[version]" {
			calls = append(calls, c)
		}
	}
	return calls
}

func TestTestDeviceChoice(t *testing.T) {
	two := []string{"phone-1\tdevice", "emulator-5554\tdevice"}
	tests := []struct {
		name    string
		devices []string
		args    []string
		env     string
		want    string
	}{
		{"none", []string{}, nil, "", "vex: no Android device is connected; connect one"},
		{"unauthorized", []string{"phone-1\tunauthorized"}, nil, "", "vex: device phone-1 is unauthorized; unlock it"},
		{"offline", []string{"phone-1\toffline"}, nil, "", "vex: device phone-1 is offline; reconnect"},
		{"several", two, nil, "", "vex: more than one Android device is connected; choose one with --serial <serial> or ANDROID_SERIAL:\n  phone-1\tdevice\n  emulator-5554\tdevice\n"},
		{"unknown serial", two, []string{"--serial", "nope"}, "", "vex: no device with serial nope is connected; connected devices:\n  phone-1\tdevice\n"},
		{"unknown ANDROID_SERIAL", two, nil, "nope", "vex: no device with serial nope is connected"},
		{"serial offline", []string{"phone-1\tdevice", "emulator-5554\toffline"}, []string{"--serial", "emulator-5554"}, "", "vex: device emulator-5554 is offline"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			needCC(t)
			f := adbtest.Install(t, adbtest.Config{Devices: tt.devices})
			if tt.name == "none" {
				t.Setenv("FAKE_ADB_DEVICES", "")
			}
			t.Setenv("ANDROID_SERIAL", tt.env)
			args := append([]string{"test", "--target", "android-arm64"}, tt.args...)
			code, out, errOut := runCLI(append(args, deviceProject(t))...)
			if code != exitError || out != "" || !strings.Contains(errOut, tt.want) {
				t.Errorf("code %d, stdout %q, stderr %q", code, out, errOut)
			}
			if calls := serialCalls(f); len(calls) != 0 {
				t.Errorf("calls after choosing failed: %v", calls)
			}
		})
	}
}

func TestTestDeviceFlags(t *testing.T) {
	f := adbtest.Install(t, adbtest.Config{})
	path := writeFile(t, deviceTests)
	tests := []struct {
		args []string
		want string
	}{
		{[]string{"--serial", "x"}, "--serial chooses the Android device the tests run on, with an android-* target"},
		{[]string{"--target", "linux-arm64", "--serial", "x"}, "--serial chooses the Android device the tests run on"},
		{[]string{"--target", "android-arm64", "--update-snapshots"}, "--update-snapshots can't write snapshots back from a device"},
		{[]string{"--target", "android-arm64", "-o", "x"}, "-o builds a test library; add --archive"},
		{[]string{"--target", "android-arm64", "--archive", "--serial", "x"}, "--serial chooses the device the tests run on, which --archive doesn't run them on"},
		{[]string{"--target", "android-arm64", "--min-os", "18.0"}, "--min-os takes an Android API level from 21"},
	}
	for _, tt := range tests {
		code, _, errOut := runCLI(append([]string{"test"}, append(tt.args, path)...)...)
		if code != exitUsage || !strings.Contains(errOut, tt.want) {
			t.Errorf("%v: code %d, stderr %q", tt.args, code, errOut)
		}
	}
	if calls := f.Calls(); len(calls) != 1 || calls[0] != "" {
		t.Errorf("flag errors called adb: %v", calls)
	}
}

// Builds the tests for Android and runs them through the fake adb. The
// fake never runs an Android program, and fails it as a shell that
// can't execute it does; what matters is what was copied where, with which calls,
// and that nothing is left behind.
func TestTestDeviceRun(t *testing.T) {
	// A fake device: its lock stays out of the real lock folder.
	t.Setenv("VEX_DEVICE_LOCK_DIR", t.TempDir())
	needNDK(t)
	f := adbtest.Install(t, adbtest.Config{})
	dir := deviceProject(t)
	t.Setenv("VEX_GC_STRESS", "5")
	code, out, errOut := runCLI("test", "--target", "android-arm64", "--serial", "fake-1", "-filter", "a b'c", "--min-os", "28", dir)
	if code != 126 || out != "" || !strings.Contains(errOut, "Running the tests on fake-1 (android-arm64)\n") {
		t.Fatalf("code %d, stdout %q, stderr %q", code, out, errOut)
	}
	if left := f.Left(); len(left) != 0 {
		t.Errorf("left %v on the device", left)
	}
	exe, err := elf.Open(filepath.Join(f.Pushes, findPush(t, f, "_bin_test")))
	if err != nil {
		t.Fatal(err)
	}
	defer exe.Close()
	if exe.Machine != elf.EM_AARCH64 {
		t.Errorf("machine %v", exe.Machine)
	}
	data := filepath.Join(f.Pushes, findPush(t, f, "_project"))
	if b, err := os.ReadFile(filepath.Join(data, "testdata", "data.txt")); err != nil || string(b) != "hello\n" {
		t.Errorf("data file: %q, %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(data, ".git")); err == nil {
		t.Error("a hidden folder was copied")
	}
	var run string
	for _, c := range f.Calls() {
		if !strings.HasPrefix(c, "[devices]") && c != "[version]" && !strings.HasPrefix(c, "[-s][fake-1]") {
			t.Errorf("a call without -s: %s", c)
		}
		if strings.Contains(c, "bin/test'") && strings.Contains(c, "[shell][-T][env ") {
			run = c
		}
	}
	for _, want := range []string{`'VEX_GC_STRESS=5'`, `'a b'\''c'`, `'30'`, `'0'`, "/project'"} {
		if !strings.Contains(run, want) {
			t.Errorf("the run lacks %s:\n%s", want, run)
		}
	}
}

// Returns the name in the fake's pushes ending in [suffix].
func findPush(t *testing.T, f *adbtest.Fake, suffix string) string {
	t.Helper()
	entries, _ := os.ReadDir(f.Pushes)
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), suffix) {
			return e.Name()
		}
	}
	t.Fatalf("nothing pushed to ...%s", suffix)
	return ""
}

func TestTestDeviceWrongABI(t *testing.T) {
	// A fake device: its lock stays out of the real lock folder.
	t.Setenv("VEX_DEVICE_LOCK_DIR", t.TempDir())
	needNDK(t)
	f := adbtest.Install(t, adbtest.Config{ABIs: "x86_64,x86"})
	code, _, errOut := runCLI("test", "--target", "android-arm64", deviceProject(t))
	if code != exitError || !strings.Contains(errOut, "device fake-1 runs x86_64, x86, not arm64-v8a: android-arm64 programs need the arm64-v8a ABI") {
		t.Errorf("code %d, stderr %q", code, errOut)
	}
	if entries, _ := os.ReadDir(f.Pushes); len(entries) != 0 {
		t.Errorf("pushed %v", entries)
	}
	if left := f.Left(); len(left) != 0 {
		t.Errorf("left %v", left)
	}
}

func TestTestDeviceNoAdb(t *testing.T) {
	adbtest.NoSDK(t)
	t.Setenv("PATH", t.TempDir())
	code, _, errOut := runCLI("test", "--target", "android-arm64", writeFile(t, deviceTests))
	if code != exitError || !strings.Contains(errOut, "vex: adb wasn't found; install the Android SDK Platform-Tools") {
		t.Errorf("code %d, stderr %q", code, errOut)
	}
}
