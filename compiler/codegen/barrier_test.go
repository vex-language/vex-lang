package codegen

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// The calls in the runtime that write heap memory in place or in bulk.
var runtimeSite = regexp.MustCompile(`\b(vx_remember|memmove|memcpy|memset|vx_realloc)\(`)

// The calls that put the barrier before a write.
var preWrite = regexp.MustCompile(`\b(vx_pre_write|vx_pre_write_range|VX_STORE|VX_STORE_ELEM)\(`)

// Returns the sites of [runtimeSite] in [src], the runtime's C, that have
// neither a pre-write of their buffer earlier in the same function or
// macro nor a `// gc: atomic` comment, on their line or the one above,
// saying why they need none. A pre-write covers a site when its arguments
// name the site's buffer: `l->data` for `memcpy(l->data + i, ...)`, which
// a pre-write of `l` alone doesn't cover. For vx_realloc, whose copy is new
// and whose pre-write of the holder comes once it returns, a pre-write
// naming the identifier the old buffer starts from may come anywhere in
// the function.
func runtimeSiteViolations(src string) []string {
	lines := strings.Split(src, "\n")
	var bad []string
	start := 0
	for i, line := range lines {
		if topLevel(line) {
			start = i
		}
		code, _, _ := strings.Cut(line, "//")
		for _, m := range runtimeSite.FindAllStringSubmatchIndex(code, -1) {
			name := code[m[2]:m[3]]
			if definition(code, m[0]) {
				continue
			}
			if strings.Contains(line, "// gc: atomic") || (i > 0 && strings.Contains(lines[i-1], "// gc: atomic")) {
				continue
			}
			args := callArgs(code[m[1]:])
			if len(args) == 0 {
				continue
			}
			root := bufferPath(args[0])
			end := i
			if name == "vx_realloc" {
				root = ident.FindString(root)
				end = len(lines) - 1
				for j := i + 1; j < len(lines); j++ {
					if topLevel(lines[j]) {
						end = j - 1
						break
					}
				}
			}
			if root == "" || !preWritten(lines[start:end+1], root, i-start, m[0]) {
				bad = append(bad, fmt.Sprintf("vexrt.h:%d: %s with no vx_pre_write of %q before it and no // gc: atomic note: %s", i+1, name, root, strings.TrimSpace(line)))
			}
		}
	}
	return bad
}

// Reports whether [line] starts a top-level item of C: a function, a
// macro, a declaration.
func topLevel(line string) bool {
	if line == "" || line[0] == ' ' || line[0] == '\t' || line[0] == '}' || line[0] == '{' {
		return false
	}
	return !strings.HasPrefix(line, "//") && !strings.HasPrefix(line, "#if") && !strings.HasPrefix(line, "#else") &&
		!strings.HasPrefix(line, "#elif") && !strings.HasPrefix(line, "#endif")
}

// Reports whether the call at [at] in [code] is the definition of the
// function it names.
func definition(code string, at int) bool {
	before := strings.TrimSpace(code[:at])
	return strings.HasSuffix(before, "void") || strings.HasSuffix(before, "void *")
}

// Returns the arguments of the call whose argument list starts [s], split
// at the top-level commas.
func callArgs(s string) []string {
	var args []string
	depth, from := 0, 0
	for i, c := range s {
		switch c {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			if depth == 0 {
				return append(args, strings.TrimSpace(s[from:i]))
			}
			depth--
		case ',':
			if depth == 0 {
				args = append(args, strings.TrimSpace(s[from:i]))
				from = i + 1
			}
		}
	}
	return nil
}

var pointerCast = regexp.MustCompile(`^\(\s*(const\s+)?\w+(\s+\w+)?\s*\*+\s*\)`)
var ident = regexp.MustCompile(`^[A-Za-z_]\w*`)
var memberPath = regexp.MustCompile(`^[A-Za-z_]\w*((->|\.)[A-Za-z_]\w*)*`)

// Returns the variable or member path the C expression [e] starts from,
// skipping address-of, dereference, parentheses and pointer casts:
// `l->data` for `&((vx_str *)l->data)[i]`.
func bufferPath(e string) string {
	for {
		e = strings.TrimSpace(e)
		switch {
		case strings.HasPrefix(e, "&"), strings.HasPrefix(e, "*"):
			e = e[1:]
		case pointerCast.MatchString(e):
			e = e[len(pointerCast.FindString(e)):]
		case strings.HasPrefix(e, "("):
			e = e[1:]
		default:
			return memberPath.FindString(e)
		}
	}
}

// Reports whether [lines] hold a pre-write whose arguments name [path]
// whole, not as the start of a longer path, other than after column [col]
// of line [at].
func preWritten(lines []string, path string, at, col int) bool {
	word := regexp.MustCompile(`(^|[^\w.>])` + regexp.QuoteMeta(path) + `($|[^\w.\[-]|-[^>])`)
	for i, line := range lines {
		code, _, _ := strings.Cut(line, "//")
		if i == at {
			code = code[:col]
		}
		for _, m := range preWrite.FindAllStringIndex(code, -1) {
			if args := callArgs(code[m[1]:]); len(args) > 0 && word.MatchString(strings.Join(args, ",")) {
				return true
			}
		}
	}
	return false
}

func readRuntime(t *testing.T) string {
	t.Helper()
	src, err := os.ReadFile(filepath.Join("runtime", "vexrt.h"))
	if err != nil {
		t.Fatal(err)
	}
	return string(src)
}

// Checks completeness check 1 of docs/design/gc.md: every in-place or bulk
// write in the runtime has its barrier or says why it needs none.
func TestRuntimeBarrierSites(t *testing.T) {
	src := readRuntime(t)
	for _, v := range runtimeSiteViolations(src) {
		t.Error(v)
	}
	sites := 0
	for _, line := range strings.Split(src, "\n") {
		code, _, _ := strings.Cut(line, "//")
		for _, m := range runtimeSite.FindAllStringIndex(code, -1) {
			if !definition(code, m[0]) {
				sites++
			}
		}
	}
	if sites < 170 {
		t.Errorf("found %d sites in vexrt.h; the check is reading it wrong", sites)
	}
}

// Shows that the site check fails once a barrier goes: the pre-write
// before the store of vx_list_push is removed.
func TestRuntimeBarrierSitesNegative(t *testing.T) {
	src := readRuntime(t)
	at := strings.Index(src, "VX_FN void vx_list_push(")
	if at < 0 {
		t.Fatal("vx_list_push is missing")
	}
	body := src[at:]
	end := strings.Index(body, "\n}\n")
	fn := body[:end]
	broken := regexp.MustCompile(`(?m)^\s*vx_pre_write_range\(l->data[^\n]*\n`).ReplaceAllString(fn, "")
	if broken == fn {
		t.Fatal("vx_list_push has no pre-write of l->data to remove")
	}
	if v := runtimeSiteViolations(src[:at] + broken + body[end:]); len(v) == 0 {
		t.Error("removing the pre-write of vx_list_push went unnoticed")
	}
}

// The functions that may store into the fields of an object without
// [heapStore]: they fill objects allocated with nothing allocated since,
// or that live on the stack.
var initializers = map[string]bool{
	"heapStore":        true, // the helper itself
	"constructor":      true, // a struct's fields, right after allocation
	"caseConstructor":  true, // an enum case's fields, likewise
	"externConverters": true, // an extern struct's fields, likewise
	"funcLit":          true, // a closure's environment, likewise or on the stack
	"iteratorInto":     true, // an iterator on the caller's stack
}

// A C store into a field, a capture or a case payload.
var fieldStore = regexp.MustCompile(`(->f_|->c(\d|%d)|->u\.c_)[\w%.]*\s*=[^=]`)

// Returns the string literals in the Go files [files] that emit a pointer
// store or a post barrier outside [heapStore] and [initializers]. A
// literal may call vx_remember only next to a vx_pre_write of its own, as
// a bulk write does.
func codegenStoreViolations(fset *token.FileSet, files []*ast.File) []string {
	var bad []string
	for _, f := range files {
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok {
				continue
			}
			ast.Inspect(fd, func(n ast.Node) bool {
				lit, ok := n.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					return true
				}
				s, err := strconv.Unquote(lit.Value)
				if err != nil {
					return true
				}
				pos := fset.Position(lit.Pos())
				if strings.Contains(s, "vx_remember(") && !strings.Contains(s, "vx_pre_write") {
					bad = append(bad, fmt.Sprintf("%s: %s emits vx_remember without vx_pre_write; use heapStore", pos, fd.Name.Name))
				}
				if fieldStore.MatchString(s) && !initializers[fd.Name.Name] {
					bad = append(bad, fmt.Sprintf("%s: %s emits a field store outside heapStore: %q", pos, fd.Name.Name, s))
				}
				return true
			})
		}
	}
	return bad
}

func parseCodegen(t *testing.T) (*token.FileSet, []*ast.File) {
	t.Helper()
	fset := token.NewFileSet()
	names, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var files []*ast.File
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, f)
	}
	return fset, files
}

// Checks completeness check 2 of docs/design/gc.md: the generator stores
// pointers into objects that may be old only through [heapStore].
func TestCodegenStoresThroughHelper(t *testing.T) {
	fset, files := parseCodegen(t)
	for _, v := range codegenStoreViolations(fset, files) {
		t.Error(v)
	}
}

// Shows that the codegen check fails on a store emitted by hand.
func TestCodegenStoresThroughHelperNegative(t *testing.T) {
	fset := token.NewFileSet()
	src := `package codegen
func (g *gen) setField(obj, name, v string) { g.line("%s->f_%s = %s; vx_remember(%s);", obj, name, v, obj) }
`
	f, err := parser.ParseFile(fset, "planted.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	if v := codegenStoreViolations(fset, []*ast.File{f}); len(v) != 2 {
		t.Errorf("got %d violations for a planted store, want 2: %v", len(v), v)
	}
}
