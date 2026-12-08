package main

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/vex-language/vex-lang/compiler/modules"
)

// Runs `vex test`, and with a target such as `./...` the tests of every
// folder under it, one at a time, through [runTest].
func runTests(args []string, stdout, stderr io.Writer) int {
	i, root, ok := recursiveTarget(args)
	var dirs, untested []string
	var err error
	if ok && modules.IntegrationProject(root) != "" {
		dirs = integrationFolders(root)
	} else if ok {
		dirs, untested, err = projectFolders(root)
	} else {
		// A project with tests in several modules runs each of them.
		root = "."
		if i, ok = positional(args); ok {
			root = args[i]
		} else {
			i = len(args)
		}
		if _, err := os.Stat(filepath.Join(root, modules.ProjectFile)); err != nil {
			return runTest(args, stdout, stderr)
		}
		dirs, _ = modules.TestFolders(root)
		if abs, _ := filepath.Abs(root); len(dirs) == 0 || len(dirs) == 1 && dirs[0] == abs {
			return runTest(args, stdout, stderr)
		}
	}
	rest := append([]string{}, args[:i]...)
	if i < len(args) {
		rest = append(rest, args[i+1:]...)
	}
	if err != nil {
		fmt.Fprintf(stderr, "vex: %v\n", err)
		return exitError
	}
	if len(dirs) == 0 {
		fmt.Fprintf(stdout, "no tests in %s\n", root)
		return exitOK
	}
	if out, ok := testArchiveOutput(rest); ok {
		return buildTestArchives(root, dirs, rest, out, stdout, stderr)
	}
	skipped := map[string]bool{}
	for _, dir := range untested {
		skipped[shownFolder(root, dir)] = true
	}
	type result struct {
		dir string
		ok  bool
	}
	var results []result
	failed := 0
	unmatched := map[string]bool{}
	for _, dir := range dirs {
		shown := shownFolder(root, dir)
		fmt.Fprintf(stdout, "=== %s\n", shown)
		w := &startWriter{w: stdout}
		code := runTest(append(append([]string{}, rest...), dir), w, stderr)
		if code == exitUsage || code >= 128 {
			// Bad flags fail every folder alike, and an interrupt stops
			// the whole run.
			return code
		}
		if code == exitError && bytes.HasPrefix(w.start, []byte("no tests match")) {
			// A filter needn't match in every folder.
			unmatched[shown] = true
			fmt.Fprintln(stdout)
			continue
		}
		if code != exitOK {
			failed++
		}
		results = append(results, result{shown, code == exitOK})
		fmt.Fprintln(stdout)
	}
	for _, dir := range untested {
		results = append(results, result{shownFolder(root, dir), true})
	}
	for dir := range unmatched {
		results = append(results, result{dir, true})
	}
	sort.Slice(results, func(i, j int) bool { return results[i].dir < results[j].dir })
	ran := 0
	for _, r := range results {
		switch {
		case skipped[r.dir]:
			fmt.Fprintf(stdout, "-     %s (no tests)\n", r.dir)
			continue
		case unmatched[r.dir]:
			fmt.Fprintf(stdout, "-     %s (no tests match)\n", r.dir)
			continue
		case r.ok:
			fmt.Fprintf(stdout, "ok    %s\n", r.dir)
		default:
			fmt.Fprintf(stdout, "FAIL  %s\n", r.dir)
		}
		ran++
	}
	noun := "folders"
	if ran == 1 {
		noun = "folder"
	}
	fmt.Fprintf(stdout, "\n%d %s: %d passed, %d failed\n", ran, noun, ran-failed, failed)
	if failed > 0 || ran == 0 && len(unmatched) > 0 {
		return exitError
	}
	return exitOK
}

// Returns the -o flag of the `vex test` arguments [args] and true when
// they include --archive.
func testArchiveOutput(args []string) (string, bool) {
	archive, out := false, ""
	for i := 0; i < len(args); i++ {
		name, value, eq := strings.Cut(strings.TrimLeft(args[i], "-"), "=")
		if args[i] == "--" || !strings.HasPrefix(args[i], "-") {
			continue
		}
		switch {
		case name == "archive":
			archive = !eq || value == "true" || value == "1"
		case name == "o" && eq:
			out = value
		case name == "o" && i+1 < len(args):
			out = args[i+1]
		}
		if !eq && testValueFlags[name] {
			i++
		}
	}
	return out, archive
}

// Builds a test library for each of the folders [dirs] under [root],
// into the folder [out] (the current one when empty), through [runTest]
// with the flags [args].
func buildTestArchives(root string, dirs, args []string, out string, stdout, stderr io.Writer) int {
	if info, err := os.Stat(out); out != "" && (err != nil || !info.IsDir()) {
		fmt.Fprintf(stderr, "vex: %s has several folders of tests, which build a library each; -o must name a folder\n", root)
		return exitUsage
	}
	failed := 0
	for _, dir := range dirs {
		fmt.Fprintf(stdout, "=== %s\n", shownFolder(root, dir))
		code := runTest(append(append([]string{}, args...), dir), stdout, stderr)
		if code == exitUsage || code >= 128 {
			return code
		}
		if code != exitOK {
			failed++
		}
	}
	if failed > 0 {
		return exitError
	}
	return exitOK
}

// A writer that passes everything on to [w] and keeps the first bytes.
type startWriter struct {
	w     io.Writer
	start []byte
}

func (s *startWriter) Write(p []byte) (int, error) {
	if n := 64 - len(s.start); n > 0 {
		s.start = append(s.start, p[:min(n, len(p))]...)
	}
	return s.w.Write(p)
}

// Returns the index of the first argument of `vex test` that isn't a
// flag or a flag's value.
func positional(args []string) (int, bool) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			return 0, false
		}
		if strings.HasPrefix(a, "-") {
			if name := strings.TrimLeft(a, "-"); !strings.Contains(name, "=") && testValueFlags[name] {
				i++
			}
			continue
		}
		return i, true
	}
	return 0, false
}

// The flags of `vex test` that take a value in the next argument when it
// isn't written with `=`.
var testValueFlags = map[string]bool{"filter": true, "timeout": true, "sanitize": true, "target": true, "min-os": true, "serial": true, "o": true}

// Finds the target ending in `...` in the arguments of `vex test`, and
// returns its index and the folder before the dots.
func recursiveTarget(args []string) (int, string, bool) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			return 0, "", false
		}
		if strings.HasPrefix(a, "-") {
			name := strings.TrimLeft(a, "-")
			if !strings.Contains(name, "=") && testValueFlags[name] {
				i++
			}
			continue
		}
		if a == "..." {
			return i, ".", true
		}
		for _, sep := range []string{"/...", string(filepath.Separator) + "..."} {
			if strings.HasSuffix(a, sep) {
				root := strings.TrimSuffix(a, sep)
				if root == "" {
					root = string(filepath.Separator)
				}
				return i, root, true
			}
		}
	}
	return 0, "", false
}

// Returns the folders under [root] to test, itself included: each
// project folder whose root module has tests and each module folder with
// tests inside it, and the project folders without any tests. Folders
// whose names start with `.` or `_`, and `testdata` folders, are skipped,
// as Go skips them.
func projectFolders(root string) (dirs, untested []string, err error) {
	info, err := os.Stat(root)
	if err != nil {
		return nil, nil, err
	}
	if !info.IsDir() {
		return nil, nil, fmt.Errorf("%s isn't a folder", root)
	}
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			return nil
		}
		name := d.Name()
		if p != root && (strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") || name == "testdata") {
			return filepath.SkipDir
		}
		if _, err := os.Stat(filepath.Join(p, modules.ProjectFile)); err != nil {
			return nil
		}
		if found, err := modules.TestFolders(p); err == nil && len(found) > 0 {
			dirs = append(dirs, found...)
		} else {
			untested = append(untested, p)
		}
		return nil
	})
	return dirs, untested, err
}

// Returns the module folders of integration tests at or under [root], a
// folder inside a project's `integration_test` folder.
func integrationFolders(root string) []string {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil
	}
	var out []string
	for _, dir := range modules.IntegrationTestFolders(modules.IntegrationProject(root), true) {
		if rel, err := filepath.Rel(abs, dir); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			out = append(out, dir)
		}
	}
	return out
}

// Returns folder [dir] relative to [root] for the summary, with `/`
// between folders.
func shownFolder(root, dir string) string {
	if abs, err := filepath.Abs(root); err == nil {
		root = abs
	}
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	rel, err := filepath.Rel(root, dir)
	if err != nil {
		return dir
	}
	return filepath.ToSlash(rel)
}
