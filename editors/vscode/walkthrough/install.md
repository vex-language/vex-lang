# Install Vex

The extension runs the `vex` command for errors, completion, formatting, building, debugging and tests.

```sh
brew install vex-language/tap/vex     # macOS and Linux
```

Other systems, and the SDK archives, are in the [install guide](https://vexlang.org/docs/install).

Then check the tools Vex builds with:

```sh
vex doctor
```

When `vex` isn't on the `PATH`, set **vex.path** to the executable or to the SDK folder.
