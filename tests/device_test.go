package tests

import (
	"bytes"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"testing"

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
}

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
		if err := session.Close(); err != nil {
			t.Errorf("removing %s: %v", session.Dir, err)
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
func (d *device) run(exe string, stdin []byte, env []string) (_, _ []byte, err error) {
	d.slots <- struct{}{}
	defer func() { <-d.slots }()
	n := <-d.next
	d.next <- n + 1
	rel := fmt.Sprintf("run%d", n)
	// Each run's folder goes at once, so a long suite doesn't fill the device.
	defer func() {
		if rmErr := d.session.Remove(rel); rmErr != nil && err == nil {
			err = rmErr
		}
	}()
	name := filepath.Join(rel, "program")
	if err := d.session.Push(exe, name); err != nil {
		return nil, nil, err
	}
	var stdout, stderr bytes.Buffer
	cmd := adb.Cmd{Exe: name, Dir: rel, Scope: rel, Env: env, Stdout: &stdout, Stderr: &stderr, Timeout: programTimeout}
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	res, err := d.session.Run(cmd)
	switch {
	case err != nil:
		return stdout.Bytes(), stderr.Bytes(), err
	case res.TimedOut:
		return stdout.Bytes(), stderr.Bytes(), fmt.Errorf("%s still running after %v, killed", exe, programTimeout)
	case res.Code != 0:
		err = fmt.Errorf("exit status %d", res.Code)
		if msg := adb.Crash(res.Code); msg != "" {
			err = fmt.Errorf("exit status %d: %s", res.Code, msg)
		}
	}
	return stdout.Bytes(), stderr.Bytes(), err
}
