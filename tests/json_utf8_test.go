package tests

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/vex-language/vex-lang/compiler/cc"
)

// Checks that JSON text holding bytes that aren't UTF-8 in a string fails
// to decode, and that encoding a string that holds them, such as one read
// from a file, writes U+FFFD in their place. The bytes come from files
// rather than the environment, whose strings are UTF-16 on Windows and so
// can't hold them.
func TestJSONInvalidUTF8(t *testing.T) {
	if _, err := cc.Command(); err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "utf8.vx")
	src := `import "vex:fs"
import "vex:json"
import "vex:os"

fn main() throws {
    let dir = os.env("UTF8_DIR") ?? "."
    for name in ["BAD_FF", "BAD_SURROGATE", "BAD_TRUNCATED", "GOOD"] {
        let raw = try fs.read(dir + "/" + name)
        let text = "[\"{raw}\"]"
        let typed = try? json.decode<[string]>(text)
        let parsed = try? json.parse(text)
        println(name, typed == nil, parsed == nil)
        try json.decode<[string]>(text) catch e {
            println(" ", e)
        }
        let written = json.encode(raw)
        println(" ", written, (try? json.decode<string>(written)) != nil)
    }
}
`
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	c, opts, err := compileProgram(path)
	if err != nil {
		t.Fatalf("compile errors:\n%v", err)
	}
	exe := filepath.Join(dir, "utf8")
	if err := cc.CompileWith(c, exe, opts); err != nil {
		t.Fatal(err)
	}
	inputs := map[string]string{
		"BAD_FF":        "a\xff\xfeb",
		"BAD_SURROGATE": "x\xed\xa0\x80y",
		"BAD_TRUNCATED": "\xe2\x82",
		"GOOD":          "hé€\U0001F600",
	}
	for name, text := range inputs {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command(exe)
	cmd.Env = append(os.Environ(), "UTF8_DIR="+dir)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := output(cmd)
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr.String())
	}
	want := "BAD_FF true true\n" +
		"  invalid JSON at line 1, column 4: invalid UTF-8 in a string\n" +
		"  \"a��b\" true\n" +
		"BAD_SURROGATE true true\n" +
		"  invalid JSON at line 1, column 4: invalid UTF-8 in a string\n" +
		"  \"x���y\" true\n" +
		"BAD_TRUNCATED true true\n" +
		"  invalid JSON at line 1, column 3: invalid UTF-8 in a string\n" +
		"  \"��\" true\n" +
		"GOOD false false\n" +
		"  \"hé€\U0001F600\" true\n"
	if string(out) != want {
		reportDiff(t, "output differs", out, []byte(want), stderr.Bytes())
	}
}
