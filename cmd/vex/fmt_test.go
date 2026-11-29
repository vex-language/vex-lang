package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vex-language/vex-lang/compiler/format"
)

const (
	messy = "fn main(){\n  println( 1+2 )\n}\n"
	tidy  = "fn main() {\n    println(1 + 2)\n}\n"
)

func TestFmtRewritesFiles(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "lib")
	hidden := filepath.Join(dir, ".cache")
	for _, d := range []string{sub, hidden} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	files := map[string]string{
		filepath.Join(dir, "main.vx"):    messy,
		filepath.Join(sub, "lib.vx"):     messy,
		filepath.Join(dir, "done.vx"):    tidy,
		filepath.Join(hidden, "skip.vx"): messy,
		filepath.Join(dir, "notes.txt"):  messy,
	}
	for path, src := range files {
		if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	code, out, errOut := runCLI("fmt", "--check", dir)
	want := filepath.Join(sub, "lib.vx") + "\n" + filepath.Join(dir, "main.vx") + "\n"
	if code != exitError || out != want || errOut != "" {
		t.Errorf("fmt --check: code %d, stdout %q, stderr %q; want the two messy files", code, out, errOut)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "main.vx")); string(got) != messy {
		t.Errorf("fmt --check changed a file")
	}

	code, out, errOut = runCLI("fmt", dir)
	if code != exitOK || out != "" || errOut != "" {
		t.Errorf("fmt: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	for path, src := range files {
		want := src
		if src == messy && strings.HasSuffix(path, ".vx") && !strings.Contains(path, ".cache") {
			want = tidy
		}
		if got, _ := os.ReadFile(path); string(got) != want {
			t.Errorf("%s: got %q, want %q", path, got, want)
		}
	}

	if code, out, _ := runCLI("fmt", "--check", filepath.Join(dir, "main.vx")); code != exitOK || out != "" {
		t.Errorf("fmt --check after fmt: code %d, stdout %q", code, out)
	}
}

func TestFmtStdin(t *testing.T) {
	stdin = strings.NewReader(messy)
	defer func() { stdin = os.Stdin }()
	code, out, errOut := runCLI("fmt", "-")
	if code != exitOK || out != tidy || errOut != "" {
		t.Errorf("fmt -: code %d, stdout %q, stderr %q", code, out, errOut)
	}
}

func TestFmtSyntaxError(t *testing.T) {
	path := writeFile(t, "fn main( {\n")
	code, _, errOut := runCLI("fmt", path)
	if code != exitError || !strings.Contains(errOut, "error:") {
		t.Errorf("fmt: code %d, stderr %q", code, errOut)
	}
	if got, _ := os.ReadFile(path); string(got) != "fn main( {\n" {
		t.Errorf("fmt changed a file with errors: %q", got)
	}
}

func TestFmtHelp(t *testing.T) {
	code, out, _ := runCLI("help", "fmt")
	if code != exitOK || !strings.HasPrefix(out, "Usage: vex fmt") || !strings.Contains(out, "--check") {
		t.Errorf("help fmt: code %d, output %q", code, out)
	}
}

func TestNewTemplatesFormatted(t *testing.T) {
	for _, lib := range []bool{false, true} {
		for _, f := range projectFiles("hello", lib) {
			if !strings.HasSuffix(f.name, ".vx") {
				continue
			}
			if out, err := format.Source([]byte(f.text)); err != nil || string(out) != f.text {
				t.Errorf("template %s (lib %v) isn't formatted: %v\n%s", f.name, lib, err, out)
			}
		}
	}
}
