<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/brand/vex-lockup-dark.svg">
    <img src="assets/brand/vex-lockup-light.svg" alt="Vex" width="280">
  </picture>
</p>

<p align="center">
  <strong>Native apps. One language.</strong><br>
  A compiled, statically typed language for building truly native mobile apps.
</p>

<p align="center">
  <a href="docs/SYNTAX.md">Syntax</a> ·
  <a href="BACKLOG.md">Roadmap</a> ·
  <a href="#status">Status</a>
</p>

---

> **Status: v0.1, early development.** The core language compiles to native binaries and runs on macOS and Linux.
> Mobile UI is the next big step and is still a design (see [Where it's going](#where-its-going-native-ui)). Not ready for production use.

## What is Vex?

Vex is a programming language for writing iOS and Android apps with **one codebase** and **real native widgets**.

- **Flutter-style tree syntax** for building UI, built into the language
- **Real platform widgets:** UIKit on iOS, Android views on Android, so apps look and feel exactly native
- **Compiled to native machine code:** no virtual machine, no JavaScript bridge, no engine to ship
- **Tiny apps and fast start-up,** because only your code ships
- **Static types with inference:** errors are caught at compile time, without type noise
- **Developer friendly:** familiar to anyone who knows Dart, Swift, Kotlin, Go or TypeScript

## A taste of Vex

```swift
struct User {
    name: string
    age: int = 18

    fn greet() {
        println("Hi, I'm {name}")
    }

    fn isAdult() -> bool => age >= 18
}

fn main() {
    let users = [
        User(name: "Ann", age: 30),
        User(name: "Sam"),
    ]

    for i, user in users {
        user.greet()
        println("{i}: adult = {user.isAdult()}")
    }
}
```

- `let` can't change, `var` can, and types are inferred
- No semicolons, and no parentheses around conditions
- Named and default arguments: `User(name: "Sam")`
- String interpolation: `"Hi, I'm {name}"`
- Methods inside structs, with no `self.` needed

Jump to the [language tour](#language-tour) below, or read the full reference in [docs/SYNTAX.md](docs/SYNTAX.md).

## Where it's going: native UI

```swift
import "package:ui"

struct Counter: View {
    let count = State(0)

    fn body() -> View => Column(spacing: 12) {
        Text("Count: {count.value}").size(24)
        Button("Add") { count.value += 1 }
    }
}

fn main() {
    app(Counter())
}
```

When `count` changes, the view is rebuilt, compared with the previous one, and only the native widgets that changed are updated. This is a sketch, not final syntax.

The UI framework is a separate project, [Vex UI](https://ui.vexlang.org), built on Vex in the same way Flutter is built on Dart. The compiler has no UI keywords: the framework uses general features such as interfaces, generics and builder blocks. See [docs/design/architecture.md](docs/design/architecture.md).

## How it works

```
 main.vx ─► Lexer ─► Parser ─► Type checker ─► C code ─► clang ─► native binary
```

The compiler is written in Go. It turns Vex source into portable C, then uses the system C compiler to produce a native executable. Because the output is C, the same pipeline can target macOS, iOS (`arm64-apple-ios`) and Android (NDK).

Memory is managed by a garbage collector built into the runtime, with Go-like speed: an allocation-heavy benchmark runs in 0.33 s against 0.35 s for the same program in Go. See [docs/design/memory.md](docs/design/memory.md).

```
┌──────────────────────────────────────┐
│ Your app (.vx)                        │  components, state, views
├──────────────────────────────────────┤
│ Vex UI runtime (C)                    │  view tree, diffing, events
├───────────────────┬──────────────────┤
│ iOS layer (UIKit) │ Android layer     │  real native widgets
└───────────────────┴──────────────────┘
```

## Getting started

> Vex 1.0 is at release candidate. Until 1.0 the language, the standard library and the package format change only to fix bugs, plus the few changes the release notes list. Programs compile and run on macOS, Linux and Windows (x86-64).

**Install the SDK**

With a package manager:

```sh
brew install vex-language/tap/vex     # macOS and Linux
winget install VexLanguage.Vex        # Windows, once winget-pkgs accepts it
```

Or download the archive for your system from the [releases](https://github.com/vex-language/vex-lang/releases) page. It holds `vex`, the standard library, the documentation and, on Windows and Linux, the C toolchain, so nothing else is needed to build programs. Unpack it anywhere and add its `bin` folder to your `PATH`:

| System | Archive | Notes |
|---|---|---|
| Windows (x64) | `vex-sdk-<version>-windows-x64.zip` | Includes [LLVM-MinGW](https://github.com/mstorsjo/llvm-mingw); no Visual Studio is needed. |
| Linux (x64) | `vex-sdk-<version>-linux-x64.tar.xz` | Includes clang with a musl sysroot and OpenSSL: programs are static executables that run on any x86-64 Linux, and `--target linux-arm64` works out of the box |
| Linux (arm64) | `vex-sdk-<version>-linux-arm64.tar.xz` | The same for 64-bit ARM, such as a Raspberry Pi 4 or 5 with a 64-bit OS or a Graviton server; builds for linux-x64 too |
| macOS (Apple silicon) | `vex-sdk-<version>-macos-arm64.tar.xz` | Needs the Xcode Command Line Tools: `xcode-select --install` |
| macOS (Intel) | `vex-sdk-<version>-macos-x64.tar.xz` | The same |

```sh
mkdir -p ~/sdk && tar -xJf vex-sdk-*-linux-x64.tar.xz -C ~/sdk   # or macOS; on Windows, unzip
echo 'export PATH="$HOME/sdk/vex-sdk/bin:$PATH"' >> ~/.zshrc
vex doctor
```

The folder can live anywhere, even in a path with spaces or on another drive: `vex` finds its toolchain next to itself, and `$CC` still overrides it. Each release lists the archives' SHA-256 sums in `SHA256SUMS`. See [docs/design/sdk.md](docs/design/sdk.md) for the layout.

**Requirements to build from source**
- Go 1.23 or newer, to build the compiler
- A C compiler (`clang` or `gcc`), to build Vex programs; on Windows, clang from [LLVM-MinGW](https://github.com/mstorsjo/llvm-mingw) (`winget install MartinStorsjo.LLVM-MinGW.UCRT`), so no Visual Studio is needed

**Build from source**

```sh
git clone https://github.com/vex-language/vex-lang.git
cd vex-lang
./build.sh
```

This builds `bin/vex`. To run `vex` from anywhere, add the folder to your `PATH` (for zsh):

```sh
echo 'export PATH="'"$PWD"'/bin:$PATH"' >> ~/.zshrc
source ~/.zshrc
```

On Windows, run `./build.sh` from Git Bash, or build from PowerShell or `cmd`:

```bat
go build -o bin\vex.exe .\cmd\vex
```

Programs built there are `.exe` files: `vex build hello.vx` writes `hello.exe`. `vex` finds the SDK's clang, then `clang` on the `PATH`, or the compiler named by `CC`, which may be a full path with spaces such as `C:\Program Files\LLVM\bin\clang.exe`. Source files may use Windows (CRLF) line endings.

Then run `vex doctor` to check the tools Vex builds with: the C compiler, git for `vex get`, and, for phone apps, Xcode and the Android SDK, NDK and JDK. It says what is missing and how to install it, and never installs anything itself; `vex doctor -v` shows where each tool was found.

**Usage**

```sh
vex new myapp               # create a project: package.toml, main.vx, a test, README, .gitignore, git repository
vex new --lib mylib         # create a package for other projects to import
vex new --app myapp         # with the Vex UI SDK: an app from the ui extension's template
vex check hello.vx          # check for errors without building
vex test                    # run the tests of the project in this folder
vex test ./...              # run the tests of every project folder under this one
vex test --update-snapshots # rewrite the snapshot files tests compare with
vex test --release          # run them as vex build compiles: os.isDebug false, no traces
vex test --target ios-sim-arm64 --archive  # build the tests into a library; the host returns vex_test_main(argc, argv)
vex run hello.vx            # compile and run
vex build hello.vx -o hello # build a standalone native binary
vex emit-c hello.vx         # print the generated C
vex fmt                     # format the .vx files in this folder and below
vex fmt --check .           # list unformatted files and exit 1 (for CI)
cat a.vx | vex fmt -        # format standard input to standard output
vex doc                     # write HTML API docs from /// comments to doc/
vex doc vex:json Json       # print one declaration's signature and docs
vex build --emit-api a.json # write the pub API as JSON, for code generators
vex run                     # run the project in this folder (with a package.toml)
vex run app.vx one two      # arguments after the program go to it (os.args())
vex build --debug app.vx    # -O0 -g for lldb or gdb, which show and stop at .vx lines; os.isDebug is true
vex build --opt 0 app.vx    # C optimization level 0 to 3, apart from --debug (default -O3, -O0 with --debug)
vex build --traces app.vx   # runtime errors list the calls that led to them
vex build --target linux-arm64 --sysroot ~/sysroots/linux-arm64 app.vx  # build for another system
vex build --archive app.vx  # libapp.a and app.h for an iOS, Android or C host; --shared for libapp.dylib or .so
vex build --target ios-arm64 --archive app.vx  # libapp.a for iPhones; ios-sim-arm64 for the simulator
vex build --archive --xcframework app.vx  # app.xcframework for iPhones, the simulator and the Mac
vex build --target ios-sim-arm64 --reloadable  # libapp.dylib an app reloads while it runs, and libapp-host.a
vex build --target android-arm64 --shared app.vx  # libapp.so for System.loadLibrary, built with the Android NDK
vex build --xcode           # in an Xcode Run Script phase: ios/Vex/libapp.a, app.h and Generated.xcconfig
vex build --gradle -o <jniLibs> --abis arm64-v8a --min-os 24 --build-type debug  # in a Gradle task: <jniLibs>/arm64-v8a/libapp.so
vex deploy app.vx pi@raspberrypi.local -- --verbose  # build for a board, copy it there with scp, run it with ssh
vex flash blink.vx --monitor  # build for a Pico, copy it to the board in BOOTSEL mode, show its console
vex monitor --port /dev/ttyUSB0  # a serial console at 115200 baud; Ctrl-C or Ctrl-] quits
vex run --sanitize=address,undefined app.vx  # stop at memory errors and undefined behaviour
vex get https://github.com/ann/charts  # add a package from git and lock it in package.lock
# a package in a folder needs no git: ui = { path = "../ui" } in package.toml
# a package of an SDK extension: ui = { sdk = "ui", version = "0.3" } in package.toml
# a package wrapping a native SDK: [native.ios] swift-packages and [native.android] dependencies, exact versions
# vex = ">=0.2.0" in [package] stops builds on an older toolchain, naming the package
vex clean                   # removes nothing shared; --build empties the build cache, --packages the package cache
vex bind c sqlite3.h --prefix sqlite3_,SQLITE_ -o sqlite.vx  # Vex declarations for a C header
vex repl                    # type lines of Vex and see their results
vex doctor                  # check the C compiler, git, Xcode and Android tools
vex test --target android-arm64  # run the tests on a phone or emulator through adb
vex lsp                     # the language server that editors start
vex version                 # the toolchain version, also runtime.version in programs
```

**Cross builds.** `--target` builds for another system: `linux-x64`, `linux-arm64`, `linux-armv7`, `macos-arm64`, `macos-x64` or `windows-x64`, and `os.target` and `os.arch` follow it. A Mac builds for either Mac processor with nothing more. A Linux target from any other system gives a static musl program and needs clang, lld and a sysroot named by `--sysroot` or `VEX_SYSROOT_LINUX_ARM64` (`VEX_SYSROOT_LINUX_ARMV7`, `VEX_SYSROOT_LINUX_X64`): musl's headers and static libraries, compiler-rt's builtins and, for `vex:crypto` and `vex:net`, OpenSSL's static libcrypto and libssl. The Linux SDKs bundle the sysroot for the other 64-bit Linux processor, so they need neither for it; `tools/sysroot.sh linux-arm64 <dir>` makes one from Alpine's packages for other compilers and for linux-armv7. A Windows program from another system needs `CC` set to the clang of [LLVM-MinGW](https://github.com/mstorsjo/llvm-mingw). On a Mac with Xcode, `ios-arm64`, `ios-sim-arm64` and `ios-sim-x64` build a library only (`--archive` or `--shared`), never a program, for an iPhone or the iOS Simulator, for iOS 18 and later unless `--min-os` names an older version; `os.target` is then `.ios` and `os.isSimulator` tells the simulator apart. By platform design an iOS app can't start other programs, so `vex:process`, `os.run` and `os.output` throw there. Android is a [preview](docs/design/android-preview.md): arm64 is device-tested, armv7 and x64 are build-tested. With the Android NDK installed, `android-arm64`, `android-armv7` and `android-x64` build `lib<name>.so` (`--shared`) for an Android app, for API level 26 and later unless `--min-os` or the app's `android-min` names another; its output goes to logcat, `vex:net`, `vex:http` and `vex:crypto` link the OpenSSL the SDK bundles for Android, and `os.target` is `.android`. `linux-armv7` is 32-bit ARM with hardware floating point, such as a Raspberry Pi 2 or later on a 32-bit system; `int` stays 64 bits there and async code, generators and isolates all work, though `int` arithmetic is slower and a program has about 3 GB of memory to use. `--target rp2040` is an experimental build for the Raspberry Pi Pico's microcontroller, with no operating system, where `vex:mmio` reads and writes registers and awaits interrupts and `vex:rp2040` drives pins, timer alarms, the ADC and PWM and reads console input (see [Microcontrollers](docs/SYNTAX.md#microcontrollers-experimental)). `vex help build` has the details.

**Deploying to a board.** `vex deploy [file or folder] user@host[:dir]` builds the program for the board (`linux-arm64` unless `--target` names another), copies it into `dir` (default `/tmp`) with the system's `scp`, and runs it there with `ssh`, so `~/.ssh/config`, keys and agents work as they do for ssh. The program's output and exit status come back, arguments after `--` go to it, an interactive terminal gives it a terminal on the board too, and Ctrl+C stops it there. It is removed afterwards unless `--keep` is given; `--no-run` only copies it. A project can name the board in `package.toml`, so `vex deploy` alone deploys it:

```toml
[deploy]
host = "pi@raspberrypi.local"
target = "linux-arm64"
dir = "/home/pi/apps"
```

On Windows it uses the OpenSSH client that comes with Windows. `vex help deploy` has the details.

**Flashing a microcontroller.** `vex flash [file or folder]` builds the program for a Raspberry Pi Pico (`--target rp2040`) as a UF2 file and copies it to the board in BOOTSEL mode, which then restarts and runs it: hold the BOOTSEL button while plugging the board in, and it shows up as a drive named `RPI-RP2` that vex finds on macOS, Linux and Windows. No driver or probe is needed. `vex build --target rp2040 -o app.uf2` writes the UF2 file without copying it, and `vex flash app.uf2` copies one built before. `vex monitor` shows the board's console, UART0 at 115200 baud on GP0 and GP1, through a USB-to-serial adapter or a Raspberry Pi Debug Probe, finding the adapter by itself when only one is plugged in; `vex flash --monitor` opens it after flashing. `vex help flash` and `vex help monitor` have the details.

**Editors**

[Vex for VS Code](editors/vscode) highlights `.vx` files, starts the language server, formats on save, runs, debugs and builds from the editor, lists tests in the Testing view and adds snippets. The snippets, in [editors/snippets](editors/snippets), are shared with other editors.

The [JetBrains plugin](editors/jetbrains) does the same in IntelliJ IDEA, Android Studio, CLion, GoLand and the other JetBrains IDEs from 2025.2 on: highlighting, the language server and the debugger (through the LSP4IJ plugin), run configurations for `vex run` and `vex test` with results in the test runner, and the shared snippets as live templates. Its [README](editors/jetbrains/README.md) explains how to build it and install it from disk.

`vex lsp` is a language server: any editor that speaks the Language Server Protocol starts it and talks to it over standard input and output. It shows errors and warnings as you type, the type and `///` doc comment of a name on hover, goes to definitions (including the standard library's), finds references, renames across the project, completes locals, members after `.`, module names, the names imports give without a prefix and `vex:` imports, shows a call's parameters, offers quick fixes for compiler hints such as `did you mean 'count'?`, and formats documents as `vex fmt` does, so the editor can format on save. A file in a folder with a `package.toml` is checked with its whole project; any other file on its own. Point the editor at the command `vex lsp` for `.vx` files, e.g. in Neovim:

```lua
vim.lsp.config('vex', { cmd = { 'vex', 'lsp' }, filetypes = { 'vex' } })
vim.lsp.enable('vex')
```

or in Helix's `languages.toml`:

```toml
[language-server.vex]
command = "vex"
args = ["lsp"]

[[language]]
name = "vex"
scope = "source.vex"
file-types = ["vx"]
language-servers = ["vex"]
```

`vex dap` is a debug adapter: any editor that speaks the Debug Adapter Protocol starts it to debug a program. It builds the program with `--debug` and runs it under lldb (it needs lldb with Python: Xcode's command line tools on macOS, the `lldb` package on Linux, or the one `VEX_LLDB` names). Breakpoints are set by `.vx` line, stepping goes from statement to statement, the call stack shows Vex function names such as `Cart.add` with their `.vx` lines, and variables show Vex values, such as `[1, 2, 3]`, `["ann": 31]` or `Point(x: 1, y: 2)`, with the fields of structs and the elements of lists below them. Watch expressions take a variable, its fields and list elements (`cart.items[0].price`), and the program's output shows in the debug console. A launch takes `program` (a `.vx` file or project folder), `args`, `cwd`, `env`, `stopOnEntry`, which stops at the start of `main`, and `test`, which debugs the tests whose names contain its text instead of `main` (all of them for `""`), run one after another in the debugged process.

In VS Code, [Vex for VS Code](editors/vscode) registers the `vex` debug type, so F5 debugs the open file, or `launch.json` holds:

```json
{
    "version": "0.2.0",
    "configurations": [
        { "type": "vex", "request": "launch", "name": "Debug", "program": "${workspaceFolder}/main.vx", "env": { "DEBUG": "1" } }
    ]
}
```

In Neovim with nvim-dap:

```lua
local dap = require('dap')
dap.adapters.vex = { type = 'executable', command = 'vex', args = { 'dap' } }
dap.configurations.vex = {
  { type = 'vex', request = 'launch', name = 'Debug', program = '${file}' },
}
```

**Hello, world**

```swift
fn main() {
    println("Hello, world!")
}
```

Save it as `hello.vx` and run `vex run hello.vx`.

**REPL**

`vex repl` runs each line as you type it. An expression shows its value, a line with an open bracket goes on to the next, and `:type` shows a type without running anything:

```
> let xs = [1, 2, 3]
> xs.map { it * 10 }
[10, 20, 30]
> :type xs
[int]
```

Each line is compiled into a native program with the earlier ones, which run again with their output hidden, so their side effects repeat. `:help` lists the commands and the details.

**Examples**

The [examples](examples) folder has small complete programs, each with its expected output:

| Example | Shows |
|---|---|
| [hello.vx](examples/hello.vx) | The smallest program |
| [fizzbuzz.vx](examples/fizzbuzz.vx) | `if`/`else if`, ranges |
| [fibonacci.vx](examples/fibonacci.vx) | Recursion and building a list |
| [primes.vx](examples/primes.vx) | Sieve of Eratosthenes over a million numbers |
| [sorting.vx](examples/sorting.vx) | Bubble sort and insertion sort, in place |
| [structs.vx](examples/structs.vx) | Fields with defaults, methods, `static fn`, shared references |
| [closures.vx](examples/closures.vx) | Closures, trailing blocks, functions returning functions, `filter` and `map` |
| [enums.vx](examples/enums.vx) | Enums with values, methods, `match` and `.case` shorthand |
| [optionals.vx](examples/optionals.vx) | `T?`, `nil`, `if let`, `guard let`, `?.` and `??` |
| [errors.vx](examples/errors.vx) | `throws`, `throw`, `try`, `catch`, `try?` and typed errors |
| [input.vx](examples/input.vx) | Reading from the keyboard with `input()` |

```sh
vex run examples/primes.vx
```

## Language tour

**Variables.** `let` values can't be reassigned, `var` values can. Types are inferred, or written after a colon. Outside functions, and as `static var` in a type, they hold shared state, set up on first use with one copy per isolate.

```swift
let name = "Vex"            // string
var count = 0               // int
let price: float = 9.99
let tags: [string] = []     // an empty list needs its type
count += 1

var visits = 0              // at the top level: shared by the whole program
struct Router { static var stack: [string] = [] }
```

**Types.** `int` and `float` are 64-bit; `bool`, `string`, lists `[T]`, structs and function types `fn(T) -> R` complete the set. Numbers never convert silently: write `float(count)` or `int(price)`. Text joins with interpolation: `"{count} items"`.

**Functions.** Parameters have types, `-> T` gives the result, and `=>` makes a one-liner. Arguments can be named and have defaults. A parameter defaulting to `#callerLocation` gets the file, line and column of each call, for logging and test helpers.

```swift
fn add(a: int, b: int) -> int {
    return a + b
}

fn square(x: int) -> int => x * x

fn greet(name: string, greeting: string = "Hi") {
    println("{greeting}, {name}!")
}

greet("Sam")
greet("Sam", greeting: "Welcome")
```

**Control flow.** No parentheses around conditions, and braces are always required.

```swift
if score >= 90 {
    println("A")
} else if score >= 75 {
    println("B")
} else {
    println("keep going")
}

let color = if selected { blue } else { gray }   // if gives a value; there is no ? :

for i in 0..5 { }           // 0 to 4
for i in 1..=5 { }          // 1 to 5
for fruit in fruits { }
for c in "héllo" { }        // each character
for i, fruit in fruits { }  // with the index

while running {
    if done() { break }
}
```

**Lists.**

```swift
var nums = [3, 1, 2]
nums.push(4)
let last = nums.pop()
nums[0] = 10
println(nums, nums.len, nums.contains(2))   // [10, 1, 2] 3 true
```

**Maps.** Keys stay in the order they were added. Reading a key gives an optional, since it may be missing.

```swift
var ages = ["ann": 31, "bob": 25]
ages["cat"] = 40
println(ages["zoe"] ?? 0, ages.len)          // 0 3
for name, age in ages { println(name, age) }
```

**Collection `if`, `for` and spread.** As in Dart, literals can include elements conditionally, loop to produce them, and spread other collections.

```swift
let menu = [home, if loggedIn profile else login, for t in tabs Tab(t), ...extras]
let config = ["debug": false, if verbose "log": true, ...overrides]
```

**Strings.** `s.len` counts Unicode code points and `s.graphemeCount` the characters a reader sees. Also `.upper()` and `.lower()` (for every script), `.contains(x)`, `.split(sep)`, `.replace(old, with)`, `.trim()`, `.startsWith(x)`, `.endsWith(x)`, `.indexOf(x)` (an `int?`), `.substring(from, to)`, `.chars()` and `.lines()`.

**Structs.** Fields can have defaults, methods use fields directly, and `static fn` belongs to the type. Struct values are shared references.

```swift
struct User {
    name: string
    age: int = 18

    fn isAdult() -> bool => age >= 18
    fn birthday() { age += 1 }

    static fn guest() -> User => User(name: "Guest")
}

let ann = User(name: "Ann", age: 30)
ann.birthday()
println(ann)                 // User(name: "Ann", age: 31)
println(User.guest().age)    // 18
```

**Getters, setters, lazy fields and didSet.** Computed properties read like fields; `lazy let` works a value out on its first read and keeps it; `didSet` reacts to changes, which is what UI state needs.

```swift
struct Rect {
    let width: float
    let height: float
    get area -> float => width * height
    lazy let path: Path = Path.rect(width, height)
}

struct Counter {
    count: int = 0 {
        didSet { println("{oldValue} -> {count}") }
    }
}
```

**Generics.** Functions, structs, enums and methods take type parameters, usually inferred, from the expected type first and then the arguments, else from a default such as `struct Stack<R: Hashable = NoRoute>`. Each use compiles to its own specialised copy, so there's no runtime cost.

```swift
fn largest<T: Comparable>(xs: [T]) -> T? { ... }

struct Stack<T> {
    items: [T] = []
    fn push(item: T) { items.push(item) }
}

println(largest([4, 17, 9]), largest(["kiwi", "apple"]))   // 17 kiwi
let s = Stack<string>()
let opt: Stack<int?> = Stack(items: [1, 2])                 // Stack<int?>

enum Result<T> {
    ok(value: T)
    err(message: string)
    fn map<U>(f: fn(T) -> U) -> Result<U> => match self {
        ok(v) => .ok(f(v))
        err(m) => .err(m)
    }
}

let r = Result.ok(5).map(fn(x) => "#{x}")   // Result<string>
let pick = first<string>                    // a generic function as a value
```

**Interfaces.** A struct or enum names the interfaces it implements, and the compiler checks it there. Methods with a body are defaults. Interfaces can be generic, extend others, and require properties.

```swift
interface Shape {
    fn area() -> float
    fn name() -> string => "shape"
}

struct Circle: Shape {
    radius: float
    fn area() -> float => 3.14 * radius * radius
}

let shapes: [Shape] = [Circle(radius: 1), Rect(width: 2, height: 3)]
for s in shapes { println(s.name(), s.area()) }
for s in shapes {
    if s is Circle { println(s.radius) }    // s is a Circle here
}
let rect = shapes[1] as? Rect                // Rect?
println(shapes[0].runtimeType == shapes[1].runtimeType)   // false: a Type compares and hashes

struct Point: Hashable { x: int; y: int }   // == compares fields; usable as a map key
let seen = [Point(x: 1, y: 2): "home"]
println(Point(x: 1, y: 2) == Point(x: 1, y: 2), seen[Point(x: 1, y: 2)] ?? "?")
let key: AnyHashable = Point(x: 1, y: 2)    // any hashable value, type erased
struct State<T>: Identity { value: T }      // == and hashing are those of ===

struct Session: Fields<Disposable> { log: File; id: int; cache: File }
for d in session.fields() { d.dispose() }   // generated: log, then cache
println(session.fieldNames())               // ["log", "cache"], at the same positions

interface Ordered<T> { fn compare(other: T) -> int }
interface Sized { get size -> int }

enum Suit: Sized {
    hearts
    spades
    get size -> int => 1
}

fn largest<T: Ordered<T>>(xs: [T]) -> T? { ... }
```

**Modules.** A folder is a module, and a project is a folder with a `package.toml`. Only names marked `pub` are visible outside a module, and an import makes them usable without a prefix, as in Dart and Swift; the module's name still works as one, and `as` gives only the prefixed names. An import such as `import ".."`, whose path gives no name, brings the names in only without a prefix.

```swift
import "vex:math"
import "models"

fn main() {
    let cart = Cart(owner: "Ana")            // pub struct Cart in models/
    println(max(cart.total(), 10), models.Cart(owner: "Bo").owner)
}
```

A package can keep its code in `lib/`, with internals in `lib/src/` that other packages can't import, and pass them on with `export "src/core"` (or `show` / `hide` lists), as in Dart.

**C functions.** `extern fn` calls C directly: no header and no glue code. Strings and sized numbers convert on the way in and out, functions such as `printf` take `...`, C pointers get their own types, which can name the C function that releases them once unreachable or closed, `Pointer<int32>` reads and writes C buffers, `Bytes` reach C without a copy, C structs and unions pass by value, C enums, bitfields and `#define` constants have their own declarations, closures can be passed as callbacks, which C may call from its own threads as `async fn`, and C can call `export fn` functions. A project can build its own C and Objective-C files, and `vex build --archive` or `--shared` turns a program into a library with a C header, which a host app starts with `vex_start()`, or with its first call of an `export fn`, and drives from its run loop with `vex_poll()`, or `vex_poll_until(deadline)` to keep within a frame, sleeping on `vex_wake_fd()` until there is work, and calling `vex_collect_idle(deadline)` to move the collector's pause between frames.

```swift
extern fn getenv(name: string) -> string?
extern fn next() -> int as "counter_next"   // from native/counter.c
extern fn printf(format: string, ...) -> int32
extern fn checksum(data: Bytes) -> int        // a pointer and a length, no copy
extern fn squares(n: int32) -> Pointer<int32>

printf("%s has %lld items\n", "cart", 3)
let p = squares(4)
p[1] = 10

extern type Db as "sqlite3" release "sqlite3_close"   // released when unreachable
extern fn db_open(path: string) -> Db?
if let db = db_open("app.db") {
    defer { db.close() }                     // or released now
}

extern type View as "UIView"
extern fn on_tap(view: View, handler: fn())
extern fn set_alpha(view: View, alpha: float32)

extern struct Point { x: int32; y: int32 }   // laid out as in C
extern fn point_add(a: Point, b: Point) -> Point
extern enum Mode { read = 1; write = 2 }
extern const BUFSIZ: int                     // read from C when built

on_tap(button, fn() => println("tapped"))
export fn vex_frame(t: float) -> int => render(t)
```

`vex bind c` writes these declarations from a C header, read through clang's syntax tree: functions, opaque and plain structs, unions, enums, bitfields, `#define` constants, callbacks (`async fn` ones too), string arrays and string out-parameters, keeping C's names, with a comment listing whatever it can't express. A `bind` entry in `package.toml` writes the file again on build whenever the header changes:

```toml
[c]
sources = ["native/geom.c"]
bind = [{ header = "native/geom.h", prefix = "geom_", out = "geom.vx" }]
```

A package's `[c]` section is built into every program that imports it, from git or a path, each source compiled with the package's own flags and kept in the build cache. When `os.isDebug` is true, its C sees `VEX_DEBUG` defined to `1`. A package or standard library module whose extern functions only a branch that never runs calls, such as `if os.isDebug { ... }` in a release build, adds no C, frameworks or libraries to the program.

[Wrapping a C library](docs/guides/c-interop.md) walks from one `extern fn` to a complete wrapper, with worked SQLite and libcurl examples in [examples/c](examples/c).

**Closures.** Functions without a name, written like `fn` declarations. They capture variables by reference, and a trailing block passes one as the last argument.

```swift
let double = fn(x: int) -> int => x * 2
let evens = nums.filter { x in x % 2 == 0 }
let names = people.map { it.name }

var taps = 0
let add = Button(title: "Add") { taps += 1 }   // onTap: fn()
add.onTap()                                    // taps is 1
```

**Builder blocks.** When the last parameter is a list, the trailing block builds it, one element per line, with `if`, `for` and `let` inside.

```swift
Column(spacing: 12) {                          // children: [View]
    Text("Hello")
    if loggedIn {
        Avatar(user)
    }
    for item in items {
        Row(item.name)
    }
}
```

**Enums and match.** Lowercase cases that can carry values, read with an exhaustive `match` whose patterns nest, take guards, ranges and alternatives, and work on records, structs and lists too.

```swift
enum Shape {
    circle(radius: float)
    rect(width: float, height: float)
    empty

    fn area() -> float => match self {
        circle(r) => 3.14 * r * r
        rect(w, h) => w * h
        empty => 0.0
    }

    static fn square(side: float) -> Shape => .rect(width: side, height: side)
}

let s: Shape = .rect(width: 2, height: 3)
println(s.area())                              // 6.0
let q: Shape = .square(side: 2)                // static members work with . too
```

**Optionals.** `T?` holds a value or `nil`, and must be checked before use, so there are no null crashes.

```swift
fn findUser(id: int) -> User? { ... }

if let user = findUser(1) {
    println(user.name)
}
guard let user = findUser(2) else { return }
let boss = findUser(3)?.manager?.name ?? "nobody"
```

**Errors.** A function that can fail is marked `throws`, and every call to it needs `try`, so you can see each line that may fail. Errors are returned like values, with no slow unwinding.

```swift
fn parsePort(s: string) throws -> int {
    let n = int(s)
    if n < 1 || n > 65535 { throw Error("port {n} out of range") }
    return n
}

let port = try parsePort(text)                  // passes the error up
let safe = try parsePort(text) catch { 8080 }   // handles it here
let maybe = try? parsePort(text)                // int?: nil on error
```

**Type aliases.** `typedef` names a long type once, generic ones included.

```swift
typedef Handler = fn(Event) throws -> bool
typedef Cache<K: Hashable> = [K: Future<string>]

fn on(handler: Handler) { ... }
var images: Cache<string> = [:]
```

**Extensions.** Add methods and getters to any struct, enum or built-in type, from any module.

```swift
extension string {
    fn shout() -> string => upper() + "!"
}
extension<T: Comparable> [T] {
    fn largest() -> T? { ... }
}

println("hi".shout(), [3, 9, 2].largest())   // HI! 9
```

**Tear-offs.** Methods, static methods, enum cases and constructors are function values when named without a call.

```swift
let greetings = names.map(host.greet)   // bound to host
let users = names.map(User.new)
let shapes = radii.map(Shape.circle)
```

**Operators.** Structs define arithmetic, `==`, `<` and indexing; `!=`, `>`, `<=` and `>=` follow, and the struct works in `Comparable` code.

```swift
struct Vec {
    x: float
    y: float
    operator +(other: Vec) -> Vec => Vec(x: x + other.x, y: y + other.y)
    operator *(k: float) -> Vec => Vec(x: x * k, y: y * k)
}

let v = a + b * 2.0
```

**Multi-line and raw strings.** `"""` strings drop the indentation of their closing quotes, and `r"..."` keeps `\` and `{` as written.

```swift
let usage = """
    Usage: vex <command>
      run    build and run {name}
    """
let number = r"\d+\.\d+"
```

**Devices.** `vex:gpio` drives the pins of Linux boards such as the Raspberry Pi through the kernel's GPIO character device: inputs and outputs with pull resistors and active-low wiring, button presses as a stream that waits without polling, and hardware PWM. `vex:i2c` and `vex:spi` reach chips on I²C and SPI buses, and `vex:serial` reads serial ports on Linux and macOS as they deliver bytes, without blocking. On macOS and Windows the same programs build, and opening a pin, bus or device throws `GPIO needs Linux` (or its I2C and SPI counterparts). On a Raspberry Pi Pico, built with `--target rp2040`, `vex:rp2040` has pins whose edges are awaited the same way, through the chip's interrupts, analog inputs and the temperature sensor, PWM, and lines typed into `vex monitor`, and `vex:mmio` reaches any register and interrupt.

```swift
let led = try gpio.outputPin(17)
let button = try gpio.inputPin(27, bias: .pullUp, activeLow: true)
for await press in try button.edges(.rising, debounceMs: 10) {
    try led.toggle()
}
```

**Networking.** `vex:net` opens TCP connections and listeners, UDP sockets, and TLS clients and servers, all waiting on the event loop, so one program serves many clients without threads. TLS checks certificates and names against the system's trust store, through each system's own stack: OpenSSL on Linux, Secure Transport on macOS and SChannel on Windows. Failures are a `NetError` enum.

```swift
let listener = try await net.listen("127.0.0.1", 0)
let secure = try await net.listenTls("", 8443, certificateFile: "cert.pem", keyFile: "key.pem")
let s = try await net.connectTls("example.com", 443, timeoutMs: 5000)
try await s.writeString("HEAD / HTTP/1.0\r\nHost: example.com\r\n\r\n")
println(try await s.readLine() ?? "")
```

**Running programs.** `vex:process` starts programs from a list of arguments, without a shell, in a folder and environment of your choice, with each standard stream piped, inherited or discarded, or all three on a pseudo-terminal so the program prints a line at a time as it does in a terminal. Output is read as bytes or lines as it comes, input is written as the program reads it, and `wait`, `kill` and timeouts work on the event loop. `process.output` runs a program to its end and gives its output and exit status. Linux and macOS for now.

```swift
let r = try await process.output(["git", "status", "--short"])
println(r.stdout, r.status)
```

**HTTP.** `vex:http` is an HTTP/1.1 client written in Vex on `vex:net`: `http.get` and `http.post` for one request, and an `http.Client` that keeps connections open per host, follows redirects, applies a timeout and streams large downloads. Responses carry the status, case-insensitive headers and the body as bytes, text or JSON, and gzip bodies are decoded on the way in. `vex:compress` is the gzip, zlib and deflate codec behind it, for files and data of your own, with an optional limit on the decoded size for untrusted input.

```swift
let r = try await http.get("https://api.example.com/todos/1")
println(r.status, r.headers["content-type"], r.text())
let api = http.Client(timeoutMs: 10000, headers: ["Authorization": "Bearer {token}"])
let created = try await api.post("https://api.example.com/todos", body: json.encode(todo), headers: ["Content-Type": "application/json"])
```

**MQTT.** `vex:mqtt` is an MQTT 3.1.1 client over TCP or TLS: QoS 0, 1 and 2, retained messages, wills, keep-alive pings and reconnects that subscribe again and resend what the broker hadn't acknowledged. Messages arrive as a stream.

```swift
let client = mqtt.Client(host: "broker.local", tls: true, clientId: "kitchen", keepAlive: 30)
try await client.connect()
try await client.subscribe("kitchen/commands/#", qos: 1)
try await client.publish("kitchen/temp", "21.5".toBytes(), qos: 1, retain: true)
for await m in client.messages {
    println("{m.topic}: {m.payload.decodeUtf8() ?? ""}")
}
```

**Local storage.** `vex:storage` keeps settings and small values by key in the app's data folder, like `UserDefaults` or `shared_preferences`, each write saved whole before it returns. `vex:sqlite` is SQLite built into the program, with nothing to install: bound parameters, prepared statements, typed columns, rows decoded into Codable structs and transactions that roll back on a throw.

```swift
let prefs = try storage.Storage.open("settings")
try prefs.setBool("darkMode", true)
let name = try prefs.getString("name") ?? "guest"

let db = try sqlite.Database.open("todos.db")
try db.execute("INSERT INTO todos (title) VALUES (?)", [.text("write docs")])
let todos: [Todo] = try db.fetchAll("SELECT * FROM todos WHERE done = 0")
```

**Built-ins.** `print`, `println`, `input`, `int`, `float`, `str`, `panic` and `assert`.

**Fatal error hook.** `os.onFatalError { e in ... }` adds a hook that runs once when a runtime error is about to stop the program, with the message, the `.vx` file and line, and the calls that led there, so the program can log it before it exits with the usual status. Every hook registered runs, newest first, so a library's and an app's both do.

**Signals.** `os.onSignal(.interrupt) { ... }` runs a handler on Ctrl-C (and `.terminate`, `.hangup` for SIGTERM and SIGHUP) as a task on the event loop instead of ending the program, so it can save its work first; `for await _ in os.signals(.terminate)` reads them as a stream.

**Error messages.** The compiler explains mistakes and suggests a fix:

```
error: can't use '+' with string and int
 --> main.vx:4:13
  |
4 |     println("Items: " + count)
  |             ^^^^^^^^^^^^^^^^^ put the value inside the string instead: "Items: {count}"
```

Mistakes that can only be found while running, such as an index out of range or division by zero, stop the program with the line:

```
error: index 3 is out of range for a list of length 3
 --> main.vx:7
```

## Running the tests

```sh
go test ./...
```

This includes golden tests: every program in [examples](examples) and [tests/run](tests/run) is compiled and run, and its output must match its `.out` file (with `.in` as keyboard input, if present, and `.windows.out` instead on Windows for a program whose output names the system). Each program also runs with the garbage collector forced to collect far more often than usual, to catch memory freed too early; a program that does less work then has its output there in `.stress.out`, which `-update` doesn't write. Each program in [tests/errors](tests/errors) must fail with exactly the errors listed in its `// error:` comments. After an intended change to an example's output, refresh the `.out` files with `go test ./tests -update`.

The C library wrappers in [examples/c](examples/c) run too when SQLite and libcurl are installed (`apt install libsqlite3-dev libcurl4-openssl-dev` on Linux; macOS has both), the curl one against a local HTTP server; they are skipped otherwise, and on Windows. CI sets `VEX_C_LIBS_REQUIRED=1`, which makes a missing library fail instead.

Deeper checks, which CI runs on every pull request on Linux with clang and gcc (run them locally on macOS before merging). On Windows, CI builds `vex` and runs the suite, the random programs and the random map programs with clang from a pinned [LLVM-MinGW](https://github.com/mstorsjo/llvm-mingw) release; the sanitizer and fuzzing runs stay on Linux:

```sh
# Feed random programs to the compiler: it must report errors, never crash.
go test ./tests -run '^$' -fuzz FuzzCompiler -fuzztime 5m

# Programs that pass the type checker must produce C that compiles.
go test ./tests -run '^$' -fuzz FuzzGeneratedC -fuzztime 5m

# Random valid programs whose exact output is known in advance.
go test ./tests -run TestGeneratedPrograms -programs 200

# Run every test program under AddressSanitizer and UndefinedBehaviorSanitizer.
ASAN_OPTIONS=detect_stack_use_after_return=0 \
VEX_CFLAGS="-fsanitize=address,undefined -fno-sanitize-recover=all" \
go test ./compiler/codegen ./tests
```

`VEX_CFLAGS` adds flags to every C compile, after the others, so they can override them. To debug or check one program, `--debug` and `--sanitize` on `vex build`, `vex run` and `vex test` are simpler; `vex help build` lists them.

To compare speed with Go, `bench/run.sh` builds the programs in [bench](bench) in both languages, checks that they agree and prints a table of times, sizes and memory; `go test ./...` keeps them compiling. See [bench/README.md](bench/README.md).

## Status

| Phase | Version | Goal | State |
|---|---|---|---|
| 1 | v0.1 | Core language: lexer, parser, type checker, C backend, CLI | Done |
| 2 | v0.2 | Enums and `match`, optionals, errors, closures, generics, interfaces, maps, modules, C interop, async/await and streams, isolates, records, patterns, constants, type aliases, multi-line and raw strings, extensions, tear-offs, operator overloading, builder blocks, properties, standard library | Done |
| 3 | v0.3 | UI core in the `vex-ui` repo: components, state, view diffing | Planned |
| 4 | v0.4 | iOS cross-compilation and bindings (the UIKit layer is in `vex-ui`) | Planned |
| 5 | v0.5 | Android cross-compilation and bindings (the Android views layer is in `vex-ui`) | Planned |
| 6 | v0.6 | Hot reload, language server, VS Code and JetBrains plugins, debugger, formatter | In progress: 10 of 16 tasks (language server, formatter, `vex new`, line info, REPL, debug adapter, VS Code extension, snippets, JetBrains plugin, test clock) |
| 7 | v0.7+ | Sockets and TLS, HTTP, storage, packages, images and theming | In progress: 11 of 21 tasks (sockets and TLS, TLS servers, HTTP client, SQLite and storage, package cache and checksums, compression, build cache cleanup, path dependencies, `vex test ./...`, C code in packages, `os.isDebug`) |
| 8 | v0.8 | Custom drawing, shaders and 3D (animation is in `vex-ui`) | Planned |
| 9 | v0.9 | Devices and IoT: Raspberry Pi-class boards, GPIO, I²C, SPI, MQTT, microcontrollers | Done |

The detailed task list lives in [BACKLOG.md](BACKLOG.md).

## Contributing

Contributions are welcome: start with [CONTRIBUTING.md](CONTRIBUTING.md) and the issues labelled [good first issue](https://github.com/vex-language/vex-lang/labels/good%20first%20issue). Contributors who keep contributing are invited onto the team and featured on the [team page](https://vexlang.org/team); [GOVERNANCE.md](GOVERNANCE.md) says how.

## Project layout

```
cmd/vex/       the vex command
compiler/      lexer, parser, type checker, C code generator, runtime
examples/      sample programs with expected output
tests/         compiler tests, including programs that must fail
bench/         benchmarks in Vex and Go, and a script that compares them
docs/          language documentation
tools/sdk/     scripts that build and test the SDK archives
assets/brand/  logo files
bin/           built binaries (not tracked)
BACKLOG.md     roadmap and tasks
```

## Brand

The logo files are in [assets/brand](assets/brand):

| File | Use |
|---|---|
| `vex-lockup-light.svg` | Logo for light backgrounds |
| `vex-lockup-dark.svg` | Logo for dark backgrounds |
| `vex-mark.svg` | Mark only: icons, avatars, favicons |

Colours: Ocean Blue `#2563EB`, Sky `#38BDF8`, Deep `#1E3A8A`. The wordmark is set in Outfit ExtraLight.

## License

Vex is licensed under either of

- [Apache License, Version 2.0](LICENSE-APACHE)
- [MIT License](LICENSE-MIT)

at your option, with the [Runtime Library Exception](LICENSE-RUNTIME-EXCEPTION): programs compiled with Vex may be distributed without attribution, even though parts of the Vex runtime are built into them.

Unless you explicitly state otherwise, any contribution you intentionally submit for inclusion in Vex, as defined in the Apache-2.0 license, shall be dual licensed as above, without any additional terms or conditions.
