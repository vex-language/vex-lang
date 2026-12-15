// Package adbtest puts a fake adb on the PATH of a test, so that code
// that drives devices runs without one. The fake keeps a device's files
// in a folder of the test and runs shell commands on this computer.
package adbtest

import (
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/vex-language/vex-lang/compiler/cc"
)

// What the fake adb reports.
type Config struct {
	// The lines `adb devices` lists, serial and state apart by a tab; one
	// ready device, fake-1, when empty.
	Devices []string

	// The ABIs of every device, as ro.product.cpu.abilist gives them;
	// arm64-v8a,armeabi-v7a,armeabi when empty.
	ABIs string

	// The features of adb; shell_v2 and others when empty.
	Features string

	// Leaves no adb server listening.
	NoServer bool

	// The version of the adb server, as host:version gives it, and of the
	// fake adb client; 41 when zero.
	ServerVersion, ClientVersion int

	// Makes adb exit 0 for every program, as an old client does.
	ExitZero bool

	// Makes the first this many kill commands fail as a dropped
	// connection does, before any of them signals a process.
	KillFails int

	// Makes kill commands find the program but never signal it, as on a
	// device where it can't be killed.
	KillIgnored bool

	// When above zero, only this many kill commands answer; later ones
	// hang, as on a device too busy to reply.
	KillAnswers int
}

// Starts a server that answers host:version, and returns its port. With
// [none] the port is one nothing listens on.
func serve(t testing.TB, version int, none bool) int {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	if none {
		l.Close()
		return port
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				var head [4]byte
				if _, err := io.ReadFull(c, head[:]); err != nil {
					return
				}
				var n int
				fmt.Sscanf(string(head[:]), "%x", &n)
				req := make([]byte, n)
				if _, err := io.ReadFull(c, req); err != nil || string(req) != "host:version" {
					io.WriteString(c, "FAIL0000")
					return
				}
				fmt.Fprintf(c, "OKAY0004%04x", version)
			}()
		}
	}()
	return port
}

// A fake adb in use by a test.
type Fake struct {
	// The folder that stands for the device's file system.
	Root string

	// Where the fake notes each call, one to a line, with each argument
	// in brackets.
	LogFile string

	// A folder holding a copy of everything pushed, each as the device
	// path with its slashes turned into underscores.
	Pushes string
}

// Where the fake keeps /data/local/tmp.
func (f *Fake) Tmp() string { return filepath.Join(f.Root, "data", "local", "tmp") }

// Returns the calls made so far.
func (f *Fake) Calls() []string {
	data, _ := os.ReadFile(f.LogFile)
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

// Returns the names of what is in the device's /data/local/tmp.
func (f *Fake) Left() []string {
	entries, _ := os.ReadDir(f.Tmp())
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// Hides every Android SDK of this computer from the test: the home
// folders are empty, ANDROID_HOME and ANDROID_SDK_ROOT are unset, and
// LOCALAPPDATA names an empty folder, so neither [adb.Find] nor
// [cc.AndroidSDKs] finds one. It returns the empty home.
func NoSDK(t testing.TB) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("LOCALAPPDATA", filepath.Join(home, "AppData", "Local"))
	t.Setenv("ANDROID_HOME", "")
	t.Setenv("ANDROID_SDK_ROOT", "")
	return home
}

// Puts the fake adb first on the PATH for the test, which also gets an
// empty home and no Android SDK, so no real adb can be found, and a fake
// adb server of its own, so no real one is reached. The NDK, if there is
// one, stays found. The test is skipped on Windows, where the fake, a
// shell script, can't be found as adb.
func Install(t testing.TB, c Config) *Fake {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake adb is a shell script")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	f := &Fake{Root: filepath.Join(dir, "device"), LogFile: filepath.Join(dir, "calls.log"), Pushes: filepath.Join(dir, "pushes")}
	for _, d := range []string{bin, f.Tmp(), filepath.Join(dir, "proc"), f.Pushes} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(bin, "adb"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "run-program"), []byte(runner), 0o755); err != nil {
		t.Fatal(err)
	}
	if len(c.Devices) == 0 {
		c.Devices = []string{"fake-1\tdevice"}
	}
	if c.ABIs == "" {
		c.ABIs = "arm64-v8a,armeabi-v7a,armeabi"
	}
	if c.Features == "" {
		c.Features = "shell_v2,cmd,stat_v2"
	}
	if c.ServerVersion == 0 {
		c.ServerVersion = 41
	}
	if c.ClientVersion == 0 {
		c.ClientVersion = 41
	}
	port := serve(t, c.ServerVersion, c.NoServer)
	ndk := cc.FindNDK()
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	NoSDK(t)
	t.Setenv("FAKE_ADB_RUNNER", filepath.Join(bin, "run-program"))
	t.Setenv("ANDROID_SERIAL", "")
	t.Setenv("ANDROID_ADB_SERVER_ADDRESS", "127.0.0.1")
	t.Setenv("ANDROID_ADB_SERVER_PORT", fmt.Sprint(port))
	t.Setenv("FAKE_ADB_VERSION", fmt.Sprint(c.ClientVersion))
	t.Setenv("FAKE_ADB_EXIT_ZERO", map[bool]string{true: "1"}[c.ExitZero])
	t.Setenv("FAKE_ADB_HANG_KILL", "")
	t.Setenv("FAKE_ADB_KILL_ANSWERS", map[bool]string{true: fmt.Sprint(c.KillAnswers)}[c.KillAnswers > 0])
	t.Setenv("FAKE_ADB_KILL_IGNORED", map[bool]string{true: "1"}[c.KillIgnored])
	t.Setenv("FAKE_ADB_KILL_FAILS", map[bool]string{true: fmt.Sprint(c.KillFails)}[c.KillFails > 0])
	t.Setenv("ANDROID_NDK_ROOT", "")
	t.Setenv("ANDROID_NDK_HOME", ndk)
	t.Setenv("FAKE_ADB_ROOT", f.Root)
	t.Setenv("FAKE_ADB_LOG", f.LogFile)
	t.Setenv("FAKE_ADB_PUSHES", f.Pushes)
	t.Setenv("FAKE_ADB_PROC", filepath.Join(dir, "proc"))
	t.Setenv("FAKE_ADB_DEVICES", strings.Join(c.Devices, "\n"))
	t.Setenv("FAKE_ADB_DEVICES_FILE", "")
	t.Setenv("FAKE_ADB_SHELL_DOWN", "")
	t.Setenv("FAKE_ADB_ABIS", c.ABIs)
	t.Setenv("FAKE_ADB_FEATURES", c.Features)
	return f
}

// Runs a program the fake was asked to run on the device, unless it is
// built for Android: this computer may hand one to an emulator, such as
// qemu through binfmt_misc on Linux, which then fails for lack of the
// device's linker. It fails as a shell that can't execute it does.
const runner = `#!/bin/sh
if grep -qF /system/bin/linker "$1"; then
	echo "$1: cannot execute an Android program on this computer" >&2
	exit 126
fi
exec "$@"
`

// The fake. Paths under /data/local/tmp, and /proc where this computer
// has none, are moved into the fake's folders; adb's own server
// commands fail, so a test notices a call that would restart the server.
// Programs run through the runner, which never executes Android ones.
const script = `#!/bin/sh
args=
for a in "$@"; do args="$args[$a]"; done
{ printf '%s' "$args" | tr '\n' '~'; echo; } >>"$FAKE_ADB_LOG"
# A test may change the devices while a run goes on, through a file.
if [ -n "$FAKE_ADB_DEVICES_FILE" ] && [ -f "$FAKE_ADB_DEVICES_FILE" ]; then
	FAKE_ADB_DEVICES=$(cat "$FAKE_ADB_DEVICES_FILE")
fi
serial=
if [ "$1" = -s ]; then serial=$2; shift 2; fi
cmd=$1; shift
case $cmd in
kill-server|start-server|reconnect|disconnect|connect|usb|tcpip|root|unroot|emu|wait-for-device)
	echo "fake adb: $cmd must not be called" >&2; exit 99;;
version)
	echo "Android Debug Bridge version 1.0.$FAKE_ADB_VERSION"
	echo "Version 99.0.0-fake"
	exit 0;;
devices)
	echo "List of devices attached"
	printf '%s\n' "$FAKE_ADB_DEVICES"
	exit 0;;
esac
if [ -z "$serial" ]; then echo "adb: more than one device/emulator" >&2; exit 1; fi
state=$(printf '%s\n' "$FAKE_ADB_DEVICES" | while IFS="	" read -r s st; do [ "$s" = "$serial" ] && echo "$st"; done)
if [ -z "$state" ]; then echo "adb: device '$serial' not found" >&2; exit 1; fi
if [ "$state" != device ]; then echo "adb: device $state" >&2; exit 1; fi
# A test may leave a listed device's shell refusing for a while, as
# after a reconnect.
if [ -n "$FAKE_ADB_SHELL_DOWN" ] && [ -f "$FAKE_ADB_SHELL_DOWN" ] && [ "$cmd" = shell ]; then
	echo "error: closed" >&2; exit 1
fi
remap() { printf '%s' "$1" | sed "s#/data/local/tmp#$FAKE_ADB_ROOT/data/local/tmp#g"; }
case $cmd in
features) echo "$FAKE_ADB_FEATURES"; exit 0;;
push)
	src=$1; dst=$(remap "$2")
	cp -R "$src" "$FAKE_ADB_PUSHES/$(printf '%s' "$2" | tr / _)"
	case $src in
	*/.) mkdir -p "$dst" && cp -R "$src" "$dst" || exit 1; echo "pushed";;
	*) cp "$src" "$dst" || { echo "adb: failed to copy '$src' to '$2'" >&2; exit 1; }; echo "1 file pushed";;
	esac
	exit 0;;
shell)
	[ "$1" = -T ] && shift
	proc=
	line=$*
	case $line in
	"getprop ro.product.cpu.abilist") echo "$FAKE_ADB_ABIS"; exit 0;;
	"getprop "*) exit 0;;
	esac
	line=$(remap "$line" | sed 's#"\$x" "\$@"#"$FAKE_ADB_RUNNER" "$x" "$@"#')
	case $line in
	*readlink*)
		[ -n "$FAKE_ADB_HANG_KILL" ] && exec sleep 30
		i=1
		while [ "$i" -le "${FAKE_ADB_KILL_FAILS:-0}" ]; do
			mkdir "$FAKE_ADB_ROOT/.killfail$i" 2>/dev/null && { echo "error: closed" >&2; exit 1; }
			i=$((i+1))
		done
		if [ -n "$FAKE_ADB_KILL_ANSWERS" ]; then
			i=1
			until mkdir "$FAKE_ADB_ROOT/.killanswer$i" 2>/dev/null; do
				# Outlasts the sweep of the test that uses it.
				[ "$i" -ge "$FAKE_ADB_KILL_ANSWERS" ] && exec sleep 5 </dev/null >/dev/null 2>&1
				i=$((i+1))
			done
		fi
		[ -n "$FAKE_ADB_KILL_IGNORED" ] && line=$(printf '%s' "$line" | sed 's#kill -#: -#')
		if [ ! -d /proc/self ]; then
			# Each kill gets its own copy, since kills may run at once. A
			# reused pid mustn't see an earlier kill's copy.
			proc=$FAKE_ADB_PROC/$$; rm -rf "$proc"; mkdir -p "$proc"
			trap 'rm -rf "$proc"' EXIT
			ps -axo pid=,comm= | grep -F " $FAKE_ADB_ROOT/" | while read -r pid comm; do
				mkdir "$proc/$pid" && ln -s "$comm" "$proc/$pid/exe"
			done
			line=$(printf '%s' "$line" | sed "s#/proc/#$proc/#g")
		fi;;
	esac
	if [ -n "$FAKE_ADB_EXIT_ZERO" ]; then
		case $line in *'"$x" "$@"'*) sh -c "$line"; exit 0;; esac
	fi
	# The trap that removes a kill's copy of /proc can't outlive exec.
	[ -n "$proc" ] && { sh -c "$line"; exit $?; }
	exec sh -c "$line";;
esac
echo "fake adb: unknown command $cmd" >&2
exit 1
`
