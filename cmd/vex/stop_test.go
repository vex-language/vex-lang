package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// A library that leaves work behind for vex_stop: an isolate waiting on a
// channel, one sleeping in its event loop and a timer that never fires,
// besides finished work that used an isolate, a timer and the heap.
const stopApp = `import "vex:isolate"
import "vex:time"

var calls = 0
var log: [string] = []
let squares = [1, 2, 3].map(fn(x: int) -> int => x * x)

async fn work(n: int) {
    let r = await isolate.run(fn() -> int {
        var parts: [string] = []
        for i in 0..n {
            parts.push("{i}")
        }
        return parts.len
    })
    await time.sleep(10)
    log.push("work {r}")
    println("work {r} {squares[2]} {log.len}")
}

export fn app_logged() -> int => log.len

export fn app_call(n: int) -> int {
    calls += 1
    work(n)
    let jobs = Channel<int>()
    isolate.spawn(fn() {
        while let j = jobs.receiveSync() {
            println("job {j}")
        }
    })
    isolate.spawn(async fn() {
        await time.sleep(1000000)
    })
    time.sleep(1000000)
    return calls
}

fn main() {
    println("main {calls}")
}
`

// The host loads the library twice, and starts and stops it twice each
// time, checking that no thread is left running before it unloads it.
const stopHost = `#include <dlfcn.h>
#include <stdint.h>
#include <stdio.h>
#include <unistd.h>
#ifdef __APPLE__
#include <mach/mach.h>
#include <malloc/malloc.h>
#else
#include <dirent.h>
#include <malloc.h>
#endif

static int threads(void) {
#ifdef __APPLE__
    thread_act_array_t list;
    mach_msg_type_number_t n;
    if (task_threads(mach_task_self(), &list, &n) != KERN_SUCCESS) return -1;
    for (mach_msg_type_number_t i = 0; i < n; i++) mach_port_deallocate(mach_task_self(), list[i]);
    vm_deallocate(mach_task_self(), (vm_address_t)list, n * sizeof *list);
    return (int)n;
#else
    DIR *d = opendir("/proc/self/task");
    if (!d) return -1;
    int n = 0;
    struct dirent *e;
    while ((e = readdir(d)) != NULL) n += e->d_name[0] != '.';
    closedir(d);
    return n;
#endif
}

// Returns the bytes in use from malloc.
static long long held(void) {
#ifdef __APPLE__
    malloc_statistics_t st;
    malloc_zone_statistics(NULL, &st);
    return (long long)st.size_in_use;
#elif defined(__GLIBC__) && (__GLIBC__ > 2 || __GLIBC_MINOR__ >= 33)
    return (long long)mallinfo2().uordblks;
#else
    return (long long)mallinfo().uordblks;
#endif
}

// A second argument leaves the memory check out, for the address
// sanitizer, whose quarantine keeps freed memory a while.
int main(int argc, char **argv) {
    int base = threads();
    long long heap0 = 0;
    for (int load = 0; load < 2; load++) {
        void *lib = dlopen(argv[1], RTLD_NOW | RTLD_LOCAL);
        if (!lib) {
            printf("dlopen: %s\n", dlerror());
            return 1;
        }
        void (*start)(void) = (void (*)(void))dlsym(lib, "vex_start");
        void (*stop)(void) = (void (*)(void))dlsym(lib, "vex_stop");
        int64_t (*poll)(void) = (int64_t (*)(void))dlsym(lib, "vex_poll");
        int (*wake_fd)(void) = (int (*)(void))dlsym(lib, "vex_wake_fd");
        int64_t (*call)(int64_t) = (int64_t (*)(int64_t))dlsym(lib, "app_call");
        int64_t (*logged)(void) = (int64_t (*)(void))dlsym(lib, "app_logged");
        for (int run = 0; run < 2; run++) {
            start();
            printf("call %lld\n", (long long)call(100));
            fflush(stdout);
            if (wake_fd() < 0) printf("no wake fd\n");
            for (int i = 0; i < 1000 && logged() == 0; i++) {
                poll();
                usleep(2000);
            }
            stop();
            fflush(stdout);
            // A joined thread may still be listed for a moment: the join
            // returns once the thread is done, before the system has
            // removed it.
            int left = threads();
            for (int i = 0; i < 200 && left != base; i++) {
                usleep(5000);
                left = threads();
            }
            if (left != base) printf("%d threads left, %d before\n", left, base);
            // Runs after the second give back all they took, once the
            // runtime's first allocations are counted.
            long long heap = held();
            if (load == 0 && run == 1) heap0 = heap;
            else if (load == 1 && argc == 2 && heap - heap0 > 16384) printf("run %d kept %lld bytes\n", load * 2 + run + 1, heap - heap0);
        }
        if (dlclose(lib) != 0) printf("dlclose: %s\n", dlerror());
    }
    printf("done\n");
    return 0;
}
`

// vex_stop ends isolates, timers and the wake descriptor and frees the
// heap, so a host can start the library again, or unload it with no
// thread left and no memory kept. Under the address sanitizer, nothing is
// used after it is freed, and on Linux LeakSanitizer finds no leak.
func TestLibraryStop(t *testing.T) {
	needCC(t)
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("the host loads the library with dlopen")
	}
	run := strings.Repeat("main 0\ncall 1\nwork 100 9 1\n", 4) + "done\n"
	for _, sanitize := range []bool{false, true} {
		name := "plain"
		if sanitize {
			name = "address"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "app.vx")
			if err := os.WriteFile(path, []byte(stopApp), 0o644); err != nil {
				t.Fatal(err)
			}
			lib := filepath.Join(dir, "libapp.so")
			args := []string{"build", path, "--shared", "-o", lib}
			link := []string{"-ldl"}
			if sanitize {
				args = append(args, "--sanitize=address")
				link = append(link, "-fsanitize=address")
			}
			if code, out, errOut := runCLI(args...); code != exitOK {
				if sanitize && strings.Contains(errOut, "sanitizer") {
					t.Skip(errOut)
				}
				t.Fatalf("build: code %d, stdout %q, stderr %q", code, out, errOut)
			}
			exe := buildHost(t, dir, "host", stopHost, link...)
			cmd := exec.Command(exe, lib)
			if sanitize {
				cmd.Args = append(cmd.Args, "sanitized")
			}
			cmd.Env = append(os.Environ(), "VEX_GC_STRESS=1")
			if sanitize && runtime.GOOS == "linux" {
				cmd.Env = append(cmd.Env, "ASAN_OPTIONS=detect_leaks=1")
			}
			out, err := cmd.CombinedOutput()
			if err != nil || string(out) != run {
				t.Fatalf("%v\n%s", err, out)
			}
		})
	}
}

// vex_stop from code that Vex called, here through an extern, is a fatal
// error rather than freeing the heap under the running code.
func TestLibraryStopInside(t *testing.T) {
	needCC(t)
	if runtime.GOOS == "windows" {
		t.Skip("the C hosts use POSIX calls")
	}
	dir := t.TempDir()
	lib := buildLibrary(t, dir, `extern fn host_stop()

export fn app_stop() {
    host_stop()
}

fn main() {}
`, "--archive")
	exe := buildHost(t, dir, "host", `#include <stdio.h>
#include "app.h"

void host_stop(void) { vex_stop(); }

int main(void) {
    vex_start();
    app_stop();
    printf("returned\n");
    return 0;
}
`, lib, "-lm")
	if out, errOut, code := runHost(t, exe); code != 1 || out != "" || !strings.HasPrefix(errOut, "error: vex_stop was called from Vex code;") {
		t.Errorf("code %d, stdout %q, stderr %q", code, out, errOut)
	}
}
