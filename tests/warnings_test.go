package tests

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/vex-language/vex-lang/compiler/cc"
)

// Projects in warnings/ build with every warning clang and gcc give for
// -Wall -Wextra turned into an error, so the generated C stays clean for
// apps that compile it with strict flags, and print their main.out.
func TestGeneratedCWarningFree(t *testing.T) {
	if _, err := cc.Command(); err != nil {
		t.Skip(err)
	}
	// Warnings must reach -Werror: an unknown warning flag fails the build.
	t.Run("warnings on", func(t *testing.T) {
		path := projects("warnings/*")[0]
		src, opts, err := compileFor(path, cc.Host())
		if err != nil {
			t.Fatalf("compile errors:\n%v", err)
		}
		opts.Warnings = true
		opts.Flags = append(opts.Flags, "-Werror", "-Wvex-unknown-warning")
		if err := cc.CompileWith(src, filepath.Join(t.TempDir(), cc.Executable("bogus")), opts); err == nil {
			t.Fatal("built with an unknown warning flag and -Werror; warnings are off")
		}
	})
	for _, path := range projects("warnings/*") {
		name := filepath.Base(path)
		t.Run(name, func(t *testing.T) {
			src, opts, err := compileFor(path, cc.Host())
			if err != nil {
				t.Fatalf("compile errors:\n%v", err)
			}
			opts.Warnings = true
			opts.Flags = append(opts.Flags, "-Wall", "-Wextra", "-Werror")
			exe := filepath.Join(t.TempDir(), cc.Executable(name))
			if err := cc.CompileWith(src, exe, opts); err != nil {
				t.Fatal(err)
			}
			out, err := exec.Command(exe).Output()
			if err != nil {
				t.Fatal(err)
			}
			want, err := os.ReadFile(filepath.Join(path, "main.out"))
			if err != nil {
				t.Fatal(err)
			}
			if string(out) != string(want) {
				t.Errorf("printed %q, want %q", out, want)
			}
		})
	}
}
