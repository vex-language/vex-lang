package dap

import (
	"fmt"
	"io"
	"sync"
	"time"
)

// A log of the adapter's traffic with the editor and with lldb, one line per
// message. A nil tracer logs nothing.
type tracer struct {
	mu sync.Mutex
	w  io.Writer
}

// Returns a tracer writing to [w], or nil when w is nil.
func newTracer(w io.Writer) *tracer {
	if w == nil {
		return nil
	}
	return &tracer{w: w}
}

// Logs [text] under [kind], such as "editor->vex".
func (t *tracer) log(kind, text string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	fmt.Fprintf(t.w, "%s %s %s\n", time.Now().Format("15:04:05.000"), kind, text)
}
