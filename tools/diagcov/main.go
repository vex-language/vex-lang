// Command diagcov lists the diagnostics the compiler can report that no
// test in tests/errors reaches.
//
// A diagnostic is a call to one of the error or warning helpers, or a
// diag.Diagnostic literal, in the compiler packages. It is covered when
// running TestErrors alone executes it. Sites listed in dead.txt can't be
// reached by any source; those in harness-gap.txt can be reached by real
// programs but not by TestErrors as written. The command exits 1 when any
// other is not covered, or a listed one is.
package main

import (
	"bufio"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const module = "github.com/vex-language/vex-lang/"

var packages = []string{"types", "parser", "lexer", "modules", "packages"}

var helpers = map[string]bool{"errorAt": true, "errorAtPos": true, "fail": true, "warn": true, "warnAt": true}

type site struct {
	file string
	line int
	col  int
	fn   string
	msg  string
}

type block struct {
	sl, sc, el, ec int
	count          int
}

func main() {
	root, err := os.Getwd()
	if err != nil {
		fatal(err)
	}
	profile := filepath.Join(os.TempDir(), "diagcov.out")
	if len(os.Args) > 1 {
		profile = os.Args[1]
	} else {
		var pkgs []string
		for _, p := range packages {
			pkgs = append(pkgs, "./compiler/"+p)
		}
		cmd := exec.Command("go", "test", "-count=1", "-run", "^TestErrors$",
			"-coverpkg="+strings.Join(pkgs, ","), "-coverprofile="+profile, "./tests")
		cmd.Dir = root
		cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
		if err := cmd.Run(); err != nil {
			fatal(fmt.Errorf("TestErrors failed: %w", err))
		}
	}
	blocks, err := readProfile(profile)
	if err != nil {
		fatal(err)
	}
	var sites []site
	for _, p := range packages {
		s, err := findSites(filepath.Join(root, "compiler", p), "compiler/"+p)
		if err != nil {
			fatal(err)
		}
		sites = append(sites, s...)
	}
	dead, err := readAllowed(filepath.Join(root, "tools", "diagcov", "dead.txt"))
	if err != nil {
		fatal(err)
	}
	gap, err := readAllowed(filepath.Join(root, "tools", "diagcov", "harness-gap.txt"))
	if err != nil {
		fatal(err)
	}
	allowed := map[string]bool{}
	for k := range dead {
		allowed[k] = true
	}
	for k := range gap {
		allowed[k] = true
	}
	var missing []site
	nDead, nGap := 0, 0
	open := map[string]bool{}
	for _, s := range sites {
		if !covered(blocks[s.file], s) {
			open[s.key()] = true
		}
	}
	for _, s := range sites {
		switch {
		case !covered(blocks[s.file], s) && allowed[s.key()]:
			if dead[s.key()] {
				nDead++
			} else {
				nGap++
			}
		case !covered(blocks[s.file], s):
			missing = append(missing, s)
		case allowed[s.key()] && !open[s.key()]:
			fmt.Printf("%s:%d: listed but covered: %s\n", s.file, s.line, s.msg)
			missing = append(missing, s)
		}
	}
	sort.Slice(missing, func(i, j int) bool {
		if missing[i].file != missing[j].file {
			return missing[i].file < missing[j].file
		}
		return missing[i].line < missing[j].line
	})
	for _, s := range missing {
		fmt.Printf("%s:%d: %s: %s\n", s.file, s.line, s.fn, s.msg)
	}
	fmt.Printf("diagnostics: %d; uncovered %d; dead %d; harness gap %d\n", len(sites), len(missing), nDead, nGap)
	if len(missing) > 0 {
		os.Exit(1)
	}
}

// Returns the key of the site: its file, function and message, which
// stay the same when lines move.
func (s site) key() string { return s.file + "\t" + s.fn + "\t" + s.msg }

// Reads the sites that no source can reach, one `file<TAB>func<TAB>message`
// per line; blank lines and lines starting with # are skipped.
func readAllowed(path string) (map[string]bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, line := range strings.Split(string(data), "\n") {
		if line != "" && !strings.HasPrefix(line, "#") {
			out[line] = true
		}
	}
	return out, nil
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "diagcov:", err)
	os.Exit(2)
}

func covered(bs []block, s site) bool {
	for _, b := range bs {
		if b.count == 0 {
			continue
		}
		after := s.line > b.sl || s.line == b.sl && s.col >= b.sc
		before := s.line < b.el || s.line == b.el && s.col < b.ec
		if after && before {
			return true
		}
	}
	return false
}

func readProfile(path string) (map[string][]block, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	out := map[string][]block{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "mode:") {
			continue
		}
		colon := strings.LastIndex(line, ":")
		if colon < 0 {
			continue
		}
		var b block
		var stmts int
		if _, err := fmt.Sscanf(line[colon+1:], "%d.%d,%d.%d %d %d", &b.sl, &b.sc, &b.el, &b.ec, &stmts, &b.count); err != nil {
			return nil, fmt.Errorf("bad profile line %q", line)
		}
		file := strings.TrimPrefix(line[:colon], module)
		out[file] = append(out[file], b)
	}
	return out, sc.Err()
}

func findSites(dir, rel string) ([]site, error) {
	fset := token.NewFileSet()
	files, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		return nil, err
	}
	var sites []site
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return nil, err
		}
		name := rel + "/" + filepath.Base(path)
		for _, d := range f.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || fn.Body == nil || helpers[fn.Name.Name] {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				var msg string
				switch n := n.(type) {
				case *ast.CallExpr:
					sel, ok := n.Fun.(*ast.SelectorExpr)
					if !ok || !helpers[sel.Sel.Name] || len(n.Args) < 3 {
						return true
					}
					msg = format(sel.Sel.Name, filepath.Base(path), n.Args)
				case *ast.CompositeLit:
					sel, ok := n.Type.(*ast.SelectorExpr)
					if !ok || sel.Sel.Name != "Diagnostic" {
						return true
					}
					msg = "diag.Diagnostic literal"
				default:
					return true
				}
				p := fset.Position(n.Pos())
				sites = append(sites, site{name, p.Line, p.Column, fn.Name.Name, msg})
				return true
			})
		}
	}
	return sites, nil
}

// Returns the message format of a helper call, or a note when it isn't a
// string literal.
func format(name, file string, args []ast.Expr) string {
	idx := 2
	if name == "errorAtPos" || file == "native.go" && name == "fail" || file == "lexer.go" || file == "multiline.go" {
		idx = 3
	}
	if idx < len(args) {
		if lit, ok := args[idx].(*ast.BasicLit); ok && lit.Kind == token.STRING {
			if s, err := strconv.Unquote(lit.Value); err == nil {
				return s
			}
		}
	}
	return "(message built at run time)"
}
