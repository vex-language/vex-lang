package lsp

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/vex-language/vex-lang/compiler/ast"
	"github.com/vex-language/vex-lang/compiler/diag"
	"github.com/vex-language/vex-lang/compiler/modules"
	"github.com/vex-language/vex-lang/compiler/packages"
	"github.com/vex-language/vex-lang/compiler/panics"
	"github.com/vex-language/vex-lang/compiler/types"
)

// What the compiler learned about one program: a project or a single
// file.
type analysis struct {
	prog *modules.Program
	info *types.Info

	// The problems to show: syntax and loading errors when there are
	// any, as `vex check` shows, otherwise type errors, and warnings.
	diags diag.List

	// An error that names no source file, such as a broken project file.
	failure error

	// The files of the program by name, which is the absolute path for
	// files on disk.
	files map[string]*fileInfo

	// The index of names and their uses.
	*index
}

// One source file of an [analysis].
type fileInfo struct {
	file *diag.File
	tree *ast.File
	mod  *modules.Module

	// The module's place in the program, as in [types.Module.Index].
	modIndex int

	// Every name in the file that refers to a symbol, sorted by offset.
	refs []ref

	// The names the file imports modules by.
	imports map[string]*symbol
}

// Reports whether [f] belongs to the standard library.
func (f *fileInfo) std() bool { return f.mod.Std() }

// Loads and checks the program at [target], a project folder or a file,
// with the text of open documents in [overlay] in place of the files on
// disk.
func analyze(target string, overlay map[string]string) (a *analysis) {
	a = &analysis{files: map[string]*fileInfo{}}
	defer func() {
		if r := recover(); r != nil {
			a.failure = errors.New(panics.From(r).Report(modules.Version()))
		}
	}()
	var pkgs map[string]*modules.Package
	if info, err := os.Stat(target); err == nil && info.IsDir() {
		var err error
		if pkgs, err = packages.Resolve(target, io.Discard); err != nil {
			a.failure = err
		}
		// A toolchain the project doesn't accept shows at the constraint.
		var te *modules.ToolchainError
		if _, err := modules.CheckToolchain(target, pkgs, modules.Version(), modules.ToolchainRoot()); errors.As(err, &te) {
			a.diags = append(a.diags, te.List...)
		}
	}
	prog, err := modules.LoadWith(target, modules.Options{Tests: true, Packages: pkgs, Overlay: overlay})
	var list diag.List
	if err != nil && !errors.As(err, &list) {
		a.failure = err
	}
	a.diags = append(a.diags, list...)
	if prog == nil || prog.Root == nil {
		return a
	}
	a.prog = prog
	a.diags = append(a.diags, prog.Warnings()...)
	info, cerr := check(prog)
	a.info = info
	if len(list) == 0 {
		var clist diag.List
		if errors.As(cerr, &clist) {
			a.diags = append(a.diags, clist...)
		} else if cerr != nil {
			a.failure = cerr
		}
		if info != nil {
			a.diags = append(a.diags, info.Warnings...)
		}
	}
	for i, m := range prog.Modules {
		for j, f := range m.Files {
			a.files[f.Name] = &fileInfo{file: f, tree: m.Trees[j], mod: m, modIndex: i}
		}
	}
	if info != nil {
		mergeTemplates(info)
		a.index = buildIndex(a)
	}
	return a
}

// Adds what the checker learned about the bodies of generic functions and
// types to the maps of [info], so their names resolve like any other.
func mergeTemplates(info *types.Info) {
	t := info.Templates
	if t == nil {
		return
	}
	merge(info.Types, t.Types)
	merge(info.Uses, t.Uses)
	merge(info.Defs, t.Defs)
	merge(info.Calls, t.Calls)
	merge(info.Members, t.Members)
	merge(info.CaseValues, t.CaseValues)
	merge(info.PatternCases, t.PatternCases)
	merge(info.PatternStructs, t.PatternStructs)
}

// Copies the entries of [from] that [to] lacks.
func merge[K comparable, V any](to, from map[K]V) {
	for k, v := range from {
		if _, ok := to[k]; !ok {
			to[k] = v
		}
	}
}

// Runs the type checker on [prog], turning a crash into an error so a
// broken program never stops the server.
func check(prog *modules.Program) (info *types.Info, err error) {
	defer func() {
		if r := recover(); r != nil {
			info, err = nil, errors.New(panics.From(r).Report(modules.Version()))
		}
	}()
	return types.CheckProgram(prog)
}

// Returns the file called [name], a path, or nil when the program doesn't
// include it.
func (a *analysis) file(name string) *fileInfo {
	if a == nil {
		return nil
	}
	return a.files[name]
}

// Returns the folder of the project holding the file at [path]: the
// nearest folder above it with a project file, or "" when there is none.
func projectDir(path string) string {
	dir := filepath.Dir(path)
	for {
		if info, err := os.Stat(filepath.Join(dir, modules.ProjectFile)); err == nil && !info.IsDir() {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

// Returns the byte offset [n] characters after [off] in [src].
func advanceRunes(src string, off, n int) int {
	for n > 0 && off < len(src) {
		_, size := utf8.DecodeRuneInString(src[off:])
		off += size
		n--
	}
	return off
}

// Returns the end of the identifier that starts at [off] in [src].
func identEnd(src string, off int) int {
	for off < len(src) && isIdentByte(src[off]) {
		off++
	}
	return off
}

func isIdentByte(b byte) bool {
	return b == '_' || b == '$' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b >= 0x80
}

// Reports whether the text of [src] at [start] is exactly the identifier
// [name].
func textIs(src string, start int, name string) bool {
	end := start + len(name)
	if start < 0 || end > len(src) || src[start:end] != name {
		return false
	}
	return end == len(src) || !isIdentByte(src[end]) || strings.HasPrefix(name, "$")
}
