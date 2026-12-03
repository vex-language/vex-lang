package codegen

import (
	"strings"
	"testing"

	"github.com/vex-language/vex-lang/compiler/diag"
	"github.com/vex-language/vex-lang/compiler/parser"
	"github.com/vex-language/vex-lang/compiler/types"
)

// Returns the checked program [src].
func check(t *testing.T, src string) *types.Info {
	t.Helper()
	f := diag.NewFile("main.vx", src)
	tree, err := parser.Parse(f)
	if err != nil {
		t.Fatalf("syntax errors:\n%v", err)
	}
	info, err := types.Check(f, tree)
	if err != nil {
		t.Fatalf("type errors:\n%v", err)
	}
	return info
}

// The header of a library declares the runtime's entry points, the
// exported functions and the extern structs they use, each after the
// structs it holds.
func TestLibraryHeader(t *testing.T) {
	info := check(t, `extern struct Point {
    x: int32
    y: int32
}

extern struct Rect {
    origin: Point
    corners: [2 of Point]
}

export fn area(r: Rect, scale: float) -> int => 0
export fn ready(name: string) -> bool => true

fn main() {}
`)
	h := Header(info, "my-app")
	for _, want := range []string{
		"#ifndef VEX_MY_APP_H\n",
		"void vex_start(void);\n",
		"int64_t vex_poll(void);\n",
		"void vex_release(void *ctx);\n",
		"typedef struct {\n    int32_t x;\n    int32_t y;\n} C_Point;\n\ntypedef struct {\n    C_Point origin;\n    C_Point corners[2];\n} C_Rect;\n",
		"int64_t area(C_Rect r, double scale);\n",
		"bool ready(const char * name);\n",
		"extern \"C\" {\n",
	} {
		if !strings.Contains(h, want) {
			t.Errorf("header lacks %q:\n%s", want, h)
		}
	}
}

// A library's C has vex_start in place of main, and an async main that
// may fail leaves its future for vex_poll to check.
func TestLibraryStart(t *testing.T) {
	info := check(t, `async fn pause() {}

async fn main() throws {
    await pause()
    throw Error("late")
}
`)
	src := GenerateWith(info, "main.vx", Options{Library: true})
	if strings.Contains(src, "int main(") {
		t.Error("a library has a C main")
	}
	for _, want := range []string{"void vex_start(void) {\n    vx_lib_init();", "vx_main_future = f;", "vx_main_uncaught = vx_main_failed;"} {
		if !strings.Contains(src, want) {
			t.Errorf("C lacks %q", want)
		}
	}
}
