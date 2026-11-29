package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/vex-language/vex-lang/compiler/diag"
	"github.com/vex-language/vex-lang/compiler/format"
)

const fmtHelp = `Flags:
  --check           list the files that aren't formatted, and change nothing;
                    exits with 1 if there are any

Formats .vx files in the one Vex style, rewriting them in place. A folder
is formatted with every .vx file inside it, skipping folders whose names
start with a dot; with no paths, the current folder is. With -, the source
is read from standard input and the result printed.

The style: four spaces per indentation level, one space around binary
operators, after commas and colons and inside braces, and none inside
parentheses and brackets. Line breaks stay where they are, runs of blank
lines become one, and blank lines at the start and end of a block go.
Comments are kept.
`

// The standard input of `vex fmt -`, replaced in tests.
var stdin io.Reader = os.Stdin

func runFmt(args []string, stdout, stderr io.Writer) int {
	fl := flag.NewFlagSet("fmt", flag.ContinueOnError)
	fl.SetOutput(stderr)
	check := fl.Bool("check", false, "list unformatted files")
	fl.Usage = func() { fmt.Fprintln(stderr, "Usage: vex fmt [--check] [files or folders | -]") }
	var paths []string
	for len(args) > 0 {
		if err := fl.Parse(args); err != nil {
			return exitUsage
		}
		if fl.NArg() == 0 {
			break
		}
		paths = append(paths, fl.Arg(0))
		args = fl.Args()[1:]
	}
	if len(paths) == 1 && paths[0] == "-" {
		return fmtStdin(*check, stdout, stderr)
	}
	if len(paths) == 0 {
		paths = []string{"."}
	}
	code := exitOK
	for _, path := range paths {
		files, err := vxFiles(path)
		if err != nil {
			fmt.Fprintf(stderr, "vex: %v\n", err)
			code = exitError
			continue
		}
		for _, file := range files {
			if c := fmtFile(file, *check, stdout, stderr); c != exitOK {
				code = c
			}
		}
	}
	return code
}

// Formats standard input to [stdout]; with [check], prints nothing and
// reports through the exit code whether it was formatted.
func fmtStdin(check bool, stdout, stderr io.Writer) int {
	src, err := io.ReadAll(stdin)
	if err != nil {
		fmt.Fprintf(stderr, "vex: %v\n", err)
		return exitError
	}
	f := diag.NewFile("<stdin>", string(src))
	out, err := format.File(f)
	if err != nil {
		return fmtError(f, err, stderr)
	}
	if check {
		if !bytes.Equal(out, src) {
			fmt.Fprintln(stdout, "<stdin>")
			return exitError
		}
		return exitOK
	}
	stdout.Write(out)
	return exitOK
}

// Formats the file at [path] in place, or with [check] lists it when it
// isn't formatted.
func fmtFile(path string, check bool, stdout, stderr io.Writer) int {
	src, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintf(stderr, "vex: %v\n", err)
		return exitError
	}
	f := diag.NewFile(path, string(src))
	out, err := format.File(f)
	if err != nil {
		return fmtError(f, err, stderr)
	}
	if bytes.Equal(out, src) {
		return exitOK
	}
	if check {
		fmt.Fprintln(stdout, path)
		return exitError
	}
	info, err := os.Stat(path)
	if err == nil {
		err = os.WriteFile(path, out, info.Mode().Perm())
	}
	if err != nil {
		fmt.Fprintf(stderr, "vex: %v\n", err)
		return exitError
	}
	return exitOK
}

// Prints the syntax errors in [err], or [err] itself, and returns the exit
// code.
func fmtError(f *diag.File, err error, stderr io.Writer) int {
	var list diag.List
	if errors.As(err, &list) {
		return report(f, err, stderr)
	}
	fmt.Fprintf(stderr, "vex: %s: %v\n", f.Name, err)
	return exitError
}

// Returns the .vx files at [path]: the file itself, or those in the
// folder and its subfolders, skipping folders whose names start with a dot.
func vxFiles(path string) ([]string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return []string{path}, nil
	}
	var files []string
	err = filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p != path && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(p, ".vx") {
			files = append(files, p)
		}
		return nil
	})
	return files, err
}
