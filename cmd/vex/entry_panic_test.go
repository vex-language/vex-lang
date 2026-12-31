package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vex-language/vex-lang/compiler/panics"
)

// A panic inside the compiler, under each command that runs it, prints an
// internal error with where to report it and never a Go stack dump.
func TestCompilerPanicIsInternalError(t *testing.T) {
	tmp := t.TempDir()
	for _, v := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(v, tmp)
	}
	dir := t.TempDir()
	t.Setenv("VEX_BUILD_CACHE", filepath.Join(dir, "cache"))
	file := filepath.Join(dir, "main_test.vx")
	if err := os.WriteFile(file, []byte("fn main() {}\n\ntest \"nothing\" {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	defer panics.SetPlanted(func(name string) {
		if name == "parse" {
			panic("planted")
		}
	})()
	for _, command := range []string{"build", "check", "run", "test", "fmt"} {
		var stdout, stderr bytes.Buffer
		code := run([]string{command, file}, &stdout, &stderr)
		msg := stderr.String()
		if code != exitInternal || !strings.HasPrefix(msg, "vex: internal error: planted\n") || !strings.Contains(msg, issuesURL) {
			t.Errorf("%s: exit code %d, stderr %q", command, code, msg)
		}
		if strings.Contains(msg+stdout.String(), "goroutine ") {
			t.Errorf("%s: a Go stack reached the terminal: %s%s", command, stdout.String(), msg)
		}
	}
}
