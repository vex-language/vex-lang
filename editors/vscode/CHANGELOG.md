# Changelog

## 0.3.0

### Changed

- A shorter Marketplace page, with screenshots; the full guide moved to GUIDE.md.
- The gallery banner uses the Vex Night color, #0B1220.

### Added

- Integration tests for references, rename, signature help, quick fixes and snippets, and a way to run them against a packaged `.vsix`.

## 0.2.0

### Added

- An extension icon and gallery banner.
- Outline, breadcrumbs and Go to Symbol in Editor for types, members, functions, constants and tests.
- Run and Debug links above `fn main`, and Run Test links above each test.
- A status bar item with the Vex version that opens a list of commands.
- Commands: Build, Build (Debug), Build (Release), Build for Another System, Check for Errors, Run Program with Arguments, Run Tests in Project, Format Project, Generate Documentation, New Project, Add Dependency, Get Dependencies, Run Doctor, Open REPL, Deploy to a Board, Show Generated C, Bind C Header, Show Version, Open Documentation and Show Language Server Output.
- Settings: `vex.env`, `vex.trace.server`, `vex.codeLens.enabled`, `vex.build.mode`, `vex.build.target`, `vex.build.sanitizers` and `vex.test.timeout`.
- Tasks for `check`, `fmt`, `doc`, `get`, `doctor` and `deploy`, with `programArgs`, `mode` and `host` properties.
- A getting-started walkthrough, an editor context menu, Explorer context menu entries and keyboard shortcuts.
- Highlighting of `vex` code blocks in Markdown, and of `extension type`, `private(set)`, `pub(init)`, `didSet`, `oldValue`, `it`, `union` and the stream, channel and derived-interface types.
- 35 more snippets, 72 in all.
- Workspace Trust support: nothing runs `vex` in an untrusted folder.
- Semantic highlighting, inlay hints for inferred types, highlights of the name under the cursor and Go to Symbol in Workspace, from the language server.
- Debug Test links and a debug profile in the Testing view, with the `test` launch attribute.
- A run target in the status bar: this computer or a board over SSH, picked with Select Run Target.
- App projects are left to the Vex UI extension when it is installed: the run target and the Run and Debug links above `fn main` are hidden for them.
- An API for other extensions: `activeProject()`, `vexPath()` and `client()`.
- The licenses in the package, and a release workflow for the VS Code Marketplace and Open VSX.

### Changed

- `vex` is also looked up in the folders installers use, for editors started without the shell's `PATH`, and `vex.path` may name the SDK folder.
- Tests of a project run through the project, so that a test file sees the rest of its module, and several files of one project run as a single `vex test`.
- The outline comes from the language server when it has one, and from the file's text otherwise.
- Flags of a `run` task go before the program, and its program arguments after `--`.

## 0.1.0

- Highlighting, snippets, the language server, format on save, Run and Debug buttons, tasks for `vex build`, `run` and `test`, and a test explorer.
