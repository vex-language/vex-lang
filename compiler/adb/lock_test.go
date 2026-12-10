package adb

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Runs held by two runners at once take turns: the second waits for the
// first and gets the device once it is released, and the file says who
// holds it while it is held and is empty after.
func TestLockDeviceSerializes(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("VEX_DEVICE_LOCK_DIR", dir)
	t.Setenv("VEX_DEVICE_LOCK_WAIT", "30s")
	saved := lockPoll
	lockPoll = 10 * time.Millisecond
	t.Cleanup(func() { lockPoll = saved })

	var inside, most atomic.Int32
	var wg sync.WaitGroup
	for i := range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			unlock, err := LockDevice("SERIAL1", "test", "run "+string(rune('a'+i)), time.Minute)
			if err != nil {
				t.Error(err)
				return
			}
			n := inside.Add(1)
			if n > most.Load() {
				most.Store(n)
			}
			data, _ := os.ReadFile(filepath.Join(dir, "SERIAL1.lock"))
			for _, key := range []string{"holder=test\n", "pid=", "start=", "purpose=run ", "until="} {
				if !strings.Contains(string(data), key) {
					t.Errorf("the lock file lacks %q:\n%s", key, data)
				}
			}
			time.Sleep(100 * time.Millisecond)
			inside.Add(-1)
			unlock()
		}()
	}
	wg.Wait()
	if most.Load() != 1 {
		t.Errorf("%d runs held the device at once", most.Load())
	}
	if data, err := os.ReadFile(filepath.Join(dir, "SERIAL1.lock")); err != nil || len(data) != 0 {
		t.Errorf("after release the lock file holds %q, %v; want it empty", data, err)
	}
}

// A device another process holds makes the wait run out with an error
// naming the holder, as written by tools such as vex-ui's.
func TestLockDeviceNamesHolder(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("needs python3 to hold the lock from another process")
	}
	dir := t.TempDir()
	t.Setenv("VEX_DEVICE_LOCK_DIR", dir)
	t.Setenv("VEX_DEVICE_LOCK_WAIT", "1")
	path := filepath.Join(dir, "SERIAL2.lock")
	holder := exec.Command("python3", "-c", `
import fcntl, sys, time
f = open(sys.argv[1], "a+")
fcntl.flock(f, fcntl.LOCK_EX)
f.seek(0); f.truncate()
f.write("holder=vex-ui:android-batch\npid=4242\nstart=2026-12-10T09:53:57Z\npurpose=e2e tests\nuntil=2026-12-10T10:53:57Z\n"); f.flush()
print("held", flush=True)
time.sleep(30)
`, path)
	out, err := holder.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := holder.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { holder.Process.Kill(); holder.Wait() })
	buf := make([]byte, 5)
	if _, err := out.Read(buf); err != nil || string(buf) != "held\n" {
		t.Fatalf("the holder didn't start: %q, %v", buf, err)
	}
	start := time.Now()
	_, err = LockDevice("SERIAL2", "test", "unit test", 0)
	if err == nil {
		t.Fatal("got the device another process holds")
	}
	want := "device SERIAL2 is in use by vex-ui:android-batch (pid 4242, since 2026-12-10T09:53:57Z, until 2026-12-10T10:53:57Z: e2e tests); waited 1s"
	if !strings.Contains(err.Error(), want) {
		t.Errorf("got %q, want it to contain %q", err, want)
	}
	if d := time.Since(start); d < time.Second || d > 5*time.Second {
		t.Errorf("waited %v, want about 1 s", d)
	}

	// Once the holder ends, the device is free, whatever the file says.
	holder.Process.Kill()
	holder.Wait()
	unlock, err := LockDevice("SERIAL2", "test", "after", 0)
	if err != nil {
		t.Fatalf("after the holder ended: %v", err)
	}
	unlock()
}

// The wait is a duration or a number of seconds; anything else is an
// error that says what to give.
func TestLockWait(t *testing.T) {
	for _, c := range []struct {
		v    string
		want time.Duration
		bad  bool
	}{
		{"", defaultLockWait, false},
		{"90s", 90 * time.Second, false},
		{"5", 5 * time.Second, false},
		{"0", 0, false},
		{"soon", 0, true},
		{"-3", 0, true},
	} {
		t.Setenv("VEX_DEVICE_LOCK_WAIT", c.v)
		got, err := lockWait()
		if (err != nil) != c.bad || got != c.want {
			t.Errorf("%q: got %v, %v", c.v, got, err)
		}
	}
}
