package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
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
	"github.com/vex-language/vex-lang/compiler/fsretry"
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

	// Whether to build a reloadable library and its host library, from
	// VEX_RELOADABLE=YES, instead of a static library.
	Reloadable bool

	// How the app links the Vex code, from VEX_LINK: "static" (the
	// default), "phase" or "framework"; see [xcodeLinks].
	Link string

	// The app's bundle identifier, from PRODUCT_BUNDLE_IDENTIFIER.
	BundleID string
}

// The values VEX_LINK may take: a static library the app links with
// -l<name>, one the project's Frameworks build phase links, or App.framework.
var xcodeLinks = []string{"static", "phase", "framework"}

// Returns the settings of the Xcode build vex runs in, from the
// environment read with [getenv].
func xcodeEnv(getenv func(string) string) xcodeSettings {
	s := xcodeSettings{
		Platform:      getenv("PLATFORM_NAME"),
		Archs:         getenv("ARCHS"),
		Configuration: getenv("CONFIGURATION"),
		SrcRoot:       getenv("SRCROOT"),
		Opt:           getenv("VEX_OPT"),
		Reloadable:    getenv("VEX_RELOADABLE") == "YES",
		Link:          getenv("VEX_LINK"),
		BundleID:      getenv("PRODUCT_BUNDLE_IDENTIFIER"),
	}
	if s.Link == "" {
		s.Link = "static"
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
	return findProject(arg, srcRoot, "--xcode")
}

// Returns the project folder of a build that a host app's build tool runs
// with `vex build [flag]`: [arg] when it is given, else the nearest folder
// holding a package.toml at or above [start], else at or above the
// current folder.
func findProject(arg, start, flag string) (string, error) {
	if arg != "" {
		if info, err := os.Stat(arg); err != nil || !info.IsDir() {
			return "", fmt.Errorf("%s isn't a project folder; vex build %s builds the folder holding the app's %s", arg, flag, modules.ProjectFile)
		}
		return filepath.Abs(arg)
	}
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
	return "", fmt.Errorf("no %s in %s or a folder above it; name the project folder: vex build %s <folder>", modules.ProjectFile, dir, flag)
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
	if !slices.Contains(xcodeLinks, s.Link) {
		return fail("VEX_LINK is %s; set it to static, phase or framework", s.Link)
	}
	framework := s.Link == "framework"
	if framework && s.Platform == "macosx" {
		return fail("VEX_LINK = framework builds an iOS framework; a Mac app links the Vex code with static or phase")
	}
	if framework && s.Reloadable {
		return fail("VEX_RELOADABLE and VEX_LINK = framework each replace the static library; set one of them")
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
	outDir := xcodeOutputDir(project, s.SrcRoot)
	app, _, err := readAppInfo(project, version, xcodeWriter{stderr})
	if err != nil {
		xcodeToolchainHint(err, outDir)
		return report(nil, err, xcodeWriter{stderr})
	}
	if s.MinOS == "" && s.Platform != "macosx" {
		// The deployment target the app and its packages ask for.
		s.MinOS = app.IOS
	}
	tmp, err := os.MkdirTemp("", "vex-xcode-")
	if err != nil {
		return fail("%v", err)
	}
	defer os.RemoveAll(tmp)
	debug := debugConfiguration(s.Configuration)
	xerr := xcodeWriter{stderr}
	var name, header string
	var libs, hostLibs, links []string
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
		if s.Reloadable || framework {
			opts.Output = cc.Reloadable
			lib = filepath.Join(tmp, t.String(), "lib"+name+".dylib")
			opts.HostArchive = hostArchiveFile(lib)
			opts.InstallName = filepath.Base(lib)
			if framework {
				opts.InstallName = "App.framework/App"
			}
			opts.Exports = append(codegen.LibraryExports(info), opts.Exports...)
			hostLibs = append(hostLibs, opts.HostArchive)
		}
		if err := os.MkdirAll(filepath.Dir(lib), 0o755); err != nil {
			return fail("%v", err)
		}
		if err := cc.CompileWith(generateUnits(prog, info, gen, &opts), lib, opts); err != nil {
			return fail("vex: %v", err)
		}
		libs = append(libs, lib)
		links = mergeLinks(links, opts.HostLinkArgs())
	}
	libName := "lib" + name + ".a"
	hostName := "lib" + name + "-host.a"
	switch {
	case framework:
		libName = filepath.Join("App.framework", "App")
		links = mergeLinks([]string{"-framework", "App", "-force_load", filepath.Join(outDir, hostName)}, links)
	case s.Reloadable:
		libName = "lib" + name + ".dylib"
		links = mergeLinks([]string{"-force_load", filepath.Join(outDir, hostName)}, links)
	case s.Link == "static":
		links = mergeLinks([]string{"-l" + name}, links)
	}
	lib, err := joinArchs(libs, filepath.Join(tmp, libName))
	if err != nil {
		return fail("%v", err)
	}
	data, err := os.ReadFile(lib)
	if err != nil {
		return fail("%v", err)
	}
	outputs := []struct {
		path string
		data []byte
	}{{filepath.Join(outDir, libName), data}}
	if framework {
		plist := frameworkInfoPlist(s, app)
		outputs = append(outputs, []struct {
			path string
			data []byte
		}{
			{filepath.Join(outDir, "App.framework", "Info.plist"), []byte(plist)},
			{filepath.Join(outDir, "App.framework", "Headers", name+".h"), []byte(header)},
		}...)
		// The app links a stub listing the framework's symbols, which
		// changes only when they do, so a code change doesn't relink it.
		stub := filepath.Join(tmp, "App.tbd")
		tapi := exec.Command("xcrun", "tapi", "stubify", "--no-uuids", "-o", stub, lib)
		// Xcode sets the deployment target of every platform, which newer
		// tapi refuses; the stub takes its platforms from the library.
		tapi.Env = slices.DeleteFunc(os.Environ(), func(kv string) bool {
			name, _, _ := strings.Cut(kv, "=")
			return strings.HasSuffix(name, "_DEPLOYMENT_TARGET")
		})
		if msg, err := tapi.CombinedOutput(); err != nil {
			return fail("tapi failed writing the stub of App.framework: %v\n%s", err, bytes.TrimSpace(msg))
		}
		stubData, err := os.ReadFile(stub)
		if err != nil {
			return fail("%v", err)
		}
		outputs = append(outputs, struct {
			path string
			data []byte
		}{filepath.Join(outDir, "Stubs", "App.framework", "App.tbd"), stubData})
	}
	if s.Reloadable || framework {
		hostLib, err := joinArchs(hostLibs, filepath.Join(tmp, hostName))
		if err != nil {
			return fail("%v", err)
		}
		hostData, err := os.ReadFile(hostLib)
		if err != nil {
			return fail("%v", err)
		}
		outputs = append(outputs, struct {
			path string
			data []byte
		}{filepath.Join(outDir, hostName), hostData})
	}
	for _, f := range outputs {
		if err := os.MkdirAll(filepath.Dir(f.path), 0o755); err != nil {
			return fail("can't create %s: %v", filepath.Dir(f.path), err)
		}
	}
	// The folder may also hold committed files, such as the project's own
	// .xcconfig files, so only what vex writes is ignored, and an existing
	// .gitignore is the project's to keep.
	ignore := filepath.Join(outDir, ".gitignore")
	if _, err := os.Stat(ignore); errors.Is(err, fs.ErrNotExist) {
		text := fmt.Sprintf("# Written by vex build --xcode.\n/Generated.xcconfig\n/lib%s.a\n/lib%s.dylib\n/lib%s-host.a\n/App.framework\n/Stubs\n/%s.h\n/.vex-*\n", name, name, name, name)
		if err := os.WriteFile(ignore, []byte(text), 0o644); err != nil {
			return fail("%v", err)
		}
	}
	libPath := outputs[0].path
	reloadable := ""
	if s.Reloadable {
		reloadable = libPath
	}
	config := xcodeConfig(project, outDir, links, app, reloadable, framework)
	configPath := filepath.Join(outDir, "Generated.xcconfig")
	// The link flags the previous build wrote, which Xcode may have read
	// for this one.
	var oldLinks []string
	if old, err := os.ReadFile(configPath); err == nil {
		for _, line := range strings.Split(string(old), "\n") {
			if rest, ok := strings.CutPrefix(line, "OTHER_LDFLAGS = $(inherited) "); ok {
				oldLinks = strings.Fields(strings.ReplaceAll(rest, `"`, ""))
			}
		}
	}
	var changed []string
	for _, f := range append(outputs, []struct {
		path string
		data []byte
	}{
		{filepath.Join(outDir, name+".h"), []byte(header)},
		{configPath, []byte(config)},
	}...) {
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
		if !hasFlags(os.Getenv("OTHER_LDFLAGS"), links) || hasStaleFlags(os.Getenv("OTHER_LDFLAGS"), oldLinks, links) {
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
	outDir := xcodeOutputDir(project, srcRoot)
	app, _, err := readAppInfo(project, version, xcodeWriter{stderr})
	if err != nil {
		xcodeToolchainHint(err, outDir)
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

// Copies App.framework, which `vex build --xcode` wrote with VEX_LINK =
// framework, into the Frameworks folder of the app Xcode built, at
// $TARGET_BUILD_DIR/$FRAMEWORKS_FOLDER_PATH, and signs it with
// $EXPANDED_CODE_SIGN_IDENTITY when Xcode signs. Nothing is copied while
// the framework is unchanged, and other VEX_LINK values embed nothing.
func runXcodeEmbed(arg string, getenv func(string) string, stdout, stderr io.Writer) int {
	fail := func(format string, a ...any) int {
		fmt.Fprintf(stderr, "error: "+format+"\n", a...)
		return exitError
	}
	if link := getenv("VEX_LINK"); link != "framework" {
		return exitOK
	}
	dir, folder := getenv("TARGET_BUILD_DIR"), getenv("FRAMEWORKS_FOLDER_PATH")
	if dir == "" || folder == "" {
		return fail("vex build --xcode-embed runs in an Xcode Run Script phase, which sets TARGET_BUILD_DIR and FRAMEWORKS_FOLDER_PATH")
	}
	srcRoot := getenv("SRCROOT")
	project, err := xcodeProject(arg, srcRoot)
	if err != nil {
		return fail("%v", err)
	}
	src := filepath.Join(xcodeOutputDir(project, srcRoot), "App.framework")
	if _, err := os.Stat(filepath.Join(src, "App")); err != nil {
		return fail("%s isn't built; run vex build --xcode in an earlier phase, with VEX_LINK = framework", src)
	}
	dst := filepath.Join(dir, folder, "App.framework")
	identity := getenv("EXPANDED_CODE_SIGN_IDENTITY")
	if getenv("CODE_SIGNING_ALLOWED") == "NO" {
		identity = ""
	}
	stamp, err := frameworkStamp(src, identity)
	if err != nil {
		return fail("%v", err)
	}
	// The stamp lies beside the framework rather than inside it, which
	// signing seals.
	stampPath := filepath.Join(dir, folder, ".vex-App.framework.stamp")
	if old, err := os.ReadFile(stampPath); err == nil && string(old) == stamp {
		if _, err := os.Stat(filepath.Join(dst, "App")); err == nil {
			fmt.Fprintf(stdout, "%s is up to date\n", dst)
			return exitOK
		}
	}
	if err := os.RemoveAll(dst); err != nil {
		return fail("%v", err)
	}
	if out, err := exec.Command("ditto", src, dst).CombinedOutput(); err != nil {
		return fail("copying %s: %v\n%s", src, err, bytes.TrimSpace(out))
	}
	if identity != "" {
		args := []string{"--force", "--sign", identity, "--timestamp=none", "--generate-entitlement-der", dst}
		if out, err := exec.Command("codesign", args...).CombinedOutput(); err != nil {
			return fail("codesign couldn't sign %s: %v\n%s", dst, err, bytes.TrimSpace(out))
		}
	}
	if err := os.WriteFile(stampPath, []byte(stamp), 0o644); err != nil {
		return fail("%v", err)
	}
	fmt.Fprintf(stdout, "Embedded %s\n", dst)
	return exitOK
}

// Returns a digest of the files of the framework at [dir] and the signing
// [identity], which changes when either does.
func frameworkStamp(dir, identity string) (string, error) {
	h := sha256.New()
	fmt.Fprintf(h, "%s\n", identity)
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		fmt.Fprintf(h, "%s %d\n", rel, len(data))
		h.Write(data)
		return nil
	})
	return hex.EncodeToString(h.Sum(nil)), err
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

// Returns the Info.plist of App.framework for the Xcode settings [s] and
// the app [app].
func frameworkInfoPlist(s xcodeSettings, app appInfo) string {
	id := "org.vex.App"
	if s.BundleID != "" {
		id = s.BundleID + ".app"
	}
	minOS := s.MinOS
	if minOS == "" {
		minOS = cc.DefaultIOSMinOS
	}
	platform := "iPhoneOS"
	if s.Platform == "iphonesimulator" {
		platform = "iPhoneSimulator"
	}
	version := app.VersionName
	if version == "" {
		version = "1.0"
	}
	var b strings.Builder
	b.WriteString("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n")
	b.WriteString("<!DOCTYPE plist PUBLIC \"-//Apple//DTD PLIST 1.0//EN\" \"http://www.apple.com/DTDs/PropertyList-1.0.dtd\">\n")
	b.WriteString("<plist version=\"1.0\">\n<dict>\n")
	for _, kv := range [][2]string{
		{"CFBundleDevelopmentRegion", "en"},
		{"CFBundleExecutable", "App"},
		{"CFBundleIdentifier", id},
		{"CFBundleInfoDictionaryVersion", "6.0"},
		{"CFBundleName", "App"},
		{"CFBundlePackageType", "FMWK"},
		{"CFBundleShortVersionString", version},
		{"CFBundleVersion", strconv.Itoa(app.BuildNumber)},
		{"MinimumOSVersion", minOS},
	} {
		fmt.Fprintf(&b, "\t<key>%s</key>\n\t<string>%s</string>\n", kv[0], xmlEscape(kv[1]))
	}
	fmt.Fprintf(&b, "\t<key>CFBundleSupportedPlatforms</key>\n\t<array>\n\t\t<string>%s</string>\n\t</array>\n", platform)
	b.WriteString("</dict>\n</plist>\n")
	return b.String()
}

// Returns [s] with the characters XML gives meaning to escaped.
func xmlEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

// Returns the library joining the libraries [libs], one for each
// architecture, written to [out] when there are several.
func joinArchs(libs []string, out string) (string, error) {
	if len(libs) == 1 {
		return libs[0], nil
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return "", err
	}
	args := append([]string{"lipo", "-create", "-output", out}, libs...)
	if msg, err := exec.Command("xcrun", args...).CombinedOutput(); err != nil {
		return "", fmt.Errorf("lipo failed joining the architectures: %v\n%s", err, bytes.TrimSpace(msg))
	}
	return out, nil
}

// Returns the contents of Generated.xcconfig for [project], whose library
// and header are in [outDir] and whose host links with [links].
// [reloadable] is the path of the reloadable library, or "" for a static
// one; [framework] is set when the app links App.framework.
func xcodeConfig(project, outDir string, links []string, app appInfo, reloadable string, framework bool) string {
	root := ""
	if exe, err := os.Executable(); err == nil {
		root = cc.SDKRoot(exe)
	}
	var b strings.Builder
	b.WriteString("// Written by vex build --xcode. Edits are replaced.\n")
	fmt.Fprintf(&b, "VEX_ROOT = %s\n", root)
	fmt.Fprintf(&b, "VEX_PROJECT = %s\n", project)
	quoted := make([]string, len(links))
	for i, l := range links {
		quoted[i] = l
		if strings.ContainsAny(l, " \t") {
			quoted[i] = strconv.Quote(l)
		}
	}
	fmt.Fprintf(&b, "OTHER_LDFLAGS = $(inherited) %s\n", strings.Join(quoted, " "))
	if reloadable != "" {
		fmt.Fprintf(&b, "VEX_RELOADABLE_LIBRARY = %s\n", reloadable)
	}
	if framework {
		fmt.Fprintf(&b, "FRAMEWORK_SEARCH_PATHS = $(inherited) %q\n", filepath.Join(outDir, "Stubs"))
		b.WriteString("LD_RUNPATH_SEARCH_PATHS = $(inherited) @executable_path/Frameworks\n")
	}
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
	plain := strings.ReplaceAll(have, `"`, "")
	fields := strings.Fields(plain)
	for _, w := range want {
		if !slices.Contains(fields, w) && !(strings.ContainsAny(w, " \t") && strings.Contains(plain, w)) {
			return false
		}
	}
	return true
}

// Reports whether the link flags [have] Xcode resolved hold one of the
// flags [old] a previous build wrote that this build's [links] dropped,
// such as -framework App after VEX_LINK changes from framework to phase
// for another configuration.
func hasStaleFlags(have string, old, links []string) bool {
	fields := strings.Fields(strings.ReplaceAll(have, `"`, ""))
	for _, o := range old {
		if !slices.Contains(links, o) && slices.Contains(fields, o) {
			return true
		}
	}
	return false
}

// Writes [data] to [path] unless the file already holds it, so Xcode
// doesn't relink an app whose library didn't change. Reports whether it
// wrote the file.
func writeIfChanged(path string, data []byte) (bool, error) {
	if old, err := fsretry.ReadFile(path); err == nil && bytes.Equal(old, data) {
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
		err = fsretry.Rename(f.Name(), path)
	}
	if err != nil {
		os.Remove(f.Name())
		return false, err
	}
	return true, nil
}
