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
  toolchain/              the C toolchain (Windows and Linux only)
    bin/clang[.exe]
    sysroot/              Linux: musl and libcrypto, headers and static libraries
    sysroots/linux-arm64/ Linux: the same for the other Linux processor, with
                          compiler-rt's builtins, for cross builds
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

The planned shape:

- A framework is installed into the SDK as an extension folder, `<vex-sdk>/extensions/<name>/`, holding an `extension.toml` and its files. The framework's download is this SDK with the extension already inside, so one archive gives both, pinned together.
- `extension.toml` lists the commands the extension adds, the templates it offers to `vex new` (such as an app template, chosen with `vex new --template app`), and the checks it adds to `vex doctor`.
- `vex <cmd>` runs a built-in command when there is one; built-in commands can't be replaced. Otherwise it looks for `<cmd>` in the installed extensions' manifests, then for an executable named `vex-<cmd>` on `PATH`, as git and cargo do, and runs it with the remaining arguments. The child gets `VEX` (the path of this `vex`) and `VEX_SDK` (the SDK folder) in its environment, so it calls the same toolchain.
- `vex help` lists extension commands under their extension's name, and `vex help <cmd>` asks the extension for its help text.
- Two extensions that add the same command are an error naming both.
- Anything a framework needs beyond the SDK, such as Xcode or Android Studio, stays the user's to install; its `vex doctor` checks say what is missing.

## Releases

Pushing a `v*` tag runs `.github/workflows/release.yml`. It builds each archive with `tools/sdk/build.sh`, the arm64 Linux one on GitHub's arm64 runner, adds each Linux SDK's sysroot to the other, signs `vex` where the secrets for it are set (codesigning and notarization on macOS, Authenticode on Windows), writes `SHA256SUMS` and signs it with minisign, then unpacks each archive on a fresh runner, in a folder with spaces and with no other compiler on `PATH`, and runs `vex doctor`, a hello world, a `vex:crypto` program and `vex test`. The Linux SDKs also cross build both programs with their bundled sysroot and check the processor of the result. Only then are the archives attached to the GitHub release, the Homebrew formula updated for macOS and Linux on both processors, and a `winget` manifest offered for the Windows one. A manual run of the workflow (`gh workflow run release.yml --ref <branch>`) builds and tests everything and publishes nothing.

An archive can be built locally the same way:

```sh
tools/sdk/build.sh macos-arm64 dist      # writes dist/vex-sdk-<version>-macos-arm64.tar.xz
tools/sdk/build.sh windows-x64 dist      # on any machine with curl and zip
tools/sdk/build.sh linux-x64 dist        # on x86-64 Linux
tools/sdk/build.sh linux-arm64 dist      # on arm64 Linux
```

Downloads are pinned by version and SHA-256 at the top of `tools/sdk/build.sh`.
