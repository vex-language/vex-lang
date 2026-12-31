package cc

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Points the NDK search at [env] and the home folder [home] on a Mac.
func fakeAndroidEnv(t *testing.T, env map[string]string, home string) {
	t.Helper()
	oldEnv, oldHome, oldOS := getenv, homeDir, goos
	getenv = func(key string) string { return env[key] }
	homeDir = func() (string, error) { return home, nil }
	goos = "darwin"
	t.Cleanup(func() { getenv, homeDir, goos = oldEnv, oldHome, oldOS })
}

// Makes the folders [dirs] under [root].
func mkdirs(t *testing.T, root string, dirs ...string) {
	t.Helper()
	for _, d := range dirs {
		if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(d)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

func TestFindNDK(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	mkdirs(t, root, "home/Library/Android/sdk/ndk/27.2.12479018", "home/Library/Android/sdk/ndk/9.0.1", "home/Library/Android/sdk/ndk/30.0.16248370",
		"sdk/ndk/28.0.1", "ndk-home", "ndk-root")

	fakeAndroidEnv(t, map[string]string{}, home)
	if got, want := FindNDK(), filepath.Join(home, "Library", "Android", "sdk", "ndk", "30.0.16248370"); got != want {
		t.Errorf("Android Studio's SDK: got %q, want %q", got, want)
	}

	fakeAndroidEnv(t, map[string]string{"ANDROID_HOME": filepath.Join(root, "sdk")}, home)
	if got, want := FindNDK(), filepath.Join(root, "sdk", "ndk", "28.0.1"); got != want {
		t.Errorf("$ANDROID_HOME: got %q, want %q", got, want)
	}

	fakeAndroidEnv(t, map[string]string{"ANDROID_HOME": filepath.Join(root, "sdk"), "ANDROID_NDK_ROOT": filepath.Join(root, "ndk-root")}, home)
	if got, want := FindNDK(), filepath.Join(root, "ndk-root"); got != want {
		t.Errorf("$ANDROID_NDK_ROOT: got %q, want %q", got, want)
	}

	fakeAndroidEnv(t, map[string]string{"ANDROID_NDK_HOME": filepath.Join(root, "ndk-home"), "ANDROID_NDK_ROOT": filepath.Join(root, "ndk-root")}, home)
	if got, want := FindNDK(), filepath.Join(root, "ndk-home"); got != want {
		t.Errorf("$ANDROID_NDK_HOME: got %q, want %q", got, want)
	}

	fakeAndroidEnv(t, map[string]string{"ANDROID_NDK_HOME": filepath.Join(root, "missing")}, filepath.Join(root, "nobody"))
	if got := FindNDK(); got != "" {
		t.Errorf("no NDK: got %q", got)
	}
	_, err := androidCompiler(Target{OS: "android", Arch: "arm64"})
	if err == nil || !strings.Contains(err.Error(), "needs the Android NDK") || !strings.Contains(err.Error(), "$ANDROID_NDK_HOME") || !strings.Contains(err.Error(), "$ANDROID_HOME/ndk") {
		t.Errorf("no NDK: error %v", err)
	}
}

func TestCompareDotted(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{{"27.0.1", "9.1", 1}, {"26.1", "26.1.0", 0}, {"25.2.9519653", "26.1.10909125", -1}, {"29.0.1-rc1", "29.0.0", 1}} {
		if got := compareDotted(c.a, c.b); got != c.want {
			t.Errorf("compareDotted(%q, %q) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestNDKClang(t *testing.T) {
	root := t.TempDir()
	fakeAndroidEnv(t, map[string]string{}, root)
	if got := NDKClang(root); got != "" {
		t.Errorf("no toolchain: got %q", got)
	}
	clang := filepath.Join(root, "toolchains", "llvm", "prebuilt", "darwin-x86_64", "bin", "clang")
	mkdirs(t, root, "toolchains/llvm/prebuilt/darwin-x86_64/bin")
	if err := os.WriteFile(clang, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := NDKClang(root); got != clang {
		t.Errorf("got %q, want %q", got, clang)
	}
}

func TestParseAndroidAPI(t *testing.T) {
	for _, ok := range []string{"21", "26", "35"} {
		if err := ParseAndroidAPI(ok); err != nil {
			t.Errorf("ParseAndroidAPI(%q) = %v", ok, err)
		}
	}
	for _, bad := range []string{"", "20", "18.0", "026", "+26", "Q"} {
		if err := ParseAndroidAPI(bad); err == nil || !strings.Contains(err.Error(), "--min-os takes an Android API level from 21") {
			t.Errorf("ParseAndroidAPI(%q) = %v", bad, err)
		}
	}
}

func TestAndroidArgs(t *testing.T) {
	runningAs(t, filepath.Join(t.TempDir(), "bin", "vex"))
	for _, arch := range []string{"arm64", "armv7", "x64"} {
		t.Setenv(Target{OS: "android", Arch: arch}.SysrootVar(), "")
	}
	for _, c := range []struct {
		arch, api, want string
	}{
		{"arm64", "", "--target=aarch64-linux-android26"},
		{"armv7", "29", "--target=armv7a-linux-androideabi29"},
		{"x64", "34", "--target=x86_64-linux-android34"},
	} {
		tgt := Target{OS: "android", Arch: c.arch}
		args, err := crossFor([]string{"clang"}, tgt, "", c.api)
		if err != nil || strings.Join(args.front, " ") != c.want {
			t.Errorf("crossFor(%s, %q) = %v, %v; want %s", tgt, c.api, args.front, err, c.want)
		}
		if !slices.Contains(args.back, "-Wl,-z,max-page-size=16384") || !slices.Contains(args.back, "-llog") {
			t.Errorf("crossFor(%s) back = %v", tgt, args.back)
		}
	}
}

// OpenSSL for Android comes from --sysroot, then the variable, then the
// SDK; its headers and libraries are added to the build and the static
// libraries' paths to what the host links.
func TestAndroidOpenSSL(t *testing.T) {
	arm64 := Target{OS: "android", Arch: "arm64"}
	sdk := t.TempDir()
	runningAs(t, filepath.Join(sdk, "bin", "vex"))
	t.Setenv(arm64.SysrootVar(), "")
	if got := AndroidOpenSSL(arm64, ""); got != "" {
		t.Errorf("with none: got %q", got)
	}
	if err := androidOpenSSLError(arm64, "", "vex:net"); err == nil || !strings.Contains(err.Error(), "vex:net needs OpenSSL for android-arm64") {
		t.Errorf("with none: error %v", err)
	}
	bundled := filepath.Join(sdk, "toolchain", "sysroots", "android-arm64")
	if err := os.MkdirAll(bundled, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := AndroidOpenSSL(arm64, ""); got != bundled {
		t.Errorf("bundled: got %q, want %q", got, bundled)
	}
	if got := AndroidOpenSSL(Target{OS: "android", Arch: "x64"}, ""); got != "" {
		t.Errorf("x64 with only arm64 bundled: got %q", got)
	}
	env := t.TempDir()
	t.Setenv(arm64.SysrootVar(), env)
	if got := AndroidOpenSSL(arm64, ""); got != env {
		t.Errorf("variable: got %q, want %q", got, env)
	}
	flag := t.TempDir()
	if got := AndroidOpenSSL(arm64, flag); got != flag {
		t.Errorf("--sysroot: got %q, want %q", got, flag)
	}
	args, err := crossFor([]string{"clang"}, arm64, flag, "")
	want := "--target=aarch64-linux-android26 -isystem " + filepath.Join(flag, "usr", "include") + " -L" + filepath.Join(flag, "usr", "lib")
	if err != nil || strings.Join(args.front, " ") != want || args.sysroot != flag {
		t.Errorf("crossFor = %v (sysroot %q), %v; want %s", args.front, args.sysroot, err, want)
	}
	opts := Options{Target: arm64, Output: Archive, Sysroot: flag, LinkArgs: []string{"-lssl", "-lcrypto"}}
	lib := filepath.Join(flag, "usr", "lib")
	if got := opts.HostLinkArgs(); !slices.Contains(got, filepath.Join(lib, "libssl.a")) || !slices.Contains(got, filepath.Join(lib, "libcrypto.a")) || slices.Contains(got, "-lssl") {
		t.Errorf("HostLinkArgs() = %v", got)
	}
	if opts.LinkArgs[0] != "-lssl" {
		t.Errorf("HostLinkArgs changed LinkArgs: %v", opts.LinkArgs)
	}
}

// An Android library sends its output to logcat under its package's name;
// a program, which adb shell runs with a terminal, and other systems
// don't.
func TestLogcatTag(t *testing.T) {
	android := Target{OS: "android", Arch: "arm64"}
	for _, c := range []struct {
		opts Options
		want string
	}{
		{Options{Target: android, Output: Shared, LogTag: "app"}, `-DVX_LOGCAT_TAG="app"`},
		{Options{Target: android, Output: Archive}, `-DVX_LOGCAT_TAG="vex"`},
		{Options{Target: android, Output: Shared, LogTag: "my\"app"}, `-DVX_LOGCAT_TAG="my\"app"`},
		{Options{Target: android, Output: Program, LogTag: "app"}, ""},
		{Options{Target: android, Output: Shared, LogTag: "app", NoLogcat: true}, ""},
		{Options{Target: Target{OS: "linux", Arch: "arm64"}, Output: Shared, LogTag: "app"}, ""},
	} {
		got := ""
		for _, d := range c.opts.defines() {
			if strings.HasPrefix(d, "-DVX_LOGCAT_TAG=") {
				got = d
			}
		}
		if got != c.want {
			t.Errorf("defines() for %s output %d = %q, want %q", c.opts.Target, c.opts.Output, got, c.want)
		}
	}
	if got := (Options{Target: android, Output: Archive}).HostLinkArgs(); !slices.Contains(got, "-llog") {
		t.Errorf("HostLinkArgs() = %v, want -llog", got)
	}
}

// Makes an NDK folder [name] under [sdk]/ndk with the revision [revision],
// and with a clang when [clang] is set.
func fakeNDK(t *testing.T, sdk, name, revision string, clang bool) string {
	t.Helper()
	ndk := filepath.Join(sdk, "ndk", name)
	mkdirs(t, ndk, "toolchains/llvm/prebuilt/darwin-x86_64/bin")
	if err := os.WriteFile(filepath.Join(ndk, "source.properties"), []byte("Pkg.Desc = Android NDK\nPkg.Revision = "+revision+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if clang {
		if err := os.WriteFile(filepath.Join(ndk, "toolchains", "llvm", "prebuilt", "darwin-x86_64", "bin", "clang"), nil, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return ndk
}

// A stable NDK wins over a newer beta, which is used only when alone, and
// $ANDROID_NDK_HOME wins over both.
func TestFindNDKPrefersStable(t *testing.T) {
	sdk := t.TempDir()
	fakeAndroidEnv(t, map[string]string{"ANDROID_HOME": sdk}, t.TempDir())
	beta := fakeNDK(t, sdk, "29.0.13113456", "29.0.13113456-beta1", true)
	if got := FindNDK(); got != beta {
		t.Errorf("only a beta: got %q, want %q", got, beta)
	}
	stable := fakeNDK(t, sdk, "27.2.12479018", "27.2.12479018", true)
	fakeNDK(t, sdk, "26.1.10909125", "26.1.10909125", true)
	if got := FindNDK(); got != stable {
		t.Errorf("stable and beta: got %q, want %q", got, stable)
	}
	fakeAndroidEnv(t, map[string]string{"ANDROID_HOME": sdk, "ANDROID_NDK_HOME": beta}, t.TempDir())
	if got := FindNDK(); got != beta {
		t.Errorf("pinned: got %q, want %q", got, beta)
	}
}

func TestAndroidCompilerIncompleteNDK(t *testing.T) {
	sdk := t.TempDir()
	fakeAndroidEnv(t, map[string]string{"ANDROID_HOME": sdk}, t.TempDir())
	ndk := fakeNDK(t, sdk, "28.0.13004108", "28.0.13004108", false)
	_, err := androidCompiler(Target{OS: "android", Arch: "arm64"})
	want := "the Android NDK at " + ndk + " is incomplete: it has no clang in toolchains/llvm/prebuilt; reinstall that version"
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("error %v, want %q", err, want)
	}
}

// A pinned NDK folder that doesn't exist is warned about, not passed over in
// silence.
func TestAndroidCompilerMissingPin(t *testing.T) {
	sdk := t.TempDir()
	missing := filepath.Join(sdk, "gone")
	fakeAndroidEnv(t, map[string]string{"ANDROID_HOME": sdk, "ANDROID_NDK_HOME": missing}, t.TempDir())
	fakeNDK(t, sdk, "27.2.12479018", "27.2.12479018", true)
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stderr
	os.Stderr = write
	_, err = androidCompiler(Target{OS: "android", Arch: "arm64"})
	os.Stderr = old
	write.Close()
	out, _ := io.ReadAll(read)
	want := "vex: warning: $ANDROID_NDK_HOME is " + missing + ", which doesn't exist\n"
	if err != nil || string(out) != want {
		t.Errorf("error %v, warning %q, want %q", err, out, want)
	}
}
