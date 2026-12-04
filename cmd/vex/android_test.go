package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vex-language/vex-lang/compiler/cc"
)

func TestAndroidBuildErrors(t *testing.T) {
	path := writeFile(t, "fn main() {}\n")
	if code, _, errOut := runCLI("build", path, "--target", "android-arm64", "--shared", "--min-os", "18.0"); code != exitUsage || !strings.Contains(errOut, `--min-os takes an Android API level from 21, such as 26, not "18.0"`) {
		t.Errorf("version: code %d, stderr %q", code, errOut)
	}
	if code, _, errOut := runCLI("build", path, "--target", "android-x64", "--min-os", "19"); code != exitUsage || !strings.Contains(errOut, "from 21") {
		t.Errorf("old level: code %d, stderr %q", code, errOut)
	}
	if code, _, errOut := runCLI("build", path, "--target", "android-arm64", "--reloadable"); code != exitUsage || !strings.Contains(errOut, "use --shared") {
		t.Errorf("reloadable: code %d, stderr %q", code, errOut)
	}
	if code, _, errOut := runCLI("run", "--target", "android-arm64", path); code != exitUsage || !strings.Contains(errOut, "vex run can't run a program for android-arm64") {
		t.Errorf("run: code %d, stderr %q", code, errOut)
	}
	if code, _, errOut := runCLI("build", path, "--target", "android-x86"); code != exitUsage || !strings.Contains(errOut, "android-arm64, android-armv7, android-x64") {
		t.Errorf("x86: code %d, stderr %q", code, errOut)
	}
}

// Skips the test unless the Android NDK is installed.
func needNDK(t *testing.T) {
	t.Helper()
	if ndk := cc.FindNDK(); ndk == "" || cc.NDKClang(ndk) == "" {
		t.Skip("the Android NDK isn't installed")
	}
}

// vex build --target android-* --shared writes lib<name>.so and its
// header, and --archive prints liblog among the libraries to link.
// Without --min-os, the API level is the project's android-min.
func TestAndroidBuild(t *testing.T) {
	needNDK(t)
	dir := t.TempDir()
	writeProject(t, dir, map[string]string{
		"package.toml": "[package]\nname = \"droid\"\n\n[platforms]\nandroid-min = 28\n\n[c.android]\nsources = [\"level.c\"]\nflags = [\"-DWANT=28\"]\n",
		"level.c":      "#if __ANDROID_API__ != WANT\n#error \"built for the wrong API level\"\n#endif\nint droid_ok(void) { return 1; }\n",
		"main.vx":      "extern fn ok() -> int as \"droid_ok\"\n\nexport fn check() -> int => ok()\n\nfn main() {\n    println(\"started\")\n}\n",
	})
	code, out, errOut := runCLI("build", dir, "--target", "android-arm64", "--shared", "-o", dir)
	if code != exitOK || !strings.Contains(out, "Built "+filepath.Join(dir, "libdroid.so")) {
		t.Fatalf("shared: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	if _, err := os.Stat(filepath.Join(dir, "droid.h")); err != nil {
		t.Errorf("no header: %v", err)
	}
	code, out, errOut = runCLI("build", dir, "--target", "android-armv7", "--archive", "-o", dir)
	if code != exitOK || !strings.Contains(out, "-llog") {
		t.Errorf("archive: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	code, _, errOut = runCLI("build", dir, "--target", "android-x64", "--shared", "--min-os", "30", "-o", dir)
	if code != exitError || !strings.Contains(errOut, "built for the wrong API level") {
		t.Errorf("--min-os 30: code %d, stderr %q", code, errOut)
	}
}

// An Android library logs under its package's name, else under the
// output's name without lib and the extension.
func TestLogcatTag(t *testing.T) {
	for _, c := range []struct {
		pkg, out, want string
	}{
		{"vexapp", filepath.Join("build", "libother.so"), "vexapp"},
		{"", filepath.Join("build", "libdemo.so"), "demo"},
		{"", "libdemo.a", "demo"},
		{"", filepath.Join("out", "player.so"), "player"},
		{"", "liblib.so", "lib"},
	} {
		if got := logcatTag(c.pkg, c.out); got != c.want {
			t.Errorf("logcatTag(%q, %q) = %q, want %q", c.pkg, c.out, got, c.want)
		}
	}
}
