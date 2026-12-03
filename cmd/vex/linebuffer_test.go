package main

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// A program reading another's output through a pipe gets each line as it
// is printed, while a regular file gets the whole output.
func TestStdoutLineBuffered(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "main.vx")
	// The program prints a line, then waits until a file appears, which
	// the test makes only after reading the line. input() would flush the
	// output itself, so it isn't used.
	gate := filepath.Join(dir, "gate")
	text := "import \"vex:fs\"\nimport \"vex:time\"\n\nasync fn main() {\n    print(\"start\", \"now\")\n    println()\n    while !fs.exists(\"" + filepath.ToSlash(gate) + "\") {\n        await time.sleep(20)\n    }\n    println(\"got it\")\n    print(\"no newline\")\n}\n"
	if err := os.WriteFile(src, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "lines")
	if code, _, errOut := runCLI("build", src, "-o", exe); code != exitOK {
		t.Fatalf("build: code %d, stderr %q", code, errOut)
	}
	exe += exeSuffix()

	cmd := exec.Command(exe)
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	lines := make(chan string)
	go func() {
		r := bufio.NewReader(out)
		for {
			l, err := r.ReadString('\n')
			if l != "" {
				lines <- l
			}
			if err != nil {
				close(lines)
				return
			}
		}
	}()
	next := func() string {
		select {
		case l := <-lines:
			return l
		case <-time.After(30 * time.Second):
			t.Fatal("no line arrived while the program waits for input")
		}
		return ""
	}
	if l := next(); l != "start now\n" {
		t.Fatalf("first line: %q", l)
	}
	if err := os.WriteFile(gate, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if l := next(); l != "got it\n" {
		t.Errorf("second line: %q", l)
	}
	if l := next(); l != "no newline" {
		t.Errorf("rest: %q", l)
	}
	if err := cmd.Wait(); err != nil {
		t.Errorf("wait: %v", err)
	}

	// Into a file, everything arrives by the end.
	f, err := os.Create(filepath.Join(dir, "out.txt"))
	if err != nil {
		t.Fatal(err)
	}
	cmd = exec.Command(exe)
	cmd.Stdout = f
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if b, _ := os.ReadFile(f.Name()); string(b) != "start now\ngot it\nno newline" {
		t.Errorf("file: %q", b)
	}
}
