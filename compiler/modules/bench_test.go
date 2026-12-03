package modules

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

func TestLoadBench(t *testing.T) {
	fsys := fstest.MapFS{
		"app/package.toml":       {Data: []byte(project)},
		"app/main.vx":            {Data: []byte("pub fn add(a: int, b: int) -> int => a + b\n")},
		"app/tools/tools.vx":     {Data: []byte("pub fn two() -> int => 2\n")},
		"app/bench/sum.vx":       {Data: []byte("import \"package:app\"\nimport \"../tools\"\n\nfn main() {\n    println(app.add(1, tools.two()))\n}\n")},
		"app/bench/shared/x.vx":  {Data: []byte("pub fn x() {}\n")},
		"app/bench/user/main.vx": {Data: []byte("import \"../shared\"\n\nfn main() {\n    shared.x()\n}\n")},
		"plain/bench/solo.vx":    {Data: []byte("fn main() {}\n")},
	}
	prog, err := LoadFS(fsys, "app/bench/sum.vx", "app/bench/sum.vx", false)
	if err != nil {
		t.Fatal(err)
	}
	if !prog.Bench || prog.Name != "app" || !prog.Root.Bench() || prog.Root.Files[0].Name != filepath.Join("app", "bench", "sum.vx") {
		t.Errorf("bench %v, name %q, root file %q", prog.Bench, prog.Name, prog.Root.Files[0].Name)
	}
	if _, err := LoadFS(fsys, "app/bench/user", "app/bench/user", true); err != nil {
		t.Errorf("bench folder: %v", err)
	}
	if prog, err := LoadFS(fsys, "plain/bench/solo.vx", "plain/bench/solo.vx", false); err != nil || prog.Bench {
		t.Errorf("without a package: %v", err)
	}
}

func TestBenchImportsRefused(t *testing.T) {
	// Without the lib/ layout, bench/ sits inside the root module's
	// folder, and still only bench programs can import it.
	fsys := fstest.MapFS{
		"app/package.toml":    {Data: []byte(project)},
		"app/main.vx":         {Data: []byte("import \"other\"\nimport \"bench/deep\"\n")},
		"app/main_test.vx":    {Data: []byte("import \"package:app/bench/deep\" as deep\n")},
		"app/other/other.vx":  {Data: []byte("import \"../bench/deep\"\n")},
		"app/bench/deep/x.vx": {Data: []byte("fn main() {}\n")},
	}
	_, err := LoadTestsFS(fsys, "app", "app", true)
	errs := formatErrors(err)
	for _, want := range []string{
		"app/main.vx:2:8: only programs in bench/ can import 'bench/deep'",
		"app/main_test.vx:1:8: only programs in bench/ can import 'package:app/bench/deep'",
		"app/other/other.vx:1:8: only programs in bench/ can import '../bench/deep'",
	} {
		if !strings.Contains(errs, want) {
			t.Errorf("errors lack %q:\n%s", want, errs)
		}
	}
}

func TestTestFoldersSkipBench(t *testing.T) {
	dir := t.TempDir()
	for name, src := range map[string]string{
		"package.toml":     project,
		"main.vx":          "test \"root\" {}\n",
		"bench/b/b.vx":     "test \"bench\" {}\n",
		"models/models.vx": "test \"models\" {}\n",
	} {
		p := filepath.Join(dir, filepath.FromSlash(name))
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := TestFolders(dir)
	if err != nil || len(got) != 2 || got[1] != filepath.Join(dir, "models") {
		t.Errorf("got %v, %v", got, err)
	}
	if progs := BenchPrograms(dir); len(progs) != 1 || progs[0] != filepath.Join(dir, "bench", "b") {
		t.Errorf("bench programs %v", progs)
	}
}
