package lsp

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/textproto"
	"strconv"
	"strings"
	"sync"
)

// A JSON-RPC 2.0 message: a request, a response or a notification.
type message struct {
	JSONRPC string           `json:"jsonrpc"`
	ID      *json.RawMessage `json:"id,omitempty"`
	Method  string           `json:"method,omitempty"`
	Params  json.RawMessage  `json:"params,omitempty"`
	Result  json.RawMessage  `json:"result,omitempty"`
	Error   *rpcError        `json:"error,omitempty"`
}

// The error of a failed request.
type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *rpcError) Error() string { return e.Message }

// Error codes of JSON-RPC and the protocol.
const (
	codeParseError     = -32700
	codeInvalidRequest = -32600
	codeMethodNotFound = -32601
	codeInvalidParams  = -32602
	codeInternalError  = -32603
	codeNotInitialized = -32002
	codeRequestFailed  = -32803
)

// Reads messages framed with a `Content-Length` header.
type reader struct {
	r *bufio.Reader
}

// Returns the next message, or [io.EOF] when the stream ends.
func (r *reader) read() (*message, error) {
	tp := textproto.NewReader(r.r)
	header, err := tp.ReadMIMEHeader()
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
	var m message
	if err := json.Unmarshal(body, &m); err != nil {
		return &message{}, &rpcError{Code: codeParseError, Message: err.Error()}
	}
	return &m, nil
}

// Writes messages framed with a `Content-Length` header. It is safe to
// use from several goroutines.
type writer struct {
	mu sync.Mutex
	w  io.Writer

	// The first write that failed, after which nothing more is written.
	err error
}

// Returns the error of the first write that failed, or nil.
func (w *writer) failed() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.err
}

// Writes the response to request [id]: its [result], or [err] when set.
func (w *writer) respond(id *json.RawMessage, result any, err *rpcError) error {
	m := map[string]any{"jsonrpc": "2.0", "id": id}
	if err != nil {
		m["error"] = err
	} else {
		m["result"] = result
	}
	return w.write(m)
}

// Writes a notification, a message that gets no response.
func (w *writer) notify(method string, params any) error {
	return w.write(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
}

func (w *writer) write(m any) error {
	body, err := json.Marshal(m)
	if err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.err != nil {
		return w.err
	}
	if _, err = fmt.Fprintf(w.w, "Content-Length: %d\r\n\r\n%s", len(body), body); err != nil {
		w.err = err
	}
	return err
}
