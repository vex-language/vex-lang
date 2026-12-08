package main

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing/fstest"

	"github.com/vex-language/vex-lang/compiler/doc"
	"github.com/vex-language/vex-lang/compiler/modules"
	"github.com/vex-language/vex-lang/compiler/types"
)

const docHelp = `Flags:
  -o dir            where to write the HTML pages (default: doc)
  --text            print to the terminal instead of writing HTML
  --json            print the pub API as JSON, as vex build --emit-api - does

With a name, such as Point, Point.x or models.User, prints that
declaration's signature and doc comment, like --text does.

The program is a .vx file, a project folder, or a standard library module
such as vex:json. Only pub declarations are documented, except in a root
module that has none, such as a program of one file, where all are.
`

func runDoc(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("doc", flag.ContinueOnError)
	fs.SetOutput(stderr)
	out := fs.String("o", "doc", "folder for the HTML pages")
	text := fs.Bool("text", false, "print to the terminal")
	jsonOut := fs.Bool("json", false, "print the pub API as JSON")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "Usage: vex doc [file, folder or vex:module] [name] [-o dir] [--text]")
		fmt.Fprintln(stderr, "       vex doc --json [file, folder or vex:module]")
	}
	var rest []string
	for len(args) > 0 {
		if err := fs.Parse(args); err != nil {
			return exitUsage
		}
		if fs.NArg() == 0 {
			break
		}
		rest = append(rest, fs.Arg(0))
		args = fs.Args()[1:]
	}
	path, name := ".", ""
	switch {
	case len(rest) == 1 && isProgram(rest[0]):
		path = rest[0]
	case len(rest) == 1:
		name = rest[0]
	case len(rest) == 2:
		path, name = rest[0], rest[1]
	case len(rest) > 2:
		fs.Usage()
		return exitUsage
	}
	if *jsonOut {
		if name != "" || *text || fsSet(fs, "o") {
			fmt.Fprintln(stderr, "vex: --json prints the whole API, so it takes only a file, folder or vex:module")
			return exitUsage
		}
		return emitAPIFile(path, "-", stdout, stderr)
	}
	mods, code := loadDocs(path, stderr)
	if code != exitOK {
		return code
	}
	set := doc.NewSet(mods, stderr)
	switch {
	case name != "":
		d := set.Find(name)
		if d == nil {
			fmt.Fprintf(stderr, "vex doc: no public declaration called '%s' in %s\n", name, path)
			return exitError
		}
		doc.WriteText(stdout, d)
	case *text:
		for i, m := range mods {
			if i > 0 {
				fmt.Fprintln(stdout)
			}
			doc.WriteModuleText(stdout, m)
		}
	default:
		if _, err := set.WriteHTML(*out); err != nil {
			fmt.Fprintf(stderr, "vex: %v\n", err)
			return exitError
		}
		noun := "modules"
		if len(mods) == 1 {
			noun = "module"
		}
		fmt.Fprintf(stdout, "Wrote the documentation of %d %s to %s\n", len(mods), noun, filepath.Join(*out, "index.html"))
	}
	return exitOK
}

// Reports whether [arg] names a program to document rather than a
// declaration: a standard library module, a .vx file or a folder.
func isProgram(arg string) bool {
	if strings.HasPrefix(arg, "vex:") || strings.HasSuffix(arg, ".vx") {
		return true
	}
	_, err := os.Stat(arg)
	return err == nil
}

// Loads the documentation of the modules at [path], reporting problems
// to [stderr]. Returns the exit code to use when it fails.
func loadDocs(path string, stderr io.Writer) ([]*doc.Module, int) {
	if name, ok := strings.CutPrefix(path, "vex:"); ok {
		m, err := modules.LoadStd(name)
		if err != nil {
			return nil, report(nil, err, stderr)
		}
		// Checked as part of a program, for the types it infers.
		src := fmt.Sprintf("import %q\nfn main() {}\n", path)
		if prog, err := modules.LoadFS(fstest.MapFS{"main.vx": {Data: []byte(src)}}, "main.vx", "main.vx", false); err == nil {
			if info, err := types.CheckProgram(prog); err == nil {
				for _, checked := range prog.Modules {
					if checked.Path == path {
						return []*doc.Module{doc.FromModuleWith(checked, false, info)}, exitOK
					}
				}
			}
		}
		return []*doc.Module{doc.FromModule(m, false)}, exitOK
	}
	prog, err := modules.Load(path)
	if err != nil {
		return nil, report(nil, err, stderr)
	}
	// A program with type errors is still documented, without the types
	// the checker infers.
	info, err := types.CheckProgram(prog)
	if err != nil {
		info = nil
	}
	return doc.FromProgramWith(prog, info), exitOK
}

// Reports whether flag [name] of [fs] was given.
func fsSet(fs *flag.FlagSet, name string) bool {
	given := false
	fs.Visit(func(f *flag.Flag) { given = given || f.Name == name })
	return given
}

// Writes the API description of the program at [path] to the file [out],
// or to [stdout] when it is "-". Unlike the documentation, it needs a
// program without errors, since its types must be exact.
func emitAPIFile(path, out string, stdout, stderr io.Writer) int {
	var mods []*doc.Module
	if strings.HasPrefix(path, "vex:") {
		var code int
		if mods, code = loadDocs(path, stderr); code != exitOK {
			return code
		}
	} else {
		prog, info, code := loadWith(modules.Options{Library: true}, path, stderr)
		if code != exitOK {
			return code
		}
		mods = doc.FromProgramWith(prog, info)
	}
	pkg := path
	if len(mods) > 0 && mods[0].Path == "" {
		pkg = mods[0].Name
	}
	api := doc.NewSet(mods, io.Discard).API(pkg)
	if out == "-" {
		if err := doc.WriteAPI(stdout, api); err != nil {
			fmt.Fprintf(stderr, "vex: %v\n", err)
			return exitError
		}
		return exitOK
	}
	var b bytes.Buffer
	if err := doc.WriteAPI(&b, api); err != nil {
		fmt.Fprintf(stderr, "vex: %v\n", err)
		return exitError
	}
	if dir := filepath.Dir(out); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			fmt.Fprintf(stderr, "vex: %v\n", err)
			return exitError
		}
	}
	if err := os.WriteFile(out, b.Bytes(), 0o644); err != nil {
		fmt.Fprintf(stderr, "vex: %v\n", err)
		return exitError
	}
	return exitOK
}
