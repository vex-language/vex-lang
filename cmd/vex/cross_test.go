package main

import (
	"debug/elf"
	"debug/macho"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vex-language/vex-lang/compiler/cc"
)

// A program whose output shows the system it was built for, and that
// switches stacks for async functions and generators, starts an isolate,
// sends on channels and collects garbage.
const crossProgram = `import "vex:isolate"
import "vex:os"
import "vex:time"

async fn twice(n: int) -> int {
    await time.sleep(1)
    return n * 2
}

fn squares(limit: int) -> Iterable<int> {
    for i in 1..=limit {
        yield i * i
    }
}

fn worker(jobs: Channel<int>, out: Channel<string>) {
    while let n = jobs.receiveSync() {
        out.send("job {n}")
    }
    out.close()
}

async fn main() {
    let system = match os.target {
        linux => "linux"
        macos => "macos"
        windows => "windows"
        _ => "other"
    }
    let cpu = match os.arch {
        arm64 => "arm64"
        x64 => "x64"
        armv7 => "armv7"
        _ => "other"
    }
    println("{system}-{cpu}")
    println(await twice(21))
    println(await all([twice(1), twice(2), twice(3)]))
    println(squares(limit: 5).toList())
    var words: [string] = []
    for i in 0..20000 {
        words.push("word {i}")
    }
    println(words[19999], 1 << 40)
    println(await isolate.run(fn() -> int { return words.len }))
    let jobs = Channel<int>()
    let out = Channel<string>()
    isolate.spawn(fn() { worker(jobs, out) })
    jobs.send(1)
    jobs.send(2)
    jobs.close()
    while let m = await out.receive() {
        println(m)
    }
}
`

// The output of [crossProgram] built for [target].
func crossOutput(target string) string {
	return target + "\n42\n[2, 4, 6]\n[1, 4, 9, 16, 25]\nword 19999 1099511627776\n20000\njob 1\njob 2\n"
}

func TestBuildTargetErrors(t *testing.T) {
	path := writeFile(t, "fn main() {}\n")
	if code, _, errOut := runCLI("build", path, "--target=beos-x64"); code != exitUsage || !strings.Contains(errOut, `unknown target "beos-x64"`) {
		t.Errorf("unknown: code %d, stderr %q", code, errOut)
	}
}

// A Windows build whose compiler has no MinGW headers stops at the hint,
// without the compiler's errors.
func TestBuildWindowsWithoutMinGW(t *testing.T) {
	needCC(t)
	if cc.Host().OS == "windows" {
		t.Skip("builds for the host")
	}
	path := writeFile(t, "fn main() {}\n")
	exe := filepath.Join(t.TempDir(), "app.exe")
	code, _, errOut := runCLI("build", path, "--target=windows-x64", "--sysroot", t.TempDir(), "-o", exe)
	if code != exitError || !strings.Contains(errOut, "LLVM-MinGW") && !strings.Contains(errOut, "needs clang") || strings.Contains(errOut, "error:") {
		t.Errorf("code %d, stderr %q", code, errOut)
	}
	if _, err := os.Stat(exe); err == nil {
		t.Error("wrote a program")
	}
}

func TestBuildHeapErrors(t *testing.T) {
	path := writeFile(t, "fn main() {}\n")
	if code, _, errOut := runCLI("build", path, "--heap=64k"); code != exitUsage || !strings.Contains(errOut, "--heap is for microcontroller targets") {
		t.Errorf("host: code %d, stderr %q", code, errOut)
	}
	if code, _, errOut := runCLI("build", path, "--target=rp2040", "--heap=lots"); code != exitUsage || !strings.Contains(errOut, `invalid size "lots"`) {
		t.Errorf("bad size: code %d, stderr %q", code, errOut)
	}
}

// Cross-compiles [crossProgram] to Linux on [arch] with the sysroot named
// by the target's environment variable, checks it is a static program for
// [machine], and runs it under the first of [emulators] installed. With
// [cflags], it is also built with those C flags and run again.
func crossBuildLinux(t *testing.T, arch string, machine elf.Machine, emulators []string, cflags ...string) {
	needCC(t)
	target := cc.Target{OS: "linux", Arch: arch}
	if os.Getenv(target.SysrootVar()) == "" {
		t.Skip("$" + target.SysrootVar() + " names no sysroot")
	}
	path := writeFile(t, crossProgram)
	var emulator string
	for _, name := range emulators {
		if path, err := exec.LookPath(name); err == nil {
			emulator = path
			break
		}
	}
	for _, flags := range append([]string{""}, cflags...) {
		t.Setenv("VEX_CFLAGS", flags)
		exe := filepath.Join(t.TempDir(), "app")
		code, out, errOut := runCLI("build", "--target", target.String(), path, "-o", exe)
		if code != exitOK || out != "Built "+exe+" for "+target.String()+"\n" && out != "Built "+exe+"\n" {
			t.Fatalf("%q: code %d, stdout %q, stderr %q", flags, code, out, errOut)
		}
		f, err := elf.Open(exe)
		if err != nil {
			t.Fatal(err)
		}
		if f.Machine != machine {
			t.Fatalf("built for %v, want %v", f.Machine, machine)
		}
		for _, p := range f.Progs {
			if p.Type == elf.PT_INTERP {
				t.Error("the program isn't static")
			}
		}
		f.Close()
		if emulator == "" {
			t.Skip(emulators[0] + " isn't installed")
		}
		got, err := exec.Command(emulator, exe).CombinedOutput()
		if want := crossOutput(target.String()); err != nil || string(got) != want {
			t.Errorf("%q: running under %s: %q, %v, want %q", flags, emulators[0], got, err, want)
		}
	}
}

func TestCrossBuildLinuxArm64(t *testing.T) {
	crossBuildLinux(t, "arm64", elf.EM_AARCH64, []string{"qemu-aarch64", "qemu-aarch64-static"})
}

// Builds for 32-bit ARM in ARM mode, the default, and in Thumb mode, where
// the C calls the runtime's stack switch, written in ARM mode.
func TestCrossBuildLinuxArmv7(t *testing.T) {
	crossBuildLinux(t, "armv7", elf.EM_ARM, []string{"qemu-arm", "qemu-arm-static"}, "-mthumb")
}

// Builds [crossProgram] on a Mac for its other processor, and runs it
// when the Mac can.
func TestCrossBuildMacOS(t *testing.T) {
	if cc.Host().OS != "macos" {
		t.Skip("Mac programs are built on a Mac")
	}
	needCC(t)
	target := cc.Target{OS: "macos", Arch: "x64"}
	want := macho.CpuAmd64
	if cc.Host() == target {
		target.Arch, want = "arm64", macho.CpuArm64
	}
	path := writeFile(t, crossProgram)
	exe := filepath.Join(t.TempDir(), "app")
	code, out, errOut := runCLI("build", "--target", target.String(), path, "-o", exe)
	if code != exitOK || out != "Built "+exe+" for "+target.String()+"\n" {
		t.Fatalf("code %d, stdout %q, stderr %q", code, out, errOut)
	}
	f, err := macho.Open(exe)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if f.Cpu != want {
		t.Fatalf("built for %v, want %v", f.Cpu, want)
	}
	// An Apple silicon Mac runs Intel programs when Rosetta is installed.
	if target.Arch == "arm64" || exec.Command("arch", "-x86_64", "/usr/bin/true").Run() != nil {
		t.Skip("this Mac can't run " + target.String() + " programs")
	}
	if got, err := exec.Command(exe).CombinedOutput(); err != nil || string(got) != crossOutput(target.String()) {
		t.Errorf("running the program: %q, %v", got, err)
	}
}
