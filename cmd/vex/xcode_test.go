package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vex-language/vex-lang/compiler/cc"
)

func TestXcodeTargets(t *testing.T) {
	sim := func(arch string) cc.Target { return cc.Target{OS: "ios", Arch: arch, Simulator: true} }
	tests := []struct {
		platform, archs string
		want            []cc.Target
		err             string
	}{
		{"iphoneos", "arm64", []cc.Target{{OS: "ios", Arch: "arm64"}}, ""},
		{"iphonesimulator", "arm64 x86_64", []cc.Target{sim("arm64"), sim("x64")}, ""},
		{"iphonesimulator", "x86_64 x86_64", []cc.Target{sim("x64")}, ""},
		{"macosx", "arm64 x86_64", []cc.Target{{OS: "macos", Arch: "arm64"}, {OS: "macos", Arch: "x64"}}, ""},
		{"iphoneos", "x86_64", nil, "architecture x86_64 of iphoneos; use arm64"},
		{"iphoneos", "arm64e", nil, "architecture arm64e"},
		{"iphonesimulator", "", nil, "no architecture to build for"},
		{"appletvos", "arm64", nil, "not appletvos"},
		{"", "arm64", nil, "sets PLATFORM_NAME"},
	}
	for _, tt := range tests {
		got, err := xcodeTargets(xcodeSettings{Platform: tt.platform, Archs: tt.archs})
		if tt.err != "" {
			if err == nil || !strings.Contains(err.Error(), tt.err) {
				t.Errorf("%s %q: error %v, want %q", tt.platform, tt.archs, err, tt.err)
			}
			continue
		}
		if err != nil || !slices.Equal(got, tt.want) {
			t.Errorf("%s %q: %v, %v; want %v", tt.platform, tt.archs, got, err, tt.want)
		}
	}
}

func TestXcodeSettings(t *testing.T) {
	env := map[string]string{
		"PLATFORM_NAME": "macosx", "ARCHS": "arm64", "CONFIGURATION": "Release", "SRCROOT": "/p/macos",
		"IPHONEOS_DEPLOYMENT_TARGET": "17.0", "MACOSX_DEPLOYMENT_TARGET": "14.0", "VEX_OPT": "2",
	}
	s := xcodeEnv(func(k string) string { return env[k] })
	if want := (xcodeSettings{"macosx", "arm64", "Release", "14.0", "/p/macos", "2", true, false, "static", ""}); s != want {
		t.Errorf("macosx: %+v", s)
	}
	env["PLATFORM_NAME"] = "iphoneos"
	if s := xcodeEnv(func(k string) string { return env[k] }); s.MinOS != "17.0" {
		t.Errorf("iphoneos: %+v", s)
	}
	for name, want := range map[string]bool{"Debug": true, "debug-staging": true, "Release": false, "Profile": false, "": false} {
		if debugConfiguration(name) != want {
			t.Errorf("debugConfiguration(%q) = %v", name, !want)
		}
	}
}

func TestXcodeProjectFolder(t *testing.T) {
	dir := t.TempDir()
	writeProject(t, dir, map[string]string{"app/package.toml": "[package]\nname = \"app\"\n", "app/ios/Runner/x": ""})
	app := filepath.Join(dir, "app")
	for _, start := range []string{filepath.Join(app, "ios"), filepath.Join(app, "ios", "Runner"), app} {
		if got, err := xcodeProject("", start); err != nil || !same(got, app) {
			t.Errorf("from %s: %q, %v", start, got, err)
		}
	}
	if _, err := xcodeProject(filepath.Join(app, "package.toml"), ""); err == nil || !strings.Contains(err.Error(), "isn't a project folder") {
		t.Errorf("file: %v", err)
	}
	if _, err := xcodeProject("", dir); err == nil || !strings.Contains(err.Error(), "vex build --xcode <folder>") {
		t.Errorf("no project: %v", err)
	}
	if got := xcodeOutputDir(app, filepath.Join(app, "macos")); got != filepath.Join(app, "macos", "Vex") {
		t.Errorf("SRCROOT inside: %s", got)
	}
	for _, root := range []string{"", dir} {
		if got := xcodeOutputDir(app, root); got != filepath.Join(app, "ios", "Vex") {
			t.Errorf("SRCROOT %q: %s", root, got)
		}
	}
}

func TestMergeLinks(t *testing.T) {
	got := mergeLinks([]string{"-lapp"}, []string{"-framework", "Foundation", "-lsqlite3", "-framework", "Security", "-lm", "-framework", "Foundation", "-lm"})
	want := []string{"-lapp", "-framework", "Foundation", "-lsqlite3", "-framework", "Security", "-lm"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q", got)
	}
	if !hasFlags(`-ObjC "-lapp" -framework Foundation -lm`, []string{"-lapp", "-framework", "Foundation", "-lm"}) || hasFlags("-lapp", []string{"-lapp", "-lm"}) {
		t.Error("hasFlags")
	}
}

func TestXcodeBuildErrors(t *testing.T) {
	t.Setenv("PLATFORM_NAME", "")
	dir := t.TempDir()
	writeProject(t, dir, map[string]string{"package.toml": "[package]\nname = \"app\"\n", "main.vx": "fn main() {}\n"})
	tests := []struct {
		args []string
		code int
		want string
	}{
		{[]string{"--xcode", dir}, exitError, "error: vex build --xcode runs in a Run Script build phase"},
		{[]string{"--xcode", "--target", "ios-arm64", dir}, exitUsage, "so --target can't be given"},
		{[]string{"--xcode", "-o", "x", dir}, exitUsage, "so -o can't be given"},
		{[]string{"--platform", "iphoneos", dir}, exitUsage, "--platform is for an Xcode build; add --xcode"},
		{[]string{"--xcode", "--platform", "iphoneos", "--archs", "arm64", "--min-os", "x", dir}, exitError, "error: --min-os takes a version"},
		{[]string{"--xcode", "--opt", "1", dir}, exitUsage, "set the VEX_OPT build setting instead of --opt"},
	}
	for _, tt := range tests {
		code, _, errOut := runCLI(append([]string{"build"}, tt.args...)...)
		if code != tt.code || !strings.Contains(errOut, tt.want) {
			t.Errorf("%q: code %d, stderr %q", tt.args, code, errOut)
		}
	}
	t.Setenv("PLATFORM_NAME", "iphoneos")
	t.Setenv("ENABLE_USER_SCRIPT_SANDBOXING", "YES")
	if code, _, errOut := runCLI("build", "--xcode", dir); code != exitError || !strings.Contains(errOut, "ENABLE_USER_SCRIPT_SANDBOXING = NO") {
		t.Errorf("sandboxed: code %d, stderr %q", code, errOut)
	}
	t.Setenv("ENABLE_USER_SCRIPT_SANDBOXING", "NO")
	t.Setenv("VEX_OPT", "5")
	if code, _, errOut := runCLI("build", "--xcode", "--archs", "arm64", dir); code != exitError || !strings.Contains(errOut, "error: VEX_OPT: unknown optimization level \"5\"; use 0, 1, 2 or 3") {
		t.Errorf("VEX_OPT=5: code %d, stderr %q", code, errOut)
	}
}

// Compile errors are printed as Xcode reads them, with absolute paths.
func TestXcodeDiagnostics(t *testing.T) {
	needIOSSDK(t, "iphonesimulator")
	dir := t.TempDir()
	writeProject(t, dir, map[string]string{
		"package.toml": "[package]\nname = \"app\"\n",
		"main.vx":      "fn main() {\n    let x: int = \"a\"\n    foo()\n}\n",
	})
	code, _, errOut := runCLI("build", "--xcode", "--platform", "iphonesimulator", "--archs", "arm64", dir)
	main := filepath.Join(dir, "main.vx")
	want := main + ":2:18: error: expected int, found string\n" + main + ":2:18: note: parse it with int(...)\n" + main + ":3:5: error: unknown function 'foo'\n"
	if code != exitError || errOut != want {
		t.Errorf("code %d, stderr:\n%s\nwant:\n%s", code, errOut, want)
	}
}

const xcodeHello = `import "vex:os"

export fn hello_answer() -> int => 42

fn main() {
    println("debug {os.isDebug}")
}
`

// Builds for the simulator as an Xcode build phase does, from Xcode's
// variables, and checks the files it writes and that a second build
// leaves them alone.
func TestXcodeBuildFromEnvironment(t *testing.T) {
	needIOSSDK(t, "iphonesimulator")
	dir := t.TempDir()
	writeProject(t, dir, map[string]string{"package.toml": "[package]\nname = \"hello\"\nversion = \"1.2.0+7\"\n\n[app]\nios = \"16.0\"\n", "main.vx": xcodeHello, "ios/.keep": ""})
	ios := filepath.Join(dir, "ios")
	for k, v := range map[string]string{
		"PLATFORM_NAME": "iphonesimulator", "ARCHS": "arm64 x86_64", "CONFIGURATION": "Debug",
		"SRCROOT": ios, "IPHONEOS_DEPLOYMENT_TARGET": "17.0", "OTHER_LDFLAGS": "",
		"ENABLE_USER_SCRIPT_SANDBOXING": "NO", "IS_MACCATALYST": "NO", "VEX_OPT": "",
	} {
		t.Setenv(k, v)
	}
	out := filepath.Join(ios, "Vex")
	config := filepath.Join(out, "Generated.xcconfig")
	// Xcode read no link flags before the first build, so it has to run
	// again.
	code, stdout, errOut := runCLI("build", "--xcode")
	if code != exitError || !strings.Contains(stdout, "Built "+filepath.Join(out, "libhello.a")+" for ios-sim-arm64, ios-sim-x64 (debug)") || errOut != "error: "+config+" changed, and Xcode read the old one before this build began; build again\n" {
		t.Fatalf("first build: code %d, stdout %q, stderr %q", code, stdout, errOut)
	}
	lib := filepath.Join(out, "libhello.a")
	if got, err := exec.Command("lipo", "-archs", lib).Output(); err != nil || strings.TrimSpace(string(got)) != "x86_64 arm64" {
		t.Errorf("lipo -archs = %q, %v", got, err)
	}
	if platform, minos := buildVersion(t, lib); platform != "7" || minos != "17.0" {
		t.Errorf("platform %s, minos %s", platform, minos)
	}
	data, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	exe, _ := os.Executable()
	for _, want := range []string{
		"VEX_ROOT = " + cc.SDKRoot(exe) + "\n", "VEX_PROJECT = " + dir + "\n", "OTHER_LDFLAGS = $(inherited) -lhello -lm\n",
		"LIBRARY_SEARCH_PATHS = $(inherited) \"" + out + "\"\n", "HEADER_SEARCH_PATHS = $(inherited) \"" + out + "\"\n",
		"MARKETING_VERSION = 1.2.0\n", "CURRENT_PROJECT_VERSION = 7\n", "VEX_IOS_DEPLOYMENT_TARGET = 16.0\n",
	} {
		if !strings.Contains(string(data), want) {
			t.Errorf("Generated.xcconfig lacks %q:\n%s", want, data)
		}
	}
	if h, err := os.ReadFile(filepath.Join(out, "hello.h")); err != nil || !strings.Contains(string(h), "hello_answer") {
		t.Errorf("hello.h: %v\n%s", err, h)
	}
	// Only what vex writes is ignored, so committed files beside it stay tracked.
	if ig, err := os.ReadFile(filepath.Join(out, ".gitignore")); err != nil || string(ig) != "# Written by vex build --xcode.\n/Generated.xcconfig\n/libhello.a\n/libhello.dylib\n/libhello-host.a\n/App.framework\n/Stubs\n/hello.h\n/.vex-*\n" {
		t.Errorf(".gitignore: %v\n%s", err, ig)
	}
	stat := func() []int64 {
		var times []int64
		for _, f := range []string{lib, config, filepath.Join(out, "hello.h"), filepath.Join(out, ".gitignore")} {
			info, err := os.Stat(f)
			if err != nil {
				t.Fatal(err)
			}
			times = append(times, info.ModTime().UnixNano())
		}
		return times
	}
	before := stat()
	t.Setenv("OTHER_LDFLAGS", "-lhello -lm")
	t.Setenv("MARKETING_VERSION", "1.2.0")
	t.Setenv("CURRENT_PROJECT_VERSION", "7")
	code, stdout, errOut = runCLI("build", "--xcode")
	if code != exitOK || !strings.Contains(stdout, "is up to date") || errOut != "" {
		t.Fatalf("second build: code %d, stdout %q, stderr %q", code, stdout, errOut)
	}
	if after := stat(); !slices.Equal(before, after) {
		t.Errorf("the second build rewrote files: %v, then %v", before, after)
	}
	// A release build has os.isDebug false, so the library changes.
	t.Setenv("CONFIGURATION", "Release")
	if code, stdout, errOut = runCLI("build", "--xcode", dir); code != exitOK || !strings.Contains(stdout, "Built ") || !strings.Contains(stdout, "(release)") {
		t.Fatalf("release build: code %d, stdout %q, stderr %q", code, stdout, errOut)
	}
	// VEX_OPT sets the optimization level apart from the configuration.
	t.Setenv("VEX_OPT", "0")
	if code, stdout, errOut = runCLI("build", "--xcode", dir); code != exitOK || !strings.Contains(stdout, "Built ") || !strings.Contains(stdout, "(release, -O0)") {
		t.Fatalf("VEX_OPT=0: code %d, stdout %q, stderr %q", code, stdout, errOut)
	}
	t.Setenv("VEX_OPT", "")

	// Without Xcode's deployment target the app's own is used. A new
	// version doesn't stop the build, since --xcode-info-plist sets it in
	// the built Info.plist; a new deployment target warns.
	t.Setenv("IPHONEOS_DEPLOYMENT_TARGET", "")
	code, _, errOut = runCLI("build", "--xcode", "--build-name", "2.0.0", "--build-number", "9")
	if code != exitOK || errOut != "warning: the iOS deployment target is now 16.0, which Xcode uses from the next build\n" {
		t.Fatalf("new version: code %d, stderr %q", code, errOut)
	}
	if platform, minos := buildVersion(t, lib); platform != "7" || minos != "16.0" {
		t.Errorf("default deployment target: platform %s, minos %s", platform, minos)
	}
	if data, err := os.ReadFile(config); err != nil || !strings.Contains(string(data), "MARKETING_VERSION = 2.0.0\nCURRENT_PROJECT_VERSION = 9\n") {
		t.Errorf("new version: %v\n%s", err, data)
	}
	if code, stdout, errOut = runCLI("build", "--xcode", "--build-name", "2.0.0", "--build-number", "9"); code != exitOK || !strings.Contains(stdout, "is up to date") {
		t.Errorf("same version: code %d, stdout %q, stderr %q", code, stdout, errOut)
	}
}

// The Xcode project of an iOS app whose Run Script phase runs `vex build
// --xcode` and whose configurations are based on Base.xcconfig, which
// includes Vex/Generated.xcconfig when it exists.
const xcodeProjectFile = `// !$*UTF8*$!
{
	archiveVersion = 1;
	classes = {};
	objectVersion = 56;
	objects = {
		A1000000000000000000000B /* main.m in Sources */ = {isa = PBXBuildFile; fileRef = A1000000000000000000000A; };
		A1000000000000000000000A /* main.m */ = {isa = PBXFileReference; lastKnownFileType = sourcecode.c.objc; path = main.m; sourceTree = "<group>"; };
		A1000000000000000000000C /* Base.xcconfig */ = {isa = PBXFileReference; lastKnownFileType = text.xcconfig; path = Base.xcconfig; sourceTree = "<group>"; };
		A1000000000000000000000D /* App.app */ = {isa = PBXFileReference; explicitFileType = wrapper.application; includeInIndex = 0; path = App.app; sourceTree = BUILT_PRODUCTS_DIR; };
		A10000000000000000000010 = {isa = PBXGroup; children = (A1000000000000000000000A, A1000000000000000000000C, A10000000000000000000011); sourceTree = "<group>"; };
		A10000000000000000000011 /* Products */ = {isa = PBXGroup; children = (A1000000000000000000000D); name = Products; sourceTree = "<group>"; };
		A10000000000000000000020 /* Vex */ = {isa = PBXShellScriptBuildPhase; alwaysOutOfDate = 1; buildActionMask = 2147483647; files = (); inputPaths = (); name = Vex; outputPaths = (); runOnlyForDeploymentPostprocessing = 0; shellPath = /bin/sh; shellScript = "\"$VEX_ROOT/bin/vex\" build --xcode\n"; };
		A10000000000000000000023 /* Vex Info.plist */ = {isa = PBXShellScriptBuildPhase; alwaysOutOfDate = 1; buildActionMask = 2147483647; files = (); inputPaths = ("$(TARGET_BUILD_DIR)/$(INFOPLIST_PATH)"); name = "Vex Info.plist"; outputPaths = (); runOnlyForDeploymentPostprocessing = 0; shellPath = /bin/sh; shellScript = "\"$VEX_ROOT/bin/vex\" build --xcode-info-plist\n"; };
		A10000000000000000000024 /* Vex Embed */ = {isa = PBXShellScriptBuildPhase; alwaysOutOfDate = 1; buildActionMask = 2147483647; files = (); inputPaths = (); name = "Vex Embed"; outputPaths = (); runOnlyForDeploymentPostprocessing = 0; shellPath = /bin/sh; shellScript = "\"$VEX_ROOT/bin/vex\" build --xcode-embed\n"; };
		A10000000000000000000021 /* Sources */ = {isa = PBXSourcesBuildPhase; buildActionMask = 2147483647; files = (A1000000000000000000000B); runOnlyForDeploymentPostprocessing = 0; };
		A10000000000000000000022 /* Frameworks */ = {isa = PBXFrameworksBuildPhase; buildActionMask = 2147483647; files = (); runOnlyForDeploymentPostprocessing = 0; };
		A10000000000000000000030 /* App */ = {isa = PBXNativeTarget; buildConfigurationList = A10000000000000000000041; buildPhases = (A10000000000000000000020, A10000000000000000000021, A10000000000000000000022, A10000000000000000000024, A10000000000000000000023); buildRules = (); dependencies = (); name = App; productName = App; productReference = A1000000000000000000000D; productType = "com.apple.product-type.application"; };
		A10000000000000000000031 /* Project object */ = {isa = PBXProject; buildConfigurationList = A10000000000000000000040; compatibilityVersion = "Xcode 14.0"; developmentRegion = en; hasScannedForEncodings = 0; knownRegions = (en, Base); mainGroup = A10000000000000000000010; productRefGroup = A10000000000000000000011; projectDirPath = ""; projectRoot = ""; targets = (A10000000000000000000030); };
		A10000000000000000000050 /* Debug */ = {isa = XCBuildConfiguration; buildSettings = {SDKROOT = iphoneos; IPHONEOS_DEPLOYMENT_TARGET = 17.0; ONLY_ACTIVE_ARCH = YES; }; name = Debug; };
		A10000000000000000000051 /* Release */ = {isa = XCBuildConfiguration; buildSettings = {SDKROOT = iphoneos; IPHONEOS_DEPLOYMENT_TARGET = 17.0; }; name = Release; };
		A10000000000000000000052 /* Debug */ = {isa = XCBuildConfiguration; baseConfigurationReference = A1000000000000000000000C; buildSettings = {PRODUCT_NAME = App; PRODUCT_BUNDLE_IDENTIFIER = dev.vex.xcodetest; GENERATE_INFOPLIST_FILE = YES; ENABLE_USER_SCRIPT_SANDBOXING = NO; CODE_SIGN_STYLE = Manual; CODE_SIGN_IDENTITY = "-"; TARGETED_DEVICE_FAMILY = 1; }; name = Debug; };
		A10000000000000000000053 /* Release */ = {isa = XCBuildConfiguration; baseConfigurationReference = A1000000000000000000000C; buildSettings = {PRODUCT_NAME = App; PRODUCT_BUNDLE_IDENTIFIER = dev.vex.xcodetest; GENERATE_INFOPLIST_FILE = YES; ENABLE_USER_SCRIPT_SANDBOXING = NO; CODE_SIGN_STYLE = Manual; CODE_SIGN_IDENTITY = "-"; TARGETED_DEVICE_FAMILY = 1; }; name = Release; };
		A10000000000000000000040 = {isa = XCConfigurationList; buildConfigurations = (A10000000000000000000050, A10000000000000000000051); defaultConfigurationIsVisible = 0; defaultConfigurationName = Release; };
		A10000000000000000000041 = {isa = XCConfigurationList; buildConfigurations = (A10000000000000000000052, A10000000000000000000053); defaultConfigurationIsVisible = 0; defaultConfigurationName = Release; };
	};
	rootObject = A10000000000000000000031;
}
`

// The app's main starts the Vex runtime, which runs main, and calls an
// export fn, then waits to be terminated so that its output is read.
const xcodeMain = `#include <stdio.h>
#include <unistd.h>
#include "hello.h"

int main(int argc, char **argv) {
    vex_start();
    printf("answer %lld\n", (long long)hello_answer());
    fflush(stdout);
    for (;;) pause();
}
`

// Launches the app [bundle] on the simulator [udid], reads its output until
// it is [want] or two minutes pass, and terminates it.
//
// The app stays running after it prints. simctl's console loses the output
// and exits with status 1 when the app ends before simctl has read it,
// which a loaded machine makes likely for an app that prints and returns.
func launchApp(t *testing.T, udid, bundle, want string) (string, error) {
	t.Helper()
	cmd := exec.Command("xcrun", "simctl", "launch", "--console-pty", "--terminate-running-process", udid, bundle)
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	if err := cmd.Start(); err != nil {
		return "", err
	}
	var mu sync.Mutex
	var raw strings.Builder
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := pipe.Read(buf)
			mu.Lock()
			raw.Write(buf[:n])
			mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	// A pty turns \n into \r\n, and simctl adds a line naming the process.
	output := func() string {
		mu.Lock()
		defer mu.Unlock()
		var lines []string
		for _, line := range strings.SplitAfter(strings.ReplaceAll(raw.String(), "\r\n", "\n"), "\n") {
			if !strings.HasPrefix(line, bundle+": ") {
				lines = append(lines, line)
			}
		}
		return strings.Join(lines, "")
	}
	for deadline := time.Now().Add(2 * time.Minute); output() != want && time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
	}
	exec.Command("xcrun", "simctl", "terminate", udid, bundle).Run()
	cmd.Wait()
	if got := output(); got != want {
		return got, fmt.Errorf("the app didn't print the expected output in time")
	}
	return want, nil
}

// Builds an iOS app with xcodebuild, its library built by `vex build
// --xcode` in a Run Script phase, in the Debug and Release
// configurations, runs each on the simulator, and checks that a compile
// error shows as Xcode reads it.
func TestXcodeApp(t *testing.T) {
	if testing.Short() {
		t.Skip("builds an app with xcodebuild")
	}
	needIOSSDK(t, "iphonesimulator")
	if _, err := exec.LookPath("xcodebuild"); err != nil {
		t.Skip("xcodebuild isn't installed")
	}
	udid := bootedSimulator(t)
	base := t.TempDir()
	// The SDK layout Xcode finds vex in: bin/vex, here a copy of this test
	// binary, which acts as vex under that name.
	sdk := filepath.Join(base, "sdk")
	vex := filepath.Join(sdk, "bin", "vex")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(vex), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := copyExecutable(self, vex); err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(base, "hello")
	// Its own bundle, so no other run's app answers.
	bundle := fmt.Sprintf("dev.vex.xcodetest%d", os.Getpid())
	t.Cleanup(func() { exec.Command("xcrun", "simctl", "uninstall", udid, bundle).Run() })
	writeProject(t, project, map[string]string{
		"package.toml":                      "[package]\nname = \"hello\"\nversion = \"1.0.0+1\"\n",
		"main.vx":                           xcodeHello,
		"ios/main.m":                        xcodeMain,
		"ios/Base.xcconfig":                 "#include? \"Vex/Generated.xcconfig\"\n",
		"ios/App.xcodeproj/project.pbxproj": strings.ReplaceAll(xcodeProjectFile, "dev.vex.xcodetest", bundle),
	})
	ios := filepath.Join(project, "ios")
	derived := filepath.Join(base, "derived")
	arch := map[string]string{"arm64": "arm64", "x64": "x86_64"}[cc.Host().Arch]
	xcodebuild := func(config string, env ...string) (string, error) {
		cmd := exec.Command("xcodebuild", "-project", filepath.Join(ios, "App.xcodeproj"), "-scheme", "App",
			"-configuration", config, "-sdk", "iphonesimulator", "-destination", "generic/platform=iOS Simulator",
			"-derivedDataPath", derived, "ARCHS="+arch, "build")
		cmd.Dir = ios
		cmd.Env = append(os.Environ(), env...)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	// The first build of a fresh checkout, with vex found through VEX_ROOT
	// in the environment, writes Generated.xcconfig, which Xcode only
	// reads in the next build.
	out, err := xcodebuild("Debug", "VEX_ROOT="+sdk)
	if want := "error: " + filepath.Join(ios, "Vex", "Generated.xcconfig") + " changed"; err == nil || !strings.Contains(out, want) {
		t.Fatalf("first build: %v; output lacks %q:\n%s", err, want, out)
	}
	// What a tool such as vex run does before the first Xcode build
	// instead, so Xcode starts with the link flags and VEX_ROOT.
	if err := os.RemoveAll(filepath.Join(ios, "Vex")); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(vex, "build", "--xcode", "--platform", "iphonesimulator", "--archs", arch, "--configuration", "Debug", project)
	cmd.Env = append(os.Environ(), "PLATFORM_NAME=")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("vex build --xcode --platform: %v\n%s", err, out)
	}
	for _, c := range []struct{ config, want string }{{"Debug", "debug true\nanswer 42\n"}, {"Release", "debug false\nanswer 42\n"}} {
		out, err := xcodebuild(c.config)
		if err != nil || !strings.Contains(out, "** BUILD SUCCEEDED **") {
			t.Fatalf("xcodebuild %s: %v\n%s", c.config, err, out)
		}
		app := filepath.Join(derived, "Build", "Products", c.config+"-iphonesimulator", "App.app")
		if out, err := exec.Command("xcrun", "simctl", "install", udid, app).CombinedOutput(); err != nil {
			t.Fatalf("simctl install: %v\n%s", err, out)
		}
		got, err := launchApp(t, udid, bundle, c.want)
		if err != nil || got != c.want {
			t.Errorf("%s app printed %q, %v; want %q", c.config, got, err, c.want)
		}
	}
	plist := filepath.Join(derived, "Build", "Products", "Debug-iphonesimulator", "App.app", "Info.plist")
	version := func() string {
		name, _ := plistValue(plist, "CFBundleShortVersionString")
		build, _ := plistValue(plist, "CFBundleVersion")
		return name + " (" + build + ")"
	}
	if got := version(); got != "1.0.0 (1)" {
		t.Errorf("version %s, want 1.0.0 (1)", got)
	}
	// A new version needs only one build.
	writeProject(t, project, map[string]string{"package.toml": "[package]\nname = \"hello\"\nversion = \"1.2.0+7\"\n"})
	if out, err := xcodebuild("Debug"); err != nil || !strings.Contains(out, "** BUILD SUCCEEDED **") {
		t.Fatalf("xcodebuild with a new version: %v\n%s", err, out)
	}
	if got := version(); got != "1.2.0 (7)" {
		t.Errorf("version %s, want 1.2.0 (7)", got)
	}
	// With VEX_LINK = framework the app links App.framework, which the
	// embed phase copies into it, so a changed .vx file replaces only the
	// framework and needs one build.
	launch := func(want string) string {
		app := filepath.Join(derived, "Build", "Products", "Debug-iphonesimulator", "App.app")
		if out, err := exec.Command("xcrun", "simctl", "install", udid, app).CombinedOutput(); err != nil {
			t.Fatalf("simctl install: %v\n%s", err, out)
		}
		got, err := launchApp(t, udid, bundle, want)
		if err != nil {
			t.Errorf("simctl launch: %v\n%s", err, got)
		}
		return got
	}
	if out, err := xcodebuild("Debug", "VEX_LINK=framework"); err == nil || !strings.Contains(out, "Generated.xcconfig changed") {
		t.Fatalf("first framework build: %v\n%s", err, out)
	}
	if out, err := xcodebuild("Debug", "VEX_LINK=framework"); err != nil || !strings.Contains(out, "** BUILD SUCCEEDED **") || !strings.Contains(out, "Embedded ") {
		t.Fatalf("framework build: %v\n%s", err, out)
	}
	embedded := filepath.Join(derived, "Build", "Products", "Debug-iphonesimulator", "App.app", "Frameworks", "App.framework", "App")
	if got, err := exec.Command("otool", "-D", embedded).Output(); err != nil || !strings.Contains(string(got), "@rpath/App.framework/App") {
		t.Errorf("otool -D %s: %q, %v", embedded, got, err)
	}
	if got := launch("debug true\nanswer 42\n"); got != "debug true\nanswer 42\n" {
		t.Errorf("framework app printed %q", got)
	}
	runner := filepath.Join(derived, "Build", "Products", "Debug-iphonesimulator", "App.app", "App")
	writeProject(t, project, map[string]string{"main.vx": strings.ReplaceAll(xcodeHello, "=> 42", "=> 43")})
	out, err = xcodebuild("Debug", "VEX_LINK=framework")
	if err != nil || !strings.Contains(out, "** BUILD SUCCEEDED **") {
		t.Fatalf("framework build after an edit: %v\n%s", err, out)
	}
	if strings.Contains(out, "Ld "+runner) {
		t.Errorf("an edited .vx file relinked the app:\n%s", out)
	}
	if got := launch("debug true\nanswer 43\n"); got != "debug true\nanswer 43\n" {
		t.Errorf("edited framework app printed %q", got)
	}
	if err := os.WriteFile(filepath.Join(project, "main.vx"), []byte("fn main() {\n    foo()\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err = xcodebuild("Debug")
	if want := filepath.Join(project, "main.vx") + ":2:5: error: unknown function 'foo'"; err == nil || !strings.Contains(out, want) {
		t.Errorf("compile error: %v; output lacks %q:\n%s", err, want, out)
	}
}

// Copies the program [src] to [dst], hard-linking it when it can.
func copyExecutable(src, dst string) error {
	if err := os.Link(src, dst); err == nil {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// The last build phase sets the version in the built Info.plist, keeping
// its format, unless the source Info.plist hardcodes it.
func TestXcodeInfoPlist(t *testing.T) {
	if _, err := exec.LookPath("plutil"); err != nil {
		t.Skip("plutil isn't installed")
	}
	dir := t.TempDir()
	writeProject(t, dir, map[string]string{
		"package.toml":   "[package]\nname = \"hello\"\nversion = \"1.2.0+7\"\n",
		"ios/Info.plist": plistXML("CFBundleShortVersionString", "$(MARKETING_VERSION)", "CFBundleVersion", "3"),
	})
	ios := filepath.Join(dir, "ios")
	build := filepath.Join(dir, "build")
	built := filepath.Join(build, "App.app", "Info.plist")
	writeProject(t, build, map[string]string{"App.app/Info.plist": plistXML("CFBundleShortVersionString", "1.0.0", "CFBundleVersion", "3", "CFBundleName", "App")})
	if out, err := exec.Command("plutil", "-convert", "binary1", built).CombinedOutput(); err != nil {
		t.Fatalf("plutil: %v\n%s", err, out)
	}
	env := map[string]string{"TARGET_BUILD_DIR": build, "INFOPLIST_PATH": "App.app/Info.plist", "SRCROOT": ios, "INFOPLIST_FILE": "Info.plist"}
	run := func(v versionFlags) (int, string, string) {
		var stdout, stderr strings.Builder
		code := runXcodeInfoPlist("", v, func(k string) string { return env[k] }, &stdout, &stderr)
		return code, stdout.String(), stderr.String()
	}
	// CFBundleVersion is hardcoded in the source, so only the version name
	// changes.
	if code, out, errOut := run(versionFlags{}); code != exitOK || out != "Set CFBundleShortVersionString to 1.2.0 in "+built+"\n" {
		t.Fatalf("code %d, stdout %q, stderr %q", code, out, errOut)
	}
	check := func(key, want string) {
		t.Helper()
		if got, ok := plistValue(built, key); !ok || got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
	check("CFBundleShortVersionString", "1.2.0")
	check("CFBundleVersion", "3")
	check("CFBundleName", "App")
	if data, _ := os.ReadFile(built); !strings.HasPrefix(string(data), "bplist") {
		t.Errorf("the plist isn't binary any more")
	}
	if code, out, _ := run(versionFlags{}); code != exitOK || out != "" {
		t.Errorf("second run: code %d, stdout %q", code, out)
	}

	// A generated Info.plist has no source; flags replace the version.
	delete(env, "INFOPLIST_FILE")
	if code, out, errOut := run(versionFlags{name: "2.0.0", number: "42"}); code != exitOK || !strings.Contains(out, "CFBundleVersion to 42") {
		t.Fatalf("generated: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	check("CFBundleShortVersionString", "2.0.0")
	check("CFBundleVersion", "42")

	delete(env, "TARGET_BUILD_DIR")
	if code, _, errOut := run(versionFlags{}); code != exitError || !strings.Contains(errOut, "sets TARGET_BUILD_DIR and INFOPLIST_PATH") {
		t.Errorf("outside Xcode: code %d, stderr %q", code, errOut)
	}
}

// Returns an XML property list of the string keys and values [kv].
func plistXML(kv ...string) string {
	var b strings.Builder
	b.WriteString("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<!DOCTYPE plist PUBLIC \"-//Apple//DTD PLIST 1.0//EN\" \"http://www.apple.com/DTDs/PropertyList-1.0.dtd\">\n<plist version=\"1.0\">\n<dict>\n")
	for i := 0; i+1 < len(kv); i += 2 {
		fmt.Fprintf(&b, "\t<key>%s</key>\n\t<string>%s</string>\n", kv[i], kv[i+1])
	}
	b.WriteString("</dict>\n</plist>\n")
	return b.String()
}

// A flag an earlier build wrote and this one dropped, such as App.framework
// after VEX_LINK changes from framework to phase, needs another build.
func TestStaleFlags(t *testing.T) {
	framework := []string{"-framework", "App", "-force_load", "/p/Vex/libdemo-host.a", "-framework", "UIKit", "-lm"}
	phase := []string{"-framework", "UIKit", "-lm"}
	if !hasStaleFlags("-framework App -force_load /p/Vex/libdemo-host.a -framework UIKit -lm", framework, phase) {
		t.Errorf("framework to phase: no stale flags")
	}
	if hasStaleFlags("-framework UIKit -lm", framework, phase) {
		t.Errorf("settings already without the framework: stale flags")
	}
	if hasStaleFlags("-framework UIKit -lm", phase, framework) {
		t.Errorf("phase to framework: stale flags")
	}
}
