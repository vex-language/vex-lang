package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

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
	pkgs, err := packages.Resolve(target, stderr)
	if err != nil {
		return nil, nil, report(nil, err, stderr)
	}
	opts.Packages = pkgs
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
	name := prog.Root.Files[0].Name
	if prog.Name == "" {
		name = filepath.Base(name)
	}
	return codegen.GenerateWith(info, name, opts)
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
}

func addModeFlags(fs *flag.FlagSet) modeFlags {
	return modeFlags{
		debug:    fs.Bool("debug", false, "build without optimizations and with debug information"),
		sanitize: fs.String("sanitize", "", "sanitizers to build in: address, undefined, thread"),
	}
}

// Sets the build mode of [opts] from the flags, reporting a bad sanitizer
// to [stderr]. Returns false when it fails.
func (m modeFlags) apply(opts *cc.Options, stderr io.Writer) bool {
	opts.Debug = *m.debug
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
	mode := addModeFlags(fs)
	fs.Usage = func() {
		fmt.Fprintln(stderr, "Usage: vex build [file or folder] [-o output] [--target os-arch] [--sysroot dir] [--traces] [--debug] [--sanitize=list]")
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
	if len(files) > 1 {
		fs.Usage()
		return exitUsage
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
	prog, info, code := loadWith(modules.Options{Target: sys}, path, stderr)
	if code != exitOK {
		return code
	}
	name := prog.Name
	if name == "" {
		name = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	}
	if *out == "" {
		*out = name
	}
	// An output naming a folder, such as the project's own folder, puts
	// the program inside it.
	if info, err := os.Stat(*out); err == nil && info.IsDir() {
		*out = filepath.Join(*out, name)
	}
	*out = sys.Executable(*out)
	if same(*out, path) {
		fmt.Fprintf(stderr, "vex: building would replace the source file %s; choose another name with -o\n", path)
		return exitUsage
	}
	opts := prog.CCOptions()
	opts.Sysroot = *sysroot
	if !mode.apply(&opts, stderr) {
		return exitUsage
	}
	if opts.Debug {
		keep := *out
		if sys.OS == "windows" {
			keep = strings.TrimSuffix(keep, filepath.Ext(keep))
		}
		opts.KeepC = keep + ".c"
		if same(opts.KeepC, path) {
			fmt.Fprintf(stderr, "vex: keeping the C would replace %s; choose another name with -o\n", path)
			return exitUsage
		}
	}
	src := generate(prog, info, genOptions(prog, info, *traces || *mode.debug, opts))
	if err := cc.CompileWith(src, *out, opts); err != nil {
		fmt.Fprintf(stderr, "vex: %v\n", err)
		return exitError
	}
	if sys != cc.Host() {
		fmt.Fprintf(stdout, "Built %s for %s\n", *out, sys)
	} else {
		fmt.Fprintf(stdout, "Built %s\n", *out)
	}
	if opts.KeepC != "" {
		fmt.Fprintf(stdout, "Kept the C code in %s\n", opts.KeepC)
	}
	return exitOK
}

func runRun(args []string, stdout, stderr io.Writer) int {
	// Flags come first; then the program, when the next argument names a
	// .vx file or a folder; the rest, after an optional --, go to it.
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(stderr)
	mode := addModeFlags(fs)
	fs.Usage = func() { fmt.Fprintln(stderr, "Usage: vex run [--debug] [--sanitize=list] [file or folder] [-- args]") }
	if len(args) > 0 && args[0] != "--" && strings.HasPrefix(args[0], "-") {
		if err := fs.Parse(args); err != nil {
			return exitUsage
		}
		args = fs.Args()
	}
	var program []string
	if len(args) > 0 && args[0] != "--" {
		if info, err := os.Stat(args[0]); strings.HasSuffix(args[0], ".vx") || err == nil && info.IsDir() {
			program, args = args[:1], args[1:]
		}
	}
	if len(args) > 0 && args[0] == "--" {
		args = args[1:]
	}
	prog, info, code := load(target(program), stderr)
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
	src := generate(prog, info, genOptions(prog, info, true, opts))
	if err := cc.CompileWith(src, exe, opts); err != nil {
		fmt.Fprintf(stderr, "vex: %v\n", err)
		return exitError
	}
	return execute(exe, args, stdout, stderr)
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
	if err := cmd.Run(); err != nil {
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

// Reports whether [a] and [b] name the same existing file.
func same(a, b string) bool {
	x, err1 := os.Stat(a)
	y, err2 := os.Stat(b)
	return err1 == nil && err2 == nil && os.SameFile(x, y)
}

func runTest(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	fs.SetOutput(stderr)
	filter := fs.String("filter", "", "run only the tests whose names contain this text")
	mode := addModeFlags(fs)
	fs.Usage = func() {
		fmt.Fprintln(stderr, "Usage: vex test [file or folder] [-filter text] [--debug] [--sanitize=list]")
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
	if len(files) > 1 {
		fs.Usage()
		return exitUsage
	}
	prog, info, code := loadWith(modules.Options{Tests: true}, target(files), stderr)
	if code != exitOK {
		return code
	}
	dir, err := os.MkdirTemp("", "vex-test-")
	if err != nil {
		fmt.Fprintf(stderr, "vex: %v\n", err)
		return exitError
	}
	defer os.RemoveAll(dir)
	exe := cc.Executable(filepath.Join(dir, "test"))
	opts := prog.CCOptions()
	if !mode.apply(&opts, stderr) {
		return exitUsage
	}
	src := generate(prog, info, genOptions(prog, info, true, opts))
	if err := cc.CompileWith(src, exe, opts); err != nil {
		fmt.Fprintf(stderr, "vex: %v\n", err)
		return exitError
	}
	return execute(exe, []string{*filter}, stdout, stderr)
}
