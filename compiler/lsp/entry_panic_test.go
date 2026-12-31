package lsp

import (
	"os"
	"strings"
	"testing"

	"github.com/vex-language/vex-lang/compiler/panics"
)

// A panic inside the compiler reaches the editor as an internal error
// with where to report it and never a Go stack dump, both while checking
// and while answering a request.
func TestCompilerPanicIsInternalError(t *testing.T) {
	tmp := t.TempDir()
	for _, v := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(v, tmp)
	}
	defer panics.SetPlanted(func(name string) {
		if name == "parse" {
			panic("planted")
		}
	})()
	text := "fn main() {}\n"
	dir := writeFiles(t, map[string]string{"main.vx": text})
	c := start(t)
	uri := c.open(dir+string(os.PathSeparator)+"main.vx", text)

	check := func(what, msg string) {
		t.Helper()
		if !strings.Contains(msg, "internal error") || !strings.Contains(msg, "planted") || !strings.Contains(msg, panics.IssuesURL) || strings.Contains(msg, "goroutine ") {
			t.Errorf("%s: %q", what, msg)
		}
	}
	diags := c.diagnostics(uri)
	if len(diags) != 1 {
		t.Fatalf("diagnostics %v", diags)
	}
	check("checking", diags[0].Message)

	_, err := c.call("textDocument/formatting", map[string]any{
		"textDocument": map[string]any{"uri": uri},
		"options":      map[string]any{"tabSize": 4, "insertSpaces": true},
	})
	if err == nil {
		t.Fatal("formatting succeeded")
	}
	check("formatting", err.Message)
}
