package main

import (
	"bytes"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/vex-language/vex-lang/compiler/panics"
)

// A panic in a command, which is a bug in vex, prints an internal error
// with where to report it and exits with exitInternal; the Go stack goes
// to a file the message names, never to the terminal.
func TestPanicIsInternalError(t *testing.T) {
	tmp := t.TempDir()
	for _, v := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(v, tmp)
	}
	saved := commands
	t.Cleanup(func() { commands = saved })
	var nilMap map[string]*struct{ n int }
	commands = append(slices.Clone(commands),
		command{name: "boom", run: func([]string, io.Writer, io.Writer) int { panic("boom") }},
		command{name: "nilboom", run: func([]string, io.Writer, io.Writer) int { return nilMap["x"].n }},
		command{name: "workerboom", run: func([]string, io.Writer, io.Writer) int { return workerPanics() }},
	)
	for _, c := range []struct{ name, want string }{
		{"boom", "vex: internal error: boom\n"},
		{"nilboom", "vex: internal error: runtime error: invalid memory address or nil pointer dereference\n"},
		{"workerboom", "vex: internal error: worker boom\n"},
	} {
		var out, errOut bytes.Buffer
		code := run([]string{c.name}, &out, &errOut)
		msg := errOut.String()
		if code != exitInternal {
			t.Errorf("%s: exit code %d, want %d", c.name, code, exitInternal)
		}
		if !strings.HasPrefix(msg, c.want) || !strings.Contains(msg, "This is a bug in vex") || !strings.Contains(msg, issuesURL) {
			t.Errorf("%s: stderr %q", c.name, msg)
		}
		if strings.Contains(msg, "goroutine ") || strings.Contains(msg, ".go:") {
			t.Errorf("%s: the Go stack reached stderr: %q", c.name, msg)
		}
		m := regexp.MustCompile(`the file (\S+vex-crash-\S+\.txt)\.`).FindStringSubmatch(msg)
		if m == nil {
			t.Fatalf("%s: no crash file named in %q", c.name, msg)
		}
		data, err := os.ReadFile(m[1])
		if err != nil || !strings.Contains(string(data), "panic: ") || !strings.Contains(string(data), "goroutine ") {
			t.Errorf("%s: crash file %q, %v", c.name, data, err)
		}
		if c.name == "workerboom" && !strings.Contains(string(data), "cmd/vex.workerPanic(") {
			t.Errorf("%s: the crash file doesn't have the worker's stack: %q", c.name, data)
		}
	}
}

// Panics in a worker goroutine, carried to the caller as the compilers'
// workers carry theirs.
func workerPanics() int {
	caught := make([]*panics.Worker, 1)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer panics.Catch(&caught[0])
		workerPanic()
	}()
	wg.Wait()
	panics.Rethrow(caught)
	return exitOK
}

func workerPanic() { panic("worker boom") }
