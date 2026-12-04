package main

import (
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/vex-language/vex-lang/compiler/modules"
)

// The libraries vex:crypto links on this system.
func cryptoLinkArgs() string {
	switch modules.Host().OS {
	case "macos", "ios":
		return "-framework Security"
	case "windows":
		return "-lbcrypt"
	}
	return "-lcrypto"
}

// Returns the libraries the macOS program [exe] loads, or "" elsewhere.
func loadedLibraries(t *testing.T, exe string) string {
	t.Helper()
	if runtime.GOOS != "darwin" {
		return ""
	}
	out, err := exec.Command("otool", "-L", exe).Output()
	if err != nil {
		t.Skipf("otool: %v", err)
	}
	return string(out)
}

// A module used only under `if os.isDebug` brings none of its C into a
// release build, whose `os.isDebug` is false, while a debug build has it.
func TestDeadBranchModuleC(t *testing.T) {
	needCC(t)
	useCache(t)
	t.Setenv("VEX_BUILD_CACHE", filepath.Join(t.TempDir(), "build"))
	dir := t.TempDir()
	writeProject(t, dir, map[string]string{
		"app.vx": "import \"vex:crypto\"\nimport \"vex:os\"\n\nfn main() {\n    println(\"hi\")\n" +
			"    if os.isDebug {\n        println(crypto.sha256(\"abc\".toBytes()).toHex())\n    }\n}\n",
		"used.vx": "import \"vex:crypto\"\n\nfn main() {\n    println(crypto.sha256(\"abc\".toBytes()).toHex())\n}\n",
	})
	sum := "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad\n"
	app := filepath.Join(dir, "app.vx")
	exe := filepath.Join(dir, "release")
	if code, _, errOut := runCLI("build", app, "-o", exe); code != exitOK {
		t.Fatalf("release build: %s", errOut)
	}
	if out, err := exec.Command(modules.Host().Executable(exe)).Output(); err != nil || string(out) != "hi\n" {
		t.Fatalf("release run: %v %q", err, out)
	}
	if libs := loadedLibraries(t, exe); strings.Contains(libs, "CryptoKit") || strings.Contains(libs, "Security") || strings.Contains(libs, "swift") {
		t.Errorf("the release build links vex:crypto's libraries:\n%s", libs)
	}
	debug := filepath.Join(dir, "debug")
	if code, _, errOut := runCLI("build", "--debug", app, "-o", debug); code != exitOK {
		t.Fatalf("debug build: %s", errOut)
	}
	if out, err := exec.Command(modules.Host().Executable(debug)).Output(); err != nil || string(out) != "hi\n"+sum {
		t.Fatalf("debug run: %v %q", err, out)
	}
	if libs := loadedLibraries(t, debug); runtime.GOOS == "darwin" && !strings.Contains(libs, "CryptoKit") {
		t.Errorf("the debug build doesn't link CryptoKit:\n%s", libs)
	}
	used := filepath.Join(dir, "used")
	if code, _, errOut := runCLI("build", filepath.Join(dir, "used.vx"), "-o", used); code != exitOK {
		t.Fatalf("build using crypto: %s", errOut)
	}
	if out, err := exec.Command(modules.Host().Executable(used)).Output(); err != nil || string(out) != sum {
		t.Fatalf("run using crypto: %v %q", err, out)
	}
	if runtime.GOOS == "windows" {
		return
	}
	// The libraries a host app is told to link shrink too.
	code, out, errOut := runCLI("build", "--archive", app, "-o", filepath.Join(dir, "libapp.a"))
	if code != exitOK || !strings.Contains(out, "Link it with:") || strings.Contains(out, cryptoLinkArgs()) {
		t.Errorf("release archive: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	code, out, errOut = runCLI("build", "--archive", filepath.Join(dir, "used.vx"), "-o", filepath.Join(dir, "libused.a"))
	if code != exitOK || !strings.Contains(out, cryptoLinkArgs()) {
		t.Errorf("archive using crypto: code %d, stdout %q, stderr %q", code, out, errOut)
	}
}

// A package whose C is called only under `if os.isDebug` isn't compiled
// or linked into a release build: its source compiles only in a debug
// build and its library doesn't exist.
func TestDeadBranchPackageC(t *testing.T) {
	needCC(t)
	useCache(t)
	t.Setenv("VEX_BUILD_CACHE", filepath.Join(t.TempDir(), "build"))
	base := t.TempDir()
	writeProject(t, base, map[string]string{
		"dbg/package.toml": "[package]\nname = \"dbg\"\nversion = \"0.1.0\"\n\n[c]\nsources = [\"dbg.c\"]\nlibs = [\"vexabsent\"]\n",
		"dbg/dbg.c":        "#ifndef VEX_DEBUG\n#error \"compiled in a release build\"\n#endif\n#include <stdint.h>\nint64_t dbg_value(void) { return 42; }\n",
		"dbg/dbg.vx":       "extern fn dbg_value() -> int\n\npub fn value() -> int => dbg_value()\n",
		"app/package.toml": "[package]\nname = \"app\"\nversion = \"0.1.0\"\n\n[dependencies]\ndbg = { path = \"../dbg\" }\n",
		"app/main.vx": "import \"package:dbg\"\nimport \"vex:os\"\n\nfn main() {\n    if os.isDebug {\n        println(dbg.value())\n    }\n" +
			"    println(\"ok\")\n}\n",
	})
	app := filepath.Join(base, "app")
	exe := filepath.Join(base, "release")
	if code, _, errOut := runCLI("build", app, "-o", exe); code != exitOK {
		t.Fatalf("release build: %s", errOut)
	}
	if out, err := exec.Command(modules.Host().Executable(exe)).Output(); err != nil || string(out) != "ok\n" {
		t.Fatalf("release run: %v %q", err, out)
	}
	if runtime.GOOS != "windows" {
		code, out, errOut := runCLI("build", "--archive", app, "-o", filepath.Join(base, "libapp.a"))
		if code != exitOK || strings.Contains(out, "vexabsent") {
			t.Errorf("release archive: code %d, stdout %q, stderr %q", code, out, errOut)
		}
	}
	// A debug build compiles the C and links the library, which is
	// missing.
	code, _, errOut := runCLI("build", "--debug", app, "-o", filepath.Join(base, "debug"))
	if code != exitError || !strings.Contains(errOut, "vexabsent") || strings.Contains(errOut, "compiled in a release build") {
		t.Errorf("debug build: code %d, stderr %q", code, errOut)
	}
}
