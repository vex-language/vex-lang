//go:build darwin || linux

package tests

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/vex-language/vex-lang/compiler/cc"
)

// Checks that channels nothing refers to any more are freed: a loop that
// makes a million of them keeps its peak memory near that of an empty
// program.
func TestChannelsAreCollected(t *testing.T) {
	out := peakUnder(t, `fn main() {
    var n = 0
    for i in 0..1000000 {
        let ch = Channel<int>()
        ch.send(i)
        n += ch.receiveSync() ?? 0
        ch.close()
    }
    println(n)
}
`)
	if out != "499999500000" {
		t.Fatalf("got %q", out)
	}
}

// Checks that a message dropped unread, waiting in a channel that is
// freed, drops the channels it holds, so they are freed too.
func TestDroppedMessagesFreeTheirChannels(t *testing.T) {
	out := peakUnder(t, `fn main() {
    var n = 0
    for i in 0..1000000 {
        let outer = Channel<Channel<int>>()
        let inner = Channel<int>()
        inner.send(i)
        outer.send(inner)
        n += 1
    }
    println(n)
}
`)
	if out != "1000000" {
		t.Fatalf("got %q", out)
	}
}

// Builds and runs the program [src], checks that its peak resident size
// stays under 64 MB, where a million kept channels would take about
// 160 MB, and returns the first line it printed.
func peakUnder(t *testing.T, src string) string {
	t.Helper()
	if _, err := cc.Command(); err != nil {
		t.Skip(err)
	}
	if strings.Contains(os.Getenv("VEX_CFLAGS"), "sanitize=address") {
		t.Skip("the address sanitizer's quarantine keeps freed memory resident")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "channels.vx")
	// On Linux the program reports its own peak from /proc: the peak in
	// the child's resource usage also counts that of this test process,
	// which Linux carries over when the child calls exec.
	src = `import "vex:fs"

` + strings.Replace(src, "    println(n)\n}", `    println(n)
    let status = try fs.read("/proc/self/status") catch _ { "" }
    for line in status.split("\n") {
        if line.startsWith("VmHWM:") {
            println(line.replace("VmHWM:", "").replace("kB", "").trim())
        }
    }
}`, 1)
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
	lines := strings.Fields(string(out))
	if len(lines) == 0 {
		t.Fatalf("got %q", out)
	}
	peak := cmd.ProcessState.SysUsage().(*syscall.Rusage).Maxrss
	if runtime.GOOS == "linux" {
		if len(lines) != 2 {
			t.Fatalf("no peak in %q", out)
		}
		kb, err := strconv.ParseInt(lines[1], 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		peak = kb * 1024
	}
	if peak > 64<<20 {
		t.Errorf("peak resident size %d MB, want under 64 MB", peak>>20)
	}
	return lines[0]
}
