package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/vex-language/vex-lang/compiler/cc"
	"github.com/vex-language/vex-lang/compiler/codegen"
	"github.com/vex-language/vex-lang/compiler/diag"
	"github.com/vex-language/vex-lang/compiler/modules"
)

// The build settings `vex build --xcode` reads from the environment of an
// Xcode build phase, or from the flags that override them.
type xcodeSettings struct {
	// The SDK Xcode builds for: iphoneos, iphonesimulator or macosx.
	Platform string

	// The space-separated architectures, such as "arm64 x86_64".
	Archs string

	// The build configuration, such as Debug or Release.
	Configuration string

	// The deployment target, such as 17.0; empty for vex's default.
	MinOS string

	// The folder of the Xcode project, normally the app's ios folder.
	SrcRoot string

	// The C optimization level, "0" to "3", from the VEX_OPT build
	// setting; empty for 3.
	Opt string

	// Whether vex runs inside an Xcode build, which sets PLATFORM_NAME.
	InXcode bool
}

// Returns the settings of the Xcode build vex runs in, from the
// environment read with [getenv].
func xcodeEnv(getenv func(string) string) xcodeSettings {
	s := xcodeSettings{
		Platform:      getenv("PLATFORM_NAME"),
		Archs:         getenv("ARCHS"),
		Configuration: getenv("CONFIGURATION"),
		SrcRoot:       getenv("SRCROOT"),
		Opt:           getenv("VEX_OPT"),
	}
	s.InXcode = s.Platform != ""
	if s.Platform == "macosx" {
		s.MinOS = getenv("MACOSX_DEPLOYMENT_TARGET")
	} else {
		s.MinOS = getenv("IPHONEOS_DEPLOYMENT_TARGET")
	}
	return s
}

// Reports whether the Xcode build configuration [name] is a debug one:
// any whose name contains "debug", in any case, such as Debug or
// Debug-Staging.
func debugConfiguration(name string) bool {
	return strings.Contains(strings.ToLower(name), "debug")
}

// Returns the targets to build for the Xcode settings [s], or why they
// can't be built.
func xcodeTargets(s xcodeSettings) ([]cc.Target, error) {
	var os string
	switch s.Platform {
	case "":
		return nil, errors.New("vex build --xcode runs in a Run Script build phase of an Xcode project, which sets PLATFORM_NAME; outside Xcode, name the platform with --platform iphonesimulator, iphoneos or macosx")
	case "iphoneos", "iphonesimulator":
		os = "ios"
	case "macosx":
		os = "macos"
	default:
		return nil, fmt.Errorf("vex builds for iphoneos, iphonesimulator and macosx, not %s", s.Platform)
	}
	archs := strings.Fields(s.Archs)
	if len(archs) == 0 {
		return nil, errors.New("no architecture to build for: Xcode sets ARCHS, or name them with --archs, such as --archs arm64")
	}
	var out []cc.Target
	for _, a := range archs {
		t := cc.Target{OS: os, Simulator: s.Platform == "iphonesimulator"}
		switch {
		case a == "arm64":
			t.Arch = "arm64"
		case a == "x86_64" && s.Platform != "iphoneos":
			t.Arch = "x64"
		default:
			return nil, fmt.Errorf("vex can't build for the architecture %s of %s; use arm64%s", a, s.Platform, map[bool]string{true: " or x86_64"}[s.Platform != "iphoneos"])
		}
		if !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	return out, nil
}

// Returns the project folder of an Xcode build: [arg] when it is given,
// else the nearest folder holding a package.toml at or above [srcRoot],
// else at or above the current folder.
func xcodeProject(arg, srcRoot string) (string, error) {
	if arg != "" {
		if info, err := os.Stat(arg); err != nil || !info.IsDir() {
			return "", fmt.Errorf("%s isn't a project folder; vex build --xcode builds the folder holding the app's %s", arg, modules.ProjectFile)
		}
		return filepath.Abs(arg)
	}
	start := srcRoot
	if start == "" {
		start = "."
	}
	dir, err := filepath.Abs(start)
	if err != nil {
		return "", err
	}
	for d := dir; ; {
		if _, err := os.Stat(filepath.Join(d, modules.ProjectFile)); err == nil {
			return d, nil
		}
		parent := filepath.Dir(d)
		if parent == d {
			break
		}
		d = parent
	}
	return "", fmt.Errorf("no %s in %s or a folder above it; name the project folder: vex build --xcode <folder>", modules.ProjectFile, dir)
}

// Returns the folder `vex build --xcode` writes into: Vex in the Xcode
// project's folder [srcRoot] when that lies inside [project], else
// [project]/ios/Vex.
func xcodeOutputDir(project, srcRoot string) string {
	if srcRoot != "" {
		if abs, err := filepath.Abs(srcRoot); err == nil {
			if rel, err := filepath.Rel(project, abs); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return filepath.Join(abs, "Vex")
			}
		}
	}
	return filepath.Join(project, "ios", "Vex")
}

// A writer for messages that Xcode shows in its Issue navigator, as
// `path:line:col: error: message` lines.
type xcodeWriter struct{ io.Writer }

// Returns the diagnostic [d] of the file [f] as Xcode reads it: one
// line, `path:line:col: error: message`, with an absolute path, and a
// note line for its hint.
func xcodeDiagnostic(f *diag.File, d diag.Diagnostic) string {
	if d.File != nil {
		f = d.File
	}
	kind := "error"
	if d.Warning {
		kind = "warning"
	}
	if f == nil {
		return fmt.Sprintf("%s: %s\n", kind, d.Message)
	}
	path := f.Name
	if abs, err := filepath.Abs(path); err == nil && !strings.HasPrefix(path, "vex:") {
		path = abs
	}
	out := fmt.Sprintf("%s:%s: %s: %s\n", path, d.Pos, kind, d.Message)
	if d.Hint != "" {
		out += fmt.Sprintf("%s:%s: note: %s\n", path, d.Pos, d.Hint)
	}
	return out
}

// Builds the project at [arg], or the one found from the Xcode settings
// [s], for Xcode: the static library and header of every architecture,
// joined with lipo, and Generated.xcconfig, in the folder
// [xcodeOutputDir] names. Messages go to [stdout] and [stderr] in Xcode's
// format; [traces] keeps stack traces in a release build. Returns the
// exit code.
func runXcode(arg string, s xcodeSettings, version versionFlags, traces bool, stdout, stderr io.Writer) int {
	fail := func(format string, a ...any) int {
		fmt.Fprintf(stderr, "error: "+format+"\n", a...)
		return exitError
	}
	if s.InXcode && os.Getenv("ENABLE_USER_SCRIPT_SANDBOXING") == "YES" {
		return fail("vex build --xcode reads the project's sources and writes the Vex folder, which a sandboxed build phase can't; set ENABLE_USER_SCRIPT_SANDBOXING = NO in the target's build settings")
	}
	if os.Getenv("IS_MACCATALYST") == "YES" {
		return fail("vex can't build for Mac Catalyst; build the iOS app for iphoneos or iphonesimulator")
	}
	targets, err := xcodeTargets(s)
	if err != nil {
		return fail("%v", err)
	}
	if s.MinOS != "" {
		if err := cc.ParseMinOS(s.MinOS); err != nil {
			return fail("%v", err)
		}
	}
	if s.Opt != "" {
		if err := cc.ParseOpt(s.Opt); err != nil {
			return fail("VEX_OPT: %v", err)
		}
	}
	project, err := xcodeProject(arg, s.SrcRoot)
	if err != nil {
		return fail("%v", err)
	}
	app, _, err := readAppInfo(project, version, xcodeWriter{stderr})
	if err != nil {
		return report(nil, err, xcodeWriter{stderr})
	}
	if s.MinOS == "" && s.Platform != "macosx" {
		// The deployment target the app and its packages ask for.
		s.MinOS = app.IOS
	}
	outDir := xcodeOutputDir(project, s.SrcRoot)
	tmp, err := os.MkdirTemp("", "vex-xcode-")
	if err != nil {
		return fail("%v", err)
	}
	defer os.RemoveAll(tmp)
	debug := debugConfiguration(s.Configuration)
	xerr := xcodeWriter{stderr}
	var name, header string
	var libs, links []string
	for _, t := range targets {
		// A debug configuration builds as vex run does: os.isDebug true,
		// VEX_DEBUG defined and stack traces, still optimized.
		prog, info, code := loadWith(modules.Options{Target: t, Release: !debug}, project, xerr)
		if code != exitOK {
			return code
		}
		if name == "" {
			name = prog.Name
			if name == "" {
				name = strings.TrimSuffix(filepath.Base(project), filepath.Ext(project))
			}
			header = codegen.Header(info, name)
		}
		opts := prog.CCOptions()
		opts.Output = cc.Archive
		opts.MinOS = s.MinOS
		opts.Opt = s.Opt
		gen := genOptions(prog, info, traces || debug, opts)
		gen.Library = true
		lib := filepath.Join(tmp, t.String(), "lib"+name+".a")
		if err := os.MkdirAll(filepath.Dir(lib), 0o755); err != nil {
			return fail("%v", err)
		}
		if err := cc.CompileWith(generate(prog, info, gen), lib, opts); err != nil {
			return fail("vex: %v", err)
		}
		libs = append(libs, lib)
		links = mergeLinks(links, opts.HostLinkArgs())
	}
	links = mergeLinks([]string{"-l" + name}, links)
	lib := libs[0]
	if len(libs) > 1 {
		lib = filepath.Join(tmp, "lib"+name+".a")
		args := append([]string{"lipo", "-create", "-output", lib}, libs...)
		if out, err := exec.Command("xcrun", args...).CombinedOutput(); err != nil {
			return fail("lipo failed joining the architectures: %v\n%s", err, bytes.TrimSpace(out))
		}
	}
	data, err := os.ReadFile(lib)
	if err != nil {
		return fail("%v", err)
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return fail("can't create %s: %v", outDir, err)
	}
	// The folder may also hold committed files, such as the project's own
	// .xcconfig files, so only what vex writes is ignored, and an existing
	// .gitignore is the project's to keep.
	ignore := filepath.Join(outDir, ".gitignore")
	if _, err := os.Stat(ignore); errors.Is(err, fs.ErrNotExist) {
		text := fmt.Sprintf("# Written by vex build --xcode.\n/Generated.xcconfig\n/lib%s.a\n/%s.h\n/.vex-*\n", name, name)
		if err := os.WriteFile(ignore, []byte(text), 0o644); err != nil {
			return fail("%v", err)
		}
	}
	config := xcodeConfig(project, outDir, links, app)
	configPath := filepath.Join(outDir, "Generated.xcconfig")
	libPath := filepath.Join(outDir, "lib"+name+".a")
	var changed []string
	for _, f := range []struct {
		path string
		data []byte
	}{
		{libPath, data},
		{filepath.Join(outDir, name+".h"), []byte(header)},
		{configPath, []byte(config)},
	} {
		wrote, err := writeIfChanged(f.path, f.data)
		if err != nil {
			return fail("%v", err)
		}
		if wrote {
			changed = append(changed, f.path)
		}
	}
	names := make([]string, len(targets))
	for i, t := range targets {
		names[i] = t.String()
	}
	mode := "release"
	if debug {
		mode = "debug"
	}
	if s.Opt != "" && s.Opt != "3" {
		mode += ", -O" + s.Opt
	}
	if slices.Contains(changed, libPath) {
		fmt.Fprintf(stdout, "Built %s for %s (%s)\n", libPath, strings.Join(names, ", "), mode)
	} else {
		fmt.Fprintf(stdout, "%s for %s (%s) is up to date\n", libPath, strings.Join(names, ", "), mode)
	}
	// Xcode read the build settings before this phase ran, so a link line
	// that changed only takes effect in the next build. Versions reach the
	// built Info.plist through --xcode-info-plist instead.
	if s.InXcode && slices.Contains(changed, configPath) {
		if !hasFlags(os.Getenv("OTHER_LDFLAGS"), links) {
			return fail("%s changed, and Xcode read the old one before this build began; build again", configPath)
		}
		if app.IOS != "" && os.Getenv("VEX_IOS_DEPLOYMENT_TARGET") != app.IOS {
			fmt.Fprintf(stderr, "warning: the iOS deployment target is now %s, which Xcode uses from the next build\n", app.IOS)
		}
	}
	return exitOK
}

// Sets CFBundleShortVersionString and CFBundleVersion in the Info.plist
// Xcode built, at $TARGET_BUILD_DIR/$INFOPLIST_PATH, to the app's version
// from package.toml or [version], where they differ. A key the source
// Info.plist at $SRCROOT/$INFOPLIST_FILE sets to a literal value, rather
// than a build setting such as $(MARKETING_VERSION), is left alone.
func runXcodeInfoPlist(arg string, version versionFlags, getenv func(string) string, stdout, stderr io.Writer) int {
	fail := func(format string, a ...any) int {
		fmt.Fprintf(stderr, "error: "+format+"\n", a...)
		return exitError
	}
	dir, plistPath := getenv("TARGET_BUILD_DIR"), getenv("INFOPLIST_PATH")
	if dir == "" || plistPath == "" {
		return fail("vex build --xcode-info-plist runs in an Xcode Run Script phase, which sets TARGET_BUILD_DIR and INFOPLIST_PATH")
	}
	built := filepath.Join(dir, plistPath)
	if _, err := os.Stat(built); err != nil {
		return fail("%s isn't built yet; place the phase last, with $(TARGET_BUILD_DIR)/$(INFOPLIST_PATH) as its input file", built)
	}
	srcRoot := getenv("SRCROOT")
	project, err := xcodeProject(arg, srcRoot)
	if err != nil {
		return fail("%v", err)
	}
	app, _, err := readAppInfo(project, version, xcodeWriter{stderr})
	if err != nil {
		return report(nil, err, xcodeWriter{stderr})
	}
	source := ""
	if f := getenv("INFOPLIST_FILE"); f != "" {
		source = f
		if !filepath.IsAbs(source) {
			source = filepath.Join(srcRoot, f)
		}
	}
	for _, kv := range []struct{ key, value string }{
		{"CFBundleShortVersionString", app.VersionName},
		{"CFBundleVersion", strconv.Itoa(app.BuildNumber)},
	} {
		if kv.value == "" {
			continue
		}
		if source != "" {
			if v, ok := plistValue(source, kv.key); ok && !strings.Contains(v, "$(") && !strings.Contains(v, "${") {
				continue
			}
		}
		if v, ok := plistValue(built, kv.key); ok && v == kv.value {
			continue
		}
		if out, err := exec.Command("plutil", "-replace", kv.key, "-string", kv.value, built).CombinedOutput(); err != nil {
			return fail("plutil couldn't set %s in %s: %v\n%s", kv.key, built, err, bytes.TrimSpace(out))
		}
		fmt.Fprintf(stdout, "Set %s to %s in %s\n", kv.key, kv.value, built)
	}
	return exitOK
}

// Returns the value of the string or number [key] in the property list
// at [path], and whether it has one.
func plistValue(path, key string) (string, bool) {
	out, err := exec.Command("plutil", "-extract", key, "raw", "-o", "-", path).Output()
	if err != nil {
		return "", false
	}
	return strings.TrimSuffix(string(out), "\n"), true
}

// Returns the linker arguments [links] followed by those of [more] that
// it lacks, with `-framework Name` taken as one argument.
func mergeLinks(links, more []string) []string {
	have := map[string]bool{}
	var units []string
	for _, list := range [][]string{links, more} {
		for i := 0; i < len(list); i++ {
			u := list[i]
			if u == "-framework" && i+1 < len(list) {
				i++
				u += " " + list[i]
			}
			if !have[u] {
				have[u] = true
				units = append(units, u)
			}
		}
	}
	var out []string
	for _, u := range units {
		out = append(out, strings.Fields(u)...)
	}
	return out
}

// Returns the contents of Generated.xcconfig for [project], whose library
// and header are in [outDir] and whose host links with [links].
func xcodeConfig(project, outDir string, links []string, app appInfo) string {
	root := ""
	if exe, err := os.Executable(); err == nil {
		root = cc.SDKRoot(exe)
	}
	var b strings.Builder
	b.WriteString("// Written by vex build --xcode. Edits are replaced.\n")
	fmt.Fprintf(&b, "VEX_ROOT = %s\n", root)
	fmt.Fprintf(&b, "VEX_PROJECT = %s\n", project)
	fmt.Fprintf(&b, "OTHER_LDFLAGS = $(inherited) %s\n", strings.Join(links, " "))
	fmt.Fprintf(&b, "LIBRARY_SEARCH_PATHS = $(inherited) %q\n", outDir)
	fmt.Fprintf(&b, "HEADER_SEARCH_PATHS = $(inherited) %q\n", outDir)
	if app.VersionName != "" {
		fmt.Fprintf(&b, "MARKETING_VERSION = %s\n", app.VersionName)
	}
	fmt.Fprintf(&b, "CURRENT_PROJECT_VERSION = %d\n", app.BuildNumber)
	if app.IOS != "" {
		fmt.Fprintf(&b, "VEX_IOS_DEPLOYMENT_TARGET = %s\n", app.IOS)
	}
	return b.String()
}

// Reports whether the linker flags [have], as Xcode passes them in
// OTHER_LDFLAGS, include each of [want].
func hasFlags(have string, want []string) bool {
	fields := strings.Fields(strings.ReplaceAll(have, `"`, ""))
	for _, w := range want {
		if !slices.Contains(fields, w) {
			return false
		}
	}
	return true
}

// Writes [data] to [path] unless the file already holds it, so Xcode
// doesn't relink an app whose library didn't change. Reports whether it
// wrote the file.
func writeIfChanged(path string, data []byte) (bool, error) {
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, data) {
		return false, nil
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".vex-")
	if err != nil {
		return false, err
	}
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(f.Name(), 0o644)
	}
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		os.Remove(f.Name())
		return false, err
	}
	return true, nil
}
