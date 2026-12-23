package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/vex-language/vex-lang/compiler/cc"
)

// A host that loads the two libraries it is given, each followed by the
// name of its exported function, with dlopen and calls the functions,
// which start them, stopping each library after its call when the last
// argument is "stop".
const twoLibrariesHost = `#include <dlfcn.h>
#include <stdint.h>
#include <stdio.h>
#include <string.h>

int main(int argc, char **argv) {
    int stop = strcmp(argv[argc - 1], "stop") == 0;
    void *libs[2];
    for (int i = 0; i < 2; i++) {
        libs[i] = dlopen(argv[2 * i + 1], RTLD_NOW | RTLD_LOCAL);
        if (!libs[i]) {
            printf("dlopen: %s\n", dlerror());
            return 2;
        }
    }
    for (int i = 0; i < 2; i++) {
        const char *name = argv[2 * i + 2];
        int64_t (*value)(void) = (int64_t (*)(void))dlsym(libs[i], name);
        if (!value) {
            printf("no %s\n", name);
            return 2;
        }
        printf("%s %lld\n", name, (long long)value());
        fflush(stdout);
        if (stop) ((void (*)(void))dlsym(libs[i], "vex_stop"))();
    }
    return 0;
}
`

// Builds a shared library from a program whose exported function
// [name]_value returns [value], and returns its path.
func buildNamedLibrary(t *testing.T, dir, name, value string) string {
	t.Helper()
	src := filepath.Join(dir, name+".vx")
	prog := "export fn " + name + "_value() -> int => " + value + "\n\nfn main() {\n    println(\"" + name + " main\")\n}\n"
	if err := os.WriteFile(src, []byte(prog), 0o644); err != nil {
		t.Fatal(err)
	}
	lib := filepath.Join(dir, "lib"+name+".so")
	if code, out, errOut := runCLI("build", src, "--shared", "-o", lib); code != exitOK {
		t.Fatalf("build %s: code %d, stdout %q, stderr %q", name, code, out, errOut)
	}
	return lib
}

// A process runs one Vex runtime: a second library that starts while
// another runs stops with a message naming both, and starts once the
// first has stopped, as hot reload's next build does.
func TestOneRuntimePerProcess(t *testing.T) {
	needCC(t)
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("the host loads the libraries with dlopen")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	one := buildNamedLibrary(t, dir, "one", "1")
	two := buildNamedLibrary(t, dir, "two", "2")
	exe := buildHost(t, dir, "host", twoLibrariesHost, "-ldl")

	out, err := exec.Command(exe, one, "one_value", two, "two_value").CombinedOutput()
	want := "error: the Vex library " + two + " can't start, since the Vex library " + one + " already runs in this process;"
	if err == nil || !strings.HasPrefix(string(out), "one main\none_value 1\n"+want) {
		t.Errorf("both running: %v\n%s", err, out)
	}
	if out, err := exec.Command(exe, one, "one_value", two, "two_value", "stop").CombinedOutput(); err != nil || string(out) != "one main\none_value 1\ntwo main\ntwo_value 2\n" {
		t.Errorf("one after the other: %v\n%s", err, out)
	}
	// A later build of the same program, loaded from another file as hot
	// reload does, starts once the first has stopped.
	again := filepath.Join(dir, "next", "libone.so")
	if err := os.MkdirAll(filepath.Dir(again), 0o755); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(one); err != nil || os.WriteFile(again, data, 0o755) != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(exe, one, "one_value", again, "one_value", "stop").CombinedOutput(); err != nil || string(out) != "one main\none_value 1\none main\none_value 1\n" {
		t.Errorf("reloaded build: %v\n%s", err, out)
	}
	if out, err := exec.Command(exe, one, "one_value", again, "one_value").CombinedOutput(); err == nil || !strings.Contains(string(out), "error: the Vex library "+again+" can't start, since the Vex library "+one+" already runs") {
		t.Errorf("reloaded build, first still running: %v\n%s", err, out)
	}
}

// Two static libraries can't be linked into one program, since each has
// the runtime's entry points; the linker names both.
func TestTwoArchivesOneProgram(t *testing.T) {
	needCC(t)
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" && runtime.GOOS != "windows" {
		t.Skip("the host is linked by a linker vex doesn't know")
	}
	dir := t.TempDir()
	var libs []string
	for _, name := range []string{"one", "two"} {
		sub := filepath.Join(dir, name)
		if err := os.MkdirAll(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		src := filepath.Join(sub, name+".vx")
		if err := os.WriteFile(src, []byte("export fn "+name+"_value() -> int => 1\n\nfn main() {}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		lib := filepath.Join(sub, "lib"+name+".a")
		if code, out, errOut := runCLI("build", src, "--archive", "-o", lib); code != exitOK {
			t.Fatalf("build %s: code %d, stdout %q, stderr %q", name, code, out, errOut)
		}
		libs = append(libs, lib)
	}
	host := `#include <stdint.h>
void vex_start(void);
int64_t one_value(void);
int64_t two_value(void);
int main(void) {
    vex_start();
    return (int)(one_value() + two_value());
}
`
	command, err := cc.Command()
	if err != nil {
		t.Skip(err)
	}
	src := filepath.Join(dir, "host.c")
	if err := os.WriteFile(src, []byte(host), 0o644); err != nil {
		t.Fatal(err)
	}
	args := append(command[1:len(command):len(command)], "-pthread", "-o", filepath.Join(dir, "host"), src, libs[0], libs[1], "-lm")
	if runtime.GOOS == "windows" {
		args = append(args, "-lbcrypt")
	} else {
		args = append(args, "-ldl")
	}
	out, err := exec.Command(command[0], args...).CombinedOutput()
	if err == nil {
		t.Fatal("two Vex static libraries linked into one program")
	}
	for _, want := range []string{"vex_", "libone.a", "libtwo.a"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("linker output lacks %q:\n%s", want, out)
		}
	}
}

// A thread whose first call comes while another thread's first call is
// starting the program is told which thread runs Vex.
func TestLibraryLazyStartRace(t *testing.T) {
	needCC(t)
	if runtime.GOOS == "windows" {
		t.Skip("the C hosts use POSIX calls")
	}
	dir := t.TempDir()
	lib := buildLibrary(t, dir, `extern fn usleep(us: uint32) -> int32

export fn app_value() -> int => 1

fn main() {
    usleep(500000)
}
`, "--archive")
	exe := buildHost(t, dir, "host", `#include <pthread.h>
#include <unistd.h>
#include "app.h"

static void *first(void *arg) {
    (void)arg;
    app_value();
    return 0;
}

int main(void) {
    pthread_t t;
    pthread_create(&t, 0, first, 0);
    usleep(100000);
    app_value();
    pthread_join(t, 0);
    return 0;
}
`, lib, "-lm")
	if out, errOut, code := runHost(t, exe); code != 1 || !strings.HasPrefix(errOut, "error: app_value was called while the program is starting on another thread") {
		t.Errorf("code %d, stdout %q, stderr %q", code, out, errOut)
	}
}

// Without vex_start, the first call of an exported function starts the
// program on its thread and runs main first; the host then polls as
// usual, and a call from another thread still stops the program.
func TestLibraryLazyStart(t *testing.T) {
	needCC(t)
	if runtime.GOOS == "windows" {
		t.Skip("the C hosts use POSIX calls")
	}
	dir := t.TempDir()
	lib := buildLibrary(t, dir, libraryApp, "--archive")
	exe := buildHost(t, dir, "host", `#include <pthread.h>
#include <stdio.h>
#include <string.h>
#include <unistd.h>
#include "app.h"

static void *other(void *arg) {
    (void)arg;
    app_ticks();
    return 0;
}

int main(int argc, char **argv) {
    printf("running %d\n", vex_is_running());
    fflush(stdout);
    printf("sum %lld\n", (long long)app_sum(200));
    printf("running %d\n", vex_is_running());
    fflush(stdout);
    if (argc > 1 && strcmp(argv[1], "thread") == 0) {
        pthread_t t;
        pthread_create(&t, 0, other, 0);
        pthread_join(t, 0);
    }
    if (argc > 1 && strcmp(argv[1], "again") == 0) vex_start();
    int64_t ms;
    while ((ms = vex_poll()) >= 0) usleep((useconds_t)ms * 1000);
    printf("done %lld\n", (long long)app_ticks());
    vex_stop();
    printf("running %d\n", vex_is_running());
    fflush(stdout);
    app_ticks();
    printf("restarted\n");
    return 0;
}
`, lib, "-lm")
	run := func(arg string) (string, string, int) {
		cmd := exec.Command(exe, arg)
		var out, errOut strings.Builder
		cmd.Stdout, cmd.Stderr = &out, &errOut
		err := cmd.Run()
		code := 0
		if exit, ok := err.(*exec.ExitError); ok {
			code = exit.ExitCode()
		} else if err != nil {
			t.Fatal(err)
		}
		return out.String(), errOut.String(), code
	}
	// Only the first start is lazy: after vex_stop, a call, such as a
	// stray callback into a build hot reload replaced, is an error.
	want := "running 0\nsetup\nsum 490\nrunning 1\ntick 1: 90\ntick 2: 90\ntick 3: 90\ndone 3\nrunning 0\n"
	if out, errOut, code := run(""); code != 1 || out != want || errOut != "error: app_ticks was called after vex_stop ended the program; call vex_start before calling into it again\n" {
		t.Errorf("lazy start: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	if _, errOut, code := run("thread"); code != 1 || !strings.HasPrefix(errOut, "error: app_ticks was called from a thread that doesn't run Vex;") {
		t.Errorf("another thread: code %d, stderr %q", code, errOut)
	}
	if _, errOut, code := run("again"); code != 1 || !strings.HasPrefix(errOut, "error: vex_start was called while the program runs") {
		t.Errorf("vex_start after a lazy start: code %d, stderr %q", code, errOut)
	}
}
