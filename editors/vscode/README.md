# Vex for Visual Studio Code

Support for the [Vex](https://vexlang.org) language in VS Code.

## Features

- **Highlighting** of `.vx` files: keywords, strings with `{interpolation}` and format specs, multi-line `"""` and raw `r"..."` strings, `//`, nesting `/* */` and `///` doc comments with `[references]`, numbers, types, `extern` declarations and `test` blocks.
- **The language server**, `vex lsp`: errors as you type, hover with doc comments, go to definition, find references, rename, completion, signature help and quick fixes.
- **Format on save** through the language server, as `vex fmt` formats.
- **Run and Debug buttons** in the editor title. Run builds and runs the file's project, or the file when it has no `package.toml`, with `vex run`. Debug starts `vex dap`, the debug adapter, and needs a `vex` that has it.
- **Tasks** for `vex build`, `vex run` and `vex test` (Terminal > Run Task), with compiler errors shown in the Problems view.
- **A test explorer** that lists the `test "name" { }` blocks of the workspace and runs a file's tests, or a single test, with `vex test`.
- **Snippets** for `fn`, `struct`, `enum`, `interface`, `match`, `test`, `async fn`, `if let`, `guard`, `extern fn`, `extern struct` and more.

## Requirements

Install Vex and make sure `vex` is on the `PATH`, or set `vex.path` to the executable.

## Settings

| Setting | Default | Description |
|---|---|---|
| `vex.path` | `""` | The `vex` executable; when empty, `vex` is looked up on the `PATH` |
| `vex.server.enabled` | `true` | Starts the language server |
| `vex.test.enabled` | `true` | Lists tests in the Testing view |

The extension turns on `editor.formatOnSave` for Vex files; set it to `false` under `"[vex]"` to turn it off.

## Debugging

Press F5 in a `.vx` file to debug it without a `launch.json`, or add a configuration:

```json
{
  "type": "vex",
  "request": "launch",
  "name": "Debug Vex program",
  "program": "${file}",
  "args": [],
  "cwd": "${workspaceFolder}",
  "env": {}
}
```

`program` is a `.vx` file or a project folder; `env` adds environment variables and `stopOnEntry` stops at the start of `main`. The extension starts `vex dap` and talks to it over standard input and output.

## Tasks

```json
{
  "type": "vex",
  "command": "build",
  "target": "app",
  "args": ["--debug"]
}
```

`command` is `build`, `run` or `test`; `target` is a file or folder and defaults to the workspace folder. The `$vex` problem matcher reads the compiler's errors.

## Development

```sh
npm install
npm run build      # compiles to out/ and writes out/snippets.json
npm run lint
npm test           # snippets, test output parsing and grammar snapshots
npm run package    # writes vex-<version>.vsix
```

Press F5 with this folder open to start an Extension Development Host. After changing the grammar, update the snapshots in `test/grammar` with `npm run test:grammar:update` and check the differences.

The snippets come from `editors/snippets/vex.json`, shared with other editors; `npm run build` checks them and copies them into the extension.
