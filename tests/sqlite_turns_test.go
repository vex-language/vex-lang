package tests

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/vex-language/vex-lang/compiler/cc"
)

// Builds tests/testdata/turns/turns.vx and returns the program.
func buildTurns(t *testing.T) string {
	t.Helper()
	if _, err := cc.Command(); err != nil {
		t.Skip(err)
	}
	src, opts, err := compileProgram(filepath.Join("testdata", "turns", "turns.vx"))
	if err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(t.TempDir(), "turns")
	if err := cc.CompileWith(src, exe, opts); err != nil {
		t.Fatal(err)
	}
	return exe
}

// Keeps [n] goroutines busy until the returned function is called.
func burn(n int) func() {
	var stop atomic.Bool
	for i := 0; i < n; i++ {
		go func() {
			for x := 0; !stop.Load(); x++ {
			}
		}()
	}
	return func() { stop.Store(true) }
}

// A holder of the write turn whose thread the system starves of CPU, as
// iOS and Android do to apps in the background, is waited for: its
// waiters fail only when it makes no progress (docs/design/sqlite-turns.md).
// The program runs at the lowest CPU priority, taskpolicy's background
// clamp on macOS and SCHED_IDLE on Linux, while every core is busy. With
// VEX_TURNS_STARVE_REQUIRED set, as on CI, a system that can't lower the
// priority fails the test instead of skipping it.
func TestTurnsStarvedHolder(t *testing.T) {
	// It needs the runner to itself, so CI runs it in a step of its own
	// after the suite, with VEX_TURNS_STARVE set.
	if os.Getenv("VEX_TURNS_STARVE") == "" {
		t.Skip("set VEX_TURNS_STARVE=1 to run it, on a machine with nothing else running")
	}
	required := os.Getenv("VEX_TURNS_STARVE_REQUIRED") != ""
	cannot := func(why string) {
		t.Helper()
		if required {
			t.Fatal(why)
		}
		t.Skip(why)
	}
	var wrap []string
	switch runtime.GOOS {
	case "darwin":
		wrap = []string{"taskpolicy", "-c", "background"}
	case "linux":
		wrap = []string{"chrt", "--idle", "0"}
	default:
		cannot("no way to lower a program's CPU priority on " + runtime.GOOS)
	}
	if _, err := exec.LookPath(wrap[0]); err != nil {
		cannot(err.Error())
	}
	if out, err := exec.Command(wrap[0], append(wrap[1:], "true")...).CombinedOutput(); err != nil {
		cannot("can't lower the priority: " + strings.TrimSpace(string(out)))
	}
	exe := buildTurns(t)
	stop := burn(2 * runtime.NumCPU())
	defer stop()
	// One round of 6 writers whose waits are capped at 2 minutes, well
	// inside go test's limit even on a runner where the clamp leaves the
	// program almost no CPU (on a 3-core macos-latest runner, 3 rounds
	// took more than 10 minutes, every waiter check skipped as late).
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	start := time.Now()
	cmd := exec.CommandContext(ctx, wrap[0], append(wrap[1:], exe, "starved", "1", "6")...)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("after %v: %v\n%s", time.Since(start), err, out)
	}
	t.Logf("took %v: %s", time.Since(start), strings.TrimSpace(string(out)))
	line := strings.TrimSpace(string(out))
	var finished int
	if _, err := fmt.Sscanf(line, "round 0 finished %d failed:", &finished); err != nil {
		t.Fatalf("bad output %q: %v", line, err)
	}
	// A slow holder makes no waiter fail but through the cap, the designed
	// bound under overload; the bug this guards against is a waiter giving
	// up after the busy timeout behind a holder that progresses.
	for _, f := range regexp.MustCompile(`"l\d+: [^"]*"`).FindAllString(line, -1) {
		if !strings.Contains(f, "past the cap") {
			t.Errorf("a writer failed behind a slow holder: %s", f)
		}
	}
	if finished == 0 {
		t.Errorf("no writer finished within its 2-minute cap: %s", line)
	}
}

// Stopping the whole process, as a suspended app or a debugger does, is
// not a lack of progress: a waiter behind a holder that keeps stepping
// still gets the turn after SIGCONT. A holder that stopped making progress
// before the pause still fails its waiter soon after it.
func TestTurnsPaused(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("SIGSTOP and SIGCONT are POSIX signals")
	}
	exe := buildTurns(t)
	const timeout = 500 * time.Millisecond
	for _, c := range []struct {
		mode, want string
		within     time.Duration
	}{
		// The holder keeps stepping for 2 s, so the waiter gets the turn.
		{"paused", "ok", 0},
		// Detection takes one to two busy timeouts; the margin is for a
		// loaded machine.
		{"abandoned", "busy, no progress true", 2*timeout + 1500*time.Millisecond},
	} {
		t.Run(c.mode, func(t *testing.T) {
			cmd := exec.Command(exe, c.mode)
			stdout, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer cmd.Process.Kill()
			lines := bufio.NewScanner(stdout)
			if !lines.Scan() || lines.Text() != "held" {
				t.Fatalf("first line %q, want held", lines.Text())
			}
			// Into the middle of the waiter's checks, which come every
			// half timeout.
			time.Sleep(timeout*3/4 + 100*time.Millisecond)
			cmd.Process.Signal(syscall.SIGSTOP)
			time.Sleep(3 * timeout)
			resumed := time.Now()
			cmd.Process.Signal(syscall.SIGCONT)
			if !lines.Scan() {
				t.Fatalf("no result: %v", lines.Err())
			}
			took := time.Since(resumed)
			if got := lines.Text(); got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
			t.Logf("%s: %q %v after SIGCONT", c.mode, lines.Text(), took)
			if c.within > 0 && took > c.within {
				t.Errorf("the waiter gave up %v after SIGCONT, later than %v", took, c.within)
			}
			cmd.Wait()
		})
	}
}

// The calls through which SQLite runs Vex code while a statement steps.
var sqliteCallbacks = regexp.MustCompile(`\bsqlite3_(create_function(_v2)?|create_window_function|update_hook|commit_hook|rollback_hook|progress_handler|preupdate_hook|wal_hook|set_authorizer|trace_v2)\s*\(`)

// Returns the places in the C source [src] that register a callback
// outside vxsql_outside_step, the one function that may, since it clears
// the flag that tells waiters SQLite is working for the holder.
func callbacksOutsideHelper(src string) []string {
	start, end := -1, -1
	if i := strings.Index(src, "vxsql_outside_step("); i >= 0 {
		if open := strings.Index(src[i:], "{"); open >= 0 {
			depth := 0
			for j := i + open; j < len(src); j++ {
				switch src[j] {
				case '{':
					depth++
				case '}':
					depth--
				}
				if depth == 0 {
					start, end = i, j
					break
				}
			}
		}
	}
	var bad []string
	for _, m := range sqliteCallbacks.FindAllStringIndex(src, -1) {
		if m[0] < start || m[0] > end {
			line := strings.Count(src[:m[0]], "\n") + 1
			bad = append(bad, src[m[0]:m[1]]+" on line "+strconv.Itoa(line))
		}
	}
	return bad
}

// No callback into Vex code is registered where it could run while the
// holder's "inside a step" flag claims SQLite is working (rule 2 of
// docs/design/sqlite-turns.md). The planted case checks the check.
func TestSqliteCallbacksGuard(t *testing.T) {
	b, err := os.ReadFile("../compiler/modules/std/sqlite/glue.c")
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	if bad := callbacksOutsideHelper(src); len(bad) > 0 {
		t.Errorf("glue.c registers callbacks outside vxsql_outside_step: %v", bad)
	}
	if bad := callbacksOutsideHelper(src + "\nstatic void f(sqlite3 *db) { sqlite3_progress_handler(db, 1, NULL, NULL); }\n"); len(bad) != 1 {
		t.Errorf("a planted sqlite3_progress_handler wasn't found: %v", bad)
	}
}

// A holder busy in its own code, running no statement, makes progress
// where the system can tell that its task is running (rule 4 of
// docs/design/sqlite-turns.md): on macOS and Linux its waiter gets the
// turn. Windows has no call for another thread's scheduler state, so it
// falls back to rules 1 to 3 and the waiter gives up after one to two
// busy timeouts, as before this rule.
func TestTurnsSpinningHolder(t *testing.T) {
	exe := buildTurns(t)
	want := "ok"
	if runtime.GOOS == "windows" {
		want = "busy, no progress true"
	}
	out, err := exec.Command(exe, "spinning").Output()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != 2 || lines[0] != "held" || lines[1] != want {
		t.Errorf("got %q, want held then %q", lines, want)
	}
}

// Returns the lines of the C source [src] that call vxsql_queue_give
// outside vxsql_holder_give, which marks the holder as in this file's own
// code while it waits for the queue's lock (rule 3 of
// docs/design/sqlite-turns.md).
func givesOutsideHelper(src string) []int {
	body := regexp.MustCompile(`(?s)static void vxsql_holder_give\(vxsql_conn \*c\) \{.*?\n\}`).FindStringIndex(src)
	var bad []int
	for _, m := range regexp.MustCompile(`vxsql_queue_give\(`).FindAllStringIndex(src, -1) {
		line := strings.Count(src[:m[0]], "\n") + 1
		if strings.HasPrefix(src[strings.LastIndex(src[:m[0]], "\n")+1:], "static void vxsql_queue_give(") {
			continue
		}
		if body == nil || m[0] < body[0] || m[0] > body[1] {
			bad = append(bad, line)
		}
	}
	return bad
}

// Every give of a turn goes through vxsql_holder_give. The planted case
// checks the check.
func TestSqliteGivesThroughHelper(t *testing.T) {
	b, err := os.ReadFile("../compiler/modules/std/sqlite/glue.c")
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	if bad := givesOutsideHelper(src); len(bad) > 0 {
		t.Errorf("glue.c gives a turn outside vxsql_holder_give on lines %v", bad)
	}
	if bad := givesOutsideHelper(src + "\nstatic void g(vxsql_queue *q) { vxsql_queue_give(q); }\n"); len(bad) != 1 {
		t.Errorf("a planted give wasn't found: %v", bad)
	}
}
