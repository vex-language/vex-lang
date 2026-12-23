# Vex for Visual Studio Code: the full guide

Language support for [Vex](https://vexlang.org), a compiled language for native apps: highlighting, code intelligence, formatting, building, running, debugging, tests and project tools in one extension.

The extension is a thin client of the `vex` command. The compiler, the language server (`vex lsp`), the formatter (`vex fmt`), the debug adapter (`vex dap`) and the test runner (`vex test`) are the ones your builds and CI use, so the editor and the command line always agree.

## Contents

- [Features](#features)
- [Requirements](#requirements)
- [Quick start](#quick-start)
- [Code intelligence](#code-intelligence)
- [Running and building](#running-and-building)
- [Debugging](#debugging)
- [Testing](#testing)
- [Tasks](#tasks)
- [Projects and dependencies](#projects-and-dependencies)
- [C interop tools](#c-interop-tools)
- [Commands](#commands)
- [Settings](#settings)
- [Keyboard shortcuts](#keyboard-shortcuts)
- [Snippets](#snippets)
- [Security and privacy](#security-and-privacy)
- [Troubleshooting](#troubleshooting)
- [Known limits](#known-limits)
- [API for other extensions](#api-for-other-extensions)
- [Development](#development)
- [Support](#support)
- [License](#license)

## Features

| Area | What you get |
|---|---|
| Editing | Syntax highlighting, bracket matching, auto-indent, `///` comment continuation, folding, 72 snippets, highlighting of `vex` code blocks in Markdown |
| Code intelligence | Errors and warnings as you type, hover with doc comments, go to definition, find references, rename, completion, signature help, quick fixes, semantic highlighting, inlay hints for inferred types |
| Navigation | Outline, breadcrumbs, sticky scroll, **Go to Symbol in Editor** and **Go to Symbol in Workspace**, and highlighting of every use of the name under the cursor |
| Formatting | Format on save and **Format Document** in the one Vex style; **Format Project** for every file |
| Running | Run from the editor title, the **Run** link above `fn main`, the context menu or a shortcut, with or without program arguments, on this computer or on a board over SSH |
| Building | Release and debug builds, sanitizers, and cross builds for six systems |
| Debugging | Breakpoints, stepping, call stacks, variables shown as Vex values, hover evaluation, for programs and for single tests |
| Testing | Testing view with every `test` block, **Run Test** and **Debug Test** links, failures shown at the failing line with both sides of the comparison |
| Projects | New program or package, add and download dependencies, API documentation, REPL, deploy to a board over SSH |
| Tooling | `vex doctor`, generated C viewer, C header binding, status bar item with the Vex version |

## Requirements

| Requirement | Notes |
|---|---|
| Visual Studio Code 1.91 or newer | Also works in editors built on it that support the same extension API |
| Vex | `brew install vex-language/tap/vex` on macOS and Linux; see the [install guide](https://vexlang.org/docs/install) for Windows and the SDK archives |
| A C toolchain | Used by `vex` to build programs. `vex doctor` reports what is missing and how to install it |
| lldb with Python | Only for debugging. Part of the Xcode command line tools on macOS; the `lldb` package on Linux |

The extension finds `vex` on the `PATH` and in the folders installers use (`/opt/homebrew/bin`, `/usr/local/bin`, `~/.vex/bin`, `~/.local/bin`). Set `vex.path` when it is somewhere else.

## Quick start

1. Install Vex and run `vex doctor` in a terminal.
2. Install this extension and open a folder with `.vx` files, or run **Vex: New Project...** from the Command Palette.
3. Open `main.vx` and press the play button, or the **Run** link above `fn main`.
4. Press `F5` to debug, and open the **Testing** view to run the tests.

**Welcome: Open Walkthrough...** in the Command Palette, then **Get Started with Vex**, walks through the same steps inside the editor.

## Code intelligence

Provided by the language server, `vex lsp`, which the extension starts for each window:

- **Diagnostics** as you type, with the compiler's own messages and hints.
- **Hover** shows a declaration's signature and its `///` doc comment.
- **Go to Definition**, **Find All References** and **Rename Symbol** across the project's modules.
- **Completion** after `.`, `:` and inside import strings; **signature help** inside calls.
- **Quick fixes** for diagnostics whose hint is a known edit.
- **Format Document** and format on save.
- **Semantic highlighting** colours each name by what it is: a parameter, a property, an enum case, a type parameter, a constant and so on.
- **Inlay hints** show the type of a variable declared without one, such as `let page: string = fetch(url)`, except where the value says it: a number, a string or `User(...)`. They follow the editor's `editor.inlayHints.enabled` setting.
- **Highlights** of every use of the name under the cursor, and **Go to Symbol in Workspace** across the open projects.

The Outline view, breadcrumbs and **Go to Symbol in Editor** list structs, enums and their cases, interfaces, extensions, type aliases, functions, methods, getters and setters, operators, fields, constants, variables and tests. With a `vex` that has no outline of its own, or with the language server turned off, the extension reads the outline from the file's text instead.

**Vex: Restart Language Server** restarts it, and **Vex: Show Language Server Output** opens its log. Set `vex.trace.server` to `verbose` to log every message.

## Running and building

| Action | How |
|---|---|
| Run the program | Play button, **Run** above `fn main`, or `Ctrl+Alt+R` / `Cmd+Alt+R` |
| Run with arguments | **Vex: Run Program with Arguments...**; the last arguments are remembered per workspace |
| Build | `Ctrl+Alt+B` / `Cmd+Alt+B`, **Terminal > Run Build Task**, or **Vex: Build** |
| Debug or release build | **Vex: Build (Debug)** and **Vex: Build (Release)**, or the `vex.build.mode` setting |
| Cross build | **Vex: Build for Another System...** picks one of `linux-x64`, `linux-arm64`, `linux-armv7`, `macos-arm64`, `macos-x64`, `windows-x64` |
| Check without building | **Vex: Check for Errors** |

**Run target.** The status bar shows where Run starts the program: **This computer**, or a board. **Vex: Select Run Target...** lists this computer, the board the `[deploy]` section of `package.toml` names, and the boards you added. With a board picked, Run builds for the board's system, copies the program there over SSH and runs it with `vex deploy`, showing its output in the terminal.

**App projects.** A project whose `package.toml` has an `[app]` section, or with `ios` or `android` folders beside it, is an app. When the **Vex UI** extension (`vex-language.vex-ui`) is installed, it picks the device and runs and debugs the app, so for such a project this extension hides its run target and the Run and Debug links above `fn main`. Test links, the Testing view and everything else stay.

A file inside a project (a folder with `package.toml`) runs and builds the project; a lone `.vx` file runs by itself. Compiler errors land in the **Problems** view through the `$vex` problem matcher.

`vex.build.sanitizers` builds the address, undefined-behaviour or thread sanitizer into programs, and `vex.env` sets `CC`, `VEX_CFLAGS` and the Linux sysroot variables for cross builds.

## Debugging

Press `F5` in a `.vx` file to debug it without a `launch.json`, or add a configuration:

```json
{
  "type": "vex",
  "request": "launch",
  "name": "Debug Vex program",
  "program": "${workspaceFolder}",
  "args": ["--port", "8080"],
  "cwd": "${workspaceFolder}",
  "env": { "LOG_LEVEL": "debug" },
  "stopOnEntry": false
}
```

| Attribute | Meaning |
|---|---|
| `program` | A `.vx` file or a project folder. Defaults to the active file's project |
| `args` | Arguments passed to the program |
| `cwd` | The working directory of the program |
| `env` | More environment variables for the program |
| `stopOnEntry` | Stops at the start of `main` |
| `test` | Debugs the tests whose names contain this text instead of `main`, or every test when it is `""`. `program` is then the test's file or the project |

The extension starts `vex dap`, which builds the program with debug information and runs it under lldb. Breakpoints are set on Vex lines, and variables show as Vex values.

**Debugging tests.** The **Debug Test** link above a test, and the debug button of the Testing view, start the debugger on that test. The tests then run one after another inside the debugged process, without the time limit.

## Testing

Every `test "name" { }` block of the workspace is listed in the **Testing** view, grouped by file, and has a **Run Test** link above it.

- Run or debug a single test, a file or everything from the Testing view or the gutter.
- A failure is reported at the line that failed, with the message and the values on both sides of the comparison.
- Tests of a project run through the project, so they see the rest of their module; several files of one project run as a single `vex test`.
- `vex.test.timeout` changes the 30-second limit of a test.

**Vex: Run Tests in File** and **Vex: Run Tests in Project** run them in the terminal instead.

## Tasks

The extension provides `build`, `run`, `test`, `check`, `fmt` and `doc` tasks for every workspace folder under **Terminal > Run Task**. Custom tasks go in `tasks.json`:

```json
{
  "version": "2.0.0",
  "tasks": [
    {
      "type": "vex",
      "command": "build",
      "target": "${workspaceFolder}",
      "mode": "release",
      "args": ["--target", "linux-arm64", "-o", "dist/app"],
      "group": "build",
      "problemMatcher": "$vex",
      "label": "vex: build for the board"
    },
    {
      "type": "vex",
      "command": "run",
      "programArgs": ["--port", "8080"],
      "label": "vex: run the server"
    }
  ]
}
```

| Property | Meaning |
|---|---|
| `command` | `build`, `run`, `test`, `check`, `fmt`, `doc`, `get`, `doctor` or `deploy` |
| `target` | The file or folder to work on. Defaults to the workspace folder |
| `args` | More flags for `vex`, such as `--traces` |
| `programArgs` | Arguments for the program that `vex run` starts |
| `mode` | `debug` or `release`, whatever `vex.build.mode` says |
| `host` | For `deploy`: the board, as `user@host` with an optional `:folder` |

## Projects and dependencies

| Command | What it does |
|---|---|
| **Vex: New Project...** | Creates a program or a package with `vex new` and opens it |
| **Vex: Add Dependency...** | Adds a repository, with an optional `@version`, to `package.toml` with `vex get` |
| **Vex: Get Dependencies** | Downloads what `package.toml` lists and writes `package.lock` again |
| **Vex: Generate Documentation** | Writes the API documentation to `doc/` with `vex doc` and opens it in the browser |
| **Vex: Open REPL** | Opens `vex repl` in a terminal, with the project's imports available |
| **Vex: Deploy to a Board...** | Builds for a board, copies the program over SSH and runs it there with `vex deploy`. Uses the `[deploy]` section of `package.toml` when there is one |

The dependency commands are also in the context menu of `package.toml` in the Explorer.

## C interop tools

- **Vex: Show Generated C** opens the C code that `vex emit-c` generates for the active program, beside the editor.
- **Vex: Bind C Header...** writes Vex declarations for a C header with `vex bind c` and opens them in a new editor. It is also in the Explorer context menu of `.h` files.

## Commands

All commands are in the Command Palette under **Vex**, and in the list the status bar item opens.

| Command | ID |
|---|---|
| **Vex: Run Program** | `vex.run` |
| **Vex: Run Program with Arguments...** | `vex.runWithArgs` |
| **Vex: Debug Program** | `vex.debug` |
| **Vex: Run Tests in File** | `vex.test` |
| **Vex: Run Tests in Project** | `vex.testProject` |
| **Vex: Build** | `vex.build` |
| **Vex: Build (Debug)** | `vex.buildDebug` |
| **Vex: Build (Release)** | `vex.buildRelease` |
| **Vex: Build for Another System...** | `vex.buildFor` |
| **Vex: Check for Errors** | `vex.check` |
| **Vex: Format Project** | `vex.formatProject` |
| **Vex: Generate Documentation** | `vex.generateDocs` |
| **Vex: New Project...** | `vex.newProject` |
| **Vex: Add Dependency...** | `vex.addDependency` |
| **Vex: Get Dependencies** | `vex.getDependencies` |
| **Vex: Run Doctor** | `vex.doctor` |
| **Vex: Open REPL** | `vex.repl` |
| **Vex: Select Run Target...** | `vex.selectTarget` |
| **Vex: Deploy to a Board...** | `vex.deploy` |
| **Vex: Show Generated C** | `vex.showGeneratedC` |
| **Vex: Bind C Header...** | `vex.bindHeader` |
| **Vex: Show Version** | `vex.showVersion` |
| **Vex: Show Commands** | `vex.showCommands` |
| **Vex: Open Documentation** | `vex.openDocs` |
| **Vex: Restart Language Server** | `vex.restartServer` |
| **Vex: Show Language Server Output** | `vex.showOutput` |

## Settings

| Setting | Default | Description |
|---|---|---|
| `vex.path` | `""` | The `vex` executable, or the folder of the Vex SDK. Empty looks it up on the `PATH` and in the folders installers use |
| `vex.env` | `{}` | Environment variables for `vex`, such as `CC`, `VEX_CFLAGS` or `VEX_SYSROOT_LINUX_ARM64` |
| `vex.server.enabled` | `true` | Starts the language server |
| `vex.trace.server` | `off` | Logs the messages between the editor and the language server: `off`, `messages` or `verbose` |
| `vex.codeLens.enabled` | `true` | Shows **Run**, **Debug** and **Run Test** links in the editor |
| `vex.build.mode` | `release` | `release` or `debug`, for **Build**, **Run** and the tests |
| `vex.build.target` | `""` | The system **Build** builds for. Empty builds for this system |
| `vex.build.sanitizers` | `[]` | Sanitizers built into programs: `address`, `undefined`, `thread` |
| `vex.test.enabled` | `true` | Lists tests in the Testing view. Takes effect after a window reload |
| `vex.test.timeout` | `30` | The seconds after which a running test fails |

The extension turns on format on save for Vex files and sets four-space indentation, as `vex fmt` writes it. To turn format on save off:

```json
"[vex]": { "editor.formatOnSave": false }
```

`vex.path` and `vex.env` can be set per machine, user or workspace, and are ignored in untrusted workspaces.

## Keyboard shortcuts

| Shortcut | macOS | Command |
|---|---|---|
| `Ctrl+Alt+R` | `Cmd+Alt+R` | Run Program |
| `Ctrl+Alt+T` | `Cmd+Alt+T` | Run Tests in File |
| `Ctrl+Alt+B` | `Cmd+Alt+B` | Build |
| `F5` | `F5` | Debug Program |

The shortcuts apply only while a Vex file has focus, and can be changed in **Keyboard Shortcuts**.

## Snippets

Type a prefix and press `Tab`. The snippets are shared with the other editor plugins and live in `editors/snippets/vex.json`.

<details>
<summary>All 72 snippets</summary>

| Prefix | Inserts |
|---|---|
| `fn` | Function |
| `fnr` | Function with a result |
| `fne` | One-line function |
| `fng` | Generic function |
| `pfn` | Function usable from other modules |
| `sfn` | Static function |
| `afn` | Async function |
| `gen` | Generator that yields values |
| `stream` | Async function that yields a stream |
| `closure` | Closure |
| `closureb` | Closure with a body |
| `main` | Main function |
| `amain` | Async main function |
| `let` | Variable that isn't assigned again |
| `var` | Variable |
| `const` | Constant |
| `struct` | Struct |
| `structi` | Struct that implements an interface |
| `structg` | Generic struct |
| `init` | Init block |
| `didset` | Field with a didSet block |
| `tostring` | Custom printing with toString |
| `enum` | Enum |
| `enumv` | Enum whose cases carry values |
| `enumr` | Enum with raw values |
| `interface` | Interface |
| `sealed` | Sealed interface |
| `extension` | Extension of an existing type |
| `exttype` | Extension type that wraps one value |
| `typedef` | Type alias |
| `get` | Getter |
| `set` | Setter |
| `operator` | Operator |
| `match` | Match expression |
| `matchv` | Match expression stored in a variable |
| `if` | If statement |
| `ife` | If-else statement |
| `elif` | Else-if branch |
| `ifv` | If as a value |
| `iflet` | Unwraps an optional with if let |
| `ifcase` | Tests a value against a pattern |
| `guard` | Guard statement |
| `guardlet` | Unwraps an optional with guard let |
| `for` | For loop over a collection |
| `fori` | For loop with index and item |
| `forr` | For loop over a range |
| `forawait` | Loop over a stream |
| `while` | While loop |
| `whilelet` | Loops while an optional has a value |
| `repeat` | Repeat-while loop |
| `defer` | Defer block |
| `trycatch` | Handles an error with try ... catch |
| `tryc` | Try statement with a catch block |
| `tryq` | Gives a default when a call fails |
| `tryawait` | Awaits a call that may fail |
| `throw` | Throws an error |
| `isorun` | Runs work on another core |
| `isospawn` | Starts an isolate |
| `channel` | Channel between isolates |
| `pln` | Prints a line |
| `assert` | Assertion with a message |
| `test` | Test block |
| `testt` | Test block that may use try |
| `expect` | Expectation in a test |
| `doc` | Doc comment |
| `import` | Import a module |
| `externfn` | C function declaration |
| `externstruct` | C struct declaration |
| `externtype` | C pointer type |
| `externenum` | C enum declaration |
| `externconst` | C constant |
| `exportfn` | Function callable from C |

</details>

## Security and privacy

- **No telemetry.** The extension collects and sends nothing. It makes no network requests of its own; `vex get` downloads the packages you ask for.
- **Workspace Trust.** In an untrusted folder the extension only highlights code, offers snippets and shows the outline. It doesn't start the language server, list tests or run `vex` until the folder is trusted, and it ignores a workspace's `vex.path` and `vex.env`.
- **What runs.** Only the `vex` executable is started, with the arguments shown in the terminal for every task. Programs you run, test or debug are your own code.
- **Dependencies.** The extension has one runtime dependency, `vscode-languageclient`, pinned to an exact version.

## Troubleshooting

| Symptom | What to do |
|---|---|
| "couldn't start vex" | Run `vex version` in a terminal. If it works there, set `vex.path` to the path `which vex` prints (`where vex` on Windows): an editor started from the Dock or Start menu may not have the shell's `PATH` |
| No errors, hover or completion | Check `vex.server.enabled`, run **Vex: Restart Language Server**, and read **Vex: Show Language Server Output** |
| Builds fail before compiling | Run **Vex: Run Doctor**; it reports a missing C compiler and how to install it |
| The debugger doesn't start | Debugging needs lldb with Python. Install the Xcode command line tools (`xcode-select --install`) or the `lldb` package, or point `VEX_LLDB` at another lldb through `vex.env` |
| Tests are missing from the Testing view | Tests are found in `.vx` files outside `node_modules`, `.git`, `build` and `out`. Check `vex.test.enabled` and press **Refresh Tests** |
| Format on save does nothing | The file must be free of syntax errors, and the language server must be running |
| The status bar shows a warning | `vex` wasn't found. Click the item, or set `vex.path` |

When reporting a problem, include the output of **Vex: Show Version**, `vex doctor -v` and the **Vex Language Server** output.

## Known limits

- Semantic highlighting, inlay hints, the server's outline and debugging a test need a `vex` that has them; with an older one the extension falls back to grammar highlighting and its own outline, and says so when a test can't be debugged.
- Pausing a running program in the debugger isn't supported on Windows.
- The run target is this computer or a board over SSH. Simulators, emulators and phones are picked in the Vex UI extension.
- Debugging runs on the computer the editor runs on, not on a board.

## API for other extensions

`activate` returns an API that other extensions, such as Vex UI, use to share this extension's `vex` and language server instead of starting their own:

```ts
const vex = vscode.extensions.getExtension("vex-language.vex");
const api = await vex?.activate();
api.activeProject(); // the project folder of the active editor, or of the first workspace folder, or undefined
api.vexPath();       // the vex executable the extension runs, after vex.path and the install folders
api.client();        // the LanguageClient of the running vex lsp, or undefined when it doesn't run
```

## Development

```sh
cd editors/vscode
npm install
npm run build      # compiles to out/ and writes out/snippets.json
npm run lint
npm test           # snippets, unit tests and grammar snapshots
npm run test:integration   # loads the extension in VS Code and checks it end to end
npm run package    # writes vex-<version>.vsix
```

The integration tests open a fixture project in VS Code and check the outline, semantic tokens, inlay hints, the editor links, tasks, hover, definition, completion, diagnostics, formatting, a build, the Testing view's run, project creation and debug sessions stopped at a breakpoint in a program and in a test. They download VS Code unless `VSCODE_PATH` names an installed one, use the `vex` on the `PATH` or the one `VEX` names, and skip what needs `vex` when there is none.

Press `F5` with this folder open to start an Extension Development Host. Install a packaged build with `code --install-extension vex-<version>.vsix`.

| Path | Holds |
|---|---|
| `src/extension.ts` | Activation and command registration |
| `src/client.ts` | The language server client |
| `src/commands.ts` | Build, project, documentation and tool commands |
| `src/tasks.ts` | The task provider |
| `src/debug.ts` | The debug configuration provider and adapter factory |
| `src/testing.ts`, `src/testParse.ts` | The Testing view and the parser of `vex test` output |
| `src/editor.ts`, `src/outline.ts` | The outline and the Run, Debug and Run Test links |
| `src/status.ts` | The status bar item |
| `src/target.ts`, `src/app.ts` | The run target picker, and the app projects it leaves to Vex UI |
| `syntaxes/` | The TextMate grammars for Vex and for Vex code blocks in Markdown |
| `walkthrough/` | The pages of the getting-started walkthrough |
| `test/` | Unit tests and grammar snapshots |

After changing the grammar, update the snapshots in `test/grammar` with `npm run test:grammar:update` and review the differences. `npm run build` checks `editors/snippets/vex.json` and copies it into the extension.

### Releasing

Pushing a tag `vscode-v<version>` that matches `package.json` runs the **VS Code extension release** workflow, which lints, tests and packages the extension and publishes it to the VS Code Marketplace and Open VSX. It needs the repository secrets `VSCE_PAT` and `OVSX_PAT`, and skips a registry whose secret is missing. Running the workflow by hand publishes nothing.

## Support

- Documentation: <https://vexlang.org/docs>
- Issues: <https://github.com/vex-language/vex-lang/issues>
- Changes in each version: [CHANGELOG.md](CHANGELOG.md)

## License

Licensed under either of the Apache License, Version 2.0 or the MIT license, at your option, like Vex itself.
