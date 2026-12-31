package main

import (
	"os"
	"os/exec"
	"os/signal"
	"syscall"

	"github.com/vex-language/vex-lang/compiler/panics"
)

// The signals that ask vex to stop, caught while vex builds and runs a
// program so that the program stops with it and its files are removed.
type stopSignals chan os.Signal

// Starts catching the signals that ask vex to stop.
func catchStop() stopSignals {
	s := make(stopSignals, 4)
	signal.Notify(s, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	return s
}

// Stops catching the signals.
func (s stopSignals) release() { signal.Stop(s) }

// Returns the exit status for a signal caught so far, and whether there
// was one.
func (s stopSignals) stopped() (int, bool) {
	select {
	case sig := <-s:
		if n, ok := sig.(syscall.Signal); ok {
			return 128 + int(n), true
		}
		return exitError, true
	default:
		return 0, false
	}
}

// Runs [cmd] like [exec.Cmd.Run], passing on the signals that ask vex to
// stop.
func runForwarding(cmd *exec.Cmd) error {
	s := catchStop()
	defer s.release()
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan struct{})
	forwarded := make(chan *panics.Worker, 1)
	panics.Go(func(w *panics.Worker) {
		// The signals act as usual again.
		signal.Stop(s)
		forwarded <- w
	}, func() {
		panics.Plant("signals")
		for {
			select {
			case sig := <-s:
				if sig == os.Interrupt && interruptShared() {
					continue
				}
				// Windows can only stop a process outright.
				if cmd.Process.Signal(sig) != nil && sig != os.Interrupt {
					cmd.Process.Kill()
				}
			case <-done:
				forwarded <- nil
				return
			}
		}
	})
	err := cmd.Wait()
	close(done)
	panics.Rethrow([]*panics.Worker{<-forwarded})
	return err
}
