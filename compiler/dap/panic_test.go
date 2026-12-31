package dap

import (
	"bufio"
	"io"
	"net/textproto"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/vex-language/vex-lang/compiler/codegen"
	"github.com/vex-language/vex-lang/compiler/panics"
)

// A panic on one of the adapter's goroutines, which is a bug in vex, is
// shown in the editor's output, saved in a crash report, and terminates
// the session.
func TestReaderPanics(t *testing.T) {
	tmp := t.TempDir()
	for _, v := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(v, tmp)
	}
	for _, c := range []struct {
		name string
		// Starts the goroutine and waits for what waits for it.
		start func(t *testing.T, s *session)
	}{
		{"dap-lldb", func(t *testing.T, s *session) {
			// Any program does for lldb, as its output is never read.
			path, err := exec.LookPath("go")
			if err != nil {
				t.Skip(err)
			}
			if _, err := startLLDB(path, t.TempDir(), s.trace, s.crashed); err == nil {
				t.Error("started without a reader")
			}
		}},
		{"dap-output", func(t *testing.T, s *session) {
			tail, _, _, err := newOutputTail(t.TempDir(), s)
			if err != nil {
				t.Fatal(err)
			}
			tail.stop()
		}},
		{"dap-resume", func(t *testing.T, s *session) {
			s.resume(map[string]any{"cmd": "continue"})
			<-s.resumed
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			defer panics.SetPlanted(func(name string) {
				if name == c.name {
					panic("planted")
				}
			})()

			outR, out := io.Pipe()
			s := &session{trace: newTracer(nil), w: &writer{w: out, trace: newTracer(nil)}}
			events := make(chan string, 8)
			go func() {
				r := bufio.NewReader(outR)
				for {
					header, err := textproto.NewReader(r).ReadMIMEHeader()
					if err != nil {
						close(events)
						return
					}
					n, _ := strconv.Atoi(header.Get("Content-Length"))
					body := make([]byte, n)
					io.ReadFull(r, body)
					events <- string(body)
				}
			}()
			done := make(chan struct{})
			go func() {
				defer close(done)
				c.start(t, s)
			}()

			next := func() string {
				select {
				case e := <-events:
					return e
				case <-time.After(10 * time.Second):
					t.Fatal("no event")
					return ""
				}
			}
			output, terminated := next(), next()
			if !strings.Contains(output, `"event":"output"`) || !strings.Contains(output, "vex dap: internal error: planted") || strings.Contains(output, "goroutine ") {
				t.Errorf("output event %s", output)
			}
			if !strings.Contains(terminated, `"event":"terminated"`) {
				t.Errorf("terminated event %s", terminated)
			}
			<-done
			out.Close()

			_, path, _ := strings.Cut(output, "with the file ")
			path, _, _ = strings.Cut(path, `\n`)
			path = strings.ReplaceAll(path, `\\`, `\`)
			report, err := os.ReadFile(path)
			if err != nil || !strings.Contains(string(report), "panic: planted") {
				t.Errorf("crash report %q: %v\n%s", path, err, report)
			}
			os.Remove(path)
		})
	}
}

// A panic while answering a request, such as inside the compiler, fails
// it with an internal error and where to report it.
func TestRequestPanic(t *testing.T) {
	tmp := t.TempDir()
	for _, v := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(v, tmp)
	}
	var out strings.Builder
	s := &session{trace: newTracer(nil), w: &writer{w: &out, trace: newTracer(nil)}, opts: Options{
		Build: func(string, string, bool, io.Writer) (string, *codegen.DebugInfo, error) { panic("planted") },
	}}
	defer s.shutdown()
	s.handle(&message{Command: "launch", Arguments: []byte(`{"program":"main.vx"}`)})
	msg := out.String()
	if !strings.Contains(msg, "internal error: planted") || !strings.Contains(msg, panics.IssuesURL) || !strings.Contains(msg, "vex-crash-") || strings.Contains(msg, "goroutine ") {
		t.Errorf("response %s", msg)
	}
}
