package tests

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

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
