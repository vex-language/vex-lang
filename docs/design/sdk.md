# The Vex SDK

The SDK is one download with everything needed to build Vex programs: the `vex` command, its standard library and runtime, the documentation, and on Windows and Linux a C toolchain. Unpack it anywhere and add its `bin` folder to `PATH`; nothing is installed elsewhere and nothing needs administrator rights.

| Archive | Contents |
|---|---|
| `vex-sdk-<version>-windows-x64.zip` | `vex.exe` and [LLVM-MinGW](https://github.com/mstorsjo/llvm-mingw) (clang, lld, the MinGW-w64 headers and libraries, UCRT) |
| `vex-sdk-<version>-linux-x64.tar.xz` | `vex`, clang and lld from the LLVM release, a [musl](https://musl.libc.org) sysroot and a static OpenSSL libcrypto, plus the linux-arm64 sysroot for cross builds |
| `vex-sdk-<version>-linux-arm64.tar.xz` | The same for 64-bit ARM, plus the linux-x64 sysroot |
| `vex-sdk-<version>-macos-arm64.tar.xz` | `vex`; programs are built with the Xcode Command Line Tools |
| `vex-sdk-<version>-macos-x64.tar.xz` | The same, for Intel Macs |

On macOS the C compiler, the system headers and swiftc (for `vex:crypto`) come from Apple's Command Line Tools, whose license doesn't allow passing them on; `xcode-select --install` installs them. Xcode, Android Studio and the Android SDK are never bundled either: `vex doctor` says how to install them.

## Layout

```
vex-sdk/
  bin/vex[.exe]           the command, with the standard library and runtime built in
  toolchain/              the C toolchain (Windows and Linux only) and sysroots
    bin/clang[.exe]
    sysroot/              Linux: musl and libcrypto, headers and static libraries
    sysroots/linux-arm64/ Linux: the same for the other Linux processor, with
                          compiler-rt's builtins, for cross builds
    sysroots/android-arm64/
                          every SDK: OpenSSL's headers and static libraries for
                          Android (also android-armv7, android-x64), which the
                          NDK lacks, for vex:net and vex:crypto
  docs/
    SYNTAX.md             the language guide
    README.md
    sdk.md                this page
    api/index.html        the standard library's API documentation
  version                 what this SDK is, as JSON
  LICENSE-APACHE, LICENSE-MIT, LICENSE-RUNTIME-EXCEPTION
  THIRD_PARTY_LICENSES    the notices of everything bundled
```

There is no `lib` folder: the standard library's `.vx` modules, the C runtime (`vexrt.h`) and the C half of `vex:crypto`, Monocypher included, are embedded in the `vex` binary when it's built, so a lone `vex` binary works too.

The `version` file describes the SDK for tools that embed or update it:

```json
{
  "name": "vex-sdk",
  "version": "0.2.0",
  "commit": "c0ede82...",
  "target": "linux-x64",
  "toolchain": { "name": "llvm", "clang": "23.1.6", "libc": "musl 1.2.6", "openssl": "3.5.9" }
}
```

`toolchain` is `{}` on macOS. On Windows it names the LLVM-MinGW release: `{ "name": "llvm-mingw", "version": "20261117", "clang": "23.1.6", "crt": "ucrt" }`.

## Finding the C compiler

`vex` looks for the C compiler in this order:

1. `$CC`, which may be a full path with spaces or a command with arguments.
2. `toolchain/bin/clang` of the SDK `vex` belongs to: the folder above the real `vex` binary, after following symbolic links, so a link to `vex` from `/usr/local/bin` still finds it.
3. `clang`, `cc` or `gcc` on `PATH`; on macOS that is the Command Line Tools' clang.

Nothing is looked up by absolute path, so the folder can be moved, renamed, put on another drive or in a path with spaces. `vex doctor -v` shows which compiler was chosen and says "bundled with the Vex SDK" for the SDK's own.

## Linux: static programs

The Linux toolchain targets `x86_64-linux-musl` (`aarch64-linux-musl` in the arm64 SDK). A `clang.cfg` next to clang sets the target, the sysroot, `-static`, lld and compiler-rt, so every program it builds is a static executable that runs on any Linux with that processor, whatever its C library. `vex:crypto` links the sysroot's static libcrypto from OpenSSL 3.5 (LTS), so no `libssl-dev` is needed; it adds a few megabytes to programs that import it.

clang itself is the LLVM release build, which needs glibc 2.35 or newer on the machine building programs (Ubuntu 22.04, Debian 12, Fedora 36 or newer). Sanitizers need the system's dynamic C library, so `--sanitize` asks for `CC=clang` with the distribution's clang instead.

## Cross builds

`vex build --target <os-arch>` builds for another system. `vex` takes a Linux sysroot from `--sysroot`, else `VEX_SYSROOT_<OS>_<ARCH>`, such as `VEX_SYSROOT_LINUX_ARM64`, else the SDK's `toolchain/sysroots/<target>`, and links it itself, so any clang works, the SDK's, a distribution's or Apple's.

Each Linux SDK bundles the sysroot of the other: the x64 SDK has `toolchain/sysroots/linux-arm64` and the arm64 SDK `toolchain/sysroots/linux-x64`, so `vex build --target linux-arm64` works on a fresh x64 machine with nothing else installed. A Linux target needs compiler-rt's builtins built for its processor, which LLVM ships only inside that processor's release, over a gigabyte to fetch for one small library. The release builds both Linux SDKs anyway, so after both are built the `cross sysroots` job copies each one's `toolchain/sysroot`, with its builtins in `usr/lib/libclang_rt.builtins.a`, into the other (`tools/sdk/add-sysroots.sh`): the same pinned musl and OpenSSL, built and checked on their own processor, with nothing extra to download or build. It adds about 3 MB to archives of about 120 MB. The Windows and macOS SDKs bundle no Linux sysroot; `--sysroot` serves them.

Every SDK bundles OpenSSL for each Android target in `toolchain/sysroots/android-<arch>`, since the NDK has no TLS or cryptography library. The `OpenSSL for Android` job of the release builds it once with `tools/android-openssl.sh`, trimmed to what `vex:net` and `vex:crypto` use, and `build.sh` copies it in from `VEX_SDK_ANDROID_OPENSSL`. Android builds use the NDK's clang with it as an extra include and library folder; `--sysroot` and `VEX_SYSROOT_ANDROID_<ARCH>` name another. A `vex:http` app grows by about 1 MB compressed per ABI (2.1 MB uncompressed for arm64).

- For a Linux target other than the host, `vex` passes `--target=<cpu>-unknown-linux-musl` (`armv7-unknown-linux-musleabihf` for 32-bit ARM) `--sysroot=<dir> -static -fuse-ld=lld -nostdlib`, names the sysroot's `crt1.o`, `crti.o` and `crtn.o`, and links `libc.a` with compiler-rt's builtins. The builtins come from the compiler when it has them for the target, else from the sysroot: `usr/lib/libclang_rt.builtins.a`, the folder where Alpine's `compiler-rt` package puts them, or GCC's `libgcc.a`. clang isn't left to find them, since it looks only among its own files. On arm64, atomics are compiled inline (`-mno-outline-atomics`), so builtins without the outline helpers do. On armv7 the builtins are named for the hard-float ABI, `libclang_rt.builtins-armhf.a`, and they also do the 64-bit division and overflow checks that `int` needs.
- Alpine's `musl-dev`, `compiler-rt`, `openssl-dev` and `openssl-libs-static` packages for the target, unpacked into one folder, make a complete sysroot; `tools/sysroot.sh` does it, and CI uses it to build for linux-arm64 and linux-armv7 and run the results under qemu: for armv7, every example and every program in `tests/run`, in ARM mode and again in Thumb mode (`go test ./tests -run TestExamples -target linux-armv7 -runner qemu-arm`).
- A Mac builds for either Mac processor with `-arch`, and compiles the Swift of `vex:crypto` for it too. Mac programs aren't built elsewhere, since Apple's SDK may not be passed on.
- A Windows program from another system needs `CC` to name the clang of LLVM-MinGW, which finds its own MinGW files; `vex` passes `--target=x86_64-w64-mingw32`.
- `linux-armv7` targets ARMv7-A with VFPv3-D16 and the hard-float ABI (`-mfpu=vfpv3-d16`), the baseline Alpine and Debian assume, so programs run on boards without NEON too.

### 32-bit ARM

The runtime was written for 64-bit pointers in a few places, and armv7 changes them:

- The stack switch of async functions and generators is in ARM mode, whatever mode the C is compiled in. It saves r4 to r11, lr and d8 to d15 on the task's stack, and r3 pads the frame so sp stays 8-byte aligned. Its symbols are typed as functions, so lld turns calls from Thumb code into `blx`, and `bx lr` returns in the caller's mode.
- The collector spills r4 to r11 with one `stm` before it scans the stack, rather than relying on the layout of `jmp_buf`.
- Layouts keep one bit per 8-byte word. On 32-bit a word can hold two pointers, so the collector reads both halves of each word whose bit is set, a field that starts inside a word sets the bits of both words it spans, and an element whose size isn't a multiple of 8 counts as all pointers. A closure's layout is taken from where its environment lies rather than assumed to be the second word.
- `int` stays 64 bits. Sizes worked out with ints are checked against the address space before they are allocated, so a string too large for 32-bit memory stops with out of memory instead of wrapping around, and a large object is at most a quarter of the address space, since its size is kept shifted left by 2.
- The runtime uses only 32-bit atomics, so no 64-bit atomic helpers are needed; clang inlines 64-bit arithmetic or calls compiler-rt for division and overflow checks.

What still differs is cost, not behaviour: 64-bit arithmetic is slower, about 3 GB of addresses limit the heap and the number of task stacks (256 KB each), and the conservative stack scan keeps dead objects alive more often, since more numbers look like heap addresses.


## Frameworks and extension commands

Every command is a `vex` command (decided 2026-12-03). A framework built on Vex, such as the native UI framework, adds its commands to `vex` instead of shipping a tool of its own: `vex run` on a simulator, `vex devices`, store builds and app checks in `vex doctor` come from the framework, and the user only ever types `vex`. V-515 builds the hand-off; the framework's command names are designed with it (vex-ui U-109).

Built in V-515 (2026-12-08), with the changes the UI framework asked for in vex-ui's `docs/design/tool.md`.

### The extension folder

A framework is installed into the SDK as an extension folder, `<vex-sdk>/extensions/<name>/`, holding `extension.toml` and its files. The framework's download is this SDK with the extension already inside, so one archive gives both, pinned together. Folders starting with `.`, and folders without `extension.toml`, are skipped; an extension folder or template folder may be a symbolic link.

```toml
[extension]
name = "ui"                   # the folder's name; lowercase letters, digits and -
version = "0.3.0"             # the extension's own version, listed by vex version
vex = "0.9.4"                 # the vex it was released with; any other vex won't use it
description = "Native iOS and Android apps"
exec = "bin/vex-ui"           # runs every command; .exe is added on Windows when only that exists

[[command]]                   # a command it adds: vex devices
name = "devices"
summary = "List and boot simulators, emulators and connected phones"

[project]                     # the projects it claims
tables = ["app", "module"]    # package.toml's [app] or [module], or any [app.<name>] or [module.<name>]
commands = ["run", "build", "test", "clean"]

[[template]]                  # a vex new template
name = "app"
summary = "An app for iOS and Android"
path = "templates/app"
flag = "app"                  # vex new --app, the same as vex new --template app

[[template.param]]
name = "id"                   # set with --id <value>, written {{id}}
default = "com.example.{{name}}"
help = "the app id, reversed domain style"

[[doctor]]
id = "xcode"
title = "Xcode, for iOS apps"

[packages]
ui = "package"                # package:ui is <extension>/package

[hooks]
after-get = true              # vex get runs <exec> prepare in the projects it claims
```

Every path is inside the extension folder, written with `/`. A manifest with a problem, and two extensions that add the same command, template, template flag or package, or claim the same table, are errors naming the file or both extensions; any of them stops every extension from being used until it is fixed, while the built-in commands keep working outside claimed projects. An extension whose `vex` isn't this vex's version (build metadata after `+` aside) stays listed but every use of it fails with a message naming both versions, so a hand-copied extension from another release can't run half-working.

### How a command is found

1. A built-in command runs; built-ins can never be replaced. The one exception is a claimed project (below).
2. Otherwise a command of an installed extension, run as `<exec> <cmd> args...`.
3. Otherwise a program named `vex-<cmd>` on `PATH`, run as `vex-<cmd> args...`, as git and cargo do.

The child runs in the current folder with the terminal's input and output and `VEX` (the path of this `vex`), `VEX_SDK` (the SDK folder) and `VEX_EXTENSION` (the extension's name, or `vex-<cmd>` for a program on `PATH`) added to its environment; its exit status is `vex`'s. With `-v` or `--verbose` (before any `--`), `vex` prints the hand-off to stderr on lines starting `vex:` (the extension, its executable and the variables it adds), passes `--verbose` in place of `-v`, and sets `VEX_VERBOSE=1` for the extension and the tools it starts, which print their own steps on lines starting `ui:` (agreed with vex-ui, P9.7). A `vex` started with `VEX_EXTENSION` set never hands a command on: claimed built-ins run as built-ins and extension and `PATH` commands are unknown, so an extension calls `"$VEX" build ...` to compile without coming back to itself.

### Claimed projects

A project is claimed by the extension whose `[project]` lists, in `tables`, a table its `package.toml` has, or a table under it: `tables = ["app", "module"]` claims projects with `[app]`, `[app.ios]`, `[module]` or `[module.android]`. A claimed table is a top-level name of lowercase letters, digits, `_` and `-`, never one vex reads itself (`[package]`, `[c]`, `[deploy]`, `[dependencies]`, `[dev-dependencies]`, `[platforms]`, `[native]`), apart from `[app]`, which package.toml keeps for the app framework's settings (V-838). Two extensions that claim the same table are an error naming both. Tables other than `[app]` are ordinary package sections, so the extension's package declares them with `owns = ["module"]`, and built-ins that read the project, such as `check` and the Xcode and Gradle builds below, accept them in projects that depend on it. For such a project the built-in commands listed in `commands`, from `run`, `build`, `test` and `clean`, go to `<exec> <cmd> args...` with the whole command line unparsed. When no installed extension claims `[app]`, the command fails and says to install the Vex UI SDK; it never falls back to the built-in, which would build the app as a program. A project with no claimed table and no `[app]` uses the built-ins, whatever folders it has: `ios/` and `android/` folders mark nothing. Other built-ins, such as `check`, `fmt` and `doc`, never go to the extension, and neither do the builds that the build phases of Xcode and Gradle run for the host app: `vex build` with `--xcode`, `--xcode-info-plist`, `--xcode-embed`, `--gradle`, `--print-app-info`, `--shared` or `--archive` (and so `--xcframework`, which needs one of them), with or without `=value`. The project is the nearest folder with a `package.toml` at or above the first argument before `--` that names a file or folder (a file's folder), or else at or above the current folder, so `vex test` in `lib/` and `vex run app/lib/main.vx` are claimed too.

### The Gradle build

An Android app's Gradle build runs `vex build --gradle` (V-408), as an Xcode app's build phase runs `vex build --xcode`. Gradle starts it without `VEX_EXTENSION`, so it stays with the built-in in a claimed project. Gradle hands nothing to a task's environment, so the interface is flags only, each from the variant Gradle is building:

```
<vex> build --gradle [project folder]
    -o <jniLibs folder>          required: the variant's generated jniLibs folder
    --abis <list>                Gradle's ABI names, comma separated: arm64-v8a, armeabi-v7a, x86_64 (default: all three)
    --min-os <level>             the variant's minSdk (default: android-min of [platforms], else 26)
    --build-type <name>          the variant's build type; a name containing "debug", in any case, is a debug build
    [--lib-name <name>]          the library's name (default: the package name)
    [--opt <0-3>] [--traces]
```

- It writes `<jniLibs folder>/<abi>/lib<name>.so` for each ABI, rewritten only when it changed, and removes `lib<name>.so` of ABIs no longer asked for, since Gradle packages every ABI folder it finds. ABIs map to `--target android-arm64`, `android-armv7` and `android-x64`; `x86` and other names are an error. The NDK is found as for `--target android-*` (`ANDROID_NDK_HOME`, `ANDROID_NDK_ROOT`, `$ANDROID_HOME/ndk`, Android Studio's SDK).
- A debug build type builds as `--debug` does: unoptimized, with debug information, `os.isDebug` true and stack traces. Other build types are release builds, optimized and stripped.
- Standard output and error go to logcat in debug builds, tagged with the package name. In release builds they go nowhere unless the app's `[app]` table has `release-logs = true` (any other value than `true` or `false` is an error), so a store build doesn't log by default.
- The project is the folder given, else the nearest folder with a `package.toml` at or above the current folder, which for a Gradle task is the module folder, such as `android/app`.
- Messages are plain `vex:` lines and compiler diagnostics, which Gradle shows as the task's output; the exit status fails the task.

The UI framework's Gradle plugin calls it from its build task, once per variant, in place of a `vex build --target … --shared` per ABI and the copying after it:

```kotlin
exec.exec {
    executable = vex                          // <vex.sdk>/bin/vex, from android/vex.properties
    args("build", "--gradle", appFolder,
        "-o", outputDir.get().asFile.path,    // added with variant.sources.jniLibs.addGeneratedSourceDirectory
        "--abis", abis.joinToString(","),     // android.injected.build.abi when Android Studio sets it, else all three
        "--min-os", variant.minSdk.apiLevel.toString(),
        "--build-type", variant.buildType ?: "release",
        "--lib-name", "app")                  // System.loadLibrary("app") in the framework's activity
}
```

`android/vex.properties` stays the extension's file: it holds what only the framework knows, the paths of the SDK (`vex.sdk`) and of `package:ui` (`vex.ui`), the NDK version and prebuilt test libraries. The version and API levels it copies from `package.toml` can instead come from `vex build --print-app-info --json` at configuration time (`versionName`, `buildNumber`, `androidMin`, `androidTarget`, `androidCompile`), so a version bump needs no `--config-only` run; that move is the framework's choice. Its `packages` array gives the folder, source and `[native.android]` section of every package of the build, so the Gradle plugin finds native sources, dependencies and registrants without reading lock files or the cache layout; see [native dependencies](packages.md#native-dependencies-p319c).

### Hooks

`[hooks]` asks vex to run the extension at points of its own commands, in the projects it claims; its one key is `after-get` (P3.19b). With `after-get = true`, `vex get` runs `<exec> prepare` in the project folder once it has written `package.lock`, with the environment of every hand-off, so the extension can regenerate what it derives from the packages, such as the app's local Swift package, before Xcode resolves it. A failing prepare fails `vex get` with the extension's own output and a line naming it and its exit status, which becomes `vex get`'s. Nothing runs in a project the extension doesn't claim, or when `VEX_EXTENSION` is set, so the extension can call `"$VEX" get` from prepare without coming back to itself. Values other than `true` and `false`, and other keys, are manifest errors.

### Templates

`vex new --template <name> <dir>`, or `vex new --<flag> <dir>` for a template with a `flag`, copies the template's folder into the new project folder, which must not exist or be empty. Files ending in `.tmpl` lose the suffix, so the template's own `package.toml` and `.vx` files aren't read as a project. In file and folder names and in text files (valid UTF-8 without NUL bytes), `{{name}}` becomes the package name, `{{Name}}` the same in title case with spaces (`my_notes` becomes `My Notes`), and `{{<param>}}` each declared parameter, from `--<param> <value>` or else its default, in which `{{name}}` and `{{Name}}` are filled in. A parameter without a default must be given. A value can't be empty or hold `/`, `\`, `..`, `{{`, quotes, `$`, `<`, `>`, `&` or control characters, since it goes into file names and source files, and a parameter may declare `pattern`, a regular expression every value must match, such as one for a reversed domain name. No file is written outside the new folder, an empty template is an error, and a failed copy removes everything it wrote. Other `{{...}}` text is left alone, and file permissions are kept. A template flag or parameter named like a built-in flag of `vex new` (`lib`, `template`, `h`, `help`), or a parameter named `name`, is a manifest error, as is a parameter that is another template's flag.

### Doctor checks

`vex doctor` runs its own checks, then for each extension with `[[doctor]]` checks runs `<exec> doctor --json <id>...` once and reads one JSON object per line: `id`, `status` (`ok`, `warning`, `error` or `skipped`), `summary`, `details` and `fix`. Each check is shown as `<extension>: <title>`. A line that isn't JSON, has an unknown status or repeats a check, and a check with no line, fail only that check. An `error` result, a malformed one, or an extension that can't be used makes `vex doctor` exit with status 1, as a missing C compiler does; warnings don't.

### Packages

`[packages]` maps package names to folders inside the extension. A project uses one with the dependency source `ui = { sdk = "ui", version = "0.3" }`, where `version`, optional, is the oldest release of the extension it accepts: an older one stops the build with a message naming both versions, and a newer one builds it. Like the standard library, such a package comes with the SDK: it is read from the extension's folder on every build, with no download, no hash and no checksum log lookup, since the SDK archive is checked when it is downloaded and pins the extension. `package.lock` records it as `name` and `sdk` only, as it does path dependencies, so upgrading the SDK changes no lock file. Packages from git may depend on it too; one package can't come from both the SDK and another source.

### Help and version

`vex help` lists each extension under its name and version with its commands, the built-ins it takes over in claimed projects and its templates, and any problems with the extensions. `vex help <cmd>` runs `<exec> help <cmd>` for an extension's command; for a claimed built-in it prints the built-in's help and then the extension's. `vex help new` lists the templates and their parameters. `vex version` prints `vex <version>` and then `<extension> <version>` for each installed extension.

### Names taken

The UI framework's extension `ui` adds `devices` and `logs`, so no built-in command takes those names. Anything a framework needs beyond the SDK, such as Xcode or Android Studio, stays the user's to install; its `vex doctor` checks say what is missing.

## Releases

Pushing a `v*` tag runs `.github/workflows/release.yml`. It builds each archive with `tools/sdk/build.sh`, the arm64 Linux one on GitHub's arm64 runner, adds each Linux SDK's sysroot to the other, signs `vex` where the secrets for it are set (codesigning and notarization on macOS, Authenticode on Windows), writes `SHA256SUMS` and, where its secret is set, signs it with minisign, then unpacks each archive on a fresh runner, in a folder with spaces and with no other compiler on `PATH`, and runs `vex doctor`, a hello world, a `vex:crypto` program and `vex test`. The Linux SDKs also cross build both programs with their bundled sysroot and check the processor of the result. Only then are the archives attached to the GitHub release, the Homebrew formula updated for macOS and Linux on both processors, and a `winget` manifest offered for the Windows one. The release notes end with a Thanks section naming everyone whose work is in the release; GitHub's generated notes, which the release starts from, list first-time contributors. A manual run of the workflow (`gh workflow run release.yml --ref <branch>`) builds and tests everything and publishes nothing.

An archive can be built locally the same way:

```sh
tools/sdk/build.sh macos-arm64 dist      # writes dist/vex-sdk-<version>-macos-arm64.tar.xz
tools/sdk/build.sh windows-x64 dist      # on any machine with curl and zip
tools/sdk/build.sh linux-x64 dist        # on x86-64 Linux
tools/sdk/build.sh linux-arm64 dist      # on arm64 Linux
```

Downloads are pinned by version and SHA-256 at the top of `tools/sdk/build.sh`.
