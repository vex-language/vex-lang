package tests

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vex-language/vex-lang/compiler/adb/adbtest"
	"github.com/vex-language/vex-lang/compiler/cc"
)

// The adb runner, against a fake adb that runs shell commands on this
// computer, so the programs are built for it instead of for Android.
func TestDeviceRunner(t *testing.T) {
	// A fake device: its lock stays out of the real lock folder.
	t.Setenv("VEX_DEVICE_LOCK_DIR", t.TempDir())
	if _, err := cc.Command(); err != nil {
		t.Skip(err)
	}
	f := adbtest.Install(t, adbtest.Config{})
	build := func(name, src string) string {
		path := filepath.Join(t.TempDir(), name+".vx")
		if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		code, opts, err := compileFor(path, cc.Host())
		if err != nil {
			t.Fatal(err)
		}
		exe := filepath.Join(t.TempDir(), name)
		if err := cc.CompileWith(code, exe, opts); err != nil {
			t.Fatal(err)
		}
		return exe
	}
	hello := build("hello", "import \"vex:os\"\n\nfn main() {\n    println(\"out\")\n    eprintln(\"err\")\n    let line = input(\"\")\n    println(\"in: {line}\")\n    os.exit(3)\n}\n")
	t.Run("run", func(t *testing.T) {
		system, _ := cc.ParseTarget("android-arm64")
		d := openDevice(t, system)
		got, stderr, err := d.run(hello, []byte("typed\n"), nil)
		if string(got) != "out\nin: typed\n" || string(stderr) != "err\n" || err == nil || err.Error() != "exit status 3" {
			t.Errorf("stdout %q, stderr %q, err %v", got, stderr, err)
		}
		got, _, err = d.run(hello, nil, []string{"VEX_GC_STRESS=1"})
		if string(got) != "out\nin: \n" || err == nil {
			t.Errorf("stdout %q, err %v", got, err)
		}
	})
	if left := f.Left(); len(left) != 0 {
		t.Errorf("left %v on the device", left)
	}
	calls := strings.Join(f.Calls(), "\n")
	for _, run := range []string{"run0", "run1"} {
		if !strings.Contains(calls, "rm -rf '/data/local/tmp/") || !strings.Contains(calls, "/"+run+"'") {
			t.Errorf("%s wasn't removed after its run:\n%s", run, calls)
		}
	}
	for _, c := range f.Calls() {
		if c != "[devices]" && c != "[version]" && !strings.HasPrefix(c, "[-s][fake-1][") {
			t.Errorf("a call without -s: %s", c)
		}
	}
}

// A device that drops during a run and comes back within the wait runs the
// program again, once, and the drop is reported; one that doesn't come
// back fails that run and every later one at once.
func TestDeviceRunnerDrops(t *testing.T) {
	t.Setenv("VEX_DEVICE_LOCK_DIR", t.TempDir())
	if _, err := cc.Command(); err != nil {
		t.Skip(err)
	}
	f := adbtest.Install(t, adbtest.Config{})
	devices := filepath.Join(t.TempDir(), "devices")
	t.Setenv("FAKE_ADB_DEVICES_FILE", devices)
	setDevices := func(s string) {
		if err := os.WriteFile(devices, []byte(s), 0o644); err != nil {
			t.Error(err)
		}
	}
	setDevices("fake-1\tdevice")
	savedWait, savedPoll := deviceReturnWait, devicePoll
	t.Cleanup(func() { deviceReturnWait, devicePoll = savedWait, savedPoll })
	devicePoll = 20 * time.Millisecond

	path := filepath.Join(t.TempDir(), "ok.vx")
	if err := os.WriteFile(path, []byte("fn main() {\n    println(\"ok\")\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, opts, err := compileFor(path, cc.Host())
	if err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(t.TempDir(), "ok")
	if err := cc.CompileWith(code, exe, opts); err != nil {
		t.Fatal(err)
	}
	system, _ := cc.ParseTarget("android-arm64")
	pushes := func() int {
		return strings.Count(strings.Join(f.Calls(), "\n"), "][push][")
	}

	t.Run("comes back", func(t *testing.T) {
		deviceReturnWait = 10 * time.Second
		d := openDevice(t, system)
		before := pushes()
		setDevices("")
		go func() {
			time.Sleep(300 * time.Millisecond)
			setDevices("fake-1\tdevice")
		}()
		got, _, err := d.run(exe, nil, nil)
		if string(got) != "ok\n" || err != nil {
			t.Errorf("stdout %q, err %v", got, err)
		}
		if n := pushes() - before; n != 1 {
			// The first push found no device; the retry's went through.
			t.Errorf("%d pushes went through, want 1", n)
		}
		if r := d.dropReport(); !strings.HasPrefix(r, "1 drop (") || !strings.HasSuffix(r, "), came back each time") {
			t.Errorf("report %q", r)
		}
	})

	t.Run("listed before its shell works", func(t *testing.T) {
		deviceReturnWait = 10 * time.Second
		setDevices("fake-1\tdevice")
		d := openDevice(t, system)
		down := filepath.Join(t.TempDir(), "shell-down")
		t.Setenv("FAKE_ADB_SHELL_DOWN", down)
		setDevices("")
		go func() {
			time.Sleep(200 * time.Millisecond)
			os.WriteFile(down, nil, 0o644)
			setDevices("fake-1\tdevice")
			time.Sleep(300 * time.Millisecond)
			os.Remove(down)
		}()
		got, _, err := d.run(exe, nil, nil)
		if string(got) != "ok\n" || err != nil {
			t.Errorf("stdout %q, err %v", got, err)
		}
	})

	t.Run("lost", func(t *testing.T) {
		deviceReturnWait = 300 * time.Millisecond
		setDevices("fake-1\tdevice")
		d := openDevice(t, system)
		setDevices("")
		start := time.Now()
		_, _, err := d.run(exe, nil, nil)
		if err == nil || !strings.Contains(err.Error(), "didn't come back within 300ms") {
			t.Errorf("got %v, want the device lost", err)
		}
		if took := time.Since(start); took < 300*time.Millisecond || took > 5*time.Second {
			t.Errorf("the lost run took %v", took)
		}
		start = time.Now()
		_, _, err2 := d.run(exe, nil, nil)
		if err2 == nil || err2.Error() != err.Error() || time.Since(start) > 100*time.Millisecond {
			t.Errorf("the next run: %v after %v, want the same error at once", err2, time.Since(start))
		}
		if r := d.dropReport(); !strings.HasSuffix(r, "lost for good") {
			t.Errorf("report %q", r)
		}
		setDevices("fake-1\tdevice")
	})
}
