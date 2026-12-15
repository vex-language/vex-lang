# Bounded-pause collector

Status: proposal for review, 2026-12-15. Backlog V-900 (plan task P7.3); weak references are V-928 (P7.4). Design approval due 2026-12-19, build due 2027-01-09.

A frame at 120 Hz lasts 8.3 ms, and [frame safety](frame-safety.md) leaves Vex about 3 ms of it on the main thread. Today's collector stops the program for a whole major collection, which this note measures at about 64 ms with 180 MB live on an Apple M3. The target is a pause under **4.2 ms at 180 MB live heap** on iOS and Android (arm64) first, desktop second.

This note recommends **incremental snapshot-at-the-beginning (SATB) marking on the isolate's own thread**, with an object-granularity deletion barrier placed at the store sites that already call `vx_remember`, black allocation through fresh pages, a stack snapshot taken by copying, and three fixes that bound minor collections. The [memory design](memory.md) describes the collector this builds on.

Every number in this note is labelled **measured** (with the command that produced it) or **estimate**. Nothing here has been measured on a phone yet.

## 1. The current collector and its pauses

The collector lives in `compiler/codegen/runtime/vexrt.h` (`vx_collect_now` and the functions before it). In short:

- **One heap per isolate.** The heap is a thread-local `vx_heap`, and each isolate is one thread, so a collection never stops another isolate and needs no locks or handshakes.
- **Stop the world, mark and sweep, non-moving.** Small objects live in 64 KB pages of one size class and one layout; large ones have a header.
- **Roots.** The current stack and callee-saved registers (spilled by `setjmp`) are scanned conservatively, as are the stacks of paused tasks and, once their iterator is marked, paused generators. Globals, constants and runtime roots are read precisely through `vx_root` tables.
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
2. **Minor pauses are not bounded either.** The young budget equals the heap after the last collection, so a minor collection may trace up to that many bytes of young survivors: 21 to 35 ms when it ran just after the trees were built. In the steady state the largest part is the sweep, which visits every page that isn't full, old or young (1.75 ms at 180 MB).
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

Run-to-run noise on this machine is about ±2%. The store test costs between nothing and about 3.6% (measured); the allocation-path test is why black allocation goes through fresh pages instead. While a cycle runs, the program also pays for slow paths and slices; that cost depends on how many old objects a frame writes, and is to be measured by the benchmark in section 8 (no estimate yet).

### Proving no store is missed

`VEX_GC_VERIFY=1` today copies the old objects after each collection and fails the next minor collection if an old object changed to point at a young one without being remembered. It gains three SATB checks, all debug-only and slow:

1. **Snapshot completeness.** At the start of a cycle, copy every pointer-holding object and the root set. At termination, trace the *copy* from the copied roots, and fail if any object reachable in the snapshot isn't marked. A missing pre-write barrier shows up as exactly this, with the object and the old pointer named.
2. **Barrier order.** At termination, every object that changed in a pointer word since the snapshot must have its scanned bit set from the barrier or from the work list *before* it changed; the verifier keeps a per-object "scanned at" sequence number to tell.
3. **Liveness at the end.** Trace from the current roots stop-the-world and fail if anything reachable is unmarked (catches mistakes in black allocation and lazy stack scans).

`VEX_GC_STRESS` gains an incremental mode: start a cycle every N allocations and run a slice of one object per allocation, which makes every store land in the middle of a cycle. The golden tests already run under `VEX_GC_STRESS` and `VEX_GC_VERIFY`, so every program in `tests/run` becomes a barrier test. A planted bug (one barrier removed from list element set) must make the verifier fail: the negative control.

A static check backs this up: a Go test over the generated C of every test program fails on an assignment through `->` or `*` to a pointer-typed heap location that isn't inside `VX_STORE` or after a `vx_pre_write`, and the runtime's own stores are listed in one table reviewed with the change.

## 4. Root scanning and stacks

**Stacks stay conservative; objects stay precise.** The reasons in memory.md still hold: precise stacks need a shadow stack (13 to 27% measured) or stack maps a C compiler doesn't give, and a non-moving collector gains nothing from them.

**The start of a cycle** (a pause) does:

1. Spill registers with `setjmp` and **copy the used part of the current stack** into a buffer. Copying is a `memcpy`; scanning the copy happens in slices. The copy *is* the snapshot, so SATB holds for it, and a deep stack costs a copy instead of a scan in the pause. At memory bandwidth of 10 GB/s or more, 1 MB takes about 0.1 ms (estimate; to be measured).
2. Scan globals and constants precisely, and the runtime roots (`vx_kept`, `vx_thrown`, the main future, timers, waiting futures, signal and descriptor waiters). These are small.
3. Flip the mark epoch, drop the allocation ranges (black allocation), set `marking`.

**Paused task and generator stacks** are not scanned in the start pause. A paused task can't change its stack until it runs again, so each one is scanned either by a slice or, at the latest, by the resume path (`vx_resume`) just before it runs. A generator's stack is scanned once its iterator is marked, as today, and also at resume. The pause therefore doesn't grow with the number of tasks.

**Threads.** One mutator thread per heap, so there is nothing to stop. C threads may not call into a Vex isolate except through the existing callback queue, which runs on the isolate's thread.

**Deep stacks.** The copy is linear in the used stack. Today a 50,000-frame recursion scanned in 0.37 to 0.61 ms (measured, two runs). The platform limits the stack: 8 MB on the macOS and Android main threads by default, 4 MB for Vex task stacks (`VX_TASK_STACK`), and 512 KB for iOS secondary threads (platform defaults, not measured). A full 8 MB copy is about 1 ms (estimate), within the budget. A stack beyond a set size (default 2 MB) is copied in the start pause and its scan is spread over slices like any other work.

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

- Every live pointer is on the stack or in a register at each call into the runtime; no pointer is hidden by tagging, compression or arithmetic that moves it outside its object (an interior pointer is fine).
- Pointer stores into heap objects go through the barrier calls, with the value computed first.
- If a backend ever wants precise stacks (for example to move objects), LLVM statepoints can produce stack maps; the runtime reserves a per-frame scan hook whose default is the conservative scan. Nothing in this design requires it.

The verifier checks heap state, not generated code, so the same `VEX_GC_VERIFY` and stress runs prove a new backend's barrier coverage.

## 6. Pacing and heuristics

**Slices.** Marking runs in slices with a time budget, default **1 ms** (`VEX_GC_SLICE_US` to change it), checking the clock every 256 objects or 64 KB scanned. The 4.2 ms target is the ceiling for the longest pause of any kind, including the start and the end of a cycle and minor collections; the default slice keeps most of a 120 Hz frame for the program.

**Starting a cycle.** A major cycle starts early enough to finish before the heap reaches its goal (today's "old objects doubled", that is, twice the live heap after the last major). With the marking rate measured in the previous cycle (bytes scanned per ns, kept like today's `pause_rate`), the expected mark work is about the live heap; the cycle starts when the headroom left is the allocation expected while that work is done at the slice budget, plus a margin.

**Allocation assist.** Each 64 KB allocated while marking (on the slow path, which runs once per page anyway) does `scan_remaining / headroom_remaining × 64 KB` of scan work, capped by the slice budget. At 180 MB on the M3: about 63 ms of marking (measured) against 180 MB of headroom is 0.35 ms of marking per MB allocated (estimate); the benchmark's 0.8 MB per frame then costs about 0.3 ms per frame, and a cycle lasts about 225 frames, or 1.9 s at 120 Hz (estimates). A phone 2 to 4 times slower (estimate, unmeasured) gives 0.6 to 1.2 ms per frame.

**When the program outruns the collector.** If the heap reaches its goal with marking unfinished, slices may grow up to the 4.2 ms ceiling; at a hard limit (default: goal plus half again) the cycle finishes stop-the-world. Such a finish is counted in `runtime.stats()` as a *fallback pause*, and the CI benchmark fails on any.

**Ending a cycle.** The end pause runs once the work list and the barrier log are empty or predicted to drain within the budget: drain them, scan any task stacks not yet scanned (each scan is bounded; if too many remain, they go back to slices), process weak references and the resource table, and clear `marking`. Then sweeping proceeds in slices and by allocation, and must finish before the next cycle starts (it took 0.3 to 0.5 ms in total at 180 MB, measured).

**Minor collections.** None run while a major cycle is marking: allocation is black, so everything allocated during the cycle survives it and is found by the next one (floating garbage, bounded by the headroom). Between cycles they stay stop-the-world, now bounded:

- the young budget is capped so that the predicted minor pause (a measured rate per surviving byte, times the young budget, plus the remembered cards) fits the budget, between 2 MB and 16 MB (estimate: 8 MB on the M3 at the measured 0.35 ms/MB if every young byte survived, 2.8 ms; typical frames retain a few percent);
- the sweep visits only pages that received young objects since the last collection, not every partly used page (1.75 ms of the 1.85 ms steady minor at 180 MB was the sweep, measured);
- remembered large objects rescan only their written cards.

**Heap growth.** The goal stays twice the live heap after a major cycle, with today's hysteresis for returning pages. A memory warning from the host (iOS `didReceiveMemoryWarning`, Android `onTrimMemory`) should lower the goal and start a cycle; the host API for this is an open question below.

**Idle time (V-899).** `vx_collect_idle(deadline)` and `runtime.collectIdle` keep their signatures. While a cycle is marking or sweeping, an idle call runs slices until the deadline minus 0.1 ms, without the pause prediction it needs today. With no cycle running, it starts one when the heap is past half its trigger, or runs a minor collection if one is due and predicted to fit. With a UI host calling it every frame, most marking happens between frames.

**Counters.** `runtime.stats()` gains the longest start, slice, end and minor pauses, fallback pauses, and the time spent in slices, so tests can check each one.

## 7. Weak references (P7.4)

A weak reference is a small heap object holding a pointer that the collector doesn't trace (its layout bit is clear), registered in a per-heap weak table like the resource table.

- **Clearing.** After marking, a weak reference whose target is unmarked is cleared. Major cycles clear in the end pause when the table is small, otherwise in slices before sweeping reaches the target's page; a page holding weak targets isn't swept until its references are cleared. Minor collections clear references to unmarked young objects.
- **Reads while marking.** Reading a weak reference during a cycle must mark its target (shade it gray) when the target isn't marked yet; otherwise the program could store the only strong reference into an already scanned object and the collector would free a live object. This read barrier runs only inside `WeakRef.get` (or whatever the P7.4 syntax names it), not on ordinary loads.
- **Resurrection.** None: there are no finalizers on Vex objects; `extern type` release functions run after the cycle on C pointers, never on Vex objects.
- **Tests.** P7.4's acceptance (a cache in a real program) runs under the incremental stress mode, so reads land in the middle of cycles.

## 8. Test plan

1. **Pause benchmark and CI gate (P9.10).** `bench/micro/gc_pause.vx`: the frame loop of appendix A at 20, 60 and 180 MB live, plus three adversarial cases: one large list of pointers that frames write to, many paused tasks, and a 50,000-frame recursion. It prints per kind of pause the count, median, p99 and longest, and fallback pauses. On CI runners, which are noisy, the gate checks counted work rather than time, as the lexer check does since dce9864: the most bytes scanned in any one pause, the most objects scanned by the end pause, and zero fallback pauses; time-based gates run on the owner's Mac and phone: longest pause under 4.2 ms at 180 MB.
2. **Barrier verifier.** `VEX_GC_VERIFY` with the three checks of section 3, run over every golden test together with the incremental stress mode, plus a negative control with one barrier removed, which must fail.
3. **Stress.** `VEX_GC_STRESS` in both modes over `tests/run`, the net, HTTP, MQTT, maps and C-library tests that already use it, and isolates moving results during a cycle.
4. **Sanitizers.** AddressSanitizer and UndefinedBehaviorSanitizer runs of the golden tests under stress (the scan functions already opt out of AddressSanitizer). ThreadSanitizer only for isolate handoff, since the collector stays on one thread.
5. **Soak.** 30 minutes of the frame loop at 180 MB with random mutation, on macOS and on the Android phone: no fallback pause, no verifier failure, peak memory within 10% of today's.
6. **Per platform.** macOS (M3); Linux and Windows through CI and the Windows machine; iOS on the shared temporary simulator for correctness only, since simulator timing says nothing about a device; **Android on the owner's phone (RZCY21QK7MA)** under its device lock for real arm64 timing. The phone numbers decide whether the slice budget and nursery cap hold on mobile.
7. **Microcontrollers.** `tests/mcu` unchanged, on the stop-the-world build.

## 9. Risks, open questions and build plan

### Risks

1. **A missed barrier frees a live object.** That is memory corruption, found late. The verifier, the static check and the incremental stress mode over every test are the defence; the build plan puts them first.
2. **Runtime bulk operations.** The 34 runtime sites and every `memmove` or `realloc` of pointer buffers in `vexrt.h` (about 12,400 lines) need review; a missed one is risk 1.
3. **Phone speed is unknown.** Every phone number in this note is an estimate. If marking on a mid-range phone is 4 times slower than the M3, cycles last several seconds and depend on idle time to finish without fallback pauses.
4. **Memory during a cycle.** Black allocation and no hole reuse grow the heap until the cycle ends; iOS kills apps over their memory limit. Peak heap at 180 MB live is 361 MB today (measured); the soak must show no growth beyond it.
5. **Schedule.** Three weeks over the holidays, and the merge freeze rules still apply. The build plan keeps today's collector behind a flag so a slip ships nothing broken.
6. **Floating garbage and early promotion.** Everything allocated during a cycle survives it and becomes old. A UI that allocates heavily during long cycles keeps more memory until the next major cycle.
7. **Pointer-dense heaps mark slower.** The 2.9 MB/ms rate is for a tree of 24-byte nodes; lists of mixed objects may differ in either direction.

### Open questions for the head of development

1. Is the 4.2 ms target the longest single pause, or total collector time per frame? This note assumes the longest pause, with a 1 ms default slice.
2. Should the target be measured on the Android phone only, or is an iOS device needed before 1.0? No iOS device is available to this project now.
3. Is a stop-the-world fallback acceptable at all (counted and reported), or must the collector throttle allocation instead?
4. Should hosts get a memory-pressure call (`vex_memory_pressure(level)`), and does it belong in this task or the framework's?
5. May the new collector ship behind a flag (default off) on Jan 9 if the phone soak isn't green, with the default flipped later?
6. The decisions log row for V-899 (2026-12-05) says "Bounding the pauses themselves is V-897"; V-897 is optional-chain assignment. It should read V-900. Fix in this PR or separately?

### Build plan (to 2027-01-09)

| Milestone | Date | Content | Done when |
|---|---|---|---|
| M0 | Dec 19 | This design approved | Head's approval on the PR |
| M1 | Dec 23 | Pause benchmark in `bench/micro`; phase counters in `runtime.stats()`; bounded minor collections (young cap, young-page sweep, large-object cards); mark epochs | Minor pauses under 4.2 ms at 180 MB on the M3; all suites green under stress and verify |
| M2 | Dec 30 | `vx_pre_write`, `VX_STORE`, every codegen and runtime site; verifier checks 1 to 3; incremental stress mode; marking in slices with a stop-the-world end, behind `VEX_GC_INCREMENTAL` | Golden tests green under incremental stress and verify; negative control fails as it should |
| M3 | Jan 6 | Black allocation, stack copy, lazy task stack scans, pacing and assist, idle slices, weak references (P7.4) | 180 MB benchmark: longest pause under 4.2 ms on the M3, no fallback pauses; sanitizers green; macOS soak green |
| M4 | Jan 9 | Phone measurement and soak on the Android phone; Linux and Windows; docs (`memory.md`, `SYNTAX.md` for weak references); decide the default | Phone numbers recorded; head decides the default with open question 5 |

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
