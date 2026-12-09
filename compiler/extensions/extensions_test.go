package extensions

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

var reserved = Reserved{
	Commands: []string{"run", "build", "test", "clean", "new", "help"},
	NewFlags: []string{"lib", "template", "h", "help"},
	Tables:   []string{"package", "c", "deploy", "dependencies", "dev-dependencies", "platforms", "app"},
}

const uiManifest = `# The UI framework.
[extension]
name = "ui"
version = "0.3.0"
vex = "1.2.0"
description = "Native iOS and Android apps"
exec = "bin/vex-ui"

[[command]]
name = "devices"
summary = "List devices"

[project]
tables = ["app", "module"]
commands = ["run", "build", "test", "clean"]

[[template]]
name = "app"
summary = "An app"
path = "templates/app"
flag = "app"

[[template.param]]
name = "id"
default = "com.example.{{name}}"
help = "the app id"

[[doctor]]
id = "xcode"
title = "Xcode"

[[doctor]]
id = "project"

[packages]
ui = "package"

[hooks]
after-get = true
`

func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, src := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestParse(t *testing.T) {
	e, errs := Parse("/sdk/extensions/ui/extension.toml", uiManifest, reserved)
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	if e.Name != "ui" || e.Version != "0.3.0" || e.Vex != "1.2.0" || e.Exec != "bin/vex-ui" || len(e.Commands) != 1 || e.Commands[0].Summary != "List devices" {
		t.Errorf("extension %+v", e)
	}
	if e.Claim == nil || strings.Join(e.Claim.Tables, ",") != "app,module" || len(e.Claim.Commands) != 4 {
		t.Errorf("claim %+v", e.Claim)
	}
	if len(e.Templates) != 1 || e.Templates[0].Flag != "app" || len(e.Templates[0].Params) != 1 || !e.Templates[0].Params[0].HasDefault {
		t.Errorf("templates %+v", e.Templates)
	}
	if len(e.Checks) != 2 || e.Checks[1].Title != "project" {
		t.Errorf("checks %+v", e.Checks)
	}
	if len(e.Packages) != 1 || e.Packages[0].Dir != filepath.Join("/sdk/extensions/ui", "package") {
		t.Errorf("packages %+v", e.Packages)
	}
	if !e.Hooks.AfterGet {
		t.Errorf("hooks %+v", e.Hooks)
	}
	if got := strings.Join(e.DoctorArgs(), " "); got != "doctor --json xcode project" {
		t.Errorf("doctor args: %s", got)
	}
}

func TestParseErrors(t *testing.T) {
	head := "[extension]\nname = \"ui\"\nversion = \"0.3.0\"\nvex = \"1.2.0\"\nexec = \"bin/vex-ui\"\n"
	tests := []struct{ src, want string }{
		{head + "[[command]]\nname = \"run\"\n", "the command 'run' is built into vex and can't be replaced"},
		{head + "[[command]]\nname = \"help\"\n", "the command 'help' is built into vex"},
		{head + "[[command]]\nname = \"x\"\n[[command]]\nname = \"x\"\n", "the command 'x' is already added on line 6"},
		{head + "[project]\ntable = \"app\"\ncommands = [\"run\"]\n", `[project] names its tables in a list: tables = ["app"]`},
		{head + "[project]\ncommands = [\"run\"]\n", "[project] needs 'tables'"},
		{head + "[project]\ntables = \"app\"\ncommands = [\"run\"]\n", `'tables' must be a list of strings, such as ["app", "module"]`},
		{head + "[project]\ntables = [\"dependencies\"]\ncommands = [\"run\"]\n", "[project] can't claim the table [dependencies], which vex reads itself"},
		{head + "[project]\ntables = [\"app.ios\"]\ncommands = [\"run\"]\n", "[project] can't claim the table 'app.ios'"},
		{head + "[project]\ntables = [\"module\", \"module\"]\ncommands = [\"run\"]\n", "[project] claims the table [module] twice"},
		{head + "[project]\ntables = [\"app\"]\ncommands = [\"fmt\"]\n", "[project] can't take over 'fmt'"},
		{head + "[project]\ntables = [\"app\"]\n", "[project] needs 'commands'"},
		{head + "[[template]]\nname = \"app\"\npath = \"t\"\nflag = \"lib\"\n", "the flag --lib of the template 'app' is a built-in flag of vex new"},
		{head + "[[template]]\nname = \"app\"\npath = \"t\"\nflag = \"template\"\n", "the flag --template of the template 'app' is a built-in flag of vex new"},
		{head + "[[template]]\nname = \"app\"\npath = \"t\"\n[[template.param]]\nname = \"lib\"\n", "the param 'lib' of the template 'app' is a built-in flag of vex new"},
		{head + "[[template]]\nname = \"app\"\npath = \"t\"\n[[template.param]]\nname = \"name\"\n", "the param 'name' is the project's name"},
		{head + "[[template]]\nname = \"app\"\npath = \"t\"\nflag = \"app\"\n[[template]]\nname = \"b\"\npath = \"u\"\n[[template.param]]\nname = \"app\"\n", "the param 'app' of the template 'b' is the flag of the template 'app'"},
		{head + "[[template]]\nname = \"app\"\npath = \"../t\"\n", "needs 'path', its folder inside the extension"},
		{head + "[[template.param]]\nname = \"id\"\n", "[[template.param]] must follow the [[template]]"},
		{head + "[packages]\nui = \"../x\"\n", "the folder of package 'ui' must be a path inside the extension"},
		{head + "[extension]\n", "[extension] is already given above"},
		{head + "[tools]\n", "unknown table [tools]"},
		{head + "[hooks]\nafter-get = \"yes\"\n", "the value of 'after-get' must be true or false"},
		{head + "[hooks]\nbefore-build = true\n", "unknown key 'before-build' in [hooks]"},
		{head + "[hooks]\n[hooks]\n", "[hooks] is already given above"},
		{head + "[[command]]\nname = \"x\"\nalias = \"y\"\n", "unknown key 'alias' in [command]"},
		{"[extension]\nname = \"ui\"\n", "[extension] needs 'version'"},
		{"[extension]\nname = \"ui\"\nversion = \"1\"\nexec = \"bin/x\"\n", "[extension] needs 'vex'"},
		{"[extension]\nname = \"ui\"\nversion = \"1\"\nvex = \"1\"\nexec = \"/bin/x\"\n", "exec must be a path inside the extension"},
		{"[extension]\nname = ui\n", "the value of 'name' must be a string in double quotes"},
	}
	for _, tt := range tests {
		_, errs := Parse("extension.toml", tt.src, reserved)
		found := false
		for _, err := range errs {
			found = found || strings.Contains(err.Error(), tt.want)
		}
		if !found {
			t.Errorf("%q: got %v, want %q", tt.src, errs, tt.want)
		}
	}
}

// Installs extensions into a new SDK folder: each manifest by the folder
// it goes in.
func newSDK(t *testing.T, manifests map[string]string) string {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{}
	for dir, src := range manifests {
		files["extensions/"+dir+"/"+ManifestFile] = src
	}
	writeFiles(t, root, files)
	return root
}

func manifest(name, vex, body string) string {
	return "[extension]\nname = \"" + name + "\"\nversion = \"0.1.0\"\nvex = \"" + vex + "\"\nexec = \"bin/x\"\n" + body
}

func TestLoad(t *testing.T) {
	root := newSDK(t, map[string]string{
		"ui":    strings.Replace(uiManifest, `vex = "1.2.0"`, `vex = "1.2.0+abc"`, 1),
		"old":   manifest("old", "1.1.0", "[[command]]\nname = \"old\"\n"),
		"wrong": manifest("right", "1.2.0", ""),
	})
	writeFiles(t, root, map[string]string{"extensions/notes/README.md": "not an extension"})
	s := Load(root, "1.2.0", reserved)
	if len(s.List) != 2 || s.List[0].Name != "old" || s.List[1].Name != "ui" {
		t.Fatalf("list %+v", s.List)
	}
	if s.List[1].Err != nil {
		t.Errorf("build metadata counts: %v", s.List[1].Err)
	}
	if err := s.List[0].Err; err == nil || !strings.Contains(err.Error(), "the extension old 0.1.0 was released with vex 1.1.0, but this is vex 1.2.0") {
		t.Errorf("version mismatch: %v", err)
	}
	if err := s.Err(); err == nil || !strings.Contains(err.Error(), "the extension is named 'right' but installed in the folder wrong") {
		t.Errorf("folder name: %v", err)
	}
	if e, c := s.Command("devices"); e == nil || c.Name != "devices" {
		t.Errorf("command: %v", e)
	}
	if e, tmpl := s.Template("app", true); e == nil || tmpl.Name != "app" {
		t.Errorf("template by flag: %v", e)
	}
	if e, dir := s.Package("ui"); e == nil || dir != filepath.Join(root, "extensions", "ui", "package") {
		t.Errorf("package: %v %s", e, dir)
	}
	if e := s.Claimer([]string{"package", "app.ios"}); e == nil || e.Name != "ui" {
		t.Errorf("claim by [app.ios]: %v", e)
	}
	if e := s.Claimer([]string{"package", "module"}); e == nil || e.Name != "ui" {
		t.Errorf("claim by [module]: %v", e)
	}
	if e := s.Claimer([]string{"package", "module.android"}); e == nil || e.Name != "ui" {
		t.Errorf("claim by [module.android]: %v", e)
	}
	if e := s.Claimer([]string{"package", "application", "modules"}); e != nil {
		t.Errorf("claim by [application]: %v", e)
	}
	if empty := Load(t.TempDir(), "1.2.0", reserved); len(empty.List) != 0 || empty.Err() != nil {
		t.Errorf("no extensions folder: %+v", empty)
	}
}

func TestClashes(t *testing.T) {
	body := "[[command]]\nname = \"devices\"\n[project]\ntables = [\"app\"]\ncommands = [\"run\"]\n" +
		"[[template]]\nname = \"app\"\npath = \"t\"\nflag = \"app\"\n[packages]\nui = \"package\"\n"
	root := newSDK(t, map[string]string{"one": manifest("one", "1.0.0", body), "two": manifest("two", "1.0.0", body)})
	err := Load(root, "1.0.0", reserved).Err()
	for _, want := range []string{
		"the extensions one and two both add the command 'devices'",
		"the extensions one and two both add the template 'app'",
		"the extensions one and two both add the vex new flag --app",
		"the extensions one and two both add package:ui",
		"the extensions one and two both add the projects with [app] in package.toml",
	} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("got %v, want %q", err, want)
		}
	}
	// Extensions may claim different tables, but never the same one.
	root = newSDK(t, map[string]string{
		"one": manifest("one", "1.0.0", "[project]\ntables = [\"app\"]\ncommands = [\"run\"]\n"),
		"two": manifest("two", "1.0.0", "[project]\ntables = [\"widget\"]\ncommands = [\"run\"]\n"),
	})
	if err := Load(root, "1.0.0", reserved).Err(); err != nil {
		t.Errorf("different tables: %v", err)
	}
	root = newSDK(t, map[string]string{
		"one": manifest("one", "1.0.0", "[project]\ntables = [\"app\", \"module\"]\ncommands = [\"run\"]\n"),
		"two": manifest("two", "1.0.0", "[project]\ntables = [\"module\"]\ncommands = [\"build\"]\n"),
	})
	if err := Load(root, "1.0.0", reserved).Err(); err == nil || !strings.Contains(err.Error(), "the extensions one and two both add the projects with [module] in package.toml") {
		t.Errorf("same table: %v", err)
	}
	// A param of one extension's template can't be another's flag.
	root = newSDK(t, map[string]string{
		"one": manifest("one", "1.0.0", "[[template]]\nname = \"app\"\npath = \"t\"\nflag = \"app\"\n"),
		"two": manifest("two", "1.0.0", "[[template]]\nname = \"web\"\npath = \"t\"\n[[template.param]]\nname = \"app\"\n"),
	})
	if err := Load(root, "1.0.0", reserved).Err(); err == nil || !strings.Contains(err.Error(), "the template 'web' of the extension two has the param 'app', but the extension one uses --app") {
		t.Errorf("param clash: %v", err)
	}
}

func TestTemplates(t *testing.T) {
	if got := TitleName("my_notes"); got != "My Notes" {
		t.Errorf("TitleName: %q", got)
	}
	if got := Substitute("{{name}} {{Name}} {{other}} {{id", map[string]string{"name": "a", "Name": "A"}); got != "a A {{other}} {{id" {
		t.Errorf("Substitute: %q", got)
	}
	e, errs := Parse(filepath.Join(t.TempDir(), "ui", ManifestFile), uiManifest, reserved)
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	tmpl := e.Templates[0]
	vals, err := tmpl.Values("my_notes", nil)
	if err != nil || vals["id"] != "com.example.my_notes" || vals["Name"] != "My Notes" {
		t.Fatalf("defaults: %v %v", vals, err)
	}
	if vals, _ := tmpl.Values("x", map[string]string{"id": "com.acme.x"}); vals["id"] != "com.acme.x" {
		t.Errorf("given: %v", vals)
	}
	if _, err := tmpl.Values("x", map[string]string{"team": "a"}); err == nil || !strings.Contains(err.Error(), "the template 'app' has no --team") {
		t.Errorf("unknown param: %v", err)
	}
	tmpl.Params[0].HasDefault = false
	if _, err := tmpl.Values("x", nil); err == nil || !strings.Contains(err.Error(), "the template 'app' needs --id <value>: the app id") {
		t.Errorf("required param: %v", err)
	}
	tmpl.Params[0].HasDefault = true

	binary := "\x89PNG\x00{{name}}"
	writeFiles(t, e.Dir, map[string]string{
		"templates/app/package.toml.tmpl":       "[package]\nname = \"{{name}}\"\n# {{id}}\n",
		"templates/app/lib/main.vx.tmpl":        "fn main() { println(\"{{Name}}\") }\n",
		"templates/app/ios/{{Name}}/Info.plist": "{{id}}",
		"templates/app/assets/icon.png":         binary,
		"templates/app/gradlew":                 "#!/bin/sh\n",
	})
	os.MkdirAll(filepath.Join(e.Dir, "templates/app/empty"), 0o755)
	os.Chmod(filepath.Join(e.Dir, "templates/app/gradlew"), 0o755)
	dst := t.TempDir()
	vals, _ = tmpl.Values("my_notes", nil)
	if err := e.Copy(tmpl, dst, vals); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"package.toml":            "[package]\nname = \"my_notes\"\n# com.example.my_notes\n",
		"lib/main.vx":             "fn main() { println(\"My Notes\") }\n",
		"ios/My Notes/Info.plist": "com.example.my_notes",
		"assets/icon.png":         binary,
	} {
		data, err := os.ReadFile(filepath.Join(dst, filepath.FromSlash(name)))
		if err != nil || string(data) != want {
			t.Errorf("%s: %q %v, want %q", name, data, err, want)
		}
	}
	if info, err := os.Stat(filepath.Join(dst, "empty")); err != nil || !info.IsDir() {
		t.Errorf("empty folder: %v", err)
	}
	if info, err := os.Stat(filepath.Join(dst, "gradlew")); runtime.GOOS != "windows" && (err != nil || info.Mode().Perm()&0o100 == 0) {
		t.Errorf("executable bit lost: %v %v", info, err)
	}
}

func TestTemplateSafety(t *testing.T) {
	e, errs := Parse(filepath.Join(t.TempDir(), "ui", ManifestFile), uiManifest, reserved)
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	tmpl := e.Templates[0]
	tmpl.Params[0].Pattern = `^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)+$`
	if _, err := tmpl.Values("x", map[string]string{"id": "Not An Id"}); err == nil || !strings.Contains(err.Error(), "doesn't have the form the template 'app' needs") {
		t.Errorf("pattern: %v", err)
	}
	if _, err := tmpl.Values("x", map[string]string{"id": "com.acme.x"}); err != nil {
		t.Errorf("pattern match: %v", err)
	}
	for _, v := range []string{"a/b", `a\b`, "..", "{{name}}", "a'b", "a$b", "a\nb", ""} {
		if _, err := tmpl.Values("x", map[string]string{"id": v}); err == nil {
			t.Errorf("%q accepted", v)
		}
	}
	if _, errs := Parse("extension.toml", strings.Replace(uiManifest, `help = "the app id"`, "help = \"the app id\"\npattern = \"(\"", 1), reserved); len(errs) == 0 || !strings.Contains(errs[0].Error(), "isn't a regular expression") {
		t.Errorf("bad pattern: %v", errs)
	}

	// No path leaves the new folder, whatever the values.
	writeFiles(t, e.Dir, map[string]string{"templates/app/{{id}}/f": "x"})
	dst := filepath.Join(t.TempDir(), "p")
	os.Mkdir(dst, 0o755)
	if err := e.Copy(tmpl, dst, map[string]string{"id": "../../out"}); err == nil || !strings.Contains(err.Error(), "outside the new project") {
		t.Errorf("escape: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dst, "..", "..", "out")); err == nil {
		t.Errorf("wrote outside")
	}

	// An empty template is an error; a linked one is followed.
	empty := &Template{Name: "empty", Path: "templates/empty"}
	os.MkdirAll(filepath.Join(e.Dir, "templates", "empty"), 0o755)
	if err := e.Copy(empty, t.TempDir(), nil); err == nil || !strings.Contains(err.Error(), "has no files") {
		t.Errorf("empty: %v", err)
	}
	linked := &Template{Name: "linked", Path: "templates/linked"}
	if os.Symlink(filepath.Join(e.Dir, "templates", "app"), filepath.Join(e.Dir, "templates", "linked")) == nil {
		out := t.TempDir()
		if err := e.Copy(linked, out, map[string]string{"id": "com.x"}); err != nil {
			t.Errorf("linked: %v", err)
		} else if _, err := os.Stat(filepath.Join(out, "com.x", "f")); err != nil {
			t.Errorf("linked: %v", err)
		}
	}
}

func TestSymlinkedExtensionFolder(t *testing.T) {
	elsewhere := newSDK(t, map[string]string{"ui": manifest("ui", "1.0.0", "")})
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, Folder), 0o755)
	if err := os.Symlink(filepath.Join(elsewhere, Folder, "ui"), filepath.Join(root, Folder, "ui")); err != nil {
		t.Skip("no symbolic links:", err)
	}
	if s := Load(root, "1.0.0", reserved); len(s.List) != 1 || s.Err() != nil {
		t.Errorf("linked extension: %+v %v", s.List, s.Err())
	}
}

func TestParseDoctor(t *testing.T) {
	e, _ := Parse("extension.toml", uiManifest, reserved)
	good := `{"id":"xcode","status":"ok","summary":"Xcode 26.1"}` + "\n" +
		`{"id":"project","status":"warning","summary":"no icon","details":"assets/icon.png is missing","fix":"add one"}` + "\n"
	rs := e.ParseDoctor(good)
	if len(rs) != 2 || rs[0].Status != "ok" || rs[0].Summary != "Xcode 26.1" || rs[1].Status != "warning" || rs[1].Fix != "add one" {
		t.Errorf("good: %+v", rs)
	}
	// Each malformed line fails only its own check.
	rs = e.ParseDoctor(`{"id":"xcode","status":"fine"}` + "\n" + `{"id":"project","status":"ok"}` + "\n")
	if rs[0].Status != "error" || !strings.Contains(rs[0].Summary, `status "fine" isn't one of ok, warning, error, skipped`) || rs[1].Status != "ok" {
		t.Errorf("bad status: %+v", rs)
	}
	rs = e.ParseDoctor(`{"id":"xcode","status":3}` + "\n" + `{"id":"project","status":"skipped"}` + "\n")
	if rs[0].Status != "error" || !strings.Contains(rs[0].Summary, "can't be read") || rs[1].Status != "skipped" {
		t.Errorf("bad field: %+v", rs)
	}
	rs = e.ParseDoctor("Checking Xcode...\n" + `{"id":"project","status":"ok"}` + "\n")
	if rs[0].Status != "error" || rs[0].Summary != "the extension printed no result for this check" || !strings.Contains(rs[0].Details, "Checking Xcode...") || rs[1].Status != "ok" {
		t.Errorf("not JSON: %+v", rs)
	}
	rs = e.ParseDoctor(`{"id":"xcode","status":"ok"}` + "\n" + `{"id":"xcode","status":"ok"}` + "\n")
	if rs[0].Status != "error" || !strings.Contains(rs[0].Summary, "a second result") || rs[1].Status != "error" {
		t.Errorf("twice: %+v", rs)
	}
}
