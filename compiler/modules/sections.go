package modules

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/vex-language/vex-lang/compiler/diag"
)

// Reads the project files of packages to find the sections they own,
// reading each package once.
type ownerIndex struct {
	read     func(string) ([]byte, error)
	projects map[*Package]*Project
}

func newOwnerIndex(read func(string) ([]byte, error)) *ownerIndex {
	return &ownerIndex{read: read, projects: map[*Package]*Project{}}
}

// Returns the project file of [p], or nil when it has none.
func (x *ownerIndex) project(p *Package) *Project {
	if proj, ok := x.projects[p]; ok {
		return proj
	}
	var proj *Project
	file := filepath.Join(p.Dir, ProjectFile)
	if src, err := x.read(file); err == nil {
		// Errors in the file are reported when the package is loaded.
		proj, _ = ParseProjectUnchecked(diag.NewFile(file, string(src)))
	}
	x.projects[p] = proj
	return proj
}

// Returns the sections that the packages [pkgs] and the packages they use
// own, each mapped to its owner's name, with an error for each section
// two of them own.
func (x *ownerIndex) owners(pkgs map[string]*Package) (map[string]string, diag.List) {
	owners := map[string]string{}
	var errs diag.List
	seen := map[*Package]bool{}
	var visit func(map[string]*Package)
	visit = func(deps map[string]*Package) {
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
			if proj := x.project(p); proj != nil {
				for _, name := range proj.Owns {
					prev, ok := owners[name]
					switch {
					case !ok:
						owners[name] = p.Name
					case prev != p.Name:
						errs = append(errs, diag.Diagnostic{File: proj.ownsFile, Pos: proj.ownsPos, Len: proj.ownsLen,
							Message: fmt.Sprintf("[%s] is owned by both package:%s and package:%s", name, prev, p.Name),
							Hint:    "a project can use only one of them"})
					}
				}
			}
			visit(p.Deps)
		}
	}
	visit(pkgs)
	return owners, errs
}

// Returns an error for each section of [p] that neither [p] itself nor a
// package in [owners] owns. [known] maps the sections that other packages of the build own to
// their owner, to name in the hint.
func (p *Project) checkSections(owners, known map[string]string) diag.List {
	var errs diag.List
	for _, s := range p.Sections {
		name := s.Owner()
		if _, ok := owners[name]; ok || slices.Contains(p.Owns, name) {
			continue
		}
		hint := "use [" + strings.Join(BuiltinSections, "], [") + "], or a section a package you depend on owns"
		if owner, ok := known[name]; ok {
			hint = fmt.Sprintf("[%s] is owned by package:%s; add it as a dependency", name, owner)
		}
		errs = append(errs, diag.Diagnostic{File: s.File, Pos: s.Pos, Len: s.Len,
			Message: fmt.Sprintf("unknown section [%s]", s.Name), Hint: hint})
	}
	return errs
}

// A section of a project file and the package that owns it.
type OwnedSection struct {
	*Section

	// The name of the package that owns the section.
	Package string
}

// Returns the sections of [p] that [p] itself or the packages [pkgs] own,
// directly or through the packages they use, with an error for each
// section no package owns.
func (p *Project) OwnedSections(pkgs map[string]*Package) ([]OwnedSection, diag.List) {
	owners, errs := newOwnerIndex(os.ReadFile).owners(pkgs)
	errs = append(errs, p.checkSections(owners, owners)...)
	var out []OwnedSection
	for _, s := range p.Sections {
		if slices.Contains(p.Owns, s.Owner()) {
			out = append(out, OwnedSection{s, p.Name})
		} else if owner, ok := owners[s.Owner()]; ok {
			out = append(out, OwnedSection{s, owner})
		}
	}
	return out, errs
}

// Returns the key [k] of a table without its quotes, if it has them.
func TOMLKey(k string) string {
	if validTOMLString(k) {
		return tomlString(k)
	}
	return k
}

// Returns the value of the TOML value text [s], which [validTOMLValue]
// accepts, as a JSON encoder takes it: a string, a [json.Number], a
// bool, a []any or a map[string]any.
func TOMLValue(s string) any {
	s = strings.TrimSpace(s)
	switch {
	case s == "true":
		return true
	case s == "false":
		return false
	case tomlNumber.MatchString(s):
		return json.Number(strings.TrimPrefix(strings.ReplaceAll(s, "_", ""), "+"))
	case validTOMLString(s):
		return tomlString(s)
	case len(s) >= 2 && s[0] == '[':
		out := []any{}
		items, _ := splitTopLevel(s[1 : len(s)-1])
		for _, item := range items {
			if item != "" {
				out = append(out, TOMLValue(item))
			}
		}
		return out
	case len(s) >= 2 && s[0] == '{':
		out := map[string]any{}
		items, _ := splitTopLevel(s[1 : len(s)-1])
		for _, item := range items {
			if k, v, ok := strings.Cut(item, "="); ok {
				out[TOMLKey(strings.TrimSpace(k))] = TOMLValue(v)
			}
		}
		return out
	}
	return s
}

// Returns the text of the TOML string [s], given with its quotes.
func tomlString(s string) string {
	if u, err := strconv.Unquote(s); err == nil {
		return u
	}
	return s[1 : len(s)-1]
}
