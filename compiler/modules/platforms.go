package modules

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/vex-language/vex-lang/compiler/diag"
)

// Returns the platforms the app [proj] is built for: for each key, the
// highest version that [proj] itself or any of the packages [pkgs], and
// the packages they use, asks for in its [platforms] section, replaced by
// the value of the app's [app] table where it sets one. Also returns a
// note for each key that packages disagree on.
func ResolvePlatforms(proj *Project, pkgs map[string]*Package) (Platforms, []string, error) {
	type source struct {
		name string
		p    Platforms
	}
	sources := []source{{proj.Name, proj.Platforms}}
	seen := map[*Package]bool{}
	var visit func(map[string]*Package) error
	visit = func(deps map[string]*Package) error {
		keys := make([]string, 0, len(deps))
		for k := range deps {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			p := deps[k]
			if p == nil || seen[p] {
				continue
			}
			seen[p] = true
			file := filepath.Join(p.Dir, ProjectFile)
			src, err := os.ReadFile(file)
			if err != nil {
				continue
			}
			pp, errs := ParseProject(diag.NewFile(file, string(src)))
			if len(errs) > 0 {
				return errs
			}
			sources = append(sources, source{p.Name, pp.Platforms})
			if err := visit(p.Deps); err != nil {
				return err
			}
		}
		return nil
	}
	if err := visit(pkgs); err != nil {
		return Platforms{}, nil, err
	}

	var out Platforms
	var notes []string
	// Keeps the highest of the values [get] reads, noting disagreements.
	pick := func(what string, get func(Platforms) string, less func(a, b string) bool) string {
		var asked []source
		for _, s := range sources {
			if get(s.p) != "" {
				asked = append(asked, s)
			}
		}
		// Highest first; the first package to ask for a value names it.
		sort.SliceStable(asked, func(i, j int) bool { return less(get(asked[j].p), get(asked[i].p)) })
		if len(asked) == 0 {
			return ""
		}
		best := get(asked[0].p)
		var others []string
		for _, s := range asked[1:] {
			if v := get(s.p); less(v, best) {
				others = append(others, fmt.Sprintf("%s by %s", v, s.name))
			}
		}
		if len(others) > 0 {
			notes = append(notes, fmt.Sprintf("%s: using %s from %s over %s", what, best, asked[0].name, strings.Join(others, ", ")))
		}
		return best
	}
	byNumber := func(a, b string) bool { return compareVersions(a, b) < 0 }
	level := func(n int) string {
		if n == 0 {
			return ""
		}
		return strconv.Itoa(n)
	}
	number := func(s string) int { n, _ := strconv.Atoi(s); return n }
	out.IOS = pick("ios", func(p Platforms) string { return p.IOS }, byNumber)
	out.AndroidMin = number(pick("android-min", func(p Platforms) string { return level(p.AndroidMin) }, byNumber))
	out.AndroidTarget = number(pick("android-target", func(p Platforms) string { return level(p.AndroidTarget) }, byNumber))
	out.AndroidCompile = number(pick("android-compile", func(p Platforms) string { return level(p.AndroidCompile) }, byNumber))

	app := proj.AppPlatforms
	if app.IOS != "" {
		out.IOS = app.IOS
	}
	if app.AndroidMin != 0 {
		out.AndroidMin = app.AndroidMin
	}
	if app.AndroidTarget != 0 {
		out.AndroidTarget = app.AndroidTarget
	}
	if app.AndroidCompile != 0 {
		out.AndroidCompile = app.AndroidCompile
	}
	return out, notes, nil
}

// Compares dotted version numbers such as "17.0" and "17.4.1", with
// missing parts as 0, returning -1, 0 or 1.
func compareVersions(a, b string) int {
	x, y := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < max(len(x), len(y)); i++ {
		var m, n int
		if i < len(x) {
			m, _ = strconv.Atoi(x[i])
		}
		if i < len(y) {
			n, _ = strconv.Atoi(y[i])
		}
		if m != n {
			if m < n {
				return -1
			}
			return 1
		}
	}
	return 0
}
