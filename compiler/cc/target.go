package cc

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
)

// A system to build programs for, such as linux-arm64.
type Target struct {
	// The operating system: macos, linux, windows, ios or android.
	OS string

	// The processor architecture: arm64, x64, armv7, 32-bit ARM with
	// hardware floating point, or armv6m, the Cortex-M0+ of
	// microcontrollers.
	Arch string

	// The board of a microcontroller, which has no operating system ("none"
	// above), such as rp2040; empty for other targets.
	Board string

	// Whether the target is the iOS Simulator rather than a device.
	Simulator bool
}

// The targets `--target` accepts. The microcontroller ones are an
// experiment: mps2-an385 is the board QEMU emulates for tests.
var Targets = []Target{
	{OS: "linux", Arch: "x64"}, {OS: "linux", Arch: "arm64"}, {OS: "linux", Arch: "armv7"},
	{OS: "macos", Arch: "arm64"}, {OS: "macos", Arch: "x64"}, {OS: "windows", Arch: "x64"},
	{OS: "none", Arch: "armv6m", Board: "rp2040"}, {OS: "none", Arch: "armv6m", Board: "mps2-an385"},
	{OS: "ios", Arch: "arm64"}, {OS: "ios", Arch: "arm64", Simulator: true}, {OS: "ios", Arch: "x64", Simulator: true},
	{OS: "android", Arch: "arm64"}, {OS: "android", Arch: "armv7"}, {OS: "android", Arch: "x64"},
}

// The iOS version programs are built for when `--min-os` names none.
const DefaultIOSMinOS = "18.0"

var minOSPattern = regexp.MustCompile(`^[0-9]+(\.[0-9]+){0,2}$`)

// Returns an error unless [version] is an OS version such as 18.0 or
// 15.4.1. Android targets take an API level, checked by
// [ParseAndroidAPI].
func ParseMinOS(version string) error {
	if !minOSPattern.MatchString(version) {
		return fmt.Errorf("--min-os takes a version such as 18.0, not %q", version)
	}
	return nil
}

// Returns the system vex runs on.
func Host() Target {
	t := Target{OS: "linux", Arch: "x64"}
	switch runtime.GOOS {
	case "darwin":
		t.OS = "macos"
	case "windows":
		t.OS = "windows"
	}
	switch runtime.GOARCH {
	case "arm64":
		t.Arch = "arm64"
	case "arm":
		t.Arch = "armv7"
	}
	return t
}

// Returns the target named [name], such as "linux-arm64", or an error
// listing the ones that can be used.
func ParseTarget(name string) (Target, error) {
	for _, t := range Targets {
		if t.String() == name {
			return t, nil
		}
	}
	names := make([]string, len(Targets))
	for i, t := range Targets {
		names[i] = t.String()
	}
	return Target{}, fmt.Errorf("unknown target %q; use %s", name, strings.Join(names, ", "))
}

// Returns the name of [t], such as "linux-arm64", or its board.
func (t Target) String() string {
	if t.Board != "" {
		return t.Board
	}
	if t.Simulator {
		return t.OS + "-sim-" + t.Arch
	}
	return t.OS + "-" + t.Arch
}

// Reports whether [t] is one of Apple's systems, built with Xcode's SDKs.
func (t Target) Apple() bool { return t.OS == "macos" || t.OS == "ios" }

// Returns the name xcrun gives the SDK of [t], such as iphonesimulator.
func (t Target) sdkName() string {
	switch {
	case t.OS == "macos":
		return "macosx"
	case t.Simulator:
		return "iphonesimulator"
	}
	return "iphoneos"
}

// Returns the folder of the Xcode SDK for [t], found with xcrun.
func sdkPath(t Target) (string, error) {
	out, err := exec.Command("xcrun", "--sdk", t.sdkName(), "--show-sdk-path").Output()
	path := strings.TrimSpace(string(out))
	if err != nil || path == "" {
		return "", fmt.Errorf("building for %s needs Xcode with its %s SDK; install Xcode and select it with xcode-select -s", t, t.sdkName())
	}
	return path, nil
}

// Returns the file name of the program [name] built for [t]: for Windows
// it ends in .exe and for a microcontroller in .elf, which is added when
// missing.
func (t Target) Executable(name string) string {
	if t.OS == "windows" && !strings.EqualFold(filepath.Ext(name), ".exe") {
		return name + ".exe"
	}
	if t.Freestanding() && !strings.EqualFold(filepath.Ext(name), ".elf") {
		return name + ".elf"
	}
	return name
}

// Returns the environment variable that names the sysroot for [t], such
// as `VEX_SYSROOT_LINUX_ARM64`, or `VEX_SYSROOT_ARMV6M` for every board
// with that processor.
func (t Target) SysrootVar() string {
	if t.Freestanding() {
		return "VEX_SYSROOT_" + strings.ToUpper(t.Arch)
	}
	return "VEX_SYSROOT_" + strings.ToUpper(t.OS+"_"+t.Arch)
}

// Returns the processor name clang uses for [t].
func (t Target) cpu() string {
	switch t.Arch {
	case "armv7":
		return "armv7"
	case "arm64":
		if t.OS == "linux" || t.OS == "android" {
			return "aarch64"
		}
		return "arm64"
	}
	return "x86_64"
}

// Returns the processor name in the file name of compiler-rt's builtins
// for [t], such as libclang_rt.builtins-armhf.a.
func (t Target) builtinsCPU() string {
	if t.Arch == "armv7" {
		return "armhf"
	}
	return t.cpu()
}

// Returns the target triple clang uses for [t].
func (t Target) triple() string {
	switch t.OS {
	case "none":
		return "thumbv6m-none-eabi"
	case "linux":
		if t.Arch == "armv7" {
			return "armv7-unknown-linux-musleabihf"
		}
		return t.cpu() + "-unknown-linux-musl"
	case "windows":
		return t.cpu() + "-w64-mingw32"
	case "ios":
		return t.cpu() + "-apple-ios"
	case "android":
		return t.androidTriple(DefaultAndroidMinOS)
	}
	return t.cpu() + "-apple-macos"
}

// Returns the target triple of the Apple target [t] with the deployment
// target [minOS], such as arm64-apple-ios18.0-simulator.
func (t Target) appleTriple(minOS string) string {
	out := t.triple() + minOS
	if t.Simulator {
		out += "-simulator"
	}
	return out
}

// The arguments that make [command] build for a target other than the
// host: [front] goes before the sources and [back] after the libraries.
type crossArgs struct {
	front, back []string

	// The sysroot of a Linux target, for messages.
	sysroot string
}

// Returns the arguments that make the C compiler [command] build for
// [t] instead of the host, with the Linux sysroot [sysroot] when it isn't
// empty and the deployment target [minOS] of an Apple system when it
// isn't empty. A build for the host needs none, unless a sysroot or a
// deployment target is given.
func crossFor(command []string, t Target, sysroot, minOS string) (crossArgs, error) {
	host := Host()
	if t == host && sysroot == "" && minOS == "" {
		return crossArgs{}, nil
	}
	if t.Apple() && host.OS != "macos" {
		return crossArgs{}, fmt.Errorf("building for %s needs a Mac: Apple's SDK and linker can't be used on other systems", t)
	}
	switch t.OS {
	case "linux":
		return linuxArgs(command, t, sysroot)
	case "android":
		return androidArgs(t, minOS, sysroot), nil
	case "macos":
		args := crossArgs{front: []string{"-arch", t.cpu()}}
		if minOS != "" {
			args.front = append(args.front, "-mmacosx-version-min="+minOS)
		}
		return args, nil
	case "ios":
		sdk, err := sdkPath(t)
		if err != nil {
			return crossArgs{}, err
		}
		if minOS == "" {
			minOS = DefaultIOSMinOS
		}
		return crossArgs{front: []string{"-target", t.appleTriple(minOS), "-isysroot", sdk}}, nil
	}
	if sysroot == "" {
		sysroot = os.Getenv(t.SysrootVar())
	}
	args := crossArgs{front: []string{"--target=" + t.triple()}}
	if sysroot != "" {
		args.front = append(args.front, "--sysroot="+sysroot)
	}
	if t.OS == "windows" {
		if err := checkCrossHeaders(command, t, args); err != nil {
			return crossArgs{}, err
		}
	}
	return args, nil
}

// Returns an error telling what to install when the C compiler [command]
// with [args] can't find the C library's headers for [t], so a build
// stops before compiling anything. Other failures are left to the build.
func checkCrossHeaders(command []string, t Target, args crossArgs) error {
	probe := slices.Concat(command[1:], args.front, []string{"-E", "-x", "c", "-o", os.DevNull, "-"})
	cmd := exec.Command(command[0], probe...)
	cmd.Stdin = strings.NewReader("#include <ctype.h>\n")
	out, err := cmd.CombinedOutput()
	if err == nil {
		return nil
	}
	if msg := crossFailure(t, args, string(out)); msg != "" {
		return errors.New(msg)
	}
	return nil
}

// Returns the arguments of a static build for Linux target [t] with musl
// from [sysroot], else from the sysroot named by the target's environment
// variable, else from the one bundled with the SDK. The startup files, the C library and compiler-rt's builtins
// are named here rather than left to clang, which looks for the builtins
// only among its own files, where few installations have them for other
// systems.
func linuxArgs(command []string, t Target, sysroot string) (crossArgs, error) {
	if sysroot == "" {
		sysroot = os.Getenv(t.SysrootVar())
	}
	if exe, err := executable(); sysroot == "" && err == nil {
		sysroot = BundledSysroot(exe, t)
	}
	if sysroot == "" {
		return crossArgs{}, fmt.Errorf("building for %s needs a sysroot with musl's headers and static libraries for it; name its folder with --sysroot or $%s (see vex help build)", t, t.SysrootVar())
	}
	if abs, err := filepath.Abs(sysroot); err == nil {
		sysroot = abs
	}
	var lib string
	for _, dir := range []string{"usr/lib", "lib"} {
		if _, err := os.Stat(filepath.Join(sysroot, dir, "crt1.o")); err == nil {
			lib = filepath.Join(sysroot, dir)
			break
		}
	}
	if lib == "" {
		return crossArgs{}, fmt.Errorf("the sysroot %s has no musl C library: usr/lib/crt1.o is missing", sysroot)
	}
	builtins := findBuiltins(command, t, sysroot)
	if builtins == "" {
		return crossArgs{}, fmt.Errorf("no compiler-rt builtins for %s: put libclang_rt.builtins.a in %s", t, filepath.Join(sysroot, "usr", "lib"))
	}
	args := crossArgs{sysroot: sysroot}
	args.front = []string{"--target=" + t.triple(), "--sysroot=" + sysroot, "-static", "-fuse-ld=lld", "-nostdlib"}
	switch t.Arch {
	case "arm64":
		// Atomics inline, so they don't call helpers some builtins lack.
		args.front = append(args.front, "-mno-outline-atomics")
	case "armv7":
		// The floating point unit every hard-float board has, as Alpine and
		// Debian assume, rather than NEON, which some lack.
		args.front = append(args.front, "-mfpu=vfpv3-d16")
	}
	args.front = append(args.front, filepath.Join(lib, "crt1.o"), filepath.Join(lib, "crti.o"))
	args.back = []string{"-Wl,--start-group", "-lc", builtins, "-Wl,--end-group", filepath.Join(lib, "crtn.o")}
	return args, nil
}

// Returns the path of compiler-rt's builtins for [t]: the compiler's own,
// else one in [sysroot], in the folders where musl, Alpine and Debian keep
// it, or GCC's libgcc, which stands in for it. Returns "" when there is
// none.
func findBuiltins(command []string, t Target, sysroot string) string {
	args := append(command[1:len(command):len(command)], "--target="+t.triple(), "--rtlib=compiler-rt", "-print-libgcc-file-name")
	if out, err := exec.Command(command[0], args...).Output(); err == nil {
		if path := strings.TrimSpace(string(out)); filepath.IsAbs(path) {
			if info, err := os.Stat(path); err == nil && !info.IsDir() {
				return path
			}
		}
	}
	patterns := []string{
		"usr/lib/libclang_rt.builtins.a",
		"usr/lib/libclang_rt.builtins-" + t.builtinsCPU() + ".a",
		"lib/libclang_rt.builtins.a",
		"lib/libclang_rt.builtins-" + t.builtinsCPU() + ".a",
		"usr/lib/llvm*/lib/clang/*/lib/*/libclang_rt.builtins-" + t.builtinsCPU() + ".a",
		"usr/lib/llvm*/lib/clang/*/lib/*/libclang_rt.builtins.a",
		"usr/lib/libgcc.a",
		"usr/lib/gcc/*/*/libgcc.a",
		"lib/gcc/*/*/libgcc.a",
	}
	for _, p := range patterns {
		if matches, _ := filepath.Glob(filepath.Join(sysroot, filepath.FromSlash(p))); len(matches) > 0 {
			return matches[0]
		}
	}
	return ""
}
