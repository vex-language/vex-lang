package modules

import (
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/vex-language/vex-lang/compiler/diag"
)

// Choices for [LoadWith].
type Options struct {
	// Loads the root module's tests, as [LoadTests] does.
	Tests bool

	// The system to build for; the zero value means the host.
	Target Target

	// Checks the program as a library, as `vex check` does, so a root
	// module without `main` is no error.
	Library bool

	// Builds for release, as a plain `vex build` does, so `os.isDebug` is
	// false. Otherwise it is true, as in `vex run` and `vex test`.
	Release bool

	// The packages the project's `package:` imports name, by their key in
	// the project file.
	Packages map[string]*Package

	// The text of files to use instead of what is on disk, by absolute
	// path, such as the unsaved files open in an editor.
	Overlay map[string]string

	// A module folder of the project, by absolute path, whose tests to
	// load in place of the root module's when [Tests] is set.
	TestDir string

	// With [Tests], the one file whose tests are loaded: a file of
	// [TestDir], or of the root module when [TestDir] is empty. Empty
	// loads the tests of every file.
	TestFile string

	// The start of absolute paths, which [Package.Dir] is made relative
	// to when loading from disk.
	volume string

	// [TestDir] and [TestFile] as paths within the file system loaded
	// from.
	testDir, testFile string
}

// A package a project depends on, downloaded and checked by `vex get`.
type Package struct {
	// The name the package gives itself in its project file.
	Name string

	// The folder holding the package's files.
	Dir string

	// Set for a path dependency, a folder the user edits, rather than a
	// read-only copy in the package cache.
	Local bool

	// Where the package comes from: "path", "git" or "sdk".
	Source string

	// The version chosen from git, or "" for a path dependency or a
	// package of the SDK, whose project file gives it.
	Version string

	// The packages its own `package:` imports name, by their key in its
	// project file.
	Deps map[string]*Package
}

// The files of the project or of one package: the folder their imports
// stay within, how their paths start in messages, and the packages they
// can import.
type scope struct {
	base  string
	shown string
	deps  map[string]*Package

	// The folder of the root module: [base], or its `lib` folder when the
	// files use that layout, set by [loader.layout].
	root string
	lib  bool

	// The name of the package or project, for messages.
	name string

	// The package, or nil for the project.
	pkg *Package

	// Set when its extern functions run on the thread's own stack when
	// called from a task, for the program's target.
	threadStack bool
}

// Returns the path of the file at [p] as [Module.SourcePath] gives it.
func (s *scope) sourcePath(p string) string {
	rel := path.Base(p)
	if inside(p, s.base) {
		rel = strings.TrimPrefix(strings.TrimPrefix(p, s.base), "/")
	}
	if s.pkg != nil {
		return "package:" + s.name + "/" + rel
	}
	return rel
}

// Returns the name of a file at [p], as shown in messages.
func (s *scope) display(p string) string {
	rel := strings.TrimPrefix(strings.TrimPrefix(p, s.base), "/")
	return filepath.Join(s.shown, filepath.FromSlash(rel))
}

// Returns what the scope is, for messages.
func (s *scope) kind() string {
	if s.pkg != nil {
		return "package"
	}
	return "project"
}

// Sets the root module folder of [s]: its `lib` folder when there are no
// `.vx` files beside the project file and a `lib` folder exists, and
// otherwise the scope's own folder.
func (l *loader) layout(s *scope) {
	s.root = s.base
	entries, err := fs.ReadDir(l.fsys, s.base)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".vx") && !strings.HasSuffix(e.Name(), "_test.vx") {
			return
		}
	}
	lib := path.Join(s.base, "lib")
	if info, err := fs.Stat(l.fsys, lib); err == nil && info.IsDir() {
		s.root, s.lib = lib, true
	}
}

// Loads the module of the `package:` import [imp] in module [m], and
// returns it with the name code uses for it by default.
func (l *loader) packageModule(m *Module, imp *Import) (*Module, string) {
	spec := strings.TrimPrefix(imp.Decl.Path, "package:")
	key, sub, _ := strings.Cut(spec, "/")
	if !validName.MatchString(key) {
		l.errorAt(imp, `write "package:name" or "package:name/folder"`, "'%s' isn't a package name", key)
		return nil, ""
	}
	if sub != "" {
		if clean := path.Clean(sub); clean != sub || clean == ".." || strings.HasPrefix(clean, "../") || strings.Contains(sub, "\\") {
			l.errorAt(imp, `write "package:name/folder", with / between folders`, "'%s' isn't a folder inside the package", sub)
			return nil, ""
		}
	}
	p := m.scope.deps[key]
	if p == nil && m.scope == l.main && key == l.main.name && (strings.HasSuffix(imp.File.Name, "_test.vx") || m.Test() || m.Bench()) {
		// Tests and bench programs name their own package as its users
		// do, as in Dart.
		dir := path.Join(l.main.root, sub)
		if !l.benchImport(m, imp, l.main, dir) {
			return nil, ""
		}
		target := l.folder(dir, imp, l.main)
		name := path.Base(spec)
		if target != nil && target.Path == "" && !target.Root {
			target.Path = imp.Decl.Path
			target.Name = name
		}
		return target, name
	}
	if p == nil {
		if m.scope.pkg != nil {
			l.errorAt(imp, "the package's own package.toml must list it", "package '%s' doesn't depend on '%s'", m.scope.pkg.Name, key)
		} else if key == l.main.name {
			l.errorAt(imp, "only tests and bench programs import their own package by name; import its modules by path here", "no package '%s' in %s", key, ProjectFile)
		} else {
			l.errorAt(imp, "add it with: vex get <repository URL>", "no package '%s' in %s", key, ProjectFile)
		}
		return nil, ""
	}
	s := l.packages[p]
	if s == nil {
		s = &scope{base: strings.TrimPrefix(filepath.ToSlash(p.Dir), l.opts.volume), shown: p.Dir, deps: p.Deps, pkg: p, name: p.Name}
		if l.packages == nil {
			l.packages = map[*Package]*scope{}
		}
		l.packages[p] = s
		l.layout(s)
		l.packageC(p, s)
	}
	if s.lib && (sub == "src" || strings.HasPrefix(sub, "src/")) {
		l.errorAt(imp, fmt.Sprintf("import \"package:%s\" and use what it exports", key), "module '%s' is private to package '%s'", sub, p.Name)
		return nil, ""
	}
	dir := path.Join(s.root, sub)
	if !l.benchImport(m, imp, s, dir) {
		return nil, ""
	}
	target := l.folder(dir, imp, s)
	name := path.Base(spec)
	if target != nil && target.Path == "" {
		target.Path = imp.Decl.Path
		target.Name = name
	}
	return target, name
}

// Adds the C code of the [c] section of package [p], whose files [s]
// holds, to the program.
func (l *loader) packageC(p *Package, s *scope) {
	file := path.Join(s.base, ProjectFile)
	src, err := fs.ReadFile(l.fsys, file)
	if err != nil {
		return
	}
	l.source(file)
	f := diag.NewFile(s.display(file), string(src))
	proj, errs := ParseProjectUnchecked(f)
	owners, _ := l.sectionOwners(p.Deps)
	// Sections owned by other packages of the build name them in the hint.
	known, _ := l.sectionOwners(l.opts.Packages)
	errs = append(errs, proj.checkSections(owners, known)...)
	if len(errs) > 0 {
		l.errs = append(l.errs, errs...)
		return
	}
	c := proj.CFor(l.prog.Target)
	s.threadStack = *c.ThreadStack
	if len(c.CSources)+len(c.CLibs)+len(c.CFlags)+len(c.CFrameworks)+len(c.CHeaders)+len(c.CHost)+len(c.CExports) == 0 {
		return
	}
	for _, src := range slices.Concat(c.CSources, c.CHost) {
		if _, err := fs.Stat(l.fsys, path.Join(s.base, src)); err != nil {
			l.errs = append(l.errs, diag.Diagnostic{File: f, Pos: diag.Pos{Line: 1, Col: 1}, Len: 1,
				Message: fmt.Sprintf("C source '%s' of package '%s' not found", src, p.Name)})
		}
	}
	l.prog.CPackages = append(l.prog.CPackages, &CPackage{Name: p.Name, Dir: p.Dir,
		Sources: c.CSources, Libs: c.CLibs, Flags: c.CFlags, Frameworks: c.CFrameworks, Headers: c.CHeaders,
		Host: c.CHost, Exports: c.CExports, pkg: p})
}
