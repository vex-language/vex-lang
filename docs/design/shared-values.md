# Shared values across isolates

Status: proposal, 2026-12-04; Phase 1 (V-891) built 2026-12-05. Backlog V-891 to V-894.

A UI framework on Vex wants big list diffs and JSON decoding off the main thread, so that scrolling, animation and typing stay smooth. [Isolates](../SYNTAX.md#isolates) give it other cores, but every value that crosses between them is deep-copied: the sender encodes it into a byte buffer and the receiver decodes it into its own heap (`vx_enc_*` and `vx_dec_*` in `vexrt.h`). This note measures what that costs today, then proposes how to move results and share immutable data without copying, in phases ordered by what each buys.

## Measurements

`bench/micro/isolates.vx`, built with `vex build` (release, `-O3`) on an Apple M3 (8 cores, 16 GB), macOS 26.4, Apple clang 21. Each line is the median of 31 runs, and the table gives the median of three such medians. A major collection runs before each timed run. Other builds were running on the machine (load average 9 to 40), so read the numbers as ±30%.

| | What | Time |
|---|---|---:|
| a | `isolate.run` round trip, trivial closure (thread start, fresh heap, result message) | 24 µs |
| a | Same round trip to a worker that keeps running, over two channels | 10 µs |
| b | 10,000 inline structs (`@valueStruct Item { id, title, done, pinned }`), there and back with `isolate.run` | 672 µs |
| b | The same as heap structs (one `var` field), there and back | 2.46 ms |
| b | One copy, inline structs (channel send and receive on one isolate: encode plus decode) | 296 µs |
| b | One copy, heap structs | 623 µs |
| b | `items.copy()` on one isolate, for reference | 10 µs |
| c | Keyed diff of two 10,000-item lists (map by id, longest increasing run for moves; 1,548 edits) on main | 1.96 ms |
| c | The same diff through `isolate.run`, both lists copied in, edits copied back | 2.79 ms |
| c | of which main is busy encoding both lists when `isolate.run` is called | 233 µs |
| c | of which copying the 1,548 edits costs, there and back | 75 µs |
| d | Decoding 1.17 MB of JSON into 10,000 `Post` structs (6 fields, 3 strings) on main | 11.0 ms |
| d | The same decode in `isolate.run`, posts copied back | 14.8 ms |
| d | of which main is busy encoding the text when `isolate.run` is called | 107 µs |
| d | One copy of the 10,000 decoded posts | 1.25 ms |
| e | 1 MB string sent with `isolate.run`, int back | 215 µs |
| e | 1 MB string there and back | 540 µs |
| e | 1 MB `Bytes` there and back | 571 µs |
| e | One copy of a 1 MB string (channel, one isolate) | 160 µs |
| e | `big.toBytes()` on main, one 1 MB allocation and copy, for reference | 124 µs |

What they say:

- **Isolates already take most of the work off the main thread.** With `isolate.run`, main is busy only encoding the inputs and decoding the result. For the JSON decode that is about 0.1 ms of text plus about half of a 1.25 ms copy of the posts, so roughly 0.75 ms instead of 11 ms. For the diff it is 0.23 ms plus about 0.04 ms, against 1.96 ms. A 120 Hz frame has 8.3 ms.
- **The copies are now the main thread's whole cost, and they grow with the data.** One copy runs about 30 ns per inline struct, 60 ns per heap struct and 125 ns per decoded post. For the inline structs that is 30 times slower than `copy()` on one isolate, because every element is written to a buffer and read back, each string is allocated again, and each heap object is looked up in an identity hash table. 100,000 posts would put about 6 ms of decoding on main at the end of every refresh.
- **Large flat data pays mostly for fresh memory.** One 1 MB copy takes 160 µs, and allocating and filling 1 MB on one isolate already takes 124 µs. A 1 MB `memcpy` alone takes a few tens of microseconds, so most of the time is likely page faults on fresh memory (objects of 1 MB or more get their own mapping), which an O(1) send avoids along with the copy.
- **The round trip doesn't matter at this size.** 10 to 24 µs per job is small next to the copies. Starting a thread costs about 14 µs more than a running worker, which matters only for many tiny jobs, and a pool of workers already fixes that.
- **The worker's own decode was 10 to 30% slower than main's here**, which is within the noise of this machine. A separate run without `runtime.collect()` showed the two equal. `VEX_GC_STATS` shows decoding allocates roughly 15 to 20 MB for 1.17 MB of JSON and runs at about 100 MB/s. Speeding up `json.decode` would help both sides more than any change to copying, but it is outside this note.

## Goals

1. The main isolate doesn't pay per element for a result computed elsewhere: a decoded feed or a diff arrives in time that doesn't grow with its size.
2. Large immutable data, such as a long list, a JSON text or an image's bytes, can be sent to any number of isolates in O(1) and read in place.
3. Errors appear at compile time. A value that can be read from several isolates can't be changed, and the compiler says so where the change is written, not at run time.
4. Reading a shared value costs the same as reading a local one: no atomic operations and no barriers on loads.
5. No change to how existing programs behave: copying stays the default, and nothing a program has is frozen behind its back.

## Prior art and what to take from it

- **Dart.** Since Dart 2.15, isolates spawned from one another form an isolate group that shares one heap and collector, so a message is copied inside that heap without being serialized. `Isolate.exit(port, value)` ends the isolate and hands `value` over without copying it, and `Isolate.run` (Flutter's `compute`) returns its result that way. Deeply immutable objects such as strings are passed by reference within the group, and `TransferableTypedData` moves byte buffers. Inputs are still copied. *Take:* moving the result of a worker that is about to end is cheap and invisible, and it covers the most common case.
- **Kotlin/Native's frozen objects.** Its first memory model allowed sharing across threads only for frozen objects. `freeze()` froze the whole graph reachable from an object, and changing a frozen object threw `InvalidMutabilityException` at run time. It was dropped: the new memory model, with one shared heap and a tracing collector, became the default in Kotlin 1.7.20, and freezing was deprecated. Freezing spread to everything an object reached, including objects captured by a lambda, so code far away started throwing; the error came at run time, a long way from its cause; and every library, coroutines first, needed a separate freeze-aware version. *Take:* never freeze a program's own objects in place or transitively, and make immutability part of the type, so a mistake is a compile error.
- **Swift.** `Sendable` is checked at compile time. Value types are Sendable when their parts are, actors guard mutable state, and Swift 6's region-based isolation lets a non-Sendable value be passed with `sending` when the compiler proves nothing else still refers to it. Its ARC updates counts atomically on every retain and release, a cost the optimizer works to remove. *Take:* a compile-time "can cross" marker, and a move as an alternative to a copy. Avoid counting on every copy of a reference.
- **Rust `Arc<T>`.** One atomic count per allocation, changed only by `clone` and `drop`. Borrowing `&T` out of an `Arc` is free, and `Sync` plus shared references make data races a type error. *Take:* counts change only when a reference crosses or dies, never when it is read.

## Design

### Phase 1: move `isolate.run` results instead of copying them

An isolate started by `isolate.run` ends as soon as it returns, so its result needs no copy. The worker runs a major collection with the result as its only root, frees its empty pages, and hands the remaining pages and large objects to the waiting isolate. That isolate adds them to its page table, large-object list and chunk list as old, marked pages, and they are swept at its next major collection like any other.

- The adopted objects point only at each other and at static data such as enum cases and literals, never at the receiver's young objects, so they need no remembered-set entries. They are marked, so minor collections skip them.
- A page keeps its layout in its header, so pages can change heaps without changing their layout. They join the receiver as full pages and return to its free lists when swept.
- The receiver's cost is proportional to the number of pages: 10,000 posts fill about 50 pages of 64 KB, a few microseconds. The worker's collection runs on the worker's thread.
- Thrown errors are moved the same way. `isolate.spawn` and channels keep copying, since their isolates go on running.
- This is invisible to programs: the result is an ordinary value in the receiver's heap.

As built, a walk generated for the result's type runs on the worker after its collection. It thaws frozen lists, maps and sets and clears lazy fields, so the receiver sees what a copy gives, and notes each channel value, which the receiver replaces with its own value of that channel. The result is copied as before when the worker still has tasks, callbacks or receives pending, when the walk reaches a list, map or object outside the worker's heap, such as a constant the main isolate built, or a map keyed by values holding channels. Chunks with nothing live are unmapped by the worker rather than handed over, and the receiver unmaps a chunk once all its pages have been released, so adopted chunks don't pile up.

`bench/micro/isolate_move.vx` times what main pays to take in a result that is already waiting, against `VEX_ISOLATE_COPY=1`, on the machine above with a load average near 20 (medians of 21 runs):

| Result | Copied: main busy | Moved: main busy | Objects main allocates, copied |
|---|---:|---:|---:|
| 10,000 inline structs | 226 µs | 8 µs | 10,003 |
| 10,000 heap structs | 309 µs | 9 µs | 20,013 |
| 10,000 posts decoded from 1.1 MB of JSON | 582 µs | 13 µs | 40,013 |
| A 1 MB string | 199 µs | 7 µs | 1 |
| 1 MB of `Bytes` | 247 µs | 9 µs | 3 |

Moved, main allocates nothing for the result. The round trip doesn't shrink as much, and for small heaps can grow, since the worker's last collection takes the place of encoding.

### Phase 2: large strings and `Bytes` in counted buffers

Strings never change, and a frozen `Bytes` can't either, so their storage can be shared. From 64 KB up, string text and frozen `Bytes` data live in a buffer outside every heap, with an atomic reference count and the allocation's length. A message carries the pointer and adds one to the count, so sending 1 MB takes the same time as sending 8 bytes.

- Each isolate that holds a buffer keeps one entry for it in its large-object index, the sorted table the collector already searches with a binary search for pointers outside its pages. A pointer into the buffer, including a slice of the text from the stack, marks that entry. When a sweep finds an entry unmarked, it subtracts one from the count, and the last isolate to drop the buffer frees it.
- `Bytes` get `freeze()` and `isFrozen` like lists. Sending unfrozen `Bytes` still copies them, since the sender may change them.
- C can read a buffer in place, from any thread, while the call that passed it is running. `vex_shared_retain(p)` and `vex_shared_release(p)` keep it longer, for example for a decoder thread or a GPU upload.

### Phase 3: `Shared<T>` and `share(x)`

`share(x)` copies `x` once into a shared region and returns a `Shared<T>`. The region can be sent to any isolate in O(1) and read in place, and it can't be changed by anyone.

```swift
import "vex:isolate"

async fn refresh(text: string, current: Shared<[Post]>) throws -> Shared<[Post]> {
    let feed = try await isolate.run(fn() throws -> Shared<[Post]> {
        return share(try json.decode<[Post]>(text))
    })
    let ops = await isolate.run(fn() -> [Op] { return diff(current, feed) })   // nothing copied in
    apply(ops)
    println(feed[0].title, feed.len)        // read in place
    feed[0].title = "x"                     // error: can't change a shared value
    var mine = feed.copy()                  // [Post]: a deep copy into this isolate's heap
    return feed
}
```

**What can be shared.** `T` must be shareable: numbers, bools, strings, `Bytes`, enums, records and optionals of shareable types, value structs, lists, maps and sets of shareable types, structs whose fields are all shareable, and `Shared<U>`. Functions, futures, tasks, streams, C handles and interface values can't be shared, which is a compile error at `share`, as it is today for isolate messages. Channels may be allowed later, since they are already counted.

**Read-only by type.** Reading a `Shared<T>` gives back shared values: indexing a `Shared<[Post]>` gives a `Shared<Post>`, a field of a heap type gives `Shared<F>`, and a field of a value type gives the value itself (an `int`, a `string` or an `Item`). Every member that changes a value is a compile error on a shared one: assigning a field or element, `push`, `sort`, `freeze` and the rest. Methods that make new values (`map`, `filter`, `sorted`, `copy`, `==`, `for` loops) work and return ordinary local values. A struct's own methods can be called when the checker sees that they assign nothing through `self`. A `Shared<[Post]>` isn't a `[Post]`: passing it where one is expected is an error whose fix is `.copy()`. This is narrower than the separate read-only collection types that V-866 turned down, which would have split every API in two: it applies only to values that crossed through `share`, and the code that reads them names `Shared` in its types.

**Regions, not objects, are counted.** `share` copies the graph into one contiguous region outside every heap, with one atomic count for the whole region. Pointers inside the region are ordinary pointers. Each list in the region is also marked frozen, so a path the checker can't see, such as C or `reload`, stops the program instead of changing it.

- *Inside an isolate*, a region is reached through one handle, as a channel is today. A pointer into the region, from a field, a stack slot or an element, marks the handle's entry in the large-object index, and the collector never traces inside the region. The count changes when an isolate first receives a region (+1, or the message's own reference is handed to the existing handle) and when a sweep finds the handle dead (−1). Copying a reference, passing it to a function or reading through it touches no count: borrowing within an isolate is free.
- *No cycles of counts.* A region can refer to other regions only through `Shared<U>` values it contained when `share` built it, and those regions already existed. References between regions therefore form a DAG in order of creation, and counting frees them all. Cycles within a region are fine, since the region is counted as a whole.
- *Identity is kept.* A shared object has one address in every isolate, so `===` agrees across isolates.
- *Value structs* are stored inline in the region's list buffers, with their strings pointing into the region's text. *Large strings and `Bytes`* inside a region are Phase 2 buffers that the region counts once.
- *Channels.* `Channel<Shared<T>>` messages carry the region pointer and one reference, so `send` is O(1) whatever the size.

**Interaction with `freeze()`.** `freeze()` stays shallow, in place and checked at run time, for a program's own collections. `share` freezes nothing the program has; it copies into the region. Sharing a frozen list costs the same as sharing any other.

**Memory accounting.** `runtime.stats()` gains `sharedBytes`, the size of the regions and buffers the isolate holds, and `runtime.sharedStats()` gives the count and bytes of live regions for the whole process. `VEX_GC_STATS` prints both. The bytes of regions an isolate acquired since its last collection count toward the next minor collection, like JavaScript engines' external memory, so a dropped 50 MB feed is released soon rather than at the next major collection.

**Cost of atomics.** One atomic add when a region is made, one per message, one per isolate when its handle dies. None on reads. Kotlin/Native's old model and Swift's ARC paid for an atomic count on every reference copy. Here a feed read 10,000 times in a frame pays nothing.

### Phase 4: decode into a region, C access

`json.decodeShared<T>(text)` builds the decoded value directly in a region, without the intermediate heap objects and without the second copy that `share(json.decode(...))` makes. The `ptr` of a shared string or `Bytes` passes to C with no copy, and Phase 2's retain and release cover regions too.

## Plan

Estimates for the benchmark's sizes, from the measurements above. "Main busy" is the time the main isolate spends, which is what costs frames.

| Phase | Task | Size | What it buys |
|---|---|---|---|
| 1 | V-891 Move `isolate.run` results by handing over the worker's pages | M | d: main busy about 0.75 ms → 0.12 ms (only the text is copied in). b: about 670 → 350 µs per round trip. c: the edits come back free (75 µs → a few µs). No language change |
| 2 | V-892 Counted off-heap buffers for strings of 64 KB or more and frozen `Bytes`; `Bytes.freeze()`; C retain and release | M | e: 160 µs → about 1 µs per send. d: the text goes in for about 1 µs instead of 107 µs, so main busy is about 20 µs in all |
| 3 | V-893 `Shared<T>`, `share(x)`, shareable types and read-only checking, regions and their collector handles, channels | L | b: 296 µs → about 1 µs per copy, whatever the size. c: main busy 233 µs → about 1 µs, so a diff of lists that are already shared costs main nothing. Many workers can read one dataset |
| 4 | V-894 `json.decodeShared`, C access to regions, `sharedBytes` and collection pacing | M | d: saves the worker the copy into the region (about 1 ms for 10,000 posts) and its intermediate garbage |

**Build Phase 1 first.** It covers the case the UI framework asks for first, decoding and computing results in a worker, and it makes the time main spends on a result independent of the result's size. It needs no syntax and no new rules for users, and it stays inside the runtime and the code generated for `isolate.run`. It is also what Dart's `Isolate.run` already does, and for the framework the comparison that matters is with Flutter. Phase 2 is small and independent and can follow at once. Phase 3 is the large one: build it once the framework's own benchmarks show that copying inputs costs frames, as with diffs of 50,000 rows or one dataset read by several workers. At 10,000 rows, the input copies measured here are under 0.3 ms.

## Risks and open questions

- **Phase 1 needs one owner per page.** The page table, the large-object list and the 1 MB chunks must be handed over under the right locks, and `VEX_GC_VERIFY`'s copy of old objects must include the pages that arrive. If a result holds only a small part of a large heap, the pages that come with it stay partly empty until the receiver's next major collection.
- **Phase 3's read-only projection.** Code that takes a `Shared<[T]>` needs its own signature. Generic helpers written for `[T]` won't accept one without `.copy()`. Iterable-based helpers lessen this, and real UI code will show how much.
- **Interface values in regions** need a run-time check of the dynamic type at `share`. They are left out of the first version.
- **Fragmentation and peak memory.** A region is freed only as a whole, so a large region that is only partly in use stays in memory until it goes. A framework can re-share the part it keeps.
