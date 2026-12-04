package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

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

With --lib it creates a package for other projects to import with
import "package:<name>": <name>.vx holds a pub function and <name>_test.vx
its test, with no main.

The folder may exist only when it is empty.

Flags:
  --lib             create a package instead of a program
`

func runNew(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("new", flag.ContinueOnError)
	fs.SetOutput(stderr)
	lib := fs.Bool("lib", false, "create a package instead of a program")
	fs.Usage = func() { fmt.Fprintln(stderr, "Usage: vex new [--lib] <name>") }
	// Accept the flag after the name too: vex new mylib --lib.
	var names []string
	for len(args) > 0 {
		if err := fs.Parse(args); err != nil {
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
	dir := filepath.Clean(names[0])
	name := filepath.Base(dir)
	if !modules.ValidPackageName(name) {
		fmt.Fprintf(stderr, "vex: '%s' isn't a valid package name; use letters, digits and _, not starting with a digit or being a keyword, such as %s\n", name, suggestName(name))
		return exitUsage
	}
	if info, err := os.Stat(dir); err == nil {
		if !info.IsDir() {
			fmt.Fprintf(stderr, "vex: %s already exists and isn't a folder\n", dir)
			return exitError
		}
		if entries, err := os.ReadDir(dir); err != nil || len(entries) > 0 {
			fmt.Fprintf(stderr, "vex: %s already exists and isn't empty; choose another name\n", dir)
			return exitError
		}
	}
	files := projectFiles(name, *lib)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		fmt.Fprintf(stderr, "vex: %v\n", err)
		return exitError
	}
	for _, f := range files {
		if err := os.WriteFile(filepath.Join(dir, f.name), []byte(f.text), 0o644); err != nil {
			fmt.Fprintf(stderr, "vex: %v\n", err)
			return exitError
		}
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
		{".gitignore", fmt.Sprintf(`# The program vex build writes, and with --debug its C and debug information
/%[1]s
/%[1]s.exe
/%[1]s.c
/%[1]s.dSYM/

# Documentation written by vex doc
/doc/
`, name)},
	}
}
