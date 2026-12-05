package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vex-language/vex-lang/compiler/cc"
	"github.com/vex-language/vex-lang/compiler/filelock"
)

func TestIOSBuildErrors(t *testing.T) {
	path := writeFile(t, "fn main() {}\n")
	if code, _, errOut := runCLI("build", path, "--target", "ios-arm64"); code != exitUsage || !strings.Contains(errOut, "build a static library with --archive") {
		t.Errorf("program: code %d, stderr %q", code, errOut)
	}
	if code, _, errOut := runCLI("build", path, "--target", "linux-arm64", "--min-os", "18.0"); code != exitUsage || !strings.Contains(errOut, "--min-os is for iOS, macOS and Android targets, not linux-arm64") {
		t.Errorf("linux: code %d, stderr %q", code, errOut)
	}
	if code, _, errOut := runCLI("build", path, "--target", "ios-arm64", "--archive", "--min-os", "eighteen"); code != exitUsage || !strings.Contains(errOut, `--min-os takes a version such as 18.0, not "eighteen"`) {
		t.Errorf("bad version: code %d, stderr %q", code, errOut)
	}
	if code, _, errOut := runCLI("run", "--target", "ios-sim-arm64", path); code != exitUsage || !strings.Contains(errOut, "vex run can't run a program for ios-sim-arm64") {
		t.Errorf("run: code %d, stderr %q", code, errOut)
	}
	if code, _, errOut := runCLI("run", "--target", "rp2040", path); code != exitUsage || !strings.Contains(errOut, "vex flash") {
		t.Errorf("run on a board: code %d, stderr %q", code, errOut)
	}
}

// Skips the test unless Xcode's SDK [sdk], such as iphonesimulator, is
// installed.
func needIOSSDK(t *testing.T, sdk string) {
	t.Helper()
	if cc.Host().OS != "macos" {
		t.Skip("iOS code is built on a Mac")
	}
	needCC(t)
	if err := exec.Command("xcrun", "--sdk", sdk, "--show-sdk-path").Run(); err != nil {
		t.Skip("Xcode's " + sdk + " SDK isn't installed")
	}
}

// Returns the platform and minimum OS version that the load commands of
// the archive [lib] record, as otool prints them, such as "2" and "18.0".
func buildVersion(t *testing.T, lib string) (platform, minos string) {
	t.Helper()
	out, err := exec.Command("xcrun", "otool", "-l", lib).Output()
	if err != nil {
		t.Fatalf("otool -l: %v", err)
	}
	_, rest, ok := strings.Cut(string(out), "cmd LC_BUILD_VERSION")
	if !ok {
		t.Fatalf("%s has no LC_BUILD_VERSION", lib)
	}
	for _, line := range strings.Split(rest, "\n")[:6] {
		f := strings.Fields(line)
		if len(f) == 2 && f[0] == "platform" {
			platform = f[1]
		}
		if len(f) == 2 && f[0] == "minos" {
			minos = f[1]
		}
	}
	return platform, minos
}

// Builds a library that uses vex:crypto, vex:net, vex:process and
// vex:sqlite for each iOS target, and checks the processor, platform and
// deployment target its object records.
func TestIOSArchives(t *testing.T) {
	needIOSSDK(t, "iphoneos")
	needIOSSDK(t, "iphonesimulator")
	src := `import "vex:crypto"
import "vex:net"
import "vex:process"
import "vex:sqlite"
import "vex:storage"

export fn app_hash() -> int => crypto.sha256("vex".toBytes()).len

fn main() {
    println(storage.dataDirectory())
}
`
	cases := []struct {
		target, minOS, arch, platform, minos string
	}{
		// Platform 2 is iOS and 7 the iOS Simulator.
		{"ios-arm64", "", "arm64", "2", "18.0"},
		{"ios-sim-arm64", "17.4", "arm64", "7", "17.4"},
		{"ios-sim-x64", "", "x86_64", "7", "18.0"},
	}
	for _, c := range cases {
		dir := t.TempDir()
		path := filepath.Join(dir, "app.vx")
		if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		lib := filepath.Join(dir, "libapp.a")
		args := []string{"build", path, "--target", c.target, "--archive", "-o", lib}
		if c.minOS != "" {
			args = append(args, "--min-os", c.minOS)
		}
		code, out, errOut := runCLI(args...)
		if code != exitOK || !strings.Contains(out, "Link it with: ") {
			t.Fatalf("%s: code %d, stdout %q, stderr %q", c.target, code, out, errOut)
		}
		if got, err := exec.Command("lipo", "-archs", lib).Output(); err != nil || strings.TrimSpace(string(got)) != c.arch {
			t.Errorf("%s: lipo -archs = %q, %v", c.target, got, err)
		}
		if platform, minos := buildVersion(t, lib); platform != c.platform || minos != c.minos {
			t.Errorf("%s: platform %s, minos %s; want %s, %s", c.target, platform, minos, c.platform, c.minos)
		}
	}
}

// The one simulator the tests may use: a device of their own, so they never
// touch simulators someone else set up or move another project's app to the
// background. It is created when missing and kept for later runs.
const testSimulator = "vex-temp-lang"

// Returns the identifier of the booted [testSimulator], creating and
// booting it when needed. Skips the test when no iOS runtime is
// installed.
func bootedSimulator(t *testing.T) string {
	t.Helper()
	// Test binaries of other packages or worktrees may run at once; the
	// lock keeps them from creating two devices.
	unlock, err := filelock.Lock(filepath.Join(os.TempDir(), testSimulator+".lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	udid, state := findSimulator(t)
	if udid == "" {
		runtime := latestIOSRuntime(t)
		out, err := exec.Command("xcrun", "simctl", "create", testSimulator, "iPhone 16", runtime).CombinedOutput()
		if err != nil {
			t.Skipf("creating simulator %s: %v\n%s", testSimulator, err, out)
		}
		udid, state = strings.TrimSpace(string(out)), "Shutdown"
	}
	if state != "Booted" {
		if out, err := exec.Command("xcrun", "simctl", "bootstatus", udid, "-b").CombinedOutput(); err != nil {
			t.Skipf("booting simulator %s: %v\n%s", testSimulator, err, out)
		}
	}
	return udid
}

// Returns the identifier and state of the device named [testSimulator],
// or "" when there is none.
func findSimulator(t *testing.T) (udid, state string) {
	t.Helper()
	out, err := exec.Command("xcrun", "simctl", "list", "devices", "--json").Output()
	if err != nil {
		t.Skip("simctl can't list simulators")
	}
	var list struct {
		Devices map[string][]struct {
			Name, UDID, State string
		}
	}
	if err := json.Unmarshal(out, &list); err != nil {
		t.Fatal(err)
	}
	for _, devices := range list.Devices {
		for _, d := range devices {
			if d.Name == testSimulator {
				return d.UDID, d.State
			}
		}
	}
	return "", ""
}

// Returns the identifier of the newest installed iOS runtime, skipping the
// test when there is none.
func latestIOSRuntime(t *testing.T) string {
	t.Helper()
	out, err := exec.Command("xcrun", "simctl", "list", "runtimes", "--json").Output()
	if err != nil {
		t.Skip("simctl can't list runtimes")
	}
	var list struct {
		Runtimes []struct {
			Identifier, Platform string
			IsAvailable          bool
		}
	}
	if err := json.Unmarshal(out, &list); err != nil {
		t.Fatal(err)
	}
	best := ""
	for _, r := range list.Runtimes {
		if r.Platform == "iOS" && r.IsAvailable {
			best = r.Identifier
		}
	}
	if best == "" {
		t.Skip("no iOS simulator runtime is installed")
	}
	return best
}

// The library run on the simulator: an export fn, a timer and the names
// of the target it was built for.
const simulatorApp = `import "vex:os"
import "vex:process"
import "vex:time"

var fired = 0

export fn app_add(a: int, b: int) -> int => a + b

export fn app_fired() -> int => fired

async fn later() {
    await time.sleep(30)
    fired += 1
    println("timer")
}

fn main() {
    println("setup {os.target} {os.isSimulator}")
    try os.run("true") catch e {
        println(e.message)
    }
    try process.start(["/bin/true"]) catch e {
        println(e)
    }
    later()
}
`

// The host sleeps on vex_wake_fd until the timer has fired.
const simulatorHost = `#include <poll.h>
#include <stdio.h>
#include "app.h"

int main(void) {
    vex_start();
    printf("add %lld\n", (long long)app_add(2, 3));
    int fd = vex_wake_fd();
    if (fd < 0) {
        printf("no descriptor\n");
        return 1;
    }
    for (;;) {
        vex_poll();
        if (app_fired()) break;
        struct pollfd p = {fd, POLLIN, 0};
        if (poll(&p, 1, 5000) != 1) {
            printf("not woken\n");
            return 1;
        }
    }
    printf("done\n");
    return 0;
}
`

// Builds [app] as a static library for the simulator, links it into the
// C host [host] with Xcode's clang and runs it on [testSimulator]
// [udid] with [env], returning what it printed to stdout.
func runOnSimulator(t *testing.T, udid, app, host string, env ...string) string {
	t.Helper()
	target := cc.Target{OS: "ios", Arch: cc.Host().Arch, Simulator: true}
	cpu := map[string]string{"arm64": "arm64", "x64": "x86_64"}[target.Arch]
	dir := t.TempDir()
	path := filepath.Join(dir, "app.vx")
	if err := os.WriteFile(path, []byte(app), 0o644); err != nil {
		t.Fatal(err)
	}
	lib := filepath.Join(dir, "libapp.a")
	code, out, errOut := runCLI("build", path, "--target", target.String(), "--archive", "-o", lib)
	if code != exitOK {
		t.Fatalf("build: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	_, links, _ := strings.Cut(out, "Link it with: ")
	src := filepath.Join(dir, "host.c")
	if err := os.WriteFile(src, []byte(host), 0o644); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "host")
	args := append([]string{"--sdk", "iphonesimulator", "clang", "-target", cpu + "-apple-ios" + cc.DefaultIOSMinOS + "-simulator", "-o", exe, src, lib}, strings.Fields(links)...)
	if out, err := exec.Command("xcrun", args...).CombinedOutput(); err != nil {
		t.Fatalf("building the host: %v\n%s", err, out)
	}
	cmd := exec.Command("xcrun", "simctl", "spawn", udid, exe)
	cmd.Env = os.Environ()
	for _, e := range env {
		// simctl passes variables with this prefix to the program.
		cmd.Env = append(cmd.Env, "SIMCTL_CHILD_"+e)
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	got, err := cmd.Output()
	if err != nil {
		t.Fatalf("running on the simulator: %v\n%s%s", err, got, stderr.String())
	}
	return string(got)
}

// Runs libraries on the iOS Simulator: export fns, timers, vex_wake_fd,
// isolates, callbacks from C threads and sockets, and the collector
// scanning from frames other than the one that called vex_start.
func TestIOSSimulator(t *testing.T) {
	if testing.Short() {
		t.Skip("runs programs on the simulator")
	}
	needIOSSDK(t, "iphonesimulator")
	udid := bootedSimulator(t)
	got := runOnSimulator(t, udid, simulatorApp, simulatorHost)
	want := "setup Target.ios true\ncan't run 'true': iOS apps can't start other programs\nvex:process can't start programs on iOS\nadd 5\ntimer\ndone\n"
	if got != want {
		t.Errorf("simulator app:\n got %q\nwant %q", got, want)
	}
	if got, want := runOnSimulator(t, udid, wakeApp, wakeHost), "setup\ntimer\nisolate 0\ncallback 7\nsocket hello\nwoken a few times\n"; got != want {
		t.Errorf("wake app:\n got %q\nwant %q", got, want)
	}
	if got, want := runOnSimulator(t, udid, libraryApp, libraryHost, "VEX_GC_STRESS=1"), "setup\nstarted: 0\ntick 1: 90\ntick 2: 90\ntick 3: 90\ndone: 3\n"; got != want {
		t.Errorf("library app:\n got %q\nwant %q", got, want)
	}
}

// A package's [c], [c.ios] and [c.ios-sim-arm64] sections, with
// Objective-C under automatic reference counting, are compiled for each
// iOS target and deployment target into objects of their own in the build
// cache.
func TestIOSPackageC(t *testing.T) {
	needIOSSDK(t, "iphoneos")
	needIOSSDK(t, "iphonesimulator")
	useCache(t)
	build := filepath.Join(t.TempDir(), "build")
	t.Setenv("VEX_BUILD_CACHE", build)
	base := t.TempDir()
	writeProject(t, base, map[string]string{
		"widgets/package.toml": "[package]\nname = \"widgets\"\nversion = \"0.1.0\"\n\n[c]\nsources = [\"common.c\"]\n\n" +
			"[c.ios]\nsources = [\"glue.m\"]\nframeworks = [\"Foundation\"]\n\n[c.ios-sim-arm64]\nflags = [\"-DWIDGETS_SIM=1\"]\n\n" +
			"[c.macos]\nsources = [\"missing.c\"]\n",
		"widgets/common.c": "#include <stdint.h>\n#ifndef WIDGETS_SIM\n#define WIDGETS_SIM 0\n#endif\nint64_t widgets_sim(void) { return WIDGETS_SIM; }\n",
		"widgets/glue.m": "#import <Foundation/Foundation.h>\n#include <stdint.h>\n#if !__has_feature(objc_arc)\n#error needs ARC\n#endif\n" +
			"int64_t widgets_count(void) { NSArray *a = @[@1, @2]; __weak NSArray *w = a; return w.count; }\n",
		"widgets/widgets.vx": "extern fn widgets_sim() -> int\nextern fn widgets_count() -> int\n\npub fn describe() -> int => widgets_sim() * 10 + widgets_count()\n",
		"app/package.toml":   "[package]\nname = \"app\"\nversion = \"0.1.0\"\n\n[dependencies]\nwidgets = { path = \"../widgets\" }\n",
		"app/main.vx":        "import \"package:widgets\"\n\nexport fn app_describe() -> int => widgets.describe()\n\nfn main() {}\n",
	})
	app := filepath.Join(base, "app")
	for _, args := range [][]string{
		{"--target", "ios-sim-arm64"},
		{"--target", "ios-sim-arm64", "--min-os", "17.0"},
		{"--target", "ios-arm64"},
	} {
		lib := filepath.Join(t.TempDir(), "libapp.a")
		code, out, errOut := runCLI(append([]string{"build", app, "--archive", "-o", lib}, args...)...)
		if code != exitOK || !strings.Contains(out, "-framework Foundation") {
			t.Fatalf("%q: code %d, stdout %q, stderr %q", args, code, out, errOut)
		}
	}
	if glue, common := cached(t, build, "pkg-widgets-glue-*.o"), cached(t, build, "pkg-widgets-common-*.o"); len(glue) != 3 || len(common) != 3 {
		t.Errorf("objects: %q %q", glue, common)
	}
}

// A shared library for iOS links what a package's Objective-C needs: the
// frameworks of its [c.ios] section, Foundation and the Objective-C
// runtime, which a static library reports for the host to link.
func TestIOSSharedPackageC(t *testing.T) {
	needIOSSDK(t, "iphoneos")
	needIOSSDK(t, "iphonesimulator")
	useCache(t)
	t.Setenv("VEX_BUILD_CACHE", filepath.Join(t.TempDir(), "build"))
	base := t.TempDir()
	writeProject(t, base, map[string]string{
		"widgets/package.toml": "[package]\nname = \"widgets\"\nversion = \"0.1.0\"\n\n[c.ios]\nsources = [\"glue.m\"]\nframeworks = [\"UIKit\"]\n",
		"widgets/glue.m": "#import <UIKit/UIKit.h>\n#include <stdint.h>\n" +
			"int64_t widgets_count(void) { return UIScreen.mainScreen.scale > 0 ? @[@1, @2].count : 0; }\n",
		"widgets/widgets.vx": "extern fn widgets_count() -> int\n\npub fn count() -> int => widgets_count()\n",
		"app/package.toml":   "[package]\nname = \"app\"\nversion = \"0.1.0\"\n\n[dependencies]\nwidgets = { path = \"../widgets\" }\n",
		"app/main.vx":        "import \"package:widgets\"\n\nexport fn app_count() -> int => widgets.count()\n\nfn main() {}\n",
	})
	app := filepath.Join(base, "app")
	for _, target := range []string{"ios-sim-arm64", "ios-arm64", "ios-sim-x64"} {
		dir := t.TempDir()
		code, out, errOut := runCLI("build", app, "--target", target, "--archive", "-o", filepath.Join(dir, "libapp.a"))
		if code != exitOK || !strings.Contains(out, "Link it with: -framework UIKit -framework Foundation -lobjc -lm\n") {
			t.Fatalf("%s archive: code %d, stdout %q, stderr %q", target, code, out, errOut)
		}
		lib := filepath.Join(dir, "libapp.dylib")
		if code, out, errOut := runCLI("build", app, "--target", target, "--shared", "-o", lib); code != exitOK {
			t.Fatalf("%s: code %d, stdout %q, stderr %q", target, code, out, errOut)
		}
		got, err := exec.Command("otool", "-L", lib).Output()
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"@rpath/libapp.dylib", "UIKit.framework/UIKit", "Foundation.framework/Foundation", "/usr/lib/libobjc"} {
			if !strings.Contains(string(got), want) {
				t.Errorf("%s: otool -L doesn't list %s:\n%s", target, want, got)
			}
		}
	}
}

// --min-os sets the deployment target of a Mac program too.
func TestMacMinOS(t *testing.T) {
	if cc.Host().OS != "macos" {
		t.Skip("Mac programs are built on a Mac")
	}
	needCC(t)
	path := writeFile(t, "fn main() {\n    println(\"hi\")\n}\n")
	exe := filepath.Join(t.TempDir(), "app")
	if code, out, errOut := runCLI("build", path, "--min-os", "13.0", "-o", exe); code != exitOK {
		t.Fatalf("code %d, stdout %q, stderr %q", code, out, errOut)
	}
	// Platform 1 is macOS.
	if platform, minos := buildVersion(t, exe); platform != "1" || minos != "13.0" {
		t.Errorf("platform %s, minos %s", platform, minos)
	}
}
