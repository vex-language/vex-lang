package main

import (
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"

	"github.com/vex-language/vex-lang/compiler/panics"
)

// A serial port that gives nothing until it is closed.
type silentPort struct{ closed chan struct{} }

func (p silentPort) Read([]byte) (int, error) {
	select {
	case <-p.closed:
		return 0, io.EOF
	default:
		runtime.Gosched()
		return 0, nil
	}
}

func (p silentPort) Write(b []byte) (int, error) { return len(b), nil }

func (p silentPort) Close() error {
	close(p.closed)
	return nil
}

// A panic on a goroutine that pipes input, output or signals reaches the
// goroutine that waits for it, where it becomes an internal error.
func TestPlumbingPanics(t *testing.T) {
	goTool, err := exec.LookPath("go")
	if err != nil {
		t.Skip(err)
	}
	for _, c := range []struct {
		name string
		run  func(t *testing.T)
	}{
		{"signals", func(*testing.T) { runForwarding(exec.Command(goTool, "version")) }},
		{"monitor-read", func(*testing.T) {
			p := silentPort{make(chan struct{})}
			in, w := io.Pipe()
			defer w.Close()
			monitorPort(p, in, io.Discard, nil)
		}},
		{"monitor-write", func(*testing.T) {
			p := silentPort{make(chan struct{})}
			monitorPort(p, strings.NewReader(""), io.Discard, nil)
		}},
		{"deploy-wait", func(*testing.T) { runRemote(exec.Command(goTool, "version"), nil, nil, io.Discard) }},
		{"deploy-kill", func(*testing.T) {
			stop := make(chan os.Signal, 1)
			stop <- os.Interrupt
			runRemote(exec.Command("sleep", "30"), stop, nil, io.Discard)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			// Skips before the recover below, which a skip would fail.
			if c.name == "deploy-kill" && runtime.GOOS == "windows" {
				t.Skip("needs sleep")
			}
			defer panics.SetPlanted(func(name string) {
				if name == c.name {
					panic("planted")
				}
			})()
			defer func() {
				w, ok := recover().(*panics.Worker)
				if !ok || w.String() != "planted" {
					t.Fatalf("recovered %#v", w)
				}
			}()
			c.run(t)
			t.Error("no panic")
		})
	}
}
