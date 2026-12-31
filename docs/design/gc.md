# Bounded-pause collector

Status: proposal for review, 2026-12-15. Backlog V-900 (plan task P7.3); weak references are V-928 (P7.4). Design approval due 2026-12-19; the build was due 2027-01-09, and section 9 explains why it can't all land by then.

A frame at 120 Hz lasts 8.3 ms, and [frame safety](frame-safety.md) leaves Vex about 3 ms of it on the main thread. Today's collector stops the program for a whole major collection, which this note measures at about 64 ms with 180 MB live on an Apple M3. The target is a pause under **4.2 ms at 180 MB live heap** on iOS and Android (arm64) first, desktop second.

This note recommends **incremental snapshot-at-the-beginning (SATB) marking on the isolate's own thread**, with an object-granularity deletion barrier placed at the store sites that already call `vx_remember`, black allocation through fresh pages, a stack snapshot taken by copying, and three fixes that bound minor collections. The [memory design](memory.md) describes the collector this builds on.

Every number in this note is labelled **measured** (with the command that produced it) or **estimate**. Nothing here has been measured on a phone yet.

## 1. The current collector and its pauses

The collector lives in `compiler/codegen/runtime/vexrt.h` (`vx_collect_now` and the functions before it). In short:

- **One heap per isolate.** The heap is a thread-local `vx_heap`, and each isolate is one thread, so a collection never stops another isolate and needs no locks or handshakes.
- **Stop the world, mark and sweep, non-moving.** Small objects live in 64 KB pages of one size class and one layout; large ones have a header.
- **Roots.** The current stack and callee-saved registers are scanned conservatively, from `vx_collect`'s stack pointer upward, so the collector's own frames, whose words are its working values, are never roots (P9.51: they had kept a list dropped by a call that just returned alive; `TestCollectorFramesAreNotRoots`). `vx_collect` saves every callee-saved register in its own frame (`__builtin_unwind_init`), since `setjmp`'s copy can't be relied on: glibc mangles rbp on x86-64, bionic every callee-saved register on arm64, and the frames below, where a register would otherwise be saved, aren't scanned (`TestCalleeSavedRegistersAreRoots`). Also scanned conservatively are the stacks of paused tasks and, once their iterator is marked, paused generators. Globals, constants and runtime roots are read precisely through `vx_root` tables. **A known bound of the conservative scan:** a stale word in a live frame keeps what it points to alive until that slot is overwritten, on any platform. A returned call's spills stay in the dead stack, and a later frame that never writes the slot it lands on keeps them, so in a long-running loop one structure can stay alive indefinitely. Two things narrow it. `vx_clear_stack` zeroes 4 KB below the collector's entry. And the allocator calls it at each page's end (P9.51), so an allocation in a shallow frame wipes what deeper calls left below it before later frames are built over those slots (`TestDeadStackIsCleared`). That costs one 4 KB clear per page of a size class, not per object. Neither can clear a slot that a live frame holds at every allocation and collection. A live frame's padding (seen under ASan) is beyond the dead-stack clear; only precise roots close it. In practice it is also mitigated: it takes a pointer to the structure's start or inside it, in a slot that the live frames of every later collection leave alone. An example, from #477: on Windows, with stack traces on (`vex run`, `vex test`, debug builds), a function that builds a list and returns can leave words of it in callee-saved registers, which later callees push into frame slots they never write, so the dropped list stays alive. An earlier version of the cards barrier kept the list's buffer in such a register across its slow-path calls; the barrier now makes every call out of line and last (`vx_store_slot_slow`, `vx_remember_slot_slow`), so it keeps no copy of the buffer across a call. That closes the buffer copy only: a copy of the list's header can still land in a callee-saved register, which predates the cards barrier. `TestDroppedListGoesBackWithTraces` checks the case on Linux and macOS and logs it on Windows; `TestDroppedListGoesBackWithoutTraces` checks it everywhere. The long-term answer is more precise roots.
- **Generations by sticky mark bits.** Marks stay set after a collection, so survivors are old. A minor collection marks from the roots and the remembered set; a major one clears every mark and traces everything.
- **Write barrier.** `vx_remember(p)` runs *after* a pointer store into a heap object and appends the object (or the slot address) to the remembered set. Initializing stores into an object just allocated have no barrier, since a new object is young.
- **Pacing.** A minor collection runs once the young objects reach the size of the heap after the last collection (never below 4 MB). A major one runs once the old objects double, or after 16 minor collections in which they grew by less than a quarter.
- **Idle collections (V-899).** `vx_collect_idle(deadline)` collects between frames when the predicted pause fits.

### Measured pauses

**Setup.** Apple M3 (8 cores, 16 GB), macOS 26.4, Apple clang 21.0.0, `vex build` (-O3), `vex` built from main at e11a12e. Other sessions were running (load average 3 to 6), so read the numbers as ±20%. Runs took the shared heavy lock. The benchmark (appendix A) builds N trees of 3 MB live each, then runs frames that each allocate about 0.8 MB of short-lived trees and store 64 young subtrees into old trees. It records `runtime.stats().lastPauseNs` for every frame in which one collection ran, split by kind, then times a forced `runtime.collect()`.

```sh
vex build pause.vx -o pause
VEX_GC_STATS=1 ./pause 60 2000     # 60 trees = 180 MB live, 2000 frames
```

Three runs at each size (measured):

| Live heap | Major pause in a frame | Forced `runtime.collect()` | Minor pause, median | Minor pause, longest | Peak heap |
|---|---|---|---|---|---|
| 14 MB (7 trees, 2000 frames) | none in frames | 5.4, 5.8, 6.0 ms | 0.47 to 0.67 ms | 2.1 to 2.5 ms | 50 MB |
| 30 MB (10 trees, 400 frames) | 15.9, 17.3, 19.1 ms | 15.5, 15.9, 16.6 ms | 0.18 to 0.25 ms | 0.33 to 0.64 ms | 64 MB |
| 60 MB (20 trees, 2000 frames) | 18.1, 22.7, 23.7 ms | 21.5, 22.1, 23.0 ms | 0.25 to 0.32 ms | 4.4 to 5.9 ms | 154 MB |
| 90 MB (30 trees, 400 frames) | none in frames | 44.1, 48.5, 51.1 ms | 0.35 to 0.48 ms | **21.6 to 25.0 ms** | 212 MB |
| **180 MB** (60 trees, 2000 frames) | **64.2, 65.6, 65.9 ms** | 57.0, 58.0, 76.3 ms | 0.64 to 0.71 ms | 1.0 to 1.8 ms | 361 MB |
| 270 MB (90 trees, 400 frames) | none in frames | 94.5, 94.6, 102.2 ms | (one per run) | **27.2 to 35.3 ms** | 587 MB |

Where the time goes, from a build of the runtime that prints the phases of each collection under `VEX_GC_TRACE` (a measurement patch, not committed; one run each, measured):

| Collection | Clearing marks | Scanning the current stack | Marking | Sweeping | Returning pages |
|---|---|---|---|---|---|
| Major, 180 MB live | 0.6 to 0.9 ms | 1 to 3 µs | 62.7 to 64.1 ms | 0.3 to 0.5 ms | ≤ 0.02 ms |
| Major, 60 MB live | 0.5 to 0.7 ms | 2 to 3 µs | 19.0 to 20.1 ms | 0.04 to 0.18 ms | up to 0.96 ms |
| Worst minor, 128 MB live | 0.001 ms | 5 µs | 21.2 ms | 0.04 ms | 0.002 ms |
| Steady minor, 180 MB live | 0.05 ms | 2 µs | 0.04 ms | **1.75 ms** (5,766 pages) | 0.01 ms |

A recursion 50,000 frames deep with a live object per frame, then `runtime.collect()`: the stack scan took 0.61 ms and 0.37 ms in two runs (measured; `deep.vx` and `deep.log` in the evidence folder).

What the numbers say:

1. **Major pauses are marking.** About 63 ms at 180 MB, so marking runs at roughly 2.9 MB of live heap per ms for 24-byte, all-pointer nodes (measured on M3). Everything else in a major pause is under 1.5 ms.
2. **Minor pauses are not bounded either.** The young budget equals the heap after the last collection, so a minor collection may trace up to that many bytes of young survivors: 21 to 35 ms when it ran just after the trees were built. In the steady state the largest part is the sweep, which visits every page that isn't full, old or young (1.75 ms at 180 MB). Section 6 bounds them.
3. **Stacks are cheap until they are deep.** Microseconds normally, about 0.5 ms at 50,000 frames.
4. **Large objects are scanned in one piece**, both when marked and when remembered (`vx_scan_object`, `vx_mark_remembered`). Not measured here; by the marking rate above, a 100 MB list of pointers would take about 35 ms in one step (estimate).

Evidence (logs, scripts, the benchmark and the measurement patches): `plan/evidence-p7.3/` in the planning folder: `measure.log`, `measure2.log`, `trace.log`, `deep.log`, `barrier.log`, `barrier2.log`, `patches.txt`.

## 2. Options

| | Final pause bound | Codegen change | Cost to the program when not collecting | Fits conservative stacks and C output | Build risk by Jan 9 |
|---|---|---|---|---|---|
| A. Incremental mark, incremental-update barrier (Dijkstra/Steele), lazy sweep | Rescans every stack, globals and all objects written during the cycle at the end; no fixed bound | None: today's post-store `vx_remember` already records written objects | None beyond today | Yes | Medium |
| **B. Incremental mark, SATB deletion barrier (Yuasa), black allocation, incremental sweep** | Drains a small barrier log; no stack rescan | A pre-store check at every site that calls `vx_remember` | One load and branch per pointer store (measured below) | Yes | Medium |
| C. B with marking on a helper thread (concurrent) | As B | As B, plus fences in the barrier | As B, plus atomics on mark bytes | Yes | High |
| D. Copying young generation (nursery) | Bounded by nursery size | Precise stack maps or a shadow stack | Shadow stack: 13 to 27% (measured in memory.md) | No: conservative stacks pin objects, C holds raw pointers | Very high |
| E. Per-isolate heaps | Shrinks the heap a pause covers | None | None | Yes | Already done |

**A** looks cheapest, but its last step must rescan the running stack, every paused task and generator stack, and every object written while marking, and then trace whatever that finds. Go used this barrier until 1.7 and replaced it in 1.8 with a hybrid deletion barrier precisely because stack rescans gave pauses of tens of milliseconds with many goroutines. Vex programs that use async heavily have many task stacks. A needs repeated precleaning passes to converge, and still has no bound.

**B** needs no rescan of anything. The roots are captured once at the start; after that, the only way a reachable object could be missed is if the program deletes the last heap reference to it, and the deletion barrier records that. Termination is guaranteed: each object is logged at most once per cycle and everything allocated during the cycle is already marked, so the work is bounded by the heap at the start.

**C** uses another core, which phones have, but makes every mark byte update atomic, adds fences to the barrier slow path and makes the page and free-list structures shared between threads. It doubles the testing surface for a deadline three weeks out, and energy on big.LITTLE cores is unmeasured. B keeps marking state in one place so that C can follow later without changing codegen.

**D** is how Dart and V8 bound young pauses, but it needs objects to move, and Vex's stacks are conservative and C code holds raw pointers. memory.md already rejects a shadow stack for 13 to 27% on binary trees.

**E** is already true: each isolate has its own heap and never pauses another. It doesn't help the target, which is 180 MB in the UI isolate itself. It stays the advice for big data: decode and diff in an `isolate.run` worker and move the result ([shared values](shared-values.md)).

### Recommendation: B, plus three fixes to minor collections

1. **Incremental SATB marking** on the isolate's own thread, in slices driven by allocation and by idle time.
2. **An object-granularity deletion barrier** before each pointer store into a heap object (section 3).
3. **Black allocation through fresh pages**, so the inline allocation path is unchanged (section 3).
4. **A stack snapshot by copying** at the start of a cycle, scanned incrementally (section 4).
5. **Mark epochs** instead of clearing marks (saves 0.6 to 0.9 ms per major at 180 MB, measured above).
6. **Large objects in 512-byte cards**, for marking in slices and for rescanning only written cards in minor collections.
7. **Bounded minor collections:** a young budget capped by predicted pause (section 6), and a sweep that visits only pages that held young objects.

Why this suits Vex:

- **Native C output.** No stack maps, no moving and no safepoint polls are needed: collector work happens only inside allocation and runtime calls, which C already makes. The barrier is a plain inline function.
- **Isolates.** One mutator thread per heap removes the hardest parts of incremental collectors: no thread handshakes, no atomics, and paused task stacks can't change until they are resumed.
- **Mobile.** No helper threads (no wakeups, no contention with the UI and raster threads), memory overhead of one cycle's allocation, which is today's headroom, and idle time between frames does most of the marking.

## 3. Write barriers

### The barrier

```c
// Runs before a pointer is stored into the heap object holding [p]: while
// marking, an object not yet scanned this cycle is scanned now, so the
// pointer about to be overwritten is marked.
__attribute__((always_inline))
VX_FN inline void vx_pre_write(const void *p) {
    if (__builtin_expect(vx_h.marking, 0)) vx_pre_write_slow(p);
}

// Generated code stores pointers into heap objects only through this.
#define VX_STORE(holder, lvalue, value) do { \
    __typeof__(lvalue) vx_v_ = (value);          \
    vx_pre_write(holder);                        \
    (lvalue) = vx_v_;                            \
    vx_remember(holder);                         \
} while (0)
```

- `vx_pre_write_slow(p)` finds the object holding `p` (the page lookup `vx_object_at` already does). If the object predates the cycle and isn't scanned yet, it scans the object's pointer words now (pushing their targets gray) and sets its *scanned* bit; the work list skips it later. For a large object it scans only the card holding `p`.
- The value is computed into a temporary **before** the barrier, and nothing between the barrier and the store can allocate, so no collection can start or finish between them. Today's rule ("the barrier runs after the write, so no collection can come between them") becomes this one.
- `vx_remember` stays as it is: it feeds minor collections, and is unchanged on the hot path.
- **Object granularity, not slot granularity.** A Yuasa barrier normally logs the old value of one slot. Logging the whole holder fits the existing call sites, which know the object but not always the slot, and covers runtime bulk operations (`memmove` in `removeAt`, rehashing a map, growing a list) with one call per operation. Scanning a small object costs about as much as logging one slot; large objects use cards.
- **Black allocation.** Objects allocated while marking must count as marked. Setting a mark byte on each allocation would put a branch in the inline path; measured below at +9.9% on binary trees, which is too much. Instead, starting a cycle drops every kind's free list and bump range, so the next allocation of each kind takes the slow path, which bump-allocates from a fresh page flagged *black*; every object in a black page counts as marked for the cycle. Holes in older pages aren't reused until the cycle ends (cost: heap growth during a cycle, section 9).
- **Initializing stores need no barrier.** A new object is black and starts zeroed, so it holds no old values to lose. The constructor and closure-environment stores (`codegen.go`, `o->f_x = f_x`) stay plain.
- **Roots need no barrier.** Locals, globals, `vx_kept` and the other runtime roots are captured at the start of the cycle; the snapshot argument needs barriers only on heap stores.

### Where codegen and the runtime emit it

Every site that calls `vx_remember` today stores into an existing heap object, and `VEX_GC_VERIFY` has proved, for old-to-young stores, that those sites cover the program. Each becomes a `VX_STORE`, or a `vx_pre_write` before the store when the store is a bulk operation:

| Store | Today | Becomes |
|---|---|---|
| Struct and class fields, `self.f = v` | `codegen.go` assignment (`store` in the assignment code), `builder.go` | `VX_STORE(obj, obj->f_x, v)` |
| Enum case payloads, optionals stored in objects | same paths | same |
| List element set, `l[i] = v` | runtime macros on `l->data` | `vx_pre_write(&data[i])`: the slot, so a large buffer is carded |
| List push, insert, remove, growth, `memmove`, `memset` | `vexrt.h` list functions (about 15 `vx_remember` sites) | `vx_pre_write_range(buf, lo, hi)` before the change; growth also pre-writes the list header before `l->data` changes |
| Map and set entries, rehash | `maps.go`, `vexrt.h` map functions | as lists |
| Closure captures (boxed variables) | `bindVar`, `localFunc`, `pattern.go` | `VX_STORE(box, *box, v)` |
| Lazy fields | `lazyBody`: `vx_remember(self)` after the store | `VX_STORE` |
| Futures, async argument blocks, streams, generators | `async.go`, `stream.go`, runtime | `VX_STORE` or pre-write before the runtime store |
| Isolate message decoding into existing objects | `isolate.go` (`*(T *)out = …; vx_remember(out)`) | pre-write when `out` is not freshly allocated |
| Hot reload state restore | `reload.go` | `VX_STORE` |
| Globals and constants | plain stores | unchanged: roots |
| C interop handles (`vx_kept`), resource table | runtime roots, weak table | unchanged: roots, or weak (section 7) |
| Stores of `int`, `float`, `bool` and flat records | plain | unchanged |

### Expected cost

Measured with a never-taken test of a `marking` field added to `vx_remember` (placed after the store, which costs the same instructions as before it), nine runs of each binary interleaved, median wall time, M3, load 3 to 4:

| Benchmark | Store barrier test only | Store test plus a test in the inline allocation path |
|---|---|---|
| binary-trees | +0.8% | **+9.9%** |
| maps | −1.7% | +2.4% |
| sort | +2.1% | +0.3% |
| json | +1.9% | +0.3% |
| fannkuch | +0.6% | −0.6% |
| loops | +3.6% | +5.0% |

These barrier runs were back to back on the same loaded machine as section 1 (load average 3 to 6), where pause numbers carry about ±20%; between consecutive runs of one benchmark the spread was about ±2%, which is not a bound on the absolute cost. The store test costs between nothing and about 3.6% (measured, inside that uncertainty), so stage (a) re-measures the real barrier on a quiet machine against a stated limit (section 9); the allocation-path test is why black allocation goes through fresh pages instead. While a cycle runs, the program also pays for slow paths and slices; that cost depends on how many old objects a frame writes, and is to be measured by the benchmark in section 8 (no estimate yet).

### Proving no store is missed

`VEX_GC_VERIFY=1` today copies the old objects after each collection and fails the next minor collection if an old object changed to point at a young one without being remembered. It gains three SATB checks, all debug-only and slow:

1. **Snapshot completeness.** At the start of a cycle, copy every pointer-holding object and the root set. At termination, trace the *copy* from the copied roots, and fail if any object reachable in the snapshot isn't marked. A missing pre-write barrier shows up as exactly this, with the object and the old pointer named.
2. **Barrier order.** At termination, every object that changed in a pointer word since the snapshot must have its scanned bit set from the barrier or from the work list *before* it changed; the verifier keeps a per-object "scanned at" sequence number to tell.
3. **Liveness at the end.** Trace from the current roots stop-the-world and fail if anything reachable is unmarked (catches mistakes in black allocation and lazy stack scans).

`VEX_GC_STRESS` gains an incremental mode: start a cycle every N allocations and run a slice of one object per allocation, which makes every store land in the middle of a cycle. The golden tests already run under `VEX_GC_STRESS` and `VEX_GC_VERIFY`, so every program in `tests/run` becomes a barrier test. A planted bug (one barrier removed from list element set) must make the verifier fail: the negative control.

### Barrier completeness, checked mechanically

The verifier only finds a missing barrier when a test happens to exercise it. So, before incremental marking can be switched on even behind a flag (stage (a) of section 9), four mechanical checks must pass:

1. **The runtime sites, enumerated.** `vexrt.h` has 34 `vx_remember` calls, 8 `memmove`, 99 `memcpy` and 9 `vx_realloc` calls (counted at e11a12e). A Go test reads `vexrt.h` and fails unless each of them is either preceded in the same function by `vx_pre_write` or `vx_pre_write_range` on the same buffer, or carries a `// gc: atomic` comment saying why it needs none (text, `Bytes`, number lists, buffers just allocated). A new `memmove` into a pointer buffer without one fails the test. Most of the 99 `memcpy` calls copy text and will carry the comment.
2. **Codegen goes through one function.** Every pointer store into a heap object in `compiler/codegen` goes through one Go helper that emits `VX_STORE` (24 `vx_remember` sites in 9 files today). A Go test parses the codegen sources and fails on any string literal that emits a store through `->f_`, `->c` or `->u.c_` outside that helper and outside the functions that initialize objects just allocated (constructors, closure environments, decoders of new objects), which are listed by name.
3. **A pairing assert in debug builds.** Under `VEX_GC_VERIFY`, `vx_pre_write` records its holder in the thread's heap and `vx_remember` aborts, naming the address, when it is called for a holder that wasn't pre-written since the last allocation. Any site that has the old post barrier but lacks the new pre barrier fails at once, in every test, whether or not a cycle is running.
4. **The verifier with stress.** The three SATB checks above, run over every golden test with the incremental stress mode, plus the negative control: one barrier removed by a test-only flag must make check 1 or 3 fail.

Checks 1 to 3 can land with the barrier itself, before any behaviour changes; check 4 needs incremental marking, behind the flag.

**What the static checks can't see.** Check 2 matches stores through `->f_`, `->c` and `->u.c_`; it does not see element stores (`data[i]`), box stores and other stores through a dereferenced pointer (`*p = v`) in generated code. Check 1 matches `vx_remember`, `memmove`, `memcpy` and `vx_realloc`; it does not see a plain pointer assignment in the runtime (`obj->field = ptr`). For those stores the only cover is check 3 and check 4 (`VEX_GC_STRESS` with `VEX_GC_VERIFY`) on the paths the tests exercise; a missing barrier on a path no test runs is not found.

## 4. Root scanning and stacks

**Stacks stay conservative; objects stay precise.** The reasons in memory.md still hold: precise stacks need a shadow stack (13 to 27% measured) or stack maps a C compiler doesn't give, and a non-moving collector gains nothing from them.

**The start of a cycle** (a pause) does:

1. Spill registers with `setjmp` and **copy the used part of the current stack** into a buffer. Copying is a `memcpy`; scanning the copy happens in slices. The copy *is* the snapshot, so SATB holds for it, and a deep stack costs a copy instead of a scan in the pause. Copying 1 MB took 36 µs from cold cache (measured, below).
2. Scan globals and constants precisely, and the runtime roots (`vx_kept`, `vx_thrown`, the main future, timers, waiting futures, signal and descriptor waiters). These are small.
3. Flip the mark epoch, drop the allocation ranges (black allocation), set `marking`.

**Paused task and generator stacks** are not scanned in the start pause. A paused task can't change its stack until it runs again, so each one is scanned either by a slice or, at the latest, by the resume path (`vx_resume`) just before it runs. A generator's stack is scanned once its iterator is marked, as today, and also at resume. The pause therefore doesn't grow with the number of tasks.

**Threads.** One mutator thread per heap, so there is nothing to stop. C threads may not call into a Vex isolate except through the existing callback queue, which runs on the isolate's thread.

**Deep stacks: the cost bound.** Measured on the M3 (load 3 to 4, heavy lock), with a recursion holding one live object per 48-byte frame (`deep.vx`) and a `memcpy` benchmark (`stackcopy.c`, best of 7, cold means after touching 64 MB):

| Used stack | Frames | Conservative scan today (stop-the-world) |
|---|---|---|
| 0.5 MB | 10,000 | 0.15 ms |
| 2.3 MB | 50,000 | 0.33 ms |
| 4.6 MB | 100,000 | 1.00 ms |
| 6.9 MB | 150,000 | 1.38 ms |

| Copied | 256 KB | 1 MB | 2 MB | 4 MB | 8 MB |
|---|---|---|---|---|---|
| Cold cache | 9 µs | 36 µs | 72 µs | 141 µs | 267 µs |
| Warm | 3 µs | 15 µs | 31 µs | 62 µs | 198 µs |

The scan figures include marking the objects the stack points to. Scanning runs at about 5 MB per ms and copying at about 30 MB per ms from cold cache, so the copy bounds a start pause at **under 0.3 ms for an 8 MB stack**, the largest main-thread stack of the supported systems (8 MB on macOS and Android by default; iOS secondary threads get 512 KB, Vex task stacks 4 MB in `VX_TASK_STACK`; platform defaults, not measured). The buffer is allocated once per isolate and grown to the deepest stack seen; it costs as much memory as the deepest stack. Phone copy speed is unmeasured; at a quarter of the M3's it would still be about 1 ms (estimate).

Minor collections can't use the copy: they are stop-the-world and must scan the live stack, so a deep stack takes from their budget. Section 6 subtracts the predicted stack scan from the nursery cap.

## 5. Codegen impact

**Changes in `compiler/codegen`:**

- `codegen.go`: the assignment `store` closure emits `VX_STORE`; `lazyBody`, `bindVar` and `localFunc` likewise.
- `builder.go`, `pattern.go`, `lists.go`, `maps.go`, `async.go`, `stream.go`, `isolate.go`, `reload.go`: the sites listed in section 3.
- `runtime/vexrt.h`: `vx_pre_write`, `vx_pre_write_range`, `VX_STORE`, the 34 runtime `vx_remember` sites and every bulk copy of a pointer-holding buffer.
- A build flag keeps the old collector for microcontrollers (`VX_FREESTANDING`), whose heaps are tens of kilobytes; it also gives a fallback for desktop and phone if the build slips (section 9).

**Generated C size.** Each barrier site gains one load, one test and one branch to a shared slow path, about 12 bytes of arm64 code (estimate). The runtime is about 12,400 of the 13,700 to 15,000 lines of a typical program's C (measured with `vex emit-c` on `bench/json`, `bench/maps` and `tests/run/gc_generations.vx`), and program code adds tens to hundreds of sites, so binaries grow well under 1% (estimate).

**Speed.** When not collecting: 0 to 3.6% on store-heavy code (measured above, for the test alone); none on allocation (the inline path doesn't change). While a cycle runs: slices plus barrier slow paths, bounded per frame by the slice budget.

**C interop and FFI rules:**

1. C may read Vex objects it is given but must not store Vex heap pointers into them. Pointer-free buffers (`Bytes`, lists of numbers, string text) are atomic and C may write them freely.
2. C that keeps a Vex value past the call keeps it through `vx_kept` (`vex_release` lets it go), as today. These are roots, captured at the start of each cycle; adding or releasing one needs no barrier.
3. A pointer passed to C stays on the stack or in a register until C returns, as today; the conservative scan sees it.
4. Release functions of `extern type` resources still run after a cycle ends, on the isolate's thread.
5. A long C call simply delays the next slice; nothing waits for it.

### Other backends

A later LLVM backend or a fast development backend must be able to use this collector without generated C. The runtime side is therefore defined as a small C ABI, and nothing in it depends on the C code generator:

| Need | Interface | C backend | LLVM backend | Fast development backend |
|---|---|---|---|---|
| Allocation | `vx_alloc_t(size, mask, esz)`; out of line: `vx_alloc_block` | inline function from `vexrt.h` | inline IR of the same fast path, or a call | call |
| Barrier | `vx_gc_pre_write(p)`, `vx_gc_post_write(p)`, `vx_gc_pre_write_range(obj, lo, hi)`; fast path: test the `marking` byte at an exported offset of the thread's heap | `VX_STORE` macro | inline load, compare and branch to the call, around each pointer store | plain calls; slower, which a debug build can afford |
| Safepoints | none: collector work happens only inside allocation and runtime calls | — | — | — |
| Root maps | object layouts as 64-bit masks, globals as `vx_root` tables (offset, size, mask): plain data | C constants | the same constants as globals | the same data in its object file |
| Stacks | conservative: `vx_gc_thread_init(base)`, task stacks owned by the runtime's switch functions | as today | the same; callee-saved registers are spilled by the runtime | the same |

Rules a backend must keep, which the C backend keeps today through clang:

- Every live pointer is on the stack or in a register at each call into the runtime; no pointer is hidden by tagging, compression or arithmetic that moves it outside its object (an interior pointer is fine). TestInteriorRoots checks this for string bytes: a pointer into a string's text alone keeps the text, with `VX_GC_PLANT_START_ONLY` as its negative control. List items and map entries rest on the same marking rule but have no test of their own.
- Pointer stores into heap objects go through the barrier calls, with the value computed first.
- If a backend ever wants precise stacks (for example to move objects), LLVM statepoints can produce stack maps; the runtime reserves a per-frame scan hook whose default is the conservative scan. Nothing in this design requires it.

The verifier checks heap state, not generated code, so the same `VEX_GC_VERIFY` and stress runs prove a new backend's barrier coverage.

## 6. Pacing and heuristics

**Slices.** Marking runs in slices with a time budget, default **1 ms** (`VEX_GC_SLICE_US` to change it), checking the clock every 256 objects or 64 KB scanned. The 4.2 ms target is the ceiling for the longest pause of any kind, including the start and the end of a cycle and minor collections; the default slice keeps most of a 120 Hz frame for the program.

**Starting a cycle.** A major cycle starts early enough to finish before the heap reaches its goal (today's "old objects doubled", that is, twice the live heap after the last major). With the marking rate measured in the previous cycle (bytes scanned per ns, kept like today's `pause_rate`), the expected mark work is about the live heap; the cycle starts when the headroom left is the allocation expected while that work is done at the slice budget, plus a margin.

**Allocation assist.** While marking, the program pays for marking in proportion to what it allocates. The collector keeps two numbers: `scan_left`, the bytes still expected to be scanned (the live heap after the last major cycle, minus what has been scanned, plus what the barrier has added), and `room_left`, the bytes that may still be allocated before the heap reaches its goal. Every 64 KB allocated (on the slow path, which runs once per fresh page anyway, since allocation is black) owes

```
assist = 64 KB × scan_left / room_left   bytes of scanning
```

done at once, in a slice capped by the budget; work done by idle slices is credited against it. Unpaid debt carries to the next 64 KB. With the goal at twice the live heap, `room_left` starts equal to the live heap, so the program scans about one byte per byte it allocates.

Measured marking rate on the M3: 180 MB in 44 to 66 ms, that is 2.7 to 4.1 MB per ms, depending on machine load (section 1 and the nursery runs below). So at 180 MB live (estimates from these rates):

| Headroom (goal − live) | Assist per MB allocated | Per frame at 0.8 MB | Cycle length at 0.8 MB per frame, 120 Hz |
|---|---|---|---|
| 180 MB (goal 2× live) | 0.24 to 0.37 ms | 0.2 to 0.3 ms | 225 frames, 1.9 s |
| 90 MB (goal 1.5× live, under memory pressure) | 0.49 to 0.74 ms | 0.4 to 0.6 ms | 113 frames, 0.9 s |
| 45 MB (goal 1.25× live) | 1.0 to 1.5 ms | 0.8 to 1.2 ms | 56 frames, 0.5 s |

A phone 2 to 4 times slower than the M3 (estimate, unmeasured) multiplies the assist columns by the same factor. Idle slices between frames pay the debt first, so a UI host that calls `collectIdle` every frame sees little assist inside frames.

**When allocation outruns marking.** The assist formula already speeds up as `room_left` shrinks, so a program that allocates faster than expected mostly pays more per byte, never a long pause:

1. **Soft limit (the goal).** Past the goal, `room_left` is taken as a fixed 4 MB, so each 64 KB owes at least 1/64 of the remaining scan. Every assist is still one slice of at most 4.2 ms; the program runs between slices. Throughput drops, pauses stay bounded.
2. **Hard limit** (the goal plus half the headroom again, or the iOS limit below, whichever is lower). Here the allocation that crosses it finishes the cycle synchronously. That pause is bounded only by the work left: at most a full mark of the live heap, **44 to 66 ms at 180 MB on the M3** (measured as today's major pause). It is counted in `runtime.stats()` as a fallback pause, reported on stderr under `VEX_GC_STATS`, and the CI benchmark fails on any. It exists so that a program never dies from memory it could have collected; it should never happen in a program whose allocation rate fits the soft limit.
3. A fallback pause is far shorter than the 44 to 66 ms figure when it happens late in a cycle, since only the work left is done. The counters record the work done in it, so the cases can be told apart.

**Ending a cycle.** The end pause runs once the work list and the barrier log are empty or predicted to drain within the budget: drain them, scan any task stacks not yet scanned (each scan is bounded; if too many remain, they go back to slices), clear weak references and queue releases (section 7), and clear `marking`. Then sweeping proceeds in slices and by allocation, and must finish before the next cycle starts (it took 0.3 to 0.5 ms in total at 180 MB, measured). Termination is guaranteed because each object is scanned at most once per cycle and nothing allocated during the cycle needs scanning.

**Floating garbage and the iOS memory limit.** Black allocation keeps everything allocated during a cycle until the next one, and holes in older pages aren't reused while marking. So the heap peaks at about live + headroom at the end of a cycle, which is what today's collector allows anyway: 361 MB of peak heap at 180 MB live (measured, section 1). The risk on iOS is jetsam, which ends an app that goes over a per-device limit Apple doesn't publish. The runtime therefore asks the system rather than guessing:

- On iOS, each cycle start reads `os_proc_available_memory()` (iOS 13 and later) and lowers the hard limit to the current footprint plus 70% of what it reports, and the goal to half of that room. Headroom shrinks, assist rises (table above), memory stays under the limit.
- On Android, the same from `ActivityManager.getMemoryClass()` passed in by the host at startup, since there is no per-process system call; `onTrimMemory` lowers the goal further.
- A host memory warning (`didReceiveMemoryWarning`, `onTrimMemory`) through a new `vex_memory_pressure(level)` lowers the goal to 1.25× live and starts a cycle at once.
- Pages emptied by the sweep are returned as today (`MADV_FREE_REUSABLE`, which the iOS limit sees at once).

Whether 70% is the right share, and how footprint grows with fragmentation from not reusing holes, are to be measured in the phone soak; neither has a measured number yet.

**Idle time (V-899).** `vx_collect_idle(deadline)` and `runtime.collectIdle` keep their signatures. While a cycle is marking or sweeping, an idle call runs slices until the deadline minus 0.1 ms, without the pause prediction it needs today. With no cycle running, it starts one when the heap is past half its trigger, or runs a minor collection if one is due and predicted to fit. With a UI host calling it every frame, most marking happens between frames.

**Counters.** `runtime.stats()` gains the longest start, slice, end and minor pauses, fallback pauses, and the time spent in slices, so tests can check each one.

### Bounded minor collections

Section 1 measured minor pauses of 22 to 35 ms when many young objects survive. A minor collection in this collector never copies: surviving objects are marked and stay where they are, so "promotion" is marking, and every survivor is promoted after one minor collection (tenuring is already as early as it can be). Its pause is

```
minor pause ≈ stack scan + remembered cards + young survivors × trace rate + sweep of young pages
```

and the survivors term is the one that reached 35 ms, because the young budget today equals the whole heap after the last collection. No minor collection runs while a major cycle is marking: allocation is black then, so everything allocated during the cycle survives it, and the next cycle finds what died (floating garbage, bounded by the headroom).

**Measured trace rate of survivors.** A runtime patched to cap the young budget (`VEX_GC_YOUNG_KB`, a measurement patch, not committed) ran the benchmark at 180 MB live, two runs per cap, M3, load 3 to 4. While the 60 trees are being built nearly every young byte survives, which is the worst case. Minor collections traced survivors at **0.24 to 0.34 ms per MB** (mean 0.24 to 0.32 per run, measured over every minor that kept more than 1 MB):

| Young cap | Minor collections | Longest minor | Majors (in 2000 frames) | Peak heap |
|---|---|---|---|---|
| none (today: equal to the heap) | 14 | 16.2 to 20.0 ms | 1 | 361 MB |
| 16 MB | 131 | 4.0 to 4.5 ms | 8 | 203 MB |
| 8 MB | 279 | 2.1 ms | 0 to 1 | 259 MB |
| 4 MB | 541 | 1.1 ms | 20 | 188 MB |
| 2 MB | 1,065 | 0.53 to 0.56 ms | 60 | 186 MB |

The longest minor grows linearly with the cap, as the formula says. The table also shows a pacing bug a cap would expose: today a major runs after 16 minor collections in which the old objects grew by less than a quarter, so a small nursery runs majors far too often (60 majors with a 2 MB cap). That rule must count bytes allocated, not collections.

**The bound.** The young budget is set at each collection from measured rates, kept per isolate as moving averages that rise at once on a slower sample, like today's `pause_rate`:

```
young_cap = (minor_budget − predicted stack scan − predicted card scan − sweep allowance) / survivor_trace_rate
```

clamped to between 1 MB and 16 MB, with `minor_budget` 3 ms by default so that a minor collection stays under 4.2 ms with margin.

**As built (c1, 2026-12-23, head's decision).** The budget is 2.5 ms. The rates are the **median of the last 8 minor collections** (`VX_YOUNG_WINDOW`), not an average that rises on one slow sample: one preempted or starved collection leaves the young cap as it was, while a slowdown lasting 8 minors moves it within a few collections. The cap is clamped to **2 MB to 16 MB**. A 1 MB floor let a starved process run 59 collections and 3 majors where it ran 8 and 2, through premature promotion. The phone run is the gate for the pause target. If 2 MB misses it there, the floor is revisited with that data.

**The major step (c1, head's decision).** With a capped young budget, a small heap that keeps growing reaches each doubling of its old objects one by one, and took a major at each. A major now needs the old objects to have doubled **and** grown by at least a step: `major_next = max(2 × heap, heap + step)` after each major, with the step 8 MB on desktop and 4 MB on iOS and Android, where memory matters more (`VX_MAJOR_STEP_BYTES`). A 16 MB step kept dead old objects alive long enough to fail the memory tests (TestRemovedElementsAreFreed peaked at 39 MB against its 36 MB bound, and TestMemoryGoesBack failed). A 4 MB step on desktop still left the scaling test lumpy (8.83× in 1 of 3 runs). 8 MB passed both: scaling 6 of 6 at 6.10×, memory 3 of 3. The live heap that the "old objects stopped growing" rule compares against is now recorded at each major, rather than taken as half of `major_next`. Stage (b)'s incremental majors replace this rule. The phone run validates the 4 MB choice. Assuming every young byte survives makes the bound hold whatever the program does. On the M3 that gives about 8 MB with a shallow stack (measured: 2.1 ms longest at 8 MB); a 7 MB stack (1.38 ms scan, measured) brings it to about 4 MB. On a phone 2 to 4 times slower (estimate), 2 to 4 MB.

**The stalled rule backs off (c1, head's decision).** A major also runs once the allocation since the last one reaches a multiple of the live heap while the old objects grew by less than a quarter, so old objects that died are found when the heap stops growing. At about 20 MB live, the capped young budget keeps the old objects within about 5% of the live heap, so this rule fired every 16 × live of allocation and each such major freed about 1 MB: 7 frame-loop majors in 6000 frames where main took 0. Now each stalled major that frees less than an eighth of the old objects doubles the multiple, 16 → 32 → … → 256 (`VX_STALLED_MAX`), and any major that frees at least an eighth sets it back to 16 (`vx_stall_note`). Turning the rule off after an unproductive major was rejected: a large old structure dropped later, with little promotion, would then never be collected. A dropped structure is still freed within the allocation the backed-off rule allows, and its memory goes back (`TestDroppedAfterBackoffIsFreed`, whose planted controls turn the rule off, keep the window from starting again and keep empty pages, and fail). The test fixes the young budget (`VX_TEST_YOUNG_CAP`), since the measured one moves when majors fall and how much the heap holds, and it builds the dropped structure before the live one: under ASan, words in a frame's padding that the frame never writes kept a pointer an earlier call left there, and the same calls for the live data write over them. The rule divides (`alloc / multiple >= live`) and the allocation count saturates, so a 32-bit `size_t` can't wrap. The young budget's samples count the bytes the collection traced, not the heap's growth, and the rates and fixed costs keep separate rings, since rates skip collections with few survivors. Building with `-DVX_GC_LOG` prints a line per collection: why each major ran, the bytes it freed, the threshold and the multiple, and for each minor the bytes promoted and traced. The same workload gave young caps of 4.5 MB in one run and 9.8 MB in another on the same machine: the timing noise the median absorbs, which moves when majors fall but not the rule. Stage (b)'s incremental majors replace this rule too.

**The window starts again when the old objects grew.** The stalled rule compares with the old objects' size at the start of its window, first the heap the last major left. When that major ran before the program built its live data, the old objects are already past 1.25 times that size, and with the 8 MB step the doubling rule is far off too. Before this fix, a dropped structure there was freed only once the old objects reached the step: in one probe (10 MB live, a 4 MB structure dropped, little promotion), after 2.4 to 5.9 GB of allocation. Main, with no step, freed it after 48 MB, because its doubling came at 8 MB and its stalled majors ran every 16 minors. Now, once a window's allocation reaches its threshold while the old objects grew by a quarter or more, the window starts again from their size, without a major (`vx_major_due`). The same probe then backs off as a fresh heap does: the drop is freed after about 1 GB, within the 128-times bound in force (the "stale" case of `TestDroppedAfterBackoffIsFreed`; built with `VX_GC_PLANT_NO_RESTART`, it took 580 MB against a 79 MB bound).

**The steady-state bound.** Under constant accrual of old garbage, the rule settles where a stalled major frees an eighth to a fifth of the old objects, then resets. At 20 MB (14 MB live, about 3.5 MB of old garbage per 460 MB allocated) the multiple cycles 16 → 32 → 64, and the old garbage held stays at most about **1/5 of the live heap** (17.6% to 19.9% freed at each reset, in two of three runs on an M3). When the old objects grow by a quarter or more within a window, as in the third run, whose smaller young cap promoted more, the window restarts and the garbage held is bounded by the doubling-or-step rule instead: the resets there freed 36% to 57% of the old objects. There the doubling-or-step rule bounds it: the old garbage held is at most about one live heap, or the step (8 MB desktop, 4 MB phone) when that is larger. Main's bound was the larger of one live heap and VX_GC_MIN (4 MB), so small heaps hold more than main by up to the step minus 4 MB.

The other terms get bounds of their own:

- **Stack:** linear in the used stack, about 5 MB per ms on the M3 (measured, section 4); subtracted from the cap, as above. A stack so deep that its scan alone passes the budget (about 15 MB on the M3, estimate) can't be bounded by a stop-the-world minor; there, minor collections are skipped and the major collector, which copies the stack, does the work.
- **Remembered cards:** large objects rescan only their written 512-byte cards. If more cards are dirty than the budget allows, the minor collection is skipped and a major cycle starts, which needs no remembered set.
- **Sweep:** only pages that received young objects since the last collection are swept, at most `young_cap / 64 KB` pages plus the partly filled ones they came from. Today's sweep visits every page that isn't full: 1.75 ms of a 1.85 ms minor at 180 MB in section 1, and up to 0.6 ms in the capped runs. A page that a collection marks an object in counts as touched too: a stale stack word can mark a free object, and an untouched page would keep it on its free list, to be handed out marked, as an old object whose young children the next minor frees. Since a touched page may still wait in its kind's queue, a minor rebuilds every queue, putting untouched pages back with their lists as they are (O(pages)). Under VEX_GC_VERIFY, each collection checks the queues: each page in one queue at most once, every queued page in its queue, and no marked object on a free list.

**Alternatives considered.** Copying or parallel promotion needs moving objects or a second thread (section 2 rejects both). Incremental minor collections would need the SATB machinery to run for young objects too; the cap gives the bound with far less code, so incremental minors stay a later option if phone numbers force a cap below 1 MB. Later tenuring (surviving two minors) would need a second mark bit and a copy or a per-object age; it lowers premature promotion but not the pause, so it is not part of this work.

## 7. Weak references and release hooks (P7.4)

Both follow one rule under SATB: **anything the program can reach again through a side table during marking is shaded gray when it is reached, and only the end of a cycle decides what died.**

**Weak references.** A weak reference is a small heap object holding a pointer that the collector doesn't trace (its layout bit is clear), registered in a per-heap weak table.

- **Read barrier.** `get()` while `marking` is set shades the target gray if it isn't marked. Without it, the program could read a target the collector hasn't reached, store it into an object already scanned, drop the weak reference, and the collector would free a live object. The barrier is one test of `marking` (the same byte as the write barrier) and a slow path; it runs only in `get()`, never on ordinary loads.
- **Clearing at the end.** In the end pause, every weak reference whose target is unmarked is cleared. The table is walked in the end pause when it is small (under 10,000 entries, an estimate to tune) and otherwise in slices after marking has ended but before sweeping can reach a target's page: a page holding weak targets isn't swept until its references are cleared, and `get()` on a not-yet-cleared reference whose target is unmarked returns nil, since marking is over and the target is dead.
- **Minor collections** clear references to unmarked young objects, in their own pause (bounded by the young weak references, which are counted).
- **Objects allocated during a cycle** are black, so a weak reference to one survives that cycle.

**Release hooks** (`extern type ... release "fn"`) use the per-heap resource table, which is weak today.

- **Lookup is a weak read.** When C hands back a pointer and the table returns the object that already owns it, that lookup shades the object gray during marking, as `get()` does. Otherwise a C pointer could bring back an object the collector was about to release, and its release function would run on a pointer still in use.
- **Release at the end.** After marking ends, unmarked table entries are removed and their pointers queued, in the end pause or in slices like weak references; the queue runs after the cycle on the isolate's thread, as today. `close()` during marking releases at once and clears the pointer, as today.
- **No finalizers on Vex objects and no resurrection:** release functions get only the C pointer.

**Tests.** P7.4's acceptance (a cache in a real program) runs under the incremental stress mode, so `get()` lands in the middle of cycles; a planted removal of the read barrier must make the verifier's liveness check fail.

## 8. Test plan

1. **Pause benchmark and CI gate (P9.10).** `bench/micro/gc_pause.vx`: the frame loop of appendix A at 20, 60 and 180 MB live, plus three adversarial cases: one large list of pointers that frames write to, many paused tasks, and a 50,000-frame recursion. It prints per kind of pause the count, median, p99 and longest, and fallback pauses. On CI runners, which are noisy, the gate checks counted work rather than time, as the lexer check does since dce9864: the most bytes scanned in any one pause, the most objects scanned by the end pause, and zero fallback pauses; time-based gates run on the owner's Mac and phone: longest pause under 4.2 ms at 180 MB.
2. **Barrier completeness and verifier.** The site test, codegen test and pairing assert of section 3 in every run from stage (a); `VEX_GC_VERIFY` with the three SATB checks, run over every golden test together with the incremental stress mode, plus a negative control with one barrier removed, which must fail.
3. **Stress.** `VEX_GC_STRESS` in both modes over `tests/run`, the net, HTTP, MQTT, maps and C-library tests that already use it, and isolates moving results during a cycle.
4. **Sanitizers.** AddressSanitizer and UndefinedBehaviorSanitizer runs of the golden tests under stress (the scan functions already opt out of AddressSanitizer). ThreadSanitizer only for isolate handoff, since the collector stays on one thread.
5. **Soak.** 30 minutes of the frame loop at 180 MB with random mutation, on macOS and on the Android phone: no fallback pause, no verifier failure, peak memory within 10% of today's.
6. **Per platform.** macOS (M3); Linux and Windows through CI and the Windows machine; iOS on the shared temporary simulator for correctness only, since simulator timing says nothing about a device; **Android on the owner's phone (RZCY21QK7MA)** under its device lock for real arm64 timing. The phone numbers decide whether the slice budget and nursery cap hold on mobile.
7. **Microcontrollers.** `tests/mcu` unchanged, on the stop-the-world build.

## 9. Risks, open questions and staging

### Risks

1. **A missed barrier frees a live object.** That is memory corruption, found late. The verifier, the static check and the incremental stress mode over every test are the defence; stage (a) lands them before any behaviour changes.
2. **Runtime bulk operations.** 34 `vx_remember`, 8 `memmove`, 99 `memcpy` and 9 `vx_realloc` calls in `vexrt.h` need a barrier or an `atomic` note; the site test of section 3 makes a missed one fail, but only if the note on each is true.
3. **Phone speed is unknown.** Every phone number in this note is an estimate. If marking on a mid-range phone is 4 times slower than the M3, cycles last several seconds and depend on idle time to finish without fallback pauses.
4. **Memory during a cycle.** Black allocation and no hole reuse grow the heap until the cycle ends; iOS kills apps over their memory limit. Peak heap at 180 MB live is 361 MB today (measured); the soak must show no growth beyond it.
5. **Schedule.** P7.3 can't be accepted by Jan 9 (see staging). Holidays, the merge freeze rules and phone time can move every date after (a).
6. **Floating garbage and early promotion.** Everything allocated during a cycle survives it and becomes old. A UI that allocates heavily during long cycles keeps more memory until the next major cycle.
7. **Marking speed varies.** The 2.7 to 4.1 MB/ms rate is for a tree of 24-byte nodes; lists of mixed objects may differ in either direction.

### Open questions for the head of development

1. Is the 4.2 ms target the longest single pause, or total collector time per frame? This note assumes the longest pause, with a 1 ms default slice.
2. Should the target be measured on the Android phone only, or is an iOS device needed before 1.0? No iOS device is available to this project now.
3. Is the hard-limit fallback (section 6: a synchronous finish of at most a full mark, counted, reported and failing CI) acceptable, or must the collector throttle allocation without limit and risk running out of memory instead?
4. Does the host's memory-pressure call (`vex_memory_pressure(level)`, section 6) belong in this task or in the framework's?
5. Do you accept the moved dates: Jan 16 for the flagged collector, Jan 27 at the earliest for the default?

### Staging

Each stage is its own PR and leaves `main` working; today's collector stays the default until stage (d).

| Stage | Content | Merged by | Done when |
|---|---|---|---|
| M0 | This design approved | Dec 19 | Head's approval on the PR |
| (a) Barriers and verifier, no behaviour change | `vx_pre_write`, `VX_STORE`, `vx_pre_write_range`; every codegen site through one helper; the runtime sites annotated; completeness checks 1 to 3 of section 3 (site test, codegen test, pairing assert); `bench/micro/gc_pause.vx`; phase counters in `runtime.stats()`. `marking` is never set, so the barrier's slow path never runs | Dec 30 | Full suite, golden tests under `VEX_GC_STRESS` and `VEX_GC_VERIFY`, sanitizers green on macOS, Linux and Windows; the real barrier (not the measurement patch) re-measured on the benchmark suite on a quiet machine, at least 10 runs per benchmark, with a geomean slowdown of at most 3% and no benchmark above 6%. **Soaked** on `main` until Jan 6: every CI run green, pairing assert never fires |
| (c) Bounded minor collections | Measured young cap (section 6), byte-based major trigger in place of the 16-minor rule, young-page sweep, large-object cards, mark epochs | Jan 8 | Longest minor under 3 ms at 180 MB on the M3 in the benchmark, including the build phase; minor pauses measured on the Android phone (RZCY21QK7MA) at 20, 60 and 180 MB live, so the young cap is checked on real arm64 before (b) builds on it; no more majors than today in the frame loop; all suites green under stress and verify |
| (b) Incremental majors behind `VEX_GC_INCREMENTAL=1` | Black allocation, stack copy, slices, assist and the soft and hard limits, end pause, lazy task stack scans, idle slices, weak references and release hooks (P7.4), verifier checks 1 to 3 and the incremental stress mode | Jan 16 | With the flag: longest pause under 4.2 ms at 180 MB on the M3, no fallback pauses in the benchmark; the negative control fails as it should; golden tests green under incremental stress and verify |
| (d) On by default | Flip the default; keep the flag to turn it off | Jan 27 at the earliest | Stress, AddressSanitizer and UndefinedBehaviorSanitizer suites green with the flag on; macOS soak and **the phone suite and soak on the Android phone** green; phone pause numbers recorded; head's approval |

(c) is listed after (b) as the head asked, but it doesn't depend on (b) and is smaller, so it is built first, during the soak of (a).

**Jan 9 does not fit.** By Jan 9 stages (a) and (c) can be merged, which bounds minor collections and puts every barrier in place, but major collections stay stop-the-world (44 to 66 ms at 180 MB) until (b). P7.3's acceptance, a pause under 4.2 ms at 180 MB, can first be shown on the Mac with the flag on around Jan 16, and on the phone only after (b) lands and a phone slot is free (P7.1 shares the device). This plan proposes moving P7.3's due date to Jan 16 for the flagged collector and Jan 27 for the default, with P7.4 going in with (b). The dates assume one engineer working through the holidays and no merge freeze that blocks (a); each slip of review or phone time moves (d) by the same amount.

## Appendix A: the pause benchmark

```swift
// Holds a live heap of N 3 MB trees, then runs frames that each allocate
// short-lived trees and write young nodes into old ones, and records the
// pause of every collection, minor or major.
import "vex:os"
import "vex:runtime"
import "vex:time"

struct Node {
    left: Node?
    right: Node?
    value: int
}

fn build(depth: int) -> Node {
    if depth == 0 {
        return Node(left: nil, right: nil, value: 0)
    }
    return Node(left: build(depth - 1), right: build(depth - 1), value: depth)
}

fn check(node: Node) -> int {
    var count = 1
    if let l = node.left {
        count += check(l)
    }
    if let r = node.right {
        count += check(r)
    }
    return count
}

fn sorted(xs: [int]) -> [int] {
    var a = xs
    a.sort()
    return a
}

fn main() {
    let args = os.args()
    let trees = int(args[0])
    let frames = int(args[1])
    var live: [Node] = []
    for _ in 0..trees {
        live.push(build(16))
    }
    var minors: [int] = []
    var majors: [int] = []
    var seed = 12345
    var sum = 0
    for f in 0..frames {
        let before = runtime.stats()
        for _ in 0..16 {
            sum += check(build(10))
        }
        for _ in 0..64 {
            seed = (seed * 1103515245 + 12345) % 2147483648
            let t = live[seed % trees]
            if seed % 2 == 0 {
                t.left?.left = build(2)
            } else {
                t.right?.right = build(2)
            }
        }
        let after = runtime.stats()
        let d = after.since(before)
        if d.collections == 1 {
            if d.majorCollections == 1 {
                majors.push(after.lastPauseNs)
            } else {
                minors.push(after.lastPauseNs)
            }
        }
    }
    let t0 = time.nanos()
    runtime.collect()
    let forced = time.nanos() - t0
    let s = runtime.stats()
    let mi = sorted(minors)
    let ma = sorted(majors)
    println("trees {trees} live_mb {s.liveBytes / 1048576} collections {s.collections} majors {s.majorCollections}")
    if mi.len > 0 {
        println("minor n {mi.len} p50_us {mi[mi.len / 2] / 1000} max_us {mi[mi.len - 1] / 1000}")
    }
    if ma.len > 0 {
        println("major n {ma.len} p50_us {ma[ma.len / 2] / 1000} max_us {ma[ma.len - 1] / 1000}")
    }
    println("forced_major_us {forced / 1000} max_pause_us {s.maxPauseNs / 1000} sum {sum % 7}")
}
```

The forced collection's time includes `runtime.collect()`'s stack clearing and is measured around the call, so it may exceed the collector's own pause figure slightly. Frames in which more than one collection ran are not recorded.
