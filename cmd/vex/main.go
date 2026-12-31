// Command vex is the compiler and toolchain for the Vex language.
package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"

	"github.com/vex-language/vex-lang/compiler/ast"
	"github.com/vex-language/vex-lang/compiler/cc"
	"github.com/vex-language/vex-lang/compiler/diag"
	"github.com/vex-language/vex-lang/compiler/extensions"
	"github.com/vex-language/vex-lang/compiler/lexer"
	"github.com/vex-language/vex-lang/compiler/modules"
	"github.com/vex-language/vex-lang/compiler/parser"

	"github.com/vex-language/vex-lang/compiler/panics"
)

// Exit codes returned by the command.
const (
	exitOK    = 0
	exitError = 1
	exitUsage = 2
	// A bug in vex itself, as sysexits' EX_SOFTWARE; programs that vex run
	// starts keep their own codes.
	exitInternal = 70
)

// Where bugs in vex are reported.
const issuesURL = "https://github.com/vex-language/vex-lang/issues"

// A subcommand such as `vex version`.
type command struct {
	name  string
	args  string
	short string
	run   func(args []string, stdout, stderr io.Writer) int

	// More about the command, for `vex help <command>`.
	help string
}

// The flags and variables that choose how a program is compiled.
const modeHelp = `  --debug           compile without optimizations and with debug information
                    (-O0 -g) instead of -O3
  --opt level       the C optimization level, 0 to 3, in place of -O3 or
                    --debug's -O0; --debug still decides os.isDebug, stack
                    traces and debug information, e.g. --debug --opt 2
  --sanitize=list   build in sanitizers that stop the program at memory and
                    other errors: address, undefined and thread, e.g.
                    --sanitize=address,undefined
  -v, --verbose     print to stderr, on lines starting vex:, the C compiler
                    chosen and why, each command the build runs, how long it
                    took and the program started; in a project an extension
                    claims, the hand-off and the variables it passes, with
                    --verbose and VEX_VERBOSE=1 passed on to the extension

Environment:
  CC                the C compiler (default: the clang of the Vex SDK, found
                    next to vex in toolchain/bin, then clang, cc or gcc)
  VEX_CFLAGS        more flags for the C compiler, after the others, so they
                    can override them, e.g. VEX_CFLAGS="-march=native"
`

// More about the programs in a package's bench folder, for `vex help run`.
const benchHelp = `
Bench programs: a file bench/<name>.vx, or a folder bench/<name>/, beside a
package's package.toml is a program that belongs to the package as its tests
do: it sees internal names, can implement the package's sealed interfaces,
and can import "package:<name>" and "test/support". vex run bench/<name>.vx
builds it as vex build does, so os.isDebug is false and stack traces are left
out; --debug builds it for debugging. vex build bench/<name>.vx -o out
writes it. Nothing else compiles bench/, and vex test skips it.
`

// More about `vex build --xcode`.
const xcodeHelp = `
Xcode: an app's Run Script build phase runs "$VEX_ROOT/bin/vex" build --xcode.
It reads PLATFORM_NAME (iphoneos, iphonesimulator or macosx), ARCHS,
CONFIGURATION, IPHONEOS_DEPLOYMENT_TARGET or MACOSX_DEPLOYMENT_TARGET, and
SRCROOT, above which the nearest package.toml names the project unless a
folder is given. It builds each architecture, joins them with lipo, and writes
lib<name>.a, <name>.h and Generated.xcconfig (VEX_ROOT, VEX_PROJECT,
OTHER_LDFLAGS, LIBRARY_SEARCH_PATHS, HEADER_SEARCH_PATHS, MARKETING_VERSION,
CURRENT_PROJECT_VERSION and VEX_IOS_DEPLOYMENT_TARGET) into $SRCROOT/Vex,
normally ios/Vex, rewriting only what changed. A configuration named like
Debug builds as vex run does: os.isDebug true and stack traces, still -O3.
The VEX_OPT build setting, 0 to 3 (default 3), sets the optimization level of
any configuration, such as VEX_OPT = 0 for faster Debug builds.
Errors print as path:line:col: error: message, for Xcode's Issue navigator.
Include the file from a committed .xcconfig with
#include? "Vex/Generated.xcconfig" (or "Generated.xcconfig" beside it in
Vex/, whose other files stay tracked). MARKETING_VERSION is package.toml's
version without its +N build number, which is CURRENT_PROJECT_VERSION;
--build-name and --build-number replace them. VEX_IOS_DEPLOYMENT_TARGET is
the iOS version the app's [app] table or its packages' [platforms] ask for,
and the deployment target when IPHONEOS_DEPLOYMENT_TARGET isn't set. When
the link flags change, the build stops and asks to build again; a new
version doesn't, and a new deployment target warns that it applies from the
next build. Set ENABLE_USER_SCRIPT_SANDBOXING = NO. Xcode runs the vex
VEX_ROOT names, so when a package's vex = "..." constraint needs a newer
one, run vex build --xcode once with it to write Generated.xcconfig again.
Outside Xcode, give the settings as flags, as tools do before the first
build:
  --platform name       iphoneos, iphonesimulator or macosx
  --archs list          such as arm64 or "arm64 x86_64"
  --configuration name  such as Debug or Release
  --min-os version      the deployment target

Info.plist: a second Run Script phase, placed last with input file
$(TARGET_BUILD_DIR)/$(INFOPLIST_PATH), runs "$VEX_ROOT/bin/vex" build
--xcode-info-plist. It sets CFBundleShortVersionString and CFBundleVersion in
the built Info.plist to the app's version where they differ, so a version
bump needs one build, and leaves alone a key the source Info.plist at
$(SRCROOT)/$(INFOPLIST_FILE) sets to a literal value.

App info: vex build --print-app-info --json [project folder] prints the
app's versionName, buildNumber, ios, androidMin, androidTarget and
androidCompile as JSON, resolved from package.toml and its packages,
leaving out what nothing sets, and builds nothing. The sections of
package.toml that packages own (owns = ["assets"] in a package) are under
"sections", by section name, with the owning package and the values.
"packages" lists every package of the build, sorted by name, with its
name, version, absolute folder, source (path, git or sdk), owns, its
[native.ios] and [native.android] sections, and the other sections its
own package.toml writes. --build-name and --build-number replace the
version here too.
`

// More about `vex build --gradle`.
const gradleHelp = `
Gradle: an Android app's build runs, for each variant, before it merges
native libraries:
  <vex> build --gradle [project folder] -o <jniLibs folder> --abis <list>
      --min-os <minSdk> --build-type <name> [--lib-name name]
It builds <jniLibs folder>/<abi>/lib<name>.so for each ABI in --abis, from
arm64-v8a, armeabi-v7a and x86_64 (default: all three), for the API level
--min-os gives (default: the android-min of the app's [platforms] and its
packages', else 26). A build type named like debug builds as --debug does,
with os.isDebug true and stack traces; others are release builds. A release
build's stdout and stderr stay where they are unless the app's [app] table
has release-logs = true; a debug build always sends them to logcat. The name
is --lib-name, else the package name. The project is the folder given, else
the nearest package.toml at or above the current folder. Only libraries that
changed are rewritten, and those of ABIs no longer asked for are removed.
--opt and --traces work as in other builds.
`

// More about `vex build --target`.
const targetHelp = `
Cross builds: os.target, os.arch and the [c.<target>] sections of
package.toml follow --target.
  macos-*           built on a Mac, for either processor, by Apple's clang
  linux-*           a static program with musl, built by clang and lld from a
                    sysroot: musl's usr/include and usr/lib, compiler-rt's
                    libclang_rt.builtins.a (or GCC's libgcc.a), and OpenSSL's
                    libcrypto.a for vex:crypto. Alpine's musl-dev, compiler-rt,
                    openssl-dev and openssl-libs-static packages for the
                    target, unpacked into one folder, make one. The Linux
                    SDKs bundle one for the other 64-bit processor in
                    toolchain/sysroots. On a Mac, get lld with brew install
                    lld.
  linux-armv7       32-bit ARM with hardware floating point (ARMv7-A, VFPv3),
                    such as a Raspberry Pi 2 or later running a 32-bit system
  windows-x64       on another system, set CC to the clang of LLVM-MinGW
  ios-arm64         an iPhone or iPad, built on a Mac with Xcode's iOS SDK
  ios-sim-arm64     the iOS Simulator on Apple silicon, or on an Intel Mac
  ios-sim-x64       (x64), with the simulator SDK. iOS builds a library
                    only, never a program: use --archive, --shared,
                    --reloadable or --xcode, and Xcode builds the app.
                    os.target is ios, and os.isSimulator is true in a
                    simulator build. By platform design an iOS app can't
                    start other programs, so vex:process, os.run and
                    os.output throw there
  android-arm64     Android phones and tablets (arm64-v8a), older 32-bit
  android-armv7     ones (armeabi-v7a) and the x86-64 emulator (x86_64),
  android-x64       built by the clang of the Android NDK, found through
                    ANDROID_NDK_HOME, ANDROID_NDK_ROOT, the newest stable
                    one in $ANDROID_HOME/ndk or Android Studio's SDK.
                    --min-os is the API level (default: android-min of the
                    app's [platforms], else 26). --shared builds lib<name>.so
                    for System.loadLibrary, with 16 KB pages; its stdout and
                    stderr go to logcat, tagged with its name. A program runs
                    from adb shell, and tests run on a device with vex test
                    --target. os.target is android. vex:net, vex:http and
                    vex:crypto link OpenSSL from the SDK's
                    toolchain/sysroots/<target>, or the folder --sysroot or
                    VEX_SYSROOT_ANDROID_ARM64 (..._ARMV7, ..._X64) names,
                    such as one tools/android-openssl.sh builds
  rp2040            experimental: a Raspberry Pi Pico's RP2040, with no
                    operating system, as <out>.elf, or with -o <name>.uf2
                    as a UF2 file for its USB boot loader (see vex help
                    flash). Needs clang, lld and
                    compiler-rt's builtins for ARMv6-M, which
                    tools/mcu-sysroot.sh <dir> builds; name the folder with
                    --sysroot or VEX_SYSROOT_ARMV6M. The console is UART0
                    (GP0, 115200 baud). Files, isolates and running programs
                    aren't available; vex:mmio (registers and interrupts) and
                    vex:rp2040 (pins and alarms) are only available here.
  mps2-an385        the same runtime on the board QEMU emulates
                    (qemu-system-arm -M mps2-an385 -semihosting), for tests
`

var commands []command

func init() {
	commands = []command{
		{"new", "[--lib | --template name] <name>", "Create a project", runNew, newHelp},
		{"run", "[flags] [file or folder] [-- args]", "Compile and run a program", runRun,
			"Flags, before the program:\n" + modeHelp + benchHelp},
		{"build", "[file or folder] [-o out] [flags]", "Build a native executable or library", runBuild,
			"Flags:\n  -o out            where to write the program (default: its name); missing\n" +
				"                    folders are created, and a name ending in / is a folder\n" +
				"  --archive         build a static library, lib<name>.a, and its C header\n" +
				"                    <name>.h, for a host app such as an iOS or Android one;\n" +
				"                    for Windows it is linked with LLVM-MinGW\n" +
				"  --shared          build a shared library, lib<name>.dylib, lib<name>.so or\n" +
				"                    <name>.dll, and its C header; it exports the runtime's\n" +
				"                    entry points, export fns and [c] exports\n" +
				"  --reloadable      for macOS and iOS: a shared library, lib<name>.dylib, that\n" +
				"                    a running app replaces to reload the code, a static\n" +
				"                    library of the [c] host sources, lib<name>-host.a, that\n" +
				"                    the app links with -force_load, and the C header\n" +
				"  --xcframework     with --archive or --shared, on a Mac with Xcode: build the\n" +
				"                    library for ios-arm64, ios-sim-arm64 and ios-sim-x64,\n" +
				"                    macos-arm64 and macos-x64, or the comma-separated\n" +
				"                    --target list, and join them into <name>.xcframework\n" +
				"                    with the header and a module map; --min-os 17.0 sets\n" +
				"                    the iOS slices' deployment target, and\n" +
				"                    --min-os ios=17.0,macos=14.0 the Mac's too (default:\n" +
				"                    18.0 for iOS, 13.0 for macOS)\n" +
				"  --emit-api file   write the package's pub API as JSON to file, or to standard\n" +
				"                    output for -, and build nothing unless -o, --archive,\n" +
				"                    --shared, --reloadable, --xcframework, --xcode or\n" +
				"                    --gradle is given too; vex doc --json prints the same\n" +
				"  --traces          list the calls that led to a runtime error; on with --debug\n" +
				"  --target os-arch  the system to build for: linux-x64, linux-arm64,\n" +
				"                    linux-armv7, macos-arm64, macos-x64, windows-x64,\n" +
				"                    ios-arm64, ios-sim-arm64, ios-sim-x64, android-arm64,\n" +
				"                    android-armv7, android-x64, or the boards rp2040 and\n" +
				"                    mps2-an385 (default: this one)\n" +
				"  --min-os version  the oldest iOS or macOS version the code runs on, such\n" +
				"                    as 17.0 (default: 18.0 for iOS, clang's for macOS), or\n" +
				"                    the Android API level, such as 24 (default: 26)\n" +
				"  --sysroot dir     the C library of a Linux target, or OpenSSL for an\n" +
				"                    Android one (see below)\n" +
				"  --heap size       the heap of a board, such as 128k (default 64k)\n" +
				"  --xcode           build an Xcode app's library, header and Generated.xcconfig\n" +
				"                    into ios/Vex, in a Run Script build phase (see below);\n" +
				"                    VEX_RELOADABLE=YES or --reloadable builds a reloadable\n" +
				"                    library and its host library instead. VEX_LINK picks how\n" +
				"                    the app links the code: static (-l<name>, the default),\n" +
				"                    phase (the project's Frameworks phase links lib<name>.a,\n" +
				"                    so Xcode relinks when it changes) or framework (an iOS\n" +
				"                    App.framework, which a later phase running\n" +
				"                    vex build --xcode-embed copies into the app and signs,\n" +
				"                    so a .vx change relinks nothing)\n" +
				"  --gradle          build an Android app's lib<name>.so for each ABI into the\n" +
				"                    jniLibs folder -o names, in a Gradle task (see below)\n" + modeHelp +
				"  VEX_SYSROOT_LINUX_ARM64, VEX_SYSROOT_LINUX_ARMV7, VEX_SYSROOT_LINUX_X64\n" +
				"                    the sysroot of a Linux target when --sysroot isn't given\n" +
				"                    (default: the SDK's, in toolchain/sysroots)\n" +
				"  VEX_SYSROOT_ANDROID_ARM64, VEX_SYSROOT_ANDROID_ARMV7, VEX_SYSROOT_ANDROID_X64\n" +
				"                    OpenSSL for an Android target when --sysroot isn't given\n" +
				"                    (default: the SDK's, in toolchain/sysroots)\n" +
				"\nWith --debug, a debugger such as lldb or gdb shows the Vex source: set\nbreakpoints by .vx line (breakpoint set --file app.vx --line 12) and step from\nstatement to statement. The generated C is kept next to the program as\n<out>.c, for the code that comes from no statement, such as the runtime.\n" +
				"\nRuntime errors show their source line. Stack traces, on for vex run and vex\ntest, cost time in programs made of many small calls, so a build leaves them\nout unless --traces or --debug is given.\n" +
				"\nos.isDebug is true with --debug, as in vex run and vex test, and false\notherwise, so code in if os.isDebug { ... } is left out of the program.\n" +
				"\nA library has no C main. Its host calls vex_start() once, which runs main on\nthe calling thread and returns, or else the first call of an export fn does\nthe same, then vex_poll() from its run loop, which runs\nthe tasks and timers that are ready, or vex_poll_until(deadline) to stop between\ntasks once a frame's time is up. The header declares them and the\nprogram's export fn functions, and vex_wake_fd(), a descriptor the host can\nsleep on until vex_poll has work, and vex_collect_idle(deadline), which\ncollects garbage between frames when the pause fits before the deadline.\nFor a static library, vex build prints the libraries the host links with it,\nsuch as -lm.\nFor Windows, link with -Wl,--whole-archive before the library and\n-Wl,--no-whole-archive after it when its C has code nothing calls, such as a\nconstructor.\n" + xcodeHelp + gradleHelp + targetHelp},
		{"deploy", "[file or folder] [user@host[:dir]] [flags] [-- args]", "Run a program on a board over SSH", runDeploy, deployHelp},
		{"flash", "[file or folder] [flags]", "Copy a program to a microcontroller over USB", runFlash, flashHelp},
		{"monitor", "[--port path] [--baud n]", "Show a board's serial console", runMonitor, monitorHelp},
		{"emit-c", "[file or folder]", "Print the generated C code", runEmitC, ""},
		{"check", "[file or folder]", "Check a program for errors", runCheck,
			"A package checks without main. Checking a package folder also checks the\nprograms in its bench/ folder and the tests in its integration_test/ folder.\n"},
		{"test", "[file or folder | dir/...] [flags]", "Run the program's tests", runTests,
			"Each module folder with tests runs on its own, seeing that module's private\nnames: a project's root module, its module folders, and tests in test/ that\nmirror them (test/src/state/x_test.vx tests lib/src/state). vex test <module\nfolder> runs one module's tests; vex test <project> runs them all. A package's bench/\nfolder holds no tests and is skipped.\n\n" +
				"Integration tests go in integration_test/ beside package.toml. Like test/, its\nmodules may import the project's own package and vex:testing, and nothing else\nimports them. vex test <project> and vex test ./... leave them out; vex test\nintegration_test runs that folder's tests on this computer, vex test\nintegration_test/app_test.vx one file's, and vex test integration_test/...\nevery folder's.\n\n" +
				"A target ending in /... runs the tests of every project folder under it, as\nGo does for packages: vex test ./... tests each folder with a package.toml,\none at a time, as vex test <folder> would, then prints ok or FAIL for each\nmodule, or - for a project without tests. Folders starting with . or _ and\ntestdata folders are skipped. The exit status is 1 when any folder fails.\n\n" +
				"Flags:\n  -filter text      run only the tests whose names contain text\n" +
				"  -timeout seconds  fail a test that runs longer (default 30)\n" +
				"  --update-snapshots\n" +
				"                    set testing.updateSnapshots in vex:testing, so snapshot\n" +
				"                    tests write what they see instead of comparing it\n" +
				"  --release         build the tests as vex build builds a program: os.isDebug\n" +
				"                    is false and stack traces are left out, and tests marked\n" +
				"                    @debugOnly are skipped; can't be combined with --debug\n" +
				"  --archive         build the tests into a static library and header for a\n" +
				"                    host app instead of running them\n" +
				"  --target os-arch  the system to build the library for, such as\n" +
				"                    ios-sim-arm64 (default: this one); needs --archive, except\n" +
				"                    android-arm64, android-armv7 and android-x64, which run the\n" +
				"                    tests on a device (see below)\n" +
				"  --min-os version  the oldest iOS or macOS version the library runs on, or\n" +
				"                    the Android API level the tests are built for (default: 26)\n" +
				"  --serial serial   the Android device to run the tests on (default:\n" +
				"                    $ANDROID_SERIAL, else the only one connected)\n" +
				"  -o output         the library to write, or the folder for several\n" + modeHelp +
				"\nWith --target android-arm64, android-armv7 or android-x64 and no --archive, the\n" +
				"tests are built for Android and run on a phone or emulator through adb (from\n" +
				"the Android SDK's platform-tools, found on the PATH or in ANDROID_HOME). With\n" +
				"one device connected it is used; with several, name one with --serial or\n" +
				"ANDROID_SERIAL. An adb server must already be running (adb start-server, or\n" +
				"Android Studio) and have the version of the adb found; otherwise vex stops and\n" +
				"says so. Every call to adb after that carries -s <serial>, vex never starts,\n" +
				"stops or restarts the adb server, and the device's ABI must match the target\n" +
				"(arm64-v8a, armeabi-v7a or x86_64). The test program and, for a project, its\n" +
				"files (leaving out hidden ones) are copied into a folder of its own under\n" +
				"/data/local/tmp, which is removed afterwards, also after a failure, a crash or\n" +
				"Ctrl+C; tests run with the project folder there as their working directory, so\n" +
				"relative paths such as testdata/in.txt find their files. Output and exit status\n" +
				"are the tests' own, standard output and error kept apart. Ctrl+C stops the\n" +
				"tests on the device too. Variables starting with VEX_ are passed on.\n" +
				"testing.testFile is a path on this computer, which the device doesn't have,\n" +
				"and --update-snapshots can't write back from there. The device needs Android 7.0\n" +
				"(API 24) or later. Runs take turns on a device: vex holds a lock on\n" +
				"~/.vex/device-locks/<serial>.lock (or $VEX_DEVICE_LOCK_DIR) while it copies\n" +
				"and runs, writing who holds it, and waits $VEX_DEVICE_LOCK_WAIT (default 10m)\n" +
				"for another holder, then fails naming it.\n" +
				"\nWithout --release, os.isDebug is true and runtime errors list the calls that\nled to them. A failing expect shows its own file and line and the compared\nvalues in both modes; with --release, a runtime error in a test shows the\nline it happened on but not the calls that led there.\n" +
				"\nWith --archive, the library's int vex_test_main(int argc, char **argv) starts\nthe runtime, runs the tests, prints what vex test prints and returns its exit\nstatus, so a host's main is return vex_test_main(argc, argv);. It reads\n-filter, -timeout and --update-snapshots from argv; vex test --archive takes\nnone of them. iOS can't fork, so the tests run one after another in the\nhost's process: a runtime error, crash or timeout ends the run after naming\nthe test. testing.testFile is the path the file had at build time. A project\nwith tests in several modules builds a library for each.\n"},
		{"bind", "c <header> [flags]", "Write Vex declarations for a C header", runBind, bindHelp},
		{"get", "[flags] [repo[@version]]...", "Add dependencies and lock their versions", runGet, getHelp},
		{"clean", "[--build] [--packages]", "Remove the build cache and downloaded packages", runClean, cleanHelp},
		{"repl", "", "Type lines of Vex and see their results", runRepl, replHelp},
		{"fmt", "[--check] [paths | -]", "Format source files", runFmt, fmtHelp},
		{"doc", "[path] [name]", "Show or write the API documentation", runDoc, docHelp},
		{"doctor", "[-v]", "Check the tools Vex builds with", runDoctor, doctorHelp},
		{"lsp", "", "Run the language server for editors", runLSP, lspHelp},
		{"dap", "[--trace <file | stderr>]", "Run the debug adapter for editors", runDAP, dapHelp},
		{"ast", "<file>", "Print the syntax tree of a source file", runAST, ""},
		{"tokens", "<file>", "Print the tokens of a source file", runTokens, ""},
		{"version", "", "Print the Vex version", runVersion, ""},
		{"help", "[command]", "Show help", runHelp, ""},
	}
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// Runs the command line [args] and returns the exit code. A panic, which
// is a bug in vex, becomes an internal error with a report link rather
// than a Go stack dump; one in a worker goroutine comes here through
// [panics.Rethrow] with the worker's stack.
func run(args []string, stdout, stderr io.Writer) (code int) {
	defer func() {
		if r := recover(); r != nil {
			if w, ok := r.(*panics.Worker); ok {
				code = internalError(w.Value, w.Stack, stderr)
				return
			}
			code = internalError(r, debug.Stack(), stderr)
		}
	}()
	// -v traces one command; vex called again in the same process, as
	// tests do, starts quiet.
	defer func() { cc.Trace = nil }()
	if len(args) == 0 {
		printUsage(stderr)
		return exitUsage
	}
	name := args[0]
	switch name {
	case "-h", "--help":
		name = "help"
	case "-v", "--version":
		name = "version"
	}
	for _, c := range commands {
		if c.name == name {
			if code, ok := claimed(name, args[1:], stdout, stderr); ok {
				return code
			}
			return c.run(args[1:], stdout, stderr)
		}
	}
	return runExternal(args[0], args[1:], stdout, stderr)
}

// Reports the panic [r], whose stack is [stack], as a bug in vex: the
// message and where to report it on [stderr], and the stack in a file
// beside the report, and returns the exit code for it.
func internalError(r any, stack []byte, stderr io.Writer) int {
	fmt.Fprintf(stderr, "vex: internal error: %v\nThis is a bug in vex %s. Please report it at %s with the command you ran", r, modules.Version(), issuesURL)
	if f, err := os.CreateTemp("", "vex-crash-*.txt"); err == nil {
		fmt.Fprintf(f, "vex %s\nargs: %q\npanic: %v\n\n%s", modules.Version(), os.Args, r, stack)
		f.Close()
		fmt.Fprintf(stderr, " and the file %s", f.Name())
	}
	fmt.Fprintln(stderr, ".")
	return exitInternal
}

func runVersion(_ []string, stdout, _ io.Writer) int {
	fmt.Fprintf(stdout, "vex %s\n", modules.Version())
	printExtensionVersions(stdout)
	return exitOK
}

func runHelp(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printUsage(stdout)
		return exitOK
	}
	for _, c := range commands {
		if c.name == args[0] {
			fmt.Fprintf(stdout, "Usage: vex %s %s\n\n%s.\n", c.name, c.args, c.short)
			if c.help != "" {
				fmt.Fprintf(stdout, "\n%s", c.help)
			}
			if c.name == "new" {
				printTemplates(stdout)
			}
			if !slices.Contains(extensions.ClaimableCommands, c.name) || startedByExtension() {
				return exitOK
			}
			set := loadExtensions()
			if set.Err() != nil {
				return exitOK
			}
			for _, e := range set.List {
				if e.Claim != nil && e.Err == nil && slices.Contains(e.Claim.Commands, c.name) {
					fmt.Fprintf(stdout, "\nIn a project with [%s] in %s, vex %s goes to the extension %s:\n\n", strings.Join(e.Claim.Tables, "] or ["), modules.ProjectFile, c.name, e.Name)
					return extensionHelp(set, e, c.name, stdout, stderr)
				}
			}
			return exitOK
		}
	}
	if !startedByExtension() {
		set := loadExtensions()
		if e, _ := set.Command(args[0]); e != nil && set.Err() == nil {
			return extensionHelp(set, e, args[0], stdout, stderr)
		}
		if path, err := exec.LookPath("vex-" + args[0]); err == nil && commandName.MatchString(args[0]) {
			fmt.Fprintf(stdout, "vex %s runs %s, found on the PATH.\n", args[0], path)
			return exitOK
		}
	}
	fmt.Fprintf(stderr, "vex help: unknown command %q\n", args[0])
	return exitUsage
}

func printUsage(w io.Writer) {
	fmt.Fprint(w, "Vex is a compiled language for native apps.\n\nUsage: vex <command> [arguments]\n\nCommands:\n")
	for _, c := range commands {
		fmt.Fprintf(w, "  %-22s %s\n", c.name+" "+c.args, c.short)
	}
	printExtensions(w)
	fmt.Fprint(w, "\nRun 'vex help <command>' for details. Extensions in the SDK's extensions\n"+
		"folder add commands, vex new templates and doctor checks, and run vex run,\n"+
		"build, test and clean in projects with [app] in package.toml; any other\n"+
		"command runs a program named vex-<command> on the PATH.\n")
}

func runCheck(args []string, stdout, stderr io.Writer) int {
	if len(args) > 1 {
		fmt.Fprintln(stderr, "Usage: vex check [file or folder]")
		return exitUsage
	}
	// A package checks without main; vex run and vex build still need it.
	if _, _, code := loadWith(modules.Options{Library: true}, target(args), stderr); code != exitOK {
		return code
	}
	// So do the programs in its bench folder and its integration tests,
	// which nothing else builds.
	if info, err := os.Stat(filepath.Join(target(args), modules.ProjectFile)); err == nil && !info.IsDir() {
		platformNotes(target(args), stderr)
		for _, p := range modules.BenchPrograms(target(args)) {
			if _, _, code := loadWith(modules.Options{Library: true}, p, stderr); code != exitOK {
				return code
			}
		}
		for _, dir := range modules.IntegrationTestFolders(target(args), false) {
			if _, _, code := loadWith(modules.Options{Library: true, Tests: true, TestDir: dir}, target(args), stderr); code != exitOK {
				return code
			}
		}
	}
	fmt.Fprintf(stdout, "%s: no errors\n", target(args))
	return exitOK
}

func runAST(args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 {
		fmt.Fprintln(stderr, "Usage: vex ast <file>")
		return exitUsage
	}
	f, err := readSource(args[0])
	if err != nil {
		fmt.Fprintf(stderr, "vex: %v\n", err)
		return exitError
	}
	tree, err := parser.Parse(f)
	if err != nil {
		return report(f, err, stderr)
	}
	ast.Fprint(stdout, tree)
	return exitOK
}

func runTokens(args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 {
		fmt.Fprintln(stderr, "Usage: vex tokens <file>")
		return exitUsage
	}
	f, err := readSource(args[0])
	if err != nil {
		fmt.Fprintf(stderr, "vex: %v\n", err)
		return exitError
	}
	toks, err := lexer.Tokenize(f)
	if err != nil {
		return report(f, err, stderr)
	}
	for _, t := range toks {
		text := t.Text
		switch {
		case t.IsAutoSemi():
			text = "newline"
		case t.Kind == lexer.EOF:
			text = ""
		case t.Kind >= lexer.String && t.Kind <= lexer.StringTail:
			text = strconv.Quote(t.Value)
		}
		fmt.Fprintf(stdout, "%-8s %-18s %s\n", t.Pos, t.Kind, text)
	}
	return exitOK
}

// Prints compile errors from [err] for source file [f] and returns the
// exit code to use.
// Prints the warnings found in [tree].
func warn(warnings diag.List, stderr io.Writer) {
	if _, ok := stderr.(xcodeWriter); ok {
		for _, d := range warnings {
			fmt.Fprint(stderr, xcodeDiagnostic(nil, d))
		}
		return
	}
	color := useColor(stderr)
	for _, d := range warnings {
		fmt.Fprintln(stderr, diag.Format(nil, d, color))
	}
}

func report(f *diag.File, err error, stderr io.Writer) int {
	var list diag.List
	_, xcode := stderr.(xcodeWriter)
	switch {
	case !errors.As(err, &list) && xcode:
		fmt.Fprintf(stderr, "error: vex: %v\n", err)
		return exitError
	case !errors.As(err, &list):
		fmt.Fprintf(stderr, "vex: %v\n", err)
		return exitError
	case xcode:
		list.Sort()
		for _, d := range list {
			fmt.Fprint(stderr, xcodeDiagnostic(f, d))
		}
		return exitError
	}
	list.Sort()
	color := useColor(stderr)
	for i, d := range list {
		if i > 0 {
			fmt.Fprintln(stderr)
		}
		fmt.Fprint(stderr, diag.Format(f, d, color))
	}
	if len(list) > 1 {
		fmt.Fprintf(stderr, "\n%d errors\n", len(list))
	}
	return exitError
}

// Reports whether [w] is a terminal that should get coloured output.
func useColor(w io.Writer) bool {
	if os.Getenv("NO_COLOR") != "" {
		return false
	}
	file, ok := w.(*os.File)
	if !ok {
		return false
	}
	info, err := file.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

// Reads the source file at [path] into a [diag.File].
func readSource(path string) (*diag.File, error) {
	src, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return diag.NewFile(path, string(src)), nil
}
