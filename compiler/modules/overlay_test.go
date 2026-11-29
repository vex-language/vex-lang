package modules

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadOverlay(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, ProjectFile), []byte(project), 0o644)
	os.WriteFile(filepath.Join(dir, "main.vx"), []byte("fn main() {}\n"), 0o644)
	os.MkdirAll(filepath.Join(dir, "models"), 0o755)
	os.WriteFile(filepath.Join(dir, "models", "a.vx"), []byte("pub fn a() {}\n"), 0o644)

	main := "import \"models\"\n\nfn main() { models.a() }\n"
	added := filepath.Join(dir, "models", "b.vx")
	prog, err := LoadWith(dir, Options{Overlay: map[string]string{
		filepath.Join(dir, "main.vx"): main,
		added:                         "pub fn b() {}\n",
	}})
	if err != nil {
		t.Fatal(err)
	}
	if got := prog.Root.Files[0].Src; got != main {
		t.Errorf("main.vx has the text on disk: %q", got)
	}
	if len(prog.Modules) < 2 || len(prog.Modules[1].Files) != 2 || prog.Modules[1].Files[1].Name != added {
		t.Errorf("a file only in the overlay isn't loaded: %+v", prog.Modules[1].Files)
	}

	// A single file that isn't on disk at all.
	single := filepath.Join(dir, "scratch.vx")
	prog, err = LoadWith(single, Options{Overlay: map[string]string{single: "fn main() {}\n"}})
	if err != nil || prog.Root.Files[0].Name != single {
		t.Errorf("unsaved file: %v", err)
	}
}
