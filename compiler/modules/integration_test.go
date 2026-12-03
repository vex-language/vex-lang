package modules

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Writes [files], by slash-separated path, into a new folder and returns
// it.
func writeFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, src := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// Modules of integration_test/ import the project's own package, its test
// support and vex:testing, run only when named, and nothing else imports
// them.
func TestIntegrationTests(t *testing.T) {
	for _, lib := range []bool{false, true} {
		root := ""
		if lib {
			root = "lib/"
		}
		dir := writeFiles(t, map[string]string{
			"package.toml":                         "[package]\nname = \"app\"\n",
			root + "app.vx":                        "pub fn one() -> int => 1\n\ntest \"root\" {}\n",
			root + "models/models.vx":              "test \"models\" {}\n",
			"test/support/support.vx":              "pub fn two() -> int => 2\n",
			"integration_test/app_test.vx":         "import \"package:app\"\nimport \"vex:testing\"\nimport \"helpers\"\nimport \"test/support\"\n\ntest \"app\" {\n    let _ = testing.testName\n    expect(app.one() + helpers.three() + support.two() == 6)\n}\n",
			"integration_test/other_test.vx":       "test \"other\" {}\n",
			"integration_test/helpers/helpers.vx":  "pub fn three() -> int => 3\n",
			"integration_test/flows/flows_test.vx": "import \"package:app\"\n\ntest \"flow\" {\n    expect(app.one() == 1)\n}\n",
			"integration_test/_skipped/skipped.vx": "test \"skipped\" {}\n",
			"integration_test/testdata/data/x.vx":  "test \"data\" {}\n",
		})
		folders, err := TestFolders(dir)
		if err != nil || len(folders) != 2 || folders[0] != dir || folders[1] != filepath.Join(dir, filepath.FromSlash(root+"models")) {
			t.Errorf("lib %v: test folders %q, %v", lib, folders, err)
		}
		integ := filepath.Join(dir, IntegrationTestFolder)
		if got, want := IntegrationTestFolders(dir, false), []string{integ, filepath.Join(integ, "flows"), filepath.Join(integ, "helpers")}; !slices.Equal(got, want) {
			t.Errorf("lib %v: integration folders %q, want %q", lib, got, want)
		}
		if got, want := IntegrationTestFolders(dir, true), []string{integ, filepath.Join(integ, "flows")}; !slices.Equal(got, want) {
			t.Errorf("lib %v: integration test folders %q, want %q", lib, got, want)
		}
		for _, target := range []string{integ, filepath.Join(integ, "flows"), filepath.Join(integ, "app_test.vx")} {
			if got := IntegrationProject(target); got != dir {
				t.Errorf("lib %v: project of %s is %q", lib, target, got)
			}
		}
		if got := IntegrationProject(dir); got != "" {
			t.Errorf("lib %v: project of the project is %q", lib, got)
		}

		prog, err := LoadWith(dir, Options{Tests: true, TestDir: integ})
		if err != nil {
			t.Fatalf("lib %v: %v", lib, err)
		}
		if len(prog.Tests) != 2 || !prog.Root.IntegrationTest() || !prog.Root.Test() {
			t.Errorf("lib %v: tests %d in %q", lib, len(prog.Tests), prog.TestFiles)
		}
		prog, err = LoadWith(dir, Options{Tests: true, TestDir: integ, TestFile: filepath.Join(integ, "app_test.vx")})
		if err != nil || len(prog.Tests) != 1 || prog.TestFiles[0] != filepath.Join(integ, "app_test.vx") {
			t.Errorf("lib %v: one file: %v %q", lib, err, prog.TestFiles)
		}
		if _, err := LoadWith(dir, Options{Library: true}); err != nil {
			t.Errorf("lib %v: check: %v", lib, err)
		}

		// The app's own code can't import integration tests.
		os.WriteFile(filepath.Join(dir, filepath.FromSlash(root+"extra.vx")), []byte("import \""+strings.Repeat("../", len(root)/4)+"integration_test/helpers\"\n\npub fn f() -> int => helpers.three()\n"), 0o644)
		if _, err := LoadWith(dir, Options{Library: true}); err == nil || !strings.Contains(err.Error(), "only modules in integration_test/ can import") {
			t.Errorf("lib %v: import from the app: %v", lib, err)
		}
	}
}
