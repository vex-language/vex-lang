//go:build !windows

package main

import (
	"errors"
	"os/exec"
	"syscall"
	"testing"
	"time"
)

func TestStopSignalsReachTheProgram(t *testing.T) {
	stop := catchStop()
	defer stop.release()
	cmd := exec.Command("sleep", "30")
	go func() {
		time.Sleep(500 * time.Millisecond)
		syscall.Kill(syscall.Getpid(), syscall.SIGTERM)
	}()
	start := time.Now()
	err := runForwarding(cmd)
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGTERM {
		t.Errorf("the program ended with %v", err)
	}
	if time.Since(start) > 10*time.Second {
		t.Errorf("the program ran on")
	}
	if code, ok := stop.stopped(); !ok || code != 128+int(syscall.SIGTERM) {
		t.Errorf("stopped() = %d, %v", code, ok)
	}
}
