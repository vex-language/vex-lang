package main

import (
	"fmt"
	"io"
	"os"

	"github.com/vex-language/vex-lang/compiler/lsp"
	"github.com/vex-language/vex-lang/compiler/modules"
)

const lspHelp = `Runs the Vex language server, which an editor starts and talks to over
standard input and output with the Language Server Protocol. It shows
errors and warnings as you type, the type and doc comment of a name on
hover, goes to definitions, finds references, renames across the project,
completes names and members, shows the parameters of a call, offers
quick fixes for the compiler's hints, and formats documents as vex fmt
does, so the editor can format on save. A document with syntax errors is
left as it is.

It also lists a file's declarations for the editor's outline, finds the
declarations of the project by name, highlights the uses of the name
under the cursor, tells the editor what each name is (a parameter, a
property, an enum case and so on) for semantic highlighting, and shows
the types of variables declared without one as inlay hints.

A file inside a folder with a package.toml is checked with its whole
project, its modules and packages; any other file is checked on its own.

Point an editor at the command 'vex lsp' for files ending in .vx, e.g. in
Neovim:

  vim.lsp.config('vex', { cmd = { 'vex', 'lsp' }, filetypes = { 'vex' } })
  vim.lsp.enable('vex')

or in Helix's languages.toml:

  [language-server.vex]
  command = "vex"
  args = ["lsp"]
`

func runLSP(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 {
		fmt.Fprintln(stderr, "Usage: vex lsp")
		return exitUsage
	}
	if err := lsp.Serve(os.Stdin, stdout, lsp.Options{Version: modules.Version()}); err != nil {
		fmt.Fprintf(stderr, "vex lsp: %v\n", err)
		return exitError
	}
	return exitOK
}
