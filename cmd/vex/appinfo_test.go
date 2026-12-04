package main

import (
	"path/filepath"
	"strings"
	"testing"
)

// An app's version and platforms resolved from its packages, as tools
// read them.
func TestPrintAppInfo(t *testing.T) {
	base := t.TempDir()
	writeProject(t, base, map[string]string{
		"app/package.toml":  "[package]\nname = \"app\"\nversion = \"1.2.0+7\"\n\n[dependencies]\nmaps = { path = \"../maps\" }\npay = { path = \"../pay\" }\n\n[app]\nandroid-target = 34\n",
		"app/main.vx":       "fn main() {}\n",
		"maps/package.toml": "[package]\nname = \"maps\"\nversion = \"0.1.0\"\n\n[platforms]\nios = \"17.0\"\nandroid-min = 26\n",
		"maps/maps.vx":      "pub fn f() {}\n",
		"pay/package.toml":  "[package]\nname = \"pay\"\nversion = \"0.1.0\"\n\n[platforms]\nios = \"18.0\"\nandroid-min = 24\nandroid-compile = 35\n",
		"pay/pay.vx":        "pub fn g() {}\n",
	})
	app := filepath.Join(base, "app")
	code, out, errOut := runCLI("build", "--print-app-info", "--json", app)
	if want := `{"versionName":"1.2.0","buildNumber":7,"ios":"18.0","androidMin":26,"androidTarget":34,"androidCompile":35}` + "\n"; code != exitOK || out != want {
		t.Errorf("print-app-info: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	code, out, errOut = runCLI("build", "--print-app-info", "--json", "--build-name", "2.0.0", "--build-number", "42", app)
	if !strings.HasPrefix(out, `{"versionName":"2.0.0","buildNumber":42,"ios":"18.0"`) || code != exitOK {
		t.Errorf("overrides: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	code, _, errOut = runCLI("check", app)
	if code != exitOK || !strings.Contains(errOut, "note: ios: using 18.0 from pay over 17.0 by maps\n") || !strings.Contains(errOut, "note: android-min: using 26 from maps over 24 by pay\n") {
		t.Errorf("check: code %d, stderr %q", code, errOut)
	}

	// Without a build number or packages, only what the app sets.
	writeProject(t, base, map[string]string{"app/package.toml": "[package]\nname = \"app\"\nversion = \"3.1.0\"\n\n[app]\nios = \"16.0\"\n"})
	if code, out, errOut = runCLI("build", "--print-app-info", "--json", app); code != exitOK || out != `{"versionName":"3.1.0","buildNumber":1,"ios":"16.0"}`+"\n" {
		t.Errorf("plain: code %d, stdout %q, stderr %q", code, out, errOut)
	}

	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"--print-app-info", app}, "give both --print-app-info and --json"},
		{[]string{"--print-app-info", "--json", "--target", "linux-x64", app}, "--print-app-info builds nothing"},
		{[]string{"--print-app-info", "--json", "--build-number", "0", app}, "--build-number takes a whole number from 1 to 2100000000, not \"0\""},
		{[]string{"--print-app-info", "--json", "--build-number", "2100000001", app}, "not \"2100000001\""},
		{[]string{"--print-app-info", "--json", "--build-name", "1.0 beta", app}, "--build-name takes a version such as 1.2.0"},
		{[]string{"--print-app-info", "--json", base}, "no package.toml in"},
	} {
		code, _, errOut := runCLI(append([]string{"build"}, tt.args...)...)
		if code == exitOK || !strings.Contains(errOut, tt.want) {
			t.Errorf("%q: code %d, stderr %q", tt.args, code, errOut)
		}
	}
}

// Sections a package owns are accepted in the app and printed for the
// package's tools; elsewhere they are errors.
func TestOwnedSectionsInfo(t *testing.T) {
	base := t.TempDir()
	writeProject(t, base, map[string]string{
		"app/package.toml": "[package]\nname = \"app\"\nversion = \"1.0.0\"\n\n[dependencies]\nui = { path = \"../ui\" }\n\n" +
			"[assets]\nimages = [\"images\", \"icons/app.png\"]\n\n[assets.fonts]\n\"Inter Bold\" = { file = \"fonts/inter.ttf\", weight = 700 }\n",
		"app/main.vx":        "import \"package:ui\"\nfn main() { ui.f() }\n",
		"ui/package.toml":    "[package]\nname = \"ui\"\nversion = \"0.1.0\"\nowns = [\"assets\"]\n",
		"ui/ui.vx":           "pub fn f() {}\n",
		"plain/package.toml": "[package]\nname = \"plain\"\n\n[assets]\nimages = [\"images\"]\n",
		"plain/main.vx":      "fn main() {}\n",
	})
	app := filepath.Join(base, "app")
	code, out, errOut := runCLI("build", "--print-app-info", "--json", app)
	want := `{"versionName":"1.0.0","buildNumber":1,"sections":{"assets":{"package":"ui","values":{"images":["images","icons/app.png"]}},` +
		`"assets.fonts":{"package":"ui","values":{"Inter Bold":{"file":"fonts/inter.ttf","weight":700}}}}}` + "\n"
	if code != exitOK || out != want {
		t.Errorf("print-app-info: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	if code, _, errOut := runCLI("check", app); code != exitOK {
		t.Errorf("check: code %d, stderr %q", code, errOut)
	}
	plain := filepath.Join(base, "plain")
	for _, args := range [][]string{{"check", plain}, {"build", "--print-app-info", "--json", plain}} {
		if code, _, errOut := runCLI(args...); code == exitOK || !strings.Contains(errOut, "unknown section [assets]") {
			t.Errorf("%q: code %d, stderr %q", args, code, errOut)
		}
	}
}
