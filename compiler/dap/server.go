package dap

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/vex-language/vex-lang/compiler/codegen"
	"github.com/vex-language/vex-lang/compiler/modules"
	"github.com/vex-language/vex-lang/compiler/panics"
)

// How [Serve] builds and debugs programs.
type Options struct {
	// Builds the program at [program], a source file or project folder,
	// with debug information into the folder [dir], writing compile errors
	// to [log]. Returns the executable and what the debugger needs to know
	// about its functions and variables.
	// With [tests], the program is built to run its tests.
	Build func(program, dir string, tests bool, log io.Writer) (exe string, info *codegen.DebugInfo, err error)

	// The lldb to run; by default $VEX_LLDB, then lldb on the PATH.
	LLDB string

	// Where to log every message between the editor, the adapter and lldb;
	// nil logs nothing.
	Trace io.Writer
}

// Runs the debug adapter, reading requests from [in] and writing responses
// and events to [out], until the editor disconnects or [in] ends.
func Serve(in io.Reader, out io.Writer, opts Options) error {
	trace := newTracer(opts.Trace)
	s := &session{opts: opts, trace: trace, w: &writer{w: out, trace: trace}, breakpoints: map[string][]int{}}
	defer s.shutdown()
	r := &reader{r: bufio.NewReader(in), trace: trace}
	for {
		m, err := r.read()
		if err == io.EOF {
			trace.log("vex", "the editor closed the connection")
			return nil
		}
		if err != nil {
			trace.log("vex", "can't read from the editor: "+err.Error())
			return err
		}
		if m.Type != "request" {
			continue
		}
		if s.handle(m) {
			return nil
		}
	}
}

// The state of one debugging session.
type session struct {
	opts  Options
	w     *writer
	trace *tracer

	// The temporary folder that holds the build and lldb's files.
	dir  string
	info *codegen.DebugInfo
	db   *lldb
	out  *outputTail

	launch      launchArgs
	breakpoints map[string][]int

	mu sync.Mutex

	// Whether the program runs, and so lldb can't be asked about it.
	running bool
	started bool
	exited  bool
	pid     int
	threads []thread

	// Set by a pause request until the program stops.
	pausing bool

	// Work waiting for the running program to stop, such as setting
	// breakpoints, and whether it was interrupted for it.
	pending     []func()
	interrupted bool

	// The frames and variables handed out since the program stopped.
	frames []frameRef
	refs   []varRef

	// Closed when the goroutine resuming the program finishes.
	resumed chan struct{}
}

// The arguments of a launch request.
type launchArgs struct {
	Program     string            `json:"program"`
	Args        []string          `json:"args"`
	Cwd         string            `json:"cwd"`
	Env         map[string]string `json:"env"`
	StopOnEntry bool              `json:"stopOnEntry"`

	// Debugs the program's tests instead of its main: the tests whose
	// names contain this text, or all of them when it is empty.
	Test *string `json:"test"`
}

// What lldb reports about the program after a command.
type status struct {
	State    string   `json:"state"`
	ExitCode int      `json:"exitCode"`
	Pid      int      `json:"pid"`
	Threads  []thread `json:"threads"`
	Stop     struct {
		Thread      int64  `json:"thread"`
		Reason      string `json:"reason"`
		Description string `json:"description"`
		Breakpoints []int  `json:"breakpoints"`
	} `json:"stop"`
}

type thread struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// Handles the request [m] and reports whether the session is over. A
// panic, which is a bug in vex, fails the request instead of ending the
// session.
func (s *session) handle(m *message) (over bool) {
	defer func() {
		if r := recover(); r != nil {
			w := panics.From(r)
			msg := w.Report(modules.Version())
			s.trace.log("vex", msg+"\n"+string(w.Stack))
			s.w.respond(m, nil, msg)
			over = false
		}
	}()
	switch m.Command {
	case "initialize":
		s.w.respond(m, map[string]any{
			"supportsConfigurationDoneRequest": true,
			"supportsTerminateRequest":         true,
			"supportsEvaluateForHovers":        true,
		}, "")
	case "launch":
		s.handleLaunch(m)
	case "attach":
		s.w.respond(m, nil, "attaching isn't supported; launch the program instead")
	case "setBreakpoints":
		s.handleSetBreakpoints(m)
	case "setExceptionBreakpoints":
		s.w.respond(m, map[string]any{"breakpoints": []any{}}, "")
	case "setFunctionBreakpoints":
		s.w.respond(m, map[string]any{"breakpoints": []any{}}, "")
	case "configurationDone":
		s.handleConfigurationDone(m)
	case "threads":
		s.handleThreads(m)
	case "stackTrace":
		s.handleStackTrace(m)
	case "scopes":
		s.handleScopes(m)
	case "variables":
		s.handleVariables(m)
	case "evaluate":
		s.handleEvaluate(m)
	case "continue":
		if s.resumeRequest(m, map[string]any{"cmd": "continue"}) {
			s.w.respond(m, map[string]any{"allThreadsContinued": true}, "")
		}
	case "next", "stepIn", "stepOut":
		var a struct {
			ThreadID int64 `json:"threadId"`
		}
		json.Unmarshal(m.Arguments, &a)
		kind := map[string]string{"next": "over", "stepIn": "in", "stepOut": "out"}[m.Command]
		if s.resumeRequest(m, map[string]any{"cmd": "step", "kind": kind, "thread": a.ThreadID}) {
			s.w.respond(m, nil, "")
		}
	case "pause":
		s.handlePause(m)
	case "terminate":
		s.terminate()
		s.w.respond(m, nil, "")
	case "disconnect":
		s.shutdown()
		s.w.respond(m, nil, "")
		return true
	default:
		s.w.respond(m, nil, fmt.Sprintf("%s isn't supported", m.Command))
	}
	return false
}

func (s *session) handleLaunch(m *message) {
	if s.db != nil {
		s.w.respond(m, nil, "the program was already launched")
		return
	}
	if err := json.Unmarshal(m.Arguments, &s.launch); err != nil {
		s.w.respond(m, nil, "bad launch arguments: "+err.Error())
		return
	}
	program := s.launch.Program
	if program == "" {
		s.w.respond(m, nil, "launch needs a program: a .vx file or a project folder")
		return
	}
	if !filepath.IsAbs(program) && s.launch.Cwd != "" {
		program = filepath.Join(s.launch.Cwd, program)
	}
	dir, err := os.MkdirTemp("", "vex-dap-")
	if err != nil {
		s.w.respond(m, nil, err.Error())
		return
	}
	s.dir = dir
	var log bytes.Buffer
	exe, info, err := s.opts.Build(program, dir, s.launch.Test != nil, &log)
	if log.Len() > 0 {
		s.output("stderr", log.String())
	}
	if err != nil {
		s.w.respond(m, nil, fmt.Sprintf("can't build %s: %v", program, err))
		return
	}
	s.info = info
	path, err := findLLDB(s.opts.LLDB)
	if err != nil {
		s.w.respond(m, nil, err.Error())
		return
	}
	db, err := startLLDB(path, dir, s.trace, s.crashed)
	if err != nil {
		s.w.respond(m, nil, err.Error())
		return
	}
	s.db = db
	if err := db.call(map[string]any{"cmd": "target", "program": exe}, nil); err != nil {
		s.w.respond(m, nil, err.Error())
		return
	}
	for path, lines := range s.breakpoints {
		s.setBreakpoints(path, lines)
	}
	s.w.respond(m, nil, "")
	s.w.event("initialized", nil)
}

// A breakpoint as lldb reports it.
type breakpoint struct {
	ID       int  `json:"id"`
	Verified bool `json:"verified"`
	Line     int  `json:"line"`
}

func (s *session) handleSetBreakpoints(m *message) {
	var a struct {
		Source struct {
			Path string `json:"path"`
		} `json:"source"`
		Breakpoints []struct {
			Line int `json:"line"`
		} `json:"breakpoints"`
		Lines []int `json:"lines"`
	}
	if err := json.Unmarshal(m.Arguments, &a); err != nil || a.Source.Path == "" {
		s.w.respond(m, nil, "setBreakpoints needs a source path")
		return
	}
	path := a.Source.Path
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	lines := a.Lines
	if a.Breakpoints != nil {
		lines = nil
		for _, b := range a.Breakpoints {
			lines = append(lines, b.Line)
		}
	}
	s.breakpoints[path] = lines
	result := make([]breakpoint, len(lines))
	for i, l := range lines {
		result[i] = breakpoint{Line: l}
	}
	if s.db != nil {
		done := make(chan []breakpoint, 1)
		s.whileStopped(func() { done <- s.setBreakpoints(path, lines) })
		select {
		case r := <-done:
			if r != nil {
				result = r
			}
		case <-time.After(10 * time.Second):
		}
	}
	out := make([]map[string]any, len(result))
	for i, b := range result {
		out[i] = map[string]any{"verified": b.Verified, "line": b.Line, "source": map[string]any{"path": path, "name": filepath.Base(path)}}
		if b.ID != 0 {
			out[i]["id"] = b.ID
		}
		if !b.Verified {
			out[i]["message"] = "no code at this line"
		}
	}
	s.w.respond(m, map[string]any{"breakpoints": out}, "")
}

// Sets the breakpoints of the file [path] at [lines] and returns them, or
// nil when lldb fails.
func (s *session) setBreakpoints(path string, lines []int) []breakpoint {
	if lines == nil {
		lines = []int{}
	}
	var out []breakpoint
	if err := s.db.call(map[string]any{"cmd": "breakpoints", "path": path, "lines": lines}, &out); err != nil {
		return nil
	}
	return out
}

// Runs [fn] while the program is stopped: now, or after interrupting the
// running program, which then goes on.
func (s *session) whileStopped(fn func()) {
	s.mu.Lock()
	if !s.running {
		s.mu.Unlock()
		fn()
		return
	}
	s.pending = append(s.pending, fn)
	first := !s.interrupted
	s.interrupted = true
	pid := s.pid
	s.mu.Unlock()
	if first {
		s.trace.log("vex", fmt.Sprintf("interrupting process %d to reach lldb", pid))
		if err := interrupt(pid); err != nil {
			s.trace.log("vex", err.Error())
		}
	}
}

func (s *session) handleConfigurationDone(m *message) {
	if s.db == nil {
		s.w.respond(m, nil, "launch the program first")
		return
	}
	if s.started {
		s.w.respond(m, nil, "")
		return
	}
	out, stdout, stderr, err := newOutputTail(s.dir, s)
	if err != nil {
		s.w.respond(m, nil, err.Error())
		return
	}
	s.out = out
	args, env := s.launch.Args, s.launch.Env
	if s.launch.Test != nil {
		// A test program takes the filter and the time limit, and runs
		// its tests in the process being debugged.
		args = []string{*s.launch.Test, "0"}
		env = map[string]string{"VEX_TEST_INLINE": "1"}
		for k, v := range s.launch.Env {
			env[k] = v
		}
	}
	// The program runs in the adapter's environment, as under `vex run`,
	// with the launch's variables on top; lldb's own is left out of it.
	req := map[string]any{"cmd": "launch", "args": args, "cwd": s.launch.Cwd, "env": programEnv(os.Environ(), env), "stdout": stdout, "stderr": stderr, "stopAtMain": s.launch.StopOnEntry}
	var st status
	if err := s.db.call(req, &st); err != nil {
		s.w.respond(m, nil, "can't start the program: "+err.Error())
		return
	}
	s.started = true
	s.w.respond(m, nil, "")
	s.w.event("process", map[string]any{"name": s.launch.Program, "systemProcessId": st.Pid, "isLocalProcess": true, "startMethod": "launch"})
	s.mu.Lock()
	s.pid = st.Pid
	s.threads = st.Threads
	s.mu.Unlock()
	if st.State == "exited" {
		s.finish(st.ExitCode)
		return
	}
	if s.launch.StopOnEntry {
		s.report(st)
		return
	}
	s.resume(map[string]any{"cmd": "continue"})
}

// Checks that the program can be resumed by the request [m], answering
// it when it can't, and resumes it with the lldb command [cmd].
func (s *session) resumeRequest(m *message, cmd map[string]any) bool {
	s.mu.Lock()
	ok := s.started && !s.running && !s.exited
	s.mu.Unlock()
	if !ok {
		s.w.respond(m, nil, "the program isn't stopped")
		return false
	}
	s.resume(cmd)
	return true
}

// Resumes the program with the lldb command [cmd] and reports where it
// stops next.
func (s *session) resume(cmd map[string]any) {
	s.mu.Lock()
	s.running = true
	s.frames, s.refs = nil, nil
	s.resumed = make(chan struct{})
	done := s.resumed
	s.mu.Unlock()
	panics.Go(func(w *panics.Worker) {
		s.crashed(w)
		close(done)
	}, func() {
		panics.Plant("dap-resume")
		s.follow(cmd)
		close(done)
	})
}

// Waits for the program resumed with the lldb command [cmd] to stop or
// end, and tells the editor.
func (s *session) follow(cmd map[string]any) {
	for {
		var st status
		err := s.db.call(cmd, &st)
		again := err == nil && st.State == "stopped"
		for {
			s.mu.Lock()
			work := s.pending
			s.pending = nil
			if len(work) == 0 {
				// A pause nobody asked for comes from interrupting
				// the program for the work just done.
				again = again && st.Stop.Reason == "pause" && !s.pausing
				s.interrupted = false
				s.running = again
				if !again && st.State == "stopped" {
					s.pausing = false
				}
				s.mu.Unlock()
				break
			}
			s.mu.Unlock()
			for _, fn := range work {
				fn()
			}
		}
		switch {
		case err != nil:
			s.output("stderr", "vex dap: "+err.Error()+"\n")
			s.finish(-1)
			return
		case st.State == "exited":
			s.finish(st.ExitCode)
			return
		case again:
			cmd = map[string]any{"cmd": "continue"}
			continue
		}
		s.report(st)
		return
	}
}

// Ends the session after a panic on one of its goroutines, which is a bug
// in vex: stops the program, shows the message and terminates.
func (s *session) crashed(w *panics.Worker) {
	msg := w.Report(modules.Version())
	s.trace.log("vex", msg+"\n"+string(w.Stack))
	s.mu.Lock()
	ended, pid := s.exited, s.pid
	s.exited, s.running, s.interrupted, s.pending = true, false, false, nil
	s.mu.Unlock()
	if !ended && pid > 0 {
		if p, err := os.FindProcess(pid); err == nil {
			p.Kill()
		}
	}
	s.output("stderr", "vex dap: "+msg+"\n")
	if !ended {
		s.w.event("terminated", nil)
	}
}

// Tells the editor where the program stopped.
func (s *session) report(st status) {
	s.mu.Lock()
	s.threads = st.Threads
	s.mu.Unlock()
	if s.out != nil {
		s.out.flush()
	}
	body := map[string]any{"reason": st.Stop.Reason, "threadId": st.Stop.Thread, "allThreadsStopped": true}
	if st.Stop.Description != "" {
		body["description"] = st.Stop.Description
	}
	if len(st.Stop.Breakpoints) > 0 {
		body["hitBreakpointIds"] = st.Stop.Breakpoints
	}
	s.w.event("stopped", body)
}

// Tells the editor that the program ended with [code].
func (s *session) finish(code int) {
	s.mu.Lock()
	if s.exited {
		s.mu.Unlock()
		return
	}
	s.exited = true
	s.running = false
	s.mu.Unlock()
	if s.out != nil {
		s.out.flush()
	}
	s.w.event("exited", map[string]any{"exitCode": code})
	s.w.event("terminated", nil)
}

func (s *session) handlePause(m *message) {
	s.mu.Lock()
	running, pid := s.running, s.pid
	if running {
		s.pausing = true
	}
	s.mu.Unlock()
	if running {
		s.trace.log("vex", fmt.Sprintf("interrupting process %d to pause it", pid))
		if err := interrupt(pid); err != nil {
			s.w.respond(m, nil, err.Error())
			return
		}
	}
	s.w.respond(m, nil, "")
}

func (s *session) handleThreads(m *message) {
	s.mu.Lock()
	threads := make([]map[string]any, len(s.threads))
	for i, t := range s.threads {
		name := t.Name
		if i == 0 {
			name = "main"
		}
		threads[i] = map[string]any{"id": t.ID, "name": name}
	}
	s.mu.Unlock()
	s.w.respond(m, map[string]any{"threads": threads}, "")
}

// Reports whether lldb can be asked about the program, answering the
// request [m] when it can't.
func (s *session) stopped(m *message) bool {
	s.mu.Lock()
	ok := s.started && !s.running && !s.exited
	s.mu.Unlock()
	if !ok {
		s.w.respond(m, nil, "the program isn't stopped")
	}
	return ok
}

// A frame of the stack, as lldb reports it.
type lldbFrame struct {
	Index    int    `json:"index"`
	Function string `json:"function"`
	File     string `json:"file"`
	Line     int    `json:"line"`
	Column   int    `json:"column"`
}

// A frame handed to the editor.
type frameRef struct {
	thread int64
	index  int
	line   int
	fn     *codegen.DebugFunc
}

func (s *session) handleStackTrace(m *message) {
	var a struct {
		ThreadID   int64 `json:"threadId"`
		StartFrame int   `json:"startFrame"`
		Levels     int   `json:"levels"`
	}
	json.Unmarshal(m.Arguments, &a)
	if !s.stopped(m) {
		return
	}
	var frames []lldbFrame
	if err := s.db.call(map[string]any{"cmd": "stack", "thread": a.ThreadID}, &frames); err != nil {
		s.w.respond(m, nil, err.Error())
		return
	}
	// Only Vex frames show, leaving out the runtime and the C entry
	// point, unless the thread has none.
	anyVex := false
	for _, f := range frames {
		anyVex = anyVex || strings.HasSuffix(f.File, ".vx")
	}
	var out []map[string]any
	for _, f := range frames {
		vex := strings.HasSuffix(f.File, ".vx")
		if !vex && anyVex {
			continue
		}
		ref := frameRef{thread: a.ThreadID, index: f.Index, line: f.Line}
		name := f.Function
		if fn := s.info.Funcs[f.Function]; fn != nil && vex {
			ref.fn = fn
			if fn.Name != "" {
				name = fn.Name
			}
		} else if strings.HasPrefix(name, "fn_") {
			name = strings.TrimPrefix(name, "fn_")
		}
		s.mu.Lock()
		s.frames = append(s.frames, ref)
		id := len(s.frames)
		s.mu.Unlock()
		frame := map[string]any{"id": id, "name": name, "line": f.Line, "column": max(f.Column, 1)}
		if f.File != "" {
			frame["source"] = map[string]any{"name": filepath.Base(f.File), "path": f.File}
		} else {
			frame["line"], frame["column"] = 0, 0
		}
		if !vex {
			frame["presentationHint"] = "subtle"
		}
		out = append(out, frame)
	}
	total := len(out)
	start := min(a.StartFrame, total)
	end := total
	if a.Levels > 0 {
		end = min(start+a.Levels, total)
	}
	s.w.respond(m, map[string]any{"stackFrames": out[start:end], "totalFrames": total}, "")
}

// Returns the frame the editor knows as [id].
func (s *session) frame(id int) (frameRef, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if id < 1 || id > len(s.frames) {
		return frameRef{}, false
	}
	return s.frames[id-1], true
}

func (s *session) handleScopes(m *message) {
	var a struct {
		FrameID int `json:"frameId"`
	}
	json.Unmarshal(m.Arguments, &a)
	f, ok := s.frame(a.FrameID)
	if !ok {
		s.w.respond(m, nil, "unknown frame")
		return
	}
	ref := s.addRef(varRef{frame: f, scope: true})
	s.w.respond(m, map[string]any{"scopes": []any{
		map[string]any{"name": "Locals", "presentationHint": "locals", "variablesReference": ref, "expensive": false},
	}}, "")
}

func (s *session) handleVariables(m *message) {
	var a struct {
		Ref int `json:"variablesReference"`
	}
	json.Unmarshal(m.Arguments, &a)
	if !s.stopped(m) {
		return
	}
	s.mu.Lock()
	var ref varRef
	ok := a.Ref >= 1 && a.Ref <= len(s.refs)
	if ok {
		ref = s.refs[a.Ref-1]
	}
	s.mu.Unlock()
	if !ok {
		s.w.respond(m, nil, "unknown variables reference")
		return
	}
	vars := s.children(ref)
	if vars == nil {
		vars = []variable{}
	}
	s.w.respond(m, map[string]any{"variables": vars}, "")
}

func (s *session) handleEvaluate(m *message) {
	var a struct {
		Expression string `json:"expression"`
		FrameID    int    `json:"frameId"`
		Context    string `json:"context"`
	}
	json.Unmarshal(m.Arguments, &a)
	if !s.stopped(m) {
		return
	}
	f, ok := s.frame(a.FrameID)
	if !ok {
		s.w.respond(m, nil, "evaluating needs a stopped frame")
		return
	}
	v, err := s.evaluate(f, strings.TrimSpace(a.Expression))
	if err != nil {
		s.w.respond(m, nil, err.Error())
		return
	}
	s.w.respond(m, map[string]any{"result": v.Value, "type": v.Type, "variablesReference": v.Ref}, "")
}

// Stops the program, which then reports that it ended.
func (s *session) terminate() {
	s.mu.Lock()
	running, started, exited, pid := s.running, s.started, s.exited, s.pid
	s.mu.Unlock()
	switch {
	case !started || exited || s.db == nil:
	case running:
		if p, err := os.FindProcess(pid); err == nil {
			p.Kill()
		}
	default:
		var st status
		s.db.call(map[string]any{"cmd": "kill"}, &st)
		s.finish(st.ExitCode)
	}
}

// Ends the session: stops the program and lldb and removes the build.
func (s *session) shutdown() {
	s.terminate()
	s.mu.Lock()
	resumed := s.resumed
	s.mu.Unlock()
	if resumed != nil {
		select {
		case <-resumed:
		case <-time.After(5 * time.Second):
		}
	}
	if s.out != nil {
		s.out.stop()
		s.out = nil
	}
	if s.db != nil {
		s.db.close()
		s.db = nil
	}
	if s.dir != "" {
		os.RemoveAll(s.dir)
		s.dir = ""
	}
}

// Sends the text [text] to the editor as output of [category]: stdout,
// stderr or console.
func (s *session) output(category, text string) {
	s.w.event("output", map[string]any{"category": category, "output": text})
}
