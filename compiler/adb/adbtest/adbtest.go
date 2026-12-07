// Package adbtest puts a fake adb on the PATH of a test, so that code
// that drives devices runs without one. The fake keeps a device's files
// in a folder of the test and runs shell commands on this computer.
package adbtest

import (
	"os"
	"path/filepath"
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

// Puts the fake adb first on the PATH for the test, which also gets an
// empty home and no Android SDK, so no real adb can be found. The NDK, if there is one, stays
// found.
func Install(t testing.TB, c Config) *Fake {
	t.Helper()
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
	if len(c.Devices) == 0 {
		c.Devices = []string{"fake-1\tdevice"}
	}
	if c.ABIs == "" {
		c.ABIs = "arm64-v8a,armeabi-v7a,armeabi"
	}
	if c.Features == "" {
		c.Features = "shell_v2,cmd,stat_v2"
	}
	ndk := cc.FindNDK()
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("HOME", dir)
	t.Setenv("ANDROID_HOME", filepath.Join(dir, "no-sdk"))
	t.Setenv("ANDROID_SDK_ROOT", filepath.Join(dir, "no-sdk"))
	t.Setenv("ANDROID_SERIAL", "")
	t.Setenv("ANDROID_NDK_ROOT", "")
	t.Setenv("ANDROID_NDK_HOME", ndk)
	t.Setenv("FAKE_ADB_ROOT", f.Root)
	t.Setenv("FAKE_ADB_LOG", f.LogFile)
	t.Setenv("FAKE_ADB_PUSHES", f.Pushes)
	t.Setenv("FAKE_ADB_PROC", filepath.Join(dir, "proc"))
	t.Setenv("FAKE_ADB_DEVICES", strings.Join(c.Devices, "\n"))
	t.Setenv("FAKE_ADB_ABIS", c.ABIs)
	t.Setenv("FAKE_ADB_FEATURES", c.Features)
	return f
}

// The fake. Paths under /data/local/tmp, and /proc where this computer
// has none, are moved into the fake's folders; adb's own server
// commands fail, so a test notices a call that would restart the server.
const script = `#!/bin/sh
args=
for a in "$@"; do args="$args[$a]"; done
{ printf '%s' "$args" | tr '\n' '~'; echo; } >>"$FAKE_ADB_LOG"
serial=
if [ "$1" = -s ]; then serial=$2; shift 2; fi
cmd=$1; shift
case $cmd in
kill-server|start-server|reconnect|disconnect|connect|usb|tcpip|root|unroot|emu|wait-for-device)
	echo "fake adb: $cmd must not be called" >&2; exit 99;;
devices)
	echo "List of devices attached"
	printf '%s\n' "$FAKE_ADB_DEVICES"
	exit 0;;
esac
if [ -z "$serial" ]; then echo "adb: more than one device/emulator" >&2; exit 1; fi
state=$(printf '%s\n' "$FAKE_ADB_DEVICES" | while IFS="	" read -r s st; do [ "$s" = "$serial" ] && echo "$st"; done)
if [ -z "$state" ]; then echo "adb: device '$serial' not found" >&2; exit 1; fi
if [ "$state" != device ]; then echo "adb: device $state" >&2; exit 1; fi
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
	line=$*
	case $line in
	"getprop ro.product.cpu.abilist") echo "$FAKE_ADB_ABIS"; exit 0;;
	"getprop "*) exit 0;;
	esac
	line=$(remap "$line")
	case $line in
	*readlink*)
		if [ ! -d /proc/self ]; then
			rm -rf "$FAKE_ADB_PROC"; mkdir -p "$FAKE_ADB_PROC"
			ps -axo pid=,comm= | grep -F " $FAKE_ADB_ROOT/" | while read -r pid comm; do
				mkdir "$FAKE_ADB_PROC/$pid" && ln -s "$comm" "$FAKE_ADB_PROC/$pid/exe"
			done
			line=$(printf '%s' "$line" | sed "s#/proc/#$FAKE_ADB_PROC/#g")
		fi;;
	esac
	exec sh -c "$line";;
esac
echo "fake adb: unknown command $cmd" >&2
exit 1
`
