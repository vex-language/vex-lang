package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/vex-language/vex-lang/compiler/cc"
	"github.com/vex-language/vex-lang/compiler/codegen"
	"github.com/vex-language/vex-lang/compiler/modules"

	"github.com/vex-language/vex-lang/compiler/panics"
)

// The slices an xcframework has unless --target narrows them: iPhones and
// iPads, the iOS Simulator and the Mac, each simulator and Mac slice for
// both processors.
var xcframeworkTargets = []string{"ios-arm64", "ios-sim-arm64", "ios-sim-x64", "macos-arm64", "macos-x64"}

// The oldest macOS an xcframework's Mac slices run on unless --min-os
// names another: macOS 13, the oldest Apple still updated when Xcode 26
// shipped, rather than clang's default, the Mac that builds it.
const xcframeworkMacMinOS = "13.0"

// Returns the iOS and macOS deployment targets of an xcframework from the
// --min-os flag [flag]: a plain version such as 17.0 for the iOS slices,
// or ios= and macos= entries, such as ios=16.0,macos=13.0. An unset
// target is "".
func xcframeworkMinOS(flag string) (ios, macos string, err error) {
	if flag == "" {
		return "", "", nil
	}
	if !strings.Contains(flag, "=") {
		return flag, "", cc.ParseMinOS(flag)
	}
	for _, part := range strings.Split(flag, ",") {
		key, val, _ := strings.Cut(strings.TrimSpace(part), "=")
		var dst *string
		switch key {
		case "ios":
			dst = &ios
		case "macos":
			dst = &macos
		default:
			return "", "", fmt.Errorf("--min-os with --xcframework takes a version for the iOS slices, such as 17.0, or ios= and macos= entries, such as ios=16.0,macos=13.0, not %q", part)
		}
		if *dst != "" {
			return "", "", fmt.Errorf("--min-os gives %s twice", key)
		}
		if err := cc.ParseMinOS(val); err != nil {
			return "", "", err
		}
		*dst = val
	}
	return ios, macos, nil
}

// The settings of an xcframework build.
type xcframeworkBuild struct {
	// The program's source file or project folder.
	path string

	// The --target flag: a comma-separated list of Apple targets, or "".
	targets string

	// Where to write it, from -o, or "".
	out string

	// cc.Archive or cc.Shared.
	output cc.Output

	minOS  string
	traces bool
	mode   modeFlags
}

// Returns the targets of the comma-separated list [list], or the default
// ones when it is empty, sorted into the platforms an xcframework has.
func xcframeworkPlatforms(list string) ([][]cc.Target, error) {
	names := xcframeworkTargets
	if list != "" {
		names = strings.Split(list, ",")
	}
	var device, sim, mac []cc.Target
	seen := map[cc.Target]bool{}
	for _, n := range names {
		t, err := cc.ParseTarget(strings.TrimSpace(n))
		if err != nil {
			return nil, err
		}
		if !t.Apple() {
			return nil, fmt.Errorf("an xcframework holds iOS and macOS libraries, not one for %s; use %s", t, strings.Join(xcframeworkTargets, ", "))
		}
		if seen[t] {
			continue
		}
		seen[t] = true
		switch {
		case t.OS == "macos":
			mac = append(mac, t)
		case t.Simulator:
			sim = append(sim, t)
		default:
			device = append(device, t)
		}
	}
	var out [][]cc.Target
	for _, p := range [][]cc.Target{device, sim, mac} {
		if len(p) > 0 {
			out = append(out, p)
		}
	}
	return out, nil
}

// Returns the path of the xcframework at [out], from -o, or named after
// the program [name] in the current folder.
func xcframeworkFile(out, name string) string {
	if out == "" {
		return name + ".xcframework"
	}
	if strings.HasSuffix(out, string(filepath.Separator)) || strings.HasSuffix(out, "/") {
		return filepath.Join(out, name+".xcframework")
	}
	if filepath.Ext(out) != ".xcframework" {
		out += ".xcframework"
	}
	return out
}

// Builds the library of [b] for every slice and joins them with xcodebuild
// into one xcframework with the header and a module map. Returns the exit
// code.
func runXCFramework(b xcframeworkBuild, stdout, stderr io.Writer) int {
	if runtime.GOOS != "darwin" {
		fmt.Fprintln(stderr, "vex: --xcframework needs a Mac with Xcode")
		return exitUsage
	}
	platforms, err := xcframeworkPlatforms(b.targets)
	if err != nil {
		fmt.Fprintf(stderr, "vex: %v\n", err)
		return exitUsage
	}
	iosMin, macMin, err := xcframeworkMinOS(b.minOS)
	if err != nil {
		fmt.Fprintf(stderr, "vex: %v\n", err)
		return exitUsage
	}
	hasIOS := slices.ContainsFunc(platforms, func(p []cc.Target) bool { return p[0].OS == "ios" })
	if iosMin != "" && !hasIOS {
		fmt.Fprintf(stderr, "vex: the xcframework has no iOS slice for --min-os %s; give the Mac's as --min-os macos=%s\n", iosMin, iosMin)
		return exitUsage
	}
	if macMin == "" {
		macMin = xcframeworkMacMinOS
	}
	if _, err := exec.LookPath("xcodebuild"); err != nil {
		fmt.Fprintln(stderr, "vex: --xcframework joins the libraries with xcodebuild, which comes with Xcode; install Xcode from the App Store")
		return exitError
	}
	tmp, err := os.MkdirTemp("", "vex-xcframework-")
	if err != nil {
		fmt.Fprintf(stderr, "vex: %v\n", err)
		return exitError
	}
	defer os.RemoveAll(tmp)

	type slice struct {
		target cc.Target
		src    string
		lib    string
		opts   cc.Options
	}
	var name, header, headerFrom string
	var groups [][]*slice
	var links []string
	for _, p := range platforms {
		var group []*slice
		for _, t := range p {
			prog, info, code := loadWith(modules.Options{Target: t, Release: !*b.mode.debug}, b.path, stderr)
			if code != exitOK {
				return code
			}
			if name == "" {
				name = prog.Name
				if name == "" {
					name = strings.TrimSuffix(filepath.Base(b.path), filepath.Ext(b.path))
				}
			}
			// Each slice's header must be the same, since the xcframework
			// has one for all of them.
			if h := codegen.Header(info, name); header == "" {
				header, headerFrom = h, t.String()
			} else if h != header {
				fmt.Fprintf(stderr, "vex: the C header for %s differs from the one for %s, as when an export fn or extern struct depends on the target; an xcframework has one header, so make them the same or build the slices as separate libraries\n", t, headerFrom)
				return exitError
			}
			opts := prog.CCOptions()
			opts.Output = b.output
			opts.MinOS = iosMin
			if t.OS == "macos" {
				opts.MinOS = macMin
			}
			if !b.mode.apply(&opts, stderr) {
				return exitUsage
			}
			lib := filepath.Join(tmp, t.String(), "lib"+name+".a")
			if b.output == cc.Shared {
				lib = filepath.Join(tmp, t.String(), "lib"+name+".dylib")
				opts.Exports = append(codegen.LibraryExports(info), opts.Exports...)
			}
			if err := os.MkdirAll(filepath.Dir(lib), 0o755); err != nil {
				fmt.Fprintf(stderr, "vex: %v\n", err)
				return exitError
			}
			gen := genOptions(prog, info, b.traces || *b.mode.debug, opts)
			gen.Library = true
			src := generateUnits(prog, info, gen, &opts)
			group = append(group, &slice{target: t, src: src, lib: lib, opts: opts})
			if b.output == cc.Archive {
				links = mergeLinks(links, opts.HostLinkArgs())
			}
		}
		groups = append(groups, group)
	}

	// The slices compile at once, as separate C compilers.
	var wg sync.WaitGroup
	var mu sync.Mutex
	var errs []string
	n := 0
	for _, group := range groups {
		n += len(group)
	}
	caught := make([]*panics.Worker, n)
	n = 0
	for _, group := range groups {
		for _, s := range group {
			wg.Add(1)
			w := &caught[n]
			n++
			go func() {
				defer wg.Done()
				defer panics.Catch(w)
				if err := cc.CompileWith(s.src, s.lib, s.opts); err != nil {
					mu.Lock()
					errs = append(errs, fmt.Sprintf("vex: %s: %v", s.target, err))
					mu.Unlock()
				}
			}()
		}
	}
	wg.Wait()
	panics.Rethrow(caught)
	if len(errs) > 0 {
		slices.Sort(errs)
		fmt.Fprintln(stderr, strings.Join(errs, "\n"))
		return exitError
	}

	// Each platform's architectures are joined into one library, beside a
	// folder with the header and a module map Swift imports.
	headers := filepath.Join(tmp, "Headers")
	if err := writeXCFrameworkHeaders(headers, name, header); err != nil {
		fmt.Fprintf(stderr, "vex: %v\n", err)
		return exitError
	}
	args := []string{"-create-xcframework"}
	for _, group := range groups {
		var libs []string
		for _, s := range group {
			libs = append(libs, s.lib)
		}
		lib, err := joinArchs(libs, filepath.Join(tmp, platformDir(group[0].target), filepath.Base(libs[0])))
		if err != nil {
			fmt.Fprintf(stderr, "vex: %v\n", err)
			return exitError
		}
		args = append(args, "-library", lib, "-headers", headers)
	}
	out := xcframeworkFile(b.out, name)
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		fmt.Fprintf(stderr, "vex: can't create the folder %s\n", filepath.Dir(out))
		return exitUsage
	}
	// xcodebuild won't replace an xcframework.
	if info, err := os.Stat(out); err == nil {
		if !info.IsDir() || !isXCFramework(out) {
			fmt.Fprintf(stderr, "vex: %s exists and isn't an xcframework; choose another name with -o\n", out)
			return exitUsage
		}
		if err := os.RemoveAll(out); err != nil {
			fmt.Fprintf(stderr, "vex: %v\n", err)
			return exitError
		}
	}
	args = append(args, "-output", out)
	if msg, err := exec.Command("xcodebuild", args...).CombinedOutput(); err != nil {
		fmt.Fprintf(stderr, "vex: xcodebuild -create-xcframework failed: %v\n%s\n", err, bytes.TrimSpace(msg))
		return exitError
	}
	var built []string
	for _, group := range groups {
		var names []string
		for _, s := range group {
			names = append(names, s.target.String())
		}
		built = append(built, strings.Join(names, " + "))
	}
	fmt.Fprintf(stdout, "Built %s for %s, with its header %s and module %s\n", out, strings.Join(built, ", "), moduleName(name)+"/"+name+".h", moduleName(name))
	if b.output == cc.Archive {
		fmt.Fprintf(stdout, "Link it with: %s\n", strings.Join(links, " "))
	}
	return exitOK
}

// Returns the folder name of the platform of [t], for its joined library.
func platformDir(t cc.Target) string {
	switch {
	case t.OS == "macos":
		return "macos"
	case t.Simulator:
		return "ios-simulator"
	}
	return "ios"
}

// Reports whether the folder [dir] is an xcframework, with its Info.plist.
func isXCFramework(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, "Info.plist"))
	return err == nil && filepath.Ext(dir) == ".xcframework"
}

// Returns the Swift module name of the library [name], a C identifier.
func moduleName(name string) string {
	ident := []byte(name)
	for i, c := range ident {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_') {
			ident[i] = '_'
		}
	}
	if len(ident) == 0 || ident[0] >= '0' && ident[0] <= '9' {
		ident = append([]byte{'_'}, ident...)
	}
	return string(ident)
}

// Writes [header] as <module>/<name>.h into [dir], with a module map
// beside it. The folder, named after the module Swift imports, keeps the
// module maps of several xcframeworks in one app apart.
func writeXCFrameworkHeaders(dir, name, header string) error {
	sub := filepath.Join(dir, moduleName(name))
	if err := os.MkdirAll(sub, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(sub, name+".h"), []byte(header), 0o644); err != nil {
		return err
	}
	modulemap := fmt.Sprintf("module %s {\n    header \"%s.h\"\n    export *\n}\n", moduleName(name), name)
	return os.WriteFile(filepath.Join(sub, "module.modulemap"), []byte(modulemap), 0o644)
}
