package cc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Objects of packages' sources are kept in the cache, named apart for
// two packages with a file of the same name, and compiled again when a
// header of the package changes.
func TestPackageObjects(t *testing.T) {
	c, err := Find()
	if err != nil {
		t.Skip(err)
	}
	cache, base := t.TempDir(), t.TempDir()
	write := func(name, text string) string {
		p := filepath.Join(base, filepath.FromSlash(name))
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	a := Package{Name: "a", Dir: filepath.Join(base, "a"), Sources: []string{
		write("a/lib.a", ""), write("a/util.c", "#include \"inc/v.h\"\nint a_v(void) { return V; }\n"), write("a/pre.o", ""),
	}}
	write("a/inc/v.h", "#define V 1\n")
	b := Package{Name: "b", Dir: filepath.Join(base, "b"), Sources: []string{write("b/util.c", "int b_v(void) { return W; }\n")}, Flags: []string{"-DW=2"}}
	build := func() ([]string, []string) {
		t.Helper()
		objs, archives, err := packageObjects(c.Command, c.Origin, Host(), []string{"-O1"}, []Package{a, b}, cache)
		if err != nil {
			t.Fatal(err)
		}
		return objs, archives
	}
	objs, archives := build()
	if len(objs) != 3 || len(archives) != 1 || archives[0] != a.Sources[0] || objs[1] != a.Sources[2] {
		t.Fatalf("objects %q, archives %q", objs, archives)
	}
	if !strings.HasPrefix(filepath.Base(objs[0]), "pkg-a-util-") || !strings.HasPrefix(filepath.Base(objs[2]), "pkg-b-util-") {
		t.Errorf("object names %q", objs)
	}
	again, _ := build()
	if again[0] != objs[0] || again[2] != objs[2] {
		t.Errorf("objects not reused: %q, then %q", objs, again)
	}
	write("a/inc/v.h", "#define V 3\n")
	changed, _ := build()
	if changed[0] == objs[0] || changed[2] != objs[2] {
		t.Errorf("after a header edit: %q, then %q", objs, changed)
	}
	// A header the source doesn't include changes nothing.
	write("a/inc/other.h", "#define OTHER 1\n")
	if again, _ := build(); again[0] != changed[0] {
		t.Errorf("after an edit of a header nothing includes: %q, then %q", changed, again)
	}
	// Going back to an earlier version of the header reuses its object.
	write("a/inc/v.h", "#define V 1\n")
	if back, _ := build(); back[0] != objs[0] {
		t.Errorf("after undoing the edit: %q, then %q", objs, back)
	}

	write("b/util.c", "int b_v(void) { return W }\n")
	_, _, err = packageObjects(c.Command, c.Origin, Host(), nil, []Package{b}, cache)
	if err == nil || !strings.Contains(err.Error(), "of package 'b'") {
		t.Errorf("error %v", err)
	}
}

// Every file a source includes is part of its object's key, whatever
// its name or folder.
func TestPackageObjectIncludes(t *testing.T) {
	c, err := Find()
	if err != nil {
		t.Skip(err)
	}
	cache, dir := t.TempDir(), t.TempDir()
	write := func(name, text string) string {
		p := filepath.Join(dir, filepath.FromSlash(name))
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	src := write("t.c", "#include \"sub/dir/conf.h\"\nint t[] = {\n#include \"table.def\"\n#include \"parts.inc\"\n#include \"rows.tbl\"\n};\n")
	files := map[string]string{"sub/dir/conf.h": "#define C 1\n", "table.def": "C,\n", "parts.inc": "2,\n", "rows.tbl": "3,\n"}
	for name, text := range files {
		write(name, text)
	}
	pkg := Package{Name: "t", Dir: dir, Sources: []string{src}}
	build := func() string {
		t.Helper()
		objs, _, err := packageObjects(c.Command, c.Origin, Host(), nil, []Package{pkg}, cache)
		if err != nil {
			t.Fatal(err)
		}
		return objs[0]
	}
	first := build()
	for name, text := range files {
		write(name, text+"\n")
		if got := build(); got == first {
			t.Errorf("an edit of %s kept the object", name)
		}
		write(name, text)
	}
	if got := build(); got != first {
		t.Errorf("the first object wasn't reused: %s, then %s", first, got)
	}
}

func TestParseDeps(t *testing.T) {
	cwd, _ := os.Getwd()
	got := parseDeps("vex: /p/a.c /p/my\\ dir/b.h \\\r\n  inc/c\\#1.def /p/d$$.inc /p/a.c\n")
	want := []string{"/p/a.c", "/p/my dir/b.h", filepath.Join(cwd, "inc", "c#1.def"), "/p/d$.inc"}
	for i := range want {
		want[i], _ = filepath.Abs(want[i])
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("got %q, want %q", got, want)
	}
}
