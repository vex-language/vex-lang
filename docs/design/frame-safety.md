# Frame safety

Status: proposal, 2026-12-05. Backlog V-918 to V-921.

A frame at 120 Hz gives Vex 3 ms of the main thread, and the UI framework promises that its own pipeline allocates nothing per frame (vex-ui's `docs/design/performance.md`, section 4). Today that promise is kept by allocation tests and review: a later edit that adds a string interpolation to the layout code, or calls a helper that reads a file, is found when a benchmark on a phone gets slower, if at all. This note makes it a compile-time property: functions marked `@frameSafe` may not allocate, block, wait or call code that might, and the compiler says exactly which expression breaks that, through which calls. A debug-build check at run time catches what the compiler can't see.

## What it looks like

```swift
@frameSafe
fn layoutRow(row: Row, width: float, out: LayoutBuffer) {
    var x = 0.0
    for cell in row.cells {                    // allocation-free iteration
        let w = measureCached(cell, width)     // must be @frameSafe too, or inferred
        out.push(Frame(x: x, width: w))        // Frame is a value struct: no allocation
        x += w
    }
}

@frameSafe
fn badge(count: int) -> string {
    return "{count} new"                       // error: allocates
}
```

```
error: 'badge' is @frameSafe but allocates
 --> feed.vx:14:12
   |
14 |     return "{count} new"
   |            ^^^^^^^^^^^^^ string interpolation allocates its result and a string for count
   = hint: build the text when the data changes, outside the frame, and keep it in the row
```

When the allocation is further down, the error names the chain from the marked function to the expression, each step with its line:

```
error: 'onScroll' is @frameSafe but calls code that allocates
 --> scroll.vx:10:5
   = onScroll (scroll.vx:10) → bindVisible (list.vx:30) → rowLabel (list.vx:57)
 --> list.vx:57:16
   |
57 |     let key = ids.map { it.toString() }
   |                   ^^^^^^^^^^^^^^^^^^^^^ map makes a new list
   = note: bindVisible and rowLabel aren't marked; they were checked because onScroll calls them
```

## The attribute

`@frameSafe` goes on the line before a function, method, getter, `init`, interface requirement or `extern fn`, in the style of `@valueStruct` and `@threadStack`. It also goes in function types, `@frameSafe fn(float)`, for callbacks. It takes no arguments.

Names considered: `@noAlloc` says too little, since blocking and waiting are forbidden too; `@realtime` and `@nonblocking` (Clang's term) suggest audio threads and say nothing about allocation; `@hotPath` promises nothing checkable. `@frameSafe` names the budget it protects, and reads naturally on UI code.

A frame-safe body may not:

1. **allocate** on the Vex heap (the list below), which also means no collection can start inside it, since collections start only from allocations;
2. **block**: synchronous file, console, process, storage or socket calls, `receiveSync`, `run(future)`, `runtime.collect()`, starting an isolate;
3. **wait**: `await`, `for await`, calling an async function (which makes a future), `scope.launch`. A `@frameSafe` function can't be `async`;
4. **recurse**: a cycle of calls among frame-safe functions is an error, since its depth and stack use are unbounded;
5. **call** anything not frame-safe: a function, method, closure value, interface method or `extern fn` that isn't marked or, within the package, inferred.

Loops are allowed. Their length is the program's business; the run-time check (below) and vex-ui's DevTools measure time, the attribute guarantees the kind of work.

Exempt everywhere: the arguments of `assert` and code under `if os.isDebug { ... }`, which release builds leave out, so debug logging stays possible; and the path to a runtime error (an index out of range, an overflow), which ends the program.

## What allocates

The rules follow the guarantees in [SYNTAX.md, Performance](../SYNTAX.md#performance) and the value structs of [Structs](../SYNTAX.md#structs). The checker reports an allocation exactly where the language doesn't promise there is none, so the result doesn't depend on what the C compiler's optimizer happens to remove.

| Free in frame-safe code | Allocates (error) |
|---|---|
| Numbers, bools, enums without values, optionals of them, `if let`, `??` | An enum case carrying values, made in the body |
| Value structs: making, copying, passing, comparing, hashing | Making a heap struct (one with a `var` field, an `init`, an interface, or over 64 bytes), and so throwing an `Error` |
| Reading fields, list and map elements, `len`, `isEmpty`, `first`, `last` | List, map and set literals that aren't constants; `copy`, slices, `map`, `filter`, `flatMap`, `sorted`, `reversed`, `keys`, `values`, `entries`, `chars`, `toList`, `mapValues` |
| Changing elements and fields in place; `sort` and `sort(by:)` in place; `swap`; `pop`, `removeLast`, `clear` | Growing a collection made in the body (`push`, `insert`, a new key); for collections made elsewhere, see Growth |
| `for` over lists, maps, sets, ranges, `Bytes` and stack-iterated `Iterable` structs | `for` over an interface-typed `Iterable`, a generator, or lazy `map`, `filter`, `enumerated` (one iterator per loop) |
| `contains`, `indexOf`, `find`, `any`, `all`, `reduce`, `sum`, `min`, `max` | |
| Closures that capture nothing; closures written as the argument of the helpers listed in Performance, which live on the stack | A capturing closure stored, returned or passed to a function that isn't a listed helper (until Phase 4) |
| String literals and constants; `==`, `<`, `hash`, `len`, `startsWith`, `contains`, `indexOf` on strings | Interpolation, `+` on strings, `str(...)`, `toString()`, `substring` and slices, `upper`, `lower`, `split`, `join`, `repeat`, format specs |
| Converting a heap struct to an interface value | Converting a number, bool or value struct to an interface value (`AnyHashable` included), which boxes it |
| `time.nanos()`, `vex:random` on an existing generator, `vex:math` | `Bytes(...)`, `toBytes()`, `json`, `regex`, `crypto`, `compress` and every other standard library call that returns a new object |
| Calling a frame-safe function, method or closure value | Sending on a channel (the message is encoded into a new buffer) |

The standard library marks its functions: every helper in the "allocates nothing" table of Performance is `@frameSafe`, and a test in the compiler checks each mark against `runtime.stats()` in a debug build, so a mark can't drift from the truth.

## Calls: inference, packages, interfaces, closures

**Within a package**, an unmarked function called from frame-safe code is checked as if it were marked, and the result is cached. Most helpers need no attribute; the error chain names them when they fail. A function marked `@frameSafe` is checked whether called or not.

**Across packages**, only marked declarations count. A `pub` function inferred safe inside its package isn't safe for its users until it says so, because inference would make every edit inside a package a possible breaking change for its callers. The error says so: `'ui.Insets.horizontal' isn't marked @frameSafe in package ui; it can't be called from frame-safe code`. `vex doc` shows the mark, and removing it from a `pub` declaration is a breaking change, which the package tools report as one.

**Interfaces.** A call through an interface is safe only when the requirement is marked:

```swift
interface Measurer {
    @frameSafe fn width(of: TextRun) -> float
}

struct CachedMeasurer: Measurer {
    fn width(of: TextRun) -> float { ... }   // checked as @frameSafe: the requirement asks it
}
```

An implementation of a marked requirement is checked as frame-safe, with the error at the implementing method.

**Closures.** A function type can carry the mark. Calling a value of type `@frameSafe fn(float)` is allowed in frame-safe code; calling a plain `fn(float)` is not. A closure literal written where a `@frameSafe fn` is expected is checked as frame-safe. Making the closure is a separate matter: a capturing closure allocates when it is made, usually once, outside the frame.

```swift
struct ScrollTracker {
    let onOffset: @frameSafe fn(float)
    var offset = 0.0

    @frameSafe
    fn scrolled(dy: float) {
        offset += dy
        onOffset(offset)                       // fine: the type promises it
    }
}

let tracker = ScrollTracker(onOffset: { y in header.shift = y * 0.5 })   // checked here
```

A plain `fn(float)` converts to `@frameSafe fn(float)` only when it is a closure literal or the name of a frame-safe function. The other way round always works, as Swift's `@Sendable` closures convert to plain ones.

**Generics.** Vex compiles one instance of a generic function per type argument (`Box__int`), and the check follows: the generic body is checked once against its constraints, assuming the operations on `T` are safe when the constraint's requirements are marked. Built-in constraints (`Equatable`, `Hashable`, `Comparable`) count as safe for numbers, strings, enums and value structs. Each instance then checks that its type arguments' implementations are safe, with the error at the call that made the instance: `Money.== allocates (money.vx:12), so sum<Money> isn't frame-safe here`.

**C.** An `extern fn` is assumed unsafe, since Vex can't see C. `@frameSafe extern fn` is a promise by whoever binds it that the C neither allocates with `malloc`, takes locks, nor makes system calls that wait. `vex bind c` never adds it. The run-time check (below) holds C to that promise under the realtime sanitizer. Callbacks that C makes into Vex during a frame-safe call must themselves be `@frameSafe fn` types.

## Escape hatches

**Growth of long-lived buffers.** Pipelines reuse buffers: a patch buffer, a list of dirty elements, a layout cache. They grow during the first frames and then stay. Frame-safe code may `push`, `insert`, add a key to and remove from a collection it didn't make (a field, a global, a parameter), since growing past capacity is the only way that allocates and how often that happens is a property of the data, not of the code. Phase 3 adds what makes this checkable:

```swift
struct PatchBuffer {
    var records: [Record] = []

    init() {
        records.reserve(4096)                  // sized once, outside frames
    }

    @frameSafe
    fn add(r: Record) {
        records.push(r)                        // fine while records.len < records.capacity
    }
}
```

- `reserve(n)` on lists, maps and sets makes room for `n` elements; `capacity` reads it back. `clear()`, `removeAll` and `pop` keep the capacity.
- In debug builds, growth past capacity inside a frame-safe call is reported by the run-time check as an allocation, naming the collection's line and its old and new capacity, so the developer can reserve more. Release builds grow as usual, amortized.

**Statements that may allocate.** `@frameUnsafe("reason")` before a statement or a block allows anything inside it. The reason is required, as a review note:

```swift
@frameSafe
fn glyphRun(text: string, font: Font) -> GlyphRun {
    if let run = cache[text] { return run }
    @frameUnsafe("a cache miss shapes once per new string; misses are counted in DevTools") {
        let run = shape(text, font)
        cache[text] = run
        return run
    }
}
```

- `vex check --frame-report` lists every `@frameUnsafe` with its reason and the frame-safe functions that reach it, so the escapes in a package can be reviewed in one place.
- The run-time check counts allocations inside an escape separately and reports them in `VEX_GC_STATS` and to DevTools, but never as violations.
- There is no file- or package-wide escape.

## The run-time check

What the compiler accepts, the debug runtime confirms. In `vex run`, `vex test` and `--debug` builds:

- The C of each frame-safe function called from code that isn't frame-safe raises a per-isolate depth counter on entry and lowers it on every exit, throws included. Frame-safe callers of frame-safe functions pay nothing.
- The allocator, the collector's trigger, and the runtime's blocking calls check the counter. A hit reports the allocation's size and type, the line, and the Vex stack trace up to the frame-safe entry:

```
frame safety: 48 bytes allocated (string) inside @frameSafe ui.layout
  at Insets.describe (insets.vx:22)
  at measureChild (layout.vx:140)
  at ui.layout (layout.vx:96)
```

- `VEX_FRAME_SAFE=fatal` stops the program at the first hit, the default in `vex test`, so every view test of vex-ui checks the pipeline. `warn` prints each call site once, the default in `vex run`. `off` disables it.
- It catches what static checking can't: growth past capacity, a `@frameSafe extern fn` whose C calls back into Vex code that allocates, allocation inside runtime paths (a map rehash), and mistakes in the standard library's own marks.
- Release and profile builds have no counter and no check: the attribute costs nothing at run time.

**Realtime sanitizer.** `vex build --sanitize realtime` (clang's RTSan, in Clang 20 and later on macOS and Linux) marks the C of each frame-safe entry `__attribute__((nonblocking))`, and wraps `@frameUnsafe` blocks in RTSan's disabling scope. RTSan then reports `malloc`, locks, `sleep` and blocking system calls anywhere in C reached from frame-safe code, `@frameSafe extern fn`s and the platform's own libraries included. It doesn't see Vex's own allocator, which hands out objects from its pages; the depth counter does.

## How vex-ui would use it

The framework's rule "zero allocation in the pipeline, always" becomes compile errors in its own code:

| Code | Mark | Notes |
|---|---|---|
| Diff of a view against the previous one, keyed matching, the prefix and suffix trim of list keys | `@frameSafe` | The list diff's inline path; above the threshold it goes to an isolate, outside the frame |
| Layout: measure with cached heights, place, write frames | `@frameSafe` | Text measurement through a `@frameSafe extern fn` into the backend, whose C is held to it by RTSan |
| Encoding patches into the patch buffer, dirty queues, scratch maps | `@frameSafe`, with `reserve` | Growth reported in debug builds |
| The scroll path: offset dispatch, which rows to bind, parking and reusing a row's elements | `@frameSafe` | A steady fling makes no call into Vex at all; this covers the frames that do |
| Gesture velocity tracking and animation values read per frame | `@frameSafe` | |
| `body` of views, binding a new row | not marked | Builds views, which allocate by design; budgeted per frame instead |
| `.onScroll` and gesture handlers written by apps | `@frameSafe fn` where the framework calls them every frame | A parallax header's handler that only moves a value passes; one that builds views uses the plain `onScroll`, which runs in the next flush |

- The flush itself isn't frame-safe, since it calls `body`. Its stages are, and the error chain would show at once if a stage started calling `body`.
- Frame-safe stages can't start a collection, which pairs with `vex_collect_idle`: collections happen between frames, or inside `body` work, never in diff, layout or encode.
- A `Live` update still allocates its leaf until value structs can implement interfaces; that path stays unmarked until then, and the mark is the test that it got fixed.
- vex-ui's DevTools frame analysis lists `@frameUnsafe` sites hit during a frame beside the frame's time.

## Prior art

- **Swift's performance annotations** (`@_noAllocation`, `@_noLocks`): checked on optimized SIL, transitively, with errors pointing into callees. *Take:* transitive checking with the call chain in the error. *Avoid:* checking after optimization, which makes a diagnostic come and go with the optimizer and the build mode; Vex checks against the language's documented guarantees instead.
- **Clang's function effects** (`[[clang::nonblocking]]`, `[[clang::nonallocating]]`, `-Wfunction-effects`) and **RTSan**: a static check that infers effects for functions it can see and needs explicit marks at the boundary, plus a sanitizer that intercepts `malloc`, locks and system calls at run time. *Take:* the same split of inference and explicit marks, and use RTSan itself for C.
- **Rust `no_std` without `alloc`:** a whole crate can't allocate. *Lesson:* a crate is too coarse for UI code, which allocates in `body` and must not in layout; the mark has to be per function.
- **Jai's and Odin's allocator contexts:** an implicit allocator parameter lets a frame use a bump arena reset each frame. A frame arena doesn't fit a garbage-collected language whose values may outlive the frame; Vex keeps allocation out of the hot path instead.
- **The Real-Time Specification for Java:** no-heap realtime threads and scoped memory, enforced at run time by exceptions on illegal references. It was hard to use and little adopted. *Lesson:* make the rule static and narrow, and keep the run-time part a debug aid, not the mechanism.

## Plan

| Phase | Task | Size | What it gives |
|---|---|---|---|
| 1 | V-918 `@frameSafe` on functions, methods, getters, `init`s and `extern fn`s; the checker for allocation, blocking, waiting and recursion, with errors at the expression and the call chain; marks on the standard library's allocation-free helpers, checked against `runtime.stats()`; `os.isDebug` and `assert` exemptions; `@frameUnsafe("reason")` and `vex check --frame-report`; `vex doc` and the language server show the mark | L | vex-ui marks its diff, layout and encode functions and every allocation in them is a compile error, with explicit marks on each helper |
| 2 | V-919 Inference within a package, marks required at package boundaries (and reported as breaking when removed), interface requirements, `@frameSafe fn` types and closure literals, generics checked per instance | M | Helpers need no marks; callbacks and protocol-based code (measurers, list data sources) can be frame-safe |
| 3 | V-920 The run-time check in debug and test builds (`VEX_FRAME_SAFE`), `reserve` and `capacity` with growth reported past capacity, `--sanitize realtime` marking frame-safe C for RTSan | M | `vex test` of vex-ui fails on any allocation or blocking call the compiler couldn't see, C included |
| 4 | V-921 Non-escaping closure parameters for user functions: a closure passed to a parameter the compiler proves doesn't escape gets a stack environment, as the listed helpers' closures do | M | Frame-safe code can call its own higher-order helpers with capturing closures |

Phase 1 alone delivers the main value, since vex-ui's pipeline is one package and marking its functions explicitly is a few dozen attributes. Phases 2 and 3 should land before 1.0, so that the mark is part of the standard library's and packages' public contract from the first stable release.

## Risks and open questions

- **The table must stay true.** A compiler change that makes a "free" operation allocate breaks the promise silently for release builds. The standard library test of every mark against `runtime.stats()`, and the run-time check in every `vex test`, are what keep it honest.
- **False positives from conservative rules** (an enum case with values, a boxed `int` in an `AnyHashable` key) may push code into `@frameUnsafe`. Inline `AnyHashable` and value-struct enums, both planned, shrink the allocating column; the frame report shows how many escapes remain.
- **Generic errors at the instance** can be far from the generic body. The error names both the instantiating call and the line in the conformance that allocates.
