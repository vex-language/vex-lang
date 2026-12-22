package modules

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/vex-language/vex-lang/compiler/diag"
)

const project = "[package]\nname = \"app\"\n"

// Loads the project in [files] and returns its errors as
// `file:line:col: message` lines.
func loadErrors(t *testing.T, files map[string]string) string {
	t.Helper()
	fsys := fstest.MapFS{}
	for name, src := range files {
		fsys["app/"+name] = &fstest.MapFile{Data: []byte(src)}
	}
	_, err := LoadFS(fsys, "app", "app", true)
	return formatErrors(err)
}

// Returns [err] as `file:line:col: message` lines.
func formatErrors(err error) string {
	if err == nil {
		return ""
	}
	var list diag.List
	if !errors.As(err, &list) {
		return filepath.ToSlash(err.Error())
	}
	list.Sort()
	var out []string
	for _, d := range list {
		name := ""
		if d.File != nil {
			name = filepath.ToSlash(d.File.Name) + ":"
		}
		out = append(out, fmt.Sprintf("%s%s: %s", name, d.Pos, d.Message))
	}
	return strings.Join(out, "\n")
}

func TestLoad(t *testing.T) {
	fsys := fstest.MapFS{
		"app/package.toml":  {Data: []byte(project)},
		"app/main.vx":       {Data: []byte("import \"models\"\nimport \"vex:math\"\nfn main() {}\n")},
		"app/extra.vx":      {Data: []byte("fn helper() {}\n")},
		"app/models/a.vx":   {Data: []byte("import \"../util\" as u\npub fn f() {}\n")},
		"app/util/util.vx":  {Data: []byte("import \"../models\"\npub fn g() {}\n")},
		"app/notes/todo.md": {Data: []byte("not code")},
	}
	prog, err := LoadFS(fsys, "app", "app", true)
	if err != nil {
		t.Fatal(err)
	}
	if prog.Name != "app" || !prog.Root.Root || len(prog.Root.Files) != 2 {
		t.Fatalf("root: name %q, files %d", prog.Name, len(prog.Root.Files))
	}
	var got []string
	for _, m := range prog.Modules {
		got = append(got, fmt.Sprintf("%s=%s(%d)", m.Path, m.Name, len(m.Files)))
	}
	// The root comes first, then modules in the order they are imported;
	// util and models import each other. The core module comes last.
	if want := "=main(2) models=models(1) vex:math=math(1) ../util=util(1) vex:core=core(4)"; strings.Join(got, " ") != want {
		t.Errorf("modules\n got %s\nwant %s", strings.Join(got, " "), want)
	}
	models := prog.Modules[1]
	if imp := models.Imports[models.Files[0]]["u"]; imp == nil || imp.Module != prog.Modules[3] {
		t.Errorf("models doesn't import util as u")
	}
}

func TestLoadLibLayout(t *testing.T) {
	fsys := fstest.MapFS{
		"app/package.toml":         {Data: []byte(project)},
		"app/README.md":            {Data: []byte("# app")},
		"app/lib/main.vx":          {Data: []byte("import \"kit\"\nexport \"src/core\" show Point\nfn main() {}\n")},
		"app/lib/kit/kit.vx":       {Data: []byte("export \"../src/core\"\n")},
		"app/lib/src/core/core.vx": {Data: []byte("import \"../draw\"\npub struct Point {}\n")},
		"app/lib/src/draw/draw.vx": {Data: []byte("pub fn line() {}\n")},
		"app/tools/tool.vx":        {Data: []byte("not loaded")},
		"plain/package.toml":       {Data: []byte(project)},
		"plain/main.vx":            {Data: []byte("import \"lib\"\nfn main() {}\n")},
		"plain/lib/lib.vx":         {Data: []byte("pub fn f() {}\n")},
		"outside/package.toml":     {Data: []byte(project)},
		"outside/lib/main.vx":      {Data: []byte("import \"../tools\"\nfn main() {}\n")},
		"outside/tools/tool.vx":    {Data: []byte("pub fn f() {}\n")},
	}
	prog, err := LoadFS(fsys, "app", "app", true)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, m := range prog.Modules {
		got = append(got, fmt.Sprintf("%s=%s(%d,%v)", m.Path, m.Name, len(m.Exports), m.Private()))
	}
	if want := "=main(1,false) kit=kit(1,false) src/core=core(0,true) ../draw=draw(0,true) vex:core=core(0,false)"; strings.Join(got, " ") != want {
		t.Errorf("modules\n got %s\nwant %s", strings.Join(got, " "), want)
	}
	if name := prog.Root.Files[0].Name; filepath.ToSlash(name) != "app/lib/main.vx" {
		t.Errorf("root file %s", name)
	}
	if ex := prog.Modules[1].Exports[0]; ex.Module != prog.Modules[2] {
		t.Errorf("kit exports %v", ex.Module.Path)
	}

	// With .vx files beside package.toml, lib is an ordinary module.
	prog, err = LoadFS(fsys, "plain", "plain", true)
	if err != nil {
		t.Fatal(err)
	}
	if len(prog.Modules) != 3 || prog.Modules[1].Path != "lib" || prog.Modules[1].Private() {
		t.Errorf("plain layout: %d modules", len(prog.Modules))
	}

	// Imports from lib stay inside lib.
	if _, err := LoadFS(fsys, "outside", "outside", true); err == nil || !strings.Contains(err.Error(), "'../tools' is outside the project") {
		t.Errorf("outside lib: %v", err)
	}
}

func TestLoadErrors(t *testing.T) {
	tests := []struct {
		name  string
		files map[string]string
		want  string
	}{
		{"no project file", map[string]string{"main.vx": "fn main() {}"},
			"no package.toml in app; create one with:\n\n[package]\nname = \"app\""},
		{"no source files", map[string]string{"package.toml": project}, "no .vx files in app"},
		{"unknown std module", map[string]string{"package.toml": project, "main.vx": "import \"vex:nope\"\n"},
			"app/main.vx:1:8: unknown module 'vex:nope'"},
		{"package imports", map[string]string{"package.toml": project, "main.vx": "import \"package:ui\"\n"},
			"app/main.vx:1:8: no package 'ui' in package.toml"},
		{"unknown scheme", map[string]string{"package.toml": project, "main.vx": "import \"http:x\"\n"},
			"app/main.vx:1:8: unknown import scheme in 'http:x'"},
		{"absolute", map[string]string{"package.toml": project, "main.vx": "import \"/etc\"\n"},
			"app/main.vx:1:8: import paths must be relative"},
		{"outside", map[string]string{"package.toml": project, "main.vx": "import \"../other\"\n"},
			"app/main.vx:1:8: '../other' is outside the project"},
		{"own folder", map[string]string{"package.toml": project, "main.vx": "import \".\"\n"},
			"app/main.vx:1:8: a module can't import its own folder"},
		{"missing folder", map[string]string{"package.toml": project, "main.vx": "import \"models\"\n"},
			"app/main.vx:1:8: no folder 'models'"},
		{"empty folder", map[string]string{"package.toml": project, "main.vx": "import \"docs\"\n", "docs/a.md": "x"},
			"app/main.vx:1:8: folder 'docs' has no .vx files"},
		{"keyword name", map[string]string{"package.toml": project, "main.vx": "import \"as\"\nfn main() {}", "as/a.vx": "pub fn f() {}"}, ""},
		{"bad name", map[string]string{"package.toml": project, "main.vx": "import \"my-lib\"\nfn main() {}", "my-lib/a.vx": "pub fn f() {}"}, ""},
		{"parent folder", map[string]string{"package.toml": project, "main.vx": "import \"m\"\nfn main() {}", "m/a.vx": "import \"..\"\nimport \"../..\"\n"},
			"app/m/a.vx:2:8: '../..' is outside the project"},
		{"same path twice", map[string]string{"package.toml": project, "main.vx": "import \"m\"\nfn main() {}", "m/a.vx": "import \"..\"\nimport \"..\"\n"},
			"app/m/a.vx:2:8: '..' is already imported on line 1"},
		{"renamed keyword", map[string]string{"package.toml": project, "main.vx": "import \"as\" as helpers\nfn main() {}", "as/a.vx": "pub fn f() {}"}, ""},
		{"twice", map[string]string{"package.toml": project, "main.vx": "import \"vex:math\"\nimport \"m/math\"\n", "m/math/a.vx": "pub fn f() {}"},
			"app/main.vx:2:8: 'math' is already imported on line 1"},
		{"std imports folders", map[string]string{"package.toml": project, "main.vx": "import \"vex:math\"\nfn main() {}"}, ""},
		{"syntax error in module", map[string]string{"package.toml": project, "main.vx": "import \"m\"\n", "m/a.vx": "fn {"},
			"app/m/a.vx:1:4: expected a function name, found '{'"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := loadErrors(t, tt.files); got != tt.want {
				t.Errorf("\n got %q\nwant %q", got, tt.want)
			}
		})
	}
}

func TestLoadFile(t *testing.T) {
	fsys := fstest.MapFS{
		"dir/hello.vx":     {Data: []byte("import \"vex:strings\"\nimport \"lib\"\nfn main() {}\n")},
		"dir/lib/lib.vx":   {Data: []byte("pub fn f() {}\n")},
		"dir/package.toml": {Data: []byte("not toml at all")},
	}
	prog, err := LoadFS(fsys, "dir/hello.vx", "dir/hello.vx", false)
	if err != nil {
		t.Fatal(err)
	}
	if prog.Name != "" || len(prog.Modules) != 4 || filepath.ToSlash(prog.Root.Files[0].Name) != "dir/hello.vx" {
		t.Fatalf("name %q, %d modules, root file %q", prog.Name, len(prog.Modules), prog.Root.Files[0].Name)
	}
	if got := filepath.ToSlash(prog.Modules[2].Files[0].Name); got != "dir/lib/lib.vx" {
		t.Errorf("module file shown as %q", got)
	}
}

func TestLoadFileAtRoot(t *testing.T) {
	fsys := fstest.MapFS{
		"hello.vx":   {Data: []byte("import \"lib\"\nfn main() {}\n")},
		"lib/lib.vx": {Data: []byte("pub fn f() {}\n")},
	}
	if _, err := LoadFS(fsys, "hello.vx", "hello.vx", false); err != nil {
		t.Fatal(err)
	}
	fsys["hello.vx"] = &fstest.MapFile{Data: []byte("import \"../lib\"\nfn main() {}\n")}
	if _, err := LoadFS(fsys, "hello.vx", "hello.vx", false); err == nil || !strings.Contains(err.Error(), "outside the project") {
		t.Errorf("import above the root: %v", err)
	}
}

func TestParseProject(t *testing.T) {
	tests := []struct {
		src, want string
	}{
		{"# comment\n[package]\nname = \"app\" # trailing\nversion = \"1.0\"\nvex = \"0.1\"\n\n[dependencies]\nui = { git = \"x\" }\n", ""},
		{"[package]\r\nname = \"app\"\r\n", ""},
		{"[package]\nversion = \"1\"\n", "1:1: the project file needs a package name"},
		{"[pkg]\nname = \"a\"\n", "1:1: unknown section [pkg]"},
		{"[package\n", "1:1: unterminated section header"},
		{"[package]\nname\n", "2:1: expected a key and a value"},
		{"[package]\nname = app\n", "2:8: the value of 'name' must be a string in quotes"},
		{"[package]\nname = \"pub\"\n", "2:8: 'pub' isn't a valid package name"},
		{"[package]\nname = \"my-app\"\n", "2:8: 'my-app' isn't a valid package name"},
		{"[package]\nname = \"a\"\nname = \"b\"\n", "3:1: 'name' is already set on line 2"},
		{"[package]\n  name = \"a\"\n  colour = \"red\"\n", "3:3: unknown key 'colour' in [package]"},
	}
	for _, tt := range tests {
		f := diag.NewFile("package.toml", tt.src)
		p, errs := ParseProject(f)
		var got []string
		for _, d := range errs {
			got = append(got, d.Error())
		}
		if strings.Join(got, "\n") != tt.want {
			t.Errorf("%q:\n got %q\nwant %q", tt.src, strings.Join(got, "\n"), tt.want)
		}
		if tt.want == "" && p.Name != "app" {
			t.Errorf("%q: name %q", tt.src, p.Name)
		}
	}
}

func TestProjectC(t *testing.T) {
	src := `[package]
name = "app"

[c]
sources = [
    "native/a.c",   # first
    "lib/b.o",
]
libs = ["z", "sqlite3"]
flags = ["-DNAME=\"x, y\"", "-Inative", "-O3", "-Wall", "-Wno-unused", "-fvisibility=hidden", "-mmacosx-version-min=11.0", "-std=c11"]
`
	p, errs := ParseProject(diag.NewFile("package.toml", src))
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	got := fmt.Sprintf("%q %q %q", p.CSources, p.CLibs, p.CFlags)
	if want := `["native/a.c" "lib/b.o"] ["z" "sqlite3"] ["-DNAME=\"x, y\"" "-Inative" "-O3" "-Wall" "-Wno-unused" "-fvisibility=hidden" "-mmacosx-version-min=11.0" "-std=c11"]`; got != want {
		t.Errorf("\n got %s\nwant %s", got, want)
	}
	prog := &Program{Dir: "/proj", CSources: p.CSources, CLibs: p.CLibs, CFlags: p.CFlags}
	opts := prog.CCOptions()
	for i := range opts.Sources {
		opts.Sources[i] = filepath.ToSlash(opts.Sources[i])
	}
	for i := range opts.Flags {
		opts.Flags[i] = filepath.ToSlash(opts.Flags[i])
	}
	got = fmt.Sprintf("%q %q %q", opts.Sources, opts.Libs, opts.Flags)
	if want := `["/proj/native/a.c" "/proj/lib/b.o"] ["z" "sqlite3"] ["-DNAME=\"x, y\"" "-I/proj/native" "-O3" "-Wall" "-Wno-unused" "-fvisibility=hidden" "-mmacosx-version-min=11.0" "-std=c11"]`; got != want {
		t.Errorf("options\n got %s\nwant %s", got, want)
	}

	tests := []struct{ src, want string }{
		{"[c]\nsources = \"a.c\"\n", "2:11: the value of 'sources' must be a list of strings"},
		{"[c]\nsources = [\"../x.c\"]\n", "2:11: '../x.c' is outside the project"},
		{"[c]\nsources = [\"/x.c\"]\n", "2:11: '/x.c' is outside the project"},
		{"[c]\nsources = [\"x.py\"]\n", "2:11: 'x.py' isn't a C source file"},
		{"[c]\nframeworks = [\"-framework UIKit\"]\n", "2:14: '-framework UIKit' isn't a framework name"},
		{"[c]\nlibs = [\"-lz\"]\n", "2:8: '-lz' isn't a library name"},
		{"[c]\nheaders = [\"<stdio.h>\", \"x.c\"]\n", "2:11: '<stdio.h>' isn't a C header\n2:11: 'x.c' isn't a C header"},
		{"[c]\nflags = [\"-o\", \"out\"]\n", "2:9: flag '-o' isn't allowed\n2:9: flag 'out' isn't allowed"},
		{"[c]\nflags = [\"-D\"]\n", "2:9: flag '-D' isn't allowed"},
		{"[c]\nflags = [\"-fplugin=/tmp/x.dylib\"]\n", "2:9: flag '-fplugin=/tmp/x.dylib' isn't allowed"},
		{"[c]\nflags = [\"-Wl,-o,/tmp/x\"]\n", "2:9: flag '-Wl,-o,/tmp/x' isn't allowed"},
		{"[c]\nflags = [\"-Wp,-MD,/tmp/x\"]\n", "2:9: flag '-Wp,-MD,/tmp/x' isn't allowed"},
		{"[c]\nflags = [\"-I../../..\"]\n", "2:9: flag '-I../../..' isn't allowed"},
		{"[c]\nflags = [\"-L/usr/lib\"]\n", "2:9: flag '-L/usr/lib' isn't allowed"},
		{"[c]\nflags = [\"-fprofile-generate\"]\n", "2:9: flag '-fprofile-generate' isn't allowed"},
		{"[c]\nhost = [\"../x.m\"]\n", "2:8: '../x.m' is outside the project"},
		{"[c]\nhost = [\"x.o\"]\n", "2:8: 'x.o' isn't a C source file"},
		{"[c]\nexports = [\"_x\", \"a-b\"]\n", "2:11: 'a-b' isn't a C symbol name"},
		{"[c.ios]\nhost = [\"native/glue.m\"]\nexports = [\"app_init\"]\n", ""},
		{"[c]\ncolour = []\n", "2:1: unknown key 'colour' in [c]"},
		{"[c.linux]\ncolour = []\n", "2:1: unknown key 'colour' in [c.linux]"},
		{"[c.bsd]\nlibs = []\n", "1:1: unknown target 'bsd'"},
		{"[c.ios-sim]\nlibs = []\n", "1:1: unknown target 'ios-sim'"},
		{"[c.rp2040]\nlibs = []\n", "1:1: unknown target 'rp2040'"},
		{"[c.ios]\nlibs = [\"z\"]\n\n[c.ios-sim-arm64]\nlibs = [\"m\"]\n\n[c.linux-arm64]\nlibs = []\n", ""},
		{"[c]\nlibs = [\"z\"]\nlibs = []\n", "3:1: 'libs' is already set on line 4"},
		{"[c]\nlibs = [\"z\"\n", "2:8: the value of 'libs' must be a list of strings"},
	}
	for _, tt := range tests {
		_, errs := ParseProject(diag.NewFile("package.toml", "[package]\nname = \"app\"\n"+tt.src))
		var got []string
		for _, d := range errs {
			d.Pos.Line -= 2
			got = append(got, d.Error())
		}
		if strings.Join(got, "\n") != tt.want {
			t.Errorf("%q:\n got %q\nwant %q", tt.src, strings.Join(got, "\n"), tt.want)
		}
	}
}

func TestProjectBind(t *testing.T) {
	src := `[package]
name = "app"

[c]
bind = [
    { header = "native/geom.h", prefix = "geom_", out = "geom.vx" },
    { header = "sqlite3.h", prefix = ["sqlite3_", "SQLITE_"], out = "db/sqlite.vx" }, # system header
    { header = "z.h", prefix = "z_, Z_", out = "z.vx", release = { z_stream = "z_end", "z_file" = "z_close" }, async = ["z_watch", "z_read.onData"] },
]
headers = ["native/geom.h"]
`
	p, errs := ParseProject(diag.NewFile("package.toml", src))
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	if got := fmt.Sprintf("%q %q", p.CBinds, p.CHeaders); got != `[{"native/geom.h" ["geom_"] "geom.vx" map[] []} {"sqlite3.h" ["sqlite3_" "SQLITE_"] "db/sqlite.vx" map[] []} {"z.h" ["z_" "Z_"] "z.vx" map["z_file":"z_close" "z_stream":"z_end"] ["z_watch" "z_read.onData"]}] ["native/geom.h"]` {
		t.Errorf("got %s", got)
	}
	fsys := fstest.MapFS{
		"app/package.toml": {Data: []byte(src)},
		"app/main.vx":      {Data: []byte("fn main() {}\n")},
	}
	prog, err := LoadFS(fsys, "app", "app", true)
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprintf("%q", prog.CHeaders); got != `["native/geom.h" "sqlite3.h" "z.h"]` {
		t.Errorf("headers %s", got)
	}

	tests := []struct{ src, want string }{
		{"[c]\nbind = \"x.h\"\n", "2:8: the value of 'bind' must be a list of tables such as { header = \"lib.h\", out = \"lib.vx\" }"},
		{"[c]\nbind = [{ header = \"x.h\" }]\n", "2:8: a bind entry needs a header and an out file"},
		{"[c]\nbind = [{ header = \"x.c\", out = \"x.vx\" }]\n", "2:8: the header of a bind entry must name a header such as \"native/lib.h\""},
		{"[c]\nbind = [{ header = \"x.h\", out = \"../x.vx\" }]\n", "2:8: the out of a bind entry must be a .vx file inside the project, such as \"lib.vx\""},
		{"[c]\nbind = [{ header = \"x.h\", out = \"x.go\" }]\n", "2:8: the out of a bind entry must be a .vx file inside the project, such as \"lib.vx\""},
		{"[c]\nbind = [{ header = \"x.h\", out = \"x.vx\", colour = \"red\" }]\n", "2:8: unknown key 'colour' in a bind entry; use header, prefix, out, release and async"},
		{"[c]\nbind = [{ header = \"x.h\", out = \"x.vx\", async = [\"a.b.c\"] }]\n", "2:8: async must list C functions or function.param names, such as [\"download\", \"watch.onChange\"]"},
		{"[c]\nbind = [{ header = \"x.h\" out = \"x.vx\" }]\n", "2:8: separate the keys of a bind entry with commas"},
		{"[c]\nbind = [{ header = \"x.h\", out = \"x.vx\", release = \"x_free\" }]\n", "2:8: release must be a table of C type names and their release functions, such as { sqlite3 = \"sqlite3_close\" }"},
		{"[c]\nbind = [{ header = \"x.h\", out = \"x.vx\", release = { x = \"not a name\" } }]\n", "2:8: release must be a table of C type names and their release functions, such as { sqlite3 = \"sqlite3_close\" }"},
		{"[c]\nbind = [{ header = \"x.h\", out = \"x.vx\", prefix = { a = \"b\" } }]\n", "2:8: the value of 'prefix' must be a string or a list of strings"},
		{"[c.linux]\nbind = []\n", "2:1: 'bind' goes in [c], not [c.linux]"},
	}
	for _, tt := range tests {
		_, errs := ParseProject(diag.NewFile("package.toml", "[package]\nname = \"app\"\n"+tt.src))
		var got []string
		for _, d := range errs {
			d.Pos.Line -= 2
			got = append(got, d.Error())
		}
		if strings.Join(got, "\n") != tt.want {
			t.Errorf("%q:\n got %q\nwant %q", tt.src, strings.Join(got, "\n"), tt.want)
		}
	}
}

func TestCHeaderPaths(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "native"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "native", "config.h"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	prog := &Program{Dir: dir, CHeaders: []string{"native/config.h", "stdio.h"}}
	got := prog.CHeaderPaths()
	if want := []string{filepath.ToSlash(filepath.Join(dir, "native", "config.h")), "stdio.h"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestLoadCSources(t *testing.T) {
	fsys := fstest.MapFS{
		"app/package.toml": {Data: []byte(project + "[c]\nsources = [\"native/missing.c\"]\n")},
		"app/main.vx":      {Data: []byte("fn main() {}\n")},
	}
	_, err := LoadFS(fsys, "app", "app", true)
	if err == nil || filepath.ToSlash(err.Error()) != "app/package.toml: C source 'native/missing.c' not found" {
		t.Errorf("got %v", err)
	}
}

// Host sources and exports of [c] and the target's section reach the C
// compiler's options, with those of packages.
func TestProjectCHost(t *testing.T) {
	p, errs := ParseProject(diag.NewFile("package.toml", "[package]\nname = \"app\"\n\n[c]\nexports = [\"a\"]\n\n[c.ios]\nhost = [\"native/glue.m\"]\nexports = [\"b\"]\n"))
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	c := p.CFor(Target{OS: "ios", Arch: "arm64"})
	if got := fmt.Sprintf("%q %q", c.CHost, c.CExports); got != `["native/glue.m"] ["a" "b"]` {
		t.Errorf("ios: %s", got)
	}
	if c := p.CFor(Target{OS: "macos", Arch: "arm64"}); len(c.CHost) != 0 {
		t.Errorf("macos host: %q", c.CHost)
	}
	prog := &Program{Dir: "/proj", CHost: c.CHost, CExports: c.CExports,
		CPackages: []*CPackage{{Name: "ui", Dir: "/ui", Host: []string{"h.c"}, Exports: []string{"b", "c"}}}}
	opts := prog.CCOptions()
	got := fmt.Sprintf("%q %q %q", filepath.ToSlash(opts.HostSources[0]), filepath.ToSlash(opts.Packages[0].Host[0]), opts.Exports)
	if want := `"/proj/native/glue.m" "/ui/h.c" ["a" "b" "c"]`; got != want {
		t.Errorf("options\n got %s\nwant %s", got, want)
	}
}

func TestProjectCTargets(t *testing.T) {
	host := Host().OS
	other := "windows"
	if host == "windows" {
		other = "linux"
	}
	fsys := fstest.MapFS{
		"app/package.toml": {Data: []byte("[package]\nname = \"app\"\n\n[c]\nsources = [\"all.c\"]\nlibs = [\"z\"]\n\n[c." + host + "]\nsources = [\"host.c\"]\nlibs = [\"m\"]\n\n[c." + other + "]\nsources = [\"missing.c\"]\n")},
		"app/main.vx":      {Data: []byte("fn main() {}\n")},
		"app/all.c":        {Data: []byte("")},
		"app/host.c":       {Data: []byte("")},
	}
	prog, err := LoadFS(fsys, "app", "app", true)
	if err != nil {
		t.Fatal(err)
	}
	got := fmt.Sprintf("%q %q", prog.CSources, prog.CLibs)
	if want := `["all.c" "host.c"] ["z" "m"]`; got != want {
		t.Errorf("\n got %s\nwant %s", got, want)
	}
}

func TestLoadTests(t *testing.T) {
	fsys := fstest.MapFS{
		"app/package.toml":      {Data: []byte("[package]\nname = \"app\"\n")},
		"app/main.vx":           {Data: []byte("import \"util\"\n\nfn main() {}\n\ntest \"in main\" {\n}\n")},
		"app/main_test.vx":      {Data: []byte("test \"in a test file\" throws {\n}\n")},
		"app/util/util.vx":      {Data: []byte("pub fn one() -> int => 1\n\ntest \"in a dependency\" {\n}\n")},
		"app/util/util_test.vx": {Data: []byte("test \"in a dependency's test file\" {\n}\n")},
	}
	count := func(p *Program) (files, decls int) {
		for _, m := range p.Modules {
			if m.Core() {
				continue
			}
			for _, tree := range m.Trees {
				files++
				decls += len(tree.Decls)
			}
		}
		return
	}
	prog, err := LoadFS(fsys, "app", "app", true)
	if err != nil {
		t.Fatal(err)
	}
	if files, decls := count(prog); files != 2 || decls != 2 || len(prog.Tests) != 0 || prog.Testing {
		t.Errorf("build: %d files, %d declarations, %d tests", files, decls, len(prog.Tests))
	}
	prog, err = LoadTestsFS(fsys, "app", "app", true)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range prog.Tests {
		names = append(names, f.Name.Name+" "+f.Test)
	}
	got := strings.Join(names, ", ")
	if want := "test#1 in main, test#2 in a test file"; got != want || !prog.Testing {
		t.Errorf("tests: got %q, want %q", got, want)
	}
	if files, decls := count(prog); files != 3 || decls != 4 {
		t.Errorf("test build: %d files, %d declarations", files, decls)
	}
}

// File paths for #callerLocation are relative to the project folder,
// with the package's name in front for a package's files.
func TestSourcePath(t *testing.T) {
	fsys := fstest.MapFS{
		"app/package.toml":         {Data: []byte(project)},
		"app/main.vx":              {Data: []byte("import \"models\"\nimport \"package:charts/line\"\nfn main() {}\n")},
		"app/models/user.vx":       {Data: []byte("pub fn f() {}\n")},
		"cache/charts/a.vx":        {Data: []byte("pub fn g() {}\n")},
		"cache/charts/line/lin.vx": {Data: []byte("pub fn h() {}\n")},
	}
	charts := &Package{Name: "charts", Dir: "cache/charts"}
	prog, err := loadFS(fsys, "app", "app", true, Options{Packages: map[string]*Package{"charts": charts}})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, m := range prog.Modules {
		if m.Std() {
			continue
		}
		for _, f := range m.Files {
			got = append(got, m.SourcePath(f))
		}
	}
	if want := "main.vx models/user.vx package:charts/line/lin.vx"; strings.Join(got, " ") != want {
		t.Errorf("got %s, want %s", strings.Join(got, " "), want)
	}
	single, err := LoadFS(fstest.MapFS{"dir/app.vx": {Data: []byte("fn main() {}\n")}}, "dir/app.vx", "dir/app.vx", false)
	if err != nil {
		t.Fatal(err)
	}
	if got := single.Root.SourcePath(single.Root.Files[0]); got != "app.vx" {
		t.Errorf("single file: got %s, want app.vx", got)
	}
}

func TestLoadPackages(t *testing.T) {
	fsys := fstest.MapFS{
		"app/package.toml":       {Data: []byte(project)},
		"app/main.vx":            {Data: []byte("import \"package:charts\"\nimport \"package:charts/line\" as l\nfn main() {}\n")},
		"cache/charts/a.vx":      {Data: []byte("import \"line\"\nimport \"package:fmt\"\npub fn f() {}\n")},
		"cache/charts/line/l.vx": {Data: []byte("pub fn g() {}\n")},
		"cache/charts/a_test.vx": {Data: []byte("not loaded")},
		"cache/fmt/f.vx":         {Data: []byte("import \"../charts\"\npub fn h() {}\n")},
		"cache/broken/b.vx":      {Data: []byte("import \"package:nope\"\nimport \"package:x/../y\"\nimport \"package:x/z\"\n")},
	}
	fmtPkg := &Package{Name: "fmt", Dir: "cache/fmt"}
	charts := &Package{Name: "charts", Dir: "cache/charts", Deps: map[string]*Package{"fmt": fmtPkg}}
	prog, err := loadFS(fsys, "app", "app", true, Options{Packages: map[string]*Package{"charts": charts}})
	if err == nil {
		t.Fatal("expected an error for an import outside a package")
	}
	if got := formatErrors(err); got != "cache/fmt/f.vx:1:8: '../charts' is outside the package" {
		t.Errorf("error %q", got)
	}
	var got []string
	for _, m := range prog.Modules {
		got = append(got, fmt.Sprintf("%s=%s(%d)", m.Path, m.Name, len(m.Files)))
	}
	if want := "=main(1) package:charts=charts(1) package:charts/line=line(1) package:fmt=fmt(1) vex:core=core(4)"; strings.Join(got, " ") != want {
		t.Errorf("modules\n got %s\nwant %s", strings.Join(got, " "), want)
	}

	broken := &Package{Name: "broken", Dir: "cache/broken"}
	_, err = loadFS(fsys, "app", "app", true, Options{Packages: map[string]*Package{"charts": broken}})
	for _, want := range []string{
		"package 'broken' doesn't depend on 'nope'",
		"'../y' isn't a folder inside the package",
		"package 'broken' doesn't depend on 'x'",
	} {
		if !strings.Contains(formatErrors(err), want) {
			t.Errorf("missing error %q in %v", want, err)
		}
	}
}

func TestCryptoCOptions(t *testing.T) {
	load := func(src string) *Program {
		t.Helper()
		prog, err := LoadFS(fstest.MapFS{"app.vx": {Data: []byte(src)}}, "app.vx", "app.vx", false)
		if err != nil {
			t.Fatal(err)
		}
		return prog
	}
	if opts := load("fn main() {}\n").CCOptions().Merged(); len(opts.Files)+len(opts.LinkArgs) > 0 {
		t.Errorf("a program without vex:crypto brings %v and links %v", opts.Files, opts.LinkArgs)
	}
	prog := load("import \"vex:crypto\"\nfn main() {}\n")
	for os, want := range map[string]string{
		"macos": "cryptokit.swift system.c monocypher-ed25519.c monocypher-ed25519.h monocypher.c monocypher.h",
		"linux": "system.c monocypher-ed25519.c monocypher-ed25519.h monocypher.c monocypher.h",
	} {
		prog.Target.OS = os
		var names []string
		for _, f := range prog.CCOptions().Merged().Files {
			names = append(names, f.Name)
		}
		if got := strings.Join(names, " "); got != want {
			t.Errorf("%s: files %s", os, got)
		}
	}
	for os, want := range map[string]string{"macos": "-framework Security -framework CoreFoundation", "linux": "-lcrypto", "windows": "-lbcrypt"} {
		prog.Target.OS = os
		if got := strings.Join(prog.CCOptions().Merged().LinkArgs, " "); got != want {
			t.Errorf("%s: links %q, want %q", os, got, want)
		}
	}
}

// A program that imports vex:process gets its C file, which needs no
// libraries but Winsock on Windows.
func TestProcessCOptions(t *testing.T) {
	prog, err := LoadFS(fstest.MapFS{"app.vx": {Data: []byte("import \"vex:process\"\nfn main() {}\n")}}, "app.vx", "app.vx", false)
	if err != nil {
		t.Fatal(err)
	}
	for _, os := range []string{"macos", "linux", "windows"} {
		prog.Target.OS = os
		opts := prog.CCOptions().Merged()
		var names []string
		for _, f := range opts.Files {
			names = append(names, f.Name)
		}
		want := ""
		if os == "windows" {
			want = "-lws2_32"
		}
		if got := strings.Join(names, " "); got != "process.c" || strings.Join(opts.LinkArgs, " ") != want {
			t.Errorf("%s: files %q, links %v", os, got, opts.LinkArgs)
		}
	}
}

func TestProjectForIOS(t *testing.T) {
	fsys := fstest.MapFS{
		"app/package.toml": {Data: []byte("[package]\nname = \"app\"\n\n[c]\nsources = [\"all.c\"]\n\n[c.ios]\nsources = [\"glue.m\"]\nframeworks = [\"UIKit\"]\n\n" +
			"[c.ios-sim-arm64]\nflags = [\"-DSIM\"]\n\n[c.ios-arm64]\nsources = [\"missing.c\"]\n\n[c.macos]\nsources = [\"missing.c\"]\n")},
		"app/main.vx": {Data: []byte("import \"vex:os\"\n\nfn main() {}\n")},
		"app/all.c":   {Data: []byte("")},
		"app/glue.m":  {Data: []byte("")},
	}
	sim := Target{OS: "ios", Arch: "arm64", Simulator: true}
	prog, err := loadFS(fsys, "app", "app", true, Options{Target: sim})
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprintf("%q %q %q", prog.CSources, prog.CFrameworks, prog.CFlags); got != `["all.c" "glue.m"] ["UIKit"] ["-DSIM"]` {
		t.Errorf("C code: %s", got)
	}
	src := targetSource(sim, false)
	for _, want := range []string{"@nonExhaustive\npub enum Target {\n    macos\n    linux\n    windows\n    ios\n", "target = Target.ios\n", "arch = Arch.arm64\n", "isSimulator = true\n"} {
		if !strings.Contains(src, want) {
			t.Errorf("target.vx has no %q:\n%s", want, src)
		}
	}
	if src := targetSource(Host(), false); strings.Contains(src, "target = Target.ios") || !strings.Contains(src, "isSimulator = false\n") {
		t.Errorf("host target.vx:\n%s", src)
	}
}

func TestProjectForAnotherTarget(t *testing.T) {
	fsys := fstest.MapFS{
		"app/package.toml": {Data: []byte("[package]\nname = \"app\"\n\n[c.linux]\nsources = [\"linux.c\"]\n\n[c.macos]\nsources = [\"missing.c\"]\n")},
		"app/main.vx":      {Data: []byte("import \"vex:os\"\n\nfn main() {}\n")},
		"app/linux.c":      {Data: []byte("")},
	}
	arm := Target{OS: "linux", Arch: "arm64"}
	prog, err := loadFS(fsys, "app", "app", true, Options{Target: arm})
	if err != nil {
		t.Fatal(err)
	}
	if prog.Target != arm || fmt.Sprint(prog.CSources) != "[linux.c]" || prog.CCOptions().Target != arm {
		t.Errorf("target %v, C sources %q", prog.Target, prog.CSources)
	}
	found := false
	for _, m := range prog.Modules {
		for _, f := range m.Files {
			if strings.HasSuffix(f.Name, "target.vx") {
				found = true
				if !strings.Contains(f.Src, "Target.linux") || !strings.Contains(f.Src, "Arch.arm64") {
					t.Errorf("%s:\n%s", f.Name, f.Src)
				}
			}
		}
	}
	if !found {
		t.Error("vex:os has no target.vx")
	}
}

// The [app] tables belong to the app framework: any keys are kept as
// written, and only their syntax is checked.
func TestProjectApp(t *testing.T) {
	src := "[package]\nname = \"app\"\n\n[app]\ntitle = \"Notes\" # shown on the home screen\nbuild = 12\nportrait = true\n\n" +
		"[app.ios]\nbundle-id = \"com.example.notes\"\ncapabilities = [\n  \"push\",\n  \"icloud\",\n]\nicon = { light = \"icon.png\", dark = \"dark.png\" }\n\n" +
		"[app.android]\n\"min sdk\" = 24\nsizes = [[1, 2], []]\n"
	p, errs := ParseProject(diag.NewFile("package.toml", src))
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	want := map[string]map[string]string{
		"app":         {"title": `"Notes"`, "build": "12", "portrait": "true"},
		"app.ios":     {"bundle-id": `"com.example.notes"`, "capabilities": `[ "push", "icloud", ]`, "icon": `{ light = "icon.png", dark = "dark.png" }`},
		"app.android": {`"min sdk"`: "24", "sizes": "[[1, 2], []]"},
	}
	if !reflect.DeepEqual(p.App, want) {
		t.Errorf("got %q\nwant %q", p.App, want)
	}
	tests := []struct{ src, want string }{
		{"[app.ios]\n", ""},
		{"[app.]\n", "1:1: invalid section name [app.]"},
		{"[app.i os]\n", "1:1: invalid section name [app.i os]"},
		{"[apps]\n", "1:1: unknown section [apps]"},
		{"[app]\nname = Notes\n", "2:8: invalid value for 'name'"},
		{"[app]\nname = \"Notes\n", "2:8: invalid value for 'name'"},
		{"[app]\nsizes = [1, 2\n", "2:9: invalid value for 'sizes'"},
		{"[app]\nicon = { light }\n", "2:8: invalid value for 'icon'"},
		{"[app]\nlist = [,]\n", "2:8: invalid value for 'list'"},
		{"[app]\nmy key = 1\n", "2:1: invalid key 'my key'"},
		{"[app]\nbuild = 1\nbuild = 2\n", "3:1: 'build' is already set on line 4"},
		{"[app.ios]\nbuild = 1\n[app.android]\nbuild = 2\n", ""},
	}
	for _, tt := range tests {
		_, errs := ParseProject(diag.NewFile("package.toml", "[package]\nname = \"app\"\n"+tt.src))
		var got []string
		for _, d := range errs {
			d.Pos.Line -= 2
			got = append(got, d.Error())
		}
		if strings.Join(got, "\n") != tt.want {
			t.Errorf("%q:\n got %q\nwant %q", tt.src, strings.Join(got, "\n"), tt.want)
		}
	}
}

func TestProjectDeploy(t *testing.T) {
	src := "[package]\nname = \"app\"\n\n[deploy]\nhost = \"pi@raspberrypi.local\"\ntarget = \"linux-arm64\"\ndir = \"/home/pi/apps\"\n"
	p, errs := ParseProject(diag.NewFile("package.toml", src))
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	if want := (Deploy{Host: "pi@raspberrypi.local", Target: "linux-arm64", Dir: "/home/pi/apps"}); p.Deploy != want {
		t.Errorf("got %+v, want %+v", p.Deploy, want)
	}
	tests := []struct{ src, want string }{
		{"[deploy]\nport = \"22\"\n", "2:1: unknown key 'port' in [deploy]"},
		{"[deploy]\nhost = pi\n", "2:8: the value of 'host' must be a string in quotes"},
		{"[deploy]\nhost = \"a\"\nhost = \"b\"\n", "3:1: 'host' is already set on line 4"},
	}
	for _, tt := range tests {
		_, errs := ParseProject(diag.NewFile("package.toml", "[package]\nname = \"app\"\n"+tt.src))
		var got []string
		for _, d := range errs {
			d.Pos.Line -= 2
			got = append(got, d.Error())
		}
		if strings.Join(got, "\n") != tt.want {
			t.Errorf("%q:\n got %q\nwant %q", tt.src, strings.Join(got, "\n"), tt.want)
		}
	}
}

// A package's [c] section and the section for the target join the
// program's C code with paths inside the package, and only its include,
// define and library flags reach the program's own C.
func TestLoadPackageC(t *testing.T) {
	fsys := fstest.MapFS{
		"app/package.toml": {Data: []byte("[package]\nname = \"app\"\n\n[c]\nlibs = [\"z\"]\n")},
		"app/main.vx":      {Data: []byte("import \"package:ui\"\nfn main() {}\n")},
		"cache/ui/package.toml": {Data: []byte("[package]\nname = \"ui\"\n\n[c]\nsources = [\"native/ui.c\"]\nlibs = [\"z\", \"m\"]\n" +
			"flags = [\"-Inative\", \"-DUI=1\", \"-O1\", \"-Llib\"]\nheaders = [\"native/ui.h\", \"stdio.h\"]\n\n[c.linux]\nsources = [\"native/x11.c\"]\nlibs = [\"X11\"]\n")},
		"cache/ui/native/ui.c":  {Data: []byte("")},
		"cache/ui/native/x11.c": {Data: []byte("")},
		"cache/ui/ui.vx":        {Data: []byte("import \"package:plain\"\npub fn f() {}\n")},
		"cache/plain/plain.vx":  {Data: []byte("pub fn g() {}\n")},
	}
	plain := &Package{Name: "plain", Dir: "cache/plain"}
	ui := &Package{Name: "ui", Dir: "cache/ui", Deps: map[string]*Package{"plain": plain}}
	linux := Target{OS: "linux", Arch: "x64"}
	prog, err := loadFS(fsys, "app", "app", true, Options{Target: linux, Packages: map[string]*Package{"ui": ui}})
	if err != nil {
		t.Fatal(err)
	}
	if len(prog.CPackages) != 1 {
		t.Fatalf("C packages %v", prog.CPackages)
	}
	c := prog.CPackages[0]
	if got := fmt.Sprintf("%s %q %q", c.Name, c.Sources, c.Libs); got != `ui ["native/ui.c" "native/x11.c"] ["z" "m" "X11"]` {
		t.Errorf("package C: %s", got)
	}
	prog.Dir, c.Dir = "/app", "/cache/ui"
	opts := prog.CCOptions()
	slash := func(list []string) []string {
		for i := range list {
			list[i] = filepath.ToSlash(list[i])
		}
		return list
	}
	got := fmt.Sprintf("%q %q %q %q", opts.Libs, slash(opts.Flags), slash(opts.Packages[0].Sources), slash(opts.Packages[0].Flags))
	want := `["z" "m" "X11"] ["-I/cache/ui/native" "-DUI=1" "-L/cache/ui/lib"] ["/cache/ui/native/ui.c" "/cache/ui/native/x11.c"] ["-I/cache/ui/native" "-DUI=1" "-O1" "-L/cache/ui/lib"]`
	if got != want {
		t.Errorf("C options\n got %s\nwant %s", got, want)
	}

	delete(fsys, "cache/ui/native/x11.c")
	_, err = loadFS(fsys, "app", "app", true, Options{Target: linux, Packages: map[string]*Package{"ui": ui}})
	if got := formatErrors(err); !strings.Contains(got, "C source 'native/x11.c' of package 'ui' not found") {
		t.Errorf("missing source: %q", got)
	}
	if _, err := loadFS(fsys, "app", "app", true, Options{Target: Target{OS: "macos", Arch: "arm64"}, Packages: map[string]*Package{"ui": ui}}); err != nil {
		t.Errorf("macos: %v", err)
	}
}

func TestTestFiles(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"package.toml":      "[package]\nname = \"app\"\n",
		"main.vx":           "import \"vex:testing\"\n\nfn main() {}\n\ntest \"in main\" {\n}\n",
		"test/main_test.vx": "test \"mirrored\" {\n}\n",
	}
	for name, src := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	prog, err := LoadTests(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{filepath.Join(dir, "main.vx"), filepath.Join(dir, "test", "main_test.vx")}
	if !slices.Equal(prog.TestFiles, want) {
		t.Errorf("test files: got %q, want %q", prog.TestFiles, want)
	}
	if _, err := Load(dir); err == nil || !strings.Contains(err.Error(), "vex:testing is only for tests") {
		t.Errorf("build: got %v", err)
	}
}

// The `thread-stack` key says for which targets a package's externs run
// on the thread's stack: on by default on Android for a package with C
// for Android, off elsewhere, and the most specific section wins.
func TestProjectThreadStack(t *testing.T) {
	android := Target{OS: "android", Arch: "arm64"}
	armv7 := Target{OS: "android", Arch: "armv7"}
	macos := Target{OS: "macos", Arch: "arm64"}
	tests := []struct {
		src                  string
		android, armv7, macs bool
	}{
		{"", false, false, false},
		{"[c]\nsources = [\"a.c\"]\n", false, false, false},
		{"[c.android]\nsources = [\"a.c\"]\n", true, true, false},
		{"[c.android-armv7]\nlibs = [\"log\"]\n", false, true, false},
		{"[c]\nthread-stack = true\n", true, true, true},
		{"[c]\nthread-stack = false\n\n[c.android]\nsources = [\"a.c\"]\n", false, false, false},
		{"[c.android]\nsources = [\"a.c\"]\nthread-stack = false\n\n[c.android-armv7]\nthread-stack = true\n", false, true, false},
		{"[c.macos]\nthread-stack = true\n", false, false, true},
	}
	for _, tt := range tests {
		p, errs := ParseProject(diag.NewFile("package.toml", "[package]\nname = \"app\"\n"+tt.src))
		if len(errs) > 0 {
			t.Fatalf("%q: %v", tt.src, errs)
		}
		got := [3]bool{*p.CFor(android).ThreadStack, *p.CFor(armv7).ThreadStack, *p.CFor(macos).ThreadStack}
		if want := [3]bool{tt.android, tt.armv7, tt.macs}; got != want {
			t.Errorf("%q: android, armv7, macos %v, want %v", tt.src, got, want)
		}
	}
	_, errs := ParseProject(diag.NewFile("package.toml", "[package]\nname = \"app\"\n[c]\nthread-stack = \"yes\"\n"))
	if len(errs) != 1 || !strings.Contains(errs[0].Error(), "the value of 'thread-stack' must be true or false") {
		t.Errorf("string value: %v", errs)
	}
}

// A module's externs run on the thread's stack as its own package says.
func TestLoadThreadStack(t *testing.T) {
	fsys := fstest.MapFS{
		"app/package.toml":      {Data: []byte("[package]\nname = \"app\"\n")},
		"app/main.vx":           {Data: []byte("import \"package:ui\"\nfn main() {}\n")},
		"cache/ui/package.toml": {Data: []byte("[package]\nname = \"ui\"\n\n[c.android]\nsources = [\"native/jni.c\"]\n")},
		"cache/ui/native/jni.c": {Data: []byte("")},
		"cache/ui/ui.vx":        {Data: []byte("pub fn f() {}\n")},
	}
	ui := &Package{Name: "ui", Dir: "cache/ui"}
	for _, tt := range []struct {
		target   Target
		app, pkg bool
	}{
		{Target{OS: "android", Arch: "x64"}, false, true},
		{Target{OS: "linux", Arch: "x64"}, false, false},
	} {
		prog, err := loadFS(fsys, "app", "app", true, Options{Target: tt.target, Packages: map[string]*Package{"ui": ui}})
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range prog.Modules {
			want := tt.app
			if m.Std() {
				want = false
			} else if m.PackageName() == "ui" {
				want = tt.pkg
			}
			if m.ThreadStack() != want {
				t.Errorf("%s: module %q: thread stack %v, want %v", tt.target, m.Path, m.ThreadStack(), want)
			}
		}
	}
}
