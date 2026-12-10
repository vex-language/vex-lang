package main

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Every way a vex command fails says why on standard error: each command,
// given an unknown flag and then a file that doesn't exist, either
// succeeds or exits with a reason, never silently and never with a Go
// panic.
func TestEveryFailureSaysWhy(t *testing.T) {
	if testing.Short() {
		t.Skip("runs every command twice")
	}
	vex := vexCommand(t)
	dir := t.TempDir()
	missing := filepath.Join(dir, "no-such-file.vx")
	for _, c := range commands {
		for _, args := range [][]string{{"--no-such-flag"}, {missing}} {
			name := c.name + " " + filepath.Base(args[0])
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
				defer cancel()
				cmd := exec.CommandContext(ctx, vex, append([]string{c.name}, args...)...)
				cmd.Dir = dir
				cmd.Env = append(cmd.Environ(), "VEX_BUILD_CACHE="+filepath.Join(dir, "cache"), "VEX_DEVICE_LOCK_DIR="+filepath.Join(dir, "locks"))
				var stdout, stderr bytes.Buffer
				cmd.Stdout, cmd.Stderr = &stdout, &stderr
				err := cmd.Run()
				if ctx.Err() != nil {
					t.Fatalf("still running after a minute")
				}
				var exit *exec.ExitError
				if err != nil && !errors.As(err, &exit) {
					t.Fatal(err)
				}
				code := 0
				if exit != nil {
					code = exit.ExitCode()
				}
				msg := strings.TrimSpace(stderr.String())
				switch {
				case code != 0 && msg == "":
					t.Errorf("exit code %d with nothing on standard error (stdout %q)", code, stdout.String())
				case strings.Contains(msg, "goroutine ") || strings.Contains(msg, "panic:"):
					t.Errorf("a Go panic: %s", msg)
				case code == exitInternal:
					t.Errorf("an internal error: %s", msg)
				}
			})
		}
	}
}
