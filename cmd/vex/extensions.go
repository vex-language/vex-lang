package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/vex-language/vex-lang/compiler/cc"
	"github.com/vex-language/vex-lang/compiler/extensions"
	"github.com/vex-language/vex-lang/compiler/modules"
	"github.com/vex-language/vex-lang/compiler/packages"
)

// The variable set in the environment of every program an extension
// runs for vex: the name of the extension. A vex started with it never
// hands a command on, so the extension can call "$VEX" build without
// coming back to itself.
const extensionEnv = "VEX_EXTENSION"

// How long an extension's doctor checks may take together.
const extensionDoctorTimeout = 2 * time.Minute

// How long vex waits for the output of an extension's doctor checks once
// the extension has exited or been stopped, in case a program it started
// still holds its output open; a variable so tests can shorten it.
var extensionWaitDelay = 5 * time.Second

// Returns the folder of the SDK this vex belongs to, which holds the
// extensions; a variable so tests can use another.
var sdkRoot = modules.ToolchainRoot

// The flags of the built-in `vex new`, which templates can't take.
var newFlags = []string{"lib", "template", "h", "help"}

func init() {
	packages.FromSDK = func(name string) (string, string, string, error) {
		set := loadExtensions()
		if err := set.Err(); err != nil {
			return "", "", "", err
		}
		e, dir := set.Package(name)
		if e == nil {
			return "", "", "", fmt.Errorf("no extension installed in %s provides the package '%s'", filepath.Join(set.Root, extensions.Folder), name)
		}
		if e.Err != nil {
			return "", "", "", e.Err
		}
		return dir, e.Name, e.Version, nil
	}
}

// Reads the extensions installed into this vex's SDK.
func loadExtensions() *extensions.Set {
	r := extensions.Reserved{NewFlags: newFlags, Tables: modules.BuiltinSections}
	for _, c := range commands {
		r.Commands = append(r.Commands, c.name)
	}
	return extensions.Load(sdkRoot(), modules.Version(), r)
}

// Reports whether this vex was started by an extension, and so hands no
// command on.
func startedByExtension() bool { return os.Getenv(extensionEnv) != "" }

// Prints the problems that stop the extensions from being used and
// returns the exit code.
func reportExtensions(set *extensions.Set, stderr io.Writer) int {
	fmt.Fprintf(stderr, "vex: the extensions in %s can't be used:\n", filepath.Join(set.Root, extensions.Folder))
	for _, err := range set.Errs {
		fmt.Fprintf(stderr, "  %s\n", strings.ReplaceAll(err.Error(), "\n", "\n  "))
	}
	return exitError
}

// Runs the extension's executable with [args], as `<exec> <args>...`, in
// the current folder, with `VEX`, `VEX_SDK` and `VEX_EXTENSION` set, and
// returns its exit status.
func handOff(set *extensions.Set, e *extensions.Extension, args []string, stdout, stderr io.Writer) int {
	if e.Err != nil {
		fmt.Fprintf(stderr, "vex: %v\n", e.Err)
		return exitError
	}
	exe := e.Executable()
	cmd := exec.Command(exe, args...)
	cmd.Env = e.Environ(os.Environ(), vexPath(), set.Root)
	if cc.Trace != nil {
		// Verbose: the extension and the tools it starts print their
		// steps too.
		cmd.Env = extensions.SetEnv(cmd.Env, "VEX_VERBOSE=1")
		cc.Tracef("handing vex %s to the extension %s: %s", strings.Join(args, " "), e.Name, exe)
		cc.Tracef("with VEX=%s VEX_SDK=%s VEX_EXTENSION=%s VEX_VERBOSE=1", vexPath(), set.Root, e.Name)
	}
	return runChild(cmd, "the extension "+e.Name+" ("+exe+")", stdout, stderr)
}

// Runs [cmd] with this process's input and the writers [stdout] and
// [stderr], passing on the signals that ask vex to stop, and returns its
// exit status. [what] names the program in messages.
func runChild(cmd *exec.Cmd, what string, stdout, stderr io.Writer) int {
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, stdout, stderr
	err := runForwarding(cmd)
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit):
		// A program a signal stopped exits as shells report it.
		if ws, ok := exit.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			return 128 + int(ws.Signal())
		}
		if code := exit.ExitCode(); code != 0 && code != -1 {
			return code
		}
		return exitError
	case err != nil:
		fmt.Fprintf(stderr, "vex: can't run %s: %v\n", what, err)
		return exitError
	}
	return exitOK
}

// Returns the path of this vex, for the `VEX` variable.
func vexPath() string {
	exe, err := os.Executable()
	if err != nil {
		return "vex"
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	return exe
}

// Hands the built-in command [name] with arguments [args] to the extension
// that claims the project, when the project has a table an extension
// claims or the [extensions.ClaimTable] table. Reports whether it did, with
// the exit status.
func claimed(name string, args []string, stdout, stderr io.Writer) (int, bool) {
	if startedByExtension() || !slices.Contains(extensions.ClaimableCommands, name) {
		return 0, false
	}
	if name == "build" && slices.ContainsFunc(args, isToolFlag) {
		return 0, false
	}
	dir, tables := claimTables(args)
	app := extensions.Claimed(tables, extensions.ClaimTable)
	if !mayBeClaimed(tables) {
		return 0, false
	}
	set := loadExtensions()
	e := set.Claimer(tables)
	if e == nil && !app {
		return 0, false
	}
	// The tools that pass --json read errors as JSON lines; vex writes one
	// for each way it fails before the extension runs.
	jsonOut := slices.Contains(args, "--json")
	args = verboseArgs(args, stderr)
	if set.Err() != nil {
		var b strings.Builder
		code := reportExtensions(set, &b)
		return failBeforeHandOff(b.String(), code, jsonOut, stdout, stderr), true
	}
	if e == nil {
		msg := fmt.Sprintf("vex: %s has [%s], which makes the project an app of the app framework, but no extension\n"+
			"installed in %s claims it, so vex %s can't build it.\n"+
			"Install the Vex UI SDK, which is vex with the ui extension inside, and run its vex %s.\n",
			filepath.Join(dir, modules.ProjectFile), extensions.ClaimTable, filepath.Join(set.Root, extensions.Folder), name, name)
		return failBeforeHandOff(msg, exitError, jsonOut, stdout, stderr), true
	}
	if !slices.Contains(e.Claim.Commands, name) {
		return 0, false
	}
	if e.Err != nil {
		return failBeforeHandOff(fmt.Sprintf("vex: %v\n", e.Err), exitError, jsonOut, stdout, stderr), true
	}
	if _, err := exec.LookPath(e.Executable()); err != nil {
		return failBeforeHandOff(fmt.Sprintf("vex: can't run the extension %s (%s): %v\n", e.Name, e.Executable(), err), exitError, jsonOut, stdout, stderr), true
	}
	return handOff(set, e, append([]string{name}, args...), stdout, stderr), true
}

// Returns [args] with -v, before any --, spelled --verbose, which every
// extension takes, and turns on tracing to [stderr] for -v or --verbose, so the
// hand-off is printed and the extension gets VEX_VERBOSE=1.
func verboseArgs(args []string, stderr io.Writer) []string {
	out := slices.Clone(args)
	for i, a := range out {
		if a == "--" {
			break
		}
		if a == "-v" || a == "--verbose" {
			out[i] = "--verbose"
			if cc.Trace == nil {
				cc.Trace = stderr
			}
		}
	}
	return out
}

// Reports [msg], why vex failed with [code] before handing a command to
// an extension, on [stderr], and with [jsonOut] also as the error event
// of the tools' JSON lines protocol on [stdout], and returns [code].
func failBeforeHandOff(msg string, code int, jsonOut bool, stdout, stderr io.Writer) int {
	fmt.Fprint(stderr, msg)
	if jsonOut {
		event := struct {
			Event   string `json:"event"`
			Message string `json:"message"`
			Code    int    `json:"code"`
			Source  string `json:"source"`
		}{"error", strings.TrimSpace(strings.TrimPrefix(msg, "vex: ")), code, "vex"}
		line, _ := json.Marshal(event)
		fmt.Fprintf(stdout, "%s\n", line)
	}
	return code
}

// Reports whether a project file with the tables [tables] may be claimed
// by an extension. One with only the tables vex reads itself never is,
// so it needs no extension manifests read.
func mayBeClaimed(tables []string) bool {
	return extensions.Claimed(tables, extensions.ClaimTable) || slices.ContainsFunc(tables, func(t string) bool {
		top, _, _ := strings.Cut(t, ".")
		return !slices.Contains(modules.BuiltinSections, top)
	})
}

// Runs `<exec> prepare` in the project in the current folder when the
// extension that claims it asks for it with `after-get` in its [hooks],
// once `vex get` has succeeded. Returns the exit status, which is the
// extension's when prepare fails.
func afterGet(stdout, stderr io.Writer) int {
	if startedByExtension() {
		return exitOK
	}
	_, tables := claimTables(nil)
	if !mayBeClaimed(tables) {
		return exitOK
	}
	set := loadExtensions()
	e := set.Claimer(tables)
	if e == nil || !e.Hooks.AfterGet {
		return exitOK
	}
	if set.Err() != nil {
		return reportExtensions(set, stderr)
	}
	code := handOff(set, e, []string{"prepare"}, stdout, stderr)
	if code != exitOK {
		fmt.Fprintf(stderr, "vex: the extension %s failed to prepare the project after vex get (exit status %d)\n", e.Name, code)
	}
	return code
}

// The flags of `vex build` that the build phases of Xcode and Gradle run
// in app projects, for the library and settings the host app needs; they
// always stay with the built-in.
var toolFlags = []string{"--xcode", "--xcode-info-plist", "--xcode-embed", "--gradle", "--print-app-info", "--shared", "--archive"}

// Reports whether [arg] is one of the [toolFlags], with one dash or two
// and with or without a value after `=`.
func isToolFlag(arg string) bool {
	arg, _, _ = strings.Cut(arg, "=")
	if !strings.HasPrefix(arg, "--") {
		arg = "-" + arg
	}
	return slices.Contains(toolFlags, arg)
}

// Returns the project a claimable command works on, with the tables of its
// project file: the nearest folder with a project file at or above the
// first argument before `--` that names a file or folder (the file's
// folder), or else the current folder.
func claimTables(args []string) (string, []string) {
	start := "."
	for _, a := range args {
		if a == "--" {
			break
		}
		if strings.HasPrefix(a, "-") {
			continue
		}
		if info, err := os.Stat(a); err == nil {
			start = a
			if !info.IsDir() {
				start = filepath.Dir(a)
			}
			break
		}
	}
	dir, err := filepath.Abs(start)
	if err != nil {
		return start, nil
	}
	for {
		if src, err := os.ReadFile(filepath.Join(dir, modules.ProjectFile)); err == nil {
			return dir, extensions.Tables(string(src))
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return start, nil
		}
		dir = parent
	}
}

var commandName = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

// Runs [name], which isn't a built-in command: an extension's command, or
// else a program named `vex-<name>` on the PATH. Returns the exit status.
func runExternal(name string, args []string, stdout, stderr io.Writer) int {
	unknown := func() int {
		fmt.Fprintf(stderr, "vex: unknown command %q\nRun 'vex help' for a list of commands.\n", name)
		return exitUsage
	}
	if !commandName.MatchString(name) {
		return unknown()
	}
	if startedByExtension() {
		code := unknown()
		fmt.Fprintf(stderr, "This vex was started by %s (%s is set), so it runs only built-in commands.\n", os.Getenv(extensionEnv), extensionEnv)
		return code
	}
	set := loadExtensions()
	if e, _ := set.Command(name); e != nil {
		if set.Err() != nil {
			return reportExtensions(set, stderr)
		}
		return handOff(set, e, append([]string{name}, args...), stdout, stderr)
	}
	if path, err := exec.LookPath("vex-" + name); err == nil {
		cmd := exec.Command(path, args...)
		cmd.Env = extensions.SetEnv(os.Environ(), "VEX="+vexPath(), "VEX_SDK="+set.Root, extensionEnv+"=vex-"+name)
		return runChild(cmd, path, stdout, stderr)
	}
	code := unknown()
	if set.Err() != nil {
		reportExtensions(set, stderr)
	}
	return code
}

// Prints the extension's help for its command or claimed command [name],
// from `<exec> help <name>`, and returns the exit status.
func extensionHelp(set *extensions.Set, e *extensions.Extension, name string, stdout, stderr io.Writer) int {
	return handOff(set, e, []string{"help", name}, stdout, stderr)
}

// Writes the installed extensions' commands and templates for `vex help`.
func printExtensions(w io.Writer) {
	if startedByExtension() {
		return
	}
	set := loadExtensions()
	for _, e := range set.List {
		fmt.Fprintf(w, "\n%s %s", e.Name, e.Version)
		if e.Description != "" {
			fmt.Fprintf(w, ": %s", e.Description)
		}
		fmt.Fprintln(w)
		if e.Err != nil {
			fmt.Fprintf(w, "  can't be used: %v\n", e.Err)
			continue
		}
		for _, c := range e.Commands {
			fmt.Fprintf(w, "  %-22s %s\n", c.Name, c.Summary)
		}
		if e.Claim != nil {
			fmt.Fprintf(w, "  %-22s %s\n", strings.Join(e.Claim.Commands, ", "), "in projects with ["+strings.Join(e.Claim.Tables, "] or [")+"] in "+modules.ProjectFile)
		}
		for _, t := range e.Templates {
			fmt.Fprintf(w, "  %-22s %s\n", "new "+templateChoice(t), t.Summary)
		}
	}
	if len(set.Errs) > 0 {
		fmt.Fprintf(w, "\nThe extensions in %s can't be used:\n", filepath.Join(set.Root, extensions.Folder))
		for _, err := range set.Errs {
			fmt.Fprintf(w, "  %s\n", strings.ReplaceAll(err.Error(), "\n", "\n  "))
		}
	}
}

// Returns how `vex new` chooses template [t], such as "--app".
func templateChoice(t *extensions.Template) string {
	if t.Flag != "" {
		return "--" + t.Flag
	}
	return "--template " + t.Name
}

// Writes the installed extensions' versions for `vex version`.
func printExtensionVersions(w io.Writer) {
	for _, e := range loadExtensions().List {
		if e.Err != nil {
			fmt.Fprintf(w, "%s %s (made for vex %s, so this vex can't use it)\n", e.Name, e.Version, e.Vex)
			continue
		}
		fmt.Fprintf(w, "%s %s\n", e.Name, e.Version)
	}
}

// Writes the templates of the installed extensions for `vex help new`.
func printTemplates(w io.Writer) {
	set := loadExtensions()
	if len(set.List) == 0 || set.Err() != nil {
		return
	}
	first := true
	for _, e := range set.List {
		for _, t := range e.Templates {
			if first {
				fmt.Fprint(w, "\nTemplates of the installed extensions:\n")
				first = false
			}
			fmt.Fprintf(w, "  %-22s %s (%s)\n", templateChoice(t), t.Summary, e.Name)
			for _, p := range t.Params {
				help := p.Help
				if p.HasDefault {
					help += fmt.Sprintf(" (default %q)", p.Default)
				}
				fmt.Fprintf(w, "    --%-18s %s\n", p.Name+" value", help)
			}
		}
	}
}

// Returns the doctor sections of the installed extensions' checks, from
// running each extension's `<exec> doctor --json <id>...` once.
func extensionSections() []*section {
	if startedByExtension() {
		return nil
	}
	set := loadExtensions()
	var list []*section
	if len(set.Errs) > 0 {
		s := &section{title: "Extensions", required: true}
		for _, err := range set.Errs {
			s.fail(err.Error(), "")
		}
		list = append(list, s)
	}
	for _, e := range set.List {
		if e.Err != nil {
			s := &section{title: e.Name, summary: e.Version, required: true}
			s.fail(e.Err.Error(), "")
			list = append(list, s)
			continue
		}
		if len(e.Checks) == 0 {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), extensionDoctorTimeout)
		cmd := exec.CommandContext(ctx, e.Executable(), e.DoctorArgs()...)
		cmd.Env = e.Environ(os.Environ(), vexPath(), set.Root)
		cmd.WaitDelay = extensionWaitDelay
		out, err := cmd.Output()
		cancel()
		results := e.ParseDoctor(string(out))
		for i, r := range results {
			c := e.Checks[i]
			if err != nil && r.Summary == "the extension printed no result for this check" {
				r.Summary = fmt.Sprintf("%s doctor failed: %v", e.Executable(), err)
			}
			s := &section{title: e.Name + ": " + c.Title, summary: r.Summary, required: r.Status == "error"}
			text := r.Details
			if text == "" {
				s.summary, text = "", r.Summary
			}
			if text == "" {
				text = r.Status
			}
			switch r.Status {
			case "ok":
				s.ok("%s", text)
			case "skipped":
				s.ok("skipped: %s", text)
			case "warning":
				s.warn(text, r.Fix)
			default:
				s.fail(text, r.Fix)
			}
			list = append(list, s)
		}
	}
	return list
}
