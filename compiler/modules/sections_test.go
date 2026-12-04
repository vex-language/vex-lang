package modules

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/vex-language/vex-lang/compiler/diag"
)

func TestParseOwns(t *testing.T) {
	// The owner may use its own sections.
	p, errs := ParseProject(diag.NewFile("package.toml", "[package]\nname = \"ui\"\nowns = [\"assets\", \"fonts\"]\n\n[assets]\nimages = []\n"))
	if len(errs) > 0 || strings.Join(p.Owns, ",") != "assets,fonts" {
		t.Fatalf("owns %q, errors %v", p.Owns, errs)
	}
	for _, tt := range []struct{ src, want string }{
		{`owns = "assets"`, "package.toml:3:8: the value of 'owns' must be a list of strings"},
		{`owns = ["app"]`, "package.toml:3:8: a package can't own [app]"},
		{`owns = ["dependencies"]`, "package.toml:3:8: a package can't own [dependencies]"},
		{`owns = ["assets.icons"]`, "package.toml:3:8: 'assets.icons' isn't a section name"},
		{`owns = ["a", "a"]`, "package.toml:3:8: 'a' is listed twice"},
	} {
		_, errs := ParseProject(diag.NewFile("package.toml", "[package]\nname = \"ui\"\n"+tt.src+"\n"))
		if got := formatErrors(errs); got != tt.want {
			t.Errorf("%s:\n got %q\nwant %q", tt.src, got, tt.want)
		}
	}
}

// A section a package owns is accepted, unchecked, in any project that
// uses the package, directly or through another package.
func TestOwnedSections(t *testing.T) {
	fsys := fstest.MapFS{
		"app/package.toml":        {Data: []byte("[package]\nname = \"app\"\n\n[assets]\nimages = [\"images\"]\n\n[assets.icons]\nios = { light = \"a.png\" }\n")},
		"app/main.vx":             {Data: []byte("import \"package:shop\"\nfn main() {}\n")},
		"cache/ui/package.toml":   {Data: []byte("[package]\nname = \"ui\"\nowns = [\"assets\"]\n")},
		"cache/ui/ui.vx":          {Data: []byte("pub fn f() {}\n")},
		"cache/shop/package.toml": {Data: []byte("[package]\nname = \"shop\"\n")},
		"cache/shop/shop.vx":      {Data: []byte("import \"package:ui\"\npub fn g() {}\n")},
		"cache/ui2/package.toml":  {Data: []byte("[package]\nname = \"ui2\"\nowns = [\"assets\"]\n")},
		"cache/ui2/ui2.vx":        {Data: []byte("pub fn h() {}\n")},
	}
	ui := &Package{Name: "ui", Dir: "cache/ui"}
	shop := &Package{Name: "shop", Dir: "cache/shop", Deps: map[string]*Package{"ui": ui}}
	if _, err := loadFS(fsys, "app", "app", true, Options{Packages: map[string]*Package{"shop": shop}}); err != nil {
		t.Fatalf("owned through shop: %v", err)
	}
	_, err := loadFS(fsys, "app", "app", true, Options{})
	if got := formatErrors(err); !strings.Contains(got, "4:1: unknown section [assets]") || !strings.Contains(got, "7:1: unknown section [assets.icons]") {
		t.Errorf("no owner: %q", got)
	}

	ui2 := &Package{Name: "ui2", Dir: "cache/ui2"}
	_, err = loadFS(fsys, "app", "app", true, Options{Packages: map[string]*Package{"shop": shop, "ui2": ui2}})
	if got := formatErrors(err); !strings.Contains(got, "[assets] is owned by both package:ui and package:ui2") {
		t.Errorf("two owners: %q", got)
	}

	// A package using the section without depending on its owner is told
	// which package owns it.
	fsys["cache/shop/package.toml"] = &fstest.MapFile{Data: []byte("[package]\nname = \"shop\"\n\n[assets]\n")}
	fsys["cache/shop/shop.vx"] = &fstest.MapFile{Data: []byte("pub fn g() {}\n")}
	shop.Deps = nil
	_, err = loadFS(fsys, "app", "app", true, Options{Packages: map[string]*Package{"shop": shop, "ui": ui}})
	var list diag.List
	if !errors.As(err, &list) || len(list) != 1 || list[0].Hint != "[assets] is owned by package:ui; add it as a dependency" {
		t.Errorf("hint: %q", formatErrors(err))
	}
}

func TestTOMLValue(t *testing.T) {
	got, _ := json.Marshal(TOMLValue(`{ light = "a\tb.png", "dark mode" = [1, +2_000, 1.5e3, true, []], n = {} }`))
	if want := `{"dark mode":[1,2000,1.5e3,true,[]],"light":"a\tb.png","n":{}}`; string(got) != want {
		t.Errorf("got %s\nwant %s", got, want)
	}
}
