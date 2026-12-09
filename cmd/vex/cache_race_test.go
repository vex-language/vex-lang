package main

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vex-language/vex-lang/compiler/bind"
)

// Builds running in separate processes at once, on different projects
// that share packages with C code, share one build cache without
// breaking each other: on a cold cache, where they compile the same
// objects at once, on a cache left unused for days, which the first of
// them trims while the others link its objects, and while `vex clean`
// empties the cache.
func TestConcurrentBuildsShareCache(t *testing.T) {
	needCC(t)
	if testing.Short() {
		t.Skip("builds 480 programs")
	}
	if err := bind.Available(); err != nil {
		t.Skip(err)
	}
	vex := vexCommand(t)
	const projects = 8
	rounds := 20
	if runtime.GOOS == "windows" {
		// Starting processes is slow there: 20 rounds take over ten
		// minutes on a CI machine.
		rounds = 4
	}
	for _, mode := range []string{"cold", "idle", "clean"} {
		t.Run(mode, func(t *testing.T) {
			base := t.TempDir()
			cache := filepath.Join(base, "build")
			files := map[string]string{
				"core/package.toml": "[package]\nname = \"core\"\nversion = \"0.1.0\"\n\n" +
					"[c]\nsources = [\"native/a.c\", \"native/b.c\", \"native/c.c\", \"native/d.c\"]\nflags = [\"-Inative\"]\n" +
					"bind = [{ header = \"native/core.h\", prefix = \"core_\", out = \"bound.vx\" }]\n",
				"core/native/core.h": "#include <stdint.h>\nint64_t core_a(int64_t x);\nint64_t core_b(int64_t x);\nint64_t core_c(int64_t x);\nint64_t core_d(int64_t x);\n",
				"core/core.vx":       "pub fn mix(x: int) -> int => core_a(x) + core_b(x) + core_c(x) + core_d(x)\n",
				"widgets/package.toml": "[package]\nname = \"widgets\"\nversion = \"0.1.0\"\n\n[dependencies]\ncore = { path = \"../core\" }\n\n" +
					"[c]\nsources = [\"util.c\"]\n",
				"widgets/util.c":     "#include <stdint.h>\nint64_t widgets_pad(int64_t x) { return x + 1000; }\n",
				"widgets/widgets.vx": "import \"package:core\"\n\nextern fn widgets_pad(x: int) -> int\n\npub fn show(x: int) -> string => \"{widgets_pad(core.mix(x))}\"\n",
			}
			for i, name := range []string{"a", "b", "c", "d"} {
				// Big enough that compiling takes a while.
				var body strings.Builder
				fmt.Fprintf(&body, "#include \"core.h\"\n")
				for j := 0; j < 400; j++ {
					fmt.Fprintf(&body, "static int64_t f%d(int64_t x) { return x * %d + %d; }\n", j, j+1, i)
				}
				fmt.Fprintf(&body, "int64_t core_%s(int64_t x) {\n    int64_t s = 0;\n", name)
				for j := 0; j < 400; j++ {
					fmt.Fprintf(&body, "    s += f%d(x) %% 7;\n", j)
				}
				fmt.Fprintf(&body, "    return s + %d;\n}\n", i)
				files["core/native/"+name+".c"] = body.String()
			}
			for p := 0; p < projects; p++ {
				files[fmt.Sprintf("app%d/package.toml", p)] = fmt.Sprintf("[package]\nname = \"app%d\"\nversion = \"0.1.0\"\n\n[dependencies]\nwidgets = { path = \"../widgets\" }\n", p)
				files[fmt.Sprintf("app%d/main.vx", p)] = fmt.Sprintf("import \"package:widgets\"\n\nfn main() {\n    println(\"app%d \" + widgets.show(%d))\n}\n", p, p)
			}
			writeProject(t, base, files)
			want := make([]string, projects)
			failures := 0
			for r := 0; r < rounds; r++ {
				switch mode {
				case "cold":
					os.RemoveAll(cache)
				case "idle":
					// A cache in daily use holds objects of many projects,
					// so trimming it takes a while.
					os.MkdirAll(cache, 0o755)
					for i := 0; i < 3000; i++ {
						os.WriteFile(filepath.Join(cache, fmt.Sprintf("old-%04d.o", i)), nil, 0o644)
					}
					ageTree(t, cache, 6*24*time.Hour)
				}
				// Every build writes the shared package's bound file again.
				os.Remove(filepath.Join(base, "core", "bound.vx"))
				errs := make([]string, projects)
				var wg sync.WaitGroup
				for p := 0; p < projects; p++ {
					wg.Add(1)
					go func() {
						defer wg.Done()
						app := filepath.Join(base, fmt.Sprintf("app%d", p))
						exe := filepath.Join(app, "out", "app")
						args := []string{"build", "-o", exe, app}
						if p%2 == 0 {
							args = append(args, "--debug")
						}
						cmd := exec.Command(vex, args...)
						cmd.Env = append(os.Environ(), "VEX_BUILD_CACHE="+cache)
						if out, err := cmd.CombinedOutput(); err != nil {
							errs[p] = fmt.Sprintf("build: %v\n%s", err, out)
							return
						}
						out, err := exec.Command(exe).CombinedOutput()
						if err != nil {
							errs[p] = fmt.Sprintf("run: %v\n%s", err, out)
							return
						}
						if want[p] == "" {
							want[p] = string(out)
						} else if string(out) != want[p] {
							errs[p] = fmt.Sprintf("output %q, want %q", out, want[p])
						}
					}()
				}
				if mode == "clean" {
					time.Sleep(time.Duration(r%5) * 300 * time.Millisecond)
					cmd := exec.Command(vex, "clean", "--build")
					cmd.Env = append(os.Environ(), "VEX_BUILD_CACHE="+cache)
					if out, err := cmd.CombinedOutput(); err != nil {
						t.Errorf("round %d, clean: %v\n%s", r, err, out)
					}
				}
				wg.Wait()
				for p, e := range errs {
					if e != "" {
						failures++
						if failures <= 5 {
							t.Errorf("round %d, app%d: %s", r, p, e)
						}
					}
				}
			}
			if failures > 0 {
				t.Errorf("%d of %d builds failed", failures, projects*rounds)
			}
		})
	}
}

// Returns a copy of the test binary named vex, which acts as vex.
func vexCommand(t *testing.T) string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "vex")
	if runtime.GOOS == "windows" {
		dst += ".exe"
	}
	if os.Link(self, dst) != nil {
		data, err := os.ReadFile(self)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dst, data, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return dst
}

// Sets the times of the files in [dir] and below to [age] ago, as if no
// build had used them since.
func ageTree(t *testing.T, dir string, age time.Duration) {
	t.Helper()
	then := time.Now().Add(-age)
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			os.Chtimes(p, then, then)
		}
		return nil
	})
}
