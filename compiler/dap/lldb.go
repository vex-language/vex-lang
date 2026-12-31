package dap

import (
	"bufio"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/vex-language/vex-lang/compiler/panics"
)

// The commands lldb runs for the adapter, loaded into its script
// interpreter as the module `vexdap`.
//
//go:embed lldb_helper.py
var helperScript string

// A running lldb, driven through the commands of [helperScript].
type lldb struct {
	cmd   *exec.Cmd
	stdin io.WriteCloser
	trace *tracer

	// Serializes the commands: lldb runs one at a time.
	mu sync.Mutex

	pendingMu sync.Mutex
	pending   map[int]chan reply
	nextID    int

	// Closed when lldb's output ends.
	done chan struct{}

	// The last lines lldb wrote that weren't replies, for error messages.
	tailMu sync.Mutex
	tail   []string
}

// The variable that names the debuginfod servers debuggers download
// debug information from.
const debuginfodVar = "DEBUGINFOD_URLS"

// Returns the text the trace shows for the lldb command [req], encoded as
// [data]: the program's environment, the adapter's own variables among
// them, is left out, since the trace is meant to be shared. The launch's
// own variables are in the trace as the editor sent them.
func traceText(req map[string]any, data []byte) string {
	env, ok := req["env"].([]string)
	if !ok {
		return string(data)
	}
	shown := make(map[string]any, len(req))
	for k, v := range req {
		shown[k] = v
	}
	shown["env"] = fmt.Sprintf("(%d variables, not logged)", len(env))
	text, err := json.Marshal(shown)
	if err != nil {
		return "(not logged)"
	}
	return string(text)
}

// Returns the environment of a debugged program: [environ] with the
// variables of [launch] on top, replacing those of the same name.
func programEnv(environ []string, launch map[string]string) []string {
	env := make([]string, 0, len(environ)+len(launch))
	for _, kv := range environ {
		name, _, _ := strings.Cut(kv, "=")
		// Windows lists each drive's folder as "=C:=C:\dir", a name lldb
		// can't set.
		if name == "" {
			continue
		}
		if _, ok := lookupName(launch, name); !ok {
			env = append(env, kv)
		}
	}
	names := make([]string, 0, len(launch))
	for k := range launch {
		names = append(names, k)
	}
	slices.Sort(names)
	for _, k := range names {
		env = append(env, k+"="+launch[k])
	}
	return env
}

// Finds the variable [name] in [vars], ignoring case on Windows, where
// variable names are.
func lookupName(vars map[string]string, name string) (string, bool) {
	if v, ok := vars[name]; ok {
		return v, true
	}
	if runtime.GOOS == "windows" {
		for k, v := range vars {
			if strings.EqualFold(k, name) {
				return v, true
			}
		}
	}
	return "", false
}

// Returns [environ] without [debuginfodVar], and the value it had, unless
// [keep] is set. lldb asks those servers about every library a program
// loads, which adds seconds to each launch and more when one is slow;
// Ubuntu sets the variable in every login shell.
func lldbEnv(environ []string, keep bool) (env []string, removed string) {
	if keep {
		return environ, ""
	}
	for _, kv := range environ {
		name, value, _ := strings.Cut(kv, "=")
		if name == debuginfodVar || runtime.GOOS == "windows" && strings.EqualFold(name, debuginfodVar) {
			if value != "" {
				removed = value
			}
			continue
		}
		env = append(env, kv)
	}
	return env, removed
}

// The result of one command.
type reply struct {
	OK    bool            `json:"ok"`
	Body  json.RawMessage `json:"body"`
	Error string          `json:"error"`
}

// Returns the lldb to run: [path] when set, then $VEX_LLDB, then lldb on
// the PATH, or an error saying how to get one.
func findLLDB(path string) (string, error) {
	if path == "" {
		path = os.Getenv("VEX_LLDB")
	}
	if path != "" {
		return path, nil
	}
	if p, err := exec.LookPath("lldb"); err == nil {
		return p, nil
	}
	return "", errors.New("lldb wasn't found; install it (Xcode's command line tools on macOS, the lldb package on Linux, LLVM-MinGW on Windows) or set VEX_LLDB")
}

// Starts lldb at [path] and loads the adapter's commands, writing the
// script into the folder [dir] and logging the traffic to [trace].
func startLLDB(path, dir string, trace *tracer, crashed func(*panics.Worker)) (*lldb, error) {
	script := filepath.Join(dir, "vexdap.py")
	if err := os.WriteFile(script, []byte(helperScript), 0o644); err != nil {
		return nil, err
	}
	cmd := exec.Command(path, "--no-lldbinit", "--no-use-colors")
	cmd.Dir = dir
	keep := os.Getenv("VEX_DAP_DEBUGINFOD") == "1"
	env, removed := lldbEnv(os.Environ(), keep)
	cmd.Env = env
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("can't start lldb: %v", err)
	}
	trace.log("vex", fmt.Sprintf("started %s, process %d", path, cmd.Process.Pid))
	switch {
	case keep:
		trace.log("vex", "debuginfod: on (VEX_DAP_DEBUGINFOD=1)")
	case removed != "":
		trace.log("vex", "debuginfod: off for lldb, "+debuginfodVar+" left out (VEX_DAP_DEBUGINFOD=1 keeps it); the program still gets it")
	default:
		trace.log("vex", "debuginfod: off, "+debuginfodVar+" isn't set")
	}
	l := &lldb{cmd: cmd, stdin: stdin, trace: trace, pending: map[int]chan reply{}, done: make(chan struct{})}
	panics.Go(func(w *panics.Worker) {
		// Nothing drains lldb's output now, so it can't end by itself.
		cmd.Process.Kill()
		crashed(w)
		close(l.done)
	}, func() {
		panics.Plant("dap-lldb")
		l.readReplies(stdout)
	})
	fmt.Fprintf(stdin, "command script import %s\n", strconv.Quote(filepath.ToSlash(script)))
	if _, err := l.callTimeout(30*time.Second, map[string]any{"cmd": "ping"}); err != nil {
		l.close()
		return nil, fmt.Errorf("lldb can't run the adapter's Python commands; it needs to be built with Python: %v", err)
	}
	return l, nil
}

// Reads lldb's output, handing each reply to the command waiting for it.
func (l *lldb) readReplies(r io.Reader) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 64*1024*1024)
	for sc.Scan() {
		line := sc.Text()
		i := strings.Index(line, "\x1evexdap ")
		if i < 0 {
			// lldb echoes the commands, which are logged decoded and
			// redacted, and hold the program's environment encoded, so
			// they go neither into the trace nor into error messages.
			if strings.Contains(line, "script vexdap.run(") {
				continue
			}
			l.trace.log("lldb output", line)
			l.tailMu.Lock()
			l.tail = append(l.tail, line)
			if len(l.tail) > 20 {
				l.tail = l.tail[1:]
			}
			l.tailMu.Unlock()
			continue
		}
		idText, body, _ := strings.Cut(line[i+len("\x1evexdap "):], " ")
		id, err := strconv.Atoi(idText)
		if err != nil {
			continue
		}
		l.trace.log("lldb->vex", idText+" "+body)
		var rep reply
		if err := json.Unmarshal([]byte(body), &rep); err != nil {
			rep = reply{Error: "bad reply from lldb: " + err.Error()}
		}
		l.pendingMu.Lock()
		ch := l.pending[id]
		delete(l.pending, id)
		l.pendingMu.Unlock()
		if ch != nil {
			ch <- rep
		}
	}
	if err := sc.Err(); err != nil {
		l.trace.log("vex", "can't read from lldb: "+err.Error())
	}
	l.trace.log("vex", "lldb's output ended")
	close(l.done)
}

// Returns the lines lldb wrote last, outside replies.
func (l *lldb) lastOutput() string {
	l.tailMu.Lock()
	defer l.tailMu.Unlock()
	return strings.TrimSpace(strings.Join(l.tail, "\n"))
}

// Runs the command [req] and stores its result in [out], unless out is
// nil. It waits as long as the command runs, such as while the program
// runs after a `continue`.
func (l *lldb) call(req map[string]any, out any) error {
	body, err := l.callTimeout(0, req)
	if err != nil || out == nil {
		return err
	}
	return json.Unmarshal(body, out)
}

func (l *lldb) callTimeout(timeout time.Duration, req map[string]any) (json.RawMessage, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	data, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	ch := make(chan reply, 1)
	l.pendingMu.Lock()
	l.nextID++
	id := l.nextID
	l.pending[id] = ch
	l.pendingMu.Unlock()
	l.trace.log("vex->lldb", strconv.Itoa(id)+" "+traceText(req, data))
	if _, err := fmt.Fprintf(l.stdin, "script vexdap.run(%d, \"%s\")\n", id, base64.StdEncoding.EncodeToString(data)); err != nil {
		return nil, fmt.Errorf("lldb stopped: %v", err)
	}
	var expire <-chan time.Time
	if timeout > 0 {
		t := time.NewTimer(timeout)
		defer t.Stop()
		expire = t.C
	}
	select {
	case rep := <-ch:
		if !rep.OK {
			return nil, errors.New(rep.Error)
		}
		return rep.Body, nil
	case <-l.done:
		return nil, l.exitError()
	case <-expire:
		l.trace.log("vex", "lldb didn't answer command "+strconv.Itoa(id)+" within "+timeout.String())
		return nil, l.exitError()
	}
}

// Returns an error with what lldb wrote last before it stopped answering.
func (l *lldb) exitError() error {
	if out := l.lastOutput(); out != "" {
		return errors.New(out)
	}
	return errors.New("lldb stopped answering")
}

// Stops lldb.
func (l *lldb) close() {
	l.stdin.Close()
	select {
	case <-l.done:
	case <-time.After(2 * time.Second):
		l.cmd.Process.Kill()
	}
	l.cmd.Wait()
}
