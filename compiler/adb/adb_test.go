package adb_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/vex-language/vex-lang/compiler/adb"
	"github.com/vex-language/vex-lang/compiler/adb/adbtest"
	"github.com/vex-language/vex-lang/compiler/cc"
)

var arm64 = cc.Target{OS: "android", Arch: "arm64"}

// Opens a session on the fake device and removes it when the test ends.
func open(t *testing.T, f *adbtest.Fake) *adb.Session {
	t.Helper()
	path, err := adb.Find()
	if err != nil {
		t.Fatal(err)
	}
	s, err := adb.Open(path, "fake-1", arm64)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// Copies a shell script into the session as the program [name].
func script(t *testing.T, s *adb.Session, name, body string) {
	t.Helper()
	file := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(file, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := s.Push(file, name); err != nil {
		t.Fatal(err)
	}
}

// Builds a C program that creates the file named by its first argument,
// then sleeps: a real executable the fake can find by its path as the
// device finds the programs of a run.
func sleeper(t *testing.T, s *adb.Session, name string) {
	t.Helper()
	command, err := cc.Command()
	if err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "sleep.c")
	os.WriteFile(src, []byte("#include <stdio.h>\n#include <unistd.h>\nint main(int argc, char **argv) { if (argc > 1) { FILE *f = fopen(argv[1], \"w\"); if (f) fclose(f); } sleep(60); return 0; }\n"), 0o644)
	exe := filepath.Join(dir, filepath.Base(name))
	if out, err := exec.Command(command[0], append(command[1:len(command):len(command)], "-o", exe, src)...).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if err := s.Push(exe, name); err != nil {
		t.Fatal(err)
	}
}

// Returns a path the sleeper creates once it runs.
func marker(t *testing.T) string {
	return filepath.Join(t.TempDir(), "started")
}

// Waits until the file [path] exists.
func waitFor(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for {
		if _, err := os.Stat(path); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s never appeared", path)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestParseDevices(t *testing.T) {
	out := "* daemon not running; starting now at tcp:5037\n* daemon started successfully\nList of devices attached\nR5CT123\tdevice\nemulator-5554\toffline\nABC\tunauthorized\nXYZ\tno permissions (user in plugdev group; are your udev rules wrong?)\n\n"
	got := adb.ParseDevices(out)
	want := []adb.Device{{"R5CT123", "device"}, {"emulator-5554", "offline"}, {"ABC", "unauthorized"}, {"XYZ", "no permissions"}}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("device %d: got %v, want %v", i, got[i], want[i])
		}
	}
}

func TestChoose(t *testing.T) {
	ready := adb.Device{Serial: "A1", State: "device"}
	other := adb.Device{Serial: "B2", State: "device"}
	tests := []struct {
		name   string
		devs   []adb.Device
		serial string
		want   string
	}{
		{"one", []adb.Device{ready}, "", ""},
		{"named", []adb.Device{ready, other}, "B2", ""},
		{"none", nil, "", "no Android device is connected; connect one"},
		{"named, none", nil, "B2", "no device with serial B2"},
		{"several", []adb.Device{ready, other}, "", "more than one Android device is connected; choose one with --serial <serial> or ANDROID_SERIAL:\n  A1\tdevice\n  B2\tdevice"},
		{"several, one offline", []adb.Device{ready, {Serial: "C3", State: "offline"}}, "", "more than one Android device is connected"},
		{"unknown serial", []adb.Device{ready, other}, "Z9", "no device with serial Z9 is connected; connected devices:\n  A1\tdevice\n  B2\tdevice"},
		{"unauthorized", []adb.Device{{Serial: "A1", State: "unauthorized"}}, "", "device A1 is unauthorized; unlock it and allow USB debugging"},
		{"offline", []adb.Device{{Serial: "A1", State: "offline"}}, "", "device A1 is offline; reconnect"},
		{"named, offline", []adb.Device{ready, {Serial: "C3", State: "offline"}}, "C3", "device C3 is offline"},
		{"other state", []adb.Device{{Serial: "A1", State: "recovery"}}, "", `device A1 isn't ready (adb says "recovery")`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d, err := adb.Choose(tt.devs, tt.serial, "--serial")
			switch {
			case tt.want == "" && err != nil:
				t.Fatal(err)
			case tt.want == "" && tt.serial != "" && d.Serial != tt.serial, tt.want == "" && tt.serial == "" && d != tt.devs[0]:
				t.Fatalf("chose %v", d)
			case tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)):
				t.Fatalf("got %v, want %q", err, tt.want)
			}
		})
	}
}

func TestFindWithoutAdb(t *testing.T) {
	adbtest.NoSDK(t)
	t.Setenv("PATH", t.TempDir())
	t.Setenv("ANDROID_HOME", t.TempDir())
	if _, err := adb.Find(); err == nil || !strings.Contains(err.Error(), "adb wasn't found") {
		t.Fatalf("got %v", err)
	}
}

func TestFindInSDK(t *testing.T) {
	adbtest.NoSDK(t)
	sdk := t.TempDir()
	t.Setenv("PATH", t.TempDir())
	t.Setenv("ANDROID_HOME", sdk)
	name := filepath.Join(sdk, "platform-tools", "adb")
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	os.MkdirAll(filepath.Dir(name), 0o755)
	os.WriteFile(name, []byte("#!/bin/sh\n"), 0o755)
	if got, err := adb.Find(); err != nil || got != name {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestOpenChecksABIAndShell(t *testing.T) {
	cases := []struct {
		name   string
		cfg    adbtest.Config
		target cc.Target
		want   string
	}{
		{"match", adbtest.Config{}, arm64, ""},
		{"armv7 on a 32-bit list", adbtest.Config{ABIs: "armeabi-v7a,armeabi"}, cc.Target{OS: "android", Arch: "armv7"}, ""},
		{"arm64 on an x86 emulator", adbtest.Config{ABIs: "x86_64,x86"}, arm64, "device fake-1 runs x86_64, x86, not arm64-v8a: android-arm64 programs need the arm64-v8a ABI"},
		{"x64 on a phone", adbtest.Config{}, cc.Target{OS: "android", Arch: "x64"}, "need the x86_64 ABI"},
		{"old adb shell", adbtest.Config{Features: "cmd,stat_v2"}, arm64, "device fake-1 is too old"},
		{"not android", adbtest.Config{}, cc.Target{OS: "linux", Arch: "arm64"}, "linux-arm64 isn't an Android target"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := adbtest.Install(t, c.cfg)
			path, _ := adb.Find()
			s, err := adb.Open(path, "fake-1", c.target)
			if c.want == "" {
				if err != nil {
					t.Fatal(err)
				}
				s.Close()
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("got %v, want %q", err, c.want)
			}
			if left := f.Left(); len(left) != 0 {
				t.Errorf("left %v on the device", left)
			}
		})
	}
}

func TestSessionFolder(t *testing.T) {
	f := adbtest.Install(t, adbtest.Config{})
	for _, keep := range []string{"other-app-file", "vex-keep-me"} {
		os.WriteFile(filepath.Join(f.Tmp(), keep), []byte("x"), 0o644)
	}
	os.MkdirAll(filepath.Join(f.Tmp(), "vex-0123456789ab"), 0o755)
	a, b := open(t, f), open(t, f)
	if a.Dir == b.Dir || !strings.HasPrefix(a.Dir, adb.TmpRoot+"/vex-") {
		t.Fatalf("folders %q, %q", a.Dir, b.Dir)
	}
	script(t, a, "p", "echo hi\n")
	if _, err := os.Stat(filepath.Join(f.Root, a.Dir, "p")); err != nil {
		t.Fatal(err)
	}
	if err := a.Push("p", "../escape"); err == nil {
		t.Error("a path outside the folder was accepted")
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(f.Root, a.Dir)); !os.IsNotExist(err) {
		t.Errorf("the folder is still there: %v", err)
	}
	if _, err := os.Stat(filepath.Join(f.Root, b.Dir)); err != nil {
		t.Errorf("the other session's folder is gone: %v", err)
	}
	b.Close()
	left := strings.Join(f.Left(), " ")
	if left != "other-app-file vex-0123456789ab vex-keep-me" {
		t.Errorf("left %q", left)
	}
	for _, bad := range []string{"", "/", "/data/local/tmp", "/data/local/tmp/", "/data/local/tmp/other-app-file", "/data/local/tmp/vex-0123456789ab/..", "/data/local/tmp/vex-x y"} {
		if err := (&adb.Session{ADB: "adb", Serial: "fake-1", Dir: bad}).Close(); err == nil {
			t.Errorf("Close removed %q", bad)
		}
	}
	if _, err := os.Stat(filepath.Join(f.Tmp(), "vex-0123456789ab")); err != nil {
		t.Error(err)
	}
}

func TestRunResults(t *testing.T) {
	f := adbtest.Install(t, adbtest.Config{})
	s := open(t, f)
	script(t, s, "p", `printf 'out\000\r\nno newline'; printf 'err\r\n\377' >&2; exit 7`)
	var stdout, stderr bytes.Buffer
	res, err := s.Run(adb.Cmd{Exe: "p", Stdout: &stdout, Stderr: &stderr})
	if err != nil || res.Code != 7 {
		t.Fatalf("%+v, %v", res, err)
	}
	if got := stdout.String(); got != "out\x00\r\nno newline" {
		t.Errorf("stdout %q", got)
	}
	if got := stderr.String(); got != "err\r\n\xff" {
		t.Errorf("stderr %q", got)
	}
	for _, code := range []string{"0", "1", "2", "255"} {
		script(t, s, "q", "exit "+code)
		res, err := s.Run(adb.Cmd{Exe: "q"})
		if err != nil || res.Code != atoi(code) {
			t.Errorf("exit %s: %+v, %v", code, res, err)
		}
	}
}

func atoi(s string) int {
	n := 0
	for _, c := range s {
		n = n*10 + int(c-'0')
	}
	return n
}

func TestRunQuoting(t *testing.T) {
	f := adbtest.Install(t, adbtest.Config{})
	s := open(t, f)
	script(t, s, "p", `for a in "$@"; do printf '[%s]' "$a"; done; echo; echo "A=$A B=$B_2 C=$C"`)
	args := []string{"plain", "two words", "it's", `"dq"`, "$HOME `id` $(id)", "a;b|c&d", "*", "", "line1\nline2", "-n", `\n`, "~"}
	var stdout bytes.Buffer
	res, err := s.Run(adb.Cmd{Exe: "p", Args: args, Env: []string{"A=x y", "B_2=it's $HOME", "C=;rm -rf /"}, Stdout: &stdout})
	if err != nil || res.Code != 0 {
		t.Fatalf("%+v, %v", res, err)
	}
	want := "[plain][two words][it's][\"dq\"][$HOME `id` $(id)][a;b|c&d][*][][line1\nline2][-n][\\n][~]\nA=x y B=it's $HOME C=;rm -rf /\n"
	if stdout.String() != want {
		t.Errorf("got %q\nwant %q", stdout.String(), want)
	}
	for _, bad := range []string{"NOEQUALS", "A B=1", "1A=x", "=x", "A;rm=1"} {
		if _, err := s.Run(adb.Cmd{Exe: "p", Env: []string{bad}}); err == nil {
			t.Errorf("accepted the variable %q", bad)
		}
	}
}

func TestRunInputAndFolder(t *testing.T) {
	f := adbtest.Install(t, adbtest.Config{})
	s := open(t, f)
	data := t.TempDir()
	os.MkdirAll(filepath.Join(data, "testdata"), 0o755)
	os.WriteFile(filepath.Join(data, "testdata", "in.txt"), []byte("file\n"), 0o644)
	if err := s.PushDir(data, "project"); err != nil {
		t.Fatal(err)
	}
	script(t, s, "p", `cat; cat testdata/in.txt; pwd | sed 's#.*/##'`)
	var stdout bytes.Buffer
	res, err := s.Run(adb.Cmd{Exe: "p", Dir: "project", Stdin: strings.NewReader("input\n"), Stdout: &stdout})
	if err != nil || res.Code != 0 || stdout.String() != "input\nfile\nproject\n" {
		t.Fatalf("%+v, %v, %q", res, err, stdout.String())
	}
}

func TestRunSignalReports(t *testing.T) {
	f := adbtest.Install(t, adbtest.Config{})
	s := open(t, f)
	script(t, s, "p", `kill -SEGV $$; sleep 1`)
	res, err := s.Run(adb.Cmd{Exe: "p"})
	if err != nil || res.Code != 128+11 {
		t.Fatalf("%+v, %v", res, err)
	}
	if got := adb.Crash(res.Code); got != "the program crashed (segmentation fault); this is a bug in vex" {
		t.Errorf("got %q", got)
	}
	for code, want := range map[int]string{0: "", 1: "", 128: "", 130: "", 141: "", 143: "", 129: "", 137: "the program was killed", 134: "the program crashed (aborted); this is a bug in vex", 135: "the program crashed (bus error); this is a bug in vex", 138: "the program crashed (signal 10); this is a bug in vex", 255: ""} {
		if got := adb.Crash(code); got != want {
			t.Errorf("Crash(%d) = %q, want %q", code, got, want)
		}
	}
}

// Reports whether a process runs a file under [dir]. Where there is a
// /proc it reads each process's exe link, as the device does, since ps
// on Linux gives only the first 15 bytes of a program's name; elsewhere
// ps gives the program's path.
func running(dir string) bool {
	if exes, _ := filepath.Glob("/proc/[0-9]*/exe"); len(exes) > 0 {
		for _, link := range exes {
			if exe, err := os.Readlink(link); err == nil && strings.HasPrefix(exe, dir+"/") {
				return true
			}
		}
		return false
	}
	out, _ := exec.Command("ps", "-axo", "comm=").Output()
	for _, line := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), dir+"/") {
			return true
		}
	}
	return false
}

func TestRunTimeoutKillsOnDevice(t *testing.T) {
	f := adbtest.Install(t, adbtest.Config{})
	s := open(t, f)
	sleeper(t, s, "sleeper")
	start := time.Now()
	res, err := s.Run(adb.Cmd{Exe: "sleeper", Args: []string{marker(t)}, Timeout: 1500 * time.Millisecond})
	// SIGQUIT first, on which a Vex program prints its stacks and ends;
	// SIGKILL for one that doesn't.
	if err != nil || !res.TimedOut || res.Code != 128+3 && res.Code != 128+9 {
		t.Fatalf("%+v, %v", res, err)
	}
	if calls := strings.Join(f.Calls(), "\n"); !strings.Contains(calls, " QUIT") {
		t.Errorf("no SIGQUIT was sent before the kill:\n%s", calls)
	}
	if d := time.Since(start); d > 30*time.Second {
		t.Errorf("took %v", d)
	}
	if running(filepath.Join(f.Root, s.Dir)) {
		t.Error("the program still runs on the device")
	}
}

// A timeout that runs out before the program has started on the device
// still stops it.
func TestRunEarlyTimeoutKillsOnDevice(t *testing.T) {
	f := adbtest.Install(t, adbtest.Config{})
	s := open(t, f)
	sleeper(t, s, "sleeper")
	started := marker(t)
	res, err := s.Run(adb.Cmd{Exe: "sleeper", Args: []string{started}, Timeout: time.Millisecond})
	if err != nil || !res.TimedOut || res.Code != 128+3 && res.Code != 128+9 {
		t.Fatalf("%+v, %v", res, err)
	}
	if running(filepath.Join(f.Root, s.Dir)) {
		t.Error("the program still runs on the device")
	}
}

func TestRunStopKillsOnDevice(t *testing.T) {
	f := adbtest.Install(t, adbtest.Config{})
	s := open(t, f)
	sleeper(t, s, "sleeper")
	started := marker(t)
	stop := make(chan os.Signal, 2)
	go func() {
		waitFor(t, started)
		stop <- os.Interrupt
	}()
	res, err := s.Run(adb.Cmd{Exe: "sleeper", Args: []string{started}, Stop: stop})
	if err != nil || res.Stopped != os.Interrupt || res.Code != 130 {
		t.Fatalf("%+v, %v", res, err)
	}
	if running(filepath.Join(f.Root, s.Dir)) {
		t.Error("the program still runs on the device")
	}
	started2 := marker(t)
	stop2 := make(chan os.Signal, 1)
	go func() {
		waitFor(t, started2)
		stop2 <- syscall.SIGTERM
	}()
	res, err = s.Run(adb.Cmd{Exe: "sleeper", Args: []string{started2}, Stop: stop2})
	if err != nil || res.Code != 143 {
		t.Fatalf("%+v, %v", res, err)
	}
}

// A stop that comes before the program has started on the device still
// stops it.
func TestRunEarlyStopKillsOnDevice(t *testing.T) {
	f := adbtest.Install(t, adbtest.Config{})
	s := open(t, f)
	sleeper(t, s, "sleeper")
	stop := make(chan os.Signal, 1)
	stop <- os.Interrupt
	res, err := s.Run(adb.Cmd{Exe: "sleeper", Args: []string{marker(t)}, Stop: stop})
	if err != nil || res.Stopped != os.Interrupt || res.Code != 130 {
		t.Fatalf("%+v, %v", res, err)
	}
	if running(filepath.Join(f.Root, s.Dir)) {
		t.Error("the program still runs on the device")
	}
}

// A kill that fails is sent again, so a stop isn't lost with it.
func TestRunStopSurvivesFailedKills(t *testing.T) {
	f := adbtest.Install(t, adbtest.Config{KillFails: 3})
	s := open(t, f)
	sleeper(t, s, "sleeper")
	started := marker(t)
	stop := make(chan os.Signal, 1)
	go func() {
		waitFor(t, started)
		stop <- os.Interrupt
	}()
	res, err := s.Run(adb.Cmd{Exe: "sleeper", Args: []string{started}, Stop: stop})
	if err != nil || res.Stopped != os.Interrupt || res.Code != 130 {
		t.Fatalf("%+v, %v", res, err)
	}
	if running(filepath.Join(f.Root, s.Dir)) {
		t.Error("the program still runs on the device")
	}
}

func TestRunStopReportsSurvivor(t *testing.T) {
	f := adbtest.Install(t, adbtest.Config{KillIgnored: true})
	// Under load one kill can take longer than the default sweep, which
	// then can't confirm anything; this test needs two answers.
	adb.SetSweepTimeout(t, 60*time.Second)
	t.Cleanup(func() { exec.Command("pkill", "-KILL", "-f", f.Root+"/").Run() })
	s := open(t, f)
	sleeper(t, s, "sleeper")
	started := marker(t)
	stop := make(chan os.Signal, 2)
	go func() {
		waitFor(t, started)
		stop <- os.Interrupt
		stop <- os.Interrupt
	}()
	res, err := s.Run(adb.Cmd{Exe: "sleeper", Args: []string{started}, Stop: stop})
	if err == nil || !strings.Contains(err.Error(), "still runs") {
		t.Fatalf("%+v, %v", res, err)
	}
}

func TestSweepNeedsTwoAnsweredKills(t *testing.T) {
	f := adbtest.Install(t, adbtest.Config{KillIgnored: true, KillAnswers: 1})
	adb.SetSweepTimeout(t, 3*time.Second)
	s := open(t, f)
	sleeper(t, s, "sleeper")
	started := marker(t)
	ran := make(chan struct{})
	go func() {
		s.Run(adb.Cmd{Exe: "sleeper", Args: []string{started}})
		close(ran)
	}()
	t.Cleanup(func() {
		exec.Command("pkill", "-KILL", "-f", f.Root+"/").Run()
		<-ran
	})
	waitFor(t, started)
	// One KILL finds the program and answers; later ones never answer.
	if err := s.Sweep(s.Dir); err != nil {
		t.Fatalf("one answered KILL can't show the program survived: %v", err)
	}
	if !running(filepath.Join(f.Root, s.Dir)) {
		t.Fatal("the program ended, so the sweep was never tested")
	}
}

func TestRunScopeKillsOnlyItsFolder(t *testing.T) {
	f := adbtest.Install(t, adbtest.Config{})
	s := open(t, f)
	sleeper(t, s, "a/sleeper")
	sleeper(t, s, "b/sleeper")
	bStarted := marker(t)
	stopB := make(chan os.Signal, 1)
	other := make(chan adb.Result, 1)
	go func() {
		res, _ := s.Run(adb.Cmd{Exe: "b/sleeper", Args: []string{bStarted}, Scope: "b", Stop: stopB})
		other <- res
	}()
	waitFor(t, bStarted)
	res, err := s.Run(adb.Cmd{Exe: "a/sleeper", Args: []string{marker(t)}, Scope: "a", Timeout: 1500 * time.Millisecond})
	if err != nil || !res.TimedOut {
		t.Fatalf("%+v, %v", res, err)
	}
	if running(filepath.Join(f.Root, s.Dir, "a")) {
		t.Error("the first run still runs")
	}
	// The other run is still going, then ends when stopped.
	if !running(filepath.Join(f.Root, s.Dir, "b")) {
		t.Error("the other run was killed with the first")
	}
	stopB <- os.Interrupt
	if res := <-other; res.Stopped != os.Interrupt {
		t.Errorf("the other run: %+v", res)
	}
}

func TestRunLostConnection(t *testing.T) {
	f := adbtest.Install(t, adbtest.Config{})
	s := open(t, f)
	script(t, s, "p", "exit 1")
	lost := *s
	lost.Serial = "gone"
	_, err := lost.Run(adb.Cmd{Exe: "p"})
	if err == nil || !strings.Contains(err.Error(), "the connection to device gone ended before the program did") {
		t.Fatalf("got %v", err)
	}
	// A program that exits 1 is told apart.
	if res, err := s.Run(adb.Cmd{Exe: "p"}); err != nil || res.Code != 1 {
		t.Errorf("%+v, %v", res, err)
	}
}

func TestNeverTouchesTheServer(t *testing.T) {
	f := adbtest.Install(t, adbtest.Config{})
	s := open(t, f)
	script(t, s, "p", "exit 3")
	s.Run(adb.Cmd{Exe: "p"})
	s.Close()
	for _, call := range f.Calls() {
		if call == "[devices]" || call == "[version]" {
			continue
		}
		if !strings.HasPrefix(call, "[-s][fake-1][") {
			t.Errorf("a call without -s: %s", call)
		}
		for _, bad := range []string{"[kill-server]", "[start-server]", "[reconnect]", "[connect]", "[usb]", "[root]", "[emu]"} {
			if strings.Contains(call, bad) {
				t.Errorf("server call: %s", call)
			}
		}
	}
}

func TestNoServer(t *testing.T) {
	f := adbtest.Install(t, adbtest.Config{NoServer: true})
	path, _ := adb.Find()
	_, err := adb.Devices(path)
	if err == nil || !strings.Contains(err.Error(), "no adb server is running at 127.0.0.1:") || !strings.Contains(err.Error(), "adb start-server") || !strings.Contains(err.Error(), "Android Studio") {
		t.Fatalf("got %v", err)
	}
	if _, err := adb.Open(path, "fake-1", arm64); err == nil {
		t.Error("Open ran without a server")
	}
	if got := f.Calls(); len(got) != 1 || got[0] != "" {
		t.Errorf("adb was called: %v", got)
	}
}

func TestServerVersionMismatch(t *testing.T) {
	f := adbtest.Install(t, adbtest.Config{ServerVersion: 40, ClientVersion: 41})
	path, _ := adb.Find()
	_, err := adb.Devices(path)
	if err == nil || !strings.Contains(err.Error(), "is version 40, but the adb at "+path+" is version 41") {
		t.Fatalf("got %v", err)
	}
	for _, c := range f.Calls() {
		if c != "[version]" && c != "" {
			t.Errorf("a call besides adb version: %s", c)
		}
	}
}

func TestRunKillHangs(t *testing.T) {
	f := adbtest.Install(t, adbtest.Config{})
	s := open(t, f)
	sleeper(t, s, "sleeper")
	t.Setenv("FAKE_ADB_HANG_KILL", "1")
	started := marker(t)
	stop := make(chan os.Signal, 2)
	signaled := make(chan time.Time, 1)
	go func() {
		waitFor(t, started)
		signaled <- time.Now()
		stop <- os.Interrupt
		stop <- os.Interrupt
	}()
	res, _ := s.Run(adb.Cmd{Exe: "sleeper", Args: []string{started}, Stop: stop})
	// The forced kill comes after 10 s, then the sweep may take up to 10 s.
	if d := time.Since(<-signaled); d > 25*time.Second {
		t.Errorf("a hung kill held the second signal for %v", d)
	}
	if res.Stopped != os.Interrupt {
		t.Errorf("%+v", res)
	}
}

func TestRunChecksStatusOnExitZero(t *testing.T) {
	f := adbtest.Install(t, adbtest.Config{ExitZero: true})
	s := open(t, f)
	script(t, s, "p", "exit 3")
	script(t, s, "ok", "exit 0")
	if res, err := s.Run(adb.Cmd{Exe: "p"}); err != nil || res.Code != 3 {
		t.Errorf("exit 3: %+v, %v", res, err)
	}
	if res, err := s.Run(adb.Cmd{Exe: "ok"}); err != nil || res.Code != 0 {
		t.Errorf("exit 0: %+v, %v", res, err)
	}
	// A scope that doesn't exist can't hold the status file.
	if _, err := s.Run(adb.Cmd{Exe: "ok", Scope: "nope"}); err == nil {
		t.Error("a missing status passed")
	}
}

func TestRemove(t *testing.T) {
	f := adbtest.Install(t, adbtest.Config{})
	s := open(t, f)
	file := filepath.Join(t.TempDir(), "p")
	os.WriteFile(file, []byte("x"), 0o644)
	for _, rel := range []string{"a/p", "b/p"} {
		if err := s.Push(file, rel); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Remove("a"); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(f.Tmp(), filepath.Base(s.Dir))
	if _, err := os.Stat(filepath.Join(dir, "a")); err == nil {
		t.Error("a is still there")
	}
	if _, err := os.Stat(filepath.Join(dir, "b", "p")); err != nil {
		t.Error("b went too")
	}
	for _, bad := range []string{"", "..", "/", "../x"} {
		if s.Remove(bad) == nil {
			t.Errorf("removed %q", bad)
		}
	}
}
