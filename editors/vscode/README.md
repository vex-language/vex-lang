# Vex for Visual Studio Code

Write, run, test and debug [Vex](https://vexlang.org) programs, a compiled language for native apps, in one extension.

![Errors as you type, inferred types and Run and Debug links above main](images/screenshot-editor.png)

## Features

- **Highlighting** from the grammar, then by what each name is, from the language server
- **Completion** of members, names and keywords, with **signature help** in calls
- **Errors as you type**, with **quick fixes** such as "Change to 'greet'"
- **Hover** with doc comments, **Go to Definition** and **Find All References**
- **Rename** a name everywhere it's used
- **Inlay hints** for inferred types, and highlights of the name under the cursor
- **Outline**, breadcrumbs and **Go to Symbol** in the file and the workspace
- **Format Document** with `vex fmt`, and on save when `editor.formatOnSave` is on
- **Run** and **Debug** links above `fn main`, and **Run Test** and **Debug Test** above each test
- **Testing view** listing every `test "name" { }` block of the workspace
- **Debugger** with breakpoints, the call stack and the variables of each frame
- **Tasks** for `build`, `run`, `test`, `check`, `fmt` and `doc`
- **72 snippets**, a getting-started walkthrough and **New Project**

![Stopped at a breakpoint with the variables of the frame](images/screenshot-debug.png)

## Requirements

The Vex SDK, with `vex` on the `PATH`:

```sh
curl -fsSL https://vexlang.org/install.sh | sh          # macOS and Linux
irm https://vexlang.org/install.ps1 | iex               # Windows PowerShell
```

Then run `vex doctor`. Debugging works on macOS and Linux and needs lldb with Python: the Xcode command line tools on macOS, the `lldb` package on Linux.

## Settings

| Setting | Default | What it does |
|---|---|---|
| `vex.path` | `""` | The `vex` executable or the SDK folder; empty looks on the `PATH` |
| `vex.env` | `{}` | Environment variables for `vex`, such as `CC` |
| `vex.server.enabled` | `true` | Starts the language server, `vex lsp` |
| `vex.codeLens.enabled` | `true` | Shows the Run, Debug and Run Test links |
| `vex.build.mode` | `release` | How Build, Run and the tests compile: `release` or `debug` |
| `vex.build.target` | `""` | The system Build builds for, as `vex build --target` |
| `vex.build.sanitizers` | `[]` | Sanitizers built into programs, as `--sanitize` |
| `vex.test.enabled` | `true` | Lists tests in the Testing view |
| `vex.test.timeout` | `30` | Seconds after which a running test fails |
| `vex.trace.server` | `off` | Logs the language server's messages |

## Commands

All are in the Command Palette under **Vex:**.

| Command | Shortcut (macOS) |
|---|---|
| Run Program | `Ctrl+Alt+R` (`Cmd+Alt+R`) |
| Debug Program | `F5` |
| Run Tests in File | `Ctrl+Alt+T` (`Cmd+Alt+T`) |
| Build | `Ctrl+Alt+B` (`Cmd+Alt+B`) |
| Run Tests in Project, Check for Errors, Format Project | |
| New Project, Add Dependency, Get Dependencies, Run Doctor | |
| Build (Debug), Build (Release), Build for Another System | |
| Open REPL, Show Generated C, Bind C Header, Generate Documentation | |
| Select Run Target, Deploy to a Board, Restart Language Server | |

## Links

- [Full guide to the extension](https://github.com/vex-language/vex-lang/blob/main/editors/vscode/GUIDE.md): debug configurations, tasks, snippets, troubleshooting
- [Vex documentation](https://vexlang.org/docs)
- [Report an issue](https://github.com/vex-language/vex-lang/issues)
- [Source on GitHub](https://github.com/vex-language/vex-lang/tree/main/editors/vscode)

Licensed under either of Apache 2.0 or MIT, at your option.
