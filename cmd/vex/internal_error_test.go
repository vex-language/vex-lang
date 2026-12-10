package main

import (
	"bytes"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// A panic in a command, which is a bug in vex, prints an internal error
// with where to report it and exits with exitInternal; the Go stack goes
// to a file the message names, never to the terminal.
func TestPanicIsInternalError(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	saved := commands
	t.Cleanup(func() { commands = saved })
	var nilMap map[string]*struct{ n int }
	commands = append(slices.Clone(commands),
		command{name: "boom", run: func([]string, io.Writer, io.Writer) int { panic("boom") }},
		command{name: "nilboom", run: func([]string, io.Writer, io.Writer) int { return nilMap["x"].n }},
	)
	for _, c := range []struct{ name, want string }{
		{"boom", "vex: internal error: boom\n"},
		{"nilboom", "vex: internal error: runtime error: invalid memory address or nil pointer dereference\n"},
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
	}
}
