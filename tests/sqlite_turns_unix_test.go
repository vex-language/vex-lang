//go:build !windows

package tests

import (
	"bufio"
	"os/exec"
	"syscall"
	"testing"
	"time"
)

// Stopping the whole process, as a suspended app or a debugger does, is
// not a lack of progress: a waiter behind a holder that keeps stepping
// still gets the turn after SIGCONT. A holder that stopped making progress
// before the pause still fails its waiter soon after it.
func TestTurnsPaused(t *testing.T) {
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
