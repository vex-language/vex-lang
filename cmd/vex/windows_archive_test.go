package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/vex-language/vex-lang/compiler/cc"
)

// Returns the C compiler for Windows programs: this system's on Windows,
// and elsewhere `$CC` when it names the clang of LLVM-MinGW, which can
// link them but not run them.
func windowsCC(t *testing.T) []string {
	t.Helper()
	needCC(t)
	if runtime.GOOS != "windows" && !strings.Contains(os.Getenv("CC"), "mingw") {
		t.Skip("needs the clang of LLVM-MinGW in CC")
	}
	command, err := cc.Command()
	if err != nil {
		t.Fatal(err)
	}
	return command
}

// A project whose static library holds, besides the program, C of the
// standard library, C of its own and a library built beforehand.
const windowsApp = `import "vex:crypto"
import "vex:time"

extern fn c_seven() -> int32

var ticks = 0

export fn app_ticks() -> int => ticks

export fn app_seven() -> int => int(c_seven())

export fn app_hash() -> int => crypto.sha256("vex".toBytes()).len

async fn tick(i: int) {
    await time.sleep(i * 20)
    ticks += 1
}

fn main() {
    println("setup")
    for i in 1..=3 {
        tick(i)
    }
}
`

// The host's own functions and data share names with ones inside the
// runtime, which the library keeps to itself.
const windowsHost = `#include <stdio.h>
#include <windows.h>
#include "app.h"

int vx_console_cp = 1;
void vx_console_restore(void) {}
void vx_windows_init(void) {}

int main(void) {
    vex_start();
    int64_t ms;
    while ((ms = vex_poll()) >= 0) Sleep((DWORD)ms);
    printf("%lld %lld %lld\n", (long long)app_ticks(), (long long)app_seven(), (long long)app_hash());
    return 0;
}
`

// A static library for Windows links into a C program with the arguments
// vex build prints, and exports what one for other systems does.
func TestWindowsArchive(t *testing.T) {
	command := windowsCC(t)
	dir := t.TempDir()
	writeProject(t, dir, map[string]string{
		"package.toml":   "[package]\nname = \"app\"\n\n[c]\nsources = [\"native/seven.c\", \"native/ctor.c\", \"native/libext.a\"]\n",
		"main.vx":        windowsApp,
		"native/seven.c": "int ext_seven(void);\nint c_seven(void) { return ext_seven(); }\n",
		// Code nothing refers to, which runs on its own.
		"native/ctor.c": "#include <stdio.h>\n__attribute__((constructor)) static void hello(void) { fputs(\"constructed\\n\", stderr); }\n",
		"ext.c":         "int ext_seven(void) { return 7; }\n",
		"host.c":        windowsHost,
		"missing.c":     "void app_missing(void);\nint main(void) { app_missing(); return 0; }\n",
	})
	tool := func(name string) string { return filepath.Join(filepath.Dir(command[0]), name) }
	compile := func(args ...string) (string, error) {
		cmd := exec.Command(command[0], append(command[1:len(command):len(command)], args...)...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	run := func(name string, args ...string) string {
		t.Helper()
		cmd := exec.Command(name, args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", name, err, out)
		}
		return string(out)
	}
	if out, err := compile("-c", "-o", "ext.o", "ext.c"); err != nil {
		t.Fatalf("ext.c: %v\n%s", err, out)
	}
	run(tool("llvm-ar"), "rcs", "native/libext.a", "ext.o")

	lib := filepath.Join(dir, "out", "app.lib")
	code, out, errOut := runCLI("build", dir, "--archive", "--target", "windows-x64", "-o", lib)
	if code != exitOK || !strings.Contains(out, "Built "+lib+" and its header ") {
		t.Fatalf("code %d, stdout %q, stderr %q", code, out, errOut)
	}
	_, printed, _ := strings.Cut(out, "Link it with: ")
	printed, _, _ = strings.Cut(printed, "\n")
	links := strings.Fields(printed)

	var symbols []string
	member := ""
	for _, line := range strings.Split(run(tool("llvm-nm"), "-g", "--defined-only", lib), "\n") {
		line = strings.TrimSpace(line)
		if name, ok := strings.CutSuffix(line, ":"); ok {
			member = name
		} else if f := strings.Fields(line); len(f) == 3 && strings.HasPrefix(member, "main-") {
			symbols = append(symbols, f[2])
		}
	}
	for _, s := range symbols {
		if !strings.HasPrefix(s, "vex_") && !strings.HasPrefix(s, "app_") && !slices.Contains([]string{"vx_ctx_switch", "vx_task_main", "vx_tstack_switch"}, s) {
			t.Errorf("the program's object exports %s", s)
		}
	}
	if !slices.Contains(symbols, "vex_start") || !slices.Contains(symbols, "app_ticks") {
		t.Errorf("the program's object exports %q", symbols)
	}

	if out, err := compile(append([]string{"-o", "missing.exe", "missing.c", lib}, links...)...); err == nil || !strings.Contains(out, "undefined symbol: app_missing") {
		t.Errorf("a missing function: %v\n%s", err, out)
	}
	for _, whole := range []bool{false, true} {
		libs := []string{lib}
		if whole {
			libs = []string{"-Wl,--whole-archive", lib, "-Wl,--no-whole-archive"}
		}
		args := append([]string{"-Iout", "-o", "host.exe", "host.c"}, libs...)
		if out, err := compile(append(args, links...)...); err != nil {
			t.Fatalf("building the host: %v\n%s", err, out)
		}
		if runtime.GOOS != "windows" {
			continue
		}
		got, gotErr, code := runHost(t, filepath.Join(dir, "host.exe"))
		wantErr := ""
		if whole {
			wantErr = "constructed\n"
		}
		if code != 0 || got != "setup\n3 7 32\n" || strings.ReplaceAll(gotErr, "\r", "") != wantErr {
			t.Errorf("whole archive %v: code %d, stdout %q, stderr %q", whole, code, got, gotErr)
		}
	}
}
