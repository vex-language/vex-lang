package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// A package with C that stays in the host app, C that goes into the
// library and a symbol it keeps exported, used by an app that has host C
// of its own.
var reloadProject = map[string]string{
	"bridge/package.toml": "[package]\nname = \"bridge\"\nversion = \"0.1.0\"\n\n[c]\nsources = [\"inlib.c\"]\nhost = [\"counter.c\"]\nexports = [\"bridge_version\"]\n",
	"bridge/counter.c":    "#include <stdint.h>\nstatic int64_t counter;\nint64_t bridge_host_next(void) { return ++counter; }\n",
	"bridge/inlib.c":      "#include <stdint.h>\nint64_t bridge_version(void) { return 7; }\nint64_t bridge_hidden(void) { return 8; }\n",
	"bridge/bridge.vx":    "extern fn bridge_host_next() -> int\nextern fn bridge_version() -> int\n\npub fn next() -> int => bridge_host_next() * 100 + bridge_version()\n",
	"app/package.toml":    "[package]\nname = \"app\"\nversion = \"0.1.0\"\n\n[dependencies]\nbridge = { path = \"../bridge\" }\n\n[c.macos]\nhost = [\"native/glue.m\"]\n\n[c.ios]\nhost = [\"native/glue.m\"]\n",
	"app/native/glue.m":   "#import <Foundation/Foundation.h>\n#include <stdint.h>\nint64_t app_host_count(void) { return (int64_t)@[@1, @2].count; }\n",
	"app/main.vx":         "import \"package:bridge\"\n\nextern fn app_host_count() -> int\n\nexport fn app_next() -> int => bridge.next() + app_host_count()\n\nfn main() {\n    println(\"started\")\n}\n",
}

// The host loads the library with dlopen, as an app reloading it does,
// so the library finds the host C in the app that loaded it.
const reloadHost = `#include <dlfcn.h>
#include <stdint.h>
#include <stdio.h>

int main(int argc, char **argv) {
    void *lib = dlopen(argv[1], RTLD_NOW | RTLD_LOCAL);
    if (!lib) {
        printf("dlopen: %s\n", dlerror());
        return 1;
    }
    void (*start)(void) = (void (*)(void))dlsym(lib, "vex_start");
    int64_t (*next)(void) = (int64_t (*)(void))dlsym(lib, "app_next");
    start();
    fflush(stdout);
    printf("%lld %lld\n", (long long)next(), (long long)next());
    printf("hidden %d\n", dlsym(lib, "bridge_hidden") == NULL);
    return 0;
}
`

// A reloadable library leaves host C out, finding it in the app that
// loads it, which links the host library vex build writes beside it. A
// debug build, compiled from translation units, exports the same.
func TestReloadableLibrary(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("reloadable libraries are for macOS and iOS")
	}
	needCC(t)
	for _, debug := range []bool{false, true} {
		t.Run(map[bool]string{false: "optimized", true: "debug"}[debug], func(t *testing.T) {
			testReloadableLibrary(t, debug)
		})
	}
}

func testReloadableLibrary(t *testing.T, debug bool) {
	useCache(t)
	t.Setenv("VEX_BUILD_CACHE", filepath.Join(t.TempDir(), "build"))
	base := t.TempDir()
	writeProject(t, base, reloadProject)
	out := t.TempDir()
	args := []string{"build", filepath.Join(base, "app"), "--reloadable", "-o", out}
	if debug {
		args = append(args, "--debug")
	}
	code, stdout, errOut := runCLI(args...)
	lib, hostLib := filepath.Join(out, "libapp.dylib"), filepath.Join(out, "libapp-host.a")
	link := "-force_load " + hostLib + " -framework Foundation -lobjc -lm"
	want := "Built " + lib + ", its host library " + hostLib + " and its header " + filepath.Join(out, "app.h") + "\nLink the app with: " + link + "\n"
	if debug {
		want += "Kept the C code in " + filepath.Join(out, "libapp.c") + "\n"
	}
	if code != exitOK || stdout != want {
		t.Fatalf("code %d, stdout %q, stderr %q", code, stdout, errOut)
	}
	got := symbols(t, "-gU", lib)
	own := slices.DeleteFunc(slices.Clone(got), func(s string) bool { return strings.HasPrefix(s, "_vex_") })
	if !slices.Equal(own, []string{"_app_next", "_bridge_version"}) || !slices.Contains(got, "_vex_start") || !slices.Contains(got, "_vex_wake_fd") {
		t.Errorf("the library exports %q", got)
	}
	if got := symbols(t, "-gU", hostLib); !slices.Equal(got, []string{"_app_host_count", "_bridge_host_next"}) {
		t.Errorf("the host library defines %q", got)
	}
	if got, err := exec.Command("otool", "-D", lib).Output(); err != nil || !strings.HasSuffix(strings.TrimSpace(string(got)), "\n@rpath/libapp.dylib") {
		t.Errorf("install name: %q, %v", got, err)
	}
	exe := buildHost(t, out, "host", reloadHost, strings.Fields(link)...)
	if got, err := exec.Command(exe, lib).CombinedOutput(); err != nil || string(got) != "started\n109 209\nhidden 1\n" {
		t.Errorf("host: %v\n%s", err, got)
	}
}

// Returns the symbols nm lists with [flags] for the file [path], sorted.
func symbols(t *testing.T, flags, path string) []string {
	t.Helper()
	out, err := exec.Command("nm", flags, path).Output()
	if err != nil {
		t.Fatalf("nm %s: %v", path, err)
	}
	var names []string
	for _, line := range strings.Split(string(out), "\n") {
		if f := strings.Fields(line); len(f) == 3 {
			names = append(names, f[2])
		}
	}
	slices.Sort(names)
	return names
}

// A shared library exports the runtime's entry points, the exported
// functions and the symbols [c] exports names; other C stays hidden.
func TestSharedLibraryExports(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("Windows libraries export every symbol")
	}
	needCC(t)
	dir := t.TempDir()
	writeProject(t, dir, map[string]string{
		"package.toml": "[package]\nname = \"app\"\nversion = \"0.1.0\"\n\n[c]\nsources = [\"native.c\"]\nexports = [\"app_kept\"]\n",
		"native.c":     "int app_kept(void) { return 1; }\nint app_dropped(void) { return 2; }\n",
		"main.vx":      "extern fn app_dropped() -> int\n\nexport fn app_answer() -> int => app_dropped() * 21\n\nfn main() {}\n",
	})
	if code, out, errOut := runCLI("build", dir, "--shared", "-o", dir); code != exitOK {
		t.Fatalf("code %d, stdout %q, stderr %q", code, out, errOut)
	}
	lib, prefix := filepath.Join(dir, "libapp.so"), ""
	flags := "-gD"
	if runtime.GOOS == "darwin" {
		lib, prefix, flags = filepath.Join(dir, "libapp.dylib"), "_", "-gU"
	}
	got := symbols(t, flags, lib)
	for _, want := range []string{"app_answer", "app_kept", "vex_start", "vex_poll", "vex_release", "vex_wake_fd"} {
		if !slices.Contains(got, prefix+want) {
			t.Errorf("the library doesn't export %s: %q", want, got)
		}
	}
	for _, s := range got {
		if !strings.HasPrefix(s, prefix+"vex_") && !strings.HasPrefix(s, prefix+"app_") || s == prefix+"app_dropped" {
			t.Errorf("the library exports %s: %q", s, got)
		}
	}
}

func TestReloadableErrors(t *testing.T) {
	path := writeFile(t, "fn main() {}\n")
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"--reloadable", "--target", "linux-arm64"}, "vex: --reloadable builds a library an iOS or macOS app replaces while it runs, not one for linux-arm64; use --shared\n"},
		{[]string{"--reloadable", "--shared"}, "Usage: vex build"},
		{[]string{"--reloadable", "--archive"}, "Usage: vex build"},
	} {
		code, _, errOut := runCLI(append([]string{"build", path}, tt.args...)...)
		if code != exitUsage || !strings.HasPrefix(errOut, tt.want) {
			t.Errorf("%q: code %d, stderr %q", tt.args, code, errOut)
		}
	}
}

// With VEX_RELOADABLE=YES, an Xcode build writes the reloadable library
// of every architecture and their host library, which the app links with
// -force_load.
func TestXcodeReloadable(t *testing.T) {
	needIOSSDK(t, "iphonesimulator")
	useCache(t)
	t.Setenv("VEX_BUILD_CACHE", filepath.Join(t.TempDir(), "build"))
	base := t.TempDir()
	writeProject(t, base, reloadProject)
	ios := filepath.Join(base, "app", "ios")
	if err := os.MkdirAll(ios, 0o755); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(ios, "Vex")
	hostLib := filepath.Join(out, "libapp-host.a")
	links := "-force_load " + hostLib + " -framework Foundation -lobjc -lm"
	for k, v := range map[string]string{
		"PLATFORM_NAME": "iphonesimulator", "ARCHS": "arm64 x86_64", "CONFIGURATION": "Debug",
		"SRCROOT": ios, "IPHONEOS_DEPLOYMENT_TARGET": "17.0", "OTHER_LDFLAGS": links,
		"ENABLE_USER_SCRIPT_SANDBOXING": "NO", "IS_MACCATALYST": "NO", "VEX_RELOADABLE": "YES",
	} {
		t.Setenv(k, v)
	}
	lib := filepath.Join(out, "libapp.dylib")
	code, stdout, errOut := runCLI("build", "--xcode")
	if code != exitOK || !strings.Contains(stdout, "Built "+lib+" for ios-sim-arm64, ios-sim-x64 (debug)") {
		t.Fatalf("code %d, stdout %q, stderr %q", code, stdout, errOut)
	}
	for _, f := range []string{lib, hostLib} {
		if got, err := exec.Command("lipo", "-archs", f).Output(); err != nil || strings.TrimSpace(string(got)) != "x86_64 arm64" {
			t.Errorf("lipo -archs %s = %q, %v", f, got, err)
		}
	}
	if got := symbols(t, "-gU", hostLib); !slices.Contains(got, "_app_host_count") || !slices.Contains(got, "_bridge_host_next") {
		t.Errorf("the host library defines %q", got)
	}
	config, err := os.ReadFile(filepath.Join(out, "Generated.xcconfig"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"OTHER_LDFLAGS = $(inherited) " + links + "\n", "VEX_RELOADABLE_LIBRARY = " + lib + "\n"} {
		if !strings.Contains(string(config), want) {
			t.Errorf("Generated.xcconfig lacks %q:\n%s", want, config)
		}
	}
	if _, err := os.Stat(filepath.Join(out, "libapp.a")); err == nil {
		t.Errorf("a reloadable build wrote a static library")
	}
}

// VEX_LINK chooses how the app links the Vex code: phase leaves -l<name>
// to the project's Frameworks build phase, and framework writes
// App.framework with the host library beside it.
func TestXcodeLink(t *testing.T) {
	needIOSSDK(t, "iphonesimulator")
	useCache(t)
	t.Setenv("VEX_BUILD_CACHE", filepath.Join(t.TempDir(), "build"))
	base := t.TempDir()
	writeProject(t, base, reloadProject)
	ios := filepath.Join(base, "app", "ios")
	if err := os.MkdirAll(ios, 0o755); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(ios, "Vex")
	for k, v := range map[string]string{
		"PLATFORM_NAME": "iphonesimulator", "ARCHS": "arm64", "CONFIGURATION": "Debug",
		"SRCROOT": ios, "IPHONEOS_DEPLOYMENT_TARGET": "17.0", "OTHER_LDFLAGS": "",
		"ENABLE_USER_SCRIPT_SANDBOXING": "NO", "IS_MACCATALYST": "NO", "PRODUCT_BUNDLE_IDENTIFIER": "dev.vex.linktest",
	} {
		t.Setenv(k, v)
	}
	config := func() string {
		data, err := os.ReadFile(filepath.Join(out, "Generated.xcconfig"))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}

	t.Setenv("VEX_LINK", "bogus")
	if code, _, errOut := runCLI("build", "--xcode"); code != exitError || errOut != "error: VEX_LINK is bogus; set it to static, phase or framework\n" {
		t.Errorf("bogus: code %d, stderr %q", code, errOut)
	}

	t.Setenv("VEX_LINK", "phase")
	if code, stdout, errOut := runCLI("build", "--xcode"); code != exitError || !strings.Contains(stdout, "Built "+filepath.Join(out, "libapp.a")) {
		t.Fatalf("phase: code %d, stdout %q, stderr %q", code, stdout, errOut)
	}
	if c := config(); !strings.Contains(c, "OTHER_LDFLAGS = $(inherited) -framework Foundation -lobjc -lm\n") {
		t.Errorf("phase: Generated.xcconfig:\n%s", c)
	}

	t.Setenv("VEX_LINK", "framework")
	fw := filepath.Join(out, "App.framework")
	hostLib := filepath.Join(out, "libapp-host.a")
	if code, stdout, errOut := runCLI("build", "--xcode"); code != exitError || !strings.Contains(stdout, "Built "+filepath.Join(fw, "App")) {
		t.Fatalf("framework: code %d, stdout %q, stderr %q", code, stdout, errOut)
	}
	c := config()
	for _, want := range []string{
		"OTHER_LDFLAGS = $(inherited) -framework App -force_load " + hostLib + " -framework Foundation -lobjc -lm\n",
		"FRAMEWORK_SEARCH_PATHS = $(inherited) \"" + filepath.Join(out, "Stubs") + "\"\n",
		"LD_RUNPATH_SEARCH_PATHS = $(inherited) @executable_path/Frameworks\n",
	} {
		if !strings.Contains(c, want) {
			t.Errorf("framework: Generated.xcconfig lacks %q:\n%s", want, c)
		}
	}
	if stub, err := os.ReadFile(filepath.Join(out, "Stubs", "App.framework", "App.tbd")); err != nil || !strings.Contains(string(stub), "@rpath/App.framework/App") {
		t.Errorf("stub: %v\n%s", err, stub)
	}
	if got, err := exec.Command("otool", "-D", filepath.Join(fw, "App")).Output(); err != nil || !strings.Contains(string(got), "\n@rpath/App.framework/App") {
		t.Errorf("install name: %q, %v", got, err)
	}
	if h, err := os.ReadFile(filepath.Join(fw, "Headers", "app.h")); err != nil || !strings.Contains(string(h), "app_next") {
		t.Errorf("framework header: %v", err)
	}
	plist := filepath.Join(fw, "Info.plist")
	for key, want := range map[string]string{"CFBundleExecutable": "App", "CFBundleIdentifier": "dev.vex.linktest.app", "CFBundlePackageType": "FMWK", "MinimumOSVersion": "17.0", "CFBundleShortVersionString": "0.1.0", "CFBundleVersion": "1"} {
		if got, _ := plistValue(plist, key); got != want {
			t.Errorf("Info.plist %s = %q, want %q", key, got, want)
		}
	}
	if got := symbols(t, "-gU", hostLib); !slices.Contains(got, "_app_host_count") {
		t.Errorf("the host library defines %q", got)
	}
	// Only the framework changes when a .vx file does, so the build goes on.
	t.Setenv("OTHER_LDFLAGS", "-framework App -force_load "+hostLib+" -framework Foundation -lobjc -lm")
	writeProject(t, filepath.Join(base, "app"), map[string]string{"main.vx": strings.ReplaceAll(reloadProject["app/main.vx"], "started", "again")})
	if code, stdout, errOut := runCLI("build", "--xcode"); code != exitOK || !strings.Contains(stdout, "Built ") {
		t.Errorf("rebuild: code %d, stdout %q, stderr %q", code, stdout, errOut)
	}

	// The embed phase copies the framework into the built app once.
	build := t.TempDir()
	t.Setenv("TARGET_BUILD_DIR", build)
	t.Setenv("FRAMEWORKS_FOLDER_PATH", "App.app/Frameworks")
	t.Setenv("EXPANDED_CODE_SIGN_IDENTITY", "-")
	embedded := filepath.Join(build, "App.app", "Frameworks", "App.framework")
	if code, stdout, errOut := runCLI("build", "--xcode-embed"); code != exitOK || stdout != "Embedded "+embedded+"\n" {
		t.Fatalf("embed: code %d, stdout %q, stderr %q", code, stdout, errOut)
	}
	if out, err := exec.Command("codesign", "--verify", embedded).CombinedOutput(); err != nil {
		t.Errorf("codesign --verify: %v\n%s", err, out)
	}
	if code, stdout, errOut := runCLI("build", "--xcode-embed"); code != exitOK || stdout != embedded+" is up to date\n" {
		t.Errorf("second embed: code %d, stdout %q, stderr %q", code, stdout, errOut)
	}
	t.Setenv("VEX_LINK", "static")
	if code, stdout, errOut := runCLI("build", "--xcode-embed"); code != exitOK || stdout != "" {
		t.Errorf("static embed: code %d, stdout %q, stderr %q", code, stdout, errOut)
	}
}
