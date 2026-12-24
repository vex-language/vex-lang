package main

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Runs `vex dap` with [args] for a scripted session and returns what it wrote
// to standard error once it ended.
func dapSession(t *testing.T, args []string, script func(c *dapClient)) string {
	t.Helper()
	var stderr bytes.Buffer
	done := make(chan int, 1)
	c := dapClientFor(t, func(in io.Reader, out io.Writer) {
		done <- serveDAP(args, in, out, &stderr)
	})
	script(c)
	c.ok("disconnect", nil)
	if code := <-done; code != exitOK {
		t.Fatalf("vex dap exited %d: %s", code, stderr.String())
	}
	return stderr.String()
}

// Fails unless every one of [want] is in [trace].
func traceHas(t *testing.T, trace string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(trace, w) {
			t.Errorf("the trace lacks %q:\n%s", w, trace)
		}
	}
}

// The trace goes to the file of $VEX_DAP_TRACE or --trace, or to standard
// error, and nothing is written without them.
func TestDAPTraceTargets(t *testing.T) {
	initialize := func(c *dapClient) { c.ok("initialize", map[string]any{"adapterID": "vex"}) }
	messages := []string{` editor->vex {"arguments":{"adapterID":"vex"},"command":"initialize"`, ` vex->editor {"body":{"supports`}
	read := func(file string) string {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}

	file := filepath.Join(t.TempDir(), "trace.log")
	t.Setenv("VEX_DAP_TRACE", file)
	if out := dapSession(t, nil, initialize); out != "" {
		t.Errorf("standard error: %s", out)
	}
	first := read(file)
	traceHas(t, first, messages...)
	// A later session appends.
	dapSession(t, nil, initialize)
	if both := read(file); !strings.HasPrefix(both, first) || len(both) <= len(first) {
		t.Errorf("the trace wasn't appended to:\n%s", both)
	}

	flagged := filepath.Join(t.TempDir(), "flag.log")
	dapSession(t, []string{"--trace", flagged}, initialize)
	traceHas(t, read(flagged), messages...)

	t.Setenv("VEX_DAP_TRACE", "stderr")
	traceHas(t, dapSession(t, nil, initialize), messages...)

	t.Setenv("VEX_DAP_TRACE", "")
	dir := t.TempDir()
	old, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(old)
	if out := dapSession(t, nil, initialize); out != "" {
		t.Errorf("written without a trace: %s", out)
	}
	if files, _ := os.ReadDir(dir); len(files) != 0 {
		t.Errorf("files written without a trace: %v", files)
	}
}

// The trace of a debugging session shows the breakpoints as verified, the
// start of the program and why it stopped, from both sides of the adapter.
func TestDAPTraceSession(t *testing.T) {
	if _, err := exec.LookPath("lldb"); err != nil {
		dapSkip(t, "no lldb to debug with")
	}
	path := writeFile(t, "fn main() {\n    let n = 3\n    println(\"{n}\")\n}\n")
	file := filepath.Join(t.TempDir(), "trace.log")
	t.Setenv("VEX_DAP_TRACE", file)
	dapSession(t, nil, func(c *dapClient) {
		c.ok("initialize", map[string]any{"adapterID": "vex"})
		if r := c.request("launch", map[string]any{"program": path}); r["success"] != true {
			dapSkip(t, "lldb can't debug here: %v", r["message"])
		}
		c.event("initialized")
		c.ok("setBreakpoints", map[string]any{"source": map[string]any{"path": path}, "breakpoints": []any{map[string]any{"line": 3}}})
		if r := c.request("configurationDone", nil); r["success"] != true {
			dapSkip(t, "lldb can't run the program here: %v", r["message"])
		}
		thread, reason := c.stopped()
		if reason != "breakpoint" {
			t.Fatalf("stopped for %s, want breakpoint", reason)
		}
		c.ok("continue", map[string]any{"threadId": thread})
		c.event("terminated")
	})
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	traceHas(t, string(data),
		`"command":"setBreakpoints"`,
		`"verified":true`,
		`"command":"configurationDone"`,
		`"event":"stopped"`,
		`"reason":"breakpoint"`,
		"vex->lldb",
		`"cmd":"breakpoints"`,
		"lldb->vex",
		`"state": "stopped"`,
		`"state": "exited"`,
		"lldb's output ended",
	)
}
