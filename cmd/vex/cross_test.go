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
// switches stacks for an async function.
const crossProgram = `import "vex:os"
import "vex:time"

async fn twice(n: int) -> int {
    await time.sleep(1)
    return n * 2
}

async fn main() {
    let system = match os.target {
        linux => "linux"
        macos => "macos"
        windows => "windows"
    }
    let cpu = if os.arch == .arm64 { "arm64" } else { "x64" }
    println("{system}-{cpu}")
    println(await twice(21))
}
`

func TestBuildTargetErrors(t *testing.T) {
	path := writeFile(t, "fn main() {}\n")
	if code, _, errOut := runCLI("build", "--target", "linux-armv7", path); code != exitUsage || !strings.Contains(errOut, "linux-armv7 isn't supported yet") {
		t.Errorf("armv7: code %d, stderr %q", code, errOut)
	}
	if code, _, errOut := runCLI("build", path, "--target=beos-x64"); code != exitUsage || !strings.Contains(errOut, `unknown target "beos-x64"`) {
		t.Errorf("unknown: code %d, stderr %q", code, errOut)
	}
}

// Cross-compiles [crossProgram] to Linux on arm64 with the sysroot named
// by $VEX_SYSROOT_LINUX_ARM64, and runs it under qemu-aarch64 when that is
// installed.
func TestCrossBuildLinuxArm64(t *testing.T) {
	needCC(t)
	target := cc.Target{OS: "linux", Arch: "arm64"}
	if os.Getenv(target.SysrootVar()) == "" {
		t.Skip("$" + target.SysrootVar() + " names no sysroot")
	}
	path := writeFile(t, crossProgram)
	exe := filepath.Join(t.TempDir(), "app")
	code, out, errOut := runCLI("build", "--target", "linux-arm64", path, "-o", exe)
	if code != exitOK || out != "Built "+exe+" for linux-arm64\n" && out != "Built "+exe+"\n" {
		t.Fatalf("code %d, stdout %q, stderr %q", code, out, errOut)
	}
	f, err := elf.Open(exe)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if f.Machine != elf.EM_AARCH64 {
		t.Fatalf("built for %v, want arm64", f.Machine)
	}
	for _, p := range f.Progs {
		if p.Type == elf.PT_INTERP {
			t.Error("the program isn't static")
		}
	}
	var qemu string
	for _, name := range []string{"qemu-aarch64", "qemu-aarch64-static"} {
		if path, err := exec.LookPath(name); err == nil {
			qemu = path
			break
		}
	}
	if qemu == "" {
		t.Skip("qemu-aarch64 isn't installed")
	}
	got, err := exec.Command(qemu, exe).CombinedOutput()
	if err != nil || string(got) != "linux-arm64\n42\n" {
		t.Errorf("running under qemu: %q, %v", got, err)
	}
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
	if got, err := exec.Command(exe).CombinedOutput(); err != nil || string(got) != target.String()+"\n42\n" {
		t.Errorf("running the program: %q, %v", got, err)
	}
}
