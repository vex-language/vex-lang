package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/vex-language/vex-lang/compiler/cc"
)

// A program built as a library, whose timers and exported functions a C
// host drives.
const libraryApp = `import "vex:time"

var ticks = 0

export fn app_ticks() -> int => ticks

// Builds garbage while the collector runs at every allocation, so values
// that only the stack holds must be found from frames other than the one
// that called vex_start.
export fn app_sum(n: int) -> int {
    var parts: [string] = []
    for i in 0..n {
        parts.push("{i}")
    }
    var total = 0
    for p in parts {
        total += p.len
    }
    return total
}

async fn tick(i: int) {
    await time.sleep(i * 20)
    ticks += 1
    println("tick {i}: {app_sum(50)}")
}

fn main() {
    println("setup")
    for i in 1..=3 {
        tick(i)
    }
}
`

// The host starts Vex from a deep frame, then polls from a shallow one.
const libraryHost = `#include <stdio.h>
#include <unistd.h>
#include "app.h"

static int deep(int n) {
    volatile char pad[512];
    pad[0] = (char)n;
    if (n > 0) return deep(n - 1) + pad[0] - (char)n;
    vex_start();
    return 0;
}

int main(void) {
    deep(32);
    printf("started: %lld\n", (long long)app_ticks());
    fflush(stdout);
    int64_t ms;
    while ((ms = vex_poll()) >= 0) {
        if (app_sum(200) != 490) printf("bad sum\n");
        usleep((useconds_t)ms * 1000);
    }
    printf("done: %lld\n", (long long)app_ticks());
    return 0;
}
`

// Builds [host], C code next to the library in [dir], into an executable
// linked with [link], and returns its path.
func buildHost(t *testing.T, dir, name, host string, link ...string) string {
	t.Helper()
	command, err := cc.Command()
	if err != nil {
		t.Skip(err)
	}
	src := filepath.Join(dir, name+".c")
	if err := os.WriteFile(src, []byte(host), 0o644); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, name)
	args := append(command[1:len(command):len(command)], "-pthread", "-o", exe, src)
	args = append(args, link...)
	if out, err := exec.Command(command[0], args...).CombinedOutput(); err != nil {
		t.Fatalf("building the host: %v\n%s", err, out)
	}
	return exe
}

// Runs [exe] with the collector running at every allocation and returns
// its output and exit code.
func runHost(t *testing.T, exe string) (string, string, int) {
	t.Helper()
	cmd := exec.Command(exe)
	cmd.Env = append(os.Environ(), "VEX_GC_STRESS=1")
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	code := 0
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			t.Fatal(err)
		}
		code = exit.ExitCode()
	}
	return out.String(), errOut.String(), code
}

// Builds [src] as a library with [flag] into [dir] and returns the
// library's path.
func buildLibrary(t *testing.T, dir, src, flag string) string {
	lib, _ := buildLibraryLinks(t, dir, src, flag)
	return lib
}

// Builds [src] like [buildLibrary], also returning the arguments that
// vex build says a host links the library with.
func buildLibraryLinks(t *testing.T, dir, src, flag string) (string, []string) {
	t.Helper()
	path := filepath.Join(dir, "app.vx")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	ext := ".a"
	if flag == "--shared" {
		ext = ".dylib"
		if runtime.GOOS == "linux" {
			ext = ".so"
		}
	}
	lib := filepath.Join(dir, "libapp"+ext)
	code, out, errOut := runCLI("build", path, flag, "-o", lib)
	if code != exitOK {
		t.Fatalf("build %s: code %d, stdout %q, stderr %q", flag, code, out, errOut)
	}
	if _, err := os.Stat(filepath.Join(dir, "app.h")); err != nil {
		t.Fatalf("no header: %v (stdout %q)", err, out)
	}
	if !strings.Contains(out, "Built "+lib+" and its header "+filepath.Join(dir, "app.h")) {
		t.Fatalf("stdout %q", out)
	}
	_, links, _ := strings.Cut(out, "Link it with: ")
	return lib, strings.Fields(links)
}

func TestLibraryOutputs(t *testing.T) {
	needCC(t)
	if runtime.GOOS == "windows" {
		t.Skip("the C hosts use POSIX calls")
	}
	const want = "setup\nstarted: 0\ntick 1: 90\ntick 2: 90\ntick 3: 90\ndone: 3\n"
	for _, flag := range []string{"--archive", "--shared"} {
		t.Run(flag, func(t *testing.T) {
			dir := t.TempDir()
			lib := buildLibrary(t, dir, libraryApp, flag)
			link := []string{lib, "-lm"}
			if flag == "--shared" {
				link = []string{"-L" + dir, "-lapp", "-Wl,-rpath," + dir}
			}
			exe := buildHost(t, dir, "host", libraryHost, link...)
			if out, errOut, code := runHost(t, exe); code != 0 || out != want {
				t.Errorf("code %d, stdout %q, stderr %q", code, out, errOut)
			}
		})
	}
}

// Calling vex_poll before vex_start, or Vex from a thread that doesn't run
// it, stops the program with a message.
func TestLibraryEntryErrors(t *testing.T) {
	needCC(t)
	if runtime.GOOS == "windows" {
		t.Skip("the C hosts use POSIX calls")
	}
	dir := t.TempDir()
	lib := buildLibrary(t, dir, libraryApp, "--archive")
	early := buildHost(t, dir, "early", "#include \"app.h\"\nint main(void) { return (int)vex_poll(); }\n", lib, "-lm")
	if _, errOut, code := runHost(t, early); code != 1 || errOut != "error: vex_poll was called before vex_start\n" {
		t.Errorf("before vex_start: code %d, stderr %q", code, errOut)
	}
	thread := buildHost(t, dir, "thread", `#include <pthread.h>
#include "app.h"

static void *other(void *arg) {
    (void)arg;
    vex_poll();
    return 0;
}

int main(void) {
    vex_start();
    pthread_t t;
    pthread_create(&t, 0, other, 0);
    pthread_join(t, 0);
    return 0;
}
`, lib, "-lm")
	if out, errOut, code := runHost(t, thread); code != 1 || !strings.HasPrefix(errOut, "error: vex_poll was called from a thread that doesn't run Vex;") {
		t.Errorf("another thread: code %d, stdout %q, stderr %q", code, out, errOut)
	}
}

// vex_start runs an async main until it first waits; vex_poll runs the
// rest and reports the error it throws.
func TestLibraryAsyncMain(t *testing.T) {
	needCC(t)
	if runtime.GOOS == "windows" {
		t.Skip("the C hosts use POSIX calls")
	}
	dir := t.TempDir()
	lib := buildLibrary(t, dir, `import "vex:time"

async fn main() throws {
    println("main")
    await time.sleep(10)
    println("resumed")
    throw Error("late failure")
}
`, "--archive")
	exe := buildHost(t, dir, "host", `#include <stdio.h>
#include <unistd.h>
#include "app.h"

int main(void) {
    vex_start();
    printf("returned\n");
    fflush(stdout);
    int64_t ms;
    while ((ms = vex_poll()) >= 0) usleep((useconds_t)ms * 1000);
    printf("not reached\n");
    return 0;
}
`, lib, "-lm")
	if out, errOut, code := runHost(t, exe); code != 1 || out != "main\nreturned\nresumed\n" || !strings.HasPrefix(errOut, "error: late failure\n") {
		t.Errorf("code %d, stdout %q, stderr %q", code, out, errOut)
	}
}

// A runtime error in a library calls the fatal error hook main
// registered, from the exported function the host called, before the
// usual message and exit status.
func TestLibraryFatalHook(t *testing.T) {
	needCC(t)
	if runtime.GOOS == "windows" {
		t.Skip("the C hosts use POSIX calls")
	}
	dir := t.TempDir()
	lib := buildLibrary(t, dir, `import "vex:os"

export fn app_get(i: int) -> int {
    let xs = [1, 2, 3]
    return xs[i]
}

fn main() {
    os.onFatalError { e in
        println("hook: {e.message} at line {e.line}")
    }
}
`, "--archive")
	exe := buildHost(t, dir, "host", `#include <stdio.h>
#include "app.h"

int main(void) {
    vex_start();
    printf("got %lld\n", (long long)app_get(1));
    fflush(stdout);
    printf("got %lld\n", (long long)app_get(7));
    return 0;
}
`, lib, "-lm")
	out, errOut, code := runHost(t, exe)
	if code != 1 || out != "got 2\nhook: index 7 is out of range for a list of length 3 at line 5\n" || !strings.HasPrefix(errOut, "error: index 7 is out of range for a list of length 3\n") {
		t.Errorf("code %d, stdout %q, stderr %q", code, out, errOut)
	}
}

func TestLibraryFileNames(t *testing.T) {
	mac, linux, win := cc.Target{OS: "macos", Arch: "arm64"}, cc.Target{OS: "linux", Arch: "x64"}, cc.Target{OS: "windows", Arch: "x64"}
	for _, c := range []struct {
		out    string
		named  bool
		sys    cc.Target
		output cc.Output
		want   string
	}{
		{"app", false, mac, cc.Archive, "libapp.a"},
		{"out/app", false, mac, cc.Shared, "out/libapp.dylib"},
		{"app", false, linux, cc.Shared, "libapp.so"},
		{"app", false, win, cc.Shared, "app.dll"},
		{"app", false, win, cc.Archive, "libapp.a"},
		{"core", true, mac, cc.Archive, "core.a"},
		{"core.lib", true, win, cc.Archive, "core.lib"},
	} {
		got := libraryFile(filepath.FromSlash(c.out), c.named, c.sys, c.output)
		if got != filepath.FromSlash(c.want) {
			t.Errorf("libraryFile(%q, %v, %s) = %q, want %q", c.out, c.named, c.sys, got, c.want)
		}
	}
	for lib, want := range map[string]string{"libapp.a": "app.h", "out/libcore.dylib": "out/core.h", "app.dll": "app.h", "lib.a": "lib.h"} {
		if got := libraryHeader(filepath.FromSlash(lib)); got != filepath.FromSlash(want) {
			t.Errorf("libraryHeader(%q) = %q, want %q", lib, got, want)
		}
	}
}

// A program that waits for a timer, an isolate, a callback from a C
// thread and a socket, in turn.
const wakeApp = `import "vex:isolate"
import "vex:net"
import "vex:time"

extern fn host_worker(port: int, cb: async fn(int))

var done = false
var port = 0

export fn app_done() -> bool => done

async fn steps() {
    await time.sleep(30)
    println("timer")
    let n = await isolate.run(fn() -> int {
        var total = 0
        for i in 0..200000 {
            total = (total + i) % 1000
        }
        return total
    })
    println("isolate {n}")
    let listener = try await net.listen("127.0.0.1", 0) catch {
        println("listen failed")
        return
    }
    host_worker(listener.address.port, fn(code: int) {
        println("callback {code}")
    })
    let client = try await listener.accept() catch {
        println("accept failed")
        return
    }
    let line = try await client.readLine() catch {
        println("read failed")
        return
    }
    println("socket {line ?? "closed"}")
    client.close()
    done = true
}

fn main() {
    println("setup")
    steps()
}
`

// The host sleeps in poll on vex_wake_fd alone, ignoring what vex_poll
// returns, and fails if the descriptor doesn't wake it within 5 seconds.
const wakeHost = `#include <arpa/inet.h>
#include <netinet/in.h>
#include <poll.h>
#include <pthread.h>
#include <stdio.h>
#include <sys/socket.h>
#include <unistd.h>
#include "app.h"

typedef void (*callback)(void *ctx, int64_t code);
static callback cb;
static void *cb_ctx;
static int64_t cb_port;

static void *worker(void *arg) {
    (void)arg;
    usleep(30000);
    cb(cb_ctx, 7);
    vex_release(cb_ctx);
    usleep(30000);
    int s = socket(AF_INET, SOCK_STREAM, 0);
    struct sockaddr_in a = {0};
    a.sin_family = AF_INET;
    a.sin_port = htons((uint16_t)cb_port);
    a.sin_addr.s_addr = htonl(INADDR_LOOPBACK);
    if (connect(s, (struct sockaddr *)&a, sizeof a) == 0) {
        ssize_t n = write(s, "hello\n", 6);
        (void)n;
    }
    usleep(100000);
    close(s);
    return 0;
}

void host_worker(int64_t port, callback f, void *ctx) {
    cb = f;
    cb_ctx = ctx;
    cb_port = port;
    pthread_t t;
    pthread_create(&t, 0, worker, 0);
    pthread_detach(t);
}

int main(void) {
    vex_start();
    int fd = vex_wake_fd();
    int wakes = 0;
    for (;;) {
        vex_poll();
        if (app_done()) break;
        // Sleeps on the descriptor alone, ignoring what vex_poll returned.
        struct pollfd p = {fd, POLLIN, 0};
        if (poll(&p, 1, 5000) != 1) {
            printf("not woken\n");
            return 1;
        }
        wakes++;
    }
    // A slow host can handle several steps in one vex_poll, so only an
    // excess fails; a step that never wakes the host times out above.
    if (wakes < 40) {
        printf("woken a few times\n");
    } else {
        printf("woken %d times\n", wakes);
    }
    fprintf(stderr, "wakes: %d\n", wakes);
    return 0;
}
`

func TestLibraryWakeFd(t *testing.T) {
	needCC(t)
	if runtime.GOOS == "windows" {
		t.Skip("vex_wake_fd has no descriptor on Windows")
	}
	dir := t.TempDir()
	lib, links := buildLibraryLinks(t, dir, wakeApp, "--archive")
	exe := buildHost(t, dir, "host", wakeHost, append([]string{lib}, links...)...)
	want := "setup\ntimer\nisolate 0\ncallback 7\nsocket hello\nwoken a few times\n"
	if out, errOut, code := runHost(t, exe); code != 0 || out != want || !strings.HasPrefix(errOut, "wakes: ") {
		t.Errorf("code %d, stdout %q, stderr %q", code, out, errOut)
	}
}
