package main

import (
	"encoding/json"
	"os"
	"os/exec"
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
	if want := `{"versionName":"1.2.0","buildNumber":7,"ios":"18.0","androidMin":26,"androidTarget":34,"androidCompile":35,"packages":[`; code != exitOK || !strings.HasPrefix(out, want) {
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
		`"assets.fonts":{"package":"ui","values":{"Inter Bold":{"file":"fonts/inter.ttf","weight":700}}}},"packages":[`
	if code != exitOK || !strings.HasPrefix(out, want) {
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

// Each package of the build is printed with its folder, source and the
// sections its own project file writes, for a path and a git dependency.
func TestAppInfoPackages(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not found")
	}
	config := filepath.Join(t.TempDir(), "gitconfig")
	os.WriteFile(config, nil, 0o644)
	t.Setenv("GIT_CONFIG_GLOBAL", config)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	useCache(t)

	locURL := gitRepo(t, "v0.2.1", map[string]string{
		"package.toml": "[package]\nname = \"loc\"\nversion = \"0.2.1\"\n\n[native.android]\n" +
			"dependencies = [{ coordinate = \"com.google.android.gms:play-services-location\", version = \"21.3.0\" }]\n" +
			"sources = [\"platform/android/*.kt\"]\nmin-sdk = 23\n\n[native.android.manifest]\npermissions = [\"android.permission.ACCESS_FINE_LOCATION\"]\n",
		"loc.vx": "pub fn here() {}\n",
	})
	base := t.TempDir()
	writeProject(t, base, map[string]string{
		"app/package.toml": "[package]\nname = \"app\"\nversion = \"1.0.0\"\n\n[dependencies]\nmaps = { path = \"../maps\" }\n" +
			"loc = { git = \"" + locURL + "\", version = \"0.2\" }\n\n[maps]\nios-key = \"abc\"\nlocation-usage = \"Shows shops near you\"\n",
		"app/main.vx": "fn main() {}\n",
		"maps/package.toml": "[package]\nname = \"maps\"\nversion = \"0.1.0\"\nowns = [\"maps\"]\n\n[maps]\nzoom = 12\n\n[native.ios]\n" +
			"swift-packages = [{ url = \"https://github.com/googlemaps/ios-maps-sdk\", version = \"10.4.0\", products = [\"GoogleMaps\"] }]\n" +
			"sources = [\"platform/ios\"]\nregister = \"VXMapsRegister\"\nenv = { MAPS_IOS_KEY = \"maps.ios-key\" }\n" +
			"info-plist = { NSLocationWhenInUseUsageDescription = \"${location_usage}\" }\nplaceholders = { location_usage = \"maps.location-usage\" }\n",
		"maps/maps.vx": "pub fn f() {}\n",
	})
	app := filepath.Join(base, "app")
	chdir(t, app)
	if code, _, errOut := runCLI("get"); code != exitOK {
		t.Fatalf("get: code %d, stderr %q", code, errOut)
	}
	code, out, errOut := runCLI("build", "--print-app-info", "--json", app)
	if code != exitOK {
		t.Fatalf("print-app-info: code %d, stderr %q", code, errOut)
	}
	var info struct {
		Packages []map[string]any `json:"packages"`
	}
	if err := json.Unmarshal([]byte(out), &info); err != nil || len(info.Packages) != 2 {
		t.Fatalf("output %q: %v", out, err)
	}
	loc, maps := info.Packages[0], info.Packages[1]
	if loc["name"] != "loc" || loc["version"] != "0.2.1" || loc["source"] != "git" || !filepath.IsAbs(loc["folder"].(string)) {
		t.Errorf("git package: %v", loc)
	}
	if _, err := os.Stat(filepath.Join(loc["folder"].(string), "loc.vx")); err != nil {
		t.Errorf("git package folder: %v", err)
	}
	locNative, _ := json.Marshal(loc["native"])
	if want := `{"android":{"dependencies":[{"coordinate":"com.google.android.gms:play-services-location","version":"21.3.0"}],` +
		`"manifest":{"permissions":["android.permission.ACCESS_FINE_LOCATION"]},"min-sdk":23,"sources":["platform/android/*.kt"]}}`; string(locNative) != want {
		t.Errorf("git package native:\n got %s\nwant %s", locNative, want)
	}
	wantFolder, _ := filepath.EvalSymlinks(filepath.Join(base, "maps"))
	gotFolder, _ := filepath.EvalSymlinks(maps["folder"].(string))
	if maps["name"] != "maps" || maps["version"] != "0.1.0" || maps["source"] != "path" || gotFolder != wantFolder {
		t.Errorf("path package: %v", maps)
	}
	rest, _ := json.Marshal(map[string]any{"owns": maps["owns"], "native": maps["native"], "sections": maps["sections"]})
	if want := `{"native":{"ios":{"env":{"MAPS_IOS_KEY":"maps.ios-key"},"info-plist":{"NSLocationWhenInUseUsageDescription":"${location_usage}"},` +
		`"placeholders":{"location_usage":"maps.location-usage"},"register":"VXMapsRegister","sources":["platform/ios"],` +
		`"swift-packages":[{"products":["GoogleMaps"],"url":"https://github.com/googlemaps/ios-maps-sdk","version":"10.4.0"}]}},` +
		`"owns":["maps"],"sections":{"maps":{"zoom":12}}}`; string(rest) != want {
		t.Errorf("path package sections:\n got %s\nwant %s", rest, want)
	}
	// The app's own section is still under sections, with its owner, so
	// the extension can resolve the placeholders from it.
	if !strings.Contains(out, `"sections":{"maps":{"package":"maps","values":{"ios-key":"abc","location-usage":"Shows shops near you"}}}`) {
		t.Errorf("app sections: %s", out)
	}
}

// vex check and vex get report a wrong native section at its line, in the
// project and in a package it uses.
func TestNativeSectionsChecked(t *testing.T) {
	base := t.TempDir()
	writeProject(t, base, map[string]string{
		"maps/package.toml": "[package]\nname = \"maps\"\n\n[native.android]\ndependencies = [{ coordinate = \"a:b\", version = \"^1.0\" }]\n",
		"maps/maps.vx":      "pub fn f() {}\n",
		"app/package.toml":  "[package]\nname = \"app\"\n\n[dependencies]\nmaps = { path = \"../maps\" }\n",
		"app/main.vx":       "import \"package:maps\"\nfn main() { maps.f() }\n",
	})
	want := filepath.Join("maps", "package.toml") + ":5:"
	if code, _, errOut := runCLI("check", filepath.Join(base, "maps")); code != exitError || !strings.Contains(errOut, want) || !strings.Contains(errOut, "'^1.0' is a range") {
		t.Errorf("check: code %d, stderr %q", code, errOut)
	}
	chdir(t, filepath.Join(base, "app"))
	if code, _, errOut := runCLI("get"); code != exitError || !strings.Contains(errOut, want) || !strings.Contains(errOut, "'^1.0' is a range") {
		t.Errorf("get: code %d, stderr %q", code, errOut)
	}
}
