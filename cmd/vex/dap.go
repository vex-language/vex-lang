package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/vex-language/vex-lang/compiler/cc"
	"github.com/vex-language/vex-lang/compiler/codegen"
	"github.com/vex-language/vex-lang/compiler/dap"
	"github.com/vex-language/vex-lang/compiler/modules"
)

const dapHelp = `Runs the Vex debug adapter, which an editor starts and talks to over
standard input and output with the Debug Adapter Protocol. It builds the
program with --debug and runs it under lldb: breakpoints are set by .vx
line, stepping goes from statement to statement, call stacks show Vex
function names and lines, and variables show Vex values, such as
[1, 2, 3] or Point(x: 1, y: 2), with the fields of structs and the
elements of lists below them. Evaluating takes a variable, its fields and
list elements, as in cart.items[0].price. The program's output shows in
the editor's debug console.

Launch arguments:
  program           the .vx file or project folder to debug
  args              the program's arguments
  cwd               the folder it runs in
  env               more environment variables, e.g. {"DEBUG": "1"}; the
                    program otherwise gets the adapter's environment, as
                    under vex run
  stopOnEntry       stop at the start of main
  test              debug the tests whose names contain this text instead of
                    main, or every test when it is ""; they run one after
                    another in the debugged process, without a time limit

It needs lldb with Python, such as that of Xcode's command line tools on
macOS, the lldb package on Linux or LLVM-MinGW on Windows; VEX_LLDB names
another one.

lldb runs without DEBUGINFOD_URLS, which Ubuntu and other distributions set
in every login shell: with it, lldb asks those servers for debug
information about each library the program loads, which adds seconds to
every launch, and longer when a server is slow. The program still
gets the variable. Set VEX_DAP_DEBUGINFOD=1 to let lldb use the servers.

To see why a session misbehaves, the adapter can log every message between
the editor, itself and lldb: the breakpoints and whether they were verified,
where and why the program stopped, and lines lldb printed. Set
VEX_DAP_TRACE to a file to append to, or to "stderr", or pass --trace with
the same. The log holds the launch arguments, the environment given in them
and the program's output, so look it over before sharing it. The rest of
the program's environment, which comes from the editor and the adapter, is
never logged: the log says only how many variables it has. In VS Code, set
"vex.env": { "VEX_DAP_TRACE": "/tmp/vex-dap.log" }.

In VS Code, the Vex extension (editors/vscode) registers the "vex" debug
type; a launch.json configuration:

  { "type": "vex", "request": "launch", "name": "Debug",
    "program": "${workspaceFolder}/main.vx" }

In Neovim with nvim-dap:

  local dap = require('dap')
  dap.adapters.vex = { type = 'executable', command = 'vex', args = { 'dap' } }
  dap.configurations.vex = {
    { type = 'vex', request = 'launch', name = 'Debug', program = '${file}' },
  }
`

func runDAP(args []string, stdout, stderr io.Writer) int {
	return serveDAP(args, os.Stdin, stdout, stderr)
}

// Runs the debug adapter for the command line [args], reading requests from
// [in].
func serveDAP(args []string, in io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("dap", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	to := fs.String("trace", os.Getenv("VEX_DAP_TRACE"), "")
	if fs.Parse(args) != nil || fs.NArg() > 0 {
		fmt.Fprintln(stderr, "Usage: vex dap [--trace <file | stderr>]")
		return exitUsage
	}
	opts := dap.Options{Build: buildForDebugger}
	switch *to {
	case "":
	case "stderr":
		opts.Trace = stderr
	default:
		// The log can hold secrets from the launch environment.
		f, err := os.OpenFile(*to, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
		if err != nil {
			fmt.Fprintf(stderr, "vex dap: can't open the trace file: %v\n", err)
			return exitError
		}
		defer f.Close()
		opts.Trace = f
	}
	if opts.Trace != nil {
		fmt.Fprintf(opts.Trace, "vex dap %s, process %d, %s\n", modules.Version(), os.Getpid(), time.Now().Format(time.RFC3339))
	}
	if err := dap.Serve(in, stdout, opts); err != nil {
		fmt.Fprintf(stderr, "vex dap: %v\n", err)
		return exitError
	}
	return exitOK
}

// Builds the program at [path] with debug information into the folder
// [dir], as `vex build --debug` does, or as `vex test --debug` does with
// [tests], and returns the executable and what a debugger needs to show
// its values.
func buildForDebugger(path, dir string, tests bool, log io.Writer) (string, *codegen.DebugInfo, error) {
	loader := load
	if tests {
		loader = loadTests
	}
	prog, info, code := loader(path, log)
	if code != exitOK {
		return "", nil, errors.New("the program has errors")
	}
	name := prog.Name
	if name == "" {
		name = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	}
	opts := prog.CCOptions()
	opts.Debug = true
	opts.KeepC = filepath.Join(dir, name+".c")
	exe := cc.Host().Executable(filepath.Join(dir, name))
	gen := genOptions(prog, info, true, opts)
	gen.Debug = &codegen.DebugInfo{}
	src := generate(prog, info, gen) + keptCMarker
	if err := cc.CompileWith(src, exe, opts); err != nil {
		return "", nil, err
	}
	return exe, gen.Debug, nil
}
