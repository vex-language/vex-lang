# Vex for JetBrains IDEs

Vex language support for IntelliJ IDEA (including the free edition), Android Studio, CLion, GoLand, PyCharm, WebStorm and the other JetBrains IDEs, from version 2025.2 on:

- highlighting of `.vx` files, with bracket matching, comment toggling and the Vex file icon,
- the language server, `vex lsp`: errors as you type, hover, go to definition, find references, rename, completion, signature help, quick fixes and formatting,
- run configurations for `vex run` and `vex test`, with test results in the test runner tree and links from errors to their `.vx` lines,
- debugging with `vex dap`: breakpoints, stepping, the call stack, variables and watches,
- the [shared snippets](../snippets) as live templates: type `fn`, `struct`, `match` or `test` in a `.vx` file and press Tab.

It needs [Vex](https://vexlang.org) installed, and the LSP4IJ plugin, which runs the language server and the debugger.

## Install

Install **Vexlang Support** from the [JetBrains Marketplace](https://plugins.jetbrains.com/plugin/37641-vexlang-support): in **Settings | Plugins**, search the **Marketplace** tab for **Vexlang Support**, click **Install**, accept LSP4IJ when the IDE offers it, and restart the IDE. Code completion needs a Vex release newer than 1.0.0-rc.1.

To try an unreleased build, download the `vex-jetbrains` artifact of a CI run, or build it (see below), then choose **Install Plugin from Disk...** from the gear icon in **Settings | Plugins** and pick the zip without unzipping it.

If `vex` isn't on the `PATH` the IDE sees (an IDE started from the Dock or Finder on macOS doesn't get your shell's `PATH`), set it in **Settings | Languages & Frameworks | Vex**. The same page turns the language server off.

## Use

- **Run**: right-click a `.vx` file with `fn main`, or a folder with a `package.toml`, and choose **Run**. A file inside a project runs its whole project, as `vex run` does.
- **Test**: right-click a file with `test "name" { }` blocks and choose **Run 'Tests in ...'**. Results show in the test runner; double-click a test to open its block.
- **Debug**: put breakpoints in the gutter of a `.vx` file, right-click it and choose **Debug**. Debugging needs lldb with Python, as `vex dap` does: Xcode's command line tools on macOS, the `lldb` package on Linux.
- **Run | Edit Configurations** holds the saved configurations. The **Vex** type takes the command (`vex run` or `vex test`), the file or folder, flags such as `--debug`, `--sanitize=address` or `-filter name`, program arguments, the working directory and environment variables. The **Vex Debug** type takes the program, its arguments, the working directory, environment variables and whether to stop at the start of `main`.

## Build

The build needs JDK 17 or later to run Gradle; it downloads JDK 21, the IDE it builds against and LSP4IJ on first use (about 1.5 GB in the Gradle cache).

```sh
cd editors/jetbrains
./gradlew buildPlugin    # build/distributions/vex-jetbrains-<version>.zip
./gradlew test           # tests in a headless IDE
./gradlew verifyPlugin   # checks compatibility with the IDE in gradle.properties
./gradlew runIde         # starts an IDE with the plugin installed
```

The highlighting comes from the VS Code extension's grammar, `editors/vscode/syntaxes/vex.tmLanguage.json`, and its `language-configuration.json`, which the build copies into the plugin as a TextMate bundle. The live templates are generated from `editors/snippets/vex.json`. Change those files, not copies, and both editors pick up the change.

## Not yet done

- Debugging tests from the test runner, and rerunning a single test from the tree.
- Run and debug icons in the gutter next to `fn main` and each `test` block: TextMate files have no syntax tree to hang them on.
