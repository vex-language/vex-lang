<p align="center">
  <a href="https://vexlang.org">
    <picture>
      <source media="(prefers-color-scheme: dark)" srcset="assets/brand/vex-lockup-dark.svg">
      <img src="assets/brand/vex-lockup-light.svg" alt="Vex" width="260">
    </picture>
  </a>
</p>

<p align="center">
  <strong>Readable code. Native binaries.</strong>
</p>

<p align="center">
  <a href="https://github.com/vex-language/vex-lang/actions/workflows/ci.yml"><img src="https://github.com/vex-language/vex-lang/actions/workflows/ci.yml/badge.svg?branch=main" alt="CI"></a>
  <a href="https://github.com/vex-language/vex-lang/releases"><img src="https://img.shields.io/github/v/release/vex-language/vex-lang?include_prereleases&label=release" alt="Latest release"></a>
  <a href="#license"><img src="https://img.shields.io/badge/license-Apache--2.0%20OR%20MIT-blue" alt="License"></a>
</p>

<p align="center">
  <a href="https://vexlang.org">Website</a> ·
  <a href="https://vexlang.org/docs/tour">Tour</a> ·
  <a href="https://vexlang.org/docs">Docs</a> ·
  <a href="https://vexlang.org/playground">Playground</a> ·
  <a href="https://vexlang.org/blog">Blog</a>
</p>

---

Vex is a compiled, statically typed, garbage-collected programming language. Its syntax will feel familiar if you write Swift, Kotlin, Dart or Go. The compiler turns Vex into portable C, and the system C compiler builds a native binary from it: programs for macOS, Linux and Windows, and libraries for iOS and Android apps.

Vex is:

- **Readable.** Type inference, optionals, enums with pattern matching, generics and interfaces, with little noise around them.
- **Native.** No virtual machine and no interpreter: a Vex program is a native executable, and a Vex library links into an app like any C library.
- **Concurrent.** Async tasks inside an isolate, and isolates that run in parallel and talk over channels.
- **Complete.** A standard library (JSON, HTTP and HTTPS, SQLite, crypto, regular expressions, compression, dates and times), packages with a lock file of hashes, `vex test`, a formatter, a language server and a debugger, and plugins for VS Code and JetBrains IDEs.

```vex
struct User {
    name: string
    age: int = 18

    fn isAdult() -> bool => age >= 18
}

fn main() {
    let users = [User(name: "Ann", age: 30), User(name: "Sam", age: 15)]
    for user in users {
        println("{user.name}: adult = {user.isAdult()}")
    }
}
```

## Install

```sh
curl -fsSL https://vexlang.org/install.sh | sh          # macOS and Linux
irm https://vexlang.org/install.ps1 | iex               # Windows PowerShell

vex new hello
cd hello
vex run
```

The SDK bundles the standard library and, on Linux and Windows, the C toolchain. macOS needs the Xcode Command Line Tools. Downloads, package managers and other options are in the [install guide](https://vexlang.org/docs/install).

## Status

Vex is at **1.0 release candidate**. The language, the standard library's APIs and the package format are what we intend to ship as 1.0; until then they change only to fix bugs, apart from the planned changes tracked under [before 1.0](https://github.com/vex-language/vex-lang/labels/before%201.0). The [release notes](https://github.com/vex-language/vex-lang/releases) list what's new and the known limits.

| Target | Builds |
|---|---|
| macOS (Apple silicon and Intel), Linux (x64, arm64, armv7), Windows (x64) | Programs |
| iOS | Static and shared libraries for an Xcode app |
| Android (arm64; armv7 and x64 build-tested) | Libraries for an Android app, as a [preview](docs/design/android-preview.md) |
| Raspberry Pi Pico (rp2040) | Programs with no operating system, experimental |

## Documentation

| | |
|---|---|
| [Tour](https://vexlang.org/docs/tour) | The language in one page |
| [Documentation](https://vexlang.org/docs) | Guides for the language, the standard library, packages and the tools |
| [Language reference](docs/SYNTAX.md) | Every construct, in detail |
| [Design documents](docs/design) | How the compiler, runtime and collector work, and why |
| [Playground](https://vexlang.org/playground) | Try Vex in the browser |

## Contributing

Contributions are welcome. [CONTRIBUTING.md](CONTRIBUTING.md) covers building from source, running the tests and sending a pull request, and the issues labelled [good first issue](https://github.com/vex-language/vex-lang/labels/good%20first%20issue) are a good place to start. Contributors who keep contributing are invited onto the team and featured on the [team page](https://vexlang.org/team); [GOVERNANCE.md](GOVERNANCE.md) says how.

Report bugs and ideas in [issues](https://github.com/vex-language/vex-lang/issues/new/choose), and security problems privately as [SECURITY.md](SECURITY.md) describes. Everyone taking part follows the [code of conduct](CODE_OF_CONDUCT.md).

Follow the project on [X](https://x.com/vexlang), [Bluesky](https://bsky.app/profile/vexlang.org) and [LinkedIn](https://www.linkedin.com/company/vexlang/).

## License

Vex is licensed under either of

- [Apache License, Version 2.0](LICENSE-APACHE)
- [MIT License](LICENSE-MIT)

at your option, with the [Runtime Library Exception](LICENSE-RUNTIME-EXCEPTION): programs compiled with Vex may be distributed without attribution, even though parts of the Vex runtime are built into them.

Unless you explicitly state otherwise, any contribution you intentionally submit for inclusion in Vex, as defined in the Apache-2.0 license, shall be dual licensed as above, without any additional terms or conditions.
