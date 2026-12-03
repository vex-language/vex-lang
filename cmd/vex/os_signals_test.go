//go:build !windows

package main

import (
	"bufio"
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Builds the program [src] and returns the path of the executable.
func buildSignals(t *testing.T, src string) string {
	t.Helper()
	dir := t.TempDir()
	file := filepath.Join(dir, "main.vx")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "prog")
	if code, _, errOut := runCLI("build", file, "-o", exe); code != exitOK {
		t.Fatalf("build: code %d, stderr %q", code, errOut)
	}
	return exe
}

// Runs [exe], sends it [sig] once it says "ready" on standard error, and
// returns its standard output and how it ended.
func signalRun(t *testing.T, exe string, sig syscall.Signal) (string, error) {
	t.Helper()
	cmd := exec.Command(exe)
	var out bytes.Buffer
	cmd.Stdout = &out
	errPipe, _ := cmd.StderrPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ready := make(chan bool, 1)
	go func() {
		r := bufio.NewScanner(errPipe)
		for r.Scan() {
			if r.Text() == "ready" {
				ready <- true
			}
		}
	}()
	select {
	case <-ready:
	case <-time.After(30 * time.Second):
		cmd.Process.Kill()
		t.Fatal("the program never got ready")
	}
	cmd.Process.Signal(sig)
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return out.String(), err
	case <-time.After(30 * time.Second):
		cmd.Process.Kill()
		t.Fatalf("the program ran on after the signal; output %q", out.String())
	}
	return "", nil
}

func TestOnSignal(t *testing.T) {
	// The newest handler runs first; the older one ends the program while
	// main still awaits a long sleep.
	exe := buildSignals(t, `import "vex:os"
import "vex:time"

async fn main() {
    os.onSignal(.interrupt) {
        println("older")
        os.exit(0)
    }
    os.onSignal(.interrupt) {
        println("newer")
    }
    eprintln("ready")
    await time.sleep(60_000)
    println("slept")
}
`)
	out, err := signalRun(t, exe, syscall.SIGINT)
	if err != nil || out != "newer\nolder\n" {
		t.Errorf("interrupt: %v, output %q", err, out)
	}
	// A signal without a handler still ends the program.
	_, err = signalRun(t, exe, syscall.SIGTERM)
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGTERM {
		t.Errorf("terminate without a handler: %v", err)
	}
}

func TestOnSignalKeepsRunning(t *testing.T) {
	// The program goes on after the handler and ends on its own.
	exe := buildSignals(t, `import "vex:os"
import "vex:time"

var stopping = false

async fn main() {
    os.onSignal(.terminate) {
        println("terminate")
        stopping = true
    }
    os.onSignal(.hangup) {
        println("hangup")
        stopping = true
    }
    eprintln("ready")
    var waited = 0
    while !stopping && waited < 600 {
        await time.sleep(50)
        waited += 1
    }
    println("stopping {stopping}")
}
`)
	for _, tt := range []struct {
		sig  syscall.Signal
		want string
	}{
		{syscall.SIGTERM, "terminate\nstopping true\n"},
		{syscall.SIGHUP, "hangup\nstopping true\n"},
	} {
		out, err := signalRun(t, exe, tt.sig)
		if err != nil || out != tt.want {
			t.Errorf("%v: %v, output %q", tt.sig, err, out)
		}
	}
}

func TestSignalStream(t *testing.T) {
	// A task reading the stream keeps the program running; a signal that
	// comes while nothing reads waits for the next read.
	exe := buildSignals(t, `import "vex:os"

async fn main() {
    var n = 0
    let signals = os.signals(.interrupt)
    eprintln("ready")
    for await s in signals {
        n += 1
        println("got {s} {n}")
        if n == 2 {
            break
        }
        eprintln("ready")
    }
    println("done")
}
`)
	cmd := exec.Command(exe)
	var out bytes.Buffer
	cmd.Stdout = &out
	errPipe, _ := cmd.StderrPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	r := bufio.NewScanner(errPipe)
	for i := 0; i < 2; i++ {
		if !r.Scan() || r.Text() != "ready" {
			t.Fatalf("ready %d: %q", i, r.Text())
		}
		cmd.Process.Signal(syscall.SIGINT)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil || out.String() != "got Signal.interrupt 1\ngot Signal.interrupt 2\ndone\n" {
			t.Errorf("stream: %v, output %q", err, out.String())
		}
	case <-time.After(30 * time.Second):
		t.Fatalf("the program ran on; output %q", out.String())
	}
}

func TestSignalsOnlyOnTheMainIsolate(t *testing.T) {
	exe := buildSignals(t, `import "vex:isolate"
import "vex:os"

async fn main() {
    await isolate.run(fn() -> int {
        os.onSignal(.interrupt) {}
        return 1
    })
}
`)
	var errOut bytes.Buffer
	cmd := exec.Command(exe)
	cmd.Stderr = &errOut
	if err := cmd.Run(); err == nil || !strings.Contains(errOut.String(), "os.onSignal can only be used on the main isolate") {
		t.Errorf("%v: %q", err, errOut.String())
	}
}

func TestSignalsNotInLibraries(t *testing.T) {
	needCC(t)
	dir := t.TempDir()
	lib := buildLibrary(t, dir, `import "vex:os"

fn main() {
    os.onSignal(.interrupt) {}
}
`, "--archive")
	exe := buildHost(t, dir, "host", `#include "app.h"

int main(void) {
    vex_start();
    return 0;
}
`, lib, "-lm")
	_, errOut, code := runHost(t, exe)
	if code != 1 || !strings.Contains(errOut, "os.onSignal can't be used in a library: the app that hosts it owns the process's signals") {
		t.Errorf("code %d, stderr %q", code, errOut)
	}
}

// A program whose output goes to a file handles an interrupt that comes
// while it awaits a long sleep, every time: the signal never completes
// the sleep early. Standard error tells when the handler is registered,
// since a program can take seconds to start the first time it runs.
func TestInterruptDuringSleepToFile(t *testing.T) {
	exe := buildSignals(t, `import "vex:os"
import "vex:time"

async fn main() {
    os.onSignal(.interrupt) {
        println("got interrupt")
        os.exit(0)
    }
    println("start")
    eprintln("ready")
    await time.sleep(60_000)
    println("not reached")
}
`)
	for i := 0; i < 5; i++ {
		f, err := os.Create(filepath.Join(t.TempDir(), "out.txt"))
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(exe)
		cmd.Stdout = f
		errPipe, _ := cmd.StderrPipe()
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		r := bufio.NewScanner(errPipe)
		if !r.Scan() || r.Text() != "ready" {
			cmd.Process.Kill()
			t.Fatalf("run %d: no ready line", i)
		}
		// Later in some runs, so the signal comes while the loop sleeps.
		time.Sleep(time.Duration(i) * 100 * time.Millisecond)
		start := time.Now()
		cmd.Process.Signal(syscall.SIGINT)
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		select {
		case err = <-done:
		case <-time.After(30 * time.Second):
			cmd.Process.Kill()
			t.Fatalf("run %d: the program ran on after the interrupt", i)
		}
		f.Close()
		out, _ := os.ReadFile(f.Name())
		if err != nil || string(out) != "start\ngot interrupt\n" {
			t.Errorf("run %d after %v: %v, output %q", i, time.Since(start), err, out)
		}
	}
}
