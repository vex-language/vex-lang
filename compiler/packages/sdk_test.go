package packages

import (
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"testing"
)

// Makes [FromSDK] find the packages in [pkgs], by name, as provided by an
// extension named ext at [version], for the rest of the test.
func fakeSDK(t *testing.T, version string, pkgs map[string]string) {
	t.Helper()
	old := FromSDK
	FromSDK = func(name string) (string, string, string, error) {
		dir, ok := pkgs[name]
		if !ok {
			return "", "", "", fmt.Errorf("no extension provides the package '%s'", name)
		}
		return dir, "ext", version, nil
	}
	t.Cleanup(func() { FromSDK = old })
}

func TestSDKPackages(t *testing.T) {
	setup(t)
	sdk := t.TempDir()
	writeFiles(t, sdk, map[string]string{
		"extensions/ext/package/package.toml": manifestFor("ui"),
		"extensions/ext/package/ui.vx":        "pub fn f() {}\n",
	})
	uiDir := filepath.Join(sdk, "extensions", "ext", "package")
	fakeSDK(t, "0.3.1", map[string]string{"ui": uiDir})

	// A package of the SDK needs no lock file and no download.
	app := newProject(t, `ui = { sdk = "ui", version = "0.3" }`)
	pkgs, err := Resolve(app, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if ui := pkgs["ui"]; ui == nil || ui.Dir != uiDir || ui.Local || ui.Name != "ui" {
		t.Fatalf("packages %+v", pkgs)
	}

	// An older extension than the project asks for stops the build; a
	// newer one builds it.
	newer := newProject(t, `ui = { sdk = "ui", version = "0.4" }`)
	if _, err := Resolve(newer, io.Discard); err == nil || !strings.Contains(err.Error(), "package.toml needs ui 0.4 or newer, but the installed extension ext is 0.3.1") {
		t.Errorf("older extension: %v", err)
	}
	older := newProject(t, `ui = { sdk = "ui", version = "0.2" }`)
	if _, err := Resolve(older, io.Discard); err != nil {
		t.Errorf("newer extension: %v", err)
	}
	missing := newProject(t, `maps = { sdk = "maps" }`)
	if _, err := Resolve(missing, io.Discard); err == nil || !strings.Contains(err.Error(), "package.toml depends on 'maps' from the SDK: no extension provides the package 'maps'") {
		t.Errorf("missing: %v", err)
	}

	// A package from git may use it too; the lock file names it without
	// a version or hash, and the checksum log isn't asked about it.
	charts := newRepo(t, "charts")
	charts.release("v0.1.0", map[string]string{"package.toml": manifestFor("charts", `ui = { sdk = "ui", version = "0.3" }`), "charts.vx": "pub fn f() {}\n"})
	withGit := newProject(t, `ui = { sdk = "ui" }`, dep("charts", charts, "0.1"))
	if err := Get(withGit, nil, "", io.Discard); err != nil {
		t.Fatal(err)
	}
	lock := read(t, filepath.Join(withGit, LockFile))
	if !strings.Contains(lock, "[[package]]\nname = \"ui\"\nsdk = \"ui\"\n") {
		t.Errorf("lock file:\n%s", lock)
	}
	if pkgs, err = Resolve(withGit, io.Discard); err != nil || pkgs["charts"].Deps["ui"] != pkgs["ui"] {
		t.Errorf("resolve with git: %v %+v", err, pkgs)
	}

	// Every dependent's minimum counts, also a package's from git.
	needy := newRepo(t, "needy")
	needy.release("v0.1.0", map[string]string{"package.toml": manifestFor("needy", `ui = { sdk = "ui", version = "0.4" }`), "needy.vx": "pub fn f() {}\n"})
	tooNew := newProject(t, `ui = { sdk = "ui", version = "0.3" }`, dep("needy", needy, "0.1"))
	if err := Get(tooNew, nil, "", io.Discard); err == nil || !strings.Contains(err.Error(), "needy 0.1.0 needs ui 0.4 or newer, but the installed extension ext is 0.3.1") {
		t.Errorf("get with a dependent's minimum: %v", err)
	}
	fakeSDK(t, "0.4.0", map[string]string{"ui": uiDir})
	if err := Get(tooNew, nil, "", io.Discard); err != nil {
		t.Fatal(err)
	}
	fakeSDK(t, "0.3.1", map[string]string{"ui": uiDir})
	if _, err := Resolve(tooNew, io.Discard); err == nil || !strings.Contains(err.Error(), "needy needs ui 0.4 or newer, but the installed extension ext is 0.3.1") {
		t.Errorf("resolve with a dependent's minimum: %v", err)
	}

	// One package can't come from both the SDK and git.
	uiRepo := newRepo(t, "ui")
	uiRepo.release("v0.1.0", map[string]string{"package.toml": manifestFor("ui"), "ui.vx": "pub fn f() {}\n"})
	both := newProject(t, `ui = { sdk = "ui" }`, dep("ui2", uiRepo, "0.1"))
	if err := Get(both, nil, "", io.Discard); err == nil || !strings.Contains(err.Error(), "package 'ui' comes both from the SDK and from the git repository") {
		t.Errorf("both: %v", err)
	}
}

func TestSDKManifestErrors(t *testing.T) {
	for _, tt := range []struct{ dep, want string }{
		{`ui = { sdk = "ui", git = "x" }`, "the dependency 'ui' comes from the SDK, so it takes no git or path"},
		{`ui = { sdk = "u-i" }`, "'u-i' isn't the name of a package of the SDK"},
		{`ui = { sdk = "ui", version = "new" }`, "the dependency 'ui' needs a version"},
	} {
		if _, err := readManifest(newProject(t, tt.dep)); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: got %v, want %q", tt.dep, err, tt.want)
		}
	}
	d := &dependency{key: "ui", src: source{sdk: "ui"}, want: "0.3"}
	if got := d.line(); got != `ui = { sdk = "ui", version = "0.3" }` {
		t.Errorf("line: %s", got)
	}
}
