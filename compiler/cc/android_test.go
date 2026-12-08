package cc

import (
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
