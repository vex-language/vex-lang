package main

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/vex-language/vex-lang/compiler/modules"
)

// Runs `vex test`, and with a target such as `./...` the tests of every
// folder under it, one at a time, through [runTest].
func runTests(args []string, stdout, stderr io.Writer) int {
	i, root, ok := recursiveTarget(args)
	if !ok {
		return runTest(args, stdout, stderr)
	}
	rest := append(append([]string{}, args[:i]...), args[i+1:]...)
	dirs, untested, err := projectFolders(root)
	if err != nil {
		fmt.Fprintf(stderr, "vex: %v\n", err)
		return exitError
	}
	if len(dirs) == 0 {
		fmt.Fprintf(stdout, "no tests in %s\n", root)
		return exitOK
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
	for _, dir := range dirs {
		shown := shownFolder(root, dir)
		fmt.Fprintf(stdout, "=== %s\n", shown)
		code := runTest(append(append([]string{}, rest...), dir), stdout, stderr)
		if code == exitUsage || code >= 128 {
			// Bad flags fail every folder alike, and an interrupt stops
			// the whole run.
			return code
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
	sort.Slice(results, func(i, j int) bool { return results[i].dir < results[j].dir })
	ran := 0
	for _, r := range results {
		switch {
		case skipped[r.dir]:
			fmt.Fprintf(stdout, "-     %s (no tests)\n", r.dir)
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
	if failed > 0 {
		return exitError
	}
	return exitOK
}

// The flags of `vex test` that take a value in the next argument when it
// isn't written with `=`.
var testValueFlags = map[string]bool{"filter": true, "timeout": true, "sanitize": true}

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

var testBlock = regexp.MustCompile(`(?m)^\s*test\s+"`)

// Returns the project folders under [root], itself included: those with
// a project file whose own `.vx` files hold tests, and those whose files
// hold none. Folders whose names start with `.` or `_`, and `testdata`
// folders, are skipped, as Go skips them.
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
		if hasTests(p) {
			dirs = append(dirs, p)
		} else {
			untested = append(untested, p)
		}
		return nil
	})
	return dirs, untested, err
}

// Reports whether folder [dir] holds a `.vx` file with a `test` block, or
// its `lib` folder does when the project keeps its root module there.
func hasTests(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	lib := true
	for _, e := range entries {
		if !e.IsDir() && filepath.Ext(e.Name()) == ".vx" && !strings.HasSuffix(e.Name(), "_test.vx") {
			lib = false
		}
	}
	if info, err := os.Stat(filepath.Join(dir, "lib")); lib && err == nil && info.IsDir() {
		if more, err := os.ReadDir(filepath.Join(dir, "lib")); err == nil {
			for _, e := range more {
				src, err := os.ReadFile(filepath.Join(dir, "lib", e.Name()))
				if !e.IsDir() && filepath.Ext(e.Name()) == ".vx" && err == nil && testBlock.Match(src) {
					return true
				}
			}
		}
	}
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".vx" {
			continue
		}
		src, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err == nil && testBlock.Match(src) {
			return true
		}
	}
	return false
}

// Returns folder [dir] relative to [root] for the summary, with `/`
// between folders.
func shownFolder(root, dir string) string {
	rel, err := filepath.Rel(root, dir)
	if err != nil {
		return dir
	}
	return filepath.ToSlash(rel)
}
