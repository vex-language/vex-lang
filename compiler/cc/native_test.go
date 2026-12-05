package cc

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

// The modules whose symbols the program's object calls are built in, and
// the others are marked dropped and left out of the link arguments.
func TestChooseNatives(t *testing.T) {
	c, err := Find()
	if err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "main.c")
	text := "int used_a(void);\nint mod_b_x(void);\nstatic int never(void) { return mod_b_x(); }\nint main(void) { return used_a(); }\n"
	if err := os.WriteFile(src, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	obj := filepath.Join(dir, "main.o")
	// GCC keeps unused static functions at -O0, and with them the calls
	// they make.
	args := append(c.Command[1:len(c.Command):len(c.Command)], "-O1", "-c", "-o", obj, src)
	if out, err := exec.Command(c.Command[0], args...).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	syms, err := undefinedSymbols(Host(), obj)
	if err != nil || !slices.Contains(syms, "used_a") || slices.Contains(syms, "mod_b_x") {
		t.Fatalf("undefined symbols %q, %v", syms, err)
	}

	a := &Native{Name: "a", Symbols: []string{"used_a"}, Libs: []string{"a"}, Files: []File{{Name: "a.c"}}}
	b := &Native{Name: "b", Symbols: []string{"mod_b_*"}, Libs: []string{"b"}, LinkArgs: []string{"-framework", "B"}}
	opts := Options{Libs: []string{"own"}, Natives: []*Native{a, b}}
	if got := opts.HostLinkArgs(); !slices.Contains(got, "-lb") {
		t.Errorf("before the build: %q", got)
	}
	merged := opts.chooseNatives(Host(), []string{obj})
	if a.Dropped || !b.Dropped {
		t.Errorf("dropped: a %v, b %v", a.Dropped, b.Dropped)
	}
	if !slices.Equal(merged.Libs, []string{"own", "a"}) || len(merged.Files) != 1 || len(merged.LinkArgs) > 0 || merged.Natives != nil {
		t.Errorf("merged: libs %q, files %v, links %q", merged.Libs, merged.Files, merged.LinkArgs)
	}
	if got := opts.HostLinkArgs(); slices.Contains(got, "-lb") || slices.Contains(got, "B") || !slices.Contains(got, "-la") {
		t.Errorf("after the build: %q", got)
	}

	// An object that can't be read keeps every module.
	opts.chooseNatives(Host(), []string{src})
	if a.Dropped || b.Dropped {
		t.Errorf("unreadable object: a %v, b %v", a.Dropped, b.Dropped)
	}
}
