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
	"slices"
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
	return loadWith(false, target, stderr)
}

// Loads and checks the program at [target] like [load], with its tests
// when [tests] is set.
func loadWith(tests bool, target string, stderr io.Writer) (*modules.Program, *types.Info, int) {
	pkgs, err := packages.Resolve(target, stderr)
	if err != nil {
		return nil, nil, report(nil, err, stderr)
	}
	prog, err := modules.LoadWith(target, modules.Options{Tests: tests, Packages: pkgs})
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
func translate(target string, traces bool, stderr io.Writer) (string, *modules.Program, int) {
	return translateWith(false, target, traces, stderr)
}

func translateWith(tests bool, target string, traces bool, stderr io.Writer) (string, *modules.Program, int) {
	prog, info, code := loadWith(tests, target, stderr)
	if code != exitOK {
		return "", nil, code
	}
	name := prog.Root.Files[0].Name
	if prog.Name == "" {
		name = filepath.Base(name)
	}
	return codegen.GenerateWith(info, name, codegen.Options{Traces: traces}), prog, exitOK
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
	src, _, code := translate(target(args), true, stderr)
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
	mode := addModeFlags(fs)
	fs.Usage = func() {
		fmt.Fprintln(stderr, "Usage: vex build [file or folder] [-o output] [--traces] [--debug] [--sanitize=list]")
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
	src, prog, code := translate(path, *traces || *mode.debug, stderr)
	if code != exitOK {
		return code
	}
	name := prog.Name
	if name == "" {
		name = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	}
	named := *out != ""
	if !named {
		*out = name
	}
	opts := prog.CCOptions()
	if !mode.apply(&opts, stderr) {
		return exitUsage
	}
	sources := append(slices.Clip(prog.Sources), opts.Sources...)
	// An output naming a folder, such as the project's own folder, puts
	// the program inside it. A folder that merely shares the program's
	// name, or holds its modules, is an error.
	if info, err := os.Stat(*out); err == nil && info.IsDir() {
		if !named && !same(*out, prog.Dir) || moduleFolder(*out, prog) {
			fmt.Fprintf(stderr, "vex: %s is a folder; choose another name with -o\n", *out)
			return exitUsage
		}
		*out = filepath.Join(*out, name)
	}
	*out = cc.Executable(*out)
	if msg := checkOutput(*out, sources); msg != "" {
		fmt.Fprintf(stderr, "vex: %s\n", msg)
		return exitUsage
	}
	if opts.Debug {
		keep := *out
		if runtime.GOOS == "windows" {
			keep = strings.TrimSuffix(keep, filepath.Ext(keep))
		}
		opts.KeepC = keep + ".c"
		if msg := checkKeptC(opts.KeepC, sources); msg != "" {
			fmt.Fprintf(stderr, "vex: %s\n", msg)
			return exitUsage
		}
		src = keptCHeader + src
	}
	if err := cc.CompileWith(src, *out, opts); err != nil {
		fmt.Fprintf(stderr, "vex: %v\n", err)
		return exitError
	}
	fmt.Fprintf(stdout, "Built %s\n", *out)
	if opts.KeepC != "" {
		fmt.Fprintf(stdout, "Kept the C code in %s\n", opts.KeepC)
	}
	return exitOK
}

func runRun(args []string, stdout, stderr io.Writer) int {
	// Flags come first; then the program, when the next argument names a
	// .vx file or a folder, or any file outside a project; the rest, after
	// an optional --, go to it.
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
	src, prog, code := translate(target(program), true, stderr)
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
	if err := cc.CompileWith(src, exe, opts); err != nil {
		fmt.Fprintf(stderr, "vex: %v\n", err)
		return exitError
	}
	if code, ok := stop.stopped(); ok {
		return code
	}
	return execute(exe, args, stdout, stderr)
}

// Runs the program [exe] with [args] and returns its exit code, reporting
// a crash.
func execute(exe string, args []string, stdout, stderr io.Writer) int {
	cmd := exec.Command(exe, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, stdout, stderr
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

// The first line of the C code a debug build keeps, which marks the file
// as one later debug builds may replace.
const keptCHeader = "// Generated by vex build --debug; replaced by each debug build.\n"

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

// Returns why the program can't be written to [out], or "" when it can.
// [sources] are the program's own files, which it must not replace.
func checkOutput(out string, sources []string) string {
	if info, err := os.Stat(out); err == nil && info.IsDir() {
		return fmt.Sprintf("%s is a folder; choose another name with -o", out)
	}
	for _, s := range sources {
		if same(out, s) {
			return fmt.Sprintf("building would replace the source file %s; choose another name with -o", out)
		}
	}
	dir := filepath.Dir(out)
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return fmt.Sprintf("can't write %s: there is no folder %s", out, dir)
	}
	f, err := os.CreateTemp(dir, ".vex-")
	if err != nil {
		return fmt.Sprintf("can't write %s: the folder %s isn't writable", out, dir)
	}
	f.Close()
	os.Remove(f.Name())
	return ""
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
	head := make([]byte, len(keptCHeader))
	if _, err := io.ReadFull(f, head); err != nil || string(head) != keptCHeader {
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
	stop := catchStop()
	defer stop.release()
	src, prog, code := translateWith(true, target(files), true, stderr)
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
	if err := cc.CompileWith(src, exe, opts); err != nil {
		fmt.Fprintf(stderr, "vex: %v\n", err)
		return exitError
	}
	if code, ok := stop.stopped(); ok {
		return code
	}
	return execute(exe, []string{*filter}, stdout, stderr)
}
