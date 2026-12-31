// Package tests runs whole programs through the compiler: the examples
// must produce their expected output, and the programs in errors/ must
// fail with their expected messages.
package tests

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/vex-language/vex-lang/compiler/cc"
	"github.com/vex-language/vex-lang/compiler/codegen"
	"github.com/vex-language/vex-lang/compiler/diag"
	"github.com/vex-language/vex-lang/compiler/modules"
	"github.com/vex-language/vex-lang/compiler/packages"
	"github.com/vex-language/vex-lang/compiler/types"
)

var (
	update = flag.Bool("update", false, "rewrite the .out files of the examples")
	target = flag.String("target", "", "build the examples for another system, such as linux-armv7")
	runner = flag.String("runner", "", "run the examples through this program, such as qemu-arm for -target linux-armv7")
	serial = flag.String("serial", "", "the Android device to run the examples on with -target android-*, when several are connected (default: $ANDROID_SERIAL)")
)

// How long a test program may run before [output] kills it: 3 minutes,
// or $VEX_PROGRAM_TIMEOUT, which CI raises on runners that are slow
// rather than programs that are. An invalid value stops the run.
var programTimeout, programTimeoutFrom = func() (time.Duration, string) {
	d, from, err := parseProgramTimeout(os.Getenv("VEX_PROGRAM_TIMEOUT"))
	if err != nil {
		panic(err)
	}
	return d, from
}()

// Returns the program limit that [value] of $VEX_PROGRAM_TIMEOUT sets,
// with where it came from; empty means the default.
func parseProgramTimeout(value string) (time.Duration, string, error) {
	if value == "" {
		return 3 * time.Minute, "the default", nil
	}
	d, err := time.ParseDuration(value)
	if err != nil || d <= 0 {
		return 0, "", fmt.Errorf("VEX_PROGRAM_TIMEOUT=%q: want a positive duration such as 8m", value)
	}
	return d, "VEX_PROGRAM_TIMEOUT", nil
}

// Runs [cmd] and returns its standard output, like [exec.Cmd.Output],
// killing it if it runs longer than [programTimeout] so a hung program
// fails its test by name instead of stalling the whole run. Before the
// kill it takes the stack of every thread, then sends SIGQUIT, on which a
// Vex program prints the stack of every task to its standard error. The
// error carries the thread stacks with the end of the program's SQLite
// turn log.
func output(cmd *exec.Cmd) ([]byte, error) {
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	cmd.WaitDelay = 5 * time.Second
	turnLog, err := os.CreateTemp("", "vex-turns-*.log")
	if err != nil {
		return nil, err
	}
	turnLog.Close()
	defer os.Remove(turnLog.Name())
	if cmd.Env == nil {
		cmd.Env = os.Environ()
	}
	cmd.Env = append(cmd.Env, "VEX_SQLITE_TURN_LOG="+turnLog.Name())
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	var stacks string
	sampled := make(chan struct{})
	timer := time.AfterFunc(programTimeout, func() {
		defer close(sampled)
		stacks = threadStacks(cmd.Process.Pid)
		stopWithDump(cmd.Process)
	})
	err = cmd.Wait()
	if !timer.Stop() {
		<-sampled
		log, _ := os.ReadFile(turnLog.Name())
		return stdout.Bytes(), fmt.Errorf("%s still running after %v (the limit, from %s), killed after asking for its task stacks (in its standard error)\n--- thread stacks\n%s--- SQLite turn log (end)\n%s", cmd.Path, programTimeout, programTimeoutFrom, stacks, lastLines(string(log), 40))
	}
	return stdout.Bytes(), err
}

// How long a program that ran too long gets to print its stacks.
const dumpWait = 5 * time.Second

// How long taking a process's stacks may run in all, both tries
// together. sample reads every library's symbols, which on a loaded runner
// took more than a minute (flake ledger row 64); the total stays far
// inside go test's limit for the package even when a program hangs.
const stacksTotal = 3 * time.Minute

// Returns the stack of every thread of the running process [pid], or
// why they couldn't be taken.
func threadStacks(pid int) string {
	return threadStacksWithin(pid, stacksTotal)
}

// Returns how long try [try] (1 or 2) of taking stacks may run, out of
// [total] for both, when [spent] of it is gone: half of it for the first
// try, the rest for the second, so the two never add up to more.
func tryLimit(total time.Duration, try int, spent time.Duration) time.Duration {
	if try == 1 {
		return total / 2
	}
	if spent >= total {
		return 0
	}
	return total - spent
}

// Like [threadStacks], with both tries together limited to [total]. A
// sampler killed at its limit is tried once more, and what happened to
// both tries is said, so a cut-off sample is never mistaken for an empty
// one.
func threadStacksWithin(pid int, total time.Duration) string {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		return "no stack sampler on " + runtime.GOOS + "\n"
	}
	if p, err := os.FindProcess(pid); err != nil || p.Signal(syscall.Signal(0)) != nil {
		return fmt.Sprintf("process %d had already exited, so it has no stacks\n", pid)
	}
	began := time.Now()
	var notes []string
	for try := 1; try <= 2; try++ {
		limit := tryLimit(total, try, time.Since(began))
		if testTryLimits != nil {
			limit = testTryLimits[try-1]
		}
		if limit <= 0 {
			break
		}
		start := time.Now()
		out, killed := sampleOnce(pid, limit)
		if !killed {
			if len(notes) > 0 {
				return strings.Join(notes, "") + out
			}
			return out
		}
		notes = append(notes, fmt.Sprintf("try %d: the sampler was killed after %v, at its limit of %v\n%s", try, time.Since(start).Round(time.Millisecond), limit, out))
	}
	return strings.Join(notes, "") + fmt.Sprintf("the sampler was killed on every try (%d); no stacks\n", len(notes))
}

// A command that tests run in place of the stack sampler, or nil for the
// real one (sample on macOS, gdb on Linux).
var testSampler []string

// Fixed limits that tests give each try in place of [tryLimit]'s share of
// the total, or nil, so how many tries run doesn't depend on how long a
// slow runner takes to kill the first.
var testTryLimits []time.Duration

// Takes the stacks of [pid] once, within [limit]. Reports whether the
// sampler was killed at the limit.
func sampleOnce(pid int, limit time.Duration) (string, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	killed := func() bool { return errors.Is(ctx.Err(), context.DeadlineExceeded) }
	if testSampler != nil {
		cmd := exec.CommandContext(ctx, testSampler[0], testSampler[1:]...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Sprintf("%s: %v\n%s", cmd.Path, err, out), killed()
		}
		return string(out), false
	}
	if runtime.GOOS == "darwin" {
		// sample keeps a copy of its report unless told where to write it.
		f, err := os.CreateTemp("", "vex-sample-*.txt")
		if err != nil {
			return err.Error() + "\n", false
		}
		f.Close()
		defer os.Remove(f.Name())
		// One second of samples; -mayDie reads the symbols at once.
		sample := exec.CommandContext(ctx, "sample", strconv.Itoa(pid), "1", "-mayDie", "-file", f.Name())
		sample.WaitDelay = 5 * time.Second
		if out, err := sample.CombinedOutput(); err != nil {
			return fmt.Sprintf("sample: %v\n%s", err, out), killed()
		}
		report, err := os.ReadFile(f.Name())
		if err != nil {
			return err.Error() + "\n", false
		}
		return string(report), false
	}
	// Attaching to a process that isn't gdb's child needs root where
	// ptrace is restricted, as on CI runners.
	args := []string{"gdb", "-p", strconv.Itoa(pid), "-batch", "-nx", "-ex", "thread apply all bt"}
	if os.Geteuid() != 0 {
		if _, err := exec.LookPath("sudo"); err == nil {
			args = append([]string{"sudo", "-n"}, args...)
		}
	}
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	// When the context ends only sudo is killed; gdb may keep the output
	// pipe open, so stop waiting for it.
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Sprintf("%s: %v\n%s", cmd.Path, err, out), killed()
	}
	return string(out), false
}

// Returns the last [n] lines of [s].
func lastLines(s string, n int) string {
	lines := strings.SplitAfter(s, "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "")
}

// Loads and checks the program at [path], a file or a project folder,
// returning its C code.
func compile(path string) (string, error) {
	src, _, err := compileProgram(path)
	return src, err
}

// Like [compile], also returning the C code the project brings along.
func compileProgram(path string) (string, cc.Options, error) {
	return compileFor(path, cc.Target{})
}

// Like [compileProgram], for the system [t], or the host for the zero
// value.
func compileFor(path string, t cc.Target) (string, cc.Options, error) {
	return compileTraces(path, t, true)
}

// Like [compileFor], with stack traces on as `vex run` and `vex test`
// build, or off as `vex build` does without --traces.
func compileTraces(path string, t cc.Target, traces bool) (string, cc.Options, error) {
	prog, err := modules.LoadWith(path, modules.Options{Target: t})
	if err != nil {
		return "", cc.Options{}, err
	}
	info, err := types.CheckProgram(prog)
	if err != nil {
		return "", cc.Options{}, err
	}
	split := codegen.GenerateUnits(info, filepath.Base(path), codegen.Options{Traces: traces})
	opts := prog.CCOptions()
	opts.Split = units(split)
	return split.Join(""), opts, nil
}

// Returns the translation units of [split] as the C compiler takes them,
// which builds compile on their own when `$VEX_INCREMENTAL` asks.
func units(split *codegen.Split) *cc.Units {
	out := &cc.Units{Prelude: split.Prelude, Runtime: split.Runtime, Header: split.Header}
	for _, u := range split.Units {
		out.Units = append(out.Units, cc.Unit{Name: u.Name, Text: u.Text, External: u.External})
	}
	return out
}

// Returns the project folders, those with a project file, matching [glob].
func projects(glob string) []string {
	files, _ := filepath.Glob(filepath.Join(glob, modules.ProjectFile))
	var dirs []string
	for _, f := range files {
		dirs = append(dirs, filepath.Dir(f))
	}
	return dirs
}

var stressComment = regexp.MustCompile(`(?m)^// stress: (\d+)$`)

// Returns the environment of a run that isn't about the collector. A
// VEX_GC_STRESS or VEX_GC_VERIFY set for the whole suite would otherwise
// slow it past its time limit or change what it prints.
func plainEnv() []string {
	return []string{"VEX_GC_STRESS=0", "VEX_GC_VERIFY=0"}
}

// Returns how often the program at [path] collects under GC stress: on
// every allocation unless a `// stress: N` comment says otherwise.
func stressInterval(path string) string {
	src, _ := os.ReadFile(path)
	if m := stressComment.FindSubmatch(src); m != nil {
		return string(m[1])
	}
	return "1"
}

// Runs each examples/NAME.vx and run/NAME.vx with NAME.in as input, if
// present, and compares what it prints with NAME.out, and with NAME.err
// for standard error, also while the collector runs far more often than
// usual. With -target, the programs are built for that system and run
// through -runner, or, for an android-* target without one, on a
// device through adb (see -serial).
func TestExamples(t *testing.T) {
	if _, err := cc.Command(); err != nil {
		t.Skip(err)
	}
	system := cc.Host()
	if *target != "" {
		var err error
		if system, err = cc.ParseTarget(*target); err != nil {
			t.Fatal(err)
		}
	}
	// Returns the command that runs the program [exe].
	command := func(exe string) *exec.Cmd {
		if *runner != "" {
			return exec.Command(*runner, exe)
		}
		return exec.Command(exe)
	}
	// Runs the program [exe] with [stdin], if any, and [env] besides the
	// environment, if any, and returns what it wrote to standard output
	// and error.
	runProgram := func(exe string, stdin []byte, env []string) ([]byte, []byte, error) {
		cmd := command(exe)
		if env != nil {
			cmd.Env = append(os.Environ(), env...)
		}
		if stdin != nil {
			cmd.Stdin = bytes.NewReader(stdin)
		}
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		got, err := output(cmd)
		return got, stderr.Bytes(), err
	}
	if system.OS == "android" && *runner == "" {
		device := openDevice(t, system)
		runProgram = device.run
	}
	// Cleanup runs once the parallel subtests are done; the summary goes
	// to standard output so it isn't tied to one test's log.
	var skipped skipList
	t.Cleanup(func() {
		sort.Strings(skipped.names)
		list := ""
		if len(skipped.names) > 0 {
			list = ": " + strings.Join(skipped.names, ", ")
		}
		fmt.Printf("TestExamples on %s: skipped %d for unavailable modules%s\n", system, len(skipped.names), list)
	})
	paths, _ := filepath.Glob("../examples/*.vx")
	if len(paths) == 0 {
		t.Fatal("no examples found")
	}
	more, _ := filepath.Glob("run/*.vx")
	paths = append(paths, more...)
	paths = append(paths, projects("../examples/*")...)
	paths = append(paths, projects("run/*")...)
	if system.OS == "macos" && runtime.GOOS == "darwin" {
		// Projects that use Objective-C and Apple frameworks.
		paths = append(paths, projects("run_darwin/*")...)
	}
	if runtime.GOOS != "windows" {
		// Programs that call POSIX functions, such as pipe.
		unix, _ := filepath.Glob("run_unix/*.vx")
		paths = append(paths, unix...)
	}
	for _, path := range paths {
		name := strings.TrimSuffix(filepath.Base(path), ".vx")
		base := strings.TrimSuffix(path, ".vx")
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			src, opts, err := compileFor(path, system)
			if err != nil {
				t.Fatalf("compile errors:\n%v", err)
			}
			exe := filepath.Join(t.TempDir(), name)
			if err := cc.CompileWith(src, exe, opts); err != nil {
				// A module that can't be built for the target yet has no
				// output to check there, when it is known to be missing.
				if unavailable := (*cc.UnavailableError)(nil); errors.As(err, &unavailable) && knownUnavailable(unavailable) {
					skipped.add(name + " (" + unavailable.Module + ")")
					t.Skip(err)
				}
				t.Fatal(err)
			}
			in, _ := os.ReadFile(base + ".in")
			got, stderr, err := runProgram(exe, in, plainEnv())
			if err != nil {
				t.Fatalf("%v\n%s", err, stderr)
			}
			// NAME.<os>.out, such as NAME.windows.out or NAME.android.out,
			// when present, holds the output on that system, for a program
			// that shows which system it runs on.
			out := base + ".out"
			if _, err := os.Stat(base + "." + system.OS + ".out"); err == nil {
				out = base + "." + system.OS + ".out"
			}
			if *update {
				if err := os.WriteFile(out, got, 0o644); err != nil {
					t.Fatal(err)
				}
				if len(stderr) > 0 {
					if err := os.WriteFile(base+".err", stderr, 0o644); err != nil {
						t.Fatal(err)
					}
				}
				return
			}
			want, err := os.ReadFile(out)
			if err != nil {
				t.Fatalf("missing expected output; run go test ./tests -update")
			}
			if !bytes.Equal(got, want) {
				reportDiff(t, fmt.Sprintf("output differs from %s", filepath.Base(out)), got, want, stderr)
			}
			// NAME.err, when present, holds what the program writes to
			// standard error.
			if wantErr, err := os.ReadFile(base + ".err"); err == nil && !bytes.Equal(stderr, wantErr) {
				reportDiff(t, fmt.Sprintf("standard error differs from %s.err", name), stderr, wantErr, nil)
			}

			// NAME.stress.out, when present, holds the output under
			// VEX_GC_STRESS, for a program that does less work there;
			// -update leaves it to be written by hand.
			stressEnv := []string{"VEX_GC_STRESS=" + stressInterval(path), "VEX_GC_VERIFY=1"}
			stressWant, stressOut := want, out
			if b, err := os.ReadFile(base + ".stress.out"); err == nil {
				stressWant, stressOut = b, base+".stress.out"
			}
			got, stressErr, err := runProgram(exe, in, stressEnv)
			if err != nil || !bytes.Equal(got, stressWant) {
				reportDiff(t, fmt.Sprintf("under VEX_GC_STRESS, output differs from %s: %v", filepath.Base(stressOut), err), got, stressWant, stressErr)
			}
		})
	}
}

// The modules known to be unavailable on a system, by its OS, whose
// programs [TestExamples] skips there. Any other [cc.UnavailableError]
// fails the test.
var unavailableModules = map[string][]string{}

// Reports whether [e] names a module [unavailableModules] lists for its
// system.
func knownUnavailable(e *cc.UnavailableError) bool {
	return slices.Contains(unavailableModules[e.Target.OS], e.Module)
}

// The names of the tests skipped for unavailable modules, which parallel
// tests add to.
type skipList struct {
	mu    sync.Mutex
	names []string
}

func (l *skipList) add(name string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.names = append(l.names, name)
}

// An expected error, written in the source as `// error: LINE:COL: message`,
// or `# error: LINE:COL: message` in a package.toml.
var expectRE = regexp.MustCompile(`(?m)^\s*(?://|#) error: (\d+:\d+): (.*)$`)

// An expected warning, written as `// warning: LINE:COL: message`. A test
// with none of these doesn't check its warnings.
var warningRE = regexp.MustCompile(`(?m)^\s*// warning: (\d+:\d+): (.*)$`)

// Orders the [sources] of the project at [path] as errors are listed:
// the root module first, then module by module, by name within each.
func sortByModule(path string, sources []string, opts modules.Options) {
	prog, _ := modules.LoadWith(path, opts)
	if prog == nil {
		return
	}
	order := map[string]int{}
	for _, m := range prog.Modules {
		for _, f := range m.Files {
			order[filepath.Clean(f.Name)] = f.Module
		}
	}
	sort.SliceStable(sources, func(i, j int) bool {
		a, b := order[filepath.Clean(sources[i])], order[filepath.Clean(sources[j])]
		if a != b {
			return a < b
		}
		return sources[i] < sources[j]
	})
}

// The version a project's `vex` constraints are checked against in
// TestErrors.
const errorsToolchain = "1.0.0"

// Checks that each tests/errors/*.vx, and each project in tests/errors,
// fails with exactly the errors listed in its comments, in order, and
// gives the warnings listed, if any are. In a project, each error and
// warning is listed in the file it is in. A test that lists only warnings
// must build.
//
// A project loads the path dependencies its package.toml lists, and is
// checked against its `vex` constraints. A program with a file ending in
// _test.vx loads its tests, as `vex test` does.
func TestErrors(t *testing.T) {
	paths, _ := filepath.Glob("errors/*.vx")
	paths = append(paths, projects("errors/*")...)
	if len(paths) == 0 {
		t.Fatal("no error tests found")
	}
	t.Run("unreadable_files", testUnreadableFiles)
	for _, path := range paths {
		t.Run(strings.TrimSuffix(filepath.Base(path), ".vx"), func(t *testing.T) {
			sources := []string{path}
			project := !strings.HasSuffix(path, ".vx")
			abs, _ := filepath.Abs(path)
			if project {
				sources = nil
				filepath.WalkDir(path, func(p string, d os.DirEntry, err error) error {
					if err == nil && d.Type().IsRegular() && (strings.HasSuffix(p, ".vx") || d.Name() == "package.toml") {
						sources = append(sources, p)
					}
					return nil
				})
			}
			withTests := false
			for _, p := range sources {
				withTests = withTests || strings.HasSuffix(p, "_test.vx")
			}
			var pkgs map[string]*modules.Package
			var resolveErr error
			if project {
				pkgs, resolveErr = packages.Resolve(abs, io.Discard)
			}
			opts := modules.Options{Tests: withTests, Packages: pkgs}
			if project {
				sortByModule(path, sources, opts)
			}
			shown := func(name string) string {
				for _, root := range []string{path, abs} {
					if rel, ok := strings.CutPrefix(name, root+string(filepath.Separator)); ok {
						return filepath.ToSlash(rel) + ":"
					}
				}
				return ""
			}
			var want, wantWarnings []string
			for _, p := range sources {
				src, err := os.ReadFile(p)
				if err != nil {
					t.Fatal(err)
				}
				prefix := ""
				if project {
					prefix = filepath.ToSlash(strings.TrimPrefix(p, path+string(filepath.Separator))) + ":"
				}
				for _, m := range expectRE.FindAllStringSubmatch(string(src), -1) {
					want = append(want, prefix+m[1]+": "+m[2])
				}
				for _, m := range warningRE.FindAllStringSubmatch(string(src), -1) {
					wantWarnings = append(wantWarnings, prefix+m[1]+": "+m[2])
				}
			}
			if len(want) == 0 && len(wantWarnings) == 0 {
				t.Fatal("no // error: or // warning: comments in the file")
			}
			lines := func(list diag.List) string {
				list.Sort()
				var got []string
				for _, d := range list {
					prefix := ""
					if project && d.File != nil {
						prefix = shown(d.File.Name)
					}
					got = append(got, fmt.Sprintf("%s%s: %s", prefix, d.Pos, d.Message))
				}
				return strings.Join(got, "\n")
			}
			var list, warnings diag.List
			var prog *modules.Program
			err := resolveErr
			if err == nil && project {
				_, err = modules.CheckToolchain(abs, pkgs, errorsToolchain, "toolchain")
			}
			if err == nil {
				prog, err = modules.LoadWith(path, opts)
			}
			if err == nil {
				warnings = prog.Warnings()
				var info *types.Info
				info, err = types.CheckProgram(prog)
				if info != nil {
					warnings = append(warnings, info.Warnings...)
				}
			}
			if err != nil && !errors.As(err, &list) {
				t.Fatal(err)
			}
			if len(want) > 0 && err == nil {
				t.Fatal("expected errors, got none")
			}
			if got := lines(list); got != strings.Join(want, "\n") {
				t.Errorf("errors differ\n--- got\n%s\n--- want\n%s", got, strings.Join(want, "\n"))
			}
			if got := lines(warnings); len(wantWarnings) > 0 && got != strings.Join(wantWarnings, "\n") {
				t.Errorf("warnings differ\n--- got\n%s\n--- want\n%s", got, strings.Join(wantWarnings, "\n"))
			}
		})
	}
}

// Checks the errors for source files that can't be read, which the
// checked-in cases can't hold: a file in a module folder, and a file of the
// project's test folder. It skips where a mode of 000 doesn't stop reading.
func testUnreadableFiles(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("file modes don't make a file unreadable on Windows")
	}
	dir := t.TempDir()
	write := func(name, src string, mode os.FileMode) {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, mode); err != nil {
			t.Fatal(err)
		}
	}
	write("package.toml", "[package]\nname = \"app\"\nversion = \"0.1.0\"\n", 0o644)
	write("main.vx", "import \"sub\"\n\nfn main() {}\n", 0o644)
	write("main_test.vx", "test \"t\" {}\n", 0o644)
	write("sub/s.vx", "pub fn f() {}\n", 0o644)
	write("sub/gone.vx", "pub fn g() {}\n", 0o000)
	write("test/gone_test.vx", "test \"u\" {}\n", 0o000)
	if f, err := os.Open(filepath.Join(dir, "sub", "gone.vx")); err == nil {
		f.Close()
		t.Skip("file modes don't stop this user reading")
	}
	_, err := modules.LoadWith(dir, modules.Options{Tests: true})
	var list diag.List
	if !errors.As(err, &list) {
		t.Fatalf("expected errors, got %v", err)
	}
	var got []string
	root := strings.TrimPrefix(filepath.ToSlash(dir), "/") + "/"
	for _, d := range list {
		got = append(got, fmt.Sprintf("%s: %s", d.Pos, strings.ReplaceAll(d.Message, root, "$DIR/")))
	}
	want := []string{
		"0:0: open $DIR/test/gone_test.vx: permission denied",
		"0:0: open $DIR/sub/gone.vx: permission denied",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("errors differ\n--- got\n%s\n--- want\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// Checks that vex_poll called from async code, through C, stops the
// program with a message naming the cause, rather than running nothing.
func TestPollFromAsyncCode(t *testing.T) {
	if _, err := cc.Command(); err != nil {
		t.Skip(err)
	}
	src, opts, err := compileFor("run/future_done.vx", cc.Host())
	if err != nil {
		t.Fatalf("compile errors:\n%v", err)
	}
	exe := filepath.Join(t.TempDir(), "future_done")
	if err := cc.CompileWith(src, exe, opts); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd := exec.Command(exe, "--in-task")
	cmd.Stderr = &stderr
	err = cmd.Run()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 {
		t.Fatalf("got %v, want exit status 1", err)
	}
	if want := "error: vex_poll called from async code; call it from the platform's run loop\n"; stderr.String() != want {
		t.Errorf("stderr %q, want %q", stderr.String(), want)
	}
}

// Checks that a plain callback C calls from a thread of its own stops the
// program with a message, rather than running Vex code on that thread.
func TestCallbackOnWrongThread(t *testing.T) {
	if _, err := cc.Command(); err != nil {
		t.Skip(err)
	}
	src, opts, err := compileProgram("run/ccallbacks")
	if err != nil {
		t.Fatalf("compile errors:\n%v", err)
	}
	exe := filepath.Join(t.TempDir(), "ccallbacks")
	if err := cc.CompileWith(src, exe, opts); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd := exec.Command(exe, "--wrong-thread")
	cmd.Stderr = &stderr
	err = cmd.Run()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 {
		t.Fatalf("got %v, want exit status 1", err)
	}
	if want := "error: C called a callback from a thread of its own; declare the parameter as async fn to queue its calls\n"; stderr.String() != want {
		t.Errorf("stderr %q, want %q", stderr.String(), want)
	}
}

// Checks that a callback C makes during a thread-stack call stops the
// program with a message when it starts a task, which would switch stacks
// while its frames are on the thread's stack.
func TestTaskFromThreadStackCallback(t *testing.T) {
	if _, err := cc.Command(); err != nil {
		t.Skip(err)
	}
	src, opts, err := compileProgram("run/threadstack")
	if err != nil {
		t.Fatalf("compile errors:\n%v", err)
	}
	exe := filepath.Join(t.TempDir(), "threadstack")
	if err := cc.CompileWith(src, exe, opts); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd := exec.Command(exe, "--start-in-callback")
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 {
		t.Fatalf("got %v, want exit status 1", err)
	}
	if want, _ := os.ReadFile("run/threadstack.out"); runtime.GOOS != "windows" && !bytes.Equal(out, want) {
		t.Errorf("output %q, want %q", out, want)
	}
	if want := "error: a callback C called during a thread-stack call tried to await or start a task; such callbacks must finish without suspending\n"; stderr.String() != want {
		t.Errorf("stderr %q, want %q", stderr.String(), want)
	}
}
