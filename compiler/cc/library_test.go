package cc

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

func TestLibraryIsCached(t *testing.T) {
	if _, err := Command(); err != nil {
		t.Skip(err)
	}
	cache := t.TempDir()
	saved := buildCache
	buildCache = func() string { return cache }
	defer func() { buildCache = saved }()

	calls := 0
	lib := Library{Name: "seven", Version: "1", Flags: []string{"-DSEVEN=7"}, Sources: func() ([]File, error) {
		calls++
		return []File{
			{Name: "seven.c", Text: []byte("#include \"value.h\"\nint seven(void) { return VALUE; }\n")},
			{Name: "value.h", Text: []byte("#define VALUE SEVEN\n")},
		}, nil
	}}
	build := func() {
		t.Helper()
		out := filepath.Join(t.TempDir(), "out")
		if err := CompileWith("int seven(void);\nint main(void) { return seven() - 7; }\n", out, Options{Libraries: []Library{lib}}); err != nil {
			t.Fatal(err)
		}
		if err := exec.Command(out).Run(); err != nil {
			t.Errorf("running the program: %v", err)
		}
	}
	build()
	build()
	if calls != 1 {
		t.Errorf("the library's sources were written %d times, want 1", calls)
	}
	lib.Version = "2"
	build()
	objects, _ := filepath.Glob(filepath.Join(cache, "seven-*.o"))
	if calls != 2 || len(objects) != 2 {
		t.Errorf("after a new version: %d writes, objects %v", calls, objects)
	}
	if leftovers, _ := filepath.Glob(filepath.Join(cache, "*.tmp")); len(leftovers) > 0 {
		t.Errorf("temporary files left in the cache: %v", leftovers)
	}
}

func TestLibraryWithoutCache(t *testing.T) {
	if _, err := Command(); err != nil {
		t.Skip(err)
	}
	saved := buildCache
	buildCache = func() string { return "" }
	defer func() { buildCache = saved }()
	lib := Library{Name: "seven", Version: "1", Sources: func() ([]File, error) {
		return []File{{Name: "seven.c", Text: []byte("int seven(void) { return 7; }\n")}}, nil
	}}
	out := filepath.Join(t.TempDir(), "out")
	if err := CompileWith("int seven(void);\nint main(void) { return seven() - 7; }\n", out, Options{Libraries: []Library{lib}}); err != nil {
		t.Fatal(err)
	}
	if err := exec.Command(out).Run(); err != nil {
		t.Errorf("running the program: %v", err)
	}
	if _, err := os.Stat(out); err != nil {
		t.Error(err)
	}
}

func TestCompileOnly(t *testing.T) {
	front := []string{"--target=armv7-linux-musleabihf", "--sysroot=/s", "-static", "-fuse-ld=lld", "-nostdlib", "-mfpu=vfpv3-d16", "/s/usr/lib/crt1.o", "/s/usr/lib/crti.o"}
	want := []string{"--target=armv7-linux-musleabihf", "--sysroot=/s", "-mfpu=vfpv3-d16"}
	if got := compileOnly(front); !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}
