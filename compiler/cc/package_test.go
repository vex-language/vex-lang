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

	write("b/util.c", "int b_v(void) { return W }\n")
	_, _, err = packageObjects(c.Command, c.Origin, Host(), nil, []Package{b}, cache)
	if err == nil || !strings.Contains(err.Error(), "of package 'b'") {
		t.Errorf("error %v", err)
	}
}
