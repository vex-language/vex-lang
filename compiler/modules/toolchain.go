package modules

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/vex-language/vex-lang/compiler/cc"
	"github.com/vex-language/vex-lang/compiler/diag"
)

// Returns the folder the running toolchain is installed in, which holds
// `bin/vex`.
func ToolchainRoot() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return cc.SDKRoot(exe)
}

// The toolchain versions a package works with, from the `vex` key of its
// [package] section, such as ">=0.2.0" or ">=0.2.0 <0.4.0".
type VexConstraint struct {
	// The constraint as written.
	Text string

	// Where the constraint is written, for messages.
	File *diag.File
	Pos  diag.Pos

	terms []vexTerm
}

// One comparison of a [VexConstraint], such as `>=0.2.0`. An empty op is
// a plain version, which works as a dependency's version does: the same
// major version, and not older.
type vexTerm struct {
	op string
	v  SemVer

	// The dev build number of a term such as `>=0.2.0-dev.269`, which
	// orders unreleased builds of 0.2.0; -1 for a release version.
	dev int
}

// Parses the constraint [s]: plain versions and versions after `>=`, `>`,
// `<=` or `<`, separated by spaces, all of which must hold. Returns a
// message saying what is wrong, or "".
func parseVexConstraint(s string) (*VexConstraint, string) {
	const msg = "'%s' isn't a vex version constraint"
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return nil, fmt.Sprintf(msg, s)
	}
	c := &VexConstraint{Text: s}
	for _, f := range fields {
		op := ""
		for _, o := range []string{">=", "<=", ">", "<"} {
			if strings.HasPrefix(f, o) {
				op = o
				break
			}
		}
		text, tag, hasTag := strings.Cut(f[len(op):], "-")
		v, ok := ParseSemVer(text)
		dev := -1
		if hasTag {
			dev = devNumber(tag)
		}
		if !ok || strings.HasPrefix(text, "v") || strings.Contains(f, "+") || hasTag && (dev < 0 || v.Parts != 3) {
			return nil, fmt.Sprintf(msg, s)
		}
		c.terms = append(c.terms, vexTerm{op, v, dev})
	}
	return c, ""
}

// Returns N of the pre-release tag "dev.N", or -1 for any other tag.
func devNumber(tag string) int {
	n, ok := strings.CutPrefix(tag, "dev.")
	if !ok || n == "" || len(n) > 9 {
		return -1
	}
	v := 0
	for _, r := range n {
		if r < '0' || r > '9' {
			return -1
		}
		v = v*10 + int(r-'0')
	}
	return v
}

// Reports whether [c] names a dev build number, as `>=0.2.0-dev.269` does.
func (c *VexConstraint) hasDev() bool {
	for _, t := range c.terms {
		if t.dev >= 0 {
			return true
		}
	}
	return false
}

// Reports whether version [v] with the pre-release tag [tag] meets [c]. A
// pre-release, such as `0.2.0-dev`, comes before `0.2.0` itself, and dev
// builds `0.2.0-dev.N` are ordered by N; a dev build without a number
// comes before every numbered one.
func (c *VexConstraint) allows(v SemVer, tag string) bool {
	pre := tag != ""
	for _, t := range c.terms {
		cmp := 0
		switch {
		case v.Less(t.v):
			cmp = -1
		case t.v.Less(v):
			cmp = 1
		case t.dev >= 0 && !pre:
			cmp = 1
		case t.dev >= 0:
			n := devNumber(tag)
			if n < t.dev {
				cmp = -1
			} else if n > t.dev {
				cmp = 1
			}
		case pre:
			cmp = -1
		}
		var ok bool
		switch t.op {
		case ">=":
			ok = cmp >= 0
		case ">":
			ok = cmp > 0
		case "<=":
			ok = cmp <= 0
		case "<":
			ok = cmp < 0
		default:
			ok = v.Major == t.v.Major && cmp >= 0
		}
		if !ok {
			return false
		}
	}
	return true
}

// Splits a toolchain version such as `0.2.0-dev.269+d7be702` into its
// release numbers and its pre-release tag, such as "dev.269", or "" for a
// release.
func parseToolchainVersion(s string) (v SemVer, tag string, ok bool) {
	s, _, _ = strings.Cut(s, "+")
	s, tag, _ = strings.Cut(s, "-")
	v, ok = ParseSemVer(s)
	return v, tag, ok && v.Parts == 3 && !strings.HasPrefix(s, "v")
}

// The `vex` constraints of a program's packages that the toolchain
// doesn't meet, one diagnostic each.
type ToolchainError struct {
	List diag.List
}

func (e *ToolchainError) Error() string { return e.List.Error() }

func (e *ToolchainError) Unwrap() error { return e.List }

// A project file of a program's dependency graph, with the package it
// belongs to.
type dependencyProject struct {
	name string
	proj *Project
}

// Returns the project files of the packages [pkgs] and of the packages
// they use, each once, in a stable order. Packages without a project file
// are left out.
func dependencyProjects(pkgs map[string]*Package) ([]dependencyProject, error) {
	var out []dependencyProject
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
			pp, errs := ParseProjectUnchecked(diag.NewFile(file, string(src)))
			if len(errs) > 0 {
				return errs
			}
			out = append(out, dependencyProject{p.Name, pp})
			if err := visit(p.Deps); err != nil {
				return err
			}
		}
		return nil
	}
	return out, visit(pkgs)
}

// Checks the `vex` constraint of the project in folder [dir] and of every
// package it uses, [pkgs] and theirs, against the toolchain [version]
// installed in folder [root]. A folder without a project file has none.
//
// Each constraint the toolchain doesn't meet is a diagnostic at the
// constraint, in a [ToolchainError]. A dev build such as `0.2.0-dev+d7be702` meets a constraint
// that its release `0.2.0` meets, with a note for each constraint that
// only the release meets.
func CheckToolchain(dir string, pkgs map[string]*Package, version, root string) ([]string, error) {
	file := filepath.Join(dir, ProjectFile)
	src, err := os.ReadFile(file)
	if err != nil {
		return nil, nil
	}
	proj, errs := ParseProjectUnchecked(diag.NewFile(file, string(src)))
	if len(errs) > 0 {
		return nil, errs
	}
	deps, err := dependencyProjects(pkgs)
	if err != nil {
		return nil, err
	}
	v, tag, ok := parseToolchainVersion(version)
	pre := tag != ""
	if !ok {
		return nil, nil
	}
	var notes []string
	var list diag.List
	for _, d := range append([]dependencyProject{{proj.Name, proj}}, deps...) {
		c := d.proj.Vex
		if c == nil || c.allows(v, tag) {
			continue
		}
		who := "package:" + d.name
		if d.proj.VersionName != "" {
			who += " " + d.proj.VersionName
		}
		if pre && !c.hasDev() && c.allows(v, "") {
			kind := "pre-release"
			if strings.HasPrefix(tag, "dev") {
				kind = "dev build"
			}
			notes = append(notes, fmt.Sprintf("%s needs vex %s; vex %s is a %s, so it counts as %s", who, c.Text, version, kind, v))
			continue
		}
		list = append(list, diag.Diagnostic{
			File:    c.File,
			Pos:     c.Pos,
			Len:     len(c.Text) + 2,
			Message: fmt.Sprintf("%s needs vex %s, but this is vex %s (%s); install a matching toolchain", who, c.Text, version, root),
		})
	}
	if len(list) > 0 {
		return notes, &ToolchainError{list}
	}
	return notes, nil
}
