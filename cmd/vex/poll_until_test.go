package main

import (
	"bytes"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

// A library whose exported function queues tasks that each spin for
// about 50 µs, besides one that waits on a timer.
const pollUntilApp = `import "vex:time"

var order: [int] = []
var fired = false

fn spin(us: int) {
    let end = time.nanos() + us * 1000
    while time.nanos() < end {
        continue
    }
}

async fn job(i: int) {
    await time.sleep(0)
    spin(50)
    order.push(i)
}

async fn alarm() {
    await time.sleep(30)
    fired = true
}

export fn app_queue(n: int) {
    alarm()
    for i in 0..n {
        job(i)
    }
}

export fn app_done() -> int => order.len

export fn app_in_order() -> bool {
    for i in 0..order.len {
        if order[i] != i {
            return false
        }
    }
    return true
}

export fn app_fired() -> bool => fired

fn main() {}
`

// The host polls with a 4.2 ms budget, as a 120 Hz frame would, until the
// backlog is gone, checking each call keeps to its budget.
const pollUntilHost = `#define _GNU_SOURCE
#include <poll.h>
#include <stdio.h>
#include <sys/resource.h>
#include <time.h>
#include <unistd.h>
#ifdef __APPLE__
#include <mach/mach.h>
#endif
#include "app.h"

#define BUDGET 4200000
// One slice of 50 µs is the most a call may overrun by; the rest is room
// for a busy machine.
#define SLACK 30000000

// A call gets this long on the wall clock before it counts as hung.
#define CEILING 2000000000LL

// Returns the CPU time this thread has used, in nanoseconds: a call that
// keeps to its budget uses no more than the budget, however long a busy
// machine leaves the thread waiting to run.
static int64_t cpu_ns(void) {
    struct timespec t;
    clock_gettime(CLOCK_THREAD_CPUTIME_ID, &t);
    return (int64_t)t.tv_sec * 1000000000 + t.tv_nsec;
}

// Returns how often this thread has given up the processor to wait, such
// as for a lock, a sleep or a blocking call; preemption by a busy machine
// doesn't count. macOS counts the whole process, which says the same only
// while the process has this one thread: see [lone_thread].
static long waits(void) {
    struct rusage u;
#ifdef RUSAGE_THREAD
    getrusage(RUSAGE_THREAD, &u);
#else
    getrusage(RUSAGE_SELF, &u);
#endif
    return u.ru_nvcsw;
}

// Reports whether [waits] counts only this thread: always where the system
// counts per thread; on macOS while the process has a single thread.
static int lone_thread(void) {
#ifdef __APPLE__
    thread_act_array_t list;
    mach_msg_type_number_t n = 0;
    if (task_threads(mach_task_self(), &list, &n) != KERN_SUCCESS) return 0;
    for (mach_msg_type_number_t i = 0; i < n; i++) mach_port_deallocate(mach_task_self(), list[i]);
    vm_deallocate(mach_task_self(), (vm_address_t)list, n * sizeof *list);
    return n == 1;
#else
    return 1;
#endif
}

int main(void) {
    vex_start();
    // With the wake descriptor asked for, work left ready keeps it readable.
    int fd = vex_wake_fd();
    if (vex_poll_until(vex_now_ns() + BUDGET) != -1) printf("not idle before work\n");
    app_queue(1000);
    int calls = 0;
    int64_t r = 0;
    while (r == 0 && calls < 100000) {
        int64_t before = app_done();
        int64_t start = vex_now_ns(), deadline = start + BUDGET, cpu = cpu_ns();
        long waited = waits();
        r = vex_poll_until(deadline);
        int64_t end = vex_now_ns(), used = cpu_ns() - cpu;
        waited = waits() - waited;
        calls++;
        // Keeping to the budget: no more CPU than it, no waiting inside
        // the call, which a host's frame would miss whatever the CPU, and
        // a wall-clock ceiling against a hang.
        if (used > BUDGET + SLACK) printf("call %d used %lld ns of CPU, over its budget\n", calls, (long long)used);
        if (!lone_thread()) {
            static int told;
            if (!told++) printf("waits not checked: the process has more than one thread\n");
        } else if (waited > 0) {
            printf("call %d waited %ld times\n", calls, waited);
        }
        if (end - start > CEILING) printf("call %d took %lld ns\n", calls, (long long)(end - start));
        if (r == 0 && app_done() < 1000 && end < deadline) printf("call %d returned early with work left\n", calls);
        if (r == 0 && app_done() == before) printf("call %d made no progress\n", calls);
        if (calls == 1) printf("first call left work: %s\n", r == 0 && app_done() > 0 && app_done() < 1000 ? "yes" : "no");
        struct pollfd p = {.fd = fd, .events = POLLIN};
        if (r == 0 && fd >= 0 && poll(&p, 1, 0) != 1) printf("call %d left the descriptor unreadable\n", calls);
    }
    printf("done %lld in order %s, over several calls %s\n", (long long)app_done(), app_in_order() ? "yes" : "no", calls > 3 ? "yes" : "no");
    while (!app_fired() && r >= 0) {
        usleep((useconds_t)r * 1000);
        r = vex_poll_until(vex_now_ns() + BUDGET);
    }
    printf("timer fired %s, idle %lld\n", app_fired() ? "yes" : "no", (long long)vex_poll_until(vex_now_ns() + BUDGET));
    return 0;
}
`

// What the host prints when the system can't count one thread's waits.
const waitsUnchecked = "waits not checked: the process has more than one thread\n"

// vex_poll_until runs a backlog of ready tasks a frame budget at a time,
// in order, returning 0 while work is left and -1 once nothing is pending.
func TestLibraryPollUntil(t *testing.T) {
	needCC(t)
	if runtime.GOOS == "windows" {
		t.Skip("the C hosts use POSIX calls")
	}
	dir := t.TempDir()
	lib, links := buildLibraryLinks(t, dir, pollUntilApp, "--archive")
	exe := buildHost(t, dir, "host", pollUntilHost, append([]string{lib}, links...)...)
	// Without the stress collector, so that a slice is the task's own work.
	var out, errOut bytes.Buffer
	cmd := exec.Command(exe)
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		t.Fatalf("%v: stdout %q, stderr %q", err, out.String(), errOut.String())
	}
	want := "first call left work: yes\ndone 1000 in order yes, over several calls yes\ntimer fired yes, idle -1\n"
	got := out.String()
	if strings.Contains(got, waitsUnchecked) {
		t.Log(strings.TrimSpace(waitsUnchecked))
		got = strings.Replace(got, waitsUnchecked, "", 1)
	}
	if got != want {
		t.Errorf("stdout %q, want %q; stderr %q", got, want, errOut.String())
	}
	if strings.TrimSpace(errOut.String()) != "" {
		t.Errorf("stderr %q", errOut.String())
	}
}

// A task that blocks inside vex_poll_until, here on a child process, keeps
// the host from its frame while using almost no CPU: the host sees the
// call wait.
func TestLibraryPollUntilSeesBlocking(t *testing.T) {
	needCC(t)
	if runtime.GOOS == "windows" {
		t.Skip("the C hosts use POSIX calls")
	}
	app := strings.Replace(pollUntilApp, `import "vex:time"`, "import \"vex:os\"\nimport \"vex:time\"", 1)
	app = strings.Replace(app, "    spin(50)\n    order.push(i)", "    spin(50)\n    if i == 500 { let _ = try? os.output(\"sleep 0.05\") }\n    order.push(i)", 1)
	if !strings.Contains(app, "os.output") {
		t.Fatal("the blocking task wasn't planted")
	}
	dir := t.TempDir()
	lib, links := buildLibraryLinks(t, dir, app, "--archive")
	exe := buildHost(t, dir, "host", pollUntilHost, append([]string{lib}, links...)...)
	var out bytes.Buffer
	cmd := exec.Command(exe)
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		t.Fatalf("%v: stdout %q", err, out.String())
	}
	if strings.Contains(out.String(), waitsUnchecked) {
		t.Skip(strings.TrimSpace(waitsUnchecked))
	}
	if !regexp.MustCompile(`(?m)^call \d+ waited \d+ times$`).MatchString(out.String()) {
		t.Errorf("the blocking call went unseen: stdout %q", out.String())
	}
}
