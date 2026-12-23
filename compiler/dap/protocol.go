// Package dap implements the Vex debug adapter: it speaks the Debug Adapter
// Protocol to an editor over standard input and output and drives lldb,
// showing the program's functions, lines and values as Vex has them.
package dap

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/textproto"
	"strconv"
	"strings"
	"sync"
)

// A message of the protocol: a request, a response or an event.
type message struct {
	Seq        int             `json:"seq"`
	Type       string          `json:"type"`
	Command    string          `json:"command,omitempty"`
	Arguments  json.RawMessage `json:"arguments,omitempty"`
	RequestSeq int             `json:"request_seq,omitempty"`
	Success    bool            `json:"success,omitempty"`
	Message    string          `json:"message,omitempty"`
	Event      string          `json:"event,omitempty"`
	Body       json.RawMessage `json:"body,omitempty"`
}

// Reads messages framed with a `Content-Length` header.
type reader struct {
	r     *bufio.Reader
	trace *tracer
}

// Returns the next message, or [io.EOF] when the stream ends.
func (r *reader) read() (*message, error) {
	header, err := textproto.NewReader(r.r).ReadMIMEHeader()
	if err != nil {
		if err == io.EOF || strings.Contains(err.Error(), "EOF") {
			return nil, io.EOF
		}
		return nil, err
	}
	n, err := strconv.Atoi(header.Get("Content-Length"))
	if err != nil || n < 0 {
		return nil, fmt.Errorf("bad Content-Length %q", header.Get("Content-Length"))
	}
	body := make([]byte, n)
	if _, err := io.ReadFull(r.r, body); err != nil {
		return nil, err
	}
	r.trace.log("editor->vex", oneLine(body))
	var m message
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, fmt.Errorf("bad message: %v", err)
	}
	return &m, nil
}

// Returns the JSON [body] without line breaks, so it takes one line of a
// trace.
func oneLine(body []byte) string {
	var b bytes.Buffer
	if json.Compact(&b, body) != nil {
		return strconv.Quote(string(body))
	}
	return b.String()
}

// Writes messages framed with a `Content-Length` header, numbering them.
// It is safe to use from several goroutines.
type writer struct {
	mu    sync.Mutex
	w     io.Writer
	seq   int
	err   error
	trace *tracer
}

// Writes the response to [req]: its [body], or the failure [msg] when
// it isn't empty.
func (w *writer) respond(req *message, body any, msg string) {
	m := map[string]any{"type": "response", "request_seq": req.Seq, "command": req.Command, "success": msg == ""}
	if msg != "" {
		m["message"] = msg
		m["body"] = map[string]any{"error": map[string]any{"id": 1, "format": msg, "showUser": true}}
	} else if body != nil {
		m["body"] = body
	}
	w.write(m)
}

// Writes the event [name] with [body].
func (w *writer) event(name string, body any) {
	m := map[string]any{"type": "event", "event": name}
	if body != nil {
		m["body"] = body
	}
	w.write(m)
}

func (w *writer) write(m map[string]any) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.err != nil {
		return
	}
	w.seq++
	m["seq"] = w.seq
	body, err := json.Marshal(m)
	if err != nil {
		w.err = err
		return
	}
	w.trace.log("vex->editor", string(body))
	if _, err := fmt.Fprintf(w.w, "Content-Length: %d\r\n\r\n%s", len(body), body); err != nil {
		w.err = err
	}
}
