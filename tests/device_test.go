package tests

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/vex-language/vex-lang/compiler/adb"
	"github.com/vex-language/vex-lang/compiler/cc"
)

// The programs that run on a device at once, which a phone takes more
// of than the go test default would give it.
const deviceParallel = 4

// Runs programs on an Android device through adb, each in a folder of
// its own inside one the suite removes at the end.
type device struct {
	session *adb.Session
	slots   chan struct{}
	next    chan int

	// Held while a run waits for the device to come back.
	mu sync.Mutex
	// When the device dropped, each time.
	drops []time.Time
	// When it last came back.
	back time.Time
	// Why every run fails at once, once the device didn't come back.
	lost error
}

// How long a run waits for a device that dropped to come back.
var deviceReturnWait = 30 * time.Second

// How often a run looks for a device that dropped.
var devicePoll = time.Second

// Chooses the device (-serial, $ANDROID_SERIAL, else the only one),
// checks it runs programs for [system], and makes the folder they are
// copied to. The folder goes when the test ends, and when go test is
// interrupted.
func openDevice(t *testing.T, system cc.Target) *device {
	t.Helper()
	path, err := adb.Find()
	if err != nil {
		t.Fatal(err)
	}
	want := *serial
	if want == "" {
		want = os.Getenv("ANDROID_SERIAL")
	}
	devs, err := adb.Devices(path)
	if err != nil {
		t.Fatal(err)
	}
	dev, err := adb.Choose(devs, want, "-serial")
	if err != nil {
		t.Fatal(err)
	}
	// Other runs may drive the same device; they take turns.
	unlock, err := adb.LockDevice(dev.Serial, "go test ./tests", t.Name()+" on "+system.String(), 0)
	if err != nil {
		t.Fatal(err)
	}
	session, err := adb.Open(path, dev.Serial, system)
	if err != nil {
		unlock()
		t.Fatal(err)
	}
	d := &device{session: session, slots: make(chan struct{}, deviceParallel), next: make(chan int, 1)}
	d.next <- 0
	var closed = make(chan struct{})
	t.Cleanup(func() {
		if report := d.dropReport(); report != "" {
			fmt.Printf("device %s: %s\n", dev.Serial, report)
		}
		if d.lostErr() == nil {
			if err := session.Close(); err != nil {
				t.Errorf("removing %s: %v", session.Dir, err)
			}
		}
		unlock()
		close(closed)
	})
	// go test ends on an interrupt without running cleanups.
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	go func() {
		select {
		case sig := <-stop:
			session.Close()
			os.Exit(128 + int(sig.(syscall.Signal)))
		case <-closed:
			signal.Stop(stop)
		}
	}()
	t.Logf("running on %s (%s)", dev.Serial, system)
	return d
}

// Copies [exe] to the device and runs it there with [stdin] and [env],
// like running it on this computer, and returns what it wrote to standard
// output and error. It fails as a program that exits with an error does,
// and when it runs longer than [programTimeout].
//
// A run that loses the device, such as to a USB drop, waits up to
// [deviceReturnWait] for it to come back and runs again, once; each drop
// is reported with its time. A device that doesn't come back fails this
// run and every one after it.
func (d *device) run(exe string, stdin []byte, env []string) (_, _ []byte, err error) {
	d.slots <- struct{}{}
	defer func() { <-d.slots }()
	if err := d.lostErr(); err != nil {
		return nil, nil, err
	}
	stdout, stderr, dropped, err := d.attempt(exe, stdin, env)
	if !dropped {
		return stdout, stderr, err
	}
	if rerr := d.recover(err); rerr != nil {
		return stdout, stderr, rerr
	}
	stdout, stderr, dropped, err = d.attempt(exe, stdin, env)
	if dropped {
		err = fmt.Errorf("device %s failed again after it came back, not retried: %w", d.session.Serial, err)
	}
	return stdout, stderr, err
}

// Returns why every run fails, once the device didn't come back, or nil.
func (d *device) lostErr() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.lost
}

// Reports whether the device is ready: adb lists it, and its shell runs
// a command, which it may not for a moment after it is listed again.
func (d *device) ready() bool {
	devs, err := adb.Devices(d.session.ADB)
	if err != nil {
		return false
	}
	listed := false
	for _, dev := range devs {
		if dev.Serial == d.session.Serial {
			listed = dev.State == "device"
		}
	}
	if !listed {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, d.session.ADB, "-s", d.session.Serial, "shell", "-T", "true").Run() == nil
}

// Waits for the device after a run failed talking to it with [cause],
// and returns nil once it is ready again, reporting the drop, or the error
// every later run fails with when it doesn't come back in time. Runs that
// fail at once share one wait and one report.
func (d *device) recover(cause error) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.lost != nil {
		return d.lost
	}
	serial := d.session.Serial
	if time.Since(d.back) < 2*devicePoll && d.ready() {
		// Another run has just waited for this drop.
		return nil
	}
	at := time.Now()
	d.drops = append(d.drops, at)
	fmt.Printf("device %s: drop %d at %s (%v); waiting up to %v for it\n", serial, len(d.drops), at.Format("15:04:05"), cause, deviceReturnWait)
	for deadline := at.Add(deviceReturnWait); ; time.Sleep(devicePoll) {
		if d.ready() {
			d.back = time.Now()
			fmt.Printf("device %s: back after %.1f s; the run goes again, once\n", serial, d.back.Sub(at).Seconds())
			return nil
		}
		if time.Now().After(deadline) {
			break
		}
	}
	d.lost = fmt.Errorf("device %s dropped at %s and didn't come back within %v: %w", serial, at.Format("15:04:05"), deviceReturnWait, cause)
	fmt.Printf("%v\n", d.lost)
	return d.lost
}

// Returns a summary of the drops, such as "1 drop (11:46:03), came back",
// or "" when there were none.
func (d *device) dropReport() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.drops) == 0 {
		return ""
	}
	times := make([]string, len(d.drops))
	for i, at := range d.drops {
		times[i] = at.Format("15:04:05")
	}
	plural := "s"
	if len(d.drops) == 1 {
		plural = ""
	}
	end := "came back each time"
	if d.lost != nil {
		end = "lost for good"
	}
	return fmt.Sprintf("%d drop%s (%s), %s", len(d.drops), plural, strings.Join(times, ", "), end)
}

// Runs [exe] once, and reports whether it failed talking to the device
// rather than in the program: copying it, running adb or cleaning up.
func (d *device) attempt(exe string, stdin []byte, env []string) (_, _ []byte, dropped bool, err error) {
	n := <-d.next
	d.next <- n + 1
	rel := fmt.Sprintf("run%d", n)
	// Each run's folder goes at once, so a long suite doesn't fill the device.
	defer func() {
		if dropped {
			return
		}
		if rmErr := d.session.Remove(rel); rmErr != nil && err == nil {
			if rerr := d.recover(rmErr); rerr != nil {
				err = rerr
			} else if rmErr := d.session.Remove(rel); rmErr != nil {
				err = rmErr
			}
		}
	}()
	name := filepath.Join(rel, "program")
	if err := d.session.Push(exe, name); err != nil {
		return nil, nil, true, err
	}
	var stdout, stderr bytes.Buffer
	cmd := adb.Cmd{Exe: name, Dir: rel, Scope: rel, Env: env, Stdout: &stdout, Stderr: &stderr, Timeout: programTimeout}
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	res, err := d.session.Run(cmd)
	switch {
	case err != nil:
		return stdout.Bytes(), stderr.Bytes(), true, err
	case res.TimedOut:
		return stdout.Bytes(), stderr.Bytes(), false, fmt.Errorf("%s still running after %v (the limit, from %s), killed", exe, programTimeout, programTimeoutFrom)
	case res.Code != 0:
		err = fmt.Errorf("exit status %d", res.Code)
		if msg := adb.Crash(res.Code); msg != "" {
			err = fmt.Errorf("exit status %d: %s", res.Code, msg)
		}
	}
	return stdout.Bytes(), stderr.Bytes(), false, err
}
