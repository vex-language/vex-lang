package codegen

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/vex-language/vex-lang/compiler/cc"
	"github.com/vex-language/vex-lang/compiler/modules"
	"github.com/vex-language/vex-lang/compiler/types"
)

// Returns the C code of the project in [files], whose main module is
// main.vx.
func generateProject(t *testing.T, files map[string]string) string {
	t.Helper()
	fsys := fstest.MapFS{"app/package.toml": {Data: []byte("[package]\nname = \"app\"\n")}}
	for name, src := range files {
		fsys["app/"+name] = &fstest.MapFile{Data: []byte(src)}
	}
	prog, err := modules.LoadFS(fsys, "app", "app", true)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	info, err := types.CheckProgram(prog)
	if err != nil {
		t.Fatalf("type errors:\n%v", err)
	}
	return Generate(info, "main.vx")
}

// Builds and runs the project in [files], returning what it prints.
func runProject(t *testing.T, files map[string]string) string {
	t.Helper()
	src := generateProject(t, files)
	if _, err := cc.Command(); err != nil {
		t.Skip(err)
	}
	exe := filepath.Join(t.TempDir(), "main")
	if err := cc.Compile(src, exe); err != nil {
		t.Fatal(err)
	}
	out, errOut, code := execute(t, exe, "")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	return out
}

func TestGlobalsFromOtherModules(t *testing.T) {
	got := runProject(t, map[string]string{
		"lay/lay.vx": `pub struct Font {
    pub size: int
    pub static let body = Font(size: 14)
    pub static let sizes = [12, 14]
}

pub let big = Font(size: 20)
`,
		"main.vx": `import "lay"

struct Key<T> {
    pub let value: T
}

struct Theme {
    key = Key(lay.Font.sizes)
}

let body = Key(lay.Font.body)
let big = Key(lay.big)
let theme = Theme()

fn main() {
    println(body.value.size, big.value.size, theme.key.value)
}
`,
	})
	if want := "14 20 [12, 14]\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestFunctionValuesInGlobals(t *testing.T) {
	files := map[string]string{
		"lay/lay.vx": `pub fn shout(s: string) -> string => s.upper()

pub struct Greeter {
    pub static fn greet(s: string) -> string => "hi " + s
}
`,
		"main.vx": `import "lay"

struct Opener {
    open: fn(string) -> string
}

struct Holder {
    opener: Opener = Opener(open: exclaim)
    static let shared = Opener(open: lay.Greeter.greet)
}

fn exclaim(s: string) -> string => s + "!"

let local = Opener(open: exclaim)
let remote = Opener(open: lay.shout)
let holder = Holder()

fn main() {
    println(local.open("a"), remote.open("b"), holder.opener.open("c"), Holder.shared.open("d"))
}
`,
	}
	src := generateProject(t, files)
	used := regexp.MustCompile(`\bfnv_\w+`).FindAllString(src, -1)
	if len(used) == 0 {
		t.Fatal("no function value wrappers")
	}
	for _, name := range used {
		if !strings.Contains(src, "VX_PFN vx_str "+name+"(") {
			t.Errorf("%s is used but not declared", name)
		}
	}
	if got, want := runProject(t, files), "a! B c! hi d\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
