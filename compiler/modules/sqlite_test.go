package modules

import (
	"bytes"
	"testing"
	"testing/fstest"
)

func TestSqliteCOptions(t *testing.T) {
	load := func(fsys fstest.MapFS, target string, project bool) *Program {
		t.Helper()
		prog, err := LoadFS(fsys, target, target, project)
		if err != nil {
			t.Fatal(err)
		}
		return prog
	}
	plain := load(fstest.MapFS{"app.vx": {Data: []byte("fn main() {}\n")}}, "app.vx", false).CCOptions().Merged()
	if len(plain.Libraries)+len(plain.Flags) > 0 {
		t.Errorf("a program without vex:sqlite brings %v and %v", plain.Libraries, plain.Flags)
	}

	opts := load(fstest.MapFS{"app.vx": {Data: []byte("import \"vex:sqlite\"\nfn main() {}\n")}}, "app.vx", false).CCOptions().Merged()
	if len(opts.Libraries) != 1 || opts.Libraries[0].Name != "sqlite" || len(opts.Flags) > 0 {
		t.Fatalf("libraries %v, flags %v", opts.Libraries, opts.Flags)
	}
	files, err := opts.Libraries[0].Sources()
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 || files[0].Name != "glue.c" || files[1].Name != "sqlite3.c" || !bytes.Contains(files[1].Text, []byte("This file is an amalgamation")) {
		t.Errorf("sources: %d files, the first %q", len(files), files[0].Name)
	}
}
