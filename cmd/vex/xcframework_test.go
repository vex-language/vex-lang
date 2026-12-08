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

func TestXCFrameworkPlatforms(t *testing.T) {
	got, err := xcframeworkPlatforms("")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, p := range got {
		var group []string
		for _, target := range p {
			group = append(group, target.String())
		}
		names = append(names, strings.Join(group, "+"))
	}
	if want := []string{"ios-arm64", "ios-sim-arm64+ios-sim-x64", "macos-arm64+macos-x64"}; !slices.Equal(names, want) {
		t.Errorf("default slices %v, want %v", names, want)
	}
	if got, err := xcframeworkPlatforms("macos-arm64, ios-sim-arm64,macos-arm64"); err != nil || len(got) != 2 || got[0][0].String() != "ios-sim-arm64" || len(got[1]) != 1 {
		t.Errorf("narrowed: %v %v", got, err)
	}
	if _, err := xcframeworkPlatforms("ios-arm64,android-arm64"); err == nil || !strings.Contains(err.Error(), "not one for android-arm64") {
		t.Errorf("android: %v", err)
	}
	for _, tt := range []struct{ out, want string }{
		{"", "app.xcframework"},
		{"dist/", filepath.Join("dist", "app.xcframework")},
		{"dist/App", "dist/App.xcframework"},
		{"App.xcframework", "App.xcframework"},
	} {
		if got := xcframeworkFile(tt.out, "app"); got != tt.want {
			t.Errorf("xcframeworkFile(%q) = %q, want %q", tt.out, got, tt.want)
		}
	}
}

func TestXCFrameworkFlagErrors(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "app.vx")
	if err := os.WriteFile(src, []byte("fn main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := runCLI("build", src, "--xcframework"); code != exitUsage || !strings.Contains(errOut, "add --archive or --shared") {
		t.Errorf("without a library: %d %q", code, errOut)
	}
	if runtime.GOOS != "darwin" {
		return
	}
	if code, _, errOut := runCLI("build", src, "--archive", "--xcframework", "--target", "linux-x64"); code != exitUsage || !strings.Contains(errOut, "not one for linux-x64") {
		t.Errorf("Linux target: %d %q", code, errOut)
	}
}

// Builds xcframeworks with every default slice, and with narrowed ones,
// and checks each slice's processors and the header and module map.
func TestXCFramework(t *testing.T) {
	needCC(t)
	if runtime.GOOS != "darwin" {
		t.Skip("xcframeworks are built on a Mac")
	}
	if _, err := exec.LookPath("xcodebuild"); err != nil {
		t.Skip("Xcode isn't installed")
	}
	if exec.Command("xcrun", "--sdk", "iphonesimulator", "--show-sdk-path").Run() != nil {
		t.Skip("Xcode has no iOS SDK")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "app.vx")
	if err := os.WriteFile(src, []byte("export fn app_value() -> int => 7\n\nfn main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "dist", "App.xcframework")
	code, stdout, errOut := runCLI("build", src, "--archive", "--xcframework", "-o", out)
	if code != exitOK || !strings.HasPrefix(stdout, "Built "+out+" for ios-arm64, ios-sim-arm64 + ios-sim-x64, macos-arm64 + macos-x64") || !strings.Contains(stdout, "Link it with: ") {
		t.Fatalf("archive: code %d, stdout %q, stderr %q", code, stdout, errOut)
	}
	for slice, archs := range map[string]string{"ios-arm64": "arm64", "ios-arm64_x86_64-simulator": "arm64 x86_64", "macos-arm64_x86_64": "arm64 x86_64"} {
		lib := filepath.Join(out, slice, "libapp.a")
		got, err := exec.Command("lipo", "-archs", lib).Output()
		fields := strings.Fields(string(got))
		slices.Sort(fields)
		if err != nil || strings.Join(fields, " ") != archs {
			t.Errorf("%s: %q %v, want %s", slice, got, err, archs)
		}
		header, err := os.ReadFile(filepath.Join(out, slice, "Headers", "app", "app.h"))
		if err != nil || !strings.Contains(string(header), "int64_t app_value(void);") {
			t.Errorf("%s header: %v", slice, err)
		}
		if mm, err := os.ReadFile(filepath.Join(out, slice, "Headers", "app", "module.modulemap")); err != nil || !strings.Contains(string(mm), "module app {") {
			t.Errorf("%s module map: %q %v", slice, mm, err)
		}
	}
	plist, err := os.ReadFile(filepath.Join(out, "Info.plist"))
	if err != nil || !strings.Contains(string(plist), "<string>simulator</string>") {
		t.Errorf("Info.plist: %v\n%s", err, plist)
	}
	// A second build replaces the first; --target narrows the slices and
	// --min-os sets the iOS deployment target.
	code, stdout, errOut = runCLI("build", src, "--shared", "--xcframework", "--target", "ios-arm64,macos-arm64", "--min-os", "17.0", "-o", out)
	if code != exitOK || !strings.HasPrefix(stdout, "Built "+out+" for ios-arm64, macos-arm64,") {
		t.Fatalf("shared: code %d, stdout %q, stderr %q", code, stdout, errOut)
	}
	entries, _ := os.ReadDir(out)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if !slices.Equal(names, []string{"Info.plist", "ios-arm64", "macos-arm64"}) {
		t.Errorf("slices %v", names)
	}
	info, err := exec.Command("otool", "-l", filepath.Join(out, "ios-arm64", "libapp.dylib")).Output()
	if err != nil || !strings.Contains(string(info), "minos 17.0") {
		t.Errorf("deployment target: %v", err)
	}
}
