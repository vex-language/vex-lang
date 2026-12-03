# Vex Backlog

Vex is a compiled, statically typed language for building truly native mobile apps:
Flutter-style tree syntax, real UIKit / Android widgets, tiny binaries, no VM or JS bridge.

Pipeline: `.vx` → Lexer → Parser → Type checker → C codegen → clang → native binary.
The compiler is written in Go. The approved syntax is in [docs/SYNTAX.md](docs/SYNTAX.md).

**Status:** `[ ]` todo · `[~]` in progress · `[x]` done
**Size:** S (≤ ½ day) · M (1–2 days) · L (3–5 days) · XL (1–2 weeks)

---

## Phase 1: Core language (v0.1)

Goal: `vex run hello.vx` compiles and runs native programs with structs, lists, methods and string interpolation.

### 1.1 Project setup
- [x] **V-001** Repo layout, `go.mod`, `.gitignore`, git init (S)
- [x] **V-002** `vex` CLI skeleton: `version`, `help`; `run`, `build`, `emit-c` added with V-045 (S)
- [x] **V-003** Error type with file:line:col, a source snippet, a caret and an optional hint (S)

### 1.2 Lexer
- [x] **V-010** Tokens: identifiers, keywords, int/float/string/bool literals, operators (M)
- [x] **V-011** Automatic statement end at newline (Go-style rules) (S)
- [x] **V-012** Comments `//`, `///` and `/* */`, string escapes, `1_000` digit separators (S)
- [x] **V-013** String interpolation tokens: `"Hi {name}, {count + 1}"` with nesting (M)
- [x] **V-014** Lexer unit tests (S)

### 1.3 Parser and AST
- [x] **V-020** AST node types for declarations, statements and expressions (S)
- [x] **V-021** Top level: `fn`, `struct` with fields, default values, methods and `static fn` (M)
- [x] **V-022** Functions: typed parameters, default values, `-> Type`, one-line `=> expr` bodies (M)
- [x] **V-023** Statements: `let`, `var`, assignment and `+= -= *= /= %=`, `if/else if/else` without parentheses, `while`, `return`, `break`, `continue` (M)
- [x] **V-024** Loops: `for x in list`, `for i, x in list`, `for i in a..b`, `for i in a..=b` (S)
- [x] **V-025** Expressions with a Pratt parser: precedence, unary, call, index, member access, list literals `[1, 2]` (M)
- [x] **V-026** Call syntax shared by functions, constructors and future widgets: positional plus named arguments `User(name: "Ann")`, trailing blocks `f(x) { ... }` (M)
- [x] **V-027** Helpful messages for common mistakes, e.g. `else` on a new line, `;` or `()` around `if` conditions (S)
- [x] **V-028** Parser unit tests (S)

### 1.4 Type checker
- [x] **V-030** Types: `int`, `float`, `bool`, `string`, `[T]` lists, structs (S)
- [x] **V-031** Scopes, name resolution, shadowing rules (M)
- [x] **V-032** Type inference for `let x = ...`; annotation for empty lists (`let xs: [int] = []`) (M)
- [x] **V-033** `let` (immutable) vs `var` (mutable) enforcement (S)
- [x] **V-034** Named and default arguments: matching, missing or unknown names, duplicates (M)
- [x] **V-035** Structs: constructor `User(...)` from fields, field defaults, methods with implicit `self` (fields used without `self.`), `static fn` called as `User.guest()` (L)
- [x] **V-036** Missing-return detection on all paths (S)
- [x] **V-037** Built-in functions: `print`, `println`, `input`, `panic`, `assert`, `int()`, `float()`, `str()` (S)
- [x] **V-038** Built-in members: lists `.len`, `.push()`, `.pop()`, `.contains()`; strings `.len`, `.upper()`, `.lower()`, `.contains()`, `.split()` (M)
- [x] **V-039** Clear type errors with hints, e.g. int + string suggests `"{count} items"`, int/float mix suggests `float()` (S)

### 1.5 C code generation and runtime
- [x] **V-040** C runtime: lists, strings, allocation, printing (M)
- [x] **V-041** Runtime safety: bounds checks, divide by zero, bad number parsing, empty `pop()`, all with file and line (S)
- [x] **V-042** Codegen: functions, defaults, named arguments, structs, methods, all statements and expressions (L)
- [x] **V-043** String interpolation codegen for every printable type (S)
- [x] **V-044** Printing lists and structs: `[1, 2]`, `User(name: "Ann", age: 30)` (S)
- [x] **V-045** Call clang with `-fwrapv -O2`; respect the `$CC` environment variable (S)

### 1.6 Tests, examples, docs
- [x] **V-050** Golden tests: `examples/*.vx` + `*.out`, run by `go test` (S)
- [x] **V-051** Error tests: `tests/errors/*.vx` with an expected message (S)
- [x] **V-052** Examples: hello, fibonacci, structs/methods, prime sieve, sorting, input (S)
- [x] **V-053** `README.md`: install, CLI, language tour (M)

**Phase 1 done when:** all examples run, all tests pass, and `vex build` produces a standalone binary.

---

## Phase 2: Language for apps (v0.2)

Goal: the language features real apps need before any UI work.

**Progress:** 98 of 98 tasks done. The language has enums and `match`, optionals, errors, closures, generics (functions, structs, enums and methods), interfaces (generic, extending others, with properties, static requirements, `Self`, generic methods and extensions, defaults from sub-interfaces, for structs and enums), maps, modules, C interop (handles, sized numbers, callbacks, exports, Objective-C, structs by value, enums, unions, bitfields, constants, variadic functions and pointers), async/await with an event loop (async closures, function values and interface methods, cancellation, timeouts and streams included), isolates and channels, records, patterns (struct, list and record patterns, `when` guards, `if case`, checked for exhaustiveness and unreachable arms), constants (`const`, `static const`, frozen collections), type aliases (`typedef`, generic ones included), multi-line and raw strings, extensions (methods, getters and static members for structs, enums and built-in types), tear-offs (methods, static methods, cases and constructors as values), operator overloading for structs, bitwise operators, safe number parsing, list sorting and searching, `if` as a value, type tests with smart casts, derived equality and hashing with struct and record map keys, top-level and static variables, platform conditionals, tests with `vex test`, debug and sanitizer builds, warnings for unused variables and unreachable code, collection `if`/`for`/spread, builder blocks, trailing blocks with parameters (`xs.map { x in x * 2 }`, `it`), custom printing with `toString()`, local functions, comma conditions with `if let x` shorthand, `guard cond else` and `?? return`, `defer`, named loops and `repeat { } while`, ranges as values with `step`, `reversed` and slicing (`xs[1..3]`, `s[2..]`), `Iterable<T>` with generators and lazy `map`/`filter`/`take`, `let` and `private(set)` fields with `init` blocks and `copy`, getters, setters and `didSet`, and a first standard library (`vex:math`, `vex:strings`, `vex:time`, `vex:fs`, `vex:os`, and `vex:json` with `Codable` types). A full QA pass has been fixed: compiler crashes and hangs, generated C that failed to compile, wrong runtime behaviour, valid code the parser and type checker rejected, and unclear diagnostics. A second QA pass compared the language with Dart 3, Swift and Kotlin; its gaps are V-150 to V-178. Next come the features the `vex-ui` framework is built on (V-150 to V-159; bitwise operators, safe parsing, list essentials, conditional values, type tests, equality, shared state, async values, cancellation, platform conditionals, `vex test`, build modes, warnings and streams are done), then the features developers expect from a modern language. C interop is complete: release functions, callbacks from C threads, `vex bind c` and a guide with SQLite and libcurl wrappers. Each new piece of syntax is approved before it is built.

### Done
- [x] **V-100** Enums with data plus `match` (exhaustive) (L)
- [x] **V-101** Optionals `User?` with `if let`, `??` and `?.`; no null crashes (L)
- [x] **V-102** Errors: `throws` / `throws(E)`, `throw`, `try`, `catch`, `try?` (L)
- [x] **V-103** Closures / lambdas, needed for UI event handlers (L)
- [x] **V-104** Generics for functions and structs (XL)
- [x] **V-106** Maps `[string: int]` (M)
- [x] **V-117** Interfaces: a struct declares which interfaces it implements (L)
- [x] **V-105** Modules: a folder is a module; `import "vex:math"`, `import "models"`, `as`; `pub` visibility; `package.toml`; first `vex:math` and `vex:strings` (L)
- [x] **V-107** Memory management: tracing GC, stage 1 mark and sweep ([design](docs/design/memory.md)) (XL)
- [x] **V-113** Hardening: fuzzing, sanitizers, Linux and macOS CI, feature-combination tests (M)
- [x] **V-114** Hardening 2: random program generator with known output, stack overflow errors, independent review (M)
- [x] **V-120** Integer overflow stops the program by default; `&+` `&-` `&*` wrap; benchmarked against Go (M)
- [x] **V-110** C interop: `extern fn` with `as "c_name"`, string conversion, `[c]` sources, libs and flags in `package.toml` (M)
- [x] **V-127** Standard library: float math in `vex:math` through C (`sqrt`, `sin`, …) and `vex:time` (M)
- [x] **V-129** Standard library: files, processes and environment (`vex:fs`, `vex:os`); `vex run` passes arguments (M)
- [x] **V-131** Strings: `replace`, `trim`, `trimStart`, `trimEnd`, `startsWith`, `endsWith`, `indexOf`, `substring`, `chars`, `lines` (M)
- [x] **V-108** Standard library: strings, math, time and files, delivered by V-127, V-129 and V-131 (L)
- [x] **V-118** Builder blocks: a trailing `{ }` for a list parameter builds the list, one element per line, with `let`, `if`, `for` and `...`; `Column { }` without `()` (M)
- [x] **V-133** Collection `if`, `for` and spread `...`/`...?` inside list and map literals, as in Dart (M)
- [x] **V-119** Setters `set name(v: T)` and `didSet` blocks on fields with `oldValue` (M)
- [x] **V-134** Getters `get name -> T`, read like fields (S)
- [x] **V-125** Generics: generic enums such as `Result<T>`, methods with their own type parameters, generic functions as values (`first<int>` or from the expected type) (M)
- [x] **V-126** Interfaces: generic interfaces such as `Ordered<T>`, interfaces that extend others, enums that implement interfaces, getters and setters in interfaces, met by accessors or fields (M)
- [x] **V-130** C interop: sized numbers (`int32`, `uint8`, `float32`...) in extern signatures, `extern type` pointer handles, `fn` callbacks with a kept context, `export fn`, Objective-C `.m` sources and Apple frameworks (M)

### Needed by the UI framework (Phase 3 starts after these)
- [x] **V-135** `async`/`await` with an event loop: `async fn`, `Future<T>`, `await`, `all`/`any`, `run`, `time.sleep`, and `vex_poll` for platform run loops; each task runs on its own stack (XL)
- [x] **V-148** Streams: `Stream<T>`, `async fn ... -> Stream<T>` with `yield`, `for await`, and `StreamController<T>`, for UI events and HTTP bodies (L)
- [x] **V-147** Isolates: `isolate.run` and `isolate.spawn` run code in parallel on threads with their own heaps; `Channel<T>` carries deep-copied messages between them; `while let` (XL)
- [x] **V-150** Bitwise operators `& | ^ ~ << >>` and `&= |= ^= <<= >>=` on `int`, with `&` binding tighter than `==`; shifts outside 0–63 stop the program (M)
- [x] **V-151** List essentials: `sort()`, `sort(by:)`, `sorted`, `reversed`, `insert(x, at:)`, `remove(at:)`, `removeWhere`, `indexOf`, `first`, `last`, `isEmpty`, `find`, `any`, `all`, `reduce`, `join`, `flatMap`, `clear`, `min`, `max`, `sum`, `slice`; sorting is stable (M)
- [x] **V-152** Safe parsing and number basics: `int.parse(s)` and `float.parse(s)` returning optionals, `int.parse(s, radix: 16)`, `int.max`/`int.min`, `float.infinity`/`float.nan`, `isNaN`/`isFinite`, `toFixed`, `str(n, radix:)` (S)
- [x] **V-153** Conditional values: `if … else …` as an expression, with `else` required (S)
- [x] **V-154** Type tests on interface values: `x is T`, `x as? T`, and type patterns in `match` and `if case` for any interface; shares the pattern work with V-144 (M)
- [x] **V-155** Equality and hashing: synthesised `Equatable`/`Hashable` for structs and enums, hand-written `hash()`, structs, records and enums as map keys, `==` on lists and maps of Equatable values, `===` for identity (L)
- [x] **V-156** Top-level and `static` `var`/`let`, initialised lazily, one copy per isolate (M)
- [x] **V-157** Async everywhere: async closures, async function values, async interface methods and async tear-offs; extends the closure part of V-148 (L)
- [x] **V-158** Cancellation and timeouts: `future.cancel()`, cancellation reaching `await` points as an error, `time.timeout(future, ms)`, task groups that cancel their children (L)
- [x] **V-159** Platform conditionals: `os.target` and `os.arch` as compile-time constants whose dead branches are skipped, and per-target `[c]` sources in `package.toml` (M)

### Modern language features
- [x] **V-136** Records in the Dart 3 style: `(int, string)`, `({int x, int y})`, `.$1` and named fields, value equality, and `let`/`var`/`for` destructuring (M)
- [x] **V-137** Destructuring and richer patterns: `let (a, b) = pair`, struct and list patterns, guards in `match` arms, ranges, `if case` (L)
- [x] **V-138** Constants: top-level `const` values computed at compile time (S)
- [x] **V-139** Extensions: add methods to existing types, built-in ones included (M)
- [x] **V-140** Type aliases for long types (S)
- [x] **V-141** Multi-line and raw strings (S)
- [x] **V-142** Operator overloading for structs: arithmetic, `==`, ordering and indexing (M)
- [x] **V-143** Tear-offs: methods and constructors as values, as in `names.map(user.greet)` (S)
- [x] **V-144** Sealed interfaces: a closed set of structs that `match` checks exhaustively, with type patterns (M)
- [x] **V-145** Null-aware elements in collections and `?[ ]` indexing (S)
- [x] **V-146** Extension types: zero-cost wrappers that make `UserId` and `int` different types (M)
- [x] **V-160** Trailing blocks with parameters: `xs.map { x in x * 2 }`, and an implicit name for a single parameter (M)
- [x] **V-161** Fields: `let` fields set once at creation, field types inferred from defaults, `init` blocks for validation, a generated `copy(field:)`, fields readable everywhere but set only inside the type (L)
- [x] **V-162** Optional ergonomics: `if let x` shorthand, comma-separated conditions in `if`/`while`/`guard`, `guard cond else`, and `?? return`/`throw`/`break`/`continue` (M)
- [x] **V-163** Control flow: `defer`, labelled `break`/`continue`, `repeat { } while` (M)
- [x] **V-164** Ranges as values: a `Range` type with `contains`, `step` and `reversed`, and list slicing `xs[1..3]` (M)
- [x] **V-165** Iteration: an `Iterable<T>` interface that `for in` accepts, and generators with `yield`; shares machinery with V-148 (L)
- [x] **V-166** Enum reflection: `Type.cases`, `.name`, raw values `enum C: int { red = 1 }` with `C(rawValue:)` returning an optional, `==` on enums with data, operators on enums (M)
- [x] **V-167** Interfaces: static requirements, `Self`, generic methods and extensions of interfaces; needed for typed JSON (V-109) (L)
- [x] **V-168** Custom printing: a `toString()` method used by `println`, `str` and interpolation (S)
- [x] **V-169** Local named functions, recursive ones included (S)
- [x] **V-170** List conversion between element types: `[B]` passed as `[A]` for a fresh copy, and `cast<A>()` (S)
- [x] **V-196** Interfaces: generic methods in interface extensions, and defaults from sub-interfaces (S)

### Tools and packages
- [x] **V-121** Package manager: `vex get` from public git repos, `package.lock` with hashes ([design](docs/design/packages.md)) (L)
- [x] **V-122** `vex doc`: API docs from `///` comments (M)
- [x] **V-124** Benchmark suite in the repo (`bench/`): Vex programs with Go equivalents and a script that compares them (M)
- [x] **V-123** Stack traces: runtime errors list the chain of calls with their lines (M)
- [x] **V-128** Modules, next steps: warn about unused imports, `pub` names whose types are private, and errors sorted with the root module first (S)
- [x] **V-176** `vex test`: test blocks or `_test.vx` files, filtering by name, and failures that show both values (M)
- [x] **V-177** Build modes: `--debug` (`-O0 -g`, keeps the C) and `--sanitize=address,undefined` alongside today's `-O3`, and `$VEX_CFLAGS` documented in `vex help build` (S)
- [x] **V-178** Warnings for unused local variables and unreachable code, and diagnostics that name unsupported features (`is`, labels, `defer`, `x!`) (S)
- [x] **V-179** Docs fixes: stale lines about properties, tear-offs and `==` in SYNTAX.md, typed fields in the UI sketch, and the conditional-value, overloading and inheritance decisions in the log (S)

### Runtime and libraries
- [x] **V-109** JSON encode/decode built in, no codegen step (L)
- [x] **V-132** Bytes: a type for binary data, and reading and writing binary files (M)
- [x] **V-115** Print values through one growing buffer; deeply nested values print in quadratic time today (S)
- [x] **V-116** Unicode-aware strings: `upper`/`lower` beyond A–Z, and counting visible characters (grapheme clusters) (M)
- [x] **V-111** GC stage 2: precise roots and object layouts (L)
- [x] **V-112** GC stage 3: generational collection (done), returning memory to the OS (XL)
- [x] **V-149** Leave out the overflow and bounds checks the compiler proves can't fail, and the capacity check of presized list fills (M)
- [x] **V-171** `Set<T>` of Hashable values, with literals, `insert`, `remove`, `contains`, `union`, `intersection` and `subtracting` (M)
- [x] **V-172** Map helpers: `isEmpty`, `getOrPut`, `update`, `filter`, `mapValues`, `entries` (S)
- [x] **V-173** String helpers: `isEmpty`, `lastIndexOf`, `count`, a `split` limit, `padStart`/`padEnd`, `reversed`, `capitalize`, and `vex:strings` functions as methods (S)
- [x] **V-174** Format specs in interpolation: `"{x:.2}"`, `"{n:04}"`, `"{n:x}"` (M)
- [x] **V-175** Standard library: `vex:random`, `vex:datetime` (`now`, `Duration`, ISO 8601, calendar fields), `eprintln` and `os.stderr`, and `vex:regex` (L)
- [x] **V-176** `vex:crypto`: SHA-2, HMAC, HKDF, secure random bytes, UUID v4, constant-time compare, Argon2id and PBKDF2, `seal`/`open` with ChaCha20-Poly1305 or AES-256-GCM, Ed25519 and P-256 signatures. Only audited code (Monocypher) or each system's provider (CryptoKit, Conscrypt, CNG, libcrypto), never our own primitives; keys are their own types; MD5 and SHA-1 only under `legacy`; RFC and Wycheproof test vectors in CI on every system (L)

### Windows

Goal: the compiler, `vex` and programs built with it run on Windows 10 and 11 (x86-64 and arm64), using clang from LLVM-MinGW so no Visual Studio is needed.

- [x] **V-180** `vex` on Windows: paths, temporary folders, finding clang, `.exe` outputs, `run`, `build`, `test`, `doc` and `get`, and CRLF source files (M)
- [x] **V-181** Runtime threads on Windows: isolates, channels and thread-local storage on Win32 (M)
- [x] **V-182** Async tasks and generators on Windows: switching stacks allocated with `VirtualAlloc`, with guard pages (L)
- [x] **V-183** Collector on Windows: heap memory from `VirtualAlloc`, thread stack bounds and saved registers for root scanning (M)
- [x] **V-184** Standard library on Windows: `vex:fs`, `vex:os` (arguments, environment, exit codes, console UTF-8), time, `vex:datetime` local offsets, and `BCryptGenRandom` for random seeds (M)
- [x] **V-185** Windows CI: every PR runs the suite and the sanitizer-free battery on `windows-latest` (S)
- [x] **V-186** SDK archives for Windows, Linux and macOS: `vex`, the standard library, runtime, docs and the C toolchain wherever its license allows (LLVM-MinGW on Windows, clang with a musl sysroot on Linux; macOS uses the Xcode Command Line Tools). The layout is relocatable, finding everything next to the `vex` binary, so the UI framework's archive can embed it as Flutter's embeds Dart. Release CI builds, signs and checksums them, and tests each archive on a clean machine; a `winget` package points at the Windows one (M)
- [x] **V-187** `vex doctor`: checks the toolchain and, for app builds, Xcode and Android Studio with its SDK and NDK, saying what is missing and how to install it; it never installs those itself (S)

### C interop, next steps

Goal: wrapping a large C library is mostly generated, not written by hand, and the native packages for the UI framework (Firebase, payments, maps) can be built on it. New syntax in these tasks is approved before it is built.

- [x] **V-188** `extern struct`: C structs passed and returned by value in extern calls, with C field layout, nested structs and fixed-size arrays (M)
- [x] **V-189** C memory: a pointer type for C-owned buffers with typed reads and writes, `Bytes` passed to C as a pointer and length without a copy, and C strings borrowed or adopted without a copy (L)
- [x] **V-190** Releasing C resources: an `extern type` can name its release function, so the collector frees unreachable handles, alongside explicit `close()` with `defer` (M)
- [x] **V-191** C enums, unions, bitfields and `#define` constants (M)
- [x] **V-192** Variadic C functions such as `printf` and `open`, using C's default argument promotions (S)
- [x] **V-193** Callbacks, next steps: struct, `Bytes` and pointer parameters, and callbacks that C calls from its own threads, queued onto the isolate that owns them (M)
- [x] **V-194** `vex bind c`: generates Vex declarations from C headers through clang's AST, filtered by name prefix, and a `bind` entry in the `[c]` section of `package.toml` that regenerates them on build (L)
- [x] **V-195** C interop guide with worked SQLite and libcurl wrappers, built and run in CI (S)

---

## Phase 3: UI core (v0.3)

Goal: declarative UI that works and can be tested on the Mac before any phone.

Tasks marked "moved to vex-ui" live in that repo's backlog now (decided 2026-12-03); V-300, V-306, V-400 and V-405 stay here. Phases 3 to 5 are built in the separate `vex-ui` repo, created once Phase 2 is complete. The framework is plain Vex code: no UI keywords in the compiler ([architecture](docs/design/architecture.md)).

- **V-200** Design doc: component interface, state model, view tree, diffing (M) (moved to vex-ui as U-101 to U-111)
- **V-201** `View` interface and `body()`, written as a Vex library on top of V-117 and V-118 (L) (moved to vex-ui as U-201)
- **V-202** Reactive state: `State<T>` whose setter schedules a re-render (V-119) (L) (moved to vex-ui as U-203)
- **V-203** C UI runtime: virtual view tree plus diff into minimal patch operations (XL) (moved to vex-ui as U-205)
- **V-204** Core widgets API: `Text`, `Button`, `Column`, `Row`, `Image`, `TextField`, `List`, `Spacer` (L) (moved to vex-ui as U-214)
- **V-205** Modifiers: `.size()`, `.color()`, `.padding()`, `.onTap {}` (M) (moved to vex-ui as U-215)
- **V-206** Layout model (flex-style) shared by both platforms (L) (moved to vex-ui as U-210)
- **V-207** Headless test backend: render the tree to text so UI can be unit-tested (M) (moved to vex-ui as U-216)

---

## Phase 4: iOS backend (v0.4)

Goal: a Vex app running on the iOS Simulator with real UIKit widgets.

- [ ] **V-300** Cross-compile the C output for `arm64-apple-ios` and the simulator (M)
- **V-301** Objective-C platform layer: map patch operations to `UILabel`, `UIButton`, `UIStackView`, … (XL) (moved to vex-ui as U-302)
- **V-302** Event path: UIKit tap → C runtime → handler → re-render (M) (moved to vex-ui as U-305)
- **V-303** `vex build --ios`: produce a `.app`, install on the simulator, launch (L) (moved to vex-ui as U-307)
- **V-304** Demo app: counter + todo list; measure app size and startup time (M) (moved to vex-ui as U-310)
- **V-305** Real device build, signing, `.ipa` (L) (moved to vex-ui as U-308)
- [ ] **V-306** `vex bind ios`: Vex declarations from Objective-C framework headers, and from Swift through generated `@objc` shims, with Swift Package Manager and CocoaPods dependencies in `package.toml`, so packages can wrap native SDKs such as Firebase (L)

---

## Phase 5: Android backend (v0.5)

Goal: the same Vex app running on Android with real Android views.

- [ ] **V-400** Cross-compile with the Android NDK into `libapp.so` (M)
- **V-401** Kotlin + JNI platform layer: patch operations to `TextView`, `Button`, `LinearLayout`, … (XL) (moved to vex-ui as U-402)
- **V-402** Event path: Android → JNI → C runtime (M) (moved to vex-ui as U-404)
- **V-403** `vex build --android`: build an APK with no Gradle setup for the user (L) (moved to vex-ui as U-406)
- **V-404** Same demo app on both platforms; compare size and startup with Flutter (M) (moved to vex-ui as U-409)
- [ ] **V-405** `vex bind android`: Vex declarations from `.jar` and `.aar` libraries through generated JNI glue, with Gradle and Maven dependencies in `package.toml` (L)

---

## Phase 6: Developer experience (v0.6)

Goal: editor support and a debugger on par with Flutter's. Tools that inspect running UI apps, such as DevTools, belong to the UI framework in the `vex-ui` repo.

### Language tools (this repo)

- [ ] **V-500** Hot reload on the simulator: reload code as a dynamic library, keep state (XL)
- [x] **V-501** Language server, `vex lsp`: errors as you type, hover, go-to-definition, find references, rename, autocomplete, signature help and quick fixes from the compiler's hints, for every editor (L)
- [x] **V-502** `vex fmt` code formatter (M)
- [x] **V-503** `vex new myapp` project template (S)
- [x] **V-505** `vex repl`: type a line, see its result (compiled behind the scenes) (M)
- [x] **V-504** Debugging: line info in the generated C (`#line`) so lldb shows `.vx` lines (M)
- [x] **V-506** Debug adapter, `vex dap`: breakpoints, stepping, call stacks and variables shown as Vex values over lldb, for any editor that speaks the Debug Adapter Protocol (L)

### Editor plugins

- [x] **V-510** VS Code extension: highlighting, snippets, the language server, formatting on save, run and debug buttons, tasks for `vex build`, `run` and `test`, and a test explorer (L)
- [x] **V-511** JetBrains plugin for IntelliJ IDEA, Android Studio, CLion and the other JetBrains IDEs: highlighting, live templates, the language server, run configurations, the debugger and a test runner (XL)
- [x] **V-512** Snippets shared by both plugins: `struct`, `enum`, `interface`, `match`, `test`, `async fn` and the like (S)
- [ ] **V-513** Device picker in both plugins: choose the Mac, a simulator, an emulator or a phone, then run and hot reload from the editor (M)
- [ ] **V-514** Publish the plugins to the VS Code Marketplace, Open VSX and the JetBrains Marketplace (S)

---

## Phase 7: App essentials (v0.7+)

- **V-600** Navigation and routing (L) (moved to vex-ui as U-601 to U-609)
- [x] **V-608** `vex:net`: TCP and UDP sockets and TLS clients and servers on the event loop, using each system's own stack (Network.framework, SChannel, OpenSSL); needed by V-601 and V-805 (L)
- [x] **V-813** TLS servers in `vex:net`: `net.listenTls` with a PEM certificate chain and key, on OpenSSL, Secure Transport and SChannel, and close waking the tasks that wait on a socket (S)
- [x] **V-601** HTTP client with async/await or tasks, on V-608 (XL)
- [x] **V-602** Local storage (key-value plus SQLite) (L)
- [ ] **V-603** Images (network and assets), fonts, theming, dark mode (L)
- [ ] **V-604** Direct native API calls from Vex (Objective-C / JNI) without bridges (XL)
- [ ] **V-605** Package website: searchable index of packages in public git repos, with docs and scores (XL)
- [x] **V-607** Package cache and public checksum log ([design](docs/design/checksum-log.md)) (L)
- **V-606** Accessibility checks (L) (moved to vex-ui as U-811)
- [x] **V-609** `vex:compress`: gzip, zlib and raw deflate, whole and in pieces; `vex:http` asks for gzip and decodes it, whole and streamed, as Go and Dart do, with an opt-out (M)
- [x] **V-610** `vex clean` empties the build cache of compiled C libraries too, with `--build` and `--packages` to choose, and the build cache trims objects no build has used for days (S)

---

## Phase 8: Graphics and animation (v0.8)

Goal: what Flutter apps do beyond standard widgets (animation, custom drawing, shaders and 3D) next to the native widgets. Drawing goes to each platform's own graphics APIs (Core Animation, Core Graphics and Metal on iOS; the Android animators, Canvas and Vulkan or OpenGL ES on Android) instead of a bundled engine, so apps stay small.

### Animation

- **V-700** Design doc: implicit and explicit animations, the frame clock, and how animations drive `State` (M) (moved to vex-ui as U-901)
- **V-701** Frame clock: `CADisplayLink` and `Choreographer` tick a `frames()` stream at the display's rate, 60 to 120 Hz (M) (moved to vex-ui as U-904)
- **V-702** Implicit animations: `.animate(duration:curve:)` on opacity, position, size, scale, rotation and colour, run by the platform's own animators (L) (moved to vex-ui as U-905)
- **V-703** Explicit animations: `AnimationController`, tweens, curves, springs, sequences and repeats, in Vex on the frame clock (L) (moved to vex-ui as U-906)
- **V-704** Transitions: animated insert and removal of views, page transitions for navigation (V-600), shared-element (hero) transitions (L) (moved to vex-ui as U-907)
- **V-705** Gesture-driven animation: drag, swipe, pinch and rotate with velocity, flings and springs (L) (moved to vex-ui as U-908)
- [ ] **V-706** Vector animations: play Lottie files natively (L)

### Custom drawing

- [ ] **V-710** `Canvas` widget, like `CustomPaint`: paths, shapes, arcs, text, images, gradients, clipping and transforms, replayed on Core Graphics and Android Canvas (XL)
- [ ] **V-711** Canvas repaints only when its inputs change; hit testing for taps on drawn shapes (M)
- [ ] **V-712** Headless canvas backend that renders to PNG, so drawings can be tested on the Mac (M)

### Shaders and effects

- [ ] **V-720** Fragment shaders: one shader language compiled to Metal and to SPIR-V or GLSL, used as canvas paints and view effects (XL)
- [ ] **V-721** View effects: blur, shadows, colour filters, blend modes and masks (M)
- [ ] **V-722** GPU canvas on Metal and Vulkan for scenes with many shapes, such as charts and 2D games (XL)

### 3D

- [ ] **V-730** 3D view: scene, camera, lights, meshes and materials on Metal and Vulkan or OpenGL ES (XL)
- [ ] **V-731** Models: load glTF with textures and skeletal animation (L)
- [ ] **V-732** 3D interaction: orbit, pan and zoom gestures, and picking objects by tap (M)

### Tools

- **V-740** Performance overlay: frame times, dropped frames and GPU time, like Flutter's (M) (moved to vex-ui as U-1010)
- [ ] **V-741** Demo gallery app: animations, canvas, shaders and 3D on both platforms, compared with Flutter for size and frame rate (M)

---

## Phase 9: Devices and IoT (v0.9)

Goal: Vex programs on single-board computers such as the Raspberry Pi, talking to sensors and networks, then a first program on a microcontroller. Builds on the C interop steps (V-188 to V-195). New syntax in these tasks is approved before it is built.

### Linux boards
- [x] **V-800** Cross builds: `vex build --target linux-arm64` and `linux-armv7` from any host, using the SDK's clang and musl (M)
- [x] **V-801** Async tasks and generators on 32-bit ARM: the stack switch for armv7, with the collector's register scan (M)
- [x] **V-802** SDK archive for Linux arm64, tested on a Raspberry Pi in CI (S)
- [x] **V-803** `vex:gpio`: digital pins, edge events as streams, and PWM through the Linux character device (M)
- [x] **V-804** I²C, SPI and serial ports in the standard library or first-party packages (M)
- [x] **V-805** MQTT client package with TLS, reconnects and a stream of messages; needs TCP sockets and TLS first (V-608) ([design](docs/design/mqtt.md)) (M)
- [x] **V-806** `vex deploy`: copy a build to a board over SSH and run it, streaming its output (S)

### Microcontrollers
- [x] **V-810** Spike: a freestanding runtime (no OS, no threads, a fixed heap set at build time) that blinks an LED and reads a sensor on an RP2040 or ESP32-C3; measures flash and RAM use and decides the next tasks ([design](docs/design/microcontrollers.md)) (L)
- [x] **V-811** Memory-mapped registers and interrupt handlers, if the spike shows the runtime fits (L)
- [x] **V-812** `vex flash` and a serial monitor for supported boards (M)
- [x] **V-814** The RP2040's ADC (with the temperature sensor and sample streams), PWM, UART console input and a ring-oscillator seed for `vex:random`, in `vex:rp2040` (M)

---

## Ideas / later
- Self-hosting: rewrite the Vex compiler in Vex
- LLVM or custom backend instead of C
- Desktop (macOS) and web targets
- Benchmark page: Vex vs Flutter vs React Native (size, startup, memory)

## Decisions log
| Date | Decision |
|---|---|
| 2026-11-24 | Compiler in Go; output C, then clang to native |
| 2026-11-24 | Static types with inference; `let` / `var`; newline ends a statement |
| 2026-11-24 | Mobile UI is the long-term focus: tree syntax + real native widgets |
| 2026-11-24 | iOS first, then Android |
| 2026-11-24 | v0.1 has no GC (memory is leaked); revisit in V-107 |
| 2026-11-24 | Developer-friendly syntax approved (see docs/SYNTAX.md): `User(name:)` constructors, methods inside structs with implicit `self`, `static fn`, named/default arguments, `=>` one-liners, `"{expr}"` interpolation, `[T]` list type, member calls like `nums.push()` |
| 2026-11-24 | Repo: github.com/vex-language/vex-lang (private) |
| 2026-11-24 | Structs are shared references; `let` fixes the name, not the fields |
| 2026-11-24 | No implicit int/float mixing; whole-number literals adapt to `float` where one is expected |
| 2026-11-24 | `==` only on `int`, `float`, `bool`, `string` for v0.1 |
| 2026-11-24 | Generated C uses GNU statement expressions (clang and gcc); arguments run left to right in source order |
| 2026-11-24 | Runtime errors exit with code 1 and print `file:line` |
| 2026-11-24 | Closures use `fn` syntax (`fn(x: int) => x * 2`); function types `fn(int) -> int`; parameter types inferred from context |
| 2026-11-24 | Closures capture by reference; captured `var`s move to the heap; each loop iteration has its own variable |
| 2026-11-24 | A trailing block is a `fn()` closure passed as the last argument |
| 2026-11-24 | Enum cases are lowercase and carry named values: `circle(radius: float)`; `.case` when the enum is known |
| 2026-11-24 | `match` works on enums, `int`, `bool` and `string`; it must be exhaustive or end with `_`; bindings are positional |
| 2026-11-24 | Enum values are immutable references; `==` only on enums whose cases carry no values |
| 2026-11-24 | Optionals: `T?`, `nil`, `if let`, `guard let ... else`, `?.` and `??`; no force unwrap |
| 2026-11-24 | Each step after an optional needs its own `?.` (`a?.b?.c`); optionals compare only with `nil` |
| 2026-11-24 | Speed is the top goal: runtime and allocator changes are benchmarked against the same program in Go |
| 2026-11-24 | Memory: tracing GC (not reference counting), so closures capturing `self` need no `weak`; stage 1 is conservative mark and sweep with size-class pages |
| 2026-11-24 | Harden before building more: every PR runs fuzzers, sanitizers and Linux/macOS CI |
| 2026-11-24 | Warnings (which still build) for habits from C-style languages: `;` at line ends, parentheses around conditions |
| 2026-11-24 | A loop over a list visits the items present when it started (like Go); removing items ends it early |
| 2026-11-25 | Integer overflow stops the program by default; `&+`, `&-`, `&*` (and `&+=`, `&-=`, `&*=`) wrap around, as in Swift (V-120) |
| 2026-11-25 | Errors: `throws` before `->`; plain `throws` uses the built-in `Error(message)`, `throws(E)` names an enum; every throwing call needs `try`; handled with `try`, `try ... catch e { }` (last line gives the value) or `try?`; errors are returned through a hidden argument, not by unwinding |
| 2026-11-25 | Two projects, like Dart and Flutter: the language in `vex-lang`, the UI framework in a separate `vex-ui` repo created once the language part is complete |
| 2026-11-25 | No UI keywords in the compiler: `component` / `state` / `view` are dropped; the framework is built on interfaces, generics, builder blocks and property setters ([architecture](docs/design/architecture.md)) |
| 2026-11-25 | Packages are public git repos with version tags, fetched directly by `vex get`; a website indexes them like pub.dev but stores no code ([packages](docs/design/packages.md)) |
| 2026-11-25 | Maps: `[K: V]` types and `["a": 1]` / `[:]` literals; `m[k]` gives an optional; loops follow insertion order; keys are int, string, bool or simple enums; values can't be optional (V-106) |
| 2026-11-25 | Generics: `<T>` type parameters on functions and structs, inferred from arguments or the expected type, or written as `f<int>(...)` touching the name; constraints `<T: Comparable & Hashable>` from built-in Equatable, Comparable and Hashable (interfaces join them in V-117); compiled by specialising each use, checked once generically (V-104) |
| 2026-11-25 | Interfaces: `interface I { fn m() }`, methods with a body are defaults; structs opt in with `struct S: I, J` and are checked there; `[I]`, `I` and `I?` hold any implementing struct, called through a per-struct method table (thunks keep each call type-exact); interfaces also work as generic constraints `<T: I>` (V-117) |
| 2026-11-25 | Imports name packages, as in Dart: `vex:name` for the standard library, `package:name` for dependencies, a relative folder for the project's own code; a folder is one module; `package.toml` maps each package name to a git URL and version, so no domain is needed ([packages](docs/design/packages.md)) |
| 2026-11-25 | The project file is `package.toml`, with `package.lock` beside it, matching `package:` imports (replaces `vex.toml`) |
| 2026-11-25 | Modules: a folder is a module; names are private unless marked `pub` and are used as `module.name`, with `as` to rename; imports belong to each file; modules may import each other; C names of other modules get a tag starting with a digit, so they can't collide |
| 2026-11-25 | `vex:math` leaves out float functions such as `sqrt` until standard library modules can call native code: Newton's method in Vex can't round the last digit correctly |
| 2026-11-25 | C interop: `extern fn` without a body, `as "c_name"` for another C name; strings cross as NUL-terminated `const char *` copies; a project's C code goes in a `[c]` section of `package.toml`. Externs are called through an assembly-label alias, so their declarations can't clash with system headers, and well-known math functions use the C compiler's built-ins |
| 2026-11-25 | `vex:fs` and `vex:os` are Vex wrappers over small C helpers in the runtime; failures throw `Error`s naming the path and the reason. Files are text for now; binary data waits for a bytes type |
| 2026-11-25 | String indexes (`indexOf`, `substring`) count characters, like `len`; `indexOf` returns `int?` rather than -1; substrings share the original text |
| 2026-11-25 | New features follow modern languages, Dart 3 first (records, patterns, collection `if`/`for`, extensions, sealed types, async), so Phase 2 gains V-133 to V-146; each still needs its syntax approved |
| 2026-11-25 | Collection `if`/`for`/`...`/`...?` in literals follow Dart, without braces; a `(`, `[` or `-` after a space in their header starts the element. Builder blocks: a trailing block for a list parameter builds the list (decided by the parameter type, no annotation); lines may be elements, `let`/`var`, `if`, `for` and `...`, and anything else is an error. `Name { }` is a call with only a trailing block. Both compile to one list filled in place (V-118, V-133) |
| 2026-11-25 | Properties follow Dart: `get name -> T` and `set name(v: T)`, with Swift's `didSet { }` after a field (`oldValue` in scope; not run on creation or inside its own block). `get`, `set` and `didSet` are contextual, not keywords. Accessors compile to plain C functions that the C compiler inlines (V-119, V-134) |
| 2026-11-25 | Concurrency will use Dart-style isolates (separate heaps, message passing), which keeps the garbage collector free of locks; planned as V-147 next to async/await (V-135) |
| 2026-11-25 | Generic enums take their type arguments from case values or the expected type, else `Result<int>.err(...)`; generic methods declare `<U>` like functions and are instantiated per receiver type; generic functions become values from the expected function type or as `first<int>`. A `>` closing type arguments that touch a name ends a line like a name does (V-125) |
| 2026-11-25 | Interfaces use the same forms as structs: `interface Store<T>`, `interface Shape: Drawable`, `enum Suit: Drawable`. `get`/`set` in an interface is met by an accessor or a stored field. An interface value is still a plain pointer: implementers carry tables for every interface they implement, including extended ones, so using a `Shape` as a `Drawable` costs nothing (V-126) |
| 2026-11-25 | C interop: sized numbers exist only in extern and export signatures and convert to `int`/`float` at the call, so Vex code keeps one int and one float. `extern type` gives typed opaque pointers. A `fn` parameter becomes a C function pointer plus a `void *` context, kept as a GC root until C calls `vex_release`. `export fn` gives C a function under its own name. `.m` sources compile with ARC (V-130) |
| 2026-11-25 | Async: `async fn` results are plain types, and a call without `await` gives a `Future<T>` (or `Future<T, E>`), as in Dart. Each task runs on its own stack, switched by a small assembly routine for arm64 and x86-64, so functions aren't rewritten into state machines and code that doesn't await stays as fast as before. The loop is built in: it runs after `main`, and `vex_poll` lets platform run loops drive it. Streams come later as their own step (V-135) |
| 2026-11-25 | Isolates: each is a thread with its own heap, collector and loop, so the runtime's state is thread-local and needs no locks. The heap's fields share one thread-local struct, so an allocation looks up thread-local storage once; on macOS that keeps the cost to about 4% in allocation-heavy code. Values are copied as messages, keeping sharing and cycles, and the compiler rejects functions, futures, handles and interface values. Channels live outside the heaps and are shared; `isolate.run` follows Dart 3's `Isolate.run`. `while let` came with it, for receive loops (V-147) |
| 2026-11-25 | Records follow Dart 3 exactly: `(int, string)`, named fields in braces as `({int x, int y})`, positional fields read as `$1`. They are C structs passed by value, typed by their shape, with equality generated per type. Simple `let`, `var` and `for` destructuring came with them; patterns in `match` stay in V-137 (V-136) |
| 2026-11-25 | Patterns follow Dart 3 with Vex's own ranges: struct patterns `Point(x: 0, :y)`, list patterns with `...rest`, `when` guards, `\|\|` alternatives, comparisons, and `if value case pattern`. Ranges use `1..=9` as in loops. Coverage is checked over nested shapes with a usefulness algorithm, which also finds unreachable arms. Matching on `float` is now allowed (V-137) |
| 2026-11-25 | Constants follow Dart: `const`, `static const`, `pub const`, usable as patterns. Int, bool and string constants are folded by the compiler, with overflow and division by zero as compile errors. Lists, maps and other values are built once before `main` on the main heap, kept as roots, and shared read-only with isolates. Const lists and maps are frozen: changes are compile errors when visible, otherwise runtime errors (a frozen list has a negative capacity, so `push` costs nothing extra). `.copy()` came with them (V-138) |
| 2026-11-25 | Enums whose cases carry no values are ordered as their cases are declared, so `<`, `<=`, `>`, `>=` work on them and they meet `Comparable`, as in Kotlin and Swift. The spec already promised this |
| 2026-11-25 | Type aliases use Dart's `typedef Name = Type`, with type parameters and constraints as in Swift, Kotlin and Dart. An alias is the same type as the one it names; an alias of a struct creates values, one of an enum reaches its cases, and one of an interface works after `:` and as a constraint. Distinct wrapper types stay with extension types (V-146) |
| 2026-11-26 | Multi-line strings follow Swift: `"""` ends its line, the closing `"""` sits on its own line and its indentation is removed from every line, and `\` at a line end joins lines. Raw strings use Dart's `r"..."` and `r"""..."""`, with no escapes or interpolation |
| 2026-11-26 | Extensions follow Swift: `extension Type { ... }`, with members used without `self.`. Structs and enums get methods, accessors, statics and constants; built-in types get methods and getters, and lists and maps take type parameters as in Dart (`extension<T: Comparable> [T]`). No fields, no replacing existing members. An extension applies in its own module and, for its `pub` members, in files that import that module |
| 2026-11-26 | Tear-offs follow Dart: a method named without a call is a function bound to its receiver, `x?.m` is nil for a nil `x`, and constructors are torn off as `Type.new`. Built-in members tear off too; async and generic methods wait until function values can be async and generic |
| 2026-11-26 | Operators follow Dart: `operator +(other: T) -> T` inside a struct, with `self` as the left operand. Structs define `+ - * / %`, unary `-`, `==`, `<`, `[]` and `[]=`; `!=` comes from `==` and the other orderings from `<`, and `==` and `<` make a struct Equatable and Comparable. Enums, interfaces and built-in types don't define operators yet |
| 2026-11-26 | GC: generational with sticky mark bits, since a conservative collector can't move objects: survivors stay marked, minor collections trace only from roots and a remembered set filled by write barriers after each pointer store, and `VEX_GC_VERIFY` checks for missed barriers under stress (part of V-112) |
| 2026-11-26 | Ints stay overflow-checked and indexes bounds-checked, as in Swift; wrapping is opt-in with `&+`. The compiler leaves out only the checks it proves can't fail, from constants, `for` ranges, loop conditions, values that only grow or shrink, and lists that keep their length (V-149) |
| 2026-11-26 | Bitwise operators use the C symbols `& \| ^ ~ << >>` and their compound assignments, as in Dart, Swift, Go and Rust, with Swift's precedence: `<<` and `>>` bind tightest, `&` like `*`, `\|` and `^` like `+`, all tighter than comparisons, so `flags & HIDDEN != 0` reads as written. Shifts outside 0–63 stop the program (V-150) |
| 2026-11-26 | Safe parsing uses `int.parse(s)` and `float.parse(s)`, which return optionals, like Dart's `tryParse` and Kotlin's `toIntOrNull`; `int(s)` still stops the program on bad input (V-152) |
| 2026-11-26 | Conditional values use `if … else …` as an expression, as in Kotlin, Rust and Swift 5.9, with `else` required. `?:` stays rejected, since `?` already marks optionals (V-153) |
| 2026-11-27 | Type tests use `x is T` and `x as? T`, as in Swift, Kotlin and Dart, with no unchecked `as`. After `is`, a `let`, parameter or pattern name has the tested type, as in Kotlin and Dart; a `var` doesn't, since it may change. A pattern binds the whole value with `t: Text`, the declaration syntax (V-154) |
| 2026-11-27 | Structs and enums opt in to `==` and hashing by listing `Equatable` or `Hashable`, as in Swift; structs stay compared by reference otherwise, and `===`/`!==` test identity, as in Swift and Kotlin. A struct with its own `==` writes a matching `fn hash() -> int`, helped by a built-in `hash(...)`. Lists, maps, optionals and records compare by value when their parts do, and an optional compares with a plain value. This replaces the v0.1 limit of `==` on primitives and simple enums (V-155) |
| 2026-11-27 | `let` and `var` outside functions, and `static let`/`static var` in structs and enums, hold state the program shares. Each is set up lazily on first use, as in Dart and Swift, so declaration order doesn't matter and unused ones cost nothing; a cycle stops the program. Each isolate has its own copy, as in Dart, which keeps isolates free of locks (V-156) |
| 2026-11-27 | Async function values have the type `async fn(T) -> R`, mirroring the declaration as Swift's `() async -> T` and Kotlin's `suspend () -> T` do, with the plain result type as for async functions. A closure is async when written `async fn` or when the context expects an async function, so trailing blocks need no marker. A plain function can stand in for an async one, and interface methods can be async (V-157) |
| 2026-11-27 | Cancellation stops a task at its next await, discarding its stack, as Kotlin does without exceptions; a task awaiting a cancelled future stops too, so no types change. Cancelling a task cancels the tasks it started, like structured concurrency without new syntax. `time.timeout(f, ms)` gives `T?`, `nil` on timeout, and cancels the late task (V-158) |
| 2026-11-27 | Platform conditionals use the enums `os.Target` and `os.Arch` rather than strings, so typos are errors and a `match` must cover every system. Branches for other systems are type-checked but generate no C, unlike Swift's `#if`, so errors show on every machine while target-only C functions still link. Per-target C code lives in `[c.macos]`-style sections that add to `[c]` (V-159) |
| 2026-11-27 | Tests are `test "name" { ... }` blocks, as in Zig and Swift Testing, in any file or in `_test.vx` files that only `vex test` reads. One `expect(cond)` built-in, like Swift's `#expect`, shows both sides of a failed comparison and lets the test go on. Each test runs in a forked process, so a crash fails only that test (V-176) |
| 2026-11-27 | Build modes are flags on `build`, `run` and `test`: `--debug` (`-O0 -g`; `build` keeps the C as `<out>.c` for a debugger) and `--sanitize=address,undefined,thread`, as Go and Rust spell them; `thread` can't be combined with `address`. `$VEX_CFLAGS` still comes last, so it overrides them (V-177) |
| 2026-11-29 | Deferred blocks run when a task is cancelled, when a stream is left early and when a `for` loop leaves a generator early, as Swift and Kotlin run `defer` and `finally` on cancellation and C# and Python finish an abandoned iterator. Cancellation now unwinds: each await checks the task and returns through its callers, instead of discarding the stack. The alternatives were to keep skipping them, as Dart's sync* and Kotlin sequences do, which leaks files and locks, or to run them when the collector frees a generator, which runs cleanup at unpredictable times. |
| 2026-11-29 | A loop over a list, and `map`, `filter` and the other list methods that take a function, visit exactly the elements the list had when they started, as Go's `range` does: pushing, inserting or removing inside the loop doesn't change what it visits, while `xs[i] = v` is seen. A list that a loop reads gets a copy of its storage before its first change in length or order. Swift copies the whole array (value semantics), which costs a copy per loop or a check on every element store; Dart and Kotlin stop with a concurrent modification error, which would break the documented pattern of pushing to a list while looping over it. Inside `sort(by:)` and `removeWhere`, any change, even to one element, stops the program at the change. |
| 2026-11-29 | A method that doesn't throw can implement an interface requirement that throws (plain or typed), as in Swift, where a non-throwing function is a subtype of a throwing one. The alternative, requiring the exact `throws` clause, forced implementations to declare errors they never raise. Generic code keeps its `try` and catch types for every instance, since it is checked once. |
| 2026-11-29 | Parser rules settled while fixing bugs. `try` reaches over comparisons, `&&`, `\|\|` and ranges as far as the operators around it allow, but not a `??` right after its first operand, so `try? parse(s) ?? 0` still defaults (Swift's try also covers the whole expression; stopping at arithmetic surprised users). Type arguments must touch the name, `Box<int>`, as in expressions, rather than allowing a space only in some places. Qualified names in patterns (`Light.red`, `C.pi`) are one clear error pointing to `red` or a `when` guard, not new pattern forms. `yield` can't name a function, as Dart reserves it in generators, since `yield(x)` reads as a yield. `--x` and `++x` are errors like `x--`, not double signs. |
| 2026-11-29 | C structs are `extern struct Name { fields }`, Vex structs whose fields have C types, converted to and from the C layout at each `extern fn` call, so methods, printing, lists and optionals work as for other structs. Fixed-size arrays are `[4 of int32]`, Swift 6.2's `InlineArray` sugar, which keeps Vex's brackets; Go's `[4]int32` and Rust's `[i32; 4]` were the alternatives. Arrays read as lists, filled like C initializers. Fields left out are zero, as Swift's imported C structs offer `init()`, and extern structs are `Equatable`, since values copied at each call would never be `===`. They take no `as` name: only the layout must match C (V-188) |
| 2026-11-29 | C enums are `extern enum`, Vex enums with `int` raw values that cross as C integers, `int32` unless named (`extern enum Level: uint8`), as Swift imports `NS_ENUM`; a value that is no case stops the program, or gives `nil` for a `Mode?` result. Unions are `extern union`, read and written field by field through the shared bytes, as Swift imports C unions, and created zeroed. Bitfields use C's own `kind: uint32 : 3`, since no Swift, Kotlin or Dart syntax exists and C programmers know it. `#define` constants are `extern const NAME: T`, read from C when the program is built, with headers listed in `[c] headers` as Kotlin/Native's `.def` files list them; declaring their values was left to `const`, which already does that (V-191) |
| 2026-11-29 | `vex fmt` keeps the line breaks of the source and only re-indents (four spaces per open bracket, one more for a continued line such as `.map { ... }`), normalises the spaces between tokens, collapses blank lines and lines up trailing comments, like gofmt rather than a line-filling pretty-printer such as `dart format`, so its output is predictable and never moves code between lines, which ends statements in Vex. Where spacing changes meaning (`f (x)` in a collection `if` head, `a<b` against type arguments, `n -1`), the source's spacing is kept. Every result is re-parsed and checked to hold the same tokens and syntax tree. |
| 2026-11-29 | Cross builds use `vex build --target <os>-<arch>` named like the SDK archives (`linux-arm64`, `macos-x64`, `windows-x64`); `--target` is the flag Rust, Zig, Deno and clang use. A Linux target links statically against a musl sysroot named by `--sysroot` or `VEX_SYSROOT_<OS>_<ARCH>`, with `-nostdlib` and the startup files, libc and compiler-rt builtins named by `vex`, so any clang works, Apple's included; the SDK doesn't bundle an arm64 sysroot, since the builtins come only with LLVM's arm64 release, and `tools/sysroot.sh` builds one from Alpine's packages instead. `linux-armv7` is rejected until the runtime has a 32-bit ARM stack switch. |
| 2026-11-29 | Variadic C functions are declared with `...` after the last parameter, `extern fn printf(format: string, ...) -> int32`, copying the C prototype being declared. Swift's `_ args: CVarArg...` and Kotlin's `vararg` name a parameter and a type that Vex code never sees, and Vex has no variadic functions of its own to match. Arguments use C's default promotions, with `int` as `long long` so `%lld` reads it everywhere; only extern functions may take `...`, and they can't be used as values (V-192) |
| 2026-11-29 | C memory uses one built-in `Pointer<T>` over sized numbers, read and written by index with `offset(n)` for arithmetic, as Swift's `UnsafeMutablePointer<T>` and Dart's `Pointer<Int32>` do, with NULL as `nil` through `Pointer<T>?`. `Pointer<T>(count:)` allocates with `calloc` for out-parameters and `free()` gives memory back. `Bytes` parameters become a pointer and a length without a copy, since the collector never moves objects. Strings go to C without a copy when a NUL already follows them; results are copied unless `borrowString()` is asked for, and adopting without a copy waits for release functions (V-190) (V-189) |
| 2026-11-29 | `vex repl` compiles each input with the earlier ones into one native program (functions, types, imports and top-level `let`/`var` at the top, statements in `main`, built with `-O0`) and runs it, hiding the output printed before a marker. The earlier lines run again, so their side effects repeat; a long-lived process that loads each line as a library was rejected because every program carries its own runtime. Declarations without starting values are only checked, a line that fails is forgotten, a later function or type replaces the earlier one, and a variable can't be declared twice. |
| 2026-11-30 | The Linux SDK ships for arm64 too, built natively on GitHub's arm64 runner and tested in clean arm64 containers. Each Linux SDK bundles the other's sysroot in `toolchain/sysroots/<target>`, copied from the other archive after both are built, so `--target linux-arm64` (or `linux-x64`) works with nothing installed, for about 3 MB on archives of about 120 MB; `--sysroot` and `VEX_SYSROOT_*` still take precedence. Building the other processor's builtins from source, or fetching its gigabyte LLVM release in each build, was rejected. CI runs the test suite on arm64 for every pull request (V-802) |
| 2026-11-30 | C resources are released by naming the C function after the type, `extern type Db as "sqlite3" release "sqlite3_close"`, like the `as` name before it and Swift's `SWIFT_SHARED_REFERENCE(retain, release)` for C types; an attribute (`@release(...)`) or a body (`{ release = ... }`) were the alternatives, but Vex has neither for extern types. Values C gives through `extern fn` results and `Pointer<Db>` out-parameters are owned: the collector queues the release when it finds one unreachable and runs it after the collection on the owning isolate's thread, as Dart's `NativeFinalizer` and Go's `runtime.SetFinalizer` do, and a built-in `close()` releases early, usually with `defer`, leaving nothing for the collector. A pointer Vex already owns comes back as the same value, so it is never released twice. Callbacks, extern struct fields and exports can't carry owned values, since C keeps those. Adopting a C string without a copy was left out: a Vex string can't hold C memory (V-190) |
| 2026-11-30 | Callbacks that C calls from its own threads are parameters written `async fn(...)`, the existing type of async function values, since each call is copied and queued onto the event loop of the isolate that passed the closure and runs there as a task, as Dart's `NativeCallable.listener` does; they return nothing, since C gets control back at once. A marker such as Swift's `@Sendable` or a `Listener<fn(...)>` wrapper type were the alternatives, but would add syntax for what async fn already says. While C holds one, the event loop keeps waiting, until C passes its context to `vex_release`, from any thread, as Dart's listener keeps its isolate alive until closed. A plain `fn` callback called from another thread stops the program with a message. Callbacks also take extern structs, extern enums and `Bytes`, which are copied, since C usually frees its buffer when the callback returns (V-193) |
| 2026-11-30 | `vex bind c <header> --prefix p -o out.vx` writes extern declarations from clang's JSON syntax tree, with macro values typed by clang through `__auto_type` probes. Functions, constants, fields and parameters keep their C names, so C documentation still applies; types become UpperCamelCase with `as "c_name"`, and enum cases drop their shared prefix and become lowerCamelCase, as Swift imports C enums. A struct is an `extern type` when C only declares it or reaches it only through pointers, and an `extern struct` otherwise. What can't be expressed is listed at the end, one comment line per name. `bind = [{ header, prefix, out }]` in `[c]` regenerates on build when a hash of the options and the project headers involved changes, stored in the file, so unchanged builds don't run clang. Alternatives: libclang through cgo (needs a C toolchain to build vex), parsing headers ourselves (macros and includes make it unreliable), converting every name to camelCase (breaks the link to C docs), a separate bind config file (more files for one line) (V-194) |
| 2026-11-30 | `vex deploy [program] user@host[:dir] [-- args]` takes the board as scp writes it, with a `[deploy]` section (`host`, `target`, `dir`) in `package.toml` for the defaults, and shells out to the system's `ssh` and `scp` rather than a built-in SSH library, so `~/.ssh/config`, agents, keys and jump hosts work unchanged; the default folder is `/tmp` and the program is removed after it runs unless `--keep`. Alternatives were `--host`/`--dir` flags, rsync, and a Go SSH client. |
| 2026-11-30 | `vex:gpio` uses the GPIO v2 character device (`/dev/gpiochipN`), not the deprecated sysfs interface, through its own copy of the uAPI structs so the encoding is tested on every system. Pins are requested with `chip.inputPin(17, bias: .pullUp, activeLow: true)` and `chip.outputPin(17, initial: false)`, or `gpio.inputPin`/`gpio.outputPin` for chip 0, as gpio-cdev and libgpiod request lines and gpiozero names pins by number; `input` is taken by the built-in that reads stdin. Values are `bool` through `read()`, `write(v)` and `toggle()`, which throw rather than hide device errors behind a property. Edges are `for await e in try pin.edges(.rising, debounceMs: 10)`, a `Stream<EdgeEvent>`, rather than callbacks (gpiozero's `when_pressed`, dart_periphery's polling), so waiting is an ordinary await; the loop polls the line's descriptor next to its timers (`vx_fd_wait`). PWM is `gpio.Pwm` over `/sys/class/pwm` with `setFrequency`, `setDuty(fraction)` and nanosecond setters. On macOS and Windows the module builds and every open throws `GPIO needs Linux`, rather than failing to compile, so board code type-checks and its error paths run on a laptop. |
| 2026-11-30 | 32-bit ARM is the target `linux-armv7` with the case `os.Arch.armv7`, the name Debian, Alpine and Docker use for hard-float ARMv7 (`arm/v7`); `arm` would leave out ARMv6 and soft-float boards, which the runtime doesn't support, and `arm32` names no ABI. The stack switch is written in ARM mode and called from either mode, programs default to ARM mode with VFPv3-D16 rather than NEON, and `int` stays 64 bits, so programs behave the same and only run slower (V-801) |
| 2026-11-30 | MQTT (V-805) will be a standard library module, `vex:mqtt`, written in Vex on a new `vex:net` with TCP and TLS from each system's own stack (Network.framework, SChannel, OpenSSL libssl), since the package registry comes later and there are no sockets yet; received messages come as a `Stream<mqtt.Message>` struct with `topic` and `payload: Bytes` rather than a tuple ([design](docs/design/mqtt.md)). Alternatives were a first-party package and a C library such as Paho. |
| 2026-12-01 | I²C, SPI and serial ports are three standard modules, `vex:i2c`, `vex:spi` and `vex:serial`, rather than one `vex:hardware` with submodules, as Python (smbus2, spidev, pyserial), Rust and dart_periphery keep them apart and a program usually needs one. Devices open through static functions that throw (`i2c.Bus.open(1)`, `bus.device(0x50)`, `spi.Device.open(bus: 0, chipSelect: 0, mode: 0)`, `serial.Port.open(path, baud: 9600)`), since constructors can't. I²C has plain transfers (`write`, `read`, `writeRead`, through `I2C_RDWR`) and register functions over SMBus (`readRegister`, `writeRegister16`, `readRegisters`), which every adapter supports. Serial reads and writes are async (`await port.read()`, `readLine()`, `incoming()`, a `Stream<Bytes>`) on the loop's descriptor wait, as Dart's sockets are, rather than blocking with a timeout as pyserial does. `serial.openPseudoTerminal()` gives tests and emulators a port pair. Serial works on macOS through termios; on Windows it throws, and so do I²C and SPI off Linux. |
| 2026-12-01 | The JetBrains plugin (V-511) is a Kotlin plugin built with the IntelliJ Platform Gradle Plugin 2.x, for every IDE from 2025.2 (build 252) on with no upper bound, built, tested and verified against IntelliJ IDEA Community 2025.2.6. The language server and the debugger go through Red Hat's LSP4IJ plugin, which the IDE installs with it. The platform's own LSP API is missing from Android Studio and IntelliJ IDEA Community, and the platform has no debug adapter client, so it would have left out the free IDEs and the debugger. A 2025.3 baseline would have shut out Android Studio releases still on 2025.2, and an older one would have needed an older LSP4IJ. LSP4IJ's debug adapter API is marked experimental, so a new LSP4IJ may need a change. |
| 2026-12-01 | The JetBrains plugin highlights `.vx` files through the platform's bundled TextMate plugin, with the VS Code extension's grammar and language configuration copied into the plugin when it is built. Its live templates are generated at build time from `editors/snippets/vex.json`: `${1:name}` becomes the variable `$NAME1$` with the default `"name"`, `$0` becomes `$END$`, and tabs become four spaces. A hand-written lexer and a copied template file would each have been a second copy to keep in step with VS Code; finer highlighting comes from the language server's semantic tokens through LSP4IJ. |
| 2026-12-01 | The JetBrains plugin has two run configuration types. Vex runs `vex run` or `vex test` on a file or project folder, and turns the `✓ name` and `✗ name` lines of `vex test` into the IDE's test runner tree, with links to each test block and to `file.vx:line` locations. Vex Debug starts `vex dap` through LSP4IJ, with the launch arguments VS Code sends. The editor's context menu offers all three for a `.vx` file. One type that both runs and debugs would have run programs through the debug adapter, losing the test runner. |
| 2026-12-01 | `vex:net` is async functions over sockets that never block, woken by the runtime's descriptor wait (`poll`, and `WSAPoll` on Windows, found in `ws2_32.dll` at run time so other programs don't link it): `net.connect(host, port, timeoutMs:)` and `net.connectTls(...)` give a `Socket` with `read(max)`, `readExactly`, `readLine`, `incoming()`, `write` and `close()`, as Dart's `Socket.connect` and Swift NIO do; `net.listen` gives a `Listener` whose `connections()` stream is read with `for await`; `net.bind` gives a `UdpSocket` with `send(data, to:)` and `receive()`. Failures are a `NetError` enum, so callers can `match` refused, timeout, DNS, TLS and certificate errors, as Swift's `URLError` codes. Timeouts reuse `time.timeout`. Host names resolve on a thread that wakes the loop through a pipe (a loopback UDP socket on Windows). TLS uses each system's stack and trust store: OpenSSL's libssl on Linux (static in the SDK), Secure Transport on Apple systems, since Network.framework owns its own sockets and threads, and SChannel on Windows; certificate checks can be turned off with `verifyCertificate: false` for tests, named so that it reads as what it gives up. TLS servers are left for later (V-608) |
| 2026-12-01 | TLS servers are `net.listenTls(host, port, certificateFile:, keyFile:, backlog:)`, a function of its own beside `net.listen`, as `connectTls` sits beside `connect` and Go has `tls.Listen` beside `net.Listen`; it gives the same `Listener`, so serving code doesn't change. The certificate chain and key are PEM file paths, as Node's `key`/`cert`, nginx and Caddy take them; `keyFile` defaults to the certificate file for one PEM holding both. Rejected: a `tls:` option on `listen` (an options struct for two strings), and a `TlsContext` object as in Dart's `SecurityContext` (more to learn for the common case). An accepted socket shakes hands on its first read or write, as Go's `tls.Conn` does, so one slow client can't stall `accept`. Keys load without the keychain or certificate store: Secure Transport pairs the certificate with a `SecKeyCreateWithData` key, and SChannel imports the key into a CNG container of its own, deleted when the listener goes, since SChannel can't use a key held only in memory. Client certificates are left for later (V-813) |
| 2026-12-01 | `vex:mqtt` is written in Vex on `vex:net`: `mqtt.Client(host:, port:, tls:, clientId:, username:, password:, keepAlive:, cleanSession:, will:, ...)` set up with named arguments, then `connect()`, `publish(topic, payload, qos:, retain:)`, `subscribe(filter, qos:)` (giving the granted QoS), `unsubscribe` and `disconnect()`, as Swift's CocoaMQTT and Dart's `mqtt_client` name them. QoS is a plain `int` 0 to 2, since brokers and documentation speak of it as a number. Received messages are a `Stream<mqtt.Message>` from `client.messages`, acknowledged once the reader takes them, and connection changes a `Stream<mqtt.Status>`; failures are an `MqttError` enum (`refused(code:)`, `rejected(filter:)`, `protocol`, `invalid`, `network(error: NetError)`, `timeout`, `connectionLost`, `closed`), named like `NetError` because `Error` is the built-in type and `net` can't be a case beside the module. QoS 2 is in after all, since the task asks for it and it costs one more state per message. Reconnects use backoff from 1 to 60 seconds with jitter, subscribe again when the broker kept no session and resend unacknowledged publishes with the DUP flag; `publish` waits during an outage. `mqtt.Packet` is public, with `encode()` and `Packet.decode(bytes)`, for bridges, test brokers and the codec's own tests. MQTT 5 comes later. Alternatives were a `QoS` enum, callbacks such as `onMessage`, and keeping the codec private (V-805) |
| 2026-12-01 | `vex:http` (V-601) is an HTTP/1.1 client written in Vex on `vex:net`, named after Dart's `http` package: `http.get(url, headers:)`, `http.post(url, body:, bytes:, headers:)` (and `head`, `put`, `patch`, `delete`) send one request with a fresh client, and `http.Client(timeoutMs:, followRedirects:, maxRedirects:, headers:, caFile:, verifyCertificate:)` keeps up to 4 idle connections per host and has `send(Request)` for a whole `Response` and `stream(Request)` for a `StreamedResponse` whose `body` is a `Stream<Bytes>`. Non-2xx statuses are responses, not errors, as in Dart and Go; failures are an `HttpError` enum wrapping `NetError` (`network(error:)`), like `MqttError`. A text body is `body:` and binary is `bytes:`, since Vex has no overloads or union types; Dart's single `Object body` was the alternative. `Response.headers` is a `Headers` type matched ignoring case, with `h[name]` joining repeats as Dart does and `all(name)` for `Set-Cookie`. Redirects follow the fetch rules (303 and POST on 301/302 become GET; 307/308 keep the method) and drop `Authorization` and `Cookie` across origins, as Go does. Kept connections are probed with a zero-time read before reuse, and only idempotent methods are retried on a fresh one, as in Go. Stream functions can't throw, so a failed streamed body ends early with the cause in `error` and `read()` throws it. Gzip bodies were left out at first, with no decompressor in the standard library; V-609 added them. HTTP/2, cookies, proxies and streamed request bodies are left for later |
| 2026-12-01 | `vex:sqlite` builds in SQLite instead of linking the system's libsqlite3, so it works the same everywhere with nothing to install (Windows ships no SQLite, and Linux targets are static musl programs). The official amalgamation (3.54.1, public domain) is kept in the standard library gzip-compressed, which makes the vex binary 2.4 MB larger rather than 9.5 MB and keeps vendored code out of diffs. Compiling it takes seconds, so the C compiler gains a cached library: the first build for a compiler and target unpacks it and compiles it at `-O2` into `<user cache>/vex/build/sqlite-<hash>.o`, keyed by its sources, flags, compiler and target, and later builds only link it; it never gets the program's sanitizers or debug flags, so debug builds stay fast. It is compiled with `SQLITE_API=static`, so its functions stay private to the glue in the same file and never clash with another SQLite a project links (as `examples/c/sqlite` does); the glue takes `int64_t`, so no extern constants or headers are needed. Built with FTS5, the math functions, foreign keys on by default (as GRDB does), no double-quoted strings and no loadable extensions, so nothing needs `-ldl`. Linking the system library (smaller, but missing on Windows and needing a sysroot copy for each Linux target) and compiling the amalgamation with every build (seconds each time) were the alternatives |
| 2026-12-01 | `vex:sqlite`'s API follows GRDB and sqflite: `Database.open(path, readOnly:, busyTimeoutMs: 5000)` and `Database.inMemory()`, `execute(sql, params)` (several statements when there are no parameters), `query`/`queryOne` for `Row`s, `fetchAll<T>`/`fetchOne<T>` decoding rows into Codable types, and `prepare` for a `Statement` with `bind`, `bindNamed`, `step`, `run`, `query`, `reset` and `close`. Parameters are a `Value` enum of SQLite's storage classes written `.text("pen")` and `.integer(3)`, since Vex has neither overloads nor union types. Row getters are `getInt`, `getFloat`, `getBool`, `getString` and `getBytes`, as Android's `Cursor` and JDBC name them, since `int` and `string` can't name methods; they give `nil` for `NULL`, a missing column or another type. Decoding goes through JSON, reading integers in `BOOLEAN` columns as bools and text in `JSON` columns as nested values. `db.transaction { }` takes a block that throws `SqliteError`, keeping errors typed; it begins `IMMEDIATE`, nests as savepoints, and a block rolls back for its own reasons with `.aborted(reason:)`. A generic rethrowing block, as in Swift, was the alternative, but Vex can't infer the type of a block that returns nothing and has no rethrows. Calls are synchronous: SQLite is fast for app queries, a synchronous block can't let other tasks into a transaction, and long work goes to an isolate, which opens its own connection since handles can't cross isolates |
| 2026-12-01 | `vex:storage` is a key-value store on `vex:sqlite`, one `entries` table per store in WAL mode with `synchronous = FULL`, so each write is atomic and durable and other isolates and programs can share a store with SQLite's locking. A JSON file rewritten to a temporary file and renamed was the alternative: simpler, but every write rewrites the whole file, and fsync and rename semantics differ on each system. Methods follow Dart's `shared_preferences`, since Vex has no overloads: `getString`/`setString`, `getInt`, `getFloat`, `getBool`, `getBytes`, `getValue<T>`/`setValue` for Codable values (strings, numbers and bools kept natively, so typed and generic calls read each other's values), `contains`, `remove`, `keys`, `clear` and `transaction`; reads give `nil` for a missing key or another type. `Storage.open(name, directory:)` puts `<name>.db` in the platform's app-data folder named after the package (or the single file), passed to the program as `VX_APP_NAME`, with `VEX_DATA_DIR` overriding it for tests; names are letters, digits, `.`, `_` and `-` without Windows device names. Every call throws `StorageError` rather than hiding disk failures as `UserDefaults` does; `try s.getString(k) ?? default` keeps reads short |
| 2026-12-01 | The package cache (V-607) moves from `~/.vex/pkg` to `vex/pkg` in the system's cache folder (`os.UserCacheDir`), as Go's build cache does, with `VEX_CACHE` still overriding it; packages are stored once per repository and version, read-only (files 0444, folders 0555), read from git's objects rather than a checkout so line-ending settings can't change them, and downloaded under an OS file lock with an atomic rename and a `.info` file written last, so parallel builds share it. It is cleared with `vex clean --cache`, named after `go clean -modcache` and `cargo clean`, which keeps the checksum logs' verified tree heads. The hash stays V-121's `sha256:` list, Go's `dirhash` in hex, leaving modes out so it is the same on every system. Alternatives were keeping `~/.vex/pkg` (a cache the system can't purge, but outside every platform's convention) and a `vex cache clean` command group |
| 2026-12-01 | The checksum log (V-607) follows Go's checksum database: one `<repository>[//folder] <version> <hash>` record per version in an RFC 6962 Merkle tree, Ed25519 tree heads in the signed note format, and a client that checks inclusion proofs and consistency with the newest tree head it verified, kept in `$VEX_CACHE/.sumdb`. Only `vex get` asks, for versions new to `package.lock`; builds trust the lock file and stay offline. The server answers inclusion and consistency proofs by request rather than serving Go's tiles, which keeps the reference server small; tiles can be added later without changing records or keys. `VEX_SUMDB`, `VEX_PRIVATE` and `VEX_NOSUMCHECK` mirror `GOSUMDB`, `GOPRIVATE` and `GONOSUMDB`. No public log is deployed yet, so the built-in default is empty and the check is off; `sum.vexlang.org` is the planned name ([checksum log](docs/design/checksum-log.md)). Alternatives were a package mirror storing code, author signatures (Sigstore), and trusting the first download |
| 2026-12-01 | Microcontroller builds are `vex build --target rp2040 --heap 64k`: the board is the target's name, as in TinyGo's `-target=pico`, since a microcontroller program is built for a board rather than a system, and the heap is a build flag with a `k` or `m` suffix, since its size is fixed when the program is linked. The program is an ELF file (`app.elf`); `vex build` prints its flash and RAM. `os.target` and `os.arch` gain `none` and `armv6m`, which only microcontroller builds declare, so existing `match` statements stay exhaustive. Until V-811, board functions are reached through externs to the board's C (`vx_board_gpio_write`, `vx_board_temperature`). `--target mps2-an385`, the Cortex-M board QEMU emulates, builds the same runtime for tests. Rejected: `--target none-armv6m` with a separate `--board` flag (two flags for one choice), and a heap size in `package.toml` only (a single-file program needs it too) |
| 2026-12-01 | The microcontroller spike (V-810) decides go for V-811 and V-812: the whole runtime, with async tasks, generators and the generational collector, runs on the RP2040's Cortex-M0+ in 19 to 45 KB of flash and a heap of 16 to 64 KB fixed at build time, with collections of about 0.5 ms, checked in QEMU and in Renode's RP2040 models. Features that need an operating system fail to build with a message naming them. V-811 adds registers and interrupt handlers that wake the event loop rather than run Vex code that allocates; V-812 writes UF2 files for the BOOTSEL drive and adds a monitor for the UART console over a USB-to-serial adapter, leaving a USB console and probe flashing for later ([design](docs/design/microcontrollers.md)) |
| 2026-12-01 | Microcontroller registers and interrupts (V-811) are two standard modules, `vex:mmio` and `vex:rp2040`, that only microcontroller builds take (other targets stop naming them, though `vex check` works anywhere). A register is `mmio.Register(address: 0xd000_0010)`, a zero-cost extension type with `read()`, `write(v)`, `setBits`, `clearBits`, `toggleBits`, `hasBits`, `readField(shift:, width:)`, `writeField` and `offset(bytes)`, compiled to one volatile load or store, after TinyGo's `volatile.Register32` and Embedded Swift MMIO's `read`/`write`; the RP2040's single-store aliases are `atomicSetBits`, `atomicClearBits` and `atomicToggleBits`, an extension `vex:rp2040` adds, after the Pico SDK's `hw_set_bits`. An interrupt is `mmio.Interrupt(number: 13)` with `enable`, `disable`, `isEnabled`, `clear` and `await irq.wait()`: the handler is C that acknowledges, records and wakes the event loop, and the awaiting task runs as any other, as Embassy does in Rust, so nothing allocates in an interrupt; an interrupt the board doesn't acknowledge stays masked until the next wait. `vex:rp2040` has `outputPin`/`inputPin(n, pull:)` named as in `vex:gpio`, `pin.waitForEdge(.falling, debounceMs:)` and `pin.edges(...)` as a stream, and `Alarm(number: 1).sleep(micros:)`. Rejected: interrupt handlers as Vex closures (TinyGo's `interrupt.New(irq, fn)`, MicroPython's `pin.irq(handler=)`), which would run Vex code where it can't allocate; generated typed register structs (svd2rust, Swift MMIO macros), which need an SVD code generator and can come later on `Register`; and free functions `read32(address)`/`write32` (the design note's first idea), which repeat the address at every use |
| 2026-12-01 | Flashing a microcontroller is `vex flash [file or folder]`, which builds a UF2 file and copies it to the board's BOOTSEL drive (`RPI-RP2`, found by its `INFO_UF2.TXT` on macOS, Linux and Windows, or named with `--drive`), then waits for the drive to go; `vex build --target rp2040 -o app.uf2` writes the UF2 file, chosen by the output's extension as TinyGo's `-o app.uf2` does, while other names still give `app.elf`. Rejected: always writing both files (a second file most builds don't need), a `--format uf2` flag (two ways to name one output), and a `vex deploy` mode for boards (deploy means ssh, and a board takes a file, not a command). |
| 2026-12-01 | The serial console is `vex monitor [--port path] [--baud 115200]`, named after ESP-IDF's `idf.py monitor` and PlatformIO's `pio device monitor`, written in Go in the toolchain, since `vex:serial` is a module programs import rather than code the toolchain can run. It uses the only USB serial port plugged in when `--port` isn't given and asks for one when there are several; keys go out as typed with Enter as `\n`, and Ctrl-C or Ctrl-] quits, as in picocom and `idf.py monitor`. `vex flash --monitor` opens the port before copying, so the program's first lines aren't lost. Rejected: `vex serial` (sounds like the module), sending Enter as `\r` or `\r\n` (Vex programs read lines ending in `\n`), and leaving Ctrl-C to the shell (the board's program never sees it, and the monitor needs a key to quit on Windows too). |
| 2026-12-01 | `vex:compress` (V-609) builds zlib 1.3.2 into the program from source kept in the standard library, compiled once per compiler and target into the build cache as SQLite is, so it is the same on macOS, Linux, Windows and every cross target with nothing to install. zlib's license asks nothing of binaries, which keeps the runtime exception's promise that programs need no notices; miniz (MIT) would have, and an inflater written in Vex would be slower and new code facing untrusted input. Its files are one translation unit with the API made `static` and zlib's internal names renamed, so a program can still link the system's zlib. The API follows Dart's `gzip.encode`/`decode` and Go's readers: `compress.encode(data, format: .gzip, level: 6)` and `compress.decode(data, format:)` for buffers, and `Encoder` and `Decoder` with `add(piece)` and `finish()` for streams, with a `Format` enum (`gzip`, `zlib`, `deflate`) rather than a function per format. Gzip framing is the glue's own, so joined members decode as one stream and the header checksum is checked; anything else after a stream is `CompressError.corrupt`. `vex:http` sends `Accept-Encoding: gzip` and decodes gzip bodies as Go's transport does: only when it asked, not for HEAD or `Range` requests or when the request sets `Accept-Encoding`, dropping `Content-Encoding` and `Content-Length` and setting `decompressed`; `Client(decompress: false)` turns it off, named after what it does rather than Go's `DisableCompression`. A damaged body is `HttpError.decompression(error:)`. Only gzip is asked for, since `deflate` is sent both raw and wrapped in practice |
| 2026-12-01 | `vex clean` (V-610) empties both caches, and `--build` or `--packages` picks one, named after what each holds; `--cache`, V-607's flag, still means the packages, now that "cache" alone no longer says which. Go's `-cache`/`-modcache` names were the alternative, but there `-cache` is the build cache, the opposite of V-607's meaning. The build cache moves under `VEX_BUILD_CACHE` when set, as `GOCACHE` does, which tests use. It trims itself as Go's build cache does: a build that uses an object brings its time up to date when it is more than an hour old, and at most once a day, the first build removes objects unused for five days and temporary files older than one, which covers objects of an older compiler, a replaced library version and targets no longer built for. Keeping only the current compiler's objects was the alternative, but two installed toolchains, or a native and a cross build, would then keep compiling over each other |
| 2026-12-01 | The RP2040's peripherals (V-814) extend `vex:rp2040` in the style of its pins: `rp2040.analogPin(26)` gives an `AnalogPin` (channel 0 to 4, 4 being the temperature sensor) with `read()` (0 to 4095), `voltage()` and `samples(perSecond:)`, a `Stream<int>` paced by the ADC's clock that the FIFO interrupt wakes, plus `rp2040.temperature()`; `read()` stays synchronous, since a conversion takes 2 µs and an `await` would cost more than it saves, as the Pico SDK's `adc_read` polls. `rp2040.pwmPin(25, frequency:, duty:)` gives a `PwmPin` with `setFrequency(hz)`, `setDuty(fraction)`, `frequency()`, `duty()`, `enable()`, `disable()`, `slice()` and `channel()`, named as `vex:gpio`'s `Pwm` (`setFrequency`, `setDuty` with a 0.0 to 1.0 fraction) and choosing the divider and wrap itself. Console input is `rp2040.Uart(number: 0)` with `await readByte()`, `read(max:)` (`Bytes`), `readLine(echo: true)` and `lines()`, named as `vex:serial`'s `Port`, an extension type numbered as `Alarm` is; its interrupt moves bytes to a 256-byte buffer so typing isn't lost while no task reads, and `readLine` echoes and handles backspace by default, since `vex monitor` doesn't echo locally. `vex:random` seeds from the ring oscillator's random bit through the board (`vx_board_random_seed`). Rejected: `rp2040.adcRead(channel)` and `pwmSet(slice, ...)` free functions (the Pico SDK's style, repeating the channel at each call), PWM by slice and channel rather than pin (the pin is what a user wires), a `Console` singleton or module-level `readLine()` (UART1 would need another name later), and making `input()` work on the board (it would block every task) |
| 2026-12-03 | Decompression takes an optional size limit: `compress.decode(data, format:, maxBytes:)`, `compress.Decoder(format:, maxBytes:)` and `http.Client(maxDecompressedBytes:)`, throwing the new `CompressError.tooLarge(limit:)` (inside `HttpError.decompression` for HTTP) once the output would pass it. `maxBytes` is named like `maxRedirects` in `vex:http` and Go's `http.MaxBytesReader`; `limit:` and `maxSize:` were the alternatives, and the client's name says what it limits next to `decompress:`. The default stays unlimited, as Go's `gzip.Reader` and Dart's `HttpClient` are, and the docs say so. zlib's sources are now kept as one `.gz` per file, as SQLite's amalgamation is, unpacked only when the build cache misses, which takes about 660 KiB off the `vex` binary; `tools/zlib.sh` rebuilds them from the release `VERSION` names after checking its SHA-256, so a clean `git status` after it shows they match upstream. One tarball was the alternative, but per-file gzip needs no tar tooling and `gzip -dc` diffs any one file |
| 2026-12-03 | The UI framework's tasks move to the `vex-ui` backlog: V-200 to V-207, V-301 to V-305, V-401 to V-404, navigation (V-600), accessibility checks (V-606), animation (V-700 to V-705) and the performance overlay (V-740). The language keeps what the framework builds on: iOS and Android cross-compilation (V-300, V-400), the Objective-C, Swift and Java bindings (V-306, V-405), direct native calls (V-604), hot reload (V-500), the device picker (V-513) and graphics (V-710 to V-732). The compiler stays free of UI keywords, and gaps the framework finds are filed here |
| 2026-12-03 | C's `char **` and `int` callbacks. Extern functions take `[string]` as a NULL-terminated `const char **` made for the call, which serves both `argv`-style and counted arrays, as Swift passes `[String]` to `UnsafePointer<UnsafePointer<CChar>?>` parameters; a separate counted form was left out, since the count is one more argument. `Pointer<T>` nests (`Pointer<Pointer<uint8>>` is `char **`, elements read as `Pointer<uint8>?`), as Dart's `Pointer<Pointer<Utf8>>` does. Callback types in extern signatures take sized numbers, `fn(int32) -> int32`, converting at the call so the closure still takes `int`; widening glue in C was the alternative. `vex bind c` binds `char **` parameters as `[string]` when they look like arrays (`char *const *`, a count beside them, or a list name) and otherwise as string out-parameters, returned by a `pub fn` wrapper with the C name in a record such as `(int, {string? errmsg})` around a private `extern fn c_name`; an `inout`-style parameter or returning a `Pointer` were the alternatives, but Vex has no `inout` and a raw pointer is what bind exists to hide. `--release char=fn` frees handed-over strings, reusing the release table, and `--async fn[.param]` marks callbacks C calls from its own threads, since headers can't say so |
| 2026-12-03 | Methods an interface extension adds can have their own type parameters, `fn onChange<T: Equatable>(of: T, action: fn(T)) -> View`, as Swift's protocol extensions allow: each set of type arguments gets its own copy taking the interface value, so calls on interface values need no table slot. A tear-off takes its type arguments from the expected function type. An interface can also give a default for a member an interface it extends requires (`interface Leaf: View { fn body() -> View => self }`), as Swift protocol extensions and Kotlin interfaces do; the most specific default wins, and two unrelated ones must be resolved by the type. The alternative, keeping one declaration per name across an interface family, would force every leaf view to repeat `body()` (V-196) |
| 2026-11-28 | The SDK bundles LLVM-MinGW (UCRT) on Windows, and on Linux clang 23 with a musl sysroot and a static OpenSSL 3.5 libcrypto, so programs are static and `vex:crypto` needs no `libssl-dev`; macOS bundles no toolchain and uses the Xcode Command Line Tools. `vex` looks for `$CC`, then the toolchain next to its own binary, then the PATH. |
| 2026-11-28 | Empty heap pages go back to the system only after a major collection, keeping the most pages needed since the previous one (`madvise` on macOS and Linux, `MEM_DECOMMIT` on Windows); objects of 1 MB or more get their own mapping. |
| 2026-11-28 | The collector scans heap objects, globals and runtime roots precisely from per-type layouts emitted by the compiler, kept once per page by grouping pages by size class and layout, but scans thread stacks conservatively: a shadow stack cost 13 to 27% for no gain in a collector that never moves objects. |
| 2026-11-28 | Windows CI uses a pinned LLVM-MinGW release zip checked by SHA-256 and cached by release name, rather than winget, which runner images don't reliably provide and which can't be pinned to a checksum. |
| 2026-11-28 | On Windows `vex:crypto` takes SHA-2, HMAC, PBKDF2, HKDF, AES-GCM, P-256 and random bytes from CNG, which ships with the system, so nothing extra is installed. |
| 2026-11-28 | Windows programs work in UTF-8 throughout (the CRT's UTF-8 locale, wide Win32 calls for arguments, environment and folders, a UTF-8 console and binary stdout), and golden tests may add a per-system `NAME.windows.out`. |
| 2026-11-28 | On Windows the runtime uses Win32 threads, SRW locks and condition variables rather than winpthreads, so built `.exe` files need no extra DLL; task switching keeps our own x64 assembly, swapping the thread block's stack fields instead of using Fibers, so one design serves every system. |
| 2026-11-28 | `vex doctor` follows `flutter doctor`: it fails only when Vex can't build programs, reports git, Xcode and Android problems as warnings with a fix line, and never installs anything. |
| 2026-11-28 | `vex:crypto` keys are extension types that never print their secrets; `seal` is XChaCha20-Poly1305 with a random nonce, and AES-GCM, PBKDF2 and P-256 exist for interop. On Apple systems AES-GCM and HKDF come from CryptoKit through a small Swift file, since CommonCrypto has no public GCM. |
| 2026-11-28 | Stack traces are a build option: on for `vex run`, `vex test`, `--debug` and `--traces`, off for plain `vex build`, which keeps release speed. |
| 2026-11-28 | Strings stay UTF-8 bytes; `count` is code points, `graphemeCount` and `graphemes` follow Unicode 15.0 extended grapheme clusters, and case mapping and normalization use generated Unicode tables. |
| 2026-11-28 | The benchmark suite compares Vex with Go on the same programs, each task run alone with `GOMAXPROCS(1)` on the Go side, and `bench/run.sh --json` feeds the website. |
| 2026-11-28 | Doc comments are `///` above declarations, as in Dart and Swift, with `[Name]` links; `vex doc` writes HTML or Markdown for `pub` declarations only. |
| 2026-11-28 | Packages are git repositories pinned by tag in `package.toml`, resolved by minimal version selection as in Go (the oldest version that satisfies every requirement), locked in `package.lock` and imported as `package:name/path`. |
| 2026-11-28 | Windows uses clang from LLVM-MinGW with no Visual Studio, and every PR runs on `windows-latest`. Like Flutter, the SDK archive bundles everything its licenses allow and leaves Xcode and Android Studio to the user. `vex:crypto` wraps only audited code (Monocypher) or each system's own provider for AES and P-256, with a `seal`/`open` API that picks nonces itself, and is tested with Wycheproof vectors. |
| 2026-11-28 | Random uses `nextInt(range)` style names; regex uses `regex.compile(p) throws` with its own UTF-8 engine instead of POSIX, which differs between systems; `DateTime` stores microseconds as in Dart. |
| 2026-11-28 | `Bytes` is a shared, mutable byte buffer like a list, compared and hashed by contents; strings convert with `toBytes()` and `decodeUtf8()`, and JSON holds it as base64. |
| 2026-11-28 | Extension types follow Dart 3, `extension type UserId(value: int)`, and compile to the wrapped value itself: no implicit conversion either way, only their own members, and only derived Equatable, Hashable, Comparable and Codable. |
| 2026-11-28 | `Set<T>` follows Swift: a list literal becomes a set where a set is expected, `insert` and `remove` return whether the set changed, and sets print like lists in insertion order. |
| 2026-11-28 | Null-aware elements follow Dart: `[a, ?b]` and `[?k: v]` leave out nil, and `xs?[i]` indexes an optional; `?[` is written without a space. |
| 2026-11-28 | Format specs follow Python and Rust, `[[fill]align][+][#][0][width][,][.precision][type]` after a top-level `:` in the braces, checked when compiling and compiled to direct calls. |
| 2026-11-28 | Enum raw values follow Swift: `enum Color: int { red = 1 }`, `Color(rawValue:)` giving `Color?`, `.rawValue`, `.name` and `allCases`; enums with data get `==` the struct way, by listing `Equatable`. |
| 2026-11-28 | `sealed` is a contextual modifier on `interface`: only types in the same module may implement it, and a match over it is exhaustive without `_` when every non-generic implementing struct and enum is covered. |
| 2026-11-28 | Values are shown by writing into one growing buffer, so nested values print in linear time; user `toString` results are appended to it. |
| 2026-11-28 | A `[B]` used as `[A]` is copied with each element converted when every B converts implicitly to A (map values too, keys identical); `cast<T>()` does the same, and downcasts use `as?` per element. |
| 2026-11-28 | A `pub` declaration that names a private type of its own module is an error, as in Swift and Kotlin; an unused import is only a warning. |
| 2026-11-28 | Map `update(key) { old in new }` returns the new value as `V?` and never adds a key; `getOrPut` is the way to insert a default. |
| 2026-11-28 | Strings keep `len` for their length; `count(text)` counts occurrences, and `s.count` without a call is an error that points to `.len`, since Swift developers expect `count` to be the length. |
| 2026-11-28 | Editor support follows Flutter's: a language server and a debug adapter in `vex`, used by a VS Code extension and a JetBrains plugin (IntelliJ IDEA, Android Studio and the rest). DevTools for running apps is part of the UI framework and is planned in `vex-ui`, not here. |
| 2026-11-27 | Graphics get their own phase, after the app essentials: animation, a `Canvas` like Flutter's `CustomPaint`, shaders and 3D. They use each platform's graphics APIs rather than a bundled engine like Skia or Impeller, keeping native widgets and small binaries; one shader language compiles to Metal and SPIR-V. |
| 2026-11-27 | Iteration follows Swift and Kotlin: `Iterable<T>` gives a fresh `Iterator<T>` whose `next()` returns `T?`, so a value can be looped many times. Generators are plain functions returning `Iterable<T>` that use `yield`, as in Python and C#, matching `async fn ... -> Stream<T>` without a `sync*` marker. They run as coroutines on task stacks; a paused generator isn't a root, so the collector frees one that is abandoned. `map`, `filter`, `take`, `skip` and `enumerated` are lazy, Kotlin-sequence style, and are written in Vex as an extension of the generic interface in a core module every file sees. Optionals can't be elements, since Vex flattens `T??`. |
| 2026-11-27 | Ranges are values of a built-in `Range` type of ints, as in Kotlin; `step(n)` and `reversed()` are methods rather than keywords or a `stride` function. `..` binds as in Swift, looser than arithmetic and tighter than comparisons. Slicing (`xs[1..3]`, `s[1..3]`) copies, with Swift's open ends `xs[2..]` and `xs[..2]` allowed only inside `[ ]`; views that share storage were left out as a source of surprises. A struct called Range hides the built-in one. |
| 2026-11-27 | JSON follows Swift's `Codable`: listing it makes the compiler write the conversion from the fields, so there is no generated code to keep in step, and only types that opt in can be written out. `vex:json` gives `encode` and `decode<T>`, which throws a `JsonError` naming the path, and `parse` gives a `Json` enum for JSON of unknown shape. Enum cases with values use Swift's one-key object form. A type that writes `encode` and `static fn decode` replaces the generated pair. |
| 2026-11-27 | Interfaces take Swift's `static fn` requirements and `Self`, called as `T.parse(...)` in generic code; such interfaces, and ones with generic methods, are constraints only, since interface values dispatch through a table. `extension Shape { }` adds methods to every implementing type, which can't replace them (V-167) |
| 2026-11-27 | Fields use `let` for set-once, as in Swift and Kotlin; plain fields stay changeable so existing code keeps working, and a default lets the type be left out. `pub private(set)` (Swift) limits assignment to the struct's methods. A Kotlin-style `init { }` block checks and finishes creation without replacing the memberwise constructor, and every struct gets Kotlin's `copy(field:)` (V-161) |
| 2026-11-27 | `defer { }` runs when its block ends, last first, as in Swift; it can't return, throw or leave an outer loop. Loops are named Swift-style (`outer: for ...`, `break outer`), and the loop that runs at least once is `repeat { } while cond`, keeping `do` free (V-163) |
| 2026-11-27 | Headers join conditions with commas as in Swift (`if let a = x, a > 0`), with `if let x` for `if let x = x` and `guard cond else`. The right side of `??` can leave with `return`, `throw`, `break` or `continue`, Kotlin's `?: return` spelled with Vex's `??` (V-162) |
| 2026-11-27 | Local functions are plain `fn` declarations inside a body, as in Swift, Kotlin and Dart. They are closures held in a variable named after them, so they capture by reference and can recurse; as in Kotlin, they must be declared before use (V-169) |
| 2026-11-27 | Custom printing is a `toString()` method, the name Dart and Kotlin use, rather than Swift's `description`. It is found by name, with no interface to declare, and applies everywhere a value is shown (V-168) |
| 2026-11-27 | Trailing blocks name parameters Swift's way, `{ a, b in ... }`, and a single unnamed parameter is Kotlin's `it`; a declared `it` wins. A block's last expression is its value when the function returns one, as in Kotlin. Calls with only a block, such as `xs.map { ... }`, leave out the `()` (V-160) |
| 2026-11-27 | Streams follow Swift's `for await` and Dart's generators: an `async fn` returning `Stream<T>` gives values with `yield`, runs lazily from the first read and pauses at each `yield`. `StreamController<T>` fills a stream from callbacks, as in Dart. Leaving a `for await` early cancels the stream function (V-148) |
| 2026-11-27 | The checker warns about unused local variables (a `_` prefix opts out, as in Swift and Rust) and code after `return`, `throw`, `break`, `continue`, `panic` or an endless loop. Missing features that developers of other languages reach for (`x!`, `++`, `defer`, loop labels, `do`/`while`, `switch`, `class`) get errors that name them and show the Vex way (V-178) |
| 2026-11-26 | No function overloading by parameter types, as in Dart and Go: named parameters and defaults cover the usual cases, and calls stay unambiguous (V-179) |
| 2026-11-26 | No inheritance between structs: shared behaviour comes from interfaces and extensions (V-179) |
