package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/vex-language/vex-lang/compiler/cc"
	"github.com/vex-language/vex-lang/compiler/codegen"
	"github.com/vex-language/vex-lang/compiler/diag"
	"github.com/vex-language/vex-lang/compiler/modules"
)

// The Android ABIs `vex build --gradle` builds, as Gradle names them, in
// the order it builds them by default, with the vex target of each.
var gradleABIs = []struct{ abi, target string }{
	{"arm64-v8a", "android-arm64"},
	{"armeabi-v7a", "android-armv7"},
	{"x86_64", "android-x64"},
}

// The key of an app's `[app]` table that keeps the logcat output of
// release builds.
const releaseLogsKey = "release-logs"

// The settings of `vex build --gradle`, which the Gradle task of an
// Android app passes as flags.
type gradleSettings struct {
	// The ABIs to build, such as "arm64-v8a,x86_64"; empty for all of
	// [gradleABIs].
	ABIs string

	// The API level the code is built for, the app's minSdk; empty for
	// the project's android-min, else the NDK default.
	MinSDK string

	// The Gradle build type, such as debug or release.
	BuildType string

	// The jniLibs folder the libraries go into, one folder per ABI.
	Output string

	// The library's name without lib and .so; empty for the package name.
	LibName string

	// The C optimization level, "0" to "3"; empty for the build type's.
	Opt string

	// Whether a release build keeps stack traces.
	Traces bool
}

// Returns the targets of the ABIs [list], separated by commas or spaces,
// with the ABI names, or why one can't be built.
func gradleTargets(list string) ([]string, []cc.Target, error) {
	names := strings.FieldsFunc(list, func(r rune) bool { return r == ',' || r == ' ' })
	if len(names) == 0 {
		for _, a := range gradleABIs {
			names = append(names, a.abi)
		}
	}
	var abis []string
	var targets []cc.Target
	for _, n := range names {
		i := slices.IndexFunc(gradleABIs, func(a struct{ abi, target string }) bool { return a.abi == n })
		if i < 0 {
			return nil, nil, fmt.Errorf("vex builds the Android ABIs arm64-v8a, armeabi-v7a and x86_64, not %s", n)
		}
		if slices.Contains(abis, n) {
			continue
		}
		t, err := cc.ParseTarget(gradleABIs[i].target)
		if err != nil {
			return nil, nil, err
		}
		abis = append(abis, n)
		targets = append(targets, t)
	}
	return abis, targets, nil
}

// Reports whether the app in [dir] keeps logcat output in release builds,
// from `release-logs = true` in the `[app]` table of its package.toml.
func releaseLogs(dir string) (bool, error) {
	file := filepath.Join(dir, modules.ProjectFile)
	src, err := os.ReadFile(file)
	if err != nil {
		return false, nil
	}
	proj, errs := modules.ParseProjectUnchecked(diag.NewFile(file, string(src)))
	if len(errs) > 0 {
		return false, errs
	}
	switch v := proj.App["app"][releaseLogsKey]; v {
	case "", "false":
		return false, nil
	case "true":
		return true, nil
	default:
		return false, fmt.Errorf("%s: %s in [app] is true or false, not %s", file, releaseLogsKey, v)
	}
}

// Builds the project at [arg], else the nearest one at or above the
// current folder, for the Gradle build of an Android app:
// lib<name>.so for each ABI of [s] in [s.Output]/<abi>, rewritten only
// when it changed. Libraries of other ABIs left there by earlier builds
// are removed. Returns the exit code.
func runGradle(arg string, s gradleSettings, stdout, stderr io.Writer) int {
	fail := func(format string, a ...any) int {
		fmt.Fprintf(stderr, "vex: "+format+"\n", a...)
		return exitError
	}
	if s.Output == "" {
		fmt.Fprintln(stderr, "vex: name the jniLibs folder the Gradle task writes with -o, such as -o build/generated/vex/jniLibs")
		return exitUsage
	}
	abis, targets, err := gradleTargets(s.ABIs)
	if err != nil {
		fmt.Fprintf(stderr, "vex: %v\n", err)
		return exitUsage
	}
	if s.MinSDK != "" {
		if err := cc.ParseAndroidAPI(s.MinSDK); err != nil {
			fmt.Fprintf(stderr, "vex: %v\n", err)
			return exitUsage
		}
	}
	if s.Opt != "" {
		if err := cc.ParseOpt(s.Opt); err != nil {
			fmt.Fprintf(stderr, "vex: %v\n", err)
			return exitUsage
		}
	}
	if s.LibName != "" && !modules.ValidPackageName(s.LibName) {
		fmt.Fprintf(stderr, "vex: --lib-name takes a name of letters, digits and _, such as app, not %q\n", s.LibName)
		return exitUsage
	}
	project, err := findProject(arg, "", "--gradle")
	if err != nil {
		return fail("%v", err)
	}
	logs, err := releaseLogs(project)
	if err != nil {
		return report(nil, err, stderr)
	}
	debug := debugConfiguration(s.BuildType)
	minSDK := s.MinSDK
	if minSDK == "" {
		minSDK = projectAndroidMin(project)
	}
	out, err := filepath.Abs(s.Output)
	if err != nil {
		return fail("%v", err)
	}
	tmp, err := os.MkdirTemp("", "vex-gradle-")
	if err != nil {
		return fail("%v", err)
	}
	defer os.RemoveAll(tmp)
	name := s.LibName
	var built, same []string
	for i, t := range targets {
		prog, info, code := loadWith(modules.Options{Target: t, Release: !debug}, project, stderr)
		if code != exitOK {
			return code
		}
		if name == "" {
			if name = prog.Name; name == "" {
				name = filepath.Base(project)
			}
		}
		file := "lib" + name + ".so"
		opts := prog.CCOptions()
		opts.Output = cc.Shared
		opts.MinOS = minSDK
		opts.Debug = debug
		opts.Opt = s.Opt
		opts.LogTag = logcatTag(prog.Name, file)
		opts.NoLogcat = !debug && !logs
		opts.Exports = append(codegen.LibraryExports(info), opts.Exports...)
		gen := genOptions(prog, info, s.Traces || debug, opts)
		gen.Library = true
		lib := filepath.Join(tmp, abis[i], file)
		if err := os.MkdirAll(filepath.Dir(lib), 0o755); err != nil {
			return fail("%v", err)
		}
		if err := cc.CompileWith(generateUnits(prog, info, gen, &opts), lib, opts); err != nil {
			return fail("%v", err)
		}
		data, err := os.ReadFile(lib)
		if err != nil {
			return fail("%v", err)
		}
		dst := filepath.Join(out, abis[i], file)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return fail("can't create %s: %v", filepath.Dir(dst), err)
		}
		wrote, err := writeIfChanged(dst, data)
		if err != nil {
			return fail("%v", err)
		}
		if wrote {
			built = append(built, abis[i])
		} else {
			same = append(same, abis[i])
		}
	}
	// Gradle packages every ABI folder it finds, so one no longer asked
	// for must not keep an old library.
	for _, a := range gradleABIs {
		if slices.Contains(abis, a.abi) {
			continue
		}
		old := filepath.Join(out, a.abi, "lib"+name+".so")
		if err := os.Remove(old); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fail("%v", err)
		}
		os.Remove(filepath.Dir(old))
	}
	mode := "release"
	if debug {
		mode = "debug"
	}
	if minSDK == "" {
		minSDK = cc.DefaultAndroidMinOS
	}
	mode += ", API level " + minSDK
	if !debug && logs {
		mode += ", logcat on"
	}
	file := filepath.Join(out, "<abi>", "lib"+name+".so")
	if len(built) > 0 {
		fmt.Fprintf(stdout, "Built %s for %s (%s)\n", file, strings.Join(built, ", "), mode)
	}
	if len(same) > 0 {
		fmt.Fprintf(stdout, "%s for %s (%s) is up to date\n", file, strings.Join(same, ", "), mode)
	}
	return exitOK
}
