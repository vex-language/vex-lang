package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/vex-language/vex-lang/compiler/extensions"
	"github.com/vex-language/vex-lang/compiler/modules"
)

const newHelp = `Creates a project in a new folder, named after its last part, ready for
vex run, vex test and vex build:

  myapp/
    package.toml      the package name and version
    main.vx           fn main() and a function it calls
    main_test.vx      a test of that function, run by vex test
    README.md
    .gitignore        the program vex build writes, and doc/

The folder becomes a git repository with nothing committed, as cargo new
makes it, unless git isn't installed, the folder is already inside a git
repository, or --no-git is given.

With --lib it creates a package for other projects to import with
import "package:<name>": <name>.vx holds a pub function and <name>_test.vx
its test, with no main.

With --template <name>, or the shorthand flag a template declares, such as
--app for --template app, it creates the project from a template of an
extension installed in the SDK (see vex help). Files ending in .tmpl lose
the suffix, and {{name}} in file names and text becomes the package name,
{{Name}} the same in title case with spaces (my_notes becomes My Notes), and
{{<param>}} the value of each parameter the template declares, set with
--<param> <value> or else its default. A template without a .gitignore of
its own gets the one a program has.

The folder may exist only when it is empty.

Flags:
  --lib             create a package instead of a program
  --template name   create the project from an extension's template
  --no-git          don't make the project a git repository
`

func runNew(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("new", flag.ContinueOnError)
	fs.SetOutput(stderr)
	lib := fs.Bool("lib", false, "create a package instead of a program")
	template := fs.String("template", "", "create the project from an extension's template")
	noGit := fs.Bool("no-git", false, "don't make the project a git repository")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "Usage: vex new [--lib | --template name | --<template flag>] [--<param> value]... [--no-git] <name>")
	}
	// The installed extensions' template flags and params.
	set := loadExtensions()
	flags := map[string]*bool{}
	params := map[string]bool{}
	if set.Err() == nil {
		for _, e := range set.List {
			for _, t := range e.Templates {
				if t.Flag != "" {
					flags[t.Flag] = fs.Bool(t.Flag, false, t.Summary)
				}
				for _, p := range t.Params {
					if !params[p.Name] {
						params[p.Name] = true
						fs.String(p.Name, "", p.Help)
					}
				}
			}
		}
	}
	if _, ok := flags["app"]; !ok && set.Err() == nil && wantsApp(args) {
		fmt.Fprintln(stderr, "vex: vex new --app makes an app with Vex UI, which isn't installed in this vex.\n"+
			"Vex UI is in preview; see https://ui.vexlang.org/docs/get-started/install#before-the-first-release")
		return exitUsage
	}
	// Accept the flags after the name too: vex new mylib --lib.
	var names []string
	for len(args) > 0 {
		if err := fs.Parse(args); err != nil {
			if set.Err() != nil {
				reportExtensions(set, stderr)
			}
			return exitUsage
		}
		if fs.NArg() == 0 {
			break
		}
		names = append(names, fs.Arg(0))
		args = fs.Args()[1:]
	}
	if len(names) != 1 {
		fs.Usage()
		return exitUsage
	}
	// The kind of project: a program, --lib, or a template.
	var chosen []string
	if *lib {
		chosen = append(chosen, "--lib")
	}
	if *template != "" {
		chosen = append(chosen, "--template "+*template)
	}
	for f, on := range flags {
		if *on {
			chosen = append(chosen, "--"+f)
		}
	}
	if len(chosen) > 1 {
		slices.Sort(chosen)
		fmt.Fprintf(stderr, "vex: choose one kind of project, not %s\n", strings.Join(chosen, " and "))
		return exitUsage
	}
	given := map[string]string{}
	fs.Visit(func(f *flag.Flag) {
		if params[f.Name] {
			given[f.Name] = f.Value.String()
		}
	})
	var ext *extensions.Extension
	var tmpl *extensions.Template
	switch {
	case *template != "":
		if set.Err() != nil {
			return reportExtensions(set, stderr)
		}
		if ext, tmpl = set.Template(*template, false); tmpl == nil {
			fmt.Fprintf(stderr, "vex: no installed extension has the template '%s'\nRun 'vex help new' for the templates.\n", *template)
			return exitUsage
		}
	case len(chosen) == 1 && !*lib:
		ext, tmpl = set.Template(strings.TrimPrefix(chosen[0], "--"), true)
	}
	if tmpl == nil {
		for p := range given {
			fmt.Fprintf(stderr, "vex: --%s belongs to an extension's template; choose the template too, as in vex help new\n", p)
			return exitUsage
		}
	}
	dir := filepath.Clean(names[0])
	name := filepath.Base(dir)
	if !modules.ValidPackageName(name) {
		fmt.Fprintf(stderr, "vex: '%s' isn't a valid package name; use letters, digits and _, not starting with a digit or being a keyword, such as %s\n", name, suggestName(name))
		return exitUsage
	}
	var vals map[string]string
	if tmpl != nil {
		if ext.Err != nil {
			fmt.Fprintf(stderr, "vex: %v\n", ext.Err)
			return exitError
		}
		var err error
		if vals, err = tmpl.Values(name, given); err != nil {
			fmt.Fprintf(stderr, "vex: %v\n", err)
			return exitUsage
		}
	}
	existed := false
	if info, err := os.Stat(dir); err == nil {
		if !info.IsDir() {
			fmt.Fprintf(stderr, "vex: %s already exists and isn't a folder\n", dir)
			return exitError
		}
		if entries, err := os.ReadDir(dir); err != nil || len(entries) > 0 {
			fmt.Fprintf(stderr, "vex: %s already exists and isn't empty; choose another name\n", dir)
			return exitError
		}
		existed = true
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		fmt.Fprintf(stderr, "vex: %v\n", err)
		return exitError
	}
	if tmpl != nil {
		if err := ext.Copy(tmpl, dir, vals); err != nil {
			// Leave no half-made project behind.
			if existed {
				entries, _ := os.ReadDir(dir)
				for _, e := range entries {
					os.RemoveAll(filepath.Join(dir, e.Name()))
				}
			} else {
				os.RemoveAll(dir)
			}
			fmt.Fprintf(stderr, "vex: %v\n", err)
			return exitError
		}
		ignore := filepath.Join(dir, ".gitignore")
		if _, err := os.Lstat(ignore); os.IsNotExist(err) {
			if err := os.WriteFile(ignore, []byte(programIgnore(name)), 0o644); err != nil {
				fmt.Fprintf(stderr, "vex: %v\n", err)
				return exitError
			}
		}
		if !*noGit {
			initGit(dir, stderr)
		}
		fmt.Fprintf(stdout, "Created %s in %s from the template '%s' of %s\n\n  cd %s\n  vex run\n", name, dir, tmpl.Name, ext.Name, dir)
		return exitOK
	}
	for _, f := range projectFiles(name, *lib) {
		if err := os.WriteFile(filepath.Join(dir, f.name), []byte(f.text), 0o644); err != nil {
			fmt.Fprintf(stderr, "vex: %v\n", err)
			return exitError
		}
	}
	if !*noGit {
		initGit(dir, stderr)
	}
	kind, next := "program", "vex run"
	if *lib {
		kind, next = "package", "vex test"
	}
	fmt.Fprintf(stdout, "Created the %s %s in %s\n\n  cd %s\n  %s\n", kind, name, dir, dir, next)
	return exitOK
}

// Returns a valid package name made from [name], for messages.
func suggestName(name string) string {
	var b strings.Builder
	for _, r := range name {
		if r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	s := b.String()
	if !modules.ValidPackageName(s) {
		s = "my_" + s
	}
	return s
}

// Returns the package.toml of a new project named [name] made by
// toolchain [version]. A release asks for itself or newer in the `vex`
// key; a dev build asks for nothing, since its release isn't out yet.
func newManifest(name, version string) string {
	s := fmt.Sprintf("[package]\nname = %q\nversion = \"0.1.0\"\n", name)
	if !strings.ContainsAny(version, "-+") {
		if _, ok := modules.ParseSemVer(version); ok {
			s += fmt.Sprintf("vex = \">=%s\"\n", version)
		}
	}
	return s
}

// A file of a new project.
type newFile struct{ name, text string }

// Returns the files of a new project named [name]: a program, or a
// package when [lib] is set.
func projectFiles(name string, lib bool) []newFile {
	manifest := newManifest(name, modules.Version())
	if lib {
		return []newFile{
			{"package.toml", manifest},
			{name + ".vx", `/// Returns a greeting for [name].
pub fn greet(name: string) -> string => "Hello, {name}!"
`},
			{name + "_test.vx", `test "greets by name" {
    expect(greet("Ann") == "Hello, Ann!")
}
`},
			{"README.md", fmt.Sprintf(`# %[1]s

A Vex package. Add it to a project with `+"`vex get`"+` and the repository's URL,
then import it:

`+"```swift"+`
import "package:%[1]s"

fn main() {
    println(%[1]s.greet("Ann"))
}
`+"```"+`

Run its tests with `+"`vex test`"+`.
`, name)},
			{".gitignore", "# Documentation written by vex doc\n/doc/\n"},
		}
	}
	return []newFile{
		{"package.toml", manifest},
		{"main.vx", `/// Returns a greeting for [name].
fn greet(name: string) -> string => "Hello, {name}!"

fn main() {
    println(greet("world"))
}
`},
		{"main_test.vx", `test "greets by name" {
    expect(greet("Ann") == "Hello, Ann!")
}
`},
		{"README.md", fmt.Sprintf(`# %[1]s

A Vex program.

`+"```sh"+`
vex run      # compile and run
vex test     # run the tests
vex build    # build the program %[1]s
`+"```"+`
`, name)},
		{".gitignore", programIgnore(name)},
	}
}

// Returns the .gitignore of a new program named [name], naming what vex
// build and vex doc write into the project.
func programIgnore(name string) string {
	return fmt.Sprintf(`# The program vex build writes, and with --debug its C and debug information
/%[1]s
/%[1]s.exe
/%[1]s.c
/%[1]s.dSYM/

# Libraries vex build --shared and --archive write, with their headers
/lib%[1]s.a
/lib%[1]s-host.a
/lib%[1]s.so
/lib%[1]s.dylib
/%[1]s.dll
/%[1]s.h

# Documentation written by vex doc
/doc/
`, name)
}

// The variables that would point git at another repository than the one
// [initGit] makes.
var gitRepoEnv = []string{
	"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY",
	"GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_COMMON_DIR", "GIT_NAMESPACE",
}

// Makes the new project in [dir] a git repository, as cargo new does,
// unless git is missing or [dir] is already inside a repository. It never
// commits; a failure is only a warning, since the project is made.
func initGit(dir string, stderr io.Writer) {
	git, err := exec.LookPath("git")
	if err != nil {
		return
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return
	}
	env := slices.DeleteFunc(os.Environ(), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return slices.Contains(gitRepoEnv, name)
	})
	check := exec.Command(git, "rev-parse", "--git-dir")
	check.Dir, check.Env = filepath.Dir(abs), env
	if check.Run() == nil {
		return
	}
	cmd := exec.Command(git, "init", "--quiet", abs)
	cmd.Dir, cmd.Env = abs, env
	if out, err := cmd.CombinedOutput(); err != nil {
		fmt.Fprintf(stderr, "vex: warning: couldn't make %s a git repository: %s\n", dir, strings.TrimSpace(string(out)))
	}
}

// Reports whether [args] ask for an app with -app or --app, the way the
// flag package reads a bool flag.
func wantsApp(args []string) bool {
	for _, a := range args {
		if a == "--" {
			return false
		}
		name, value, hasValue := strings.Cut(strings.TrimLeft(a, "-"), "=")
		if !strings.HasPrefix(a, "-") || name != "app" {
			continue
		}
		if !hasValue {
			return true
		}
		if b, err := strconv.ParseBool(value); err == nil && b {
			return true
		}
	}
	return false
}
