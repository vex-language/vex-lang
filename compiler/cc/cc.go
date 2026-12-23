// Package cc runs the system C compiler on generated code.
package cc

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
)

// Flags passed to every compile. `-fwrapv` makes int overflow wrap around
// instead of being undefined; `-w` hides warnings about generated code.
var flags = []string{"-std=gnu11", "-fwrapv", "-w", "-pthread"}

// Returns [flags], without -w when [Options.Warnings] is set.
func (o Options) baseFlags() []string {
	if !o.Warnings {
		return flags
	}
	return slices.DeleteFunc(slices.Clone(flags), func(f string) bool { return f == "-w" })
}

// The sanitizers `--sanitize` accepts.
var sanitizers = []string{"address", "undefined", "thread"}

// Returns an error unless [level] is a C optimization level `--opt`
// accepts: 0, 1, 2 or 3.
func ParseOpt(level string) error {
	switch level {
	case "0", "1", "2", "3":
		return nil
	}
	return fmt.Errorf("unknown optimization level %q; use 0, 1, 2 or 3", level)
}

// Returns the sanitizers named in [list], such as "address,undefined", or
// an error naming one that isn't known or a pair that can't be combined.
func ParseSanitizers(list string) ([]string, error) {
	var out []string
	for _, s := range strings.Split(list, ",") {
		s = strings.TrimSpace(s)
		if !slices.Contains(sanitizers, s) {
			return nil, fmt.Errorf("unknown sanitizer %q; use %s", s, strings.Join(sanitizers, ", "))
		}
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	if slices.Contains(out, "thread") && slices.Contains(out, "address") {
		return nil, errors.New("the thread sanitizer can't be combined with address")
	}
	return out, nil
}

// Where the C compiler [Find] returns came from.
type Origin int

const (
	// Found on PATH.
	FromPath Origin = iota
	// Named by `$CC`.
	FromEnv
	// The toolchain of the Vex SDK the running vex belongs to.
	FromSDK
)

// Returns where the compiler came from, for messages: "on PATH", "from
// $CC" or "bundled with the SDK".
func (o Origin) String() string {
	switch o {
	case FromEnv:
		return "from $CC"
	case FromSDK:
		return "bundled with the SDK"
	}
	return "on PATH"
}

// A C compiler command, which may include arguments, and where it came
// from.
type Compiler struct {
	Command []string
	Origin  Origin
}

// Returns the path of the running program, replaced in tests.
var executable = os.Executable

// Returns the C compiler command: `$CC` if set (it may include arguments),
// otherwise the clang of the SDK vex belongs to, otherwise clang, cc or
// gcc on PATH.
func Command() ([]string, error) {
	c, err := Find()
	return c.Command, err
}

// Returns the C compiler like [Command], with where it came from.
func Find() (Compiler, error) {
	c, err := find()
	if err == nil {
		Tracef("C compiler %s (%s)", strings.Join(c.Command, " "), c.Origin)
	}
	return c, err
}

func find() (Compiler, error) {
	env := os.Getenv("CC")
	// A path with spaces, such as C:\Program Files\LLVM\bin\clang.exe,
	// names the compiler alone.
	if info, err := os.Stat(env); env != "" && err == nil && !info.IsDir() {
		return Compiler{[]string{env}, FromEnv}, nil
	}
	if fields := strings.Fields(env); len(fields) > 0 {
		return Compiler{fields, FromEnv}, nil
	}
	if exe, err := executable(); err == nil {
		if clang := Bundled(exe); clang != "" {
			return Compiler{[]string{clang}, FromSDK}, nil
		}
	}
	for _, name := range []string{"clang", "cc", "gcc"} {
		if path, err := exec.LookPath(name); err == nil {
			return Compiler{[]string{path}, FromPath}, nil
		}
	}
	if runtime.GOOS == "windows" {
		return Compiler{}, errors.New("no C compiler found; install LLVM-MinGW (winget install MartinStorsjo.LLVM-MinGW.UCRT) or set $CC")
	}
	return Compiler{}, errors.New("no C compiler found; install clang (on macOS: xcode-select --install) or set $CC")
}

// Returns the clang of the SDK that the vex binary at [exe] belongs to,
// `<sdk>/toolchain/bin/clang` for `<sdk>/bin/vex`, or "" when there is
// none. Symbolic links to vex are followed, so a link on PATH still finds
// the SDK.
func Bundled(exe string) string {
	clang := filepath.Join(SDKRoot(exe), "toolchain", "bin", Executable("clang"))
	if info, err := os.Stat(clang); err == nil && !info.IsDir() {
		return clang
	}
	return ""
}

// Returns the sysroot for the Linux target [t] bundled with the SDK that
// the vex binary at [exe] belongs to, `<sdk>/toolchain/sysroots/linux-arm64`
// for linux-arm64, or "" when there is none.
func BundledSysroot(exe string, t Target) string {
	dir := filepath.Join(SDKRoot(exe), "toolchain", "sysroots", t.String())
	if info, err := os.Stat(dir); err == nil && info.IsDir() {
		return dir
	}
	return ""
}

// Returns the SDK folder of the vex binary at [exe], the folder above its
// bin, after following symbolic links.
func SDKRoot(exe string) string {
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	return filepath.Dir(filepath.Dir(exe))
}

// Returns the file name of the program [name]: on Windows it ends in
// .exe, which is added when missing.
func Executable(name string) string { return Host().Executable(name) }

// C code a program brings along: source files and built objects to
// compile and link with it, libraries to link, and extra flags.
type Options struct {
	Sources    []string
	Libs       []string
	Flags      []string
	Frameworks []string

	// The project's sources that stay in the host app across reloads: in
	// a [Reloadable] build they go into [HostArchive] instead of the
	// library, and other builds compile them as [Sources].
	HostSources []string

	// The symbols a shared or reloadable library exports, such as
	// vex_start and the program's `export fn`s. Others are hidden on
	// macOS, iOS and Linux; empty exports every global symbol.
	Exports []string

	// The static library a [Reloadable] build writes the host sources of
	// the project and its packages into.
	HostArchive string

	// The install name of a shared or reloadable library for macOS or
	// iOS, after @rpath/; empty for the output's file name.
	InstallName string

	// C files the standard library brings along, written next to the
	// generated C: `.c` files are compiled with it, `.swift` files are
	// compiled by swiftc and linked with the Swift runtime, and headers can
	// be included by name.
	Files []File

	// C libraries the standard library brings along as source, such as
	// SQLite, each compiled once into an object kept in the build cache.
	Libraries []Library

	// The C code of the packages the program depends on, each source
	// compiled on its own into an object kept in the build cache.
	Packages []Package

	// The C code of modules, kept apart from the fields above so a build
	// can leave out what the program's code doesn't call. A build marks
	// those it leaves out, so [Options.HostLinkArgs] leaves out their
	// libraries afterwards.
	Natives []*Native

	// Set to build in all of [Natives], as the build does again when
	// leaving some out made linking fail.
	keepNatives bool

	// Linker arguments the standard library needs, such as -lcrypto.
	LinkArgs []string

	// Set for a debug build: without optimizations and with debug
	// information. Otherwise the program is optimized with -O3.
	Debug bool

	// The C optimization level, "0" to "3", in place of the one [Debug]
	// chooses; empty for that one.
	Opt string

	// Set when the program's `os.isDebug` is true: the generated C, the
	// project's C and the C of its packages are compiled with VEX_DEBUG
	// defined to 1.
	VexDebug bool

	// The sanitizers to build in, such as address and undefined.
	Sanitize []string

	// Set to keep the C compiler's warnings for the generated C, which
	// are otherwise turned off with -w, so [Flags] such as -Wall -Werror
	// take effect.
	Warnings bool

	// Whether the C compiler is GCC, which spells some sanitizer flags
	// differently from clang; set by [CompileWith].
	gcc bool

	// Where to keep the generated C, so a debugger can show it; empty to
	// write it to a temporary file.
	KeepC string

	// The system to build for; the zero value means the host.
	Target Target

	// The logcat tag of an Android library's output, normally the
	// package name; empty for "vex".
	LogTag string

	// Whether an Android library leaves its standard output and error
	// alone instead of sending them to logcat, as a release build of an
	// app does unless the app keeps its logs.
	NoLogcat bool

	// The oldest OS version an Apple target's program runs on, such as
	// 18.0; empty for [DefaultIOSMinOS] on iOS and clang's default on
	// macOS.
	MinOS string

	// The folder with the C library of a Linux target, or the builtins of
	// a microcontroller, used instead of the one its environment variable
	// names.
	Sysroot string

	// The bytes of heap of a microcontroller build, or 0 for
	// [DefaultHeap].
	Heap int

	// The standard library modules of the program that only work on a
	// microcontroller, such as `mmio`.
	MCUModules []string

	// What the build writes: a program, or a library for a host app.
	Output Output

	// The program's C split into translation units. A debug build for
	// macOS or iOS compiles them on their own in place of the C it is
	// given, reusing the objects of unchanged units from the build cache;
	// other builds compile the C they are given as one unit.
	Split *Units

	// When set, receives how many translation units a build that uses
	// [Split] compiled and reused.
	Stats *UnitStats
}

// What a build writes.
type Output int

const (
	// An executable program.
	Program Output = iota
	// A static library, such as libapp.a, holding one object.
	Archive
	// A shared library, such as libapp.dylib, libapp.so or app.dll.
	Shared
	// A shared library for macOS or iOS that a running host app can
	// replace, with the host sources in a static library of their own.
	Reloadable
)

// Returns the linker arguments a host needs when it links the static
// library built with [opts]: the libraries and frameworks the program
// uses, which an archive can't hold.
func (o Options) HostLinkArgs() []string {
	o = o.Merged()
	var out []string
	for _, l := range o.Libs {
		out = append(out, "-l"+l)
	}
	for _, f := range o.Frameworks {
		out = append(out, "-framework", f)
	}
	out = append(out, o.objcLinkArgs()...)
	out = append(out, o.LinkArgs...)
	if o.target().OS == "android" {
		// The host's linker doesn't know the folder of OpenSSL's libraries.
		if dir := AndroidOpenSSL(o.target(), o.Sysroot); dir != "" {
			for i, a := range out {
				if a == "-lssl" || a == "-lcrypto" {
					out[i] = filepath.Join(dir, "usr", "lib", "lib"+a[2:]+".a")
				}
			}
		}
	}
	out = append(out, "-lm")
	switch o.target().OS {
	case "windows":
		out = append(out, "-lbcrypt")
	case "android":
		out = append(out, "-llog", "-ldl")
	case "linux":
		// dlopen, with which vex_start looks for another runtime; part of
		// the C library itself since glibc 2.34.
		out = append(out, "-ldl")
	}
	return out
}

// Returns the linker arguments that Objective-C sources of an Apple
// program need: Foundation, whose classes literals such as `@[@1]` make,
// and the Objective-C runtime. Xcode adds them to an app on its own, but a
// shared library or program links them itself.
func (o Options) objcLinkArgs() []string {
	if !o.target().Apple() || !o.hasObjC() {
		return nil
	}
	var out []string
	if !slices.Contains(o.Frameworks, "Foundation") {
		out = append(out, "-framework", "Foundation")
	}
	if !slices.Contains(o.Libs, "objc") {
		out = append(out, "-lobjc")
	}
	return out
}

// Reports whether the program or one of its packages has an Objective-C
// source.
func (o Options) hasObjC() bool {
	isObjC := func(s string) bool { return filepath.Ext(s) == ".m" }
	if slices.ContainsFunc(o.Sources, isObjC) || slices.ContainsFunc(o.HostSources, isObjC) {
		return true
	}
	for _, p := range o.Packages {
		if slices.ContainsFunc(p.Sources, isObjC) || slices.ContainsFunc(p.Host, isObjC) {
			return true
		}
	}
	return false
}

// Returns [o] with the host sources of the project and its packages
// among their other sources, as builds other than [Reloadable] compile
// them.
func (o Options) withHostSources() Options {
	if len(o.HostSources) > 0 {
		o.Sources = slices.Concat(o.Sources, o.HostSources)
		o.HostSources = nil
	}
	pkgs := slices.Clone(o.Packages)
	for i, p := range pkgs {
		if len(p.Host) > 0 {
			pkgs[i].Sources = slices.Concat(p.Sources, p.Host)
			pkgs[i].Host = nil
		}
	}
	o.Packages = pkgs
	return o
}

// Returns the system [o] builds for.
func (o Options) target() Target {
	if o.Target == (Target{}) {
		return Host()
	}
	return o.Target
}

// A C file kept in memory, such as a source file of the standard library.
type File struct {
	Name string
	Text []byte
}

// Returns the flags that set how the program is optimized and checked,
// and the macros it is compiled with.
// Debug information leaves out columns, which count in the generated C
// while its lines point at the Vex source.
func (o Options) modeFlags() []string {
	out := []string{"-O3"}
	if o.Debug {
		out = []string{"-O0", "-g", "-gno-column-info"}
	}
	if o.Opt != "" {
		out[0] = "-O" + o.Opt
	}
	if len(o.Sanitize) > 0 {
		out = append(out, "-fsanitize="+strings.Join(o.Sanitize, ","), "-fno-sanitize-recover=all", "-fno-omit-frame-pointer")
		if slices.Contains(o.Sanitize, "address") {
			// Locals stay on the thread's stack, where the collector looks
			// for pointers, rather than on fake stacks. The runtime's
			// __asan_default_options turns them off in programs, but a host
			// that loads a library doesn't read the library's.
			if o.gcc {
				out = append(out, "--param=asan-use-after-return=0")
			} else {
				out = append(out, "-fsanitize-address-use-after-return=never")
			}
		}
		if !o.Debug {
			out = append(out, "-g", "-gno-column-info")
		}
	}
	return append(out, o.defines()...)
}

// Returns the macros every C file of the program is compiled with.
func (o Options) defines() []string {
	var out []string
	if o.VexDebug {
		out = append(out, "-DVEX_DEBUG=1")
	}
	if tag := o.logcatTag(); tag != "" {
		out = append(out, "-DVX_LOGCAT_TAG="+strconv.QuoteToASCII(tag))
	}
	return out
}

// Returns the logcat tag that the stdout and stderr of an Android library
// built with [o] go to, or "" when they stay as they are: in a program,
// which `adb shell` runs with a terminal, with [Options.NoLogcat], and
// outside Android.
func (o Options) logcatTag() string {
	if o.target().OS != "android" || o.Output == Program || o.NoLogcat {
		return ""
	}
	if o.LogTag == "" {
		return "vex"
	}
	return o.LogTag
}

// Compiles the C source [src] into the executable [out]. Flags in
// `$VEX_CFLAGS` are added after the default ones, so they can override them.
func Compile(src, out string) error { return CompileWith(src, out, Options{}) }

// Like [Compile], also building in the C code of [opts].
func CompileWith(src, out string, opts Options) error {
	compiler, err := Find()
	if err != nil {
		return err
	}
	command := compiler.Command
	if len(opts.Sanitize) > 0 {
		opts.gcc = !isClang(command)
	}
	defer holdBuildCache()()
	target := opts.target()
	orig := opts
	if opts.Output != Reloadable {
		opts = opts.withHostSources()
	} else if !target.Apple() {
		return fmt.Errorf("a reloadable library is for macOS and iOS, not %s", target)
	}
	if target.Freestanding() {
		if opts.Output != Program {
			return fmt.Errorf("%s has no operating system to load a library; build a program instead", target)
		}
		return compileMCU(command, src, out, opts.Merged())
	}
	if len(opts.MCUModules) > 0 {
		return fmt.Errorf("%s can only be used on a microcontroller, with no operating system; build with --target rp2040, or --target mps2-an385 for QEMU, instead of for %s", mcuModuleNames(opts.MCUModules), target)
	}
	if target.OS == "ios" && opts.Output == Program {
		return fmt.Errorf("an iOS app is built and launched by Xcode, so vex can't build a program for %s; build a static library with --archive and link it into the app", target)
	}
	if target.OS == "android" {
		// The NDK's clang knows Android's headers and libraries; another
		// clang would need them named.
		clang, err := androidCompiler(target)
		if err != nil {
			return err
		}
		command = []string{clang}
	}
	cross, err := crossFor(command, target, opts.Sysroot, opts.MinOS)
	if err != nil {
		return err
	}
	if len(opts.Sanitize) > 0 && (cross.front != nil || compiler.Origin == FromSDK && runtime.GOOS == "linux") {
		return errors.New("sanitizers can't be built into static programs or programs for another system; install clang and set CC=clang to use them")
	}
	switch opts.Output {
	case Archive:
		if len(opts.Sanitize) > 0 {
			return errors.New("sanitizers can't be built into a static library; build a shared one with --shared")
		}
		// The C is linked into one relocatable object, which the host's
		// linker finishes, so the libraries are left to it.
		cross = crossArgs{front: append(compileOnly(cross.front), linkerChoice(cross.front)...), sysroot: cross.sysroot}
	case Shared, Reloadable:
		if slices.Contains(cross.front, "-static") {
			return fmt.Errorf("a shared library for %s has to be built on that system; build a static one with --archive", target)
		}
	}
	if opts.Output != Program {
		// Hosts may link the library into a shared object, such as an
		// Android app's JNI library.
		cross.front = append(slices.Clip(cross.front), "-fPIC")
	}
	dir, err := os.MkdirTemp("", "vex-build-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	cfile := filepath.Join(dir, "main.c")
	if opts.KeepC != "" {
		cfile = opts.KeepC
	}
	if err := os.WriteFile(cfile, []byte(src), 0o644); err != nil {
		return err
	}
	args := append(command[1:len(command):len(command)], opts.baseFlags()...)
	args = append(args, cross.front...)
	if target.OS == "windows" {
		// The runtime uses Win32 threads, so programs don't need the
		// pthreads DLL. The main thread gets 8 MB of stack, as on macOS
		// and Linux.
		args = slices.DeleteFunc(args, func(f string) bool { return f == "-pthread" })
		args = append(args, "-Wl,--stack,8388608")
	}
	args = append(args, opts.modeFlags()...)
	args = append(args, strings.Fields(os.Getenv("VEX_CFLAGS"))...)
	args = append(args, opts.Flags...)
	final := out
	// MinGW's linker can't link objects into one, so a static library for
	// Windows holds the object of each of [inputs] instead.
	members := opts.Output == Archive && target.OS == "windows"
	var inputs []string
	switch opts.Output {
	case Archive:
		if !members {
			out = filepath.Join(dir, strings.TrimSuffix(filepath.Base(final), filepath.Ext(final))+".o")
			args = append(args, "-r")
		}
	case Shared, Reloadable:
		args = append(args, "-shared")
		switch target.OS {
		case "macos", "ios":
			name := opts.InstallName
			if name == "" {
				name = filepath.Base(out)
			}
			args = append(args, "-Wl,-install_name,@rpath/"+name)
		case "linux", "android":
			args = append(args, "-Wl,-soname,"+filepath.Base(out))
		case "windows":
			args = append(args, "-Wl,--out-implib,"+out+".a")
		}
		exports, err := exportArgs(target, opts.Exports, dir)
		if err != nil {
			return err
		}
		args = append(args, exports...)
	}
	files := opts.allFiles()
	for _, f := range files {
		if err := os.WriteFile(filepath.Join(dir, f.Name), f.Text, 0o644); err != nil {
			return err
		}
	}
	if opts.incremental(target) {
		// Data without a starting value gets a definition of its own, not
		// a common symbol, so it stays hidden like the rest.
		compile := slices.Concat(opts.baseFlags(), []string{"-fno-common"}, compileOnly(cross.front), opts.modeFlags(), strings.Fields(os.Getenv("VEX_CFLAGS")), opts.Flags)
		include := ""
		if len(files) > 0 {
			include = dir
		}
		unitOpts := opts
		unitOpts.Files = files
		objs, err := compileUnits(command, compiler.Origin, target, compile, unitOpts, dir, include)
		if err != nil {
			return err
		}
		if opts.keepNatives {
			opts = opts.Merged()
		} else {
			opts = opts.chooseNatives(target, objs)
		}
		args = append(args, "-o", out)
		args = append(args, objs...)
		if opts.Output != Archive {
			// A function no code calls is left out, as it is when the
			// program is one unit, so it may name a C function this
			// target lacks.
			args = append(args, "-Wl,-dead_strip")
		}
	} else {
		input := cfile
		if opts.probesNatives(target) {
			// The generated C is compiled first, so the symbols it calls
			// tell which modules' C to build in.
			obj := filepath.Join(dir, "main.o")
			probe := slices.Concat(command[1:], opts.baseFlags(), compileOnly(cross.front), opts.modeFlags(), strings.Fields(os.Getenv("VEX_CFLAGS")), opts.Flags)
			if target.OS == "windows" {
				probe = slices.DeleteFunc(probe, func(f string) bool { return f == "-pthread" })
			}
			if len(files) > 0 {
				probe = append(probe, "-I", dir)
			}
			probe = append(probe, "-c", "-o", obj, cfile)
			if err := traced(command[0], probe...).Run(); err == nil {
				input = obj
				opts = opts.chooseNatives(target, []string{obj})
			}
		}
		// A failed compile leaves the C compiler to report it below.
		opts = opts.Merged()
		args = append(args, "-o", out, input)
		inputs = append(inputs, input)
	}
	if target.OS == "android" {
		for _, n := range orig.Natives {
			if (n.Name == "vex:crypto" || n.Name == "vex:net") && !n.Dropped {
				if err := androidOpenSSLError(target, opts.Sysroot, n.Name); err != nil {
					return err
				}
			}
		}
	}
	if len(files) > 0 {
		args = append(args, "-I", dir)
	}
	for _, f := range opts.Files {
		path := filepath.Join(dir, f.Name)
		switch filepath.Ext(f.Name) {
		case ".c":
			args = append(args, path)
			inputs = append(inputs, path)
		case ".swift":
			obj, err := compileSwift(path, target, opts.MinOS)
			if err != nil {
				return err
			}
			args = append(args, obj)
			if sdk, err := sdkPath(target); err == nil {
				args = append(args, "-L", filepath.Join(sdk, "usr", "lib", "swift"))
			}
		}
	}
	for _, lib := range opts.Libraries {
		obj, err := libraryObject(command, compiler.Origin, target, cross, lib, dir)
		if err != nil {
			return err
		}
		args = append(args, obj)
		inputs = append(inputs, obj)
	}
	var archives []string
	if len(opts.Packages) > 0 {
		// A copy, since deleting -pthread below would change [flags].
		base := slices.Concat(flags, compileOnly(cross.front))
		if target.OS == "windows" {
			base = slices.DeleteFunc(base, func(f string) bool { return f == "-pthread" })
		}
		base = append(base, opts.modeFlags()...)
		base = append(base, strings.Fields(os.Getenv("VEX_CFLAGS"))...)
		cache := buildCache()
		if cache == "" {
			cache = dir
		}
		var objs []string
		objs, archives, err = packageObjects(command, compiler.Origin, target, base, opts.Packages, cache)
		if err != nil {
			return err
		}
		args = append(args, objs...)
		inputs = append(inputs, objs...)
		if opts.Output == Reloadable {
			// The host sources stay in the app, which the library finds
			// them in when it is loaded.
			hostObjs, hostArchives, err := packageObjects(command, compiler.Origin, target, base, hostPackages(opts.Packages), cache)
			if err != nil {
				return err
			}
			undefined, err := buildHostArchive(command, target, cross, opts, slices.Concat(hostObjs, hostArchives), dir)
			if err != nil {
				return err
			}
			args = append(args, undefined...)
		}
	} else if opts.Output == Reloadable {
		undefined, err := buildHostArchive(command, target, cross, opts, nil, dir)
		if err != nil {
			return err
		}
		args = append(args, undefined...)
	}
	for _, s := range opts.Sources {
		if filepath.Ext(s) == ".m" {
			// Objective-C, with automatic reference counting.
			args = append(args, "-x", "objective-c", "-fobjc-arc", s, "-x", "none")
			continue
		}
		args = append(args, s)
	}
	inputs = append(inputs, opts.Sources...)
	// After the program's own sources, which may use them.
	args = append(args, archives...)
	inputs = append(inputs, archives...)
	for _, l := range opts.Libs {
		args = append(args, "-l"+l)
	}
	if len(opts.Frameworks) > 0 && !target.Apple() {
		return fmt.Errorf("frameworks in package.toml (%s) can only be linked on macOS and iOS", strings.Join(opts.Frameworks, ", "))
	}
	for _, f := range opts.Frameworks {
		args = append(args, "-framework", f)
	}
	args = append(args, opts.objcLinkArgs()...)
	args = append(args, opts.LinkArgs...)
	args = append(args, "-lm")
	if target.OS == "windows" {
		// BCryptGenRandom, for random seeds.
		args = append(args, "-lbcrypt")
	}
	if (opts.Output == Shared || opts.Output == Reloadable) && (target.OS == "linux" || target.OS == "android") {
		// dlopen, with which vex_start looks for another runtime.
		args = append(args, "-ldl")
	}
	args = append(args, cross.back...)
	if target.OS == "android" && !opts.Debug && len(opts.Sanitize) == 0 && opts.Output != Archive {
		// A debug build keeps its symbols for debuggers and stack traces.
		args = append(args, "-s")
	}
	if opts.Output == Archive {
		args = withoutLibraries(args, len(command)-1)
	}
	var output bytes.Buffer
	var objects []string
	if members {
		compile := slices.Concat(command[1:], flags, compileOnly(cross.front), opts.modeFlags(), strings.Fields(os.Getenv("VEX_CFLAGS")), opts.Flags)
		compile = slices.DeleteFunc(compile, func(f string) bool { return f == "-pthread" })
		if len(files) > 0 {
			compile = append(compile, "-I", dir)
		}
		objects, err = memberObjects(command[0], compile, inputs, dir, &output)
	} else {
		objects = []string{out}
		cmd := traced(command[0], args...)
		cmd.Stdout, cmd.Stderr = &output, &output
		err = cmd.Run()
	}
	if err != nil {
		if opts.Output != Archive && slices.ContainsFunc(orig.Natives, func(n *Native) bool { return n.Dropped }) {
			for _, n := range orig.Natives {
				n.Dropped = false
			}
			orig.keepNatives = true
			return CompileWith(src, final, orig)
		}
		var exit *exec.ExitError
		if errors.As(err, &exit) && cross.front != nil {
			if msg := crossFailure(target, cross, output.String()); msg != "" {
				return fmt.Errorf("%s\n%s", msg, strings.TrimSpace(output.String()))
			}
		}
		if errors.As(err, &exit) && slices.Contains(opts.LinkArgs, "-lssl") && missingLibssl(output.String()) {
			return fmt.Errorf("vex:net needs the libssl library of OpenSSL 3; install it, such as with apt install libssl-dev or dnf install openssl-devel\n%s", strings.TrimSpace(output.String()))
		}
		if errors.As(err, &exit) && slices.Contains(opts.LinkArgs, "-lcrypto") && missingLibcrypto(output.String()) {
			return fmt.Errorf("vex:crypto needs the libcrypto library of OpenSSL 3; install it, such as with apt install libssl-dev or dnf install openssl-devel\n%s", strings.TrimSpace(output.String()))
		}
		if errors.As(err, &exit) && len(opts.Sources)+len(opts.Packages)+len(opts.Libs)+len(opts.Flags)+len(opts.Frameworks) > 0 {
			return fmt.Errorf("the C compiler (%s) failed; check the C code and the [c] section of package.toml\n%s", command[0], strings.TrimSpace(output.String()))
		}
		if errors.As(err, &exit) && (strings.Contains(output.String(), "Undefined symbols") || strings.Contains(output.String(), "undefined reference") || strings.Contains(output.String(), "undefined symbol")) {
			return fmt.Errorf("linking failed: a C function named by an extern isn't defined; add its source or library to the [c] section of package.toml\n%s", strings.TrimSpace(output.String()))
		}
		if errors.As(err, &exit) {
			return fmt.Errorf("the C compiler (%s) failed on generated code; this is a bug in vex\n%s", command[0], strings.TrimSpace(output.String()))
		}
		return fmt.Errorf("running the C compiler (%s): %w", command[0], err)
	}
	if opts.Output == Archive {
		return archive(command[0], target, final, objects...)
	}
	return nil
}

// Returns the objects and libraries of [inputs], compiling each source
// file among them with [compiler] and [args] into [dir] and writing the
// compiler's messages to [output].
func memberObjects(compiler string, args, inputs []string, dir string, output io.Writer) ([]string, error) {
	out := make([]string, len(inputs))
	for i, in := range inputs {
		switch filepath.Ext(in) {
		case ".o", ".obj", ".a", ".lib":
			out[i] = in
			continue
		}
		stem := strings.TrimSuffix(filepath.Base(in), filepath.Ext(in))
		// Numbered, since sources in different folders may share a name.
		out[i] = filepath.Join(dir, fmt.Sprintf("%s-%d.o", stem, i))
		cmd := traced(compiler, slices.Concat(args, []string{"-c", "-o", out[i], in})...)
		cmd.Stdout, cmd.Stderr = output, output
		if err := cmd.Run(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Reports whether a build of [o] for [target] that compiles the program
// as one unit compiles it on its own first, to leave out the C of the
// modules it doesn't call. A debug build for macOS or iOS doesn't, since
// the linker leaves its debug information in the object files and the C
// compiler only writes a dSYM when it compiles the program itself.
func (o Options) probesNatives(target Target) bool {
	if len(o.Natives) == 0 || o.keepNatives {
		return false
	}
	return !target.Apple() || o.Output == Archive || !o.Debug && len(o.Sanitize) == 0
}

// Returns the arguments of [front] that choose the linker.
func linkerChoice(front []string) []string {
	var out []string
	for _, a := range front {
		if strings.HasPrefix(a, "-fuse-ld=") {
			out = append(out, a)
		}
	}
	return out
}

// Returns [args] without the libraries and frameworks to link, which a
// static library leaves to its host. The first [keep] arguments are the
// compiler's own and stay.
func withoutLibraries(args []string, keep int) []string {
	out := slices.Clone(args[:keep])
	for i := keep; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-framework" && i+1 < len(args):
			i++
		case strings.HasPrefix(a, "-l") && a != "-lto":
		default:
			out = append(out, a)
		}
	}
	return out
}

// Writes the static library [out] holding [objects], and the members of
// those that are libraries themselves, with the archiver of the C compiler
// [compiler], or llvm-ar or ar on PATH.
func archive(compiler string, target Target, out string, objects ...string) error {
	tools := []string{"llvm-ar"}
	if target.OS == Host().OS || target.Apple() && Host().OS == "macos" {
		tools = append(tools, "ar")
	}
	var ar string
	for _, name := range tools {
		next := filepath.Join(filepath.Dir(compiler), Executable(name))
		if info, err := os.Stat(next); err == nil && !info.IsDir() && filepath.IsAbs(compiler) {
			ar = next
			break
		}
		if path, err := exec.LookPath(name); err == nil {
			ar = path
			break
		}
	}
	if ar == "" {
		return fmt.Errorf("building a static library for %s needs llvm-ar; install LLVM, such as with brew install llvm or apt install llvm", target)
	}
	os.Remove(out)
	mode := "rcs"
	if slices.ContainsFunc(objects, func(o string) bool { return filepath.Ext(o) == ".a" || filepath.Ext(o) == ".lib" }) {
		// Only llvm-ar, which Windows needs, takes a library's members.
		mode = "qcsL"
	}
	cmd := traced(ar, append([]string{mode, out}, objects...)...)
	// Apple's ar records no timestamps then, so equal code gives an equal
	// library; llvm-ar records none anyway.
	cmd.Env = append(os.Environ(), "ZERO_AR_DATE=1")
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%s failed writing %s\n%s", filepath.Base(ar), out, strings.TrimSpace(string(output)))
	}
	return nil
}

// Reports whether the C compiler's [output] says OpenSSL's headers or
// library are missing.
func missingLibcrypto(output string) bool {
	return strings.Contains(output, "openssl/") && strings.Contains(output, "No such file") ||
		strings.Contains(output, "-lcrypto") || strings.Contains(output, "library 'crypto' not found")
}

// Reports whether the C compiler's [output] says OpenSSL's libssl or its
// headers are missing.
func missingLibssl(output string) bool {
	return strings.Contains(output, "openssl/ssl.h") || strings.Contains(output, "-lssl") || strings.Contains(output, "library 'ssl' not found")
}

// Returns what to tell about a build for [target] whose C compiler
// printed [output], or "" when it failed for reasons any build can have.
func crossFailure(target Target, cross crossArgs, output string) string {
	switch {
	case strings.Contains(output, "unrecognized command-line option") || strings.Contains(output, "unrecognized command line option"):
		return fmt.Sprintf("building for %s needs clang; install it and set CC=clang", target)
	case strings.Contains(output, "invalid linker name"):
		return fmt.Sprintf("building for %s needs the lld linker; install it, such as with brew install lld or apt install lld", target)
	case target.OS == "windows" && strings.Contains(output, "file not found"):
		return fmt.Sprintf("building for %s on another system needs the clang of LLVM-MinGW; set CC to it", target)
	case cross.sysroot != "" && strings.Contains(output, "-lssl"):
		return fmt.Sprintf("vex:net needs OpenSSL 3's static libssl for %s in the sysroot %s", target, cross.sysroot)
	case cross.sysroot != "" && (strings.Contains(output, "openssl/") && strings.Contains(output, "not found") || strings.Contains(output, "-lcrypto")):
		return fmt.Sprintf("vex:crypto needs OpenSSL 3's headers and static libcrypto for %s in the sysroot %s", target, cross.sysroot)
	}
	return ""
}

// Compiles the Swift file at [path] into an object file next to it, whose
// path it returns. The object names the Swift libraries it needs, so the
// linker adds them. For a Mac other than the host, [target] picks the
// processor; for iOS, the device or simulator SDK. [minOS] is the
// deployment target, or empty for the default.
func compileSwift(path string, target Target, minOS string) (string, error) {
	swiftc, err := exec.LookPath("swiftc")
	if err != nil {
		return "", errors.New("vex:crypto uses CryptoKit, which needs swiftc from the Xcode Command Line Tools; install them with xcode-select --install")
	}
	obj := strings.TrimSuffix(path, ".swift") + ".o"
	name := strings.TrimSuffix(filepath.Base(path), ".swift")
	args := []string{"-parse-as-library", "-emit-object", "-O", "-module-name", "vx_" + name, "-o", obj, path}
	switch {
	case target.OS == "ios":
		sdk, err := sdkPath(target)
		if err != nil {
			return "", err
		}
		if minOS == "" {
			minOS = DefaultIOSMinOS
		}
		args = append(args, "-target", target.appleTriple(minOS), "-sdk", sdk)
	case target.Arch != Host().Arch || minOS != "":
		triple, err := swiftTriple(swiftc)
		if err != nil {
			return "", err
		}
		_, rest, _ := strings.Cut(triple, "-")
		if minOS != "" {
			rest = "apple-macosx" + minOS
		}
		args = append(args, "-target", target.cpu()+"-"+rest)
	}
	cmd := traced(swiftc, args...)
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("swiftc failed on %s; this is a bug in vex\n%s", filepath.Base(path), strings.TrimSpace(string(out)))
	}
	return obj, nil
}

// Returns the target triple [swiftc] builds for by default, such as
// arm64-apple-macosx26.0.
func swiftTriple(swiftc string) (string, error) {
	out, err := traced(swiftc, "-print-target-info").Output()
	if err != nil {
		return "", fmt.Errorf("running swiftc: %w", err)
	}
	var info struct {
		Target struct{ Triple string }
	}
	if err := json.Unmarshal(out, &info); err != nil || info.Target.Triple == "" {
		return "", errors.New("swiftc didn't print its target")
	}
	return info.Target.Triple, nil
}

// An error saying that a standard module the program imports can't be
// built for its target yet.
type UnavailableError struct {
	Module string
	Target Target
	// Why the module can't be built, such as a missing system library.
	Reason string
}

func (e *UnavailableError) Error() string {
	return fmt.Sprintf("%s isn't available for %s yet: %s", e.Module, e.Target, e.Reason)
}
