//go:build darwin || linux

package tests

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"

	"github.com/vex-language/vex-lang/compiler/cc"
)

// Checks that channels nothing refers to any more are freed: a loop that
// makes a million of them keeps its peak memory near that of an empty
// program.
func TestChannelsAreCollected(t *testing.T) {
	if _, err := cc.Command(); err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "channels.vx")
	src := `fn main() {
    var n = 0
    for i in 0..1000000 {
        let ch = Channel<int>()
        ch.send(i)
        n += ch.receiveSync() ?? 0
        ch.close()
    }
    println(n)
}
`
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	c, opts, err := compileProgram(path)
	if err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "channels")
	if err := cc.CompileWith(c, exe, opts); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe)
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != "499999500000\n" {
		t.Fatalf("got %q", out)
	}
	peak := cmd.ProcessState.SysUsage().(*syscall.Rusage).Maxrss
	if runtime.GOOS == "linux" {
		peak *= 1024
	}
	// Kept channels took about 160 MB.
	if peak > 64<<20 {
		t.Errorf("peak resident size %d MB, want under 64 MB", peak>>20)
	}
}
