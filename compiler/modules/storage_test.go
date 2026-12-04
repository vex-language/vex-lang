package modules

import (
	"slices"
	"testing"
	"testing/fstest"
)

func TestStorageCOptions(t *testing.T) {
	load := func(fsys fstest.MapFS, target string, project bool) *Program {
		t.Helper()
		prog, err := LoadFS(fsys, target, target, project)
		if err != nil {
			t.Fatal(err)
		}
		return prog
	}
	// vex:storage names the app for its folder, and brings SQLite once.
	prog := load(fstest.MapFS{"my app!.vx": {Data: []byte("import \"vex:storage\"\nimport \"vex:sqlite\"\nfn main() {}\n")}}, "my app!.vx", false)
	opts := prog.CCOptions().Merged()
	if len(opts.Libraries) != 1 || !slices.Equal(opts.Flags, []string{`-DVX_APP_NAME="my_app_"`}) {
		t.Errorf("libraries %v, flags %v", opts.Libraries, opts.Flags)
	}
	proj := load(fstest.MapFS{
		"app/package.toml": {Data: []byte("[package]\nname = \"notes\"\n")},
		"app/main.vx":      {Data: []byte("import \"vex:storage\"\nfn main() {}\n")},
	}, "app", true)
	if got := proj.AppName(); got != "notes" {
		t.Errorf("project app name %q", got)
	}
}
