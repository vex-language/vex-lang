package main

import (
	"debug/elf"
	"encoding/binary"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/vex-language/vex-lang/compiler/modules"
)

func TestGradleTargets(t *testing.T) {
	abis, targets, err := gradleTargets("")
	if err != nil || strings.Join(abis, " ") != "arm64-v8a armeabi-v7a x86_64" || len(targets) != 3 {
		t.Errorf("default: %v %v %v", abis, targets, err)
	}
	abis, targets, err = gradleTargets("x86_64, arm64-v8a,x86_64")
	if err != nil || strings.Join(abis, " ") != "x86_64 arm64-v8a" || targets[0].String() != "android-x64" || targets[1].String() != "android-arm64" {
		t.Errorf("list: %v %v %v", abis, targets, err)
	}
	if _, _, err := gradleTargets("x86"); err == nil || !strings.Contains(err.Error(), "not x86") {
		t.Errorf("x86: %v", err)
	}
}

func TestGradleBuildErrors(t *testing.T) {
	dir := t.TempDir()
	writeProject(t, dir, map[string]string{
		"package.toml": "[package]\nname = \"droid\"\n\n[app]\nrelease-logs = \"yes\"\n",
		"main.vx":      "fn main() {}\n",
	})
	out := filepath.Join(dir, "jniLibs")
	plain := writeFile(t, "fn main() {}\n")
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"--gradle", dir}, "name the jniLibs folder"},
		{[]string{"--gradle", dir, "-o", out, "--abis", "x86"}, "not x86"},
		{[]string{"--gradle", dir, "-o", out, "--min-os", "19"}, "from 21"},
		{[]string{"--gradle", dir, "-o", out, "--min-os", "ios=16.0,macos=13.0"}, "Android API level"},
		{[]string{"--gradle", dir, "-o", out, "--xcframework"}, "--xcframework can't be given"},
		{[]string{"--gradle", dir, "-o", out, "--lib-name", "my/lib"}, "--lib-name takes"},
		{[]string{"--gradle", dir, "-o", out, "--target", "android-arm64"}, "--target can't be given"},
		{[]string{"--gradle", dir, "-o", out, "--debug"}, "--debug can't be given"},
		{[]string{plain, "--abis", "x86_64"}, "--abis is for a Gradle build"},
		{[]string{plain, "--build-type", "debug"}, "--build-type is for a Gradle build"},
		{[]string{"--xcode", dir, "--gradle"}, "--xcode can't be given"},
	} {
		if code, _, errOut := runCLI(append([]string{"build"}, c.args...)...); code != exitUsage || !strings.Contains(errOut, c.want) {
			t.Errorf("%v: code %d, stderr %q, want %q", c.args, code, errOut, c.want)
		}
	}
	if code, _, errOut := runCLI("build", "--gradle", dir, "-o", out); code != exitError || !strings.Contains(errOut, "release-logs in [app] is true or false") {
		t.Errorf("release-logs: code %d, stderr %q", code, errOut)
	}
	if !isToolFlag("--gradle") || !isToolFlag("-gradle") {
		t.Error("--gradle isn't kept from the extension")
	}
}

// Returns the API level in the Android note of the ELF file [f].
func androidAPI(t *testing.T, f *elf.File) int {
	t.Helper()
	s := f.Section(".note.android.ident")
	if s == nil {
		t.Fatal("no .note.android.ident")
	}
	data, err := s.Data()
	if err != nil || len(data) < 24 {
		t.Fatalf("note: %v %x", err, data)
	}
	namesz := f.ByteOrder.Uint32(data)
	desc := 12 + (namesz+3)&^3
	return int(binary.LittleEndian.Uint32(data[desc:]))
}

// A Gradle task runs vex build --gradle from the app's android/app folder,
// without VEX_EXTENSION, for the ABIs and minSdk of the variant, in a
// project an installed extension claims. Each ABI gets lib<name>.so built
// for its processor and API level, and release builds log to logcat only
// with [app] release-logs = true.
func TestGradleBuild(t *testing.T) {
	needNDK(t)
	t.Setenv(extensionEnv, "")
	fakeSDK(t, "ui", modules.Version(), "devices")
	project := t.TempDir()
	manifest := "[package]\nname = \"droid\"\nversion = \"1.0.0+1\"\n\n[app]\n%s\n[platforms]\nandroid-min = 24\n"
	writeProject(t, project, map[string]string{
		"package.toml":                 strings.Replace(manifest, "%s", "", 1),
		"main.vx":                      "export fn answer() -> int => 42\n\nfn main() {\n    println(\"started\")\n}\n",
		"android/settings.gradle.kts":  "",
		"android/app/build.gradle.kts": "",
	})
	chdir(t, filepath.Join(project, "android", "app"))
	jni := filepath.Join("build", "generated", "vex", "jniLibs", "debug")
	machines := map[string]elf.Machine{"arm64-v8a": elf.EM_AARCH64, "armeabi-v7a": elf.EM_ARM, "x86_64": elf.EM_X86_64}
	check := func(abi string, api int, logcat bool) {
		t.Helper()
		path := filepath.Join(jni, abi, "libdroid.so")
		f, err := elf.Open(path)
		if err != nil {
			t.Fatalf("%s: %v", abi, err)
		}
		defer f.Close()
		if f.Machine != machines[abi] {
			t.Errorf("%s: machine %v", abi, f.Machine)
		}
		if got := androidAPI(t, f); got != api {
			t.Errorf("%s: API level %d, want %d", abi, got, api)
		}
		syms, _ := f.ImportedSymbols()
		logs := slices.ContainsFunc(syms, func(s elf.ImportedSymbol) bool { return s.Name == "__android_log_write" })
		if logs != logcat {
			t.Errorf("%s: logs to logcat %v, want %v", abi, logs, logcat)
		}
		dyn, _ := f.DynamicSymbols()
		if !slices.ContainsFunc(dyn, func(s elf.Symbol) bool { return s.Name == "answer" && s.Section != elf.SHN_UNDEF }) {
			t.Errorf("%s: answer isn't exported", abi)
		}
	}

	code, out, errOut := runCLI("build", "--gradle", "-o", jni, "--abis", "arm64-v8a,armeabi-v7a,x86_64", "--min-os", "28", "--build-type", "debug")
	if code != exitOK || !strings.Contains(out, "for arm64-v8a, armeabi-v7a, x86_64 (debug, API level 28)") {
		t.Fatalf("debug: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	for abi := range machines {
		check(abi, 28, true)
	}

	// Android Studio builds one ABI for the device it runs on; the others
	// are removed so Gradle doesn't package old libraries.
	code, out, errOut = runCLI("build", "--gradle", "-o", jni, "--abis", "x86_64", "--min-os", "28", "--build-type", "debug")
	if code != exitOK {
		t.Fatalf("one ABI: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	for _, abi := range []string{"arm64-v8a", "armeabi-v7a"} {
		if _, err := os.Stat(filepath.Join(jni, abi)); !os.IsNotExist(err) {
			t.Errorf("%s kept: %v", abi, err)
		}
	}
	check("x86_64", 28, true)

	// Without --min-os the level is the app's android-min, and a release
	// build leaves stdout and stderr alone.
	code, out, errOut = runCLI("build", "--gradle", "-o", jni, "--abis", "arm64-v8a", "--build-type", "release")
	if code != exitOK || !strings.Contains(out, "(release, API level 24)") {
		t.Fatalf("release: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	check("arm64-v8a", 24, false)

	writeProject(t, project, map[string]string{"package.toml": strings.Replace(manifest, "%s", "release-logs = true\n", 1)})
	code, out, errOut = runCLI("build", "--gradle", project, "-o", jni, "--abis", "arm64-v8a", "--min-os", "30", "--build-type", "release", "--lib-name", "app")
	if code != exitOK || !strings.Contains(out, "libapp.so for arm64-v8a (release, API level 30, logcat on)") {
		t.Fatalf("release-logs: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	if err := os.Rename(filepath.Join(jni, "arm64-v8a", "libapp.so"), filepath.Join(jni, "arm64-v8a", "libdroid.so")); err != nil {
		t.Fatal(err)
	}
	check("arm64-v8a", 30, true)
}
