package tests

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

// reportDiff fails [t] with [msg] and the output a program gave against
// the output wanted, and its standard error when [stderr] isn't nil. The
// text is escaped, so a control byte in a program's output can't cut the
// log short, and the first line that differs is named. When
// VEX_TEST_ARTIFACTS names a folder, the bytes as they are go there too,
// in a folder named after the test, for CI to keep when a log is cut.
func reportDiff(t *testing.T, msg string, got, want, stderr []byte) {
	t.Helper()
	saved := saveArtifacts(t, msg, got, want, stderr)
	var b strings.Builder
	b.WriteString(msg)
	b.WriteString("\n")
	b.WriteString(firstDifference(got, want))
	b.WriteString("\n--- got\n")
	b.WriteString(escapeOutput(got))
	b.WriteString("--- want\n")
	b.WriteString(escapeOutput(want))
	if stderr != nil {
		b.WriteString("--- standard error\n")
		b.WriteString(escapeOutput(stderr))
	}
	if saved != "" {
		b.WriteString("--- saved in " + saved + "\n")
	}
	t.Error(b.String())
}

// escapeOutput returns [b] as text that prints as it is: tabs and newlines
// stay, other control bytes, DEL and bytes that aren't UTF-8 become \xNN.
// The text ends in a newline.
func escapeOutput(b []byte) string {
	var s strings.Builder
	for len(b) > 0 {
		r, n := utf8.DecodeRune(b)
		switch {
		case r == utf8.RuneError && n <= 1:
			fmt.Fprintf(&s, `\x%02x`, b[0])
			n = 1
		case r == '\n' || r == '\t':
			s.WriteRune(r)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&s, `\x%02x`, r)
		default:
			s.Write(b[:n])
		}
		b = b[n:]
	}
	if s.Len() > 0 && !strings.HasSuffix(s.String(), "\n") {
		s.WriteString("\n")
	}
	return s.String()
}

// firstDifference names the first line where [got] and [want] differ.
func firstDifference(got, want []byte) string {
	g, w := bytes.Split(got, []byte("\n")), bytes.Split(want, []byte("\n"))
	for i := 0; i < len(g) || i < len(w); i++ {
		var gl, wl []byte
		if i < len(g) {
			gl = g[i]
		}
		if i < len(w) {
			wl = w[i]
		}
		if i >= len(g) {
			return fmt.Sprintf("first difference at line %d: got ends, want %q", i+1, wl)
		}
		if i >= len(w) {
			return fmt.Sprintf("first difference at line %d: got %q, want ends", i+1, gl)
		}
		if !bytes.Equal(gl, wl) {
			return fmt.Sprintf("first difference at line %d: got %q, want %q", i+1, gl, wl)
		}
	}
	return "no line differs"
}

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// saveArtifacts writes [got], [want] and [stderr] to a folder of their own
// under VEX_TEST_ARTIFACTS and returns it, or "" when it isn't set or the
// files can't be written.
func saveArtifacts(t *testing.T, msg string, got, want, stderr []byte) string {
	root := os.Getenv("VEX_TEST_ARTIFACTS")
	if root == "" {
		return ""
	}
	dir := filepath.Join(root, unsafeName.ReplaceAllString(t.Name(), "_"))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Logf("can't save the output: %v", err)
		return ""
	}
	// Several failures of one test, such as plain and under stress, each
	// get their own numbered files.
	n := 1
	for {
		if _, err := os.Stat(filepath.Join(dir, fmt.Sprintf("%d.got", n))); os.IsNotExist(err) {
			break
		}
		n++
	}
	files := map[string][]byte{"got": got, "want": want, "msg": []byte(msg + "\n")}
	if stderr != nil {
		files["stderr"] = stderr
	}
	for ext, data := range files {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%d.%s", n, ext)), data, 0o644); err != nil {
			t.Logf("can't save the output: %v", err)
			return ""
		}
	}
	return filepath.Join(dir, fmt.Sprintf("%d.*", n))
}

func TestEscapeOutput(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"plain\n", "plain\n"},
		{"tab\there", "tab\there\n"},
		{"nul\x00 bell\x07 esc\x1b[31m del\x7f\n", `nul\x00 bell\x07 esc\x1b[31m del\x7f` + "\n"},
		{"bad \xff utf-8 é\n", `bad \xff utf-8 é` + "\n"},
		{"", ""},
	} {
		if got := escapeOutput([]byte(c.in)); got != c.want {
			t.Errorf("escapeOutput(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestFirstDifference(t *testing.T) {
	for _, c := range []struct{ got, want, line string }{
		{"a\nb\n", "a\nc\n", `first difference at line 2: got "b", want "c"`},
		{"a\n", "a\nb\n", `first difference at line 2: got "", want "b"`},
		{"a\nb", "a", `first difference at line 2: got "b", want ends`},
		{"a", "a\nb", `first difference at line 2: got ends, want "b"`},
		{"x\x00\n", "x\n", `first difference at line 1: got "x\x00", want "x"`},
	} {
		if got := firstDifference([]byte(c.got), []byte(c.want)); got != c.line {
			t.Errorf("firstDifference(%q, %q) = %q, want %q", c.got, c.want, got, c.line)
		}
	}
}

func TestSaveArtifacts(t *testing.T) {
	root := t.TempDir()
	t.Setenv("VEX_TEST_ARTIFACTS", root)
	saveArtifacts(t, "plain", []byte("g\x00"), []byte("w"), nil)
	saveArtifacts(t, "stress", []byte("g2"), []byte("w2"), []byte("e2"))
	dir := filepath.Join(root, "TestSaveArtifacts")
	for name, want := range map[string]string{"1.got": "g\x00", "1.want": "w", "1.msg": "plain\n", "2.got": "g2", "2.stderr": "e2"} {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || string(b) != want {
			t.Errorf("%s: %q, %v; want %q", name, b, err, want)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "1.stderr")); !os.IsNotExist(err) {
		t.Errorf("1.stderr written without a standard error")
	}
}

// Every got and want report of a program's output goes through
// [reportDiff], which keeps the output when a log is cut. Reports of
// diagnostics are the exception: the compiler's error and warning lists,
// and the doc tool's warnings in doc_test.go. Those are text the Go code
// builds itself, with no program's control bytes in it.
func TestReportsKeepOutput(t *testing.T) {
	byHand := regexp.MustCompile(`t\.(Errorf|Fatalf)\(".*--- want|t\.(Errorf|Fatalf)\("(got\\n.*want\\n|.*\\nwant:\\n)`)
	diagnostics := []string{`"errors differ`, `"warnings differ`, `"warnings:\n`}
	files, err := filepath.Glob("*_test.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("no test files: %v", err)
	}
	for _, file := range files {
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(src), "\n") {
			excluded := slices.ContainsFunc(diagnostics, func(d string) bool { return strings.Contains(line, d) })
			if byHand.MatchString(line) && !excluded {
				t.Errorf("%s:%d: use reportDiff", file, i+1)
			}
		}
	}
}
