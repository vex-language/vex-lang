// Package adb runs programs on Android devices and emulators through
// the adb command line tool, for `vex test --target android-*` and the
// test suite's adb runner.
//
// It never starts, stops or restarts the adb server: before any adb call
// it checks that a server is listening, and that its version is the
// adb client's, since a client that finds another version kills the
// server and starts its own, which drops Android Studio's devices. It
// then only runs `adb devices`, `adb version` and commands with
// `-s <serial>`. A run copies its files into a folder of its own under
// /data/local/tmp and removes that folder and nothing else.
package adb

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/vex-language/vex-lang/compiler/cc"
	"github.com/vex-language/vex-lang/compiler/panics"
)

// The folder on a device that runs copy their own folders into.
const TmpRoot = "/data/local/tmp"

// A device or emulator listed by `adb devices`.
type Device struct {
	// The serial number to give `adb -s`, such as emulator-5554.
	Serial string

	// What adb says about it: device when it is ready, else unauthorized,
	// offline and the like.
	State string
}

// Returns the adb to run: the first on the PATH, else the one in the
// platform-tools folder of an Android SDK.
func Find() (string, error) {
	if p, err := exec.LookPath("adb"); err == nil {
		return p, nil
	}
	name := "adb"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	for _, sdk := range cc.AndroidSDKs() {
		p := filepath.Join(sdk, "platform-tools", name)
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p, nil
		}
	}
	return "", errors.New("adb wasn't found; install the Android SDK Platform-Tools and put them on the PATH, or set ANDROID_HOME")
}

// Returns the address of the adb server the client talks to.
func serverAddr() string {
	host, port := os.Getenv("ANDROID_ADB_SERVER_ADDRESS"), os.Getenv("ANDROID_ADB_SERVER_PORT")
	if host == "" {
		host = "127.0.0.1"
	}
	if port == "" {
		port = "5037"
	}
	return net.JoinHostPort(host, port)
}

var clientVersionRE = regexp.MustCompile(`(?m)^Android Debug Bridge version \d+\.\d+\.(\d+)`)

// Asks the adb server at [addr] for its version with the host:version
// request. It returns false when the server doesn't answer as one.
func serverVersion(conn net.Conn) (int, bool) {
	conn.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err := io.WriteString(conn, "000chost:version"); err != nil {
		return 0, false
	}
	var head [8]byte
	if _, err := io.ReadFull(conn, head[:]); err != nil || string(head[:4]) != "OKAY" {
		return 0, false
	}
	n, err := strconv.ParseUint(string(head[4:]), 16, 16)
	if err != nil || n == 0 || n > 16 {
		return 0, false
	}
	body := make([]byte, n)
	if _, err := io.ReadFull(conn, body); err != nil {
		return 0, false
	}
	v, err := strconv.ParseUint(string(body), 16, 31)
	return int(v), err == nil
}

// Checks that an adb server is listening and that it has the version
// of [adb], and says what to do when not. It never starts or stops a
// server: `adb version` doesn't touch one, and the version of the
// server is read from the socket.
func CheckServer(adb string) error {
	addr := serverAddr()
	conn, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		return fmt.Errorf("no adb server is running at %s; vex doesn't start one, since a new server can replace the one Android Studio uses; start one with adb start-server, or open Android Studio, then run again", addr)
	}
	defer conn.Close()
	server, ok := serverVersion(conn)
	if !ok {
		return nil
	}
	out, err := capture(adb, "", "version")
	if err != nil {
		return err
	}
	m := clientVersionRE.FindStringSubmatch(out)
	if m == nil {
		return nil
	}
	if client, _ := strconv.Atoi(m[1]); client != server {
		return fmt.Errorf("the adb server at %s is version %d, but the adb at %s is version %d; adb would stop that server and start its own, which disconnects Android Studio's devices; use the adb the server runs (put its platform-tools first on the PATH, or set ANDROID_HOME), or stop the server yourself with adb kill-server", addr, server, adb, client)
	}
	return nil
}

// Lists the devices adb knows about, after [CheckServer].
func Devices(adb string) ([]Device, error) {
	if err := CheckServer(adb); err != nil {
		return nil, err
	}
	out, err := capture(adb, "", "devices")
	if err != nil {
		return nil, err
	}
	return ParseDevices(out), nil
}

// Parses the output of `adb devices`.
func ParseDevices(out string) []Device {
	var devs []Device
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "*") || strings.HasPrefix(line, "List of devices") {
			continue
		}
		serial, state, ok := strings.Cut(line, "\t")
		if !ok {
			f := strings.Fields(line)
			if len(f) < 2 {
				continue
			}
			serial, state = f[0], strings.Join(f[1:], " ")
		}
		state, _, _ = strings.Cut(strings.TrimSpace(state), " (")
		devs = append(devs, Device{Serial: strings.TrimSpace(serial), State: state})
	}
	return devs
}

// Chooses the device to run on among [devs]: the one named by [serial]
// when it isn't empty, else the only one. [flag] names the option that
// takes a serial, for the message that asks for one.
func Choose(devs []Device, serial, flag string) (Device, error) {
	if serial != "" {
		for _, d := range devs {
			if d.Serial == serial {
				return d, ready(d)
			}
		}
		if len(devs) == 0 {
			return Device{}, fmt.Errorf("no device with serial %s is connected; no Android device is connected at all", serial)
		}
		return Device{}, fmt.Errorf("no device with serial %s is connected; connected devices:\n%s", serial, list(devs))
	}
	switch len(devs) {
	case 0:
		return Device{}, errors.New("no Android device is connected; connect one with USB debugging turned on, or start an emulator, then check adb devices")
	case 1:
		return devs[0], ready(devs[0])
	}
	return Device{}, fmt.Errorf("more than one Android device is connected; choose one with %s <serial> or ANDROID_SERIAL:\n%s", flag, list(devs))
}

// Returns the devices of [devs], one to a line.
func list(devs []Device) string {
	lines := make([]string, len(devs))
	for i, d := range devs {
		lines[i] = "  " + d.Serial + "\t" + d.State
	}
	return strings.Join(lines, "\n")
}

// Returns why [d] can't run programs, or nil when it is ready.
func ready(d Device) error {
	switch d.State {
	case "device":
		return nil
	case "unauthorized":
		return fmt.Errorf("device %s is unauthorized; unlock it and allow USB debugging from this computer, then run again", d.Serial)
	case "offline":
		return fmt.Errorf("device %s is offline; reconnect its cable or restart the emulator, then run again", d.Serial)
	}
	return fmt.Errorf("device %s isn't ready (adb says %q); it must be listed as device by adb devices", d.Serial, d.State)
}

// Returns the Android ABI a program for [t] needs.
func ABI(t cc.Target) (string, error) {
	if t.OS == "android" {
		switch t.Arch {
		case "arm64":
			return "arm64-v8a", nil
		case "armv7":
			return "armeabi-v7a", nil
		case "x64":
			return "x86_64", nil
		}
	}
	return "", fmt.Errorf("%s isn't an Android target", t)
}

// A folder of one run on a device.
type Session struct {
	// The adb to run.
	ADB string

	// The serial of the device, given to every call as `-s`.
	Serial string

	// The folder on the device, under [TmpRoot], that holds this run's
	// files.
	Dir string
}

var dirRE = regexp.MustCompile(`^/data/local/tmp/vex-[0-9a-f]{12}$`)

// Checks that the device [serial] can run programs for [t], and makes
// the folder they are copied into. Close the session to remove it.
func Open(adb, serial string, t cc.Target) (*Session, error) {
	abi, err := ABI(t)
	if err != nil {
		return nil, err
	}
	if err := CheckServer(adb); err != nil {
		return nil, err
	}
	feats, err := capture(adb, serial, "features")
	if err != nil {
		return nil, err
	}
	if !slicesContains(strings.Fields(strings.ReplaceAll(feats, ",", " ")), "shell_v2") {
		return nil, fmt.Errorf("device %s is too old: its adb shell doesn't pass on exit codes, which Android 7.0 (API 24) and later do", serial)
	}
	abis, err := deviceABIs(adb, serial)
	if err != nil {
		return nil, err
	}
	if !slicesContains(abis, abi) {
		return nil, fmt.Errorf("device %s runs %s, not %s: %s programs need the %s ABI", serial, strings.Join(abis, ", "), abi, t, abi)
	}
	var id [6]byte
	if _, err := rand.Read(id[:]); err != nil {
		return nil, err
	}
	s := &Session{ADB: adb, Serial: serial, Dir: TmpRoot + "/vex-" + hex.EncodeToString(id[:])}
	if _, err := capture(adb, serial, "shell", "-T", "mkdir "+quote(s.Dir)); err != nil {
		return nil, fmt.Errorf("making %s on the device: %w", s.Dir, err)
	}
	return s, nil
}

// Returns the ABIs device [serial] runs, most preferred first.
func deviceABIs(adb, serial string) ([]string, error) {
	for _, prop := range []string{"ro.product.cpu.abilist", "ro.product.cpu.abi"} {
		out, err := capture(adb, serial, "shell", "-T", "getprop "+prop)
		if err != nil {
			return nil, err
		}
		if abis := strings.FieldsFunc(out, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' || r == '\r' }); len(abis) > 0 {
			return abis, nil
		}
	}
	return nil, fmt.Errorf("device %s doesn't say which ABI it runs", serial)
}

// Removes the session's folder, and stops what still runs from it. It
// removes nothing else.
func (s *Session) Close() error {
	if !dirRE.MatchString(s.Dir) {
		return fmt.Errorf("refusing to remove %q", s.Dir)
	}
	_, err := capture(s.ADB, s.Serial, "shell", "-T", killCommand(s.Dir, "KILL")+"; rm -rf "+quote(s.Dir))
	return err
}

// Removes the folder [rel] in the session's folder, and what still runs
// from it. It removes nothing else.
func (s *Session) Remove(rel string) error {
	if !dirRE.MatchString(s.Dir) {
		return fmt.Errorf("refusing to remove %q", s.Dir)
	}
	remote, err := s.remote(rel)
	if err != nil {
		return err
	}
	_, err = capture(s.ADB, s.Serial, "shell", "-T", killCommand(remote, "KILL")+"; rm -rf "+quote(remote))
	return err
}

// Checks that [rel] names a place inside the session's folder.
func (s *Session) remote(rel string) (string, error) {
	if rel == "" || path.IsAbs(rel) || path.Clean(rel) != rel || rel == ".." || strings.HasPrefix(rel, "../") {
		return "", fmt.Errorf("%q isn't a path inside the folder on the device", rel)
	}
	return s.Dir + "/" + rel, nil
}

// Copies the file [local] to [rel] in the session's folder.
func (s *Session) Push(local, rel string) error {
	remote, err := s.remote(rel)
	if err != nil {
		return err
	}
	if dir := path.Dir(remote); dir != s.Dir {
		if _, err := capture(s.ADB, s.Serial, "shell", "-T", "mkdir -p "+quote(dir)); err != nil {
			return err
		}
	}
	if _, err := capture(s.ADB, s.Serial, "push", local, remote); err != nil {
		return fmt.Errorf("copying %s to the device: %w", filepath.Base(local), err)
	}
	return nil
}

// Copies the contents of the folder [local] into [rel] in the session's
// folder.
func (s *Session) PushDir(local, rel string) error {
	remote, err := s.remote(rel)
	if err != nil {
		return err
	}
	if _, err := capture(s.ADB, s.Serial, "shell", "-T", "mkdir -p "+quote(remote)); err != nil {
		return err
	}
	if _, err := capture(s.ADB, s.Serial, "push", filepath.Clean(local)+string(filepath.Separator)+".", remote); err != nil {
		return fmt.Errorf("copying %s to the device: %w", local, err)
	}
	return nil
}

// A program to run on the device.
type Cmd struct {
	// The program, a path in the session's folder, copied there by
	// [Session.Push].
	Exe string

	// The folder it runs in, in the session's folder; the session's
	// folder when empty.
	Dir string

	// The folder holding everything this run starts, which a timeout or a
	// signal stops; the session's folder when empty. It also holds the file
	// the exit status is written to.
	Scope string

	// Its arguments and, as KEY=VALUE, the variables it gets besides the
	// device's own.
	Args, Env []string

	// Where its input comes from, none when nil, and where its standard
	// output and error go. Both are passed on as they are.
	Stdin          io.Reader
	Stdout, Stderr io.Writer

	// How long it may run; zero means as long as it takes.
	Timeout time.Duration

	// Signals that ask for the run to stop: the first stops the program
	// on the device the way it would be stopped there, a second or ten
	// seconds later kills it.
	Stop <-chan os.Signal
}

// How a run ended.
type Result struct {
	// The program's exit status. A program a signal ended has 128 plus its
	// number, as adb reports it.
	Code int

	// Whether [Cmd.Timeout] ran out and the program was killed.
	TimedOut bool

	// The signal that stopped the run, if one did.
	Stopped os.Signal
}

// How long a command that kills what runs on the device may take.
const killTimeout = 10 * time.Second

var envKey = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// The script that runs the program on the device: its arguments are the
// folder to run in, the file the exit status goes to, the program and
// its arguments.
const runScript = `w=$1; st=$2; x=$3; shift 3
rm -f "$st"
cd "$w" && chmod 755 "$x" || { echo 126 >"$st"; exit 126; }
"$x" "$@"; s=$?; echo $s >"$st"; exit $s`

// Runs [c] on the device and returns how it ended. The program's output
// is passed on byte for byte, and its status is the one it exited with.
func (s *Session) Run(c Cmd) (Result, error) {
	exe, err := s.remote(c.Exe)
	if err != nil {
		return Result{}, err
	}
	dir, scope := s.Dir, s.Dir
	if c.Dir != "" {
		if dir, err = s.remote(c.Dir); err != nil {
			return Result{}, err
		}
	}
	if c.Scope != "" {
		if scope, err = s.remote(c.Scope); err != nil {
			return Result{}, err
		}
	}
	words := []string{}
	if len(c.Env) > 0 {
		words = append(words, "env")
		for _, kv := range c.Env {
			if k, _, ok := strings.Cut(kv, "="); !ok || !envKey.MatchString(k) {
				return Result{}, fmt.Errorf("%q isn't a variable the device's shell can take", kv)
			}
			words = append(words, quote(kv))
		}
	}
	status := scope + "/.status"
	words = append(words, "sh", "-c", quote(runScript), "sh", quote(dir), quote(status), quote(exe))
	for _, a := range c.Args {
		words = append(words, quote(a))
	}
	cmd := exec.Command(s.ADB, "-s", s.Serial, "shell", "-T", strings.Join(words, " "))
	cmd.Stdin, cmd.Stdout, cmd.Stderr = c.Stdin, c.Stdout, c.Stderr
	cmd.WaitDelay = 5 * time.Second
	if err := cmd.Start(); err != nil {
		return Result{}, err
	}
	done := make(chan error, 1)
	// A panic on one of the run's goroutines, raised again on this one.
	crash := make(chan *panics.Worker, 1)
	report := func(w *panics.Worker) {
		select {
		case crash <- w:
		default:
		}
	}
	panics.Go(report, func() {
		panics.Plant("adb-wait")
		done <- cmd.Wait()
	})
	var timeout <-chan time.Time
	if c.Timeout > 0 {
		timer := time.NewTimer(c.Timeout)
		defer timer.Stop()
		timeout = timer.C
	}
	var res Result
	var escalate <-chan time.Time
	over := make(chan struct{})
	defer close(over)
	// A kill that hangs mustn't stop the loop from seeing more signals.
	// One that finds nothing to signal came before the program started on
	// the device, and one that fails or runs out of time may not have
	// signaled it, so either is sent again until it finds the program or
	// the run ends.
	kill := func(sig string) {
		panics.Go(report, func() {
			panics.Plant("adb-kill")
			for {
				if n, err := s.signal(scope, sig, killTimeout); err == nil && n > 0 {
					return
				}
				select {
				case <-over:
					return
				case <-time.After(100 * time.Millisecond):
				}
			}
		})
	}
	for {
		select {
		case w := <-crash:
			// The program on the device is left running.
			cmd.Process.Kill()
			panic(w)
		case err := <-done:
			select {
			case w := <-crash:
				panic(w)
			default:
			}
			res, err := s.finish(res, err, status)
			// A stop or a timeout may end adb before the program, and the
			// signals sent so far may not have reached it.
			if res.Stopped != nil || res.TimedOut {
				if werr := s.sweep(scope); werr != nil && err == nil {
					err = werr
				}
			}
			return res, err
		case <-timeout:
			// A Vex program prints the stack of every task on SIGQUIT,
			// then ends; one that doesn't is killed soon after.
			timeout = nil
			res.TimedOut = true
			kill("QUIT")
			escalate = time.After(5 * time.Second)
		case sig := <-c.Stop:
			if res.Stopped != nil {
				kill("KILL")
				cmd.Process.Kill()
				continue
			}
			res.Stopped = sig
			name := "TERM"
			if sig == os.Interrupt {
				name = "INT"
			}
			kill(name)
			escalate = time.After(10 * time.Second)
		case <-escalate:
			escalate = nil
			kill("KILL")
			cmd.Process.Kill()
		}
	}
}

// How long [Session.sweep] may take to make sure a stopped run left
// nothing behind; a scan of a busy device's processes can take seconds.
var sweepTimeout = 10 * time.Second

// Sends [sig] to every process on the device running a file under
// [scope], and returns how many it found; the command may take [limit].
func (s *Session) signal(scope, sig string, limit time.Duration) (int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	out, err := exec.CommandContext(ctx, s.ADB, "-s", s.Serial, "shell", "-T", killCommand(scope, sig)).Output()
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(string(out)))
}

// Kills what still runs under [scope] until the device reports nothing
// left. It returns an error only when the program is still there after a
// KILL the device confirmed sending, within [sweepTimeout]; a device that
// doesn't answer in time leaves that unknown.
func (s *Session) sweep(scope string) error {
	deadline := time.Now().Add(sweepTimeout)
	killed := false
	for {
		left := time.Until(deadline)
		if left <= 0 {
			return nil
		}
		n, err := s.signal(scope, "KILL", left)
		switch {
		case err != nil:
			// An attempt that fails or runs out of time says nothing.
			time.Sleep(50 * time.Millisecond)
			continue
		case n == 0:
			return nil
		case killed:
			// An earlier answered KILL reached the program, and it is
			// still there.
			return fmt.Errorf("the program still runs on device %s after the run was stopped", s.Serial)
		}
		// This KILL found the program; give it time to end before looking
		// again.
		killed = true
		time.Sleep(500 * time.Millisecond)
	}
}

// Returns how the run of adb ended with [err]: its exit status is the
// program's, which the status file confirms, since adb uses 1 and 255 for
// its own failures and an old adb client reports 0 whatever the program
// did.
func (s *Session) finish(res Result, err error, status string) (Result, error) {
	var exit *exec.ExitError
	switch {
	case err == nil:
		out, serr := capture(s.ADB, s.Serial, "shell", "-T", "cat "+quote(status))
		n, perr := strconv.Atoi(strings.TrimSpace(out))
		if serr != nil || perr != nil {
			if res.TimedOut || res.Stopped != nil {
				return res, nil
			}
			return res, fmt.Errorf("adb ended the run on device %s without saying how the program ended: its exit status file is missing or unreadable", s.Serial)
		}
		res.Code = n
		return res, nil
	case !errors.As(err, &exit):
		return res, err
	}
	code := exit.ExitCode()
	out, serr := capture(s.ADB, s.Serial, "shell", "-T", "cat "+quote(status))
	n, perr := strconv.Atoi(strings.TrimSpace(out))
	if serr == nil && perr == nil && (n == code || code < 0) {
		res.Code = n
		return res, nil
	}
	switch {
	case res.TimedOut:
		res.Code = 128 + 9
		return res, nil
	case res.Stopped != nil:
		res.Code = 130
		if sig, ok := res.Stopped.(syscall.Signal); ok {
			res.Code = 128 + int(sig)
		}
		return res, nil
	}
	return res, fmt.Errorf("the connection to device %s ended before the program did (adb exited with status %d)", s.Serial, code)
}

// The signals programs on the device are ended by, with the names Go
// gives them on Linux.
var signalNames = map[int]string{
	1: "hangup", 2: "interrupt", 3: "quit", 4: "illegal instruction", 5: "trace/breakpoint trap",
	6: "aborted", 7: "bus error", 8: "floating point exception", 9: "killed", 11: "segmentation fault",
	13: "broken pipe", 15: "terminated",
}

// Returns what vex says about a program that ended with status [code],
// or "" when nothing: statuses of 128 plus a signal number are signals,
// and a closed pipe, an interrupt or a request to stop end a program as
// they would end any other.
func Crash(code int) string {
	if code <= 128 || code > 128+31 {
		return ""
	}
	switch sig := code - 128; sig {
	case 1, 2, 13, 15:
		return ""
	case 9:
		return "the program was killed"
	default:
		name, ok := signalNames[sig]
		if !ok {
			name = "signal " + strconv.Itoa(sig)
		}
		return fmt.Sprintf("the program crashed (%s); this is a bug in vex", name)
	}
}

// Returns the command that sends signal [sig] to every process on the
// device running a file under [scope], and nothing else. It prints how
// many processes it signaled.
func killCommand(scope, sig string) string {
	const script = `n=0; for p in /proc/[0-9]*; do case "$(readlink "$p/exe" 2>/dev/null)" in "$1"/*) kill -"$2" "${p#/proc/}" 2>/dev/null; n=$((n+1));; esac; done; echo $n; exit 0`
	return "sh -c " + quote(script) + " sh " + quote(scope) + " " + sig
}

// Returns [s] quoted for the device's shell.
func quote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func slicesContains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// Runs adb with [args] for the device [serial], when it isn't empty, and
// returns its standard output.
func capture(adb, serial string, args ...string) (string, error) {
	if serial != "" {
		args = append([]string{"-s", serial}, args...)
	}
	cmd := exec.Command(adb, args...)
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(stdout.String())
		}
		if msg == "" {
			msg = err.Error()
		}
		return stdout.String(), fmt.Errorf("adb %s: %s", strings.Join(args, " "), msg)
	}
	return stdout.String(), nil
}
