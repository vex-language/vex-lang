package modules

import (
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// The folder beside a project's project file that holds its integration
// tests, which a plain `vex test` leaves out.
const IntegrationTestFolder = "integration_test"

// Reports whether [m] is a module of the project's `integration_test`
// folder.
func (m *Module) IntegrationTest() bool {
	return m.scope != nil && !m.std && inside(m.dir, path.Join(m.scope.base, IntegrationTestFolder))
}

// Returns the module folders of the `integration_test` folder of the
// project in [dir] that hold `.vx` files, or with [tests] set only those
// whose files hold a `test` block, itself first. Folders whose names
// start with `.` or `_` and `testdata` folders are skipped.
func IntegrationTestFolders(dir string, tests bool) []string {
	root := filepath.Join(dir, IntegrationTestFolder)
	var out []string
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return nil
		}
		name := d.Name()
		if p != root && (strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") || name == "testdata") {
			return filepath.SkipDir
		}
		if hasVX(p) && (!tests || hasTests(os.DirFS(p), ".", false)) {
			out = append(out, p)
		}
		return nil
	})
	return out
}

// Returns the project folder whose `integration_test` folder holds
// [target], a folder or `.vx` file, or "" when it holds none.
func IntegrationProject(target string) string {
	abs, err := filepath.Abs(target)
	if err != nil {
		return ""
	}
	for dir := abs; ; {
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		if filepath.Base(dir) == IntegrationTestFolder {
			if info, err := os.Stat(filepath.Join(parent, ProjectFile)); err == nil && !info.IsDir() {
				return parent
			}
		}
		if _, err := os.Stat(filepath.Join(dir, ProjectFile)); err == nil {
			return ""
		}
		dir = parent
	}
}

// Reports whether folder [dir] holds a `.vx` file.
func hasVX(dir string) bool {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".vx") {
			return true
		}
	}
	return false
}
