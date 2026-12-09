package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/vex-language/vex-lang/compiler/diag"
	"github.com/vex-language/vex-lang/compiler/modules"
	"github.com/vex-language/vex-lang/compiler/packages"
)

// An app's version and the systems it is built for, as
// `vex build --print-app-info --json` prints them.
type appInfo struct {
	VersionName    string `json:"versionName,omitempty"`
	BuildNumber    int    `json:"buildNumber"`
	IOS            string `json:"ios,omitempty"`
	AndroidMin     int    `json:"androidMin,omitempty"`
	AndroidTarget  int    `json:"androidTarget,omitempty"`
	AndroidCompile int    `json:"androidCompile,omitempty"`

	// The sections of package.toml that packages own, by section name.
	Sections map[string]ownedSection `json:"sections,omitempty"`

	// Every package the project uses, directly or not, sorted by name.
	Packages []appPackage `json:"packages,omitempty"`
}

// A package an app uses, with what its own project file declares for
// the app framework's tools.
type appPackage struct {
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`

	// The package's folder, absolute.
	Folder string `json:"folder"`

	// Where it comes from: "path", "git" or "sdk".
	Source string `json:"source"`

	// The sections it owns in the project files of projects that use it.
	Owns []string `json:"owns,omitempty"`

	// Its [native.ios] and [native.android] sections.
	Native *modules.Native `json:"native,omitempty"`

	// The other sections its project file writes, such as one it owns, by
	// section name, with their values as JSON.
	Sections map[string]map[string]any `json:"sections,omitempty"`
}

// A section of package.toml that a package owns, with its values as
// JSON.
type ownedSection struct {
	Package string         `json:"package"`
	Values  map[string]any `json:"values"`
}

// The --build-name and --build-number flags, which replace the version
// name and build number of package.toml.
type versionFlags struct {
	name   string
	number string
}

// Returns why the flags [v] are wrong, or "".
func (v versionFlags) check() string {
	if v.name != "" && strings.ContainsAny(v.name, " \t\r\n+") {
		return fmt.Sprintf("--build-name takes a version such as 1.2.0, not %q", v.name)
	}
	if v.number != "" {
		if n, err := strconv.Atoi(v.number); err != nil || n < 1 || n > modules.MaxBuildNumber || v.number[0] == '+' {
			return fmt.Sprintf("--build-number takes a whole number from 1 to %d, not %q", modules.MaxBuildNumber, v.number)
		}
	}
	return ""
}

// Reads the app info of the project in folder [dir], with the flags [v]
// in place of its version, and the notes on platforms its packages
// disagree on. A folder without a project file has build number 1 and
// nothing else.
func readAppInfo(dir string, v versionFlags, stderr io.Writer) (appInfo, []string, error) {
	info := appInfo{BuildNumber: 1}
	var notes []string
	file := filepath.Join(dir, modules.ProjectFile)
	if src, err := os.ReadFile(file); err == nil {
		proj, errs := modules.ParseProjectUnchecked(diag.NewFile(file, string(src)))
		if len(errs) > 0 {
			return appInfo{}, nil, errs
		}
		pkgs, err := packages.Resolve(dir, stderr)
		if err != nil {
			return appInfo{}, nil, err
		}
		if err := checkToolchain(dir, pkgs, stderr); err != nil {
			return appInfo{}, nil, err
		}
		owned, errs := proj.OwnedSections(pkgs)
		if len(errs) > 0 {
			return appInfo{}, nil, errs
		}
		p, n, err := modules.ResolvePlatforms(proj, pkgs)
		if err != nil {
			return appInfo{}, nil, err
		}
		notes = n
		info = appInfo{VersionName: proj.VersionName, BuildNumber: proj.BuildNumber, IOS: p.IOS,
			AndroidMin: p.AndroidMin, AndroidTarget: p.AndroidTarget, AndroidCompile: p.AndroidCompile}
		for _, s := range owned {
			if info.Sections == nil {
				info.Sections = map[string]ownedSection{}
			}
			values := map[string]any{}
			for k, v := range s.Values {
				values[modules.TOMLKey(k)] = modules.TOMLValue(v)
			}
			info.Sections[s.Name] = ownedSection{Package: s.Package, Values: values}
		}
		info.Packages = appPackages(pkgs)
	}
	if v.name != "" {
		info.VersionName = v.name
	}
	if v.number != "" {
		info.BuildNumber, _ = strconv.Atoi(v.number)
	}
	return info, notes, nil
}

// Returns the packages [pkgs] and every package they use, sorted by name
// and folder.
func appPackages(pkgs map[string]*modules.Package) []appPackage {
	var out []appPackage
	seen := map[*modules.Package]bool{}
	var visit func(map[string]*modules.Package)
	visit = func(deps map[string]*modules.Package) {
		for _, p := range deps {
			if p == nil || seen[p] {
				continue
			}
			seen[p] = true
			folder, err := filepath.Abs(p.Dir)
			if err != nil {
				folder = p.Dir
			}
			ap := appPackage{Name: p.Name, Version: p.Version, Folder: folder, Source: p.Source}
			file := filepath.Join(p.Dir, modules.ProjectFile)
			if src, err := os.ReadFile(file); err == nil {
				// Errors in the file are reported when the package is resolved.
				proj, _ := modules.ParseProjectUnchecked(diag.NewFile(file, string(src)))
				if ap.Version == "" {
					ap.Version = proj.VersionName
				}
				ap.Owns, ap.Native = proj.Owns, proj.Native
				for _, s := range proj.Sections {
					if ap.Sections == nil {
						ap.Sections = map[string]map[string]any{}
					}
					values := map[string]any{}
					for k, v := range s.Values {
						values[modules.TOMLKey(k)] = modules.TOMLValue(v)
					}
					ap.Sections[s.Name] = values
				}
			}
			out = append(out, ap)
			visit(p.Deps)
		}
	}
	visit(pkgs)
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].Folder < out[j].Folder
	})
	return out
}

// Prints the app info of the project in [dir] as JSON, for tools.
func printAppInfo(dir string, v versionFlags, stdout, stderr io.Writer) int {
	if info, err := os.Stat(filepath.Join(dir, modules.ProjectFile)); err != nil || info.IsDir() {
		fmt.Fprintf(stderr, "vex: no %s in %s; name the project folder\n", modules.ProjectFile, dir)
		return exitError
	}
	info, _, err := readAppInfo(dir, v, stderr)
	if err != nil {
		return report(nil, err, stderr)
	}
	data, _ := json.Marshal(info)
	fmt.Fprintf(stdout, "%s\n", data)
	return exitOK
}

// Prints a note for each platform the packages of the project in [dir]
// disagree on.
func platformNotes(dir string, stderr io.Writer) {
	if _, notes, err := readAppInfo(dir, versionFlags{}, io.Discard); err == nil {
		for _, n := range notes {
			fmt.Fprintf(stderr, "note: %s\n", n)
		}
	}
}
