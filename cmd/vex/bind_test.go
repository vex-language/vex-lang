package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vex-language/vex-lang/compiler/bind"
)

func TestBindUsage(t *testing.T) {
	for _, args := range [][]string{{"bind"}, {"bind", "go", "x.h"}, {"bind", "c"}, {"bind", "c", "a.h", "b.h"}} {
		if code, _, errOut := runCLI(args...); code != exitUsage || !strings.Contains(errOut, "Usage: vex bind c") {
			t.Errorf("%q: code %d, stderr %q", args, code, errOut)
		}
	}
	code, out, _ := runCLI("help", "bind")
	if code != exitOK || !strings.Contains(out, "Usage: vex bind c <header>") || !strings.Contains(out, "--prefix") || !strings.Contains(out, "bind = [{") {
		t.Errorf("help bind: code %d, output %q", code, out)
	}
}

func TestBindCommand(t *testing.T) {
	if err := bind.Available(); err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "inc"), 0o755)
	os.WriteFile(filepath.Join(dir, "inc", "lib.h"), []byte("#define LIB_MAX 3\nint lib_get(void);\nint other(void);\n"), 0o644)
	header := filepath.Join(dir, "inc", "lib.h")
	code, out, errOut := runCLI("bind", "c", header, "--prefix", "lib_,LIB_")
	if code != exitOK || !strings.Contains(out, "pub extern fn lib_get() -> int32\n") || !strings.Contains(out, "pub extern const LIB_MAX: int\n") || strings.Contains(out, "other") {
		t.Errorf("code %d, stderr %q, output:\n%s", code, errOut, out)
	}
	outFile := filepath.Join(dir, "lib.vx")
	code, _, errOut = runCLI("bind", "c", "--prefix", "lib_", "-o", outFile, "-I", filepath.Join(dir, "inc"), "-D", "UNUSED=1", "lib.h")
	if code != exitOK || !strings.Contains(errOut, "1 declarations, 0 C names not bound") {
		t.Errorf("code %d, stderr %q", code, errOut)
	}
	if src, _ := os.ReadFile(outFile); !strings.Contains(string(src), "pub extern fn lib_get() -> int32\n") {
		t.Errorf("wrote:\n%s", src)
	}
	os.WriteFile(filepath.Join(dir, "inc", "db.h"), []byte("typedef struct db db;\nint db_open(const char *path, db **out);\nvoid db_close(db *d);\n"), 0o644)
	code, out, errOut = runCLI("bind", "c", filepath.Join(dir, "inc", "db.h"), "--release", "db=db_close")
	if code != exitOK || !strings.Contains(out, "pub extern type Db as \"db\" release \"db_close\"\n") || !strings.Contains(out, "pub extern fn db_open(path: string, out: Pointer<Db>) -> int32\n") {
		t.Errorf("--release: code %d, stderr %q, output:\n%s", code, errOut, out)
	}
	if code, _, errOut := runCLI("bind", "c", "db.h", "--release", "db"); code != exitUsage || !strings.Contains(errOut, "--release takes type=function") {
		t.Errorf("bad --release: code %d, stderr %q", code, errOut)
	}
	if code, _, errOut := runCLI("bind", "c", "missing_header.h"); code != exitError || !strings.Contains(errOut, "missing_header.h") {
		t.Errorf("missing header: code %d, stderr %q", code, errOut)
	}
}

// Copies the files of the folder [src] into [dst].
func copyDir(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		if info.IsDir() {
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dst, rel), data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

// A project with a bind entry writes its declarations again when the
// header changes, and the program calls what the header added.
func TestBindOnBuild(t *testing.T) {
	needCC(t)
	if err := bind.Available(); err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	copyDir(t, filepath.Join("..", "..", "tests", "run", "cbind"), dir)
	code, out, errOut := runCLI("run", dir)
	if code != exitOK || strings.Contains(errOut, "wrote") || !strings.Contains(out, "visit 3 4.5") {
		t.Fatalf("unchanged project: code %d, stderr %q, output %q", code, errOut, out)
	}

	h := filepath.Join(dir, "native", "geom.h")
	src, _ := os.ReadFile(h)
	src = []byte(strings.Replace(string(src), "#endif", "int32_t geom_answer(void);\n\n#endif", 1))
	os.WriteFile(h, src, 0o644)
	c := filepath.Join(dir, "native", "geom.c")
	csrc, _ := os.ReadFile(c)
	os.WriteFile(c, append(csrc, "\nint32_t geom_answer(void) { return 42; }\n"...), 0o644)
	os.WriteFile(filepath.Join(dir, "main.vx"), []byte("fn main() {\n    println(geom_answer(), GEOM_MAX_SHAPES)\n}\n"), 0o644)

	code, out, errOut = runCLI("run", dir)
	if code != exitOK || out != "42 16\n" || !strings.Contains(errOut, "wrote geom.vx from its C header") {
		t.Fatalf("changed header: code %d, stderr %q, output %q", code, errOut, out)
	}
	gen, _ := os.ReadFile(filepath.Join(dir, "geom.vx"))
	if !strings.Contains(string(gen), "pub extern fn geom_answer() -> int32\n") {
		t.Errorf("geom.vx:\n%s", gen)
	}
	if code, _, errOut = runCLI("check", dir); code != exitOK || strings.Contains(errOut, "wrote") {
		t.Errorf("second build: code %d, stderr %q", code, errOut)
	}
}
