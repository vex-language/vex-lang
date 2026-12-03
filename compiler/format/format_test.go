package format

import (
	"bytes"
	"flag"
	"io/fs"
	"math/rand"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/vex-language/vex-lang/compiler/diag"
	"github.com/vex-language/vex-lang/compiler/lexer"
	"github.com/vex-language/vex-lang/compiler/parser"
)

var update = flag.Bool("update", false, "rewrite the .golden files")

// The root of the repository.
const root = "../.."

// Folders whose .vx files are kept formatted.
var formattedDirs = []string{"examples", "tests/run", "tests/run_darwin", "tests/run_unix", "tests/devices", "tests/mcu", "tests/doc", "tests/testdata", "bench", "compiler/modules/std", "tools/sdk/smoke", "editors"}

// Files that test unusual layout on purpose, and so stay as written.
var keepLayout = map[string]bool{
	"tests/run/layout.vx": true,
}

// Returns the .vx files under [dir], relative to the repository root.
func vxFiles(t *testing.T, dir string) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(filepath.Join(root, dir), func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(p, ".vx") {
			rel, _ := filepath.Rel(root, p)
			files = append(files, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// Formats [src] and checks that the result means the same and formats to
// itself.
func check(t *testing.T, name string, src []byte) []byte {
	t.Helper()
	out, err := Source(src)
	if err != nil {
		t.Errorf("%s: %v", name, err)
		return nil
	}
	if err := equivalent(diag.NewFile(name, string(src)), diag.NewFile(name, string(out))); err != nil {
		t.Errorf("%s: %v", name, err)
	}
	again, err := Source(out)
	if err != nil {
		t.Errorf("%s: formatting the result: %v", name, err)
	} else if !bytes.Equal(again, out) {
		t.Errorf("%s: formatting isn't idempotent:\n%s", name, firstDiff(out, again))
	}
	return out
}

// Returns the first line that differs between [a] and [b].
func firstDiff(a, b []byte) string {
	la, lb := strings.Split(string(a), "\n"), strings.Split(string(b), "\n")
	for i := 0; i < len(la) || i < len(lb); i++ {
		var x, y string
		if i < len(la) {
			x = la[i]
		}
		if i < len(lb) {
			y = lb[i]
		}
		if x != y {
			return "line " + strconv.Itoa(i+1) + ":\n  " + x + "\n  " + y
		}
	}
	return "(same lines)"
}

// Checks that the repository's own programs are formatted.
func TestRepoFormatted(t *testing.T) {
	for _, dir := range formattedDirs {
		for _, name := range vxFiles(t, dir) {
			src, err := os.ReadFile(filepath.Join(root, name))
			if err != nil {
				t.Fatal(err)
			}
			out := check(t, name, src)
			if out != nil && !keepLayout[name] && !bytes.Equal(out, src) {
				t.Errorf("%s isn't formatted; run vex fmt on it:\n%s", name, firstDiff(src, out))
			}
		}
	}
}

// Checks that the compile-error tests that parse format to programs that
// mean the same; they stay as written, since their expected errors name
// columns.
func TestErrorTests(t *testing.T) {
	for _, name := range vxFiles(t, "tests/errors") {
		src, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := parser.Parse(diag.NewFile(name, string(src))); err != nil {
			continue
		}
		check(t, name, src)
	}
}

var codeBlock = regexp.MustCompile("(?s)\n```swift\n(.*?)\n```\n")

// A program to format, named for error messages.
type source struct {
	name string
	src  []byte
}

// Returns the code blocks of docs/SYNTAX.md that parse, with the
// statements outside functions moved into a main function.
func syntaxBlocks(t *testing.T) []source {
	t.Helper()
	doc, err := os.ReadFile(filepath.Join(root, "docs", "SYNTAX.md"))
	if err != nil {
		t.Fatal(err)
	}
	all := codeBlock.FindAllSubmatch(doc, -1)
	var blocks []source
	for i, m := range all {
		src := []byte(string(m[1]) + "\n")
		if !parses(src) {
			src = splitStatements(string(m[1]))
			if !parses(src) {
				continue
			}
		}
		blocks = append(blocks, source{"SYNTAX.md block " + strconv.Itoa(i+1), src})
	}
	if len(blocks) < len(all)*3/4 {
		t.Errorf("only %d of %d code blocks parse", len(blocks), len(all))
	}
	return blocks
}

// Spaces before a trailing comment.
var commentGap = regexp.MustCompile(`(\S) +//`)

// Checks that the code in docs/SYNTAX.md is formatted, apart from the
// alignment of trailing comments, which the document spreads wider.
func TestSyntaxDoc(t *testing.T) {
	for _, b := range syntaxBlocks(t) {
		out := check(t, b.name, b.src)
		if out == nil {
			continue
		}
		got, want := commentGap.ReplaceAll(out, []byte("$1 //")), commentGap.ReplaceAll(b.src, []byte("$1 //"))
		if !bytes.Equal(got, want) {
			t.Errorf("%s isn't formatted:\n%s", b.name, firstDiff(want, got))
		}
	}
}

// Words that start a declaration at the top level of a file.
var declWords = regexp.MustCompile(`^(fn|async|struct|enum|interface|extension|extern|pub|sealed|import|typedef|const|test|type)\b`)

// Returns [code] with its top-level declarations first, and its other
// top-level lines, statements, inside `fn main() { ... }`. Comments go
// with the line after them.
func splitStatements(code string) []byte {
	var decls, stmts, pending []string
	toDecls := false
	for _, line := range strings.Split(code, "\n") {
		switch {
		case strings.HasPrefix(line, "//"):
			pending = append(pending, line)
			continue
		case line == "" || line[0] == ' ' || line[0] == '}' || line[0] == ')' || line[0] == ']':
		default:
			toDecls = declWords.MatchString(line)
		}
		lines := append(pending, line)
		pending = nil
		if toDecls {
			decls = append(decls, lines...)
		} else {
			stmts = append(stmts, lines...)
		}
	}
	stmts = append(stmts, pending...)
	body := strings.Trim(strings.Join(stmts, "\n"), "\n")
	out := strings.Trim(strings.Join(decls, "\n"), "\n")
	if out != "" {
		out += "\n\n"
	}
	return []byte(out + "fn main() {\n" + indent(body) + "\n}\n")
}

func parses(src []byte) bool {
	_, err := parser.Parse(diag.NewFile("", string(src)))
	return err == nil
}

// Returns [s] with each line that isn't blank indented one level.
func indent(s string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		if l != "" {
			lines[i] = indentUnit + l
		}
	}
	return strings.Join(lines, "\n")
}

// Checks that formatting the repository's programs after scrambling
// their indentation and spaces gives back the formatted programs.
func TestScrambled(t *testing.T) {
	var sources []source
	for _, dir := range formattedDirs {
		for _, name := range vxFiles(t, dir) {
			if keepLayout[name] {
				continue
			}
			src, err := os.ReadFile(filepath.Join(root, name))
			if err != nil {
				t.Fatal(err)
			}
			sources = append(sources, source{name, src})
		}
	}
	sources = append(sources, syntaxBlocks(t)...)
	rng := rand.New(rand.NewSource(1))
	for _, s := range sources {
		want, err := Source(s.src)
		if err != nil {
			continue
		}
		got := check(t, s.name+" (scrambled)", scramble(t, s.name, want, rng))
		if got != nil && !bytes.Equal(got, want) {
			t.Errorf("%s: scrambled source formats differently:\n%s", s.name, firstDiff(want, got))
		}
	}
}

// Returns [src] with random indentation, extra blank lines, and the
// spaces between tokens changed where that keeps the meaning.
func scramble(t *testing.T, name string, src []byte, rng *rand.Rand) []byte {
	t.Helper()
	toks, err := lexer.Tokenize(diag.NewFile(name, string(src)))
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	prevEnd := 0
	var prev lexer.Token
	for _, tok := range toks {
		if tok.IsAutoSemi() {
			continue
		}
		gap := string(src[prevEnd:tok.Pos.Offset])
		switch {
		case strings.Contains(gap, "\n"):
			// Re-indent the lines and make some blank lines a run of them.
			var lines []string
			parts := strings.Split(gap, "\n")
			for i, l := range parts {
				trimmed := strings.TrimLeft(l, " \t")
				if i > 0 {
					l = strings.Repeat(" ", rng.Intn(9)) + trimmed
				}
				if i > 0 && i < len(parts)-1 && trimmed == "" && rng.Intn(3) == 0 {
					lines = append(lines, l)
				}
				lines = append(lines, l)
			}
			gap = strings.Join(lines, "\n")
		case strings.Contains(gap, "/"):
		case gap != "":
			gap = strings.Repeat(" ", 1+rng.Intn(3))
		case loosenable(prev.Kind, tok.Kind) && rng.Intn(2) == 0:
			gap = " "
		}
		b.WriteString(gap)
		b.WriteString(tok.Text)
		prevEnd, prev = tok.End, tok
	}
	b.WriteString(string(src[prevEnd:]))
	return []byte(b.String())
}

// Reports whether a space can go between tokens of kinds [a] and [b]
// written together without changing the program.
func loosenable(a, b lexer.Kind) bool {
	switch {
	case a == lexer.LParen || a == lexer.LBracket || a == lexer.Comma:
		return b != lexer.Question && b != lexer.Colon
	case b == lexer.RParen || b == lexer.RBracket || b == lexer.Comma:
		return true
	case a == lexer.Assign || b == lexer.Assign || a == lexer.Eq || b == lexer.Eq:
		return true
	}
	return false
}

// Checks the files in testdata: each NAME.input formats to NAME.golden.
func TestGolden(t *testing.T) {
	inputs, err := filepath.Glob(filepath.Join("testdata", "*.input"))
	if err != nil {
		t.Fatal(err)
	}
	if len(inputs) == 0 {
		t.Fatal("no golden tests")
	}
	for _, in := range inputs {
		src, err := os.ReadFile(in)
		if err != nil {
			t.Fatal(err)
		}
		got := check(t, in, src)
		if got == nil {
			continue
		}
		path := strings.TrimSuffix(in, ".input") + ".golden"
		if *update {
			if err := os.WriteFile(path, got, 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("%v; run go test ./compiler/format -update", err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s:\n%s", in, firstDiff(want, got))
		}
	}
}

// Checks that source with syntax errors is returned unchanged with them.
func TestSyntaxError(t *testing.T) {
	src := []byte("fn main( {\n")
	out, err := Source(src)
	if err == nil {
		t.Fatal("no error")
	}
	if !bytes.Equal(out, src) {
		t.Errorf("got %q, want the source unchanged", out)
	}
}

// Checks sources whose layout the golden files can't hold.
func TestLayout(t *testing.T) {
	cases := []struct{ name, src, want string }{
		{"empty", "", ""},
		{"blank", "\n\n  \n", ""},
		{"comment only", "\n\n// Just this.\n\n\n", "// Just this.\n"},
		{"no final newline", "fn main() {}", "fn main() {}\n"},
		{"crlf", "fn main() {\r\n\tprintln(1)\r\n}\r\n", "fn main() {\n    println(1)\n}\n"},
		{"tabs", "fn main() {\n\tif true {\n\t\tprintln(1)  \n\t}\n}\n", "fn main() {\n    if true {\n        println(1)\n    }\n}\n"},
		{"semicolons", "fn main() { println(1); println(2) }\nfn f() -> int {\n    return 1;\n}\n", "fn main() { println(1); println(2) }\nfn f() -> int {\n    return 1\n}\n"},
	}
	for _, c := range cases {
		got := check(t, c.name, []byte(c.src))
		if got != nil && string(got) != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}
