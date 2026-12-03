package modules

import (
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

var testBlock = regexp.MustCompile(`(?m)^\s*test\s+"`)

// Returns the module folders of the project in [dir] that have tests, the
// root module first, as [dir] itself: folders of `.vx` files whose own
// files hold a `test` block, or whose mirror under the project's `test`
// folder has a `_test.vx` file that does. Folders whose names start with
// `.` or `_`, `testdata` folders, the `bench` and `integration_test`
// folders and folders with a project file of their own are skipped.
func TestFolders(dir string) ([]string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	fsys := os.DirFS(abs)
	l := &loader{fsys: fsys}
	s := &scope{base: "."}
	l.layout(s)
	var out []string
	err = fs.WalkDir(fsys, s.root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return err
		}
		name := d.Name()
		if p != s.root {
			if strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") || name == "testdata" || p == "test" || p == BenchFolder || p == IntegrationTestFolder {
				return fs.SkipDir
			}
			if _, err := fs.Stat(fsys, path.Join(p, ProjectFile)); err == nil {
				return fs.SkipDir
			}
		}
		rel := strings.TrimPrefix(strings.TrimPrefix(p, s.root), "/")
		if (p == s.root || hasSource(fsys, p)) && (hasTests(fsys, p, false) || hasTests(fsys, path.Join("test", rel), true)) {
			if p == s.root {
				out = append([]string{abs}, out...)
			} else {
				out = append(out, filepath.Join(abs, filepath.FromSlash(p)))
			}
		}
		return nil
	})
	return out, err
}

// Reports whether folder [dir] of [fsys] holds a `.vx` file other than a
// `_test.vx` one, which makes it a module.
func hasSource(fsys fs.FS, dir string) bool {
	entries, _ := fs.ReadDir(fsys, dir)
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".vx") && !strings.HasSuffix(e.Name(), "_test.vx") {
			return true
		}
	}
	return false
}

// Reports whether a `.vx` file in folder [dir] of [fsys], or only a
// `_test.vx` file when [only] is set, holds a `test` block.
func hasTests(fsys fs.FS, dir string, only bool) bool {
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		n := e.Name()
		if e.IsDir() || !strings.HasSuffix(n, ".vx") || only && !strings.HasSuffix(n, "_test.vx") {
			continue
		}
		if src, err := fs.ReadFile(fsys, path.Join(dir, n)); err == nil && testBlock.Match(src) {
			return true
		}
	}
	return false
}
