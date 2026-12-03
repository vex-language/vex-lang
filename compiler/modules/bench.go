package modules

import (
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// The folder beside a package's project file that holds its benchmark
// programs.
const BenchFolder = "bench"

// Reports whether [m] belongs to a program in the project's `bench`
// folder.
func (m *Module) Bench() bool {
	return m.scope != nil && inside(m.dir, path.Join(m.scope.base, BenchFolder))
}

// Returns the package folder whose `bench` folder holds the program at
// [target], a `.vx` file or a folder directly inside it, or "" when
// [target] is no such program.
func BenchPackage(target string) string {
	abs, err := filepath.Abs(target)
	if err != nil {
		return ""
	}
	info, err := os.Stat(abs)
	if err != nil {
		return ""
	}
	volume := filepath.VolumeName(abs) + string(filepath.Separator)
	rel := filepath.ToSlash(strings.TrimPrefix(abs, volume))
	pkg := benchPackage(os.DirFS(volume), rel, info.IsDir())
	if pkg == "" {
		return ""
	}
	return filepath.Join(volume, filepath.FromSlash(pkg))
}

// Returns the package folder in [fsys] whose `bench` folder holds the
// program at [root], or "".
func benchPackage(fsys fs.FS, root string, isDir bool) string {
	if !isDir && !strings.HasSuffix(root, ".vx") {
		return ""
	}
	dir := path.Dir(root)
	if path.Base(dir) != BenchFolder {
		return ""
	}
	pkg := path.Dir(dir)
	if info, err := fs.Stat(fsys, path.Join(pkg, ProjectFile)); err != nil || info.IsDir() {
		return ""
	}
	return pkg
}

// Returns the programs in the `bench` folder of the project in [dir]: its
// `.vx` files and its folders holding `.vx` files, by path.
func BenchPrograms(dir string) []string {
	bench := filepath.Join(dir, BenchFolder)
	entries, err := os.ReadDir(bench)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		p := filepath.Join(bench, e.Name())
		switch {
		case strings.HasPrefix(e.Name(), ".") || strings.HasPrefix(e.Name(), "_"):
		case !e.IsDir() && strings.HasSuffix(e.Name(), ".vx") && !strings.HasSuffix(e.Name(), "_test.vx"):
			out = append(out, p)
		case e.IsDir() && hasSource(os.DirFS(p), "."):
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

// Reports whether module [m] may import folder [dir] of scope [s],
// reporting the error at [imp] when it may not: only the project's own
// bench programs import modules of its `bench` folder.
func (l *loader) benchImport(m *Module, imp *Import, s *scope, dir string) bool {
	if !inside(dir, path.Join(s.base, BenchFolder)) || s == l.main && m.scope == l.main && m.Bench() {
		return true
	}
	l.errorAt(imp, "move the code into the package, or import it only from bench programs", "only programs in %s/ can import '%s'", BenchFolder, imp.Decl.Path)
	return false
}
