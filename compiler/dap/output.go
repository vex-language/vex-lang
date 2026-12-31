package dap

import (
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/vex-language/vex-lang/compiler/panics"
)

// Sends what the program writes to its standard output and error, which
// lldb sends to files, to the editor as output events.
type outputTail struct {
	s     *session
	mu    sync.Mutex
	files [2]*os.File
	cats  [2]string
	held  [2][]byte
	quit  chan struct{}
	done  chan struct{}
}

// Creates the files for the program's output in [dir] and starts sending
// what it writes to them. Returns the paths of its stdout and stderr.
func newOutputTail(dir string, s *session) (*outputTail, string, string, error) {
	t := &outputTail{s: s, cats: [2]string{"stdout", "stderr"}, quit: make(chan struct{}), done: make(chan struct{})}
	paths := [2]string{filepath.Join(dir, "stdout"), filepath.Join(dir, "stderr")}
	for i, p := range paths {
		if err := os.WriteFile(p, nil, 0o644); err != nil {
			return nil, "", "", err
		}
		f, err := os.Open(p)
		if err != nil {
			return nil, "", "", err
		}
		t.files[i] = f
	}
	panics.Go(func(w *panics.Worker) {
		s.crashed(w)
		close(t.done)
	}, func() {
		panics.Plant("dap-output")
		t.poll()
		close(t.done)
	})
	return t, paths[0], paths[1], nil
}

func (t *outputTail) poll() {
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-t.quit:
			return
		case <-tick.C:
			t.flush()
		}
	}
}

// Sends everything written so far.
func (t *outputTail) flush() {
	t.mu.Lock()
	defer t.mu.Unlock()
	buf := make([]byte, 32*1024)
	for i, f := range t.files {
		if f == nil {
			continue
		}
		for {
			n, err := f.Read(buf)
			if n > 0 {
				t.held[i] = append(t.held[i], buf[:n]...)
			}
			if err == io.EOF || n == 0 || err != nil {
				break
			}
		}
		// Keep a character cut off at the end for the next read.
		data := t.held[i]
		cut := len(data)
		for back := 1; back <= 3 && back <= len(data); back++ {
			if utf8.RuneStart(data[len(data)-back]) {
				if !utf8.FullRune(data[len(data)-back:]) {
					cut = len(data) - back
				}
				break
			}
		}
		if cut > 0 {
			t.s.output(t.cats[i], string(data[:cut]))
			t.held[i] = append([]byte(nil), data[cut:]...)
		}
	}
}

// Sends what is left and stops.
func (t *outputTail) stop() {
	close(t.quit)
	<-t.done
	t.flush()
	t.mu.Lock()
	defer t.mu.Unlock()
	for i, f := range t.files {
		f.Close()
		t.files[i] = nil
	}
}
