// Package modules finds and parses the files of a Vex program: the root
// module, the project folders it imports, and the standard library.
package modules

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/vex-language/vex-lang/compiler/ast"
	"github.com/vex-language/vex-lang/compiler/cc"
	"github.com/vex-language/vex-lang/compiler/diag"
	"github.com/vex-language/vex-lang/compiler/fsretry"
	"github.com/vex-language/vex-lang/compiler/lexer"
	"github.com/vex-language/vex-lang/compiler/parser"
)

//go:embed std
var stdFS embed.FS

// The name of the project file at the root of a project folder.
const ProjectFile = "package.toml"

// A module: the `.vx` files of one folder, which share their names.
type Module struct {
	// How the module is imported, such as `vex:math` or `models`; empty
	// for the root module.
	Path string

	// The name other modules use for it by default, such as `math`.
	Name string

	Files []*diag.File
	Trees []*ast.File

	// The modules each file imports, by the name the file uses for them,
	// or by path for a [Nameless] import.
	Imports map[*diag.File]map[string]*Import

	// Set for the module holding `main`.
	Root bool

	// The modules whose public names this module exports as its own, one
	// per `export` line.
	Exports []*Import

	dir     string
	std     bool
	private bool
	scope   *scope

	// Set for a package module outside the root and lib/src that imports
	// vex:testing, which makes it test support only tests may import.
	testOnly bool

	// The path of each file as [Module.SourcePath] gives it.
	paths map[*diag.File]string
}

// Returns the path of [f], one of the module's files, as
// `#callerLocation` gives it: relative to the project folder with forward
// slashes, as in `lib/cart.vx`; `package:name/` and the path inside the
// package for a package's files; and `vex:name/file.vx` for the standard
// library.
func (m *Module) SourcePath(f *diag.File) string {
	if p, ok := m.paths[f]; ok {
		return p
	}
	return filepath.ToSlash(f.Name)
}

// Reports whether the module's extern functions run on the thread's own
// stack when called from a task, as the `thread-stack` key of its package
// or project file says for the program's target.
func (m *Module) ThreadStack() bool {
	return !m.std && m.scope != nil && m.scope.threadStack
}

// Returns a value that is the same for the modules of one package or
// project and differs between packages, or nil for the standard library.
func (m *Module) PackageID() any {
	if m.std || m.scope == nil {
		return nil
	}
	return m.scope
}

// Returns the name of the package or project [m] belongs to, or "" for
// the standard library and a program of one file.
func (m *Module) PackageName() string {
	if m.std || m.scope == nil {
		return ""
	}
	return m.scope.name
}

// Reports whether [m] is a support module of the project's tests, in its
// `test` folder, or a module of its `integration_test` folder.
func (m *Module) Test() bool {
	return m.scope != nil && inside(m.dir, path.Join(m.scope.base, "test")) || m.IntegrationTest()
}

// Reports whether [m] is under the `lib/src` folder of its package, so
// only modules of the same package can import it.
func (m *Module) Private() bool { return m.private }

// Reports whether [m] is the public module of a package, the one
// `import "package:name"` names.
func (m *Module) PackageRoot() bool {
	return m.scope != nil && m.scope.pkg != nil && !m.std && m.dir == m.scope.root
}

// An import of a module by one file.
type Import struct {
	Module *Module
	Decl   *ast.Import
	File   *diag.File
}

// A whole program: its modules, the root first.
type Program struct {
	Modules []*Module
	Root    *Module

	// The package name from the project file, or "" for a single file.
	Name string

	// The project folder on disk, set by [Load] for a project.
	Dir string

	// The paths on disk of the program's `.vx` files and project files,
	// set by [LoadWith].
	Sources []string

	// C code to build into the program, from the project file's [c]
	// section; source paths are relative to [Dir].
	CSources []string
	CLibs    []string
	CFlags   []string

	// Apple frameworks to link, such as Foundation or UIKit.
	CFrameworks []string

	// C headers whose constants `extern const` reads, from the project
	// file; paths are relative to [Dir] or the C compiler's include path.
	CHeaders []string

	// Sources that stay in the host app across reloads, relative to
	// [Dir], and symbols a library keeps exported, from the project file.
	CHost    []string
	CExports []string

	// The C code of the packages the program imports, from the [c]
	// sections of their own project files, in the order they are first
	// imported.
	CPackages []*CPackage

	// The system the program is built for.
	Target Target

	// Set when `os.isDebug` is true, as in `vex run` and `vex test`; see
	// [Options.Release].
	Debug bool

	// Set for a program built to run its tests: the root module's
	// `_test.vx` files are loaded, and its test blocks become [Tests],
	// functions named `test#1`, `test#2` and so on. Otherwise test blocks
	// are left out.
	Testing bool
	Tests   []*ast.FuncDecl

	// The absolute path of the file declaring each of [Tests], in the
	// system's own form (with `\` on Windows); set when loading from disk.
	TestFiles []string

	// Set when the program may be a library, so the checker doesn't ask
	// for `main`; see [Options.Library].
	Library bool

	// Set for a program in the `bench` folder of a package, which belongs
	// to the package as its tests do; [Dir] is the package folder.
	Bench bool
}

// The C code of a package the program imports, from the [c] section of
// its project file and the section for the program's system.
type CPackage struct {
	// The name the package gives itself.
	Name string

	// The package folder on disk, which the paths are relative to.
	Dir string

	Sources    []string
	Libs       []string
	Flags      []string
	Frameworks []string
	Headers    []string
	Host       []string
	Exports    []string

	// The package, whose extern functions may call the C.
	pkg *Package
}

// Returns the C headers of the project file and of the packages as the
// generated C includes them: a header inside the project or a package by
// its full path, others as written.
func (p *Program) CHeaderPaths() []string {
	var out []string
	add := func(dir string, headers []string) {
		for _, h := range headers {
			if full := filepath.Join(dir, filepath.FromSlash(h)); dir != "" {
				if _, err := os.Stat(full); err == nil {
					h = filepath.ToSlash(full)
				}
			}
			if !slices.Contains(out, h) {
				out = append(out, h)
			}
		}
	}
	add(p.Dir, p.CHeaders)
	for _, c := range p.CPackages {
		add(c.Dir, c.Headers)
	}
	return out
}

// Returns the C compiler flag [f] of the project or package in [dir],
// with an include or library folder made absolute.
func absFlag(dir, f string) string {
	for _, prefix := range []string{"-I", "-L"} {
		if d, ok := strings.CutPrefix(f, prefix); ok && !filepath.IsAbs(d) {
			return prefix + filepath.Join(dir, filepath.FromSlash(d))
		}
	}
	return f
}

// Returns the C code of the project file and of the packages, with paths
// made absolute, for the C compiler.
//
// A package's sources are compiled on their own, with its flags only. Its
// -I, -D, -U and -L flags also reach the program's own C, which includes
// the package's headers, and its libraries and frameworks are linked.
//
// The C of each standard library module and package goes into a
// [cc.Native] of its own, which the build leaves out when no code the
// program runs calls its extern functions. A package stays whenever that
// can't be told: when it exports symbols or keeps host sources, when the
// project has C sources of its own, which may call it, and when no extern
// function could reach it.
func (p *Program) CCOptions() cc.Options {
	opts := cc.Options{Libs: p.CLibs, Frameworks: p.CFrameworks, Target: p.Target, VexDebug: p.Debug}
	for _, s := range p.CSources {
		opts.Sources = append(opts.Sources, filepath.Join(p.Dir, filepath.FromSlash(s)))
	}
	for _, s := range p.CHost {
		opts.HostSources = append(opts.HostSources, filepath.Join(p.Dir, filepath.FromSlash(s)))
	}
	opts.Exports = slices.Clip(p.CExports)
	for _, f := range p.CFlags {
		// Include and library folders are relative to the project.
		opts.Flags = append(opts.Flags, absFlag(p.Dir, f))
	}
	symbols := p.packageSymbols()
	for _, c := range p.CPackages {
		pkg := cc.Package{Name: c.Name, Dir: c.Dir}
		for _, s := range c.Sources {
			pkg.Sources = append(pkg.Sources, filepath.Join(c.Dir, filepath.FromSlash(s)))
		}
		for _, s := range c.Host {
			pkg.Host = append(pkg.Host, filepath.Join(c.Dir, filepath.FromSlash(s)))
		}
		for _, e := range c.Exports {
			if !slices.Contains(opts.Exports, e) {
				opts.Exports = append(slices.Clip(opts.Exports), e)
			}
		}
		for _, f := range c.Flags {
			f = absFlag(c.Dir, f)
			pkg.Flags = append(pkg.Flags, f)
			if len(f) > 2 && strings.Contains("IDUL", f[1:2]) && !slices.Contains(opts.Flags, f) {
				opts.Flags = append(slices.Clip(opts.Flags), f)
			}
		}
		syms := symbols[c.pkg]
		if c.pkg == nil || len(syms) == 0 || len(c.Host)+len(c.Exports)+len(p.CSources)+len(p.CHost) > 0 {
			for _, l := range c.Libs {
				if !slices.Contains(opts.Libs, l) {
					opts.Libs = append(slices.Clip(opts.Libs), l)
				}
			}
			for _, f := range c.Frameworks {
				if !slices.Contains(opts.Frameworks, f) {
					opts.Frameworks = append(slices.Clip(opts.Frameworks), f)
				}
			}
			opts.Packages = append(opts.Packages, pkg)
			continue
		}
		opts.Natives = append(opts.Natives, &cc.Native{Name: "package:" + c.Name, Symbols: syms,
			Packages: []cc.Package{pkg}, Libs: slices.Clip(c.Libs), Frameworks: slices.Clip(c.Frameworks)})
	}
	for _, m := range p.Modules {
		if !m.std {
			continue
		}
		n := &cc.Native{Name: m.Path, Symbols: externSymbols(m)}
		switch {
		case m.Name == "compress":
			n.Libraries = append(n.Libraries, compressLibrary())
		case m.Name == "crypto":
			p.addCrypto(n)
		case slices.Contains(hardwareModules, m.Name):
			addC(n, "std/"+m.Name)
		case m.Name == "net":
			p.addNet(n)
		case m.Name == "process":
			addC(n, "std/process")
			if p.Target.OS == "windows" {
				// The loop waits for a child's streams through sockets.
				n.LinkArgs = append(n.LinkArgs, "-lws2_32")
			}
		case m.Name == "sqlite":
			n.Libraries = append(n.Libraries, sqliteLibrary())
		case m.Name == "storage":
			p.addStorage(&opts)
			continue
		case slices.Contains(mcuModules, m.Name):
			opts.MCUModules = append(opts.MCUModules, m.Name)
			continue
		default:
			continue
		}
		opts.Natives = append(opts.Natives, n)
	}
	return opts
}

// Returns the C names of the extern functions the files of [m] declare
// and of the functions that release its extern types.
func externSymbols(m *Module) []string {
	var out []string
	for _, t := range m.Trees {
		for _, d := range t.Decls {
			name := ""
			switch d := d.(type) {
			case *ast.FuncDecl:
				if d.Extern {
					name = d.CName
					if name == "" {
						name = d.Name.Name
					}
				}
			case *ast.ExternTypeDecl:
				name = d.Release
			}
			if name != "" && !slices.Contains(out, name) {
				out = append(out, name)
			}
		}
	}
	return out
}

// Returns, for each package with C code, the C names of the extern
// functions whose definitions it may hold: those declared by the modules
// of the package and of the packages and project that depend on it.
func (p *Program) packageSymbols() map[*Package][]string {
	out := map[*Package][]string{}
	if len(p.CPackages) == 0 {
		return out
	}
	for _, m := range p.Modules {
		if m.std || m.scope == nil {
			continue
		}
		syms := externSymbols(m)
		if len(syms) == 0 {
			continue
		}
		reach := map[*Package]bool{}
		var walk func(deps map[string]*Package)
		walk = func(deps map[string]*Package) {
			for _, d := range deps {
				if d != nil && !reach[d] {
					reach[d] = true
					walk(d.Deps)
				}
			}
		}
		if pkg := m.scope.pkg; pkg != nil {
			reach[pkg] = true
		}
		walk(m.scope.deps)
		for _, c := range p.CPackages {
			if c.pkg == nil || !reach[c.pkg] {
				continue
			}
			for _, s := range syms {
				if !slices.Contains(out[c.pkg], s) {
					out[c.pkg] = append(out[c.pkg], s)
				}
			}
		}
	}
	return out
}

// The standard library modules that reach devices through C files of
// their own.
var hardwareModules = []string{"gpio", "i2c", "serial", "spi"}

// The standard library modules that drive a microcontroller's own
// hardware, which other builds reject.
var mcuModules = []string{"mmio", "rp2040"}

// Adds the `.c` files of the standard library folder [dir] to [n].
func addC(n *cc.Native, dir string) {
	entries, _ := fs.ReadDir(stdFS, dir)
	for _, e := range entries {
		if path.Ext(e.Name()) == ".c" {
			text, _ := fs.ReadFile(stdFS, dir+"/"+e.Name())
			n.Files = append(n.Files, cc.File{Name: e.Name(), Text: text})
		}
	}
}

// Adds what `vex:crypto` builds on to [n]: Monocypher's sources, the
// code that reaches the system's own cryptography library (CryptoKit
// through Swift on Apple systems, CNG on Windows), and that library. The
// program's C reaches them through the vxc_ functions and Monocypher's
// crypto_ ones.
func (p *Program) addCrypto(n *cc.Native) {
	n.Symbols = append(n.Symbols, "vxc_*", "crypto_*")
	for _, dir := range []string{"std/crypto", "std/crypto/monocypher"} {
		entries, _ := fs.ReadDir(stdFS, dir)
		for _, e := range entries {
			ext := path.Ext(e.Name())
			if ext == ".c" || ext == ".h" || ext == ".swift" && p.Target.Apple() {
				text, _ := fs.ReadFile(stdFS, dir+"/"+e.Name())
				n.Files = append(n.Files, cc.File{Name: e.Name(), Text: text})
			}
		}
	}
	switch p.Target.OS {
	case "macos", "ios":
		n.LinkArgs = append(n.LinkArgs, "-framework", "Security", "-framework", "CoreFoundation")
	case "linux", "android":
		n.LinkArgs = append(n.LinkArgs, "-lcrypto")
	case "windows":
		n.LinkArgs = append(n.LinkArgs, "-lbcrypt")
	}
}

// Adds what `vex:net` builds on to [n]: its C file and the system's
// sockets and TLS libraries.
func (p *Program) addNet(n *cc.Native) {
	addC(n, "std/net")
	switch p.Target.OS {
	case "macos", "ios":
		n.LinkArgs = append(n.LinkArgs, "-framework", "Security", "-framework", "CoreFoundation")
	case "windows":
		n.LinkArgs = append(n.LinkArgs, "-lws2_32", "-lsecur32", "-lcrypt32", "-lncrypt")
	default:
		n.LinkArgs = append(n.LinkArgs, "-lssl", "-lcrypto")
	}
}

// Returns the warnings of every file, each marked with its file.
func (p *Program) Warnings() diag.List {
	var out diag.List
	for _, m := range p.Modules {
		for i, t := range m.Trees {
			for _, w := range t.Warnings {
				w.File = m.Files[i]
				out = append(out, w)
			}
		}
	}
	return out
}

// Loads the program at [target]: a project folder with a project file, or
// a single `.vx` file. On errors the result is a [diag.List] when the
// problems are in source files.
func Load(target string) (*Program, error) { return LoadWith(target, Options{}) }

// Loads the program at [target] like [Load], with its tests.
func LoadTests(target string) (*Program, error) { return LoadWith(target, Options{Tests: true}) }

// Loads the program at [target] like [Load], with the choices in [opts].
func LoadWith(target string, opts Options) (*Program, error) {
	abs, err := filepath.Abs(target)
	if err != nil {
		return nil, err
	}
	isDir := false
	if _, ok := opts.Overlay[abs]; !ok {
		info, err := os.Stat(abs)
		if err != nil {
			return nil, err
		}
		isDir = info.IsDir()
	}
	volume := filepath.VolumeName(abs) + string(filepath.Separator)
	// Another build may be replacing a generated file the program reads.
	fsys := fsretry.FS(os.DirFS(volume))
	if len(opts.Overlay) > 0 {
		fsys = newOverlay(fsys, volume, opts.Overlay)
	}
	rel := filepath.ToSlash(strings.TrimPrefix(abs, volume))
	opts.volume = filepath.ToSlash(volume)
	if opts.TestDir != "" {
		dir, err := filepath.Abs(opts.TestDir)
		if err != nil {
			return nil, err
		}
		opts.testDir = filepath.ToSlash(strings.TrimPrefix(dir, volume))
	}
	if opts.TestFile != "" {
		file, err := filepath.Abs(opts.TestFile)
		if err != nil {
			return nil, err
		}
		opts.testFile = filepath.ToSlash(strings.TrimPrefix(file, volume))
	}
	prog, err := loadFS(fsys, rel, target, isDir, opts)
	if prog != nil && isDir && !prog.Bench {
		prog.Dir = abs
	}
	return prog, err
}

// Loads a program from [fsys]. [root] is the folder or file within [fsys],
// and [shown] is how file names start in messages.
func LoadFS(fsys fs.FS, root, shown string, isDir bool) (*Program, error) {
	return loadFS(fsys, root, shown, isDir, Options{})
}

// Loads a program from [fsys] like [LoadFS], with its tests when [tests]
// is set.
func LoadTestsFS(fsys fs.FS, root, shown string, isDir bool) (*Program, error) {
	return loadFS(fsys, root, shown, isDir, Options{Tests: true})
}

func loadFS(fsys fs.FS, root, shown string, isDir bool, opts Options) (*Program, error) {
	tests := opts.Tests
	l := &loader{fsys: fsys, shown: shown, modules: map[string]*Module{}, tests: tests, opts: opts}
	bench := benchPackage(fsys, root, isDir)
	switch {
	case bench != "":
		l.base = bench
		l.shown = filepath.Join(shown, "..", "..")
	case isDir:
		l.base = root
	default:
		l.base = path.Dir(root)
		l.shown = filepath.Dir(shown)
	}
	l.main = &scope{base: l.base, shown: l.shown, deps: opts.Packages, root: l.base}
	l.prog = &Program{Target: Host(), Testing: tests, Library: opts.Library, Debug: !opts.Release}
	if opts.Target != (Target{}) {
		l.prog.Target = opts.Target
	}
	var m *Module
	if isDir || bench != "" {
		proj, err := l.project(l.base)
		if err != nil {
			return nil, err
		}
		l.prog.Name = proj.Name
		l.main.name = proj.Name
		c := proj.CFor(l.prog.Target)
		l.main.threadStack = *c.ThreadStack
		l.prog.CSources, l.prog.CLibs, l.prog.CFlags, l.prog.CFrameworks = c.CSources, c.CLibs, c.CFlags, c.CFrameworks
		l.prog.CHeaders, l.prog.CHost, l.prog.CExports = c.CHeaders, c.CHost, c.CExports
		for _, src := range slices.Concat(l.prog.CSources, l.prog.CHost) {
			if _, err := fs.Stat(l.fsys, path.Join(l.base, src)); err != nil {
				return nil, fmt.Errorf("%s: C source '%s' not found", l.display(path.Join(l.base, ProjectFile)), src)
			}
		}
		l.layout(l.main)
		dir := l.main.root
		if bench != "" {
			l.prog.Bench = true
			if l.opts.volume != "" {
				l.prog.Dir = filepath.FromSlash(l.opts.volume + bench)
			}
			dir = root
		}
		if tests && bench == "" && opts.testDir != "" && opts.testDir != root {
			dir = opts.testDir
			integration := inside(dir, path.Join(root, IntegrationTestFolder))
			if !integration && (!inside(dir, l.main.root) || inside(dir, path.Join(root, "test"))) {
				return nil, fmt.Errorf("%s isn't a module folder of the project in %s", l.main.display(dir), shown)
			}
		}
		switch {
		case bench != "" && !isDir:
			m = &Module{Imports: map[*diag.File]map[string]*Import{}, dir: path.Dir(root), scope: l.main}
			l.modules[m.dir] = m
			l.prog.Modules = append(l.prog.Modules, m)
			if err := l.addFile(m, root, l.main.display(root)); err != nil {
				return nil, err
			}
		default:
			m = l.folder(dir, nil, l.main)
		}
		if m != nil && len(m.Files) == 0 {
			return nil, fmt.Errorf("no .vx files in %s", l.main.display(dir))
		}
		if m != nil && tests && bench == "" && !m.IntegrationTest() {
			l.mirroredTests(m)
		}
	} else {
		m = &Module{Imports: map[*diag.File]map[string]*Import{}, dir: l.base, scope: l.main}
		l.modules[l.base] = m
		l.prog.Modules = append(l.prog.Modules, m)
		if err := l.addFile(m, root, shown); err != nil {
			return nil, err
		}
	}
	if m == nil {
		return nil, l.errs
	}
	m.Root = true
	m.Name = "main"
	l.prog.Root = m
	for i := 0; i < len(l.prog.Modules); i++ {
		l.resolveImports(l.prog.Modules[i])
	}
	if l.modules["vex:"+CoreName] == nil {
		l.resolveImports(l.stdModule(CoreName, nil))
	}
	// Bench programs, like tests, may use test support.
	if !l.tests && !l.prog.Bench {
		l.checkTestOnly()
	}
	l.takeTests()
	for i, m := range l.prog.Modules {
		for _, f := range m.Files {
			f.Module = i
		}
	}
	if len(l.errs) > 0 {
		return l.prog, l.errs
	}
	return l.prog, nil
}

type loader struct {
	fsys    fs.FS
	base    string
	shown   string
	modules map[string]*Module
	prog    *Program
	errs    diag.List
	tests   bool
	opts    Options

	// The project's own files, and the scope of each package loaded.
	main     *scope
	packages map[*Package]*scope

	// The path in [fsys] of each file read.
	paths map[*diag.File]string

	// The sections the packages of the build own, by package.
	owners *ownerIndex
}

// Returns the sections the packages [pkgs] own, directly or through the
// packages they use, reading their project files from the loader's
// files.
func (l *loader) sectionOwners(pkgs map[string]*Package) (map[string]string, diag.List) {
	if l.owners == nil {
		l.owners = newOwnerIndex(func(file string) ([]byte, error) {
			return fs.ReadFile(l.fsys, strings.TrimPrefix(filepath.ToSlash(file), l.opts.volume))
		})
	}
	return l.owners.owners(pkgs)
}

// Reports whether [m] may become test support by importing vex:testing: a
// module of a package other than its root module and its lib/src modules,
// such as package:ui/testing.
func (m *Module) testSupport() bool {
	return m.scope != nil && !m.std && !m.Root && !m.private
}

// Reports an error for each import or export of a test-only module by a
// module that isn't one, in a build that isn't for tests.
func (l *loader) checkTestOnly() {
	for _, m := range l.prog.Modules {
		if m.testOnly {
			continue
		}
		for _, f := range m.Files {
			for _, imp := range m.Imports[f] {
				l.refuseTestOnly(imp)
			}
		}
		for _, ex := range m.Exports {
			l.refuseTestOnly(ex)
		}
	}
}

// Reports an error when [imp] names a test-only module.
func (l *loader) refuseTestOnly(imp *Import) {
	if imp.Module != nil && imp.Module.testOnly {
		l.errorAt(imp, "import it only from code that vex test builds, such as _test.vx files and test/ modules", "%s uses vex:testing, so only tests can import it", imp.Decl.Path)
	}
}

// Replaces the test blocks of the root module with their functions when
// loading tests, and removes all others.
func (l *loader) takeTests() {
	for _, m := range l.prog.Modules {
		for i, tree := range m.Trees {
			decls := tree.Decls[:0]
			for _, d := range tree.Decls {
				t, ok := d.(*ast.TestDecl)
				switch {
				case !ok:
					decls = append(decls, d)
				case l.tests && m.Root && (l.opts.testFile == "" || l.paths[m.Files[i]] == l.opts.testFile):
					t.Fn.Name.Name = fmt.Sprintf("test#%d", len(l.prog.Tests)+1)
					l.prog.Tests = append(l.prog.Tests, t.Fn)
					file := ""
					if p, ok := l.paths[m.Files[i]]; ok && l.opts.volume != "" {
						file = filepath.FromSlash(l.opts.volume + p)
					}
					l.prog.TestFiles = append(l.prog.TestFiles, file)
					decls = append(decls, t.Fn)
				}
			}
			tree.Decls = decls
		}
	}
}

// Adds to [m] the `_test.vx` files of its mirror under the project's
// `test` folder: `test/src/state` for the module in `lib/src/state`, or
// `test` itself for the root module. They belong to [m] as if they were in
// its folder, imports included.
func (l *loader) mirroredTests(m *Module) {
	rel := strings.TrimPrefix(strings.TrimPrefix(m.dir, l.main.root), "/")
	dir := path.Join(l.main.base, "test", rel)
	entries, err := fs.ReadDir(l.fsys, dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), "_test.vx") {
			p := path.Join(dir, e.Name())
			if err := l.addFile(m, p, l.main.display(p)); err != nil {
				l.errs = append(l.errs, diag.Diagnostic{Message: err.Error()})
			}
		}
	}
}

// Records the file at [p] in [fsys] as one of the program's sources when
// loading from disk.
func (l *loader) source(p string) {
	if l.opts.volume != "" {
		l.prog.Sources = append(l.prog.Sources, filepath.FromSlash(l.opts.volume+p))
	}
}

// Returns the name of a file at [p] in [fsys], as shown in messages.
func (l *loader) display(p string) string { return l.main.display(p) }

func (l *loader) addFile(m *Module, p, shown string) error {
	src, err := fs.ReadFile(l.fsys, p)
	if err != nil {
		return err
	}
	l.source(p)
	f := diag.NewFile(shown, string(src))
	if l.paths == nil {
		l.paths = map[*diag.File]string{}
	}
	l.paths[f] = p
	tree, err := parser.Parse(f)
	var list diag.List
	if errors.As(err, &list) {
		for _, d := range list {
			d.File = f
			l.errs = append(l.errs, d)
		}
	} else if err != nil {
		return err
	}
	if tree == nil {
		tree = &ast.File{}
	}
	m.Files = append(m.Files, f)
	m.Trees = append(m.Trees, tree)
	if m.paths == nil {
		m.paths = map[*diag.File]string{}
	}
	m.paths[f] = m.scope.sourcePath(p)
	return nil
}

// Loads the module in folder [dir] of scope [s], once. [imp] is the
// import that asked for it, for errors; nil for the root.
func (l *loader) folder(dir string, imp *Import, s *scope) *Module {
	if m := l.modules[dir]; m != nil {
		return m
	}
	entries, err := fs.ReadDir(l.fsys, dir)
	if err != nil {
		if imp != nil {
			hint := "check the folder name; paths are relative to the importing file"
			if strings.HasPrefix(imp.Decl.Path, "package:") {
				hint = "check the folder name inside the package"
			}
			l.errorAt(imp, hint, "no folder '%s'", imp.Decl.Path)
		}
		return nil
	}
	m := &Module{Imports: map[*diag.File]map[string]*Import{}, dir: dir, scope: s}
	m.private = s.lib && inside(dir, path.Join(s.root, "src"))
	var names []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".vx") && (!strings.HasSuffix(e.Name(), "_test.vx") || l.tests && imp == nil) {
			names = append(names, e.Name())
		}
	}
	if len(names) == 0 && imp != nil {
		l.errorAt(imp, "", "folder '%s' has no .vx files", imp.Decl.Path)
		return nil
	}
	sort.Strings(names)
	l.modules[dir] = m
	l.prog.Modules = append(l.prog.Modules, m)
	for _, n := range names {
		p := path.Join(dir, n)
		if err := l.addFile(m, p, s.display(p)); err != nil {
			l.errs = append(l.errs, diag.Diagnostic{Message: err.Error()})
		}
	}
	return m
}

// Loads standard library module [name], once.
func (l *loader) stdModule(name string, imp *Import) *Module {
	key := "vex:" + name
	if m := l.modules[key]; m != nil {
		return m
	}
	dir := "std/" + name
	entries, err := fs.ReadDir(stdFS, dir)
	if err != nil || !validStdName(name) {
		var names []string
		all, _ := fs.ReadDir(stdFS, "std")
		for _, e := range all {
			if e.Name() != CoreName {
				names = append(names, "vex:"+e.Name())
			}
		}
		l.errorAt(imp, "the standard library has "+strings.Join(names, ", "), "unknown module '%s'", imp.Decl.Path)
		return nil
	}
	m := &Module{Path: key, Name: path.Base(name), Imports: map[*diag.File]map[string]*Import{}, std: true}
	l.modules[key] = m
	l.prog.Modules = append(l.prog.Modules, m)
	type source struct{ name, text string }
	var sources []source
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".vx") {
			text, _ := fs.ReadFile(stdFS, dir+"/"+e.Name())
			sources = append(sources, source{e.Name(), string(text)})
		}
	}
	if name == "os" {
		sources = append(sources, source{"target.vx", targetSource(l.prog.Target, !l.opts.Release)})
	}
	if name == "runtime" {
		sources = append(sources, source{"version.vx", versionSource()})
	}
	for _, s := range sources {
		f := diag.NewFile(key+"/"+s.name, s.text)
		tree, err := parser.Parse(f)
		if err != nil {
			l.errs = append(l.errs, diag.Diagnostic{File: f, Message: "standard library: " + err.Error()})
			continue
		}
		m.Files = append(m.Files, f)
		m.Trees = append(m.Trees, tree)
	}
	return m
}

// The name of the standard module whose public declarations every file
// can use without importing it, such as `Iterable`.
const CoreName = "core"

// The name of the standard module that only programs built by `vex test`
// can import.
const TestingName = "testing"

// The name of the standard module that moves values between two builds
// of a program during hot reload, which only debug builds can import.
const ReloadName = "runtime/reload"

// Returns a fresh copy of the core module, for programs built without a
// loader.
func Core() (*Module, error) {
	l := &loader{modules: map[string]*Module{}, prog: &Program{Target: Host()}}
	m := l.stdModule(CoreName, nil)
	if len(l.errs) > 0 {
		return nil, l.errs
	}
	for _, f := range m.Files {
		m.Imports[f] = map[string]*Import{}
	}
	return m, nil
}

// Reports whether [m] is the core module.
func (m *Module) Core() bool { return m.std && m.Name == CoreName }

// Reports whether [m] belongs to the standard library.
func (m *Module) Std() bool { return m.std }

// Loads standard library module [name], such as `json`, on its own,
// without the modules it imports.
func LoadStd(name string) (*Module, error) {
	if !IsStd(name) {
		var names []string
		all, _ := fs.ReadDir(stdFS, "std")
		for _, e := range all {
			names = append(names, "vex:"+e.Name())
		}
		return nil, fmt.Errorf("unknown module 'vex:%s'; the standard library has %s", name, strings.Join(names, ", "))
	}
	l := &loader{modules: map[string]*Module{}, prog: &Program{Target: Host()}}
	m := l.stdModule(name, nil)
	if len(l.errs) > 0 {
		return nil, l.errs
	}
	return m, nil
}

// Reports whether folder [dir] is [base] or inside it. A [base] of "."
// holds every folder that doesn't climb out with "..".
func inside(dir, base string) bool {
	if base == "." {
		return dir != ".." && !strings.HasPrefix(dir, "../")
	}
	return dir == base || strings.HasPrefix(dir+"/", base+"/")
}

var validName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// Reports whether [name], the last part of an import's path or the key a
// file's imports are listed by, can't be written as a name in code, as
// for `".."` or `"my-lib"`. Such an import gives its names only unprefixed.
func Nameless(name string) bool {
	return !validName.MatchString(name) || lexer.IsKeyword(name)
}

// Finds the modules imported and exported by each file of [m].
func (l *loader) resolveImports(m *Module) {
	for i, tree := range m.Trees {
		f := m.Files[i]
		names := map[string]*Import{}
		m.Imports[f] = names
		for _, d := range tree.Imports {
			imp := &Import{Decl: d, File: f}
			target, name := l.resolve(m, imp)
			if target == nil {
				continue
			}
			imp.Module = target
			if d.As != nil {
				name = d.As.Name
			} else if Nameless(name) {
				// Its names come in only unprefixed, keyed by a path that
				// code can't write as a name.
				name = d.Path
			}
			if prev := names[name]; prev != nil {
				l.errorAt(imp, fmt.Sprintf("rename one: import %q as other", d.Path), "'%s' is already imported on line %d", name, prev.Decl.Pos().Line)
				continue
			}
			names[name] = imp
		}
		for _, d := range tree.Exports {
			ex := &Import{Decl: d, File: f}
			if target, _ := l.resolve(m, ex); target != nil {
				if target == m {
					l.errorAt(ex, "", "a module can't export itself")
					continue
				}
				ex.Module = target
				m.Exports = append(m.Exports, ex)
			}
		}
	}
}

// Loads the module that the import or export [imp] in module [m] names,
// and returns it with the name code uses for it by default.
func (l *loader) resolve(m *Module, imp *Import) (*Module, string) {
	d := imp.Decl
	switch {
	case d.Path == "vex:"+CoreName:
		l.errorAt(imp, "leave out the import", "%s is always available", d.Path)
	case d.Path == "vex:"+TestingName && !l.tests && !l.prog.Bench && !m.testSupport():
		l.errorAt(imp, "import it only from code that vex test builds, such as _test.vx files and test/ modules", "%s is only for tests", d.Path)
	case d.Path == "vex:"+TestingName && !l.tests && !l.prog.Bench:
		m.testOnly = true
		return l.stdModule(TestingName, imp), TestingName
	case strings.HasPrefix(d.Path, "vex:"):
		name := strings.TrimPrefix(d.Path, "vex:")
		return l.stdModule(name, imp), path.Base(name)
	case strings.HasPrefix(d.Path, "package:"):
		if m.std {
			l.errorAt(imp, "", "the standard library can only import vex: modules")
			return nil, ""
		}
		return l.packageModule(m, imp)
	case strings.Contains(d.Path, ":"):
		l.errorAt(imp, `use "vex:name" for the standard library, or a folder of this project`, "unknown import scheme in '%s'", d.Path)
	case path.IsAbs(d.Path) || strings.Contains(d.Path, "\\"):
		l.errorAt(imp, "write the folder relative to this file, with /", "import paths must be relative")
	default:
		dir := path.Join(path.Dir(path.Join(m.dir, "x")), d.Path)
		if m.std {
			l.errorAt(imp, "", "the standard library can only import vex: modules")
			return nil, ""
		}
		tests := path.Join(m.scope.base, "test")
		integration := path.Join(m.scope.base, IntegrationTestFolder)
		test := strings.HasSuffix(imp.File.Name, "_test.vx") || inside(m.dir, tests) || m.IntegrationTest() || m.Bench()
		if test && m.scope == l.main && (d.Path == "test" || strings.HasPrefix(d.Path, "test/")) {
			// Tests name the support modules in test/ from the project's
			// folder, wherever they are.
			dir = path.Join(m.scope.base, d.Path)
		}
		switch {
		case inside(dir, tests) && !test:
			l.errorAt(imp, "move the code into the package, or import it only from tests", "only tests can import '%s'", d.Path)
			return nil, ""
		case inside(dir, integration) && !m.IntegrationTest():
			l.errorAt(imp, "move the code into the package, or import it only from integration tests", "only modules in %s/ can import '%s'", IntegrationTestFolder, d.Path)
			return nil, ""
		case !l.benchImport(m, imp, m.scope, dir):
			return nil, ""
		case (inside(dir, tests) || inside(dir, integration)) && m.scope == l.main:
		case !inside(dir, m.scope.root) && !((inside(m.dir, tests) || m.IntegrationTest() || m.Bench()) && inside(dir, m.scope.base)):
			l.errorAt(imp, "", "'%s' is outside the %s", d.Path, m.scope.kind())
			return nil, ""
		}
		if dir == m.dir {
			l.errorAt(imp, "files in the same folder share their names without importing", "a module can't import its own folder")
			return nil, ""
		}
		name := path.Base(d.Path)
		target := l.folder(dir, imp, m.scope)
		if target != nil && target.Path == "" && !target.Root {
			target.Path = d.Path
			target.Name = name
		}
		return target, name
	}
	return nil, ""
}

func (l *loader) errorAt(imp *Import, hint, format string, args ...any) {
	l.errs = append(l.errs, diag.Diagnostic{
		File:    imp.File,
		Pos:     imp.Decl.PathSpan.Start,
		Len:     imp.Decl.PathSpan.End - imp.Decl.PathSpan.Start.Offset,
		Message: fmt.Sprintf(format, args...),
		Hint:    hint,
	})
}

// Reads the project file in [dir].
func (l *loader) project(dir string) (*Project, error) {
	p := path.Join(dir, ProjectFile)
	src, err := fs.ReadFile(l.fsys, p)
	if err != nil {
		return nil, fmt.Errorf("no %s in %s; create one with:\n\n[package]\nname = \"%s\"", ProjectFile, l.shown, safeName(path.Base(dir)))
	}
	l.source(p)
	f := diag.NewFile(l.display(p), string(src))
	proj, errs := ParseProjectUnchecked(f)
	owners, oerrs := l.sectionOwners(l.opts.Packages)
	errs = append(append(errs, oerrs...), proj.checkSections(owners, owners)...)
	if len(errs) > 0 {
		return nil, errs
	}
	return proj, nil
}

// Returns [s] made into a valid package name.
func safeName(s string) string {
	s = regexp.MustCompile(`[^A-Za-z0-9_]`).ReplaceAllString(s, "_")
	if s == "" || s[0] >= '0' && s[0] <= '9' {
		s = "app_" + s
	}
	return s
}

// Returns the names of the standard library's modules, such as `json`.
func StdModules() []string {
	var names []string
	all, _ := fs.ReadDir(stdFS, "std")
	for _, e := range all {
		if e.IsDir() {
			names = append(names, e.Name())
			subs, _ := fs.ReadDir(stdFS, "std/"+e.Name())
			for _, sub := range subs {
				if sub.IsDir() && hasVx("std/"+e.Name()+"/"+sub.Name()) {
					names = append(names, e.Name()+"/"+sub.Name())
				}
			}
		}
	}
	return names
}

// Reports whether the standard library folder [dir] holds Vex sources,
// making it a module rather than C its parent module builds on.
func hasVx(dir string) bool {
	entries, _ := fs.ReadDir(stdFS, dir)
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".vx") {
			return true
		}
	}
	return false
}

// Reports whether [name] can name a standard module: a name, or a module
// nested in another as in `runtime/reload`.
func validStdName(name string) bool {
	parent, sub, nested := strings.Cut(name, "/")
	if nested {
		return validName.MatchString(parent) && validName.MatchString(sub) && hasVx("std/"+name)
	}
	return validName.MatchString(name)
}

// Reports whether the standard library has a module called [name].
func IsStd(name string) bool {
	if !validStdName(name) {
		return false
	}
	_, err := fs.Stat(stdFS, "std/"+name)
	return err == nil
}
