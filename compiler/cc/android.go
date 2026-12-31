package cc

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// The Android API level programs are built for when `--min-os` and the
// project name none: Android 8.0, which nearly every device in use runs.
const DefaultAndroidMinOS = "26"

// The lowest API level the NDK builds for.
const MinAndroidAPI = 21

// Returns an error unless [level] is an Android API level the NDK builds
// for, such as 26.
func ParseAndroidAPI(level string) error {
	n, err := strconv.Atoi(level)
	if err != nil || n < MinAndroidAPI || n > 1000 || level[0] == '0' || level[0] == '+' {
		return fmt.Errorf("--min-os takes an Android API level from %d, such as %s, not %q", MinAndroidAPI, DefaultAndroidMinOS, level)
	}
	return nil
}

// Returns the target triple of the Android target [t] with the API level
// [api], such as aarch64-linux-android26.
func (t Target) androidTriple(api string) string {
	switch t.Arch {
	case "armv7":
		return "armv7a-linux-androideabi" + api
	case "arm64":
		return "aarch64-linux-android" + api
	}
	return "x86_64-linux-android" + api
}

// The environment, replaced in tests.
var (
	getenv  = os.Getenv
	homeDir = os.UserHomeDir
	goos    = runtime.GOOS
)

// Returns the folder of the Android NDK: `$ANDROID_NDK_HOME`, else
// `$ANDROID_NDK_ROOT`, else the [PreferredNDK] in the ndk folder of the
// Android SDK named by `$ANDROID_HOME` or `$ANDROID_SDK_ROOT`, or of the
// one Android Studio installs. Returns "" when there is none.
func FindNDK() string {
	for _, key := range []string{"ANDROID_NDK_HOME", "ANDROID_NDK_ROOT"} {
		if dir := getenv(key); dir != "" && isDir(dir) {
			return dir
		}
	}
	sdks := AndroidSDKs()
	for _, sdk := range sdks {
		if dir := sdkNDK(sdk); dir != "" {
			return dir
		}
	}
	return ""
}

// Returns the folders an Android SDK may be in: `$ANDROID_HOME`, then
// `$ANDROID_SDK_ROOT`, then where Android Studio installs it.
func AndroidSDKs() []string {
	var sdks []string
	for _, key := range []string{"ANDROID_HOME", "ANDROID_SDK_ROOT"} {
		if dir := getenv(key); dir != "" {
			sdks = append(sdks, dir)
		}
	}
	if sdk := defaultAndroidSDK(); sdk != "" {
		sdks = append(sdks, sdk)
	}
	return sdks
}

// Returns the folder Android Studio installs the Android SDK in, or "".
func defaultAndroidSDK() string {
	home, err := homeDir()
	if err != nil {
		return ""
	}
	switch goos {
	case "darwin":
		return filepath.Join(home, "Library", "Android", "sdk")
	case "windows":
		if local := getenv("LOCALAPPDATA"); local != "" {
			return filepath.Join(local, "Android", "Sdk")
		}
		return ""
	}
	return filepath.Join(home, "Android", "Sdk")
}

// Returns the folder of the [PreferredNDK] in the Android SDK folder [sdk],
// such as <sdk>/ndk/30.0.16248370, or "" when it has none.
func sdkNDK(sdk string) string {
	dir := filepath.Join(sdk, "ndk")
	entries, _ := os.ReadDir(dir)
	var names []string
	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	name := PreferredNDK(names, func(name string) string {
		text, _ := os.ReadFile(filepath.Join(dir, name, "source.properties"))
		return PackageRevision(text)
	})
	if name == "" {
		return ""
	}
	return filepath.Join(dir, name)
}

// Returns which of [names], the folders of an SDK's ndk folder, to build
// with: the newest stable version, else the newest pre-release, or "" when
// none is a version. [revision] returns the Pkg.Revision of a folder, which
// marks a pre-release with a suffix such as -beta1.
func PreferredNDK(names []string, revision func(name string) string) string {
	best, bestStable := "", false
	for _, name := range names {
		if name == "" || name[0] < '0' || name[0] > '9' {
			continue
		}
		stable := !strings.Contains(name, "-") && !strings.Contains(revision(name), "-")
		if best == "" || stable && !bestStable || stable == bestStable && compareDotted(name, best) > 0 {
			best, bestStable = name, stable
		}
	}
	return best
}

// Returns the Pkg.Revision in [properties], the source.properties of an
// Android SDK package, or "".
func PackageRevision(properties []byte) string {
	for _, line := range strings.Split(string(properties), "\n") {
		if key, v, ok := strings.Cut(line, "="); ok && strings.TrimSpace(key) == "Pkg.Revision" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// Compares dotted version numbers such as 27.2.12479018 and 30.0.1,
// ignoring a suffix such as -beta1, and returns -1, 0 or 1.
func compareDotted(a, b string) int {
	a, _, _ = strings.Cut(a, "-")
	b, _, _ = strings.Cut(b, "-")
	x, y := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < max(len(x), len(y)); i++ {
		var m, n int
		if i < len(x) {
			m, _ = strconv.Atoi(x[i])
		}
		if i < len(y) {
			n, _ = strconv.Atoi(y[i])
		}
		if m != n {
			if m < n {
				return -1
			}
			return 1
		}
	}
	return 0
}

// Returns the clang of the NDK in [ndk], in its LLVM toolchain for the
// host, or "" when it has none.
func NDKClang(ndk string) string {
	prebuilt := filepath.Join(ndk, "toolchains", "llvm", "prebuilt")
	tags := []string{goos + "-x86_64"}
	if entries, err := os.ReadDir(prebuilt); err == nil {
		for _, e := range entries {
			tags = append(tags, e.Name())
		}
	}
	name := "clang"
	if goos == "windows" {
		name = "clang.exe"
	}
	for _, tag := range tags {
		clang := filepath.Join(prebuilt, tag, "bin", name)
		if info, err := os.Stat(clang); err == nil && !info.IsDir() {
			return clang
		}
	}
	return ""
}

// Returns the clang of the Android NDK, or an error naming where it was
// looked for.
func androidCompiler(t Target) (string, error) {
	for _, key := range []string{"ANDROID_NDK_HOME", "ANDROID_NDK_ROOT"} {
		dir := getenv(key)
		if isDir(dir) {
			break
		}
		if dir != "" {
			fmt.Fprintf(os.Stderr, "vex: warning: $%s is %s, which doesn't exist\n", key, dir)
		}
	}
	ndk := FindNDK()
	if ndk == "" {
		return "", fmt.Errorf("building for %s needs the Android NDK; install it in Android Studio (SDK Manager > SDK Tools > NDK (Side by side)), or name its folder with $ANDROID_NDK_HOME or $ANDROID_NDK_ROOT (vex also looks in $ANDROID_HOME/ndk and %s)", t, filepath.Join(defaultAndroidSDKLabel(), "ndk"))
	}
	clang := NDKClang(ndk)
	if clang == "" {
		return "", fmt.Errorf("the Android NDK at %s is incomplete: it has no clang in toolchains/llvm/prebuilt; reinstall that version (SDK Manager > SDK Tools > NDK (Side by side)), or name a complete NDK with $ANDROID_NDK_HOME", ndk)
	}
	return clang, nil
}

// Returns the folder of the Android SDK Android Studio installs, for
// messages.
func defaultAndroidSDKLabel() string {
	if sdk := defaultAndroidSDK(); sdk != "" {
		return sdk
	}
	return "the Android SDK"
}

// Returns the arguments that build for the Android target [t] at the API
// level [api], or [DefaultAndroidMinOS] when it is empty. Libraries get
// 16 KB pages, which Android 15 devices may use and Google Play requires,
// and every output links liblog for the runtime's logcat output.
func androidArgs(t Target, api, sysroot string) crossArgs {
	if api == "" {
		api = DefaultAndroidMinOS
	}
	args := crossArgs{
		front: []string{"--target=" + t.androidTriple(api)},
		// Unused sections go, OpenSSL's above all, and relocations are
		// packed, which Android's loader reads from API level 23.
		back: []string{"-Wl,-z,max-page-size=16384", "-Wl,--gc-sections", "-llog"},
	}
	if n, _ := strconv.Atoi(api); n >= 23 {
		args.back = append(args.back, "-Wl,--pack-dyn-relocs=android")
	}
	// The NDK has no TLS or cryptography library, so OpenSSL's headers and
	// static libraries come from a folder of their own.
	if dir := AndroidOpenSSL(t, sysroot); dir != "" {
		args.sysroot = dir
		args.front = append(args.front, "-isystem", filepath.Join(dir, "usr", "include"), "-L"+filepath.Join(dir, "usr", "lib"))
	}
	return args
}

// Returns the folder with OpenSSL's static libraries for the Android
// target [t] in usr/lib and its headers in usr/include: [sysroot] when it
// is set, else the one $VEX_SYSROOT_ANDROID_<ARCH> names, else the SDK's
// toolchain/sysroots/<target>. Returns "" when there is none.
func AndroidOpenSSL(t Target, sysroot string) string {
	if sysroot == "" {
		sysroot = os.Getenv(t.SysrootVar())
	}
	if exe, err := executable(); sysroot == "" && err == nil {
		sysroot = BundledSysroot(exe, t)
	}
	if sysroot == "" {
		return ""
	}
	if abs, err := filepath.Abs(sysroot); err == nil {
		sysroot = abs
	}
	return sysroot
}

// Returns why the Android target [t] can't build [module], which needs
// OpenSSL, when no folder has OpenSSL for it, or nil.
func androidOpenSSLError(t Target, sysroot, module string) error {
	if AndroidOpenSSL(t, sysroot) != "" {
		return nil
	}
	return fmt.Errorf("%s needs OpenSSL for %s, which the Vex SDK has in toolchain/sysroots/%s; build it with tools/android-openssl.sh and name its folder with --sysroot or $%s", module, t, t, t.SysrootVar())
}

// Reports whether [path] is a folder.
func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
