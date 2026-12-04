package modules

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vex-language/vex-lang/compiler/diag"
)

func TestVexConstraintSyntax(t *testing.T) {
	tests := []struct{ src, err string }{
		{`vex = ">=0.2.0"`, ""},
		{`vex = "0.2"`, ""},
		{`vex = ">=0.2.0 <0.4"`, ""},
		{`vex = "  >0.1.0  <=1.0.0 "`, ""},
		{`vex = ""`, "1:7: '' isn't a vex version constraint"},
		{`vex = ">= 0.2.0"`, "1:7: '>= 0.2.0' isn't a vex version constraint"},
		{`vex = "=>0.2.0"`, "1:7: '=>0.2.0' isn't a vex version constraint"},
		{`vex = "^0.2.0"`, "1:7: '^0.2.0' isn't a vex version constraint"},
		{`vex = ">=v0.2.0"`, "1:7: '>=v0.2.0' isn't a vex version constraint"},
		{`vex = ">=0.2.0-dev"`, "1:7: '>=0.2.0-dev' isn't a vex version constraint"},
		{`vex = "0.2.0+1"`, "1:7: '0.2.0+1' isn't a vex version constraint"},
		{`vex = ">=0.2.0,<0.3.0"`, "1:7: '>=0.2.0,<0.3.0' isn't a vex version constraint"},
	}
	for _, tt := range tests {
		p, err := parseAfterName(tt.src + "\n")
		if err != tt.err {
			t.Errorf("%s:\n got %q\nwant %q", tt.src, err, tt.err)
			continue
		}
		if err == "" && (p.Vex == nil || p.Vex.Pos.Line != 3 || p.Vex.Pos.Col != 7) {
			t.Errorf("%s: constraint %+v", tt.src, p.Vex)
		}
	}
}

func TestVexConstraintAllows(t *testing.T) {
	tests := []struct {
		constraint, version string
		want, base          bool
	}{
		{">=0.2.0", "0.2.0", true, true},
		{">=0.2.0", "0.1.9", false, false},
		{">=0.2.0", "1.0.0", true, true},
		{">=0.2.0", "0.2.0-dev+d7be702", false, true},
		{">=0.2.0", "0.3.0-dev+d7be702", true, true},
		{">0.2.0", "0.2.0", false, false},
		{"<0.4.0", "0.4.0", false, false},
		{"<0.4.0", "0.4.0-dev", true, false},
		{"<=0.4.0", "0.4.0", true, true},
		{">=0.2.0 <0.4", "0.3.5", true, true},
		{">=0.2.0 <0.4", "0.4.0", false, false},
		{"0.2", "0.9.0", true, true},
		{"0.2", "1.0.0", false, false},
		{"0.2", "0.1.0", false, false},
		{"1.2", "1.2.0-dev+abc", false, true},
		{">=0.1.0-dev.269", "0.1.0-dev.270+abc", true, true},
		{">=0.1.0-dev.269", "0.1.0-dev.269+abc", true, true},
		{">=0.1.0-dev.269", "0.1.0-dev.268+abc", false, true},
		{">=0.1.0-dev.269", "0.1.0-dev+abc", false, true},
		{">=0.1.0-dev.269", "0.1.0", true, true},
		{">=0.1.0-dev.269", "0.2.0-dev.5", true, true},
		{"<0.1.0-dev.300", "0.1.0-dev.299", true, false},
	}
	for _, tt := range tests {
		c, msg := parseVexConstraint(tt.constraint)
		if msg != "" {
			t.Fatal(msg)
		}
		v, tag, ok := parseToolchainVersion(tt.version)
		if !ok {
			t.Fatalf("%s isn't a toolchain version", tt.version)
		}
		if got := c.allows(v, tag); got != tt.want {
			t.Errorf("%s allows %s = %v", tt.constraint, tt.version, got)
		}
		if got := c.allows(v, ""); got != tt.base {
			t.Errorf("%s allows the release of %s = %v", tt.constraint, tt.version, got)
		}
	}
}

// Writes the project file [src] into a new folder and returns the folder.
func writeProject(t *testing.T, src string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ProjectFile), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestCheckToolchain(t *testing.T) {
	ui := &Package{Name: "ui", Dir: writeProject(t, "[package]\nname = \"ui\"\nversion = \"0.3.0\"\nvex = \">=0.2.0\"\n")}
	ui.Deps = map[string]*Package{"core": {Name: "core", Dir: writeProject(t, "[package]\nname = \"core\"\nvex = \">=0.1.0 <0.5\"\n")}}
	app := writeProject(t, "[package]\nname = \"app\"\nversion = \"1.0.0+3\"\nvex = \">=0.1.0\"\n")
	pkgs := map[string]*Package{"ui": ui}

	if notes, err := CheckToolchain(app, pkgs, "0.2.1", "/sdk"); err != nil || len(notes) > 0 {
		t.Errorf("0.2.1: %v %q", err, notes)
	}

	_, err := CheckToolchain(app, pkgs, "0.1.0", "/opt/vex-0.1")
	want := "package:ui 0.3.0 needs vex >=0.2.0, but this is vex 0.1.0 (/opt/vex-0.1); install a matching toolchain"
	var list diag.List
	if !errors.As(err, &list) || len(list) != 1 || list[0].Error() != "4:7: "+want || list[0].File.Name != filepath.Join(ui.Dir, ProjectFile) {
		t.Errorf("0.1.0: %v", err)
	}

	_, err = CheckToolchain(app, pkgs, "0.5.0", "/sdk")
	if err == nil || !strings.Contains(err.Error(), "package:core needs vex >=0.1.0 <0.5, but this is vex 0.5.0 (/sdk)") {
		t.Errorf("transitive: %v", err)
	}

	root := writeProject(t, "[package]\nname = \"app\"\nversion = \"1.0.0+3\"\nvex = \">=9.0.0\"\n")
	_, err = CheckToolchain(root, nil, "0.2.0", "/sdk")
	if err == nil || !strings.Contains(err.Error(), "package:app 1.0.0 needs vex >=9.0.0, but this is vex 0.2.0 (/sdk)") {
		t.Errorf("root: %v", err)
	}

	notes, err := CheckToolchain(app, pkgs, "0.2.0-dev+d7be702", "/sdk")
	if err != nil || len(notes) != 1 || notes[0] != "package:ui 0.3.0 needs vex >=0.2.0; vex 0.2.0-dev+d7be702 is a dev build, so it counts as 0.2.0" {
		t.Errorf("dev build: %v %q", err, notes)
	}
	if _, err := CheckToolchain(app, pkgs, "0.1.0-dev+d7be702", "/sdk"); err == nil {
		t.Error("an older dev build meets >=0.2.0")
	}

	if notes, err := CheckToolchain(t.TempDir(), nil, "0.1.0", "/sdk"); err != nil || notes != nil {
		t.Errorf("no project file: %v %q", err, notes)
	}
}

// A constraint naming a dev build number orders unreleased builds, with no
// note that a dev build counts as its release.
func TestCheckToolchainDevNumber(t *testing.T) {
	app := t.TempDir()
	os.WriteFile(filepath.Join(app, ProjectFile), []byte("[package]\nname = \"app\"\nversion = \"0.1.0\"\nvex = \">=0.1.0-dev.269\"\n"), 0o644)
	if notes, err := CheckToolchain(app, nil, "0.1.0-dev.270+abc1234", "/sdk"); err != nil || len(notes) != 0 {
		t.Errorf("newer build: %v %q", err, notes)
	}
	notes, err := CheckToolchain(app, nil, "0.1.0-dev.268+abc1234", "/sdk")
	if err == nil || len(notes) != 0 || !strings.Contains(err.Error(), "package:app 0.1.0 needs vex >=0.1.0-dev.269, but this is vex 0.1.0-dev.268+abc1234 (/sdk)") {
		t.Errorf("older build: %v %q", err, notes)
	}
}
