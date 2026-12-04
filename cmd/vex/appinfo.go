package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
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
		proj, errs := modules.ParseProject(diag.NewFile(file, string(src)))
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
		p, n, err := modules.ResolvePlatforms(proj, pkgs)
		if err != nil {
			return appInfo{}, nil, err
		}
		notes = n
		info = appInfo{VersionName: proj.VersionName, BuildNumber: proj.BuildNumber, IOS: p.IOS,
			AndroidMin: p.AndroidMin, AndroidTarget: p.AndroidTarget, AndroidCompile: p.AndroidCompile}
	}
	if v.name != "" {
		info.VersionName = v.name
	}
	if v.number != "" {
		info.BuildNumber, _ = strconv.Atoi(v.number)
	}
	return info, notes, nil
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
