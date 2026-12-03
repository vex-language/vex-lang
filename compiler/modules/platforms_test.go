package modules

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vex-language/vex-lang/compiler/diag"
)

// Parses [src], a project file after its [package] name, and returns it
// with its errors, their lines counted from [src]'s first.
func parseAfterName(src string) (*Project, string) {
	p, errs := ParseProject(diag.NewFile("package.toml", "[package]\nname = \"app\"\n"+src))
	var got []string
	for _, d := range errs {
		d.Pos.Line -= 2
		got = append(got, d.Error())
	}
	return p, strings.Join(got, "\n")
}

func TestProjectBuildNumber(t *testing.T) {
	tests := []struct {
		src, name string
		build     int
		err       string
	}{
		{"", "", 1, ""},
		{"version = \"1.2.0\"\n", "1.2.0", 1, ""},
		{"version = \"1.2.0+7\"\n", "1.2.0", 7, ""},
		{"version = \"1.2.0+2100000000\"\n", "1.2.0", 2100000000, ""},
		{"version = \"1.2.0+0\"\n", "", 0, "1:11: the build number in '1.2.0+0' must be a whole number from 1 to 2100000000"},
		{"version = \"1.2.0+2100000001\"\n", "", 0, "1:11: the build number in '1.2.0+2100000001' must be a whole number from 1 to 2100000000"},
		{"version = \"1.2.0+x\"\n", "", 0, "1:11: the build number in '1.2.0+x' must be a whole number from 1 to 2100000000"},
		{"version = \"1.2.0+\"\n", "", 0, "1:11: the build number in '1.2.0+' must be a whole number from 1 to 2100000000"},
		{"version = \"1.2.0+-3\"\n", "", 0, "1:11: the build number in '1.2.0+-3' must be a whole number from 1 to 2100000000"},
	}
	for _, tt := range tests {
		p, err := parseAfterName(tt.src)
		if err != tt.err {
			t.Errorf("%q:\n got %q\nwant %q", tt.src, err, tt.err)
			continue
		}
		if err == "" && (p.VersionName != tt.name || p.BuildNumber != tt.build) {
			t.Errorf("%q: got %q and %d", tt.src, p.VersionName, p.BuildNumber)
		}
	}
}

func TestProjectPlatforms(t *testing.T) {
	p, err := parseAfterName("[platforms]\nios = \"17.0\"\nandroid-min = 24\nandroid-target = 34\nandroid-compile = 35\n\n[app]\nios = \"18.2\"\nandroid-min = 30\ntitle = \"Notes\"\n")
	if err != "" {
		t.Fatal(err)
	}
	if want := (Platforms{IOS: "17.0", AndroidMin: 24, AndroidTarget: 34, AndroidCompile: 35}); p.Platforms != want {
		t.Errorf("platforms %+v", p.Platforms)
	}
	if want := (Platforms{IOS: "18.2", AndroidMin: 30}); p.AppPlatforms != want {
		t.Errorf("app platforms %+v", p.AppPlatforms)
	}
	tests := []struct{ src, want string }{
		{"[platforms]\nwatchos = \"10.0\"\n", "2:1: unknown key 'watchos' in [platforms]"},
		{"[platforms]\nios = 17\n", "2:7: the value of 'ios' must be a version in quotes, such as \"18.0\""},
		{"[platforms]\nios = \"latest\"\n", "2:7: the value of 'ios' must be a version in quotes, such as \"18.0\""},
		{"[platforms]\nandroid-min = \"24\"\n", "2:15: the value of 'android-min' must be an SDK level such as 24, without quotes"},
		{"[platforms]\nandroid-min = 24\nandroid-min = 26\n", "3:1: 'android-min' is already set on line 4"},
		{"[app]\nandroid-target = 0\n", "2:18: the value of 'android-target' must be an SDK level such as 24, without quotes"},
		{"[app.ios]\nios = 17\n", ""},
	}
	for _, tt := range tests {
		if _, err := parseAfterName(tt.src); err != tt.want {
			t.Errorf("%q:\n got %q\nwant %q", tt.src, err, tt.want)
		}
	}
}

// Each platform is the highest the app's packages ask for, unless the
// app's [app] table sets it.
func TestResolvePlatforms(t *testing.T) {
	dir := t.TempDir()
	write := func(name, src string) *Package {
		pdir := filepath.Join(dir, name)
		os.MkdirAll(pdir, 0o755)
		if err := os.WriteFile(filepath.Join(pdir, ProjectFile), []byte("[package]\nname = \""+name+"\"\n\n"+src), 0o644); err != nil {
			t.Fatal(err)
		}
		return &Package{Name: name, Dir: pdir}
	}
	maps := write("maps", "[platforms]\nios = \"17.4\"\nandroid-min = 26\n")
	pay := write("pay", "[platforms]\nios = \"18.0\"\nandroid-min = 24\nandroid-compile = 35\n")
	charts := write("charts", "[platforms]\nios = \"9.0\"\n")
	maps.Deps = map[string]*Package{"charts": charts}
	proj, _ := parseAfterName("")
	got, notes, err := ResolvePlatforms(proj, map[string]*Package{"maps": maps, "pay": pay})
	if err != nil {
		t.Fatal(err)
	}
	if want := (Platforms{IOS: "18.0", AndroidMin: 26, AndroidCompile: 35}); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if want := "ios: using 18.0 from pay over 17.4 by maps, 9.0 by charts\nandroid-min: using 26 from maps over 24 by pay"; strings.Join(notes, "\n") != want {
		t.Errorf("notes:\n%s\nwant\n%s", strings.Join(notes, "\n"), want)
	}
	proj, _ = parseAfterName("[app]\nios = \"17.0\"\nandroid-target = 34\n")
	got, _, err = ResolvePlatforms(proj, map[string]*Package{"maps": maps, "pay": pay})
	if want := (Platforms{IOS: "17.0", AndroidMin: 26, AndroidTarget: 34, AndroidCompile: 35}); err != nil || got != want {
		t.Errorf("with [app]: got %+v, %v", got, err)
	}
	if compareVersions("17.10", "17.9") != 1 || compareVersions("18", "18.0.0") != 0 {
		t.Errorf("version order")
	}
	write("pay", "[platforms]\nios = 18\n")
	if _, _, err := ResolvePlatforms(proj, map[string]*Package{"pay": pay}); err == nil || !strings.Contains(err.Error(), "the value of 'ios'") {
		t.Errorf("bad package: %v", err)
	}
}
