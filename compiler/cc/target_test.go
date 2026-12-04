package cc

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestParseTarget(t *testing.T) {
	for _, want := range Targets {
		if got, err := ParseTarget(want.String()); err != nil || got != want {
			t.Errorf("ParseTarget(%q) = %v, %v", want, got, err)
		}
	}
	if _, err := ParseTarget("plan9-x64"); err == nil || !strings.Contains(err.Error(), `unknown target "plan9-x64"; use linux-x64, linux-arm64, linux-armv7`) {
		t.Errorf("unknown: got %v", err)
	}
}

func TestTargetNames(t *testing.T) {
	arm := Target{OS: "linux", Arch: "arm64"}
	if got := arm.SysrootVar(); got != "VEX_SYSROOT_LINUX_ARM64" {
		t.Errorf("SysrootVar() = %q", got)
	}
	if got := arm.triple(); got != "aarch64-unknown-linux-musl" {
		t.Errorf("triple() = %q", got)
	}
	armv7 := Target{OS: "linux", Arch: "armv7"}
	if got := armv7.SysrootVar(); got != "VEX_SYSROOT_LINUX_ARMV7" {
		t.Errorf("SysrootVar() = %q", got)
	}
	if got := armv7.triple(); got != "armv7-unknown-linux-musleabihf" {
		t.Errorf("triple() = %q", got)
	}
	win := Target{OS: "windows", Arch: "x64"}
	if got := win.Executable("app"); got != "app.exe" {
		t.Errorf("Executable(app) for Windows = %q", got)
	}
	if got := arm.Executable("app.exe"); got != "app.exe" {
		t.Errorf("Executable(app.exe) for Linux = %q", got)
	}
}

func TestHostNeedsNoCrossArgs(t *testing.T) {
	args, err := crossFor([]string{"clang"}, Host(), "", "")
	if err != nil || args.front != nil || args.back != nil {
		t.Errorf("crossFor(host) = %+v, %v", args, err)
	}
}

func TestMacTargetsNeedAMac(t *testing.T) {
	other := Target{OS: "macos", Arch: "x64"}
	if Host() == other {
		other.Arch = "arm64"
	}
	args, err := crossFor([]string{"clang"}, other, "", "")
	if Host().OS == "macos" {
		if err != nil || strings.Join(args.front, " ") != "-arch "+other.cpu() {
			t.Errorf("crossFor(%s) = %+v, %v", other, args, err)
		}
	} else if err == nil || !strings.Contains(err.Error(), "needs a Mac") {
		t.Errorf("crossFor(%s) = %v", other, err)
	}
}

// Makes a musl sysroot with compiler-rt's builtins where Alpine's package
// puts them, and returns its folder and the builtins.
func fakeSysroot(t *testing.T) (dir, builtins string) {
	dir = t.TempDir()
	builtins = filepath.Join(dir, "usr", "lib", "llvm22", "lib", "clang", "22", "lib", "linux", "libclang_rt.builtins-aarch64.a")
	for _, f := range []string{"usr/lib/crt1.o", "usr/lib/crti.o", "usr/lib/crtn.o", "usr/lib/libc.a"} {
		path := filepath.Join(dir, filepath.FromSlash(f))
		os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	os.MkdirAll(filepath.Dir(builtins), 0o755)
	if err := os.WriteFile(builtins, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir, builtins
}

func TestLinuxCrossArgs(t *testing.T) {
	arm := Target{OS: "linux", Arch: "arm64"}
	if Host() == arm {
		arm = Target{OS: "linux", Arch: "x64"}
	}
	// A compiler that can't be run has no builtins of its own.
	missing := []string{filepath.Join(t.TempDir(), "no-clang")}
	vex, _ := fakeSDK(t)
	runningAs(t, vex)
	t.Setenv(arm.SysrootVar(), "")
	if _, err := crossFor(missing, arm, "", ""); err == nil || !strings.Contains(err.Error(), "--sysroot or $"+arm.SysrootVar()) {
		t.Errorf("no sysroot: got %v", err)
	}
	if _, err := crossFor(missing, arm, t.TempDir(), ""); err == nil || !strings.Contains(err.Error(), "has no musl C library") {
		t.Errorf("empty sysroot: got %v", err)
	}

	dir, builtins := fakeSysroot(t)
	if arm.Arch == "x64" {
		os.Remove(builtins)
		builtins = filepath.Join(dir, "usr", "lib", "libgcc.a")
		os.WriteFile(builtins, nil, 0o644)
	}
	t.Setenv(arm.SysrootVar(), dir)
	args, err := crossFor(missing, arm, "", "")
	if err != nil {
		t.Fatal(err)
	}
	lib := filepath.Join(dir, "usr", "lib")
	for _, want := range []string{"--target=" + arm.triple(), "--sysroot=" + dir, "-static", "-nostdlib", filepath.Join(lib, "crt1.o")} {
		if !slices.Contains(args.front, want) {
			t.Errorf("front %q lacks %q", args.front, want)
		}
	}
	if want := []string{"-Wl,--start-group", "-lc", builtins, "-Wl,--end-group", filepath.Join(lib, "crtn.o")}; !slices.Equal(args.back, want) {
		t.Errorf("back = %q, want %q", args.back, want)
	}

	os.Remove(builtins)
	if _, err := crossFor(missing, arm, dir, ""); err == nil || !strings.Contains(err.Error(), "no compiler-rt builtins") {
		t.Errorf("no builtins: got %v", err)
	}
}

func TestFindsBundledSysroot(t *testing.T) {
	arm := Target{OS: "linux", Arch: "arm64"}
	if Host() == arm {
		arm = Target{OS: "linux", Arch: "x64"}
	}
	vex, clang := fakeSDK(t)
	runningAs(t, vex)
	t.Setenv(arm.SysrootVar(), "")
	if got := BundledSysroot(vex, arm); got != "" {
		t.Errorf("BundledSysroot() = %q before the sysroot exists", got)
	}
	dir := filepath.Join(filepath.Dir(filepath.Dir(clang)), "sysroots", arm.String())
	for _, f := range []string{"usr/lib/crt1.o", "usr/lib/crti.o", "usr/lib/crtn.o", "usr/lib/libc.a", "usr/lib/libclang_rt.builtins.a"} {
		path := filepath.Join(dir, filepath.FromSlash(f))
		os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if got := BundledSysroot(vex, arm); got != dir {
		t.Errorf("BundledSysroot() = %q, want %q", got, dir)
	}
	missing := []string{filepath.Join(t.TempDir(), "no-clang")}
	args, err := crossFor(missing, arm, "", "")
	if err != nil || !slices.Contains(args.front, "--sysroot="+dir) || !slices.Contains(args.back, filepath.Join(dir, "usr", "lib", "libclang_rt.builtins.a")) {
		t.Errorf("crossFor(%s) = %+v, %v", arm, args, err)
	}
	other, _ := fakeSysroot(t)
	os.WriteFile(filepath.Join(other, "usr", "lib", "libclang_rt.builtins.a"), nil, 0o644)
	t.Setenv(arm.SysrootVar(), other)
	if args, err := crossFor(missing, arm, "", ""); err != nil || !slices.Contains(args.front, "--sysroot="+other) {
		t.Errorf("$%s doesn't override the bundled sysroot: %+v, %v", arm.SysrootVar(), args, err)
	}
}

// Finds the builtins of 32-bit ARM where Alpine's compiler-rt package
// puts them, named for the hard-float ABI.
func TestArmv7CrossArgs(t *testing.T) {
	armv7 := Target{OS: "linux", Arch: "armv7"}
	dir, aarch64 := fakeSysroot(t)
	builtins := filepath.Join(filepath.Dir(aarch64), "libclang_rt.builtins-armhf.a")
	os.Rename(aarch64, builtins)
	missing := []string{filepath.Join(t.TempDir(), "no-clang")}
	args, err := crossFor(missing, armv7, dir, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"--target=armv7-unknown-linux-musleabihf", "-mfpu=vfpv3-d16"} {
		if !slices.Contains(args.front, want) {
			t.Errorf("front %q lacks %q", args.front, want)
		}
	}
	if !slices.Contains(args.back, builtins) {
		t.Errorf("back %q lacks %q", args.back, builtins)
	}
}

func TestCrossBuildsRejectSanitizers(t *testing.T) {
	if _, err := Command(); err != nil {
		t.Skip(err)
	}
	dir, _ := fakeSysroot(t)
	err := CompileWith("int main(void) { return 0; }", filepath.Join(t.TempDir(), "out"), Options{
		Target: Target{OS: "linux", Arch: "arm64"}, Sysroot: dir, Sanitize: []string{"address"},
	})
	if err == nil || !strings.Contains(err.Error(), "sanitizers can't be built") {
		t.Errorf("got %v", err)
	}
}

func TestCrossFailure(t *testing.T) {
	arm := Target{OS: "linux", Arch: "arm64"}
	linux := crossArgs{sysroot: "/sr"}
	tests := []struct {
		target Target
		output string
		want   string
	}{
		{arm, "gcc: error: unrecognized command-line option '--target=aarch64-unknown-linux-musl'", "needs clang"},
		{arm, "clang: error: invalid linker name in argument '-fuse-ld=lld'", "needs the lld linker"},
		{arm, "ld.lld: error: unable to find library -lcrypto", "static libcrypto for linux-arm64 in the sysroot /sr"},
		{Target{OS: "windows", Arch: "x64"}, "fatal error: 'ctype.h' file not found", "the clang of LLVM-MinGW"},
		{arm, "ld.lld: error: undefined symbol: vx_missing", ""},
	}
	for _, tt := range tests {
		if got := crossFailure(tt.target, linux, tt.output); tt.want == "" && got != "" || !strings.Contains(got, tt.want) {
			t.Errorf("crossFailure(%q) = %q, want %q", tt.output, got, tt.want)
		}
	}
}

// A Windows build from another system whose compiler lacks MinGW's
// headers stops with what to install, before compiling anything.
func TestWindowsNeedsMinGWHeaders(t *testing.T) {
	if Host().OS == "windows" {
		t.Skip("builds for the host")
	}
	clang, err := exec.LookPath("clang")
	if err != nil {
		t.Skip("clang isn't installed")
	}
	win := Target{OS: "windows", Arch: "x64"}
	sysroot := t.TempDir()
	_, err = crossFor([]string{clang}, win, sysroot, "")
	if err == nil || !strings.Contains(err.Error(), "LLVM-MinGW") || strings.Contains(err.Error(), "ctype.h") {
		t.Errorf("without headers: %v", err)
	}
	include := filepath.Join(sysroot, win.triple(), "include")
	mkdirs(t, sysroot, win.triple()+"/include")
	if err := os.WriteFile(filepath.Join(include, "ctype.h"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	args, err := crossFor([]string{clang}, win, sysroot, "")
	if err != nil || !slices.Contains(args.front, "--sysroot="+sysroot) {
		t.Errorf("with headers: %v, %v", args.front, err)
	}
	err = CompileWith("int main(void) { return 0; }", filepath.Join(t.TempDir(), "app.exe"), Options{Target: win, Sysroot: t.TempDir()})
	if err == nil || strings.Contains(err.Error(), "file not found") {
		t.Errorf("CompileWith: %v", err)
	}
}

func TestIOSTargets(t *testing.T) {
	cases := []struct{ name, triple, sdk string }{
		{"ios-arm64", "arm64-apple-ios18.0", "iphoneos"},
		{"ios-sim-arm64", "arm64-apple-ios18.0-simulator", "iphonesimulator"},
		{"ios-sim-x64", "x86_64-apple-ios18.0-simulator", "iphonesimulator"},
	}
	for _, c := range cases {
		target, err := ParseTarget(c.name)
		if err != nil || target.OS != "ios" || !target.Apple() {
			t.Fatalf("ParseTarget(%q) = %v, %v", c.name, target, err)
		}
		if got := target.appleTriple(DefaultIOSMinOS); got != c.triple {
			t.Errorf("%s: appleTriple = %q, want %q", c.name, got, c.triple)
		}
		if got := target.sdkName(); got != c.sdk {
			t.Errorf("%s: sdkName = %q, want %q", c.name, got, c.sdk)
		}
	}
	for _, v := range []string{"18", "18.0", "17.4.1"} {
		if err := ParseMinOS(v); err != nil {
			t.Errorf("ParseMinOS(%q) = %v", v, err)
		}
	}
	for _, v := range []string{"", "v18", "18.", "18.0.0.0", "eighteen"} {
		if err := ParseMinOS(v); err == nil {
			t.Errorf("ParseMinOS(%q) succeeded", v)
		}
	}
}

func TestIOSCrossArgs(t *testing.T) {
	sim := Target{OS: "ios", Arch: "arm64", Simulator: true}
	args, err := crossFor([]string{"clang"}, sim, "", "17.0")
	if Host().OS != "macos" {
		if err == nil || !strings.Contains(err.Error(), "needs a Mac") {
			t.Errorf("crossFor(%s) = %v", sim, err)
		}
		return
	}
	if err != nil {
		t.Skip(err)
	}
	if got := strings.Join(args.front[:3], " "); got != "-target arm64-apple-ios17.0-simulator -isysroot" || !strings.Contains(args.front[3], "iPhoneSimulator") {
		t.Errorf("crossFor(%s) = %q", sim, args.front)
	}
	mac := Host()
	if args, err := crossFor([]string{"clang"}, mac, "", "14.0"); err != nil || !slices.Contains(args.front, "-mmacosx-version-min=14.0") {
		t.Errorf("crossFor(%s, 14.0) = %+v, %v", mac, args, err)
	}
}
