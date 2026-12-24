package main

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vex-language/vex-lang/compiler/dap"
)

const dapProgram = `struct Point {
    x: int
    y: int

    fn sum() -> int {
        return x + y
    }
}

enum Light { red, yellow, green }

fn add(a: int, b: int) -> int {
    let total = a + b
    return total
}

fn main() {
    let n = 3
    let ratio = 2.5
    let ok = true
    let name = "vex"
    let xs = [1, 2, 3]
    let ages = ["ann": 31]
    let p = Point(x: 1, y: 2)
    let maybe: int? = nil
    let some: int? = 5
    let light = Light.green
    let r = add(n, 4)
    println("r = {r}")
    println("sum = {p.sum()}")
}
`

// Skips a test that lldb can't run here, unless $VEX_DAP_REQUIRED is
// set, as on CI, where it fails instead.
func dapSkip(t *testing.T, format string, args ...any) {
	t.Helper()
	if os.Getenv("VEX_DAP_REQUIRED") != "" {
		t.Fatalf(format, args...)
	}
	t.Skipf(format, args...)
}

// A client that drives the debug adapter with scripted requests.
type dapClient struct {
	t   *testing.T
	in  *io.PipeWriter
	seq int

	mu     sync.Mutex
	msgs   []map[string]any
	notify chan struct{}
	output strings.Builder
}

func newDAPClient(t *testing.T) *dapClient {
	return dapClientFor(t, func(in io.Reader, out io.Writer) {
		dap.Serve(in, out, dap.Options{Build: buildForDebugger})
	})
}

// Returns a client of the adapter that [serve] runs.
func dapClientFor(t *testing.T, serve func(in io.Reader, out io.Writer)) *dapClient {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	c := &dapClient{t: t, in: inW, notify: make(chan struct{}, 1)}
	go func() {
		serve(inR, outW)
		outW.Close()
	}()
	go func() {
		r := bufio.NewReader(outR)
		for {
			var n int
			for {
				line, err := r.ReadString('\n')
				if err != nil {
					return
				}
				line = strings.TrimSpace(line)
				if line == "" {
					break
				}
				if v, ok := strings.CutPrefix(line, "Content-Length: "); ok {
					n, _ = strconv.Atoi(v)
				}
			}
			body := make([]byte, n)
			if _, err := io.ReadFull(r, body); err != nil {
				return
			}
			var m map[string]any
			json.Unmarshal(body, &m)
			c.mu.Lock()
			if m["event"] == "output" {
				c.output.WriteString(m["body"].(map[string]any)["output"].(string))
			}
			c.msgs = append(c.msgs, m)
			c.mu.Unlock()
			select {
			case c.notify <- struct{}{}:
			default:
			}
		}
	}()
	t.Cleanup(func() { inW.Close() })
	return c
}

// Sends the request [command] and returns its response.
func (c *dapClient) request(command string, args any) map[string]any {
	c.seq++
	seq := c.seq
	data, _ := json.Marshal(map[string]any{"seq": seq, "type": "request", "command": command, "arguments": args})
	fmt.Fprintf(c.in, "Content-Length: %d\r\n\r\n%s", len(data), data)
	return c.wait(command+" response", func(m map[string]any) bool {
		return m["type"] == "response" && m["request_seq"] == float64(seq)
	})
}

// Returns the body of a successful response to [command], failing the test
// otherwise.
func (c *dapClient) ok(command string, args any) map[string]any {
	r := c.request(command, args)
	if r["success"] != true {
		c.t.Fatalf("%s failed: %v", command, r["message"])
	}
	body, _ := r["body"].(map[string]any)
	return body
}

// Waits for the event [name] and returns its body.
func (c *dapClient) event(name string) map[string]any {
	m := c.wait(name+" event", func(m map[string]any) bool { return m["event"] == name })
	body, _ := m["body"].(map[string]any)
	return body
}

// Waits for a message [match] accepts and removes it.
func (c *dapClient) wait(what string, match func(map[string]any) bool) map[string]any {
	deadline := time.After(2 * time.Minute)
	for {
		c.mu.Lock()
		for i, m := range c.msgs {
			if match(m) {
				c.msgs = append(c.msgs[:i], c.msgs[i+1:]...)
				c.mu.Unlock()
				return m
			}
		}
		c.mu.Unlock()
		select {
		case <-c.notify:
		case <-deadline:
			c.t.Fatalf("no %s; output so far:\n%s", what, c.output.String())
		}
	}
}

// Returns the frames of the stack of [thread] as "name:line".
func (c *dapClient) stack(thread float64) ([]string, []map[string]any) {
	body := c.ok("stackTrace", map[string]any{"threadId": thread})
	var names []string
	var frames []map[string]any
	for _, f := range body["stackFrames"].([]any) {
		f := f.(map[string]any)
		frames = append(frames, f)
		names = append(names, fmt.Sprintf("%s:%v", f["name"], f["line"]))
	}
	return names, frames
}

// Returns the variables of [ref] by name.
func (c *dapClient) variables(ref any) map[string]map[string]any {
	body := c.ok("variables", map[string]any{"variablesReference": ref})
	out := map[string]map[string]any{}
	for _, v := range body["variables"].([]any) {
		v := v.(map[string]any)
		out[v["name"].(string)] = v
	}
	return out
}

// Returns the locals of the frame [frameID] by name.
func (c *dapClient) locals(frameID any) map[string]map[string]any {
	scopes := c.ok("scopes", map[string]any{"frameId": frameID})["scopes"].([]any)
	return c.variables(scopes[0].(map[string]any)["variablesReference"])
}

// Waits for the program to stop and returns the thread and the reason.
func (c *dapClient) stopped() (float64, string) {
	body := c.event("stopped")
	return body["threadId"].(float64), body["reason"].(string)
}

func TestDAP(t *testing.T) {
	if _, err := exec.LookPath("lldb"); err != nil {
		dapSkip(t, "no lldb to debug with")
	}
	path := writeFile(t, dapProgram)
	c := newDAPClient(t)
	caps := c.ok("initialize", map[string]any{"adapterID": "vex", "linesStartAt1": true})
	if caps["supportsConfigurationDoneRequest"] != true {
		t.Errorf("capabilities: %v", caps)
	}
	if r := c.request("launch", map[string]any{"program": path}); r["success"] != true {
		if msg := fmt.Sprint(r["message"]); strings.Contains(msg, "Python") {
			dapSkip(t, "lldb can't debug here: %s", msg)
		}
		t.Fatalf("launch: %v", r["message"])
	}
	c.event("initialized")
	bps := c.ok("setBreakpoints", map[string]any{"source": map[string]any{"path": path}, "breakpoints": []any{map[string]any{"line": 28}, map[string]any{"line": 6}}})
	for _, b := range bps["breakpoints"].([]any) {
		if b.(map[string]any)["verified"] != true {
			t.Errorf("breakpoint not verified: %v", b)
		}
	}
	if r := c.request("configurationDone", nil); r["success"] != true {
		// The system may not let lldb run programs, as on a Mac without
		// developer mode.
		dapSkip(t, "lldb can't run the program here: %v", r["message"])
	}

	thread, reason := c.stopped()
	if reason != "breakpoint" {
		t.Fatalf("stopped for %s, want breakpoint", reason)
	}
	threads := c.ok("threads", nil)["threads"].([]any)
	if len(threads) == 0 || threads[0].(map[string]any)["name"] != "main" {
		t.Errorf("threads: %v", threads)
	}
	names, frames := c.stack(thread)
	if len(names) != 1 || names[0] != "main:28" {
		t.Fatalf("stack at the breakpoint: %v", names)
	}
	if src := frames[0]["source"].(map[string]any)["path"].(string); !strings.HasSuffix(src, "main.vx") {
		t.Errorf("source: %s", src)
	}
	vars := c.locals(frames[0]["id"])
	want := map[string]string{
		"n": "3", "ratio": "2.5", "ok": "true", "name": `"vex"`, "xs": "[1, 2, 3]",
		"ages": `["ann": 31]`, "p": "Point(x: 1, y: 2)", "maybe": "nil", "some": "5", "light": "Light.green",
	}
	for name, value := range want {
		if got := vars[name]["value"]; got != value {
			t.Errorf("%s = %v, want %s", name, got, value)
		}
	}
	if _, ok := vars["r"]; ok {
		t.Errorf("r shows before its declaration ran: %v", vars["r"])
	}
	if typ := vars["xs"]["type"]; typ != "[int]" {
		t.Errorf("type of xs: %v", typ)
	}
	fields := c.variables(vars["p"]["variablesReference"])
	if fields["x"]["value"] != "1" || fields["y"]["value"] != "2" {
		t.Errorf("fields of p: %v", fields)
	}
	elems := c.variables(vars["xs"]["variablesReference"])
	if len(elems) != 3 || elems["[1]"]["value"] != "2" {
		t.Errorf("elements of xs: %v", elems)
	}
	for expr, value := range map[string]string{"p.y": "2", "xs[2]": "3", "name": `"vex"`} {
		if got := c.ok("evaluate", map[string]any{"expression": expr, "frameId": frames[0]["id"], "context": "watch"})["result"]; got != value {
			t.Errorf("evaluate %s = %v, want %s", expr, got, value)
		}
	}
	if r := c.request("evaluate", map[string]any{"expression": "missing", "frameId": frames[0]["id"]}); r["success"] == true {
		t.Errorf("evaluate missing succeeded: %v", r)
	}

	c.ok("stepIn", map[string]any{"threadId": thread})
	thread, reason = c.stopped()
	names, frames = c.stack(thread)
	if reason != "step" || len(names) != 2 || !strings.HasPrefix(names[0], "add:") || names[1] != "main:28" {
		t.Fatalf("after stepping in (%s): %v", reason, names)
	}
	for names[0] != "add:14" {
		c.ok("next", map[string]any{"threadId": thread})
		thread, _ = c.stopped()
		names, frames = c.stack(thread)
		if !strings.HasPrefix(names[0], "add:") {
			t.Fatalf("stepping through add left it: %v", names)
		}
	}
	vars = c.locals(frames[0]["id"])
	if vars["a"]["value"] != "3" || vars["b"]["value"] != "4" || vars["total"]["value"] != "7" {
		t.Errorf("locals of add: %v", vars)
	}
	c.ok("stepOut", map[string]any{"threadId": thread})
	thread, _ = c.stopped()
	if names, _ = c.stack(thread); names[0] != "main:28" {
		t.Errorf("after stepping out: %v", names)
	}
	c.ok("next", map[string]any{"threadId": thread})
	thread, _ = c.stopped()
	names, frames = c.stack(thread)
	if names[0] != "main:29" {
		t.Errorf("after stepping over: %v", names)
	}
	if v := c.locals(frames[0]["id"])["r"]["value"]; v != "7" {
		t.Errorf("r = %v after its declaration", v)
	}

	c.ok("continue", map[string]any{"threadId": thread})
	thread, reason = c.stopped()
	names, frames = c.stack(thread)
	if reason != "breakpoint" || len(names) != 2 || names[0] != "Point.sum:6" || names[1] != "main:30" {
		t.Fatalf("at the breakpoint in the method (%s): %v", reason, names)
	}
	if v := c.locals(frames[0]["id"])["self"]["value"]; v != "Point(x: 1, y: 2)" {
		t.Errorf("self = %v", v)
	}
	c.ok("continue", map[string]any{"threadId": thread})
	exited := c.event("exited")
	if exited["exitCode"] != float64(0) {
		t.Errorf("exit code %v", exited["exitCode"])
	}
	c.event("terminated")
	c.mu.Lock()
	out := c.output.String()
	c.mu.Unlock()
	if !strings.Contains(out, "r = 7\nsum = 3\n") {
		t.Errorf("program output: %q", out)
	}
	c.ok("disconnect", nil)
}

// Debugging with "test" runs the tests in the debugged process, so a
// breakpoint inside one is hit.
func TestDAPTest(t *testing.T) {
	if _, err := exec.LookPath("lldb"); err != nil {
		dapSkip(t, "no lldb to debug with")
	}
	dir := t.TempDir()
	writeProject(t, dir, map[string]string{
		"package.toml": "[package]\nname = \"calc\"\n",
		"main.vx":      "fn add(a: int, b: int) -> int => a + b\n\nfn main() {}\n",
		"main_test.vx": "test \"adds\" {\n    let sum = add(2, 3)\n    expect(sum == 5)\n}\n\ntest \"skipped\" {\n    expect(false)\n}\n",
	})
	path := filepath.Join(dir, "main_test.vx")
	c := newDAPClient(t)
	c.ok("initialize", map[string]any{"adapterID": "vex", "linesStartAt1": true})
	if r := c.request("launch", map[string]any{"program": path, "test": "adds"}); r["success"] != true {
		if msg := fmt.Sprint(r["message"]); strings.Contains(msg, "Python") {
			dapSkip(t, "lldb can't debug here: %s", msg)
		}
		t.Fatalf("launch: %v", r["message"])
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
	_, frames := c.stack(thread)
	if v := c.locals(frames[0]["id"])["sum"]["value"]; v != "5" {
		t.Errorf("sum = %v", v)
	}
	c.ok("continue", map[string]any{"threadId": thread})
	if exited := c.event("exited"); exited["exitCode"] != float64(0) {
		t.Errorf("exit code %v", exited["exitCode"])
	}
	c.event("terminated")
	c.mu.Lock()
	out := c.output.String()
	c.mu.Unlock()
	if !strings.Contains(out, "✓ adds\n\n1 test: 1 passed, 0 failed\n") {
		t.Errorf("test output: %q", out)
	}
	c.ok("disconnect", nil)
}

func TestDAPPause(t *testing.T) {
	if _, err := exec.LookPath("lldb"); err != nil {
		dapSkip(t, "no lldb to debug with")
	}
	path := writeFile(t, "fn main() {\n    var count = 0\n    while true {\n        count += 1\n    }\n}\n")
	c := newDAPClient(t)
	c.ok("initialize", map[string]any{"adapterID": "vex"})
	if r := c.request("launch", map[string]any{"program": path, "stopOnEntry": true}); r["success"] != true {
		dapSkip(t, "lldb can't debug here: %v", r["message"])
	}
	c.event("initialized")
	if r := c.request("configurationDone", nil); r["success"] != true {
		dapSkip(t, "lldb can't run the program here: %v", r["message"])
	}
	thread, reason := c.stopped()
	if names, _ := c.stack(thread); reason != "entry" || len(names) != 1 || names[0] != "main:1" {
		t.Fatalf("stopped on entry for %s at %v", reason, names)
	}
	c.ok("continue", map[string]any{"threadId": thread})
	time.Sleep(200 * time.Millisecond)
	// Breakpoints set while the program runs take effect without a stop.
	bps := c.ok("setBreakpoints", map[string]any{"source": map[string]any{"path": path}, "breakpoints": []any{}})
	if n := len(bps["breakpoints"].([]any)); n != 0 {
		t.Errorf("breakpoints: %v", bps)
	}
	c.ok("pause", map[string]any{"threadId": 1})
	thread, reason = c.stopped()
	if reason != "pause" {
		t.Errorf("stopped for %s, want pause", reason)
	}
	names, frames := c.stack(thread)
	if len(names) == 0 || !strings.HasPrefix(names[0], "main:") {
		t.Fatalf("stack after pausing: %v", names)
	}
	if v := c.locals(frames[0]["id"])["count"]["value"]; v == nil || v == "0" {
		t.Errorf("count = %v", v)
	}
	c.ok("terminate", nil)
	c.event("terminated")
	c.ok("disconnect", nil)
}

// Checks that lldb runs without DEBUGINFOD_URLS unless
// VEX_DAP_DEBUGINFOD=1 keeps it, and that the program gets it either way.
func TestDAPDebuginfod(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the lldb wrapper is a shell script")
	}
	real, err := exec.LookPath("lldb")
	if err != nil {
		dapSkip(t, "no lldb to debug with")
	}
	// A closed port, so a debuginfod lookup fails at once.
	const urls = "http://127.0.0.1:9"
	path := writeFile(t, "import \"vex:os\"\n\nfn main() {\n    println(\"urls={os.env(\"DEBUGINFOD_URLS\") ?? \"-\"} probe={os.env(\"VEX_PROBE\") ?? \"-\"}\")\n}\n")
	for _, keep := range []bool{false, true} {
		t.Run(fmt.Sprintf("keep=%v", keep), func(t *testing.T) {
			dir := t.TempDir()
			envFile := filepath.Join(dir, "lldb-env")
			wrapper := filepath.Join(dir, "lldb")
			script := fmt.Sprintf("#!/bin/sh\nenv > %s\nexec %s \"$@\"\n", strconv.Quote(envFile), strconv.Quote(real))
			if err := os.WriteFile(wrapper, []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("VEX_LLDB", wrapper)
			t.Setenv("DEBUGINFOD_URLS", urls)
			t.Setenv("VEX_PROBE", "inherited")
			if keep {
				t.Setenv("VEX_DAP_DEBUGINFOD", "1")
			} else {
				t.Setenv("VEX_DAP_DEBUGINFOD", "")
			}
			c := newDAPClient(t)
			c.ok("initialize", map[string]any{"adapterID": "vex"})
			if r := c.request("launch", map[string]any{"program": path}); r["success"] != true {
				dapSkip(t, "lldb can't debug here: %v", r["message"])
			}
			c.event("initialized")
			if r := c.request("configurationDone", nil); r["success"] != true {
				dapSkip(t, "lldb can't run the program here: %v", r["message"])
			}
			c.event("terminated")
			c.ok("disconnect", nil)

			data, err := os.ReadFile(envFile)
			if err != nil {
				t.Fatal(err)
			}
			has := strings.Contains("\n"+string(data), "\nDEBUGINFOD_URLS="+urls+"\n")
			if has != keep {
				t.Errorf("lldb's environment has DEBUGINFOD_URLS: %v, want %v", has, keep)
			}
			c.mu.Lock()
			out := c.output.String()
			c.mu.Unlock()
			// The program gets the variable either way, as under vex run.
			if !strings.Contains(out, "urls="+urls+" probe=inherited") {
				t.Errorf("the program's output %q lacks urls=%s and probe=inherited", out, urls)
			}
		})
	}
}

// Checks that a debugged program sees the environment it sees under
// vex run, with the launch's variables on top.
func TestDAPEnvMatchesRun(t *testing.T) {
	if _, err := exec.LookPath("lldb"); err != nil {
		dapSkip(t, "no lldb to debug with")
	}
	t.Setenv("VEX_PROBE", "from the editor")
	path := writeFile(t, "import \"vex:os\"\n\nfn main() {\n    for name in [\"HOME\", \"VEX_PROBE\", \"VEX_LAUNCH\"] {\n        println(\"{name}={os.env(name) ?? \"-\"}\")\n    }\n}\n")
	code, run, errOut := runCLI("run", path)
	if code != exitOK {
		t.Fatalf("vex run: %d %s", code, errOut)
	}
	if !strings.Contains(run, "VEX_PROBE=from the editor\n") || strings.Contains(run, "HOME=-") {
		t.Fatalf("vex run printed %q", run)
	}

	c := newDAPClient(t)
	c.ok("initialize", map[string]any{"adapterID": "vex"})
	launch := map[string]any{"program": path, "env": map[string]string{"VEX_LAUNCH": "from the launch"}}
	if r := c.request("launch", launch); r["success"] != true {
		dapSkip(t, "lldb can't debug here: %v", r["message"])
	}
	c.event("initialized")
	if r := c.request("configurationDone", nil); r["success"] != true {
		dapSkip(t, "lldb can't run the program here: %v", r["message"])
	}
	c.event("terminated")
	c.ok("disconnect", nil)
	c.mu.Lock()
	got := c.output.String()
	c.mu.Unlock()
	want := strings.Replace(run, "VEX_LAUNCH=-", "VEX_LAUNCH=from the launch", 1)
	if got != want {
		t.Errorf("under vex dap the program printed\n%s\nwant, as under vex run plus the launch's variable,\n%s", got, want)
	}
}

// Checks that the trace, meant to be shared, holds none of the editor's
// environment, while the program still gets it.
func TestDAPTraceKeepsTheEnvironmentOut(t *testing.T) {
	if _, err := exec.LookPath("lldb"); err != nil {
		dapSkip(t, "no lldb to debug with")
	}
	const secret = "vex-secret-4f1c9a"
	t.Setenv("VEX_SECRET", secret)
	path := writeFile(t, "import \"vex:os\"\n\nfn main() {\n    println(\"secret seen: {os.env(\"VEX_SECRET\") == \""+secret+"\"}\")\n}\n")
	traceFile := filepath.Join(t.TempDir(), "trace.log")
	f, err := os.Create(traceFile)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	c := dapClientFor(t, func(in io.Reader, out io.Writer) {
		dap.Serve(in, out, dap.Options{Build: buildForDebugger, Trace: f})
	})
	c.ok("initialize", map[string]any{"adapterID": "vex"})
	if r := c.request("launch", map[string]any{"program": path}); r["success"] != true {
		dapSkip(t, "lldb can't debug here: %v", r["message"])
	}
	c.event("initialized")
	if r := c.request("configurationDone", nil); r["success"] != true {
		dapSkip(t, "lldb can't run the program here: %v", r["message"])
	}
	c.event("terminated")
	c.ok("disconnect", nil)
	c.mu.Lock()
	out := c.output.String()
	c.mu.Unlock()
	if !strings.Contains(out, "secret seen: true") {
		t.Fatalf("the program didn't get VEX_SECRET: %q", out)
	}
	data, err := os.ReadFile(traceFile)
	if err != nil {
		t.Fatal(err)
	}
	trace := string(data)
	if !strings.Contains(trace, "variables, not logged") {
		t.Errorf("the trace doesn't show the launch command:\n%s", trace)
	}
	if strings.Contains(trace, secret) || strings.Contains(trace, "VEX_SECRET") {
		t.Errorf("the trace holds VEX_SECRET")
	}
	// Nor encoded, as in the commands lldb echoes.
	for _, run := range regexp.MustCompile(`[A-Za-z0-9+/]{24,}={0,2}`).FindAllString(trace, -1) {
		if b, err := base64.StdEncoding.DecodeString(run); err == nil && strings.Contains(string(b), secret) {
			t.Errorf("the trace holds VEX_SECRET in base64")
		}
	}
}

// lldb dies while starting the program, right after echoing the launch
// command, which holds the program's environment encoded; prints a line
// first, which the error must show.
const dyingLLDB = `#!/usr/bin/env python3
import base64, json, re, subprocess, sys, threading
lldb = subprocess.Popen([sys.argv[1]] + sys.argv[2:], stdin=subprocess.PIPE, stdout=subprocess.PIPE)
def pump():
    for line in lldb.stdout:
        sys.stdout.buffer.write(line)
        sys.stdout.flush()
threading.Thread(target=pump, daemon=True).start()
for line in sys.stdin:
    m = re.search(r'script vexdap\.run\(\d+, "([^"]*)"\)', line)
    if m and json.loads(base64.b64decode(m.group(1))).get("cmd") == "launch":
        sys.stdout.write("error: lldb gave up starting the program\n")
        sys.stdout.write("(lldb) " + line)
        sys.stdout.flush()
        lldb.kill()
        sys.exit(1)
    lldb.stdin.write(line.encode())
    lldb.stdin.flush()
`

// Checks that when lldb stops answering, the error the editor gets, made
// of lldb's last lines, holds none of the program's environment.
func TestDAPErrorKeepsTheEnvironmentOut(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the lldb wrapper is a Python script run by its #! line")
	}
	real, err := exec.LookPath("lldb")
	if err != nil {
		dapSkip(t, "no lldb to debug with")
	}
	if _, err := exec.LookPath("python3"); err != nil {
		dapSkip(t, "no python3 for the lldb wrapper")
	}
	const secret = "vex-secret-77d2e0"
	t.Setenv("VEX_SECRET", secret)
	dir := t.TempDir()
	wrapper := filepath.Join(dir, "lldb")
	script := strings.Replace(dyingLLDB, "[sys.argv[1]] + sys.argv[2:]", "["+strconv.Quote(real)+"] + sys.argv[1:]", 1)
	if err := os.WriteFile(wrapper, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VEX_LLDB", wrapper)
	path := writeFile(t, "fn main() {\n    println(\"hi\")\n}\n")
	c := newDAPClient(t)
	c.ok("initialize", map[string]any{"adapterID": "vex"})
	if r := c.request("launch", map[string]any{"program": path}); r["success"] != true {
		dapSkip(t, "lldb can't debug here: %v", r["message"])
	}
	c.event("initialized")
	r := c.request("configurationDone", nil)
	msg := fmt.Sprint(r["message"])
	if r["success"] == true || !strings.Contains(msg, "lldb gave up starting the program") {
		t.Fatalf("configurationDone = %v, want lldb's last lines as the error", r)
	}
	if strings.Contains(msg, secret) || strings.Contains(msg, "VEX_SECRET") {
		t.Errorf("the error holds VEX_SECRET: %s", msg)
	}
	for _, run := range regexp.MustCompile(`[A-Za-z0-9+/]{24,}={0,2}`).FindAllString(msg, -1) {
		if b, err := base64.StdEncoding.DecodeString(run); err == nil && strings.Contains(string(b), secret) {
			t.Errorf("the error holds VEX_SECRET in base64: %s", msg)
		}
	}
}
