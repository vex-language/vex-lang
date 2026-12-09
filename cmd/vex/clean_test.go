package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vex-language/vex-lang/compiler/modules"
)

// Lists every file and folder under [root] with its mode, relative to it.
func snapshot(t *testing.T, root string) map[string]fs.FileMode {
	t.Helper()
	got := map[string]fs.FileMode{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		got[rel] = info.Mode()
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// Checks that vex clean in a program, a library and a project an
// extension claims leaves both shared caches and everything else outside
// the project alone; only the project's own build outputs may go.
func TestCleanStaysInProject(t *testing.T) {
	base := t.TempDir()
	home := filepath.Join(base, "home")
	pkgCache := filepath.Join(base, "cache", "pkg")
	buildCache := filepath.Join(base, "cache", "build")
	t.Setenv("HOME", home)
	t.Setenv("VEX_CACHE", pkgCache)
	t.Setenv("VEX_BUILD_CACHE", buildCache)
	t.Setenv(fakeCleanVar, "1")
	writeTree(t, base, map[string]string{
		"home/.config/notes.txt":                  "x",
		"cache/pkg/github.com/ann/charts@v1/a.vx": "pub fn a() {}\n",
		"cache/pkg/sumdb/heads":                   "x",
		"cache/other/keep.txt":                    "x",
		"cache/build/sqlite-abc.o":                "x",
		"work/prog/package.toml":                  "[package]\nname = \"prog\"\n",
		"work/prog/main.vx":                       "fn main() {}\n",
		"work/lib/package.toml":                   "[package]\nname = \"lib\"\nversion = \"0.1.0\"\n",
		"work/lib/lib.vx":                         "pub fn f() {}\n",
		"work/app/package.toml":                   "[package]\nname = \"app\"\n\n[app]\n",
		"work/app/lib/main.vx":                    "fn main() {}\n",
		"work/app/build/out":                      "x",
		"work/sibling/keep.txt":                   "x",
	})
	// The package cache is read-only, as the real one is.
	os.Chmod(filepath.Join(pkgCache, "github.com", "ann", "charts@v1", "a.vx"), 0o444)
	fakeSDK(t, "ui", modules.Version(), "devices")

	outside := func() map[string]fs.FileMode {
		all := snapshot(t, base)
		for rel := range all {
			for _, own := range []string{"work/app/build"} {
				own = filepath.FromSlash(own)
				if rel == own || strings.HasPrefix(rel, own+string(filepath.Separator)) {
					delete(all, rel)
				}
			}
		}
		return all
	}
	want := outside()
	for _, dir := range []string{"prog", "lib", "app"} {
		for _, args := range [][]string{{"clean"}} {
			chdir(t, filepath.Join(base, "work", dir))
			if code, out, errOut := runCLI(args...); code != exitOK {
				t.Fatalf("%s %v: code %d, stdout %q, stderr %q", dir, args, code, out, errOut)
			}
			got := outside()
			for rel := range want {
				if _, ok := got[rel]; !ok {
					t.Errorf("%s %v removed %s", dir, args, rel)
				}
			}
			for rel := range got {
				if _, ok := want[rel]; !ok {
					t.Errorf("%s %v created %s", dir, args, rel)
				}
			}
		}
	}
	if _, err := os.Stat(filepath.Join(base, "work", "app", "build")); !os.IsNotExist(err) {
		t.Errorf("the app's build folder was not removed: %v", err)
	}
}
