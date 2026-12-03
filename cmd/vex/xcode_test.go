package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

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
		"IPHONEOS_DEPLOYMENT_TARGET": "17.0", "MACOSX_DEPLOYMENT_TARGET": "14.0",
	}
	s := xcodeEnv(func(k string) string { return env[k] })
	if want := (xcodeSettings{"macosx", "arm64", "Release", "14.0", "/p/macos", true}); s != want {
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
		"ENABLE_USER_SCRIPT_SANDBOXING": "NO", "IS_MACCATALYST": "NO",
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
	if ig, err := os.ReadFile(filepath.Join(out, ".gitignore")); err != nil || string(ig) != "# Written by vex build --xcode.\n/Generated.xcconfig\n/libhello.a\n/hello.h\n/.vex-*\n" {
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

	// Without Xcode's deployment target the app's own is used, and new
	// version settings need another build, as link flags do.
	t.Setenv("IPHONEOS_DEPLOYMENT_TARGET", "")
	code, _, errOut = runCLI("build", "--xcode", "--build-name", "2.0.0", "--build-number", "9")
	if code != exitError || !strings.Contains(errOut, "build again") {
		t.Fatalf("new version: code %d, stderr %q", code, errOut)
	}
	if platform, minos := buildVersion(t, lib); platform != "7" || minos != "16.0" {
		t.Errorf("default deployment target: platform %s, minos %s", platform, minos)
	}
	if data, err := os.ReadFile(config); err != nil || !strings.Contains(string(data), "MARKETING_VERSION = 2.0.0\nCURRENT_PROJECT_VERSION = 9\n") {
		t.Errorf("new version: %v\n%s", err, data)
	}
	t.Setenv("MARKETING_VERSION", "2.0.0")
	t.Setenv("CURRENT_PROJECT_VERSION", "9")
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
		A10000000000000000000021 /* Sources */ = {isa = PBXSourcesBuildPhase; buildActionMask = 2147483647; files = (A1000000000000000000000B); runOnlyForDeploymentPostprocessing = 0; };
		A10000000000000000000022 /* Frameworks */ = {isa = PBXFrameworksBuildPhase; buildActionMask = 2147483647; files = (); runOnlyForDeploymentPostprocessing = 0; };
		A10000000000000000000030 /* App */ = {isa = PBXNativeTarget; buildConfigurationList = A10000000000000000000041; buildPhases = (A10000000000000000000020, A10000000000000000000021, A10000000000000000000022); buildRules = (); dependencies = (); name = App; productName = App; productReference = A1000000000000000000000D; productType = "com.apple.product-type.application"; };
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
// export fn.
const xcodeMain = `#include <stdio.h>
#include "hello.h"

int main(int argc, char **argv) {
    vex_start();
    printf("answer %lld\n", (long long)hello_answer());
    fflush(stdout);
    return 0;
}
`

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
		"package.toml":                      "[package]\nname = \"hello\"\n",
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
		got, err := exec.Command("xcrun", "simctl", "launch", "--console-pty", "--terminate-running-process", udid, bundle).Output()
		// simctl adds a line naming the process, before or after the app's.
		var lines []string
		for _, line := range strings.SplitAfter(strings.ReplaceAll(string(got), "\r\n", "\n"), "\n") {
			if !strings.HasPrefix(line, bundle+": ") {
				lines = append(lines, line)
			}
		}
		if err != nil || strings.Join(lines, "") != c.want {
			t.Errorf("%s app printed %q, %v; want %q", c.config, got, err, c.want)
		}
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
