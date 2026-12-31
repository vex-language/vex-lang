package lsp

import (
	"bufio"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/vex-language/vex-lang/compiler/panics"
)

// A panic while reading from the editor, which is a bug in vex, is shown
// in the editor and saved in a crash report, and ends the server.
func TestReaderPanic(t *testing.T) {
	tmp := t.TempDir()
	for _, v := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(v, tmp)
	}
	defer panics.SetPlanted(func(name string) {
		if name == "lsp-reader" {
			panic("planted")
		}
	})()

	in, inW := io.Pipe()
	defer inW.Close()
	outR, out := io.Pipe()
	done := make(chan error, 1)
	go func() {
		done <- Serve(in, out, Options{Version: "1.2.3"})
		out.Close()
	}()

	r := &reader{r: bufio.NewReader(outR)}
	var shown []string
	for {
		m, err := r.read()
		if err != nil {
			break
		}
		shown = append(shown, m.Method+" "+string(m.Params))
	}
	err := <-done
	if err == nil || !strings.Contains(err.Error(), "internal error: planted") {
		t.Fatalf("Serve returned %v", err)
	}
	if len(shown) != 2 || !strings.HasPrefix(shown[0], "window/showMessage") || !strings.HasPrefix(shown[1], "window/logMessage") {
		t.Fatalf("the editor got %q", shown)
	}
	for _, s := range append(shown, err.Error()) {
		if strings.Contains(s, "goroutine ") || !strings.Contains(s, panics.IssuesURL) {
			t.Errorf("message %q", s)
		}
	}
	_, path, _ := strings.Cut(err.Error(), "with the file ")
	report, rerr := os.ReadFile(path)
	if rerr != nil || !strings.Contains(string(report), "panic: planted") || !strings.Contains(string(report), "goroutine ") {
		t.Errorf("crash report %q: %v\n%s", path, rerr, report)
	}
	os.Remove(path)
}
