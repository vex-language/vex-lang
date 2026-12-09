package tests

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/vex-language/vex-lang/compiler/cc"
)

// Checks that Bytes(count:) of 64 GB, more than most machines have, is
// either made at once, since its pages stay untouched until used, or
// stops with out of memory, rather than writing zeros over every page.
func TestHugeBytes(t *testing.T) {
	if _, err := cc.Command(); err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "huge.vx")
	src := "fn main() {\n    let b = Bytes(count: 1 << 36)\n    println(b.len, b[b.len - 1])\n}\n"
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	c, opts, err := compileProgram(path)
	if err != nil {
		t.Fatalf("compile errors:\n%v", err)
	}
	exe := filepath.Join(dir, "huge")
	if err := cc.CompileWith(c, exe, opts); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	start := time.Now()
	out, err := output(cmd)
	took := time.Since(start)
	switch {
	case err == nil && string(out) == "68719476736 0\n":
	case err != nil && stderr.String() == "error: out of memory\n":
	default:
		t.Errorf("got %v\n%s%s", err, out, stderr.String())
	}
	if took > 20*time.Second {
		t.Errorf("took %v", took)
	}
}
