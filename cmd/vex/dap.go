package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/vex-language/vex-lang/compiler/cc"
	"github.com/vex-language/vex-lang/compiler/codegen"
	"github.com/vex-language/vex-lang/compiler/dap"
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
  env               more environment variables, e.g. {"DEBUG": "1"}
  stopOnEntry       stop at the start of main
  test              debug the tests whose names contain this text instead of
                    main, or every test when it is ""; they run one after
                    another in the debugged process, without a time limit

It needs lldb with Python, such as that of Xcode's command line tools on
macOS or the lldb package on Linux; VEX_LLDB names another one. Pausing a
running program isn't supported on Windows.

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
	if len(args) > 0 {
		fmt.Fprintln(stderr, "Usage: vex dap")
		return exitUsage
	}
	if err := dap.Serve(os.Stdin, stdout, dap.Options{Build: buildForDebugger}); err != nil {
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
