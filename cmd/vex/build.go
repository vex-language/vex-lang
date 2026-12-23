package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/vex-language/vex-lang/compiler/cc"
	"github.com/vex-language/vex-lang/compiler/codegen"
	"github.com/vex-language/vex-lang/compiler/modules"
	"github.com/vex-language/vex-lang/compiler/packages"
	"github.com/vex-language/vex-lang/compiler/types"
)

// Loads and checks the program at [target], a source file or a project
// folder, reporting any problems to [stderr]. Returns the exit code to
// use when it fails.
func load(target string, stderr io.Writer) (*modules.Program, *types.Info, int) {
	return loadWith(modules.Options{}, target, stderr)
}

// Loads and checks the program at [target] like [load], with its tests
// and for the system [opts] choose.
func loadWith(opts modules.Options, target string, stderr io.Writer) (*modules.Program, *types.Info, int) {
	// A program in a package's bench folder builds with the package's
	// dependencies and bindings.
	project := target
	if dir := modules.BenchPackage(target); dir != "" {
		project = dir
	}
	pkgs, err := packages.Resolve(project, stderr)
	if err != nil {
		return nil, nil, report(nil, err, stderr)
	}
	if err := checkToolchain(project, pkgs, stderr); err != nil {
		return nil, nil, report(nil, err, stderr)
	}
	opts.Packages = pkgs
	if err := updateBindings(project, stderr); err != nil {
		return nil, nil, report(nil, err, stderr)
	}
	bound, err := updatePackageBindings(pkgs, stderr)
	if err != nil {
		return nil, nil, report(nil, err, stderr)
	}
	if len(bound) > 0 {
		overlay := maps.Clone(opts.Overlay)
		if overlay == nil {
			overlay = map[string]string{}
		}
		maps.Copy(overlay, bound)
		opts.Overlay = overlay
	}
	prog, err := modules.LoadWith(target, opts)
	if prog != nil {
		warn(prog.Warnings(), stderr)
	}
	if err != nil {
		return nil, nil, report(nil, err, stderr)
	}
	info, err := types.CheckProgram(prog)
	if err != nil {
		return nil, nil, report(nil, err, stderr)
	}
	info.Warnings.Sort()
	warn(info.Warnings, stderr)
	return prog, info, exitOK
}

// Translates the program at [target] to C, with stack traces when
// [traces] is set. Returns the exit code to use when it fails.
func translate(target string, traces bool, stderr io.Writer) (string, int) {
	prog, info, code := load(target, stderr)
	if code != exitOK {
		return "", code
	}
	return generate(prog, info, codegen.Options{Traces: traces}), exitOK
}

// Returns the C code of the checked program [prog].
func generate(prog *modules.Program, info *types.Info, opts codegen.Options) string {
	return codegen.GenerateWith(info, sourceName(prog), opts)
}

// Returns the C code of the checked program [prog] like [generate], and
// gives [build] the same code split into translation units, which a debug
// build compiles on their own, reusing the objects of unchanged ones.
func generateUnits(prog *modules.Program, info *types.Info, opts codegen.Options, build *cc.Options) string {
	split := codegen.GenerateUnits(info, sourceName(prog), opts)
	build.Split = splitUnits(split, opts.CFile != "")
	return split.Join(opts.CFile)
}

// Returns the translation units of [split] as the C compiler takes them.
// With [lines] set, their C points back at itself after lines from Vex
// source.
func splitUnits(split *codegen.Split, lines bool) *cc.Units {
	out := &cc.Units{Prelude: split.Prelude, Runtime: split.Runtime, Header: split.Header}
	for _, u := range split.Units {
		out.Units = append(out.Units, cc.Unit{Name: u.Name, Text: u.Text, External: u.External})
	}
	if lines {
		out.Lines = codegen.PointBack
	}
	return out
}

// Returns the file name runtime errors show for the root of [prog].
func sourceName(prog *modules.Program) string {
	name := prog.Root.Files[0].Name
	if prog.Name == "" {
		name = filepath.Base(name)
	}
	return name
}

// Returns the code generation options for [prog] built with [opts], with
// stack traces when [traces] is set. C built with debug information gets
// `#line` directives, so debuggers show the Vex source.
func genOptions(prog *modules.Program, info *types.Info, traces bool, opts cc.Options) codegen.Options {
	out := codegen.Options{Traces: traces}
	if !opts.Debug && len(opts.Sanitize) == 0 {
		return out
	}
	// The C compiler reads a temporary main.c unless the C is kept.
	out.CFile = "main.c"
	if opts.KeepC != "" {
		out.CFile = opts.KeepC
	}
	files := info.Files
	if len(files) == 0 {
		files = prog.Root.Files[:1]
	}
	for _, f := range files {
		path := f.Name
		if abs, err := filepath.Abs(path); err == nil && !strings.HasPrefix(path, "vex:") {
			path = abs
		}
		out.Paths = append(out.Paths, path)
	}
	return out
}

// Returns the program named on the command line, or the current folder.
func target(args []string) string {
	if len(args) == 0 {
		return "."
	}
	return args[0]
}

func runEmitC(args []string, stdout, stderr io.Writer) int {
	if len(args) > 1 {
		fmt.Fprintln(stderr, "Usage: vex emit-c [file or folder]")
		return exitUsage
	}
	src, code := translate(target(args), true, stderr)
	if code != exitOK {
		return code
	}
	io.WriteString(stdout, src)
	return exitOK
}

// The flags that choose how a program is built, shared by build, run and
// test.
type modeFlags struct {
	debug    *bool
	sanitize *string
	opt      *string
	verbose  *bool
}

func addModeFlags(fs *flag.FlagSet) modeFlags {
	m := modeFlags{
		debug:    fs.Bool("debug", false, "build without optimizations and with debug information"),
		sanitize: fs.String("sanitize", "", "sanitizers to build in: address, undefined, thread"),
		opt:      fs.String("opt", "", "the C optimization level, 0 to 3, in place of --debug's or the default"),
		verbose:  fs.Bool("v", false, "print each command the build runs and what vex does"),
	}
	fs.BoolVar(m.verbose, "verbose", false, "the same as -v")
	return m
}

// Sets the build mode of [opts] from the flags, reporting a bad sanitizer
// or optimization level to [stderr]. Returns false when it fails.
func (m modeFlags) apply(opts *cc.Options, stderr io.Writer) bool {
	if *m.verbose {
		cc.Trace = stderr
	}
	opts.Debug = *m.debug
	if *m.opt != "" {
		if err := cc.ParseOpt(*m.opt); err != nil {
			fmt.Fprintf(stderr, "vex: %v\n", err)
			return false
		}
		opts.Opt = *m.opt
	}
	if *m.sanitize != "" {
		s, err := cc.ParseSanitizers(*m.sanitize)
		if err != nil {
			fmt.Fprintf(stderr, "vex: %v\n", err)
			return false
		}
		opts.Sanitize = s
	}
	return true
}

func runBuild(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("build", flag.ContinueOnError)
	fs.SetOutput(stderr)
	out := fs.String("o", "", "output file")
	traces := fs.Bool("traces", false, "list the calls that led to a runtime error")
	targetName := fs.String("target", "", "the system to build for, such as linux-arm64")
	sysroot := fs.String("sysroot", "", "the folder with the C library of a Linux target")
	heap := fs.String("heap", "", "the heap of a microcontroller build, such as 64k")
	archive := fs.Bool("archive", false, "build a static library for a host app, with a C header")
	shared := fs.Bool("shared", false, "build a shared library for a host app, with a C header")
	xcframework := fs.Bool("xcframework", false, "with --archive or --shared: build the library for iOS, the iOS Simulator and macOS and join them into <name>.xcframework")
	reloadable := fs.Bool("reloadable", false, "build a shared library an iOS or macOS app can replace while it runs, and a static library of its host sources")
	minOS := fs.String("min-os", "", "the oldest iOS or macOS version to run on, such as 18.0")
	xcode := fs.Bool("xcode", false, "build the library, header and Generated.xcconfig of an Xcode app, in a Run Script build phase")
	infoPlist := fs.Bool("xcode-info-plist", false, "set the version in the Info.plist Xcode built, in the last Run Script build phase")
	embed := fs.Bool("xcode-embed", false, "copy App.framework into the app Xcode built and sign it, in a Run Script build phase after linking")
	platform := fs.String("platform", "", "the Xcode platform, with --xcode: iphoneos, iphonesimulator or macosx")
	archs := fs.String("archs", "", "the architectures, with --xcode, such as \"arm64 x86_64\"")
	configuration := fs.String("configuration", "", "the Xcode build configuration, with --xcode, such as Debug")
	var version versionFlags
	fs.StringVar(&version.name, "build-name", "", "the app's version name, in place of package.toml's, such as 1.2.0")
	fs.StringVar(&version.number, "build-number", "", "the app's build number, in place of the +N of package.toml's version")
	gradle := fs.Bool("gradle", false, "build lib<name>.so for each ABI of an Android app into its jniLibs folder, in a Gradle task")
	abis := fs.String("abis", "", "the Android ABIs, with --gradle, such as arm64-v8a,x86_64")
	buildType := fs.String("build-type", "", "the Gradle build type, with --gradle, such as debug")
	libName := fs.String("lib-name", "", "the library's name, with --gradle, in place of the package name")
	printInfo := fs.Bool("print-app-info", false, "print the app's version and platforms, with --json, and build nothing")
	jsonOut := fs.Bool("json", false, "print the app info as JSON")
	emitAPI := fs.String("emit-api", "", "write the package's pub API as JSON to this file, or - for standard output")
	mode := addModeFlags(fs)
	fs.Usage = func() {
		fmt.Fprintln(stderr, "Usage: vex build [file or folder] [-o output] [--archive | --shared | --reloadable] [--xcframework] [--target os-arch] [--min-os version] [--sysroot dir] [--heap size] [--traces] [--debug] [--opt level] [--sanitize=list]")
		fmt.Fprintln(stderr, "       vex build --xcode [project folder] [--platform name] [--archs list] [--configuration name] [--min-os version] [--reloadable] [--build-name version] [--build-number n] [--traces]")
		fmt.Fprintln(stderr, "       vex build --xcode-info-plist [project folder] [--build-name version] [--build-number n]")
		fmt.Fprintln(stderr, "       vex build --xcode-embed [project folder]")
		fmt.Fprintln(stderr, "       vex build --gradle [project folder] -o jniLibs [--abis list] [--min-os level] [--build-type name] [--lib-name name] [--opt level] [--traces]")
		fmt.Fprintln(stderr, "       vex build --print-app-info --json [project folder] [--build-name version] [--build-number n]")
		fmt.Fprintln(stderr, "       vex build --emit-api file [file or folder] [build flags]")
	}
	// Accept the flag after the file name too: vex build app.vx -o app.
	var files []string
	for len(args) > 0 {
		if err := fs.Parse(args); err != nil {
			return exitUsage
		}
		if fs.NArg() == 0 {
			break
		}
		files = append(files, fs.Arg(0))
		args = fs.Args()[1:]
	}
	if len(files) > 1 || *archive && *shared || *reloadable && (*archive || *shared) {
		fs.Usage()
		return exitUsage
	}
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	if msg := version.check(); msg != "" {
		fmt.Fprintf(stderr, "vex: %s\n", msg)
		return exitUsage
	}
	if set["emit-api"] {
		for _, name := range []string{"xcode-embed", "xcode-info-plist", "print-app-info"} {
			if set[name] {
				fmt.Fprintf(stderr, "vex: --emit-api can't be given with --%s\n", name)
				return exitUsage
			}
		}
		if code := emitAPIFile(target(files), *emitAPI, stdout, stderr); code != exitOK {
			return code
		}
		if !slices.ContainsFunc([]string{"o", "archive", "shared", "reloadable", "xcframework", "xcode", "gradle"}, func(n string) bool { return set[n] }) {
			return exitOK
		}
	}
	if *embed {
		for name := range set {
			if name != "xcode-embed" {
				fmt.Fprintf(stderr, "vex: --xcode-embed only copies App.framework into the built app, so it takes only a project folder\n")
				return exitUsage
			}
		}
		arg := ""
		if len(files) == 1 {
			arg = files[0]
		}
		return runXcodeEmbed(arg, os.Getenv, stdout, stderr)
	}
	if *infoPlist {
		for _, name := range []string{"o", "archive", "shared", "reloadable", "xcframework", "target", "sysroot", "heap", "debug", "sanitize", "opt", "xcode", "gradle", "platform", "archs", "configuration", "min-os", "traces", "print-app-info", "json"} {
			if set[name] {
				fmt.Fprintf(stderr, "vex: --xcode-info-plist only sets the version in the built Info.plist, so it takes only a project folder, --build-name and --build-number\n")
				return exitUsage
			}
		}
		arg := ""
		if len(files) == 1 {
			arg = files[0]
		}
		return runXcodeInfoPlist(arg, version, os.Getenv, stdout, stderr)
	}
	if *printInfo || *jsonOut {
		if !*printInfo || !*jsonOut {
			fmt.Fprintln(stderr, "vex: --print-app-info prints JSON; give both --print-app-info and --json")
			return exitUsage
		}
		for _, name := range []string{"o", "archive", "shared", "reloadable", "xcframework", "target", "sysroot", "heap", "debug", "sanitize", "opt", "xcode", "gradle", "platform", "archs", "configuration", "min-os", "traces"} {
			if set[name] {
				fmt.Fprintf(stderr, "vex: --print-app-info builds nothing, so it takes only a project folder, --build-name and --build-number\n")
				return exitUsage
			}
		}
		return printAppInfo(target(files), version, stdout, stderr)
	}
	if *gradle {
		for _, name := range []string{"archive", "shared", "reloadable", "xcframework", "target", "sysroot", "heap", "debug", "sanitize", "xcode", "platform", "archs", "configuration", "build-name", "build-number"} {
			if set[name] {
				fmt.Fprintf(stderr, "vex: --gradle builds a shared library for each ABI Gradle asks for, debug or release by the build type, so --%s can't be given with it\n", name)
				return exitUsage
			}
		}
		arg := ""
		if len(files) == 1 {
			arg = files[0]
		}
		return runGradle(arg, gradleSettings{ABIs: *abis, MinSDK: *minOS, BuildType: *buildType, Output: *out,
			LibName: *libName, Opt: *mode.opt, Traces: *traces}, stdout, stderr)
	}
	for _, name := range []string{"abis", "build-type", "lib-name"} {
		if set[name] {
			fmt.Fprintf(stderr, "vex: --%s is for a Gradle build; add --gradle\n", name)
			return exitUsage
		}
	}
	if *xcode {
		if set["opt"] {
			fmt.Fprintln(stderr, "vex: --xcode takes the optimization level from Xcode; set the VEX_OPT build setting instead of --opt")
			return exitUsage
		}
		for _, name := range []string{"o", "archive", "shared", "xcframework", "target", "sysroot", "heap", "debug", "sanitize", "gradle"} {
			if set[name] {
				dash := "--"
				if name == "o" {
					dash = "-"
				}
				fmt.Fprintf(stderr, "vex: --xcode writes the Vex folder of an Xcode app and takes its platform, architectures and configuration from Xcode, so %s%s can't be given with it\n", dash, name)
				return exitUsage
			}
		}
		s := xcodeEnv(os.Getenv)
		if set["platform"] {
			s.Platform = *platform
		}
		if set["archs"] {
			s.Archs = *archs
		}
		if set["configuration"] {
			s.Configuration = *configuration
		}
		if set["min-os"] {
			s.MinOS = *minOS
		}
		if set["reloadable"] {
			s.Reloadable = *reloadable
		}
		arg := ""
		if len(files) == 1 {
			arg = files[0]
		}
		return runXcode(arg, s, version, *traces, stdout, stderr)
	}
	for _, name := range []string{"platform", "archs", "configuration"} {
		if set[name] {
			fmt.Fprintf(stderr, "vex: --%s is for an Xcode build; add --xcode\n", name)
			return exitUsage
		}
	}
	if *xcframework {
		if !*archive && !*shared {
			fmt.Fprintln(stderr, "vex: --xcframework joins the static or shared library of each platform; add --archive or --shared")
			return exitUsage
		}
		for _, name := range []string{"sysroot", "heap"} {
			if set[name] {
				fmt.Fprintf(stderr, "vex: --%s is for Linux and board targets, not an xcframework\n", name)
				return exitUsage
			}
		}
		output := cc.Archive
		if *shared {
			output = cc.Shared
		}
		return runXCFramework(xcframeworkBuild{path: target(files), targets: *targetName, out: *out, output: output, minOS: *minOS, traces: *traces, mode: mode}, stdout, stderr)
	}
	output := cc.Program
	if *archive {
		output = cc.Archive
	} else if *shared {
		output = cc.Shared
	} else if *reloadable {
		output = cc.Reloadable
	}
	path := target(files)
	sys := cc.Host()
	if *targetName != "" {
		t, err := cc.ParseTarget(*targetName)
		if err != nil {
			fmt.Fprintf(stderr, "vex: %v\n", err)
			return exitUsage
		}
		sys = t
	}
	if output == cc.Reloadable && !sys.Apple() {
		fmt.Fprintf(stderr, "vex: --reloadable builds a library an iOS or macOS app replaces while it runs, not one for %s; use --shared\n", sys)
		return exitUsage
	}
	if sys.OS == "ios" && output == cc.Program {
		fmt.Fprintf(stderr, "vex: an iOS app is built and launched by Xcode, so vex can't build a program for %s; build a static library with --archive and link it into the app\n", sys)
		return exitUsage
	}
	if msg := minOSError(*minOS, sys); msg != "" {
		fmt.Fprintf(stderr, "vex: %s\n", msg)
		return exitUsage
	}
	prog, info, code := loadWith(modules.Options{Target: sys, Release: !*mode.debug}, path, stderr)
	if code != exitOK {
		return code
	}
	if sys.OS == "android" && *minOS == "" {
		// The minSdk the app and its packages ask for.
		*minOS = projectAndroidMin(prog.Dir)
		if cc.ParseAndroidAPI(*minOS) != nil && *minOS != "" {
			fmt.Fprintf(stderr, "vex: android-min is %s in %s, but the NDK builds for API level %d and later\n", *minOS, modules.ProjectFile, cc.MinAndroidAPI)
			return exitUsage
		}
	}
	name := prog.Name
	if name == "" || prog.Bench {
		name = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	}
	named := *out != ""
	if !named {
		*out = name
	}
	opts := prog.CCOptions()
	opts.Output = output
	opts.Sysroot = *sysroot
	opts.MinOS = *minOS
	if !mode.apply(&opts, stderr) || !applyHeap(*heap, sys, &opts, stderr) {
		return exitUsage
	}
	sources := append(slices.Clip(prog.Sources), opts.Sources...)
	// An output naming a folder, such as the project's own folder, puts
	// the program inside it. A folder that merely shares the program's
	// name, or holds its modules, is an error.
	if err := makeOutputFolder(*out); err != nil {
		fmt.Fprintf(stderr, "vex: can't create the folder %s\n", *out)
		return exitUsage
	}
	if info, err := os.Stat(*out); err == nil && info.IsDir() {
		if !named && !same(*out, prog.Dir) || moduleFolder(*out, prog) {
			fmt.Fprintf(stderr, "vex: %s is a folder; choose another name with -o\n", *out)
			return exitUsage
		}
		*out = filepath.Join(*out, name)
		named = false
	}
	// A board's program is an ELF file, or a UF2 file for its boot loader
	// when the output ends in .uf2.
	uf2 := sys.Freestanding() && strings.EqualFold(filepath.Ext(*out), ".uf2")
	if uf2 && !sys.HasUF2() {
		fmt.Fprintf(stderr, "vex: %s has no UF2 boot loader; write an ELF file instead\n", sys)
		return exitUsage
	}
	switch {
	case output != cc.Program:
		*out = libraryFile(*out, named, sys, output)
	case !uf2:
		*out = sys.Executable(*out)
	}
	if msg := prepareOutput(*out, sources); msg != "" {
		fmt.Fprintf(stderr, "vex: %s\n", msg)
		return exitUsage
	}
	opts.LogTag = logcatTag(prog.Name, *out)
	if output != cc.Program {
		if msg := prepareOutput(libraryHeader(*out), sources); msg != "" {
			fmt.Fprintf(stderr, "vex: %s\n", msg)
			return exitUsage
		}
	}
	if output == cc.Shared || output == cc.Reloadable {
		opts.Exports = append(codegen.LibraryExports(info), opts.Exports...)
	}
	if output == cc.Reloadable {
		opts.HostArchive = hostArchiveFile(*out)
		opts.InstallName = "lib" + name + ".dylib"
		if msg := prepareOutput(opts.HostArchive, sources); msg != "" {
			fmt.Fprintf(stderr, "vex: %s\n", msg)
			return exitUsage
		}
	}
	if opts.Debug {
		keep := *out
		if sys.OS == "windows" || uf2 || output != cc.Program {
			keep = strings.TrimSuffix(keep, filepath.Ext(keep))
		}
		opts.KeepC = keep + ".c"
		if msg := checkKeptC(opts.KeepC, sources); msg != "" {
			fmt.Fprintf(stderr, "vex: %s\n", msg)
			return exitUsage
		}
	}
	gen := genOptions(prog, info, *traces || *mode.debug, opts)
	gen.Library = output != cc.Program
	src := generateUnits(prog, info, gen, &opts)
	if opts.KeepC != "" {
		// At the end, so the line numbers of #line directives that point
		// back at the file stay right.
		src += keptCMarker
	}
	exe := *out
	if uf2 {
		dir, err := os.MkdirTemp("", "vex-uf2-")
		if err != nil {
			fmt.Fprintf(stderr, "vex: %v\n", err)
			return exitError
		}
		defer os.RemoveAll(dir)
		exe = filepath.Join(dir, name+".elf")
	}
	if err := cc.CompileWith(src, exe, opts); err != nil {
		fmt.Fprintf(stderr, "vex: %v\n", err)
		return exitError
	}
	if uf2 {
		if err := cc.WriteUF2(exe, *out, sys); err != nil {
			fmt.Fprintf(stderr, "vex: %v\n", err)
			return exitError
		}
	}
	if output != cc.Program {
		header := libraryHeader(*out)
		stem := strings.TrimSuffix(filepath.Base(header), ".h")
		if err := os.WriteFile(header, []byte(codegen.Header(info, stem)), 0o644); err != nil {
			fmt.Fprintf(stderr, "vex: %v\n", err)
			return exitError
		}
		switch output {
		case cc.Reloadable:
			fmt.Fprintf(stdout, "Built %s, its host library %s and its header %s\n", *out, opts.HostArchive, header)
			fmt.Fprintf(stdout, "Link the app with: %s\n", strings.Join(append([]string{"-force_load", opts.HostArchive}, opts.HostLinkArgs()...), " "))
		case cc.Archive:
			fmt.Fprintf(stdout, "Built %s and its header %s\n", *out, header)
			fmt.Fprintf(stdout, "Link it with: %s\n", strings.Join(opts.HostLinkArgs(), " "))
		default:
			fmt.Fprintf(stdout, "Built %s and its header %s\n", *out, header)
		}
		if opts.KeepC != "" {
			fmt.Fprintf(stdout, "Kept the C code in %s\n", opts.KeepC)
		}
		return exitOK
	}
	if flash, ram, err := cc.ImageSize(exe); err == nil && sys.Freestanding() {
		fmt.Fprintf(stdout, "Built %s for %s: %d KB of flash, %d KB of RAM\n", *out, sys, (flash+1023)/1024, (ram+1023)/1024)
	} else if sys != cc.Host() {
		fmt.Fprintf(stdout, "Built %s for %s\n", *out, sys)
	} else {
		fmt.Fprintf(stdout, "Built %s\n", *out)
	}
	if opts.KeepC != "" {
		fmt.Fprintf(stdout, "Kept the C code in %s\n", opts.KeepC)
	}
	return exitOK
}

// Returns the file name of the library [output] for [sys] at [out]: a
// name the user chose gets the library's extension when it has none, and
// the program's own name becomes libname.a, libname.dylib, libname.so or
// name.dll.
func libraryFile(out string, named bool, sys cc.Target, output cc.Output) string {
	ext := ".a"
	if output == cc.Shared || output == cc.Reloadable {
		switch sys.OS {
		case "macos", "ios":
			ext = ".dylib"
		case "windows":
			ext = ".dll"
		default:
			ext = ".so"
		}
	}
	if named {
		if filepath.Ext(out) == "" {
			out += ext
		}
		return out
	}
	base := filepath.Base(out)
	if output == cc.Archive || sys.OS != "windows" {
		base = "lib" + base
	}
	return filepath.Join(filepath.Dir(out), base+ext)
}

// Returns the logcat tag of an Android library: the package name [pkg]
// from package.toml, else the base name of the output [out] without its
// lib prefix and extension, app for libapp.so.
func logcatTag(pkg, out string) string {
	if pkg != "" {
		return pkg
	}
	base := filepath.Base(out)
	return strings.TrimPrefix(strings.TrimSuffix(base, filepath.Ext(base)), "lib")
}

// Returns the path of the static library of a reloadable library's host
// sources, next to the library at [lib]: libapp-host.a for libapp.dylib.
func hostArchiveFile(lib string) string {
	return strings.TrimSuffix(lib, filepath.Ext(lib)) + "-host.a"
}

// Returns the path of the C header of the library at [lib], next to it
// and named without its lib prefix and extension: app.h for libapp.a.
func libraryHeader(lib string) string {
	stem := strings.TrimSuffix(filepath.Base(lib), filepath.Ext(lib))
	if len(stem) > 3 && strings.HasPrefix(stem, "lib") {
		stem = stem[3:]
	}
	return filepath.Join(filepath.Dir(lib), stem+".h")
}

// Sets the heap of a microcontroller build for [sys] from the --heap
// flag [heap], reporting a bad size or another target to [stderr].
// Returns false when it fails.
func applyHeap(heap string, sys cc.Target, opts *cc.Options, stderr io.Writer) bool {
	if heap == "" {
		return true
	}
	if !sys.Freestanding() {
		fmt.Fprintln(stderr, "vex: --heap is for microcontroller targets, such as --target rp2040")
		return false
	}
	n, err := cc.ParseSize(heap)
	if err != nil {
		fmt.Fprintf(stderr, "vex: %v\n", err)
		return false
	}
	opts.Heap = n
	return true
}

func runRun(args []string, stdout, stderr io.Writer) int {
	// Flags come first; then the program, when the next argument names a
	// .vx file or a folder, or any file outside a project; the rest, after
	// an optional --, go to it.
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(stderr)
	mode := addModeFlags(fs)
	targetName := fs.String("target", "", "the system to run on, which must be this one")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "Usage: vex run [--debug] [--opt level] [--sanitize=list] [file or folder] [-- args]")
	}
	if len(args) > 0 && args[0] != "--" && strings.HasPrefix(args[0], "-") {
		if err := fs.Parse(args); err != nil {
			return exitUsage
		}
		args = fs.Args()
	}
	if *targetName != "" {
		if msg := runTargetError(*targetName); msg != "" {
			fmt.Fprintf(stderr, "vex: %s\n", msg)
			return exitUsage
		}
	}
	var program []string
	if len(args) > 0 && args[0] != "--" {
		info, err := os.Stat(args[0])
		_, project := os.Stat(modules.ProjectFile)
		if strings.HasSuffix(args[0], ".vx") || err == nil && (info.IsDir() || project != nil) {
			program, args = args[:1], args[1:]
		}
	}
	if len(args) > 0 && args[0] == "--" {
		args = args[1:]
	}
	stop := catchStop()
	defer stop.release()
	// Bench programs run as vex build makes them: os.isDebug is false and
	// stack traces are left out, unless --debug is given.
	bench := modules.BenchPackage(target(program)) != ""
	prog, info, code := loadWith(modules.Options{Release: bench && !*mode.debug}, target(program), stderr)
	if code != exitOK {
		return code
	}
	dir, err := os.MkdirTemp("", "vex-run-")
	if err != nil {
		fmt.Fprintf(stderr, "vex: %v\n", err)
		return exitError
	}
	defer os.RemoveAll(dir)
	exe := cc.Executable(filepath.Join(dir, "main"))
	opts := prog.CCOptions()
	if !mode.apply(&opts, stderr) {
		return exitUsage
	}
	src := generateUnits(prog, info, genOptions(prog, info, !bench || *mode.debug, opts), &opts)
	start := time.Now()
	if err := cc.CompileWith(src, exe, opts); err != nil {
		fmt.Fprintf(stderr, "vex: %v\n", err)
		return exitError
	}
	cc.Tracef("built %s in %d ms", exe, time.Since(start).Milliseconds())
	if code, ok := stop.stopped(); ok {
		return code
	}
	cc.Tracef("running %s", strings.Join(append([]string{exe}, args...), " "))
	return execute(exe, args, stdout, stderr)
}

// Returns why [minOS], the --min-os flag, can't be used for [sys], or ""
// when it can: an OS version for iOS and macOS, an API level for Android.
func minOSError(minOS string, sys cc.Target) string {
	var err error
	switch {
	case minOS == "":
		return ""
	case sys.OS == "android":
		err = cc.ParseAndroidAPI(minOS)
	case sys.Apple():
		err = cc.ParseMinOS(minOS)
	default:
		return fmt.Sprintf("--min-os is for iOS, macOS and Android targets, not %s", sys)
	}
	if err != nil {
		return err.Error()
	}
	return ""
}

// Returns the Android API level the project in [dir] and its packages
// ask for as android-min, or "" when there is no project or none asks.
func projectAndroidMin(dir string) string {
	if dir == "" {
		return ""
	}
	if info, err := os.Stat(filepath.Join(dir, modules.ProjectFile)); err != nil || info.IsDir() {
		return ""
	}
	app, _, err := readAppInfo(dir, versionFlags{}, io.Discard)
	if err != nil || app.AndroidMin == 0 {
		return ""
	}
	return strconv.Itoa(app.AndroidMin)
}

// Returns why `vex run --target [name]` can't run a program, or "" when
// [name] is the host, where it runs as without the flag.
func runTargetError(name string) string {
	t, err := cc.ParseTarget(name)
	switch {
	case err != nil:
		return err.Error()
	case t == cc.Host():
		return ""
	case t.OS == "ios":
		return fmt.Sprintf("vex run can't run a program for %s: an iOS app is built and launched by Xcode; build a static library with vex build --target %s --archive and link it into the app", t, t)
	case t.OS == "android":
		return fmt.Sprintf("vex run can't run a program for %s; build a library an app loads with vex build --target %s --shared, or a program to copy to a device with adb push and run with adb shell", t, t)
	case t.Freestanding():
		return fmt.Sprintf("vex run can't run a program for %s; build it with vex build --target %s and copy it to the board with vex flash", t, t)
	}
	return fmt.Sprintf("vex run runs programs on this computer, not %s; build one with vex build --target %s and copy it there, or use vex deploy", t, t)
}

// Runs the program [exe] with [args] and returns its exit code, reporting
// a crash.
func execute(exe string, args []string, stdout, stderr io.Writer) int {
	return executeWith(exe, args, os.Stdin, stdout, stderr)
}

// Runs the program [exe] like [execute], reading from [stdin], or from no
// input when it is nil.
func executeWith(exe string, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	cmd := exec.Command(exe, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, stderr
	if err := runForwarding(cmd); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			if status, ok := exit.Sys().(syscall.WaitStatus); ok && status.Signaled() {
				switch sig := status.Signal(); sig {
				// A closed pipe, an interrupt or a request to stop ends the
				// program as it would end any other.
				case syscall.SIGPIPE, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP:
				case syscall.SIGKILL:
					fmt.Fprintf(stderr, "vex: the program was killed\n")
				default:
					fmt.Fprintf(stderr, "vex: the program crashed (%v); this is a bug in vex\n", sig)
				}
				return 128 + int(status.Signal())
			}
			if msg := windowsCrash(uint32(exit.ExitCode())); msg != "" {
				fmt.Fprintf(stderr, "vex: the program crashed (%s); this is a bug in vex\n", msg)
			}
			return exit.ExitCode()
		}
		fmt.Fprintf(stderr, "vex: %v\n", err)
		return exitError
	}
	return exitOK
}

// Returns what stopped a Windows program that ended with the exception
// code [code], or "" for an ordinary exit status or an interrupt, which
// ends the program as it would end any other.
func windowsCrash(code uint32) string {
	if runtime.GOOS != "windows" || code < 0xC0000000 {
		return ""
	}
	switch code {
	case 0xC000013A: // STATUS_CONTROL_C_EXIT
		return ""
	case 0xC0000005:
		return "access violation"
	case 0xC00000FD:
		return "stack overflow"
	case 0xC000001D:
		return "illegal instruction"
	case 0xC0000094:
		return "integer division by zero"
	case 0xC0000409:
		return "aborted"
	}
	return fmt.Sprintf("exception 0x%08X", code)
}

// The last line of the C code a debug build keeps, which marks the file
// as one later debug builds may replace.
const keptCMarker = "// Generated by vex build --debug; replaced by each debug build.\n"

// Returns the project folder holding [target] when [target] is a folder
// without a project file inside a project, a module folder whose tests
// `vex test` runs.
func moduleTarget(target string) (string, bool) {
	if info, err := os.Stat(target); err != nil || !info.IsDir() {
		return "", false
	}
	if _, err := os.Stat(filepath.Join(target, modules.ProjectFile)); err == nil {
		return "", false
	}
	dir, err := filepath.Abs(target)
	if err != nil {
		return "", false
	}
	for parent := filepath.Dir(dir); parent != dir; dir, parent = parent, filepath.Dir(parent) {
		if _, err := os.Stat(filepath.Join(parent, modules.ProjectFile)); err == nil {
			return parent, true
		}
	}
	return "", false
}

// Reports whether the folder [dir] holds `.vx` files of [prog] other than
// those of its project folder.
func moduleFolder(dir string, prog *modules.Program) bool {
	for _, s := range prog.Sources {
		if filepath.Ext(s) == ".vx" && same(filepath.Dir(s), dir) && !same(dir, prog.Dir) {
			return true
		}
	}
	return false
}

// Returns why the program can't be written to [out], or "" when it can,
// creating the folders it goes in when they are missing. [sources] are
// the program's own files, which it must not replace.
func prepareOutput(out string, sources []string) string {
	if info, err := os.Stat(out); err == nil && info.IsDir() {
		return fmt.Sprintf("%s is a folder; choose another name with -o", out)
	}
	for _, s := range sources {
		if same(out, s) {
			return fmt.Sprintf("building would replace the source file %s; choose another name with -o", out)
		}
	}
	dir := filepath.Dir(out)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Sprintf("can't write %s: can't create the folder %s", out, dir)
	}
	f, err := os.CreateTemp(dir, ".vex-")
	if err != nil {
		return fmt.Sprintf("can't write %s: the folder %s isn't writable", out, dir)
	}
	f.Close()
	os.Remove(f.Name())
	return ""
}

// Creates the folder [out] names when it ends in a path separator, so
// the output goes inside it like an existing folder.
func makeOutputFolder(out string) error {
	if out == "" || !os.IsPathSeparator(out[len(out)-1]) {
		return nil
	}
	return os.MkdirAll(out, 0o755)
}

// Returns why a debug build can't keep its C code in [path], or "" when
// it can: the file must not be one of the program's [sources], and an
// existing file must have been written by an earlier debug build.
func checkKeptC(path string, sources []string) string {
	for _, s := range sources {
		if same(path, s) {
			return fmt.Sprintf("keeping the C would replace the source file %s; choose another name with -o", path)
		}
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	tail := make([]byte, len(keptCMarker))
	info, err := f.Stat()
	if err != nil || info.Size() < int64(len(tail)) {
		return fmt.Sprintf("keeping the C would replace %s, which an earlier debug build didn't write; choose another name with -o", path)
	}
	if _, err := f.ReadAt(tail, info.Size()-int64(len(tail))); err != nil || string(tail) != keptCMarker {
		return fmt.Sprintf("keeping the C would replace %s, which an earlier debug build didn't write; choose another name with -o", path)
	}
	return ""
}

// Reports whether [a] and [b] name the same existing file.
func same(a, b string) bool {
	x, err1 := os.Stat(a)
	y, err2 := os.Stat(b)
	return err1 == nil && err2 == nil && os.SameFile(x, y)
}

// Returns the options that load the tests at [target], and the folder or
// file to load. A module folder of a project is loaded with its project,
// keeping that module's tests; a file of a project is loaded with the rest
// of the project, so that its tests see the whole module, keeping only its
// own tests.
func testOptions(target string) (modules.Options, string) {
	opts := modules.Options{Tests: true}
	if dir := modules.IntegrationProject(target); dir != "" {
		// A file of integration tests runs alone in its folder's module.
		opts.TestDir = target
		if st, err := os.Stat(target); err == nil && !st.IsDir() {
			opts.TestDir, opts.TestFile = filepath.Dir(target), target
		}
		return opts, dir
	}
	if dir, ok := moduleTarget(target); ok {
		opts.TestDir = target
		return opts, dir
	}
	if st, err := os.Stat(target); err == nil && !st.IsDir() {
		dir := filepath.Dir(target)
		if _, err := os.Stat(filepath.Join(dir, modules.ProjectFile)); err == nil {
			opts.TestFile = target
			return opts, dir
		}
	}
	return opts, target
}

// Loads the program at [target] with its tests, as [testOptions] says.
func loadTests(target string, stderr io.Writer) (*modules.Program, *types.Info, int) {
	opts, project := testOptions(target)
	return loadWith(opts, project, stderr)
}

func runTest(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	fs.SetOutput(stderr)
	filter := fs.String("filter", "", "run only the tests whose names contain this text")
	timeout := fs.Int("timeout", 30, "fail a test that runs longer than this many seconds")
	update := fs.Bool("update-snapshots", false, "set testing.updateSnapshots, so snapshot tests write what they see")
	release := fs.Bool("release", false, "build the tests as vex build builds a program: os.isDebug false, no stack traces")
	archive := fs.Bool("archive", false, "build the tests into a static library whose vex_test_main runs them")
	targetName := fs.String("target", "", "the system to build the tests for: with --archive, any; without, this one or an android-* target, which runs them on a device")
	minOS := fs.String("min-os", "", "the oldest iOS or macOS version the tests run on, or the Android API level")
	serial := fs.String("serial", "", "the Android device to run the tests on when several are connected (default: $ANDROID_SERIAL)")
	out := fs.String("o", "", "the static library to write, with --archive")
	mode := addModeFlags(fs)
	fs.Usage = func() {
		fmt.Fprintln(stderr, "Usage: vex test [file or folder] [-filter text] [-timeout seconds] [--update-snapshots] [--release | --debug] [--opt level] [--sanitize=list] [--target android-arch [--serial serial] [--min-os level]] [--archive [--target os-arch] [--min-os version] [-o output]]")
	}
	var files []string
	for len(args) > 0 {
		if err := fs.Parse(args); err != nil {
			return exitUsage
		}
		if fs.NArg() == 0 {
			break
		}
		files = append(files, fs.Arg(0))
		args = fs.Args()[1:]
	}
	if len(files) > 1 || *timeout <= 0 {
		fs.Usage()
		return exitUsage
	}
	if *release && *mode.debug {
		fmt.Fprintln(stderr, "vex: --release and --debug can't be combined")
		return exitUsage
	}
	sys := cc.Host()
	if *targetName != "" {
		t, err := cc.ParseTarget(*targetName)
		if err != nil {
			fmt.Fprintf(stderr, "vex: %v\n", err)
			return exitUsage
		}
		sys = t
	}
	if msg := testArchiveError(fs, *archive, sys); msg != "" {
		fmt.Fprintf(stderr, "vex: %s\n", msg)
		return exitUsage
	}
	if msg := minOSError(*minOS, sys); msg != "" {
		fmt.Fprintf(stderr, "vex: %s\n", msg)
		return exitUsage
	}
	stop := catchStop()
	defer stop.release()
	opts, project := testOptions(target(files))
	opts.Release, opts.Target = *release, sys
	onDevice := !*archive && sys.OS == "android"
	prog, info, code := loadWith(opts, project, stderr)
	if code != exitOK {
		return code
	}
	ccOpts := prog.CCOptions()
	if !mode.apply(&ccOpts, stderr) {
		return exitUsage
	}
	if *archive {
		ccOpts.Output = cc.Archive
		ccOpts.MinOS = *minOS
		return buildTestArchive(prog, info, ccOpts, project, opts.TestDir, *out, !*release, stdout, stderr)
	}
	ccOpts.MinOS = *minOS
	var device *testDevice
	if onDevice {
		var code int
		if device, code = chooseDevice(*serial, stderr); code != exitOK {
			return code
		}
	}
	dir, err := os.MkdirTemp("", "vex-test-")
	if err != nil {
		fmt.Fprintf(stderr, "vex: %v\n", err)
		return exitError
	}
	defer os.RemoveAll(dir)
	exe := cc.Executable(filepath.Join(dir, "test"))
	src := generateUnits(prog, info, genOptions(prog, info, !*release, ccOpts), &ccOpts)
	if err := cc.CompileWith(src, exe, ccOpts); err != nil {
		fmt.Fprintf(stderr, "vex: %v\n", err)
		return exitError
	}
	if code, ok := stop.stopped(); ok {
		return code
	}
	// The test program reads the filter, the timeout and whether to update
	// snapshots from its arguments, in that order.
	args = []string{*filter, strconv.Itoa(*timeout), "0"}
	if *update {
		args[2] = "1"
	}
	if device != nil {
		return device.run(sys, exe, project, args, stop, stdout, stderr)
	}
	return execute(exe, args, stdout, stderr)
}

// Returns why `vex test` can't take the flags set in [fs] with or
// without --archive, [archive], for the system [sys], or "" when it can.
func testArchiveError(fs *flag.FlagSet, archive bool, sys cc.Target) string {
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	if !archive {
		switch {
		case sys.OS == "android":
			switch {
			case set["o"]:
				return "-o builds a test library; add --archive"
			case set["update-snapshots"]:
				return "--update-snapshots can't write snapshots back from a device; run it on this computer"
			}
			return ""
		case set["serial"]:
			return "--serial chooses the Android device the tests run on, with an android-* target"
		case sys.OS == "ios":
			return fmt.Sprintf("vex test can't run tests for %s: an iOS app is built and launched by Xcode; build them into a static library with vex test --target %s --archive and return vex_test_main(argc, argv) from the host's main", sys, sys)
		case sys != cc.Host() && sys.Freestanding():
			return fmt.Sprintf("vex test runs tests on this computer, not on %s", sys)
		case sys != cc.Host():
			return fmt.Sprintf("vex test runs tests on this computer, not %s; build them into a static library with vex test --target %s --archive and link it into a host there", sys, sys)
		case set["min-os"] || set["o"]:
			return "--min-os and -o build a test library; add --archive"
		}
		return ""
	}
	switch {
	case set["serial"]:
		return "--serial chooses the device the tests run on, which --archive doesn't run them on"
	case sys.Freestanding():
		return fmt.Sprintf("%s has no operating system to load a library; run tests on this computer instead", sys)
	case set["filter"] || set["timeout"] || set["update-snapshots"]:
		return "with --archive, -filter, -timeout and --update-snapshots are arguments of vex_test_main, given when the host runs the tests"
	}
	return ""
}

// Builds the tests of [prog] into a static library and its header, with
// vex_test_main in place of main, and returns the exit code. [project]
// and [testDir] are what vex test was given, and [out] the -o flag, a
// file or a folder; [traces] keeps stack traces.
func buildTestArchive(prog *modules.Program, info *types.Info, opts cc.Options, project, testDir, out string, traces bool, stdout, stderr io.Writer) int {
	name := prog.Name
	if name == "" {
		name = strings.TrimSuffix(strings.TrimSuffix(filepath.Base(project), filepath.Ext(project)), "_test")
	}
	if testDir != "" {
		if rel, err := filepath.Rel(prog.Dir, testDir); err == nil {
			name += "_" + rel
		}
	}
	name = archiveStem(name) + "_test"
	// An output naming a folder puts the library inside it.
	if err := makeOutputFolder(out); err != nil {
		fmt.Fprintf(stderr, "vex: can't create the folder %s\n", out)
		return exitUsage
	}
	named := out != ""
	if info, err := os.Stat(out); named && err == nil && info.IsDir() {
		out, named = filepath.Join(out, name), false
	} else if !named {
		out = name
	}
	out = libraryFile(out, named, opts.Target, cc.Archive)
	sources := append(slices.Clip(prog.Sources), opts.Sources...)
	for _, f := range []string{out, libraryHeader(out)} {
		if msg := prepareOutput(f, sources); msg != "" {
			fmt.Fprintf(stderr, "vex: %s\n", msg)
			return exitUsage
		}
	}
	opts.LogTag = logcatTag(prog.Name, out)
	gen := genOptions(prog, info, traces, opts)
	gen.Library = true
	if err := cc.CompileWith(generateUnits(prog, info, gen, &opts), out, opts); err != nil {
		fmt.Fprintf(stderr, "vex: %v\n", err)
		return exitError
	}
	header := libraryHeader(out)
	if err := os.WriteFile(header, []byte(codegen.TestHeader), 0o644); err != nil {
		fmt.Fprintf(stderr, "vex: %v\n", err)
		return exitError
	}
	fmt.Fprintf(stdout, "Built %s and its header %s\n", out, header)
	fmt.Fprintf(stdout, "Link it with: %s\n", strings.Join(opts.HostLinkArgs(), " "))
	return exitOK
}

// Returns [name] with each run of characters that can't be in a C
// identifier replaced by one underscore, for a library's file name.
func archiveStem(name string) string {
	var b strings.Builder
	under := false
	for _, r := range filepath.ToSlash(name) {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
			under = false
		} else if !under && b.Len() > 0 {
			b.WriteByte('_')
			under = true
		}
	}
	return strings.TrimSuffix(b.String(), "_")
}
