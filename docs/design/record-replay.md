# Record and replay

Status: proposal, 2026-12-05. Backlog V-910 to V-917.

A bug a user hit on a phone should be a file the developer opens on the Mac and runs again, step by step, with the same screens, the same network answers and the same clock, until it fails at the same line. This note designs deterministic record and replay of a whole app session: what has to be recorded, where the boundary between the program and the world sits, the log format and its cost, how replay finds the first step where it went another way, and how a recording becomes a test, a time-travel debugging session or part of a crash report.

## Why Vex can do this cheaply

Record and replay is hard in most languages because nondeterminism leaks in everywhere: threads share memory, collectors run finalizers at any time, hash tables iterate in a random order, and native code calls back from any thread. Vex already rules most of that out:

- **One thread per isolate, no shared mutable memory.** Values cross between isolates as copies (or, with [shared values](shared-values.md), as immutable regions). Within an isolate, tasks are cooperative and switch only at `await`. So the order of everything an isolate does follows from the order in which outside events reached it. There are no data races to record, which is what makes rr serialise every thread onto one core.
- **The collector is unobservable.** There are no finalizers written in Vex. The one way a program can see a collection is [`Weak.get`](memory.md#weak-references) returning `nil`, which is recorded as an input. An `extern type`'s release function is C, run after a collection; Vex code never sees it run (see [memory](memory.md)). Maps and sets iterate in insertion order, not hash order. No operation turns an address into a number.
- **Every outside input already passes through a few places:** the runtime's clock, its random seed, its event loop (`vex_poll`), the standard library's system calls, and the C boundary (`extern fn` results, `export fn` and callback entries).
- **The UI framework has a headless backend** that applies the same patch stream as UIKit and Android views, so a session from a phone can be shown on the Mac without a simulator (vex-ui's `docs/design/testing.md`).

The design keeps these properties as rules for 1.0, so that later features can't break replay: see "Rules the language keeps".

## The boundary

Replay re-executes the program's own code and feeds it, from the log, everything it got from outside. A step that reads the outside world is an **input**; a step that acts on it is an **output**. Inputs are stored; outputs are not performed during replay, only hashed and compared.

| Source | How it is recorded | Phase |
|---|---|---|
| Clock: `time.nanos()`, `time.unix()`, `datetime.now()`, `vex_now_ns()` read by Vex | Each read, as a delta from the previous read of the same clock (a varint, usually 1 to 3 bytes) | 1 |
| Time zone offset, locale | Once at start, and again when the host reports a change | 1 |
| Timers: `time.sleep`, `time.timeout`, timer order | Not recorded: which timers are due follows from the recorded clock reads that `vex_poll` makes | 1 |
| Scheduling | Each call of `vex_poll` or `vex_poll_until` from the host is a **turn**. A turn records what it picked up from outside, in order (a due timer, a socket's data, an isolate's result, a queued C callback), and for `vex_poll_until` how many tasks it ran before the deadline stopped it, since that depends on the real clock | 1 |
| `vex:random` | The per-isolate seed, once. `random.Random(seed:)` needs nothing | 1 |
| `crypto.randomBytes`, UUIDs | The bytes, or redacted (Privacy) | 1 |
| Program arguments, environment variables, `os.platform` and similar | Each value when first read | 1 |
| `vex:fs` reads, `exists`, `list`, `size` | The result. Files inside the app's bundle record only a 64-bit hash, since the replay build has the same files; a mismatch is reported at once | 1 |
| `vex:http` | At the HTTP layer: status, headers and body of each response, or the error, keyed by method and URL. Requests are outputs | 1 |
| `isolate.run` results | Phase 1 substitutes them: the encoded result (the same bytes `vx_enc_*` already writes) is stored and the worker isn't run during replay | 1 |
| `export fn` calls from the host, UI events among them | Each entry with its arguments; the return value is an output | 1 |
| `extern fn` results and synchronous callbacks | Results that are values (numbers, bools, strings, `Bytes`, extern structs, enums) are stored. An `extern type` handle is stored as a small number, and replay hands out a placeholder that is only ever passed back to other recorded externs. Callbacks C makes during the call are recorded as nested entries with their arguments, and replay calls them at the same point | 1 |
| `async fn` callbacks from C threads | Queued events: arguments as copied today, picked up in a turn | 1 |
| `runtime.stats()`, `runtime.collectIdle`, `vex_collect_idle` | The results, since they depend on collector timing | 1 |
| `vex:net` sockets, TLS, UDP, DNS | At the API: connect results, each read's bytes (TLS as plaintext above the handshake), datagrams with their source. Writes are outputs | 2 |
| `vex:sqlite`, key-value storage | Rows and values returned; writes are outputs | 2 |
| Channel receives and `isolate.spawn` across running isolates | The order of deliveries (Isolates below) | 4 |
| `vex:gpio`, serial, MQTT and other devices | Through the same `vex:net` and extern hooks; microcontroller builds are left out | 2 |

**Outputs** are everything that leaves: `extern fn` arguments, `export fn` results, HTTP requests, socket and file writes, `println`. Recording keeps a 64-bit hash of each output and the static id of its call site (2 bytes, a varint), not its bytes, except that the patch buffers the UI framework sends to the platform can be kept whole in debug recordings, so a replay can show what the screen showed.

### Opaque C

Most `extern fn`s in packages wrap a C library whose behaviour Vex can't see. The default is to treat the call as a boundary: its value results are recorded and replay doesn't call C at all. That covers most bindings without any marking. Two attributes adjust it:

```swift
@deterministic
extern fn crc32(data: Bytes) -> int          // a pure function: replay calls it, nothing is stored

@notReplayable("draws with the GPU")
extern fn gl_draw(count: int32)               // outputs only; replay skips it
```

- `@deterministic` says the result depends only on the arguments. Replay calls it, so it needs no log space. `vex:math`'s functions are marked this way.
- A call that writes through a `Pointer` argument or a returned pointer can't be recorded in general. Recording such a call stores the bytes it wrote when the extern declares their length through a `Bytes` or a `Pointer` with an explicit count; otherwise the call is listed as **not replayable** at build time (`vex build --record` warns, naming each one), and a replay that reaches it stops with a report naming the call.
- `@notReplayable("reason")` silences the warning for a call that only produces output.
- A package can ship a replay shim: a Vex function the replay build calls instead of the extern, for C that returns structures too rich to store field by field.

### Rules the language keeps

These are invariants for 1.0, each checked by a test that runs a program twice under `--record` and compares the logs:

1. No API exposes an address as a number. An identity hash, if one is ever added, is a per-object counter.
2. Whether each `Weak.get` returned `nil` is recorded and replayed, as it depends on when the collector ran. No finalizers run Vex code; if one is added, the order in which they run is recorded as an input.
3. Map and set iteration stays in insertion order. Hashing may be seeded per process; the seed is recorded.
4. Every new standard library function that reads the outside world says, in its implementation, which recording hook it uses. A test lists every C function the runtime calls and fails for one that is neither a hook nor marked deterministic.
5. Collection timing changes only what `vex:runtime` reports, which is recorded.

## Recording

### Builds and zero cost when off

Recording is compiled in by `vex build --record` (and by debug builds of UI apps, below). Without it the hooks compile to nothing: the generated C and the runtime are byte for byte the same as today, so release builds pay nothing. With it, each hook is one predictable branch on a per-isolate flag when recording is switched off at run time, and an append to a buffer when it is on.

```swift
import "vex:replay"

fn main() {
    if settings.diagnosticsAllowed {
        replay.start(mode: .crashRing)          // only in --record builds; elsewhere a no-op
    }
    app(Home())
}
```

- `replay.start(mode:)` with `.full` (keep everything until `replay.stop()` or exit, debug) or `.crashRing` (production, below). `replay.save(path)` writes what is held. `replay.isRecording` tells whether it is on.
- There is deliberately no `replay.isReplaying`: code that behaves differently under replay is a divergence waiting to happen.
- Recording starts at `vex_start` (or `main`) when switched on by the build's default, so the first frame is in the log. Started later from code, it begins with a keyframe (Production capture).

### Log format

A recording is a `.vxr` file:

```
header   "VXRP", format version (u16), build id (64-bit hash of the generated C,
         compiler version, target and C flags), target and OS version, start
         time (UTC), per-isolate random seed, redaction profile
chunks   64 KB of events before compression, each compressed with deflate and
         prefixed by its length and the turn number it starts at
events   tag (1 byte) · isolate (varint, omitted for the main isolate)
         · call site id (varint) · payload
index    at the end: turn number → chunk offset, keyframes, output digests
```

- Payloads use varints, deltas for clocks, and the existing message encoding for Vex values. Strings and bodies above 256 bytes go to a side stream in the same chunk so the control stream compresses well.
- Compression runs on a C thread outside Vex, so the main thread only appends to a buffer (a preallocated `malloc` ring, never the Vex heap) and never compresses.
- The version in the header is bumped whenever an event changes; `vex replay` reads every older version of the same major number.

**Size.** A frame at 120 Hz while scrolling records its `export fn` entry (frame time, about 4 bytes), two or three clock reads (2 bytes each) and a turn marker: about 12 bytes, or 86 KB per minute of continuous scrolling before compression and roughly 25 KB after. Touches add about 10 bytes per move event, text measurement results about 16 bytes per new string. An idle app records nothing. So the control stream of a busy minute is 20 to 100 KB; **network bodies dominate**, as received (a 200 KB JSON feed costs 200 KB, about 30 KB compressed). A typical minute of use is 0.1 to 1 MB.

### Overhead budget

Recording must fit inside the budgets of vex-ui's `docs/design/performance.md`: at 120 Hz, Vex has 3 ms of a 4.2 ms main-thread frame, and the pipeline allocates nothing.

- **Per frame, at most 20 µs of recording work on the main thread** (0.5% of the frame), payload copies excluded. An event append is about 10 to 20 ns, a clock read about 5 ns more than unrecorded.
- **Payload copies** are a `memcpy` into the ring, about 20 µs for a 200 KB body, done in the turn that delivers it.
- **No Vex heap allocation** in any hook: P1, P2 and P5 must keep 0 frames over budget, and their allocation counts must not change, with `--record` and recording on. Each performance pull request in vex-ui runs them once with recording on.
- A recording that can't keep up (the compressor thread falls behind and the ring fills) drops nothing silently: in `.full` mode the main thread waits and the stall is reported in the log; in `.crashRing` mode the oldest payloads become hashes (Production capture).

## Replaying

```sh
vex replay session.vxr                    # runs it, reports the first divergence
vex replay session.vxr --to 812           # stops at turn 812, prints the UI tree
vex replay session.vxr --debug            # under vex dap, with time travel (Phase 5)
```

`vex replay` rebuilds the project for the Mac with the recorded target's platform constants (`#if ios` takes the iOS branch), links stubs that read recorded results instead of every non-deterministic `extern fn`, and runs it with virtual time: a five-minute session replays in seconds, since nothing waits for real time. The build id must match the recording's: replay refuses a mismatch unless given `--loose` (Tests below).

- **UI apps** replay on the headless backend. Since text measurements and other platform answers come from the log, layout is exactly the phone's, and the printed tree at any turn is what the phone showed (in native kinds, frames and properties, not pixels).
- **Floating point.** The same C with the same flags gives the same results on arm64 phones and Apple Silicon Macs, provided FMA contraction is the same: the replay build uses the recorded build's `-ffp-contract` and optimization level, from the header. Transcendental functions (`sin`, `exp`) differ in the last bit between Android's bionic, Apple's libm and glibc; until Vex ships one correctly rounded `libm` for every target, replays of Android recordings record `vex:math` results instead of calling them (a few bytes per call). This is the main risk to exactness across targets.

### Divergence detection

Replay recomputes each output's hash and compares it with the log, and checks that each input the program asks for is the next one in the log, of the same kind, from the same call site. The first mismatch stops the replay with a report:

```
replay diverged at turn 812 (00:41.337 into the session)
  expected  output  ui.apply (render.vx:88)   hash 9f3c…  412 bytes
  got       output  ui.apply (render.vx:88)   hash 0b71…  436 bytes
  after     input   export vxui_send_event: tap on #save (id 57)
  difference in the patch buffer:
    - set text  label#total  "€12.40"
    + set text  label#total  "€12.4"
  stack
    at Formatter.money (format.vx:31)
    at CartView.body (cart.vx:54)
    at ui.flush (render.vx:80)
```

- Patch buffers kept whole are decoded and diffed record by record; other outputs show their call site, size and hash.
- An input asked for at another call site than recorded (`expected time.nanos at app.vx:42, the log has an HTTP response for GET /feed`) means control flow changed earlier; the report shows the last matching turn and the outputs since.
- A divergence after a redacted input is labelled as such and doesn't count as a bug.
- Debug recordings can also store a hash of the UI framework's state every N turns (by default each frame that ran a flush), using the same value-graph walk as `reload.snapshot`. Replay compares it too, so a divergence in state is caught before it reaches the screen.

## Time travel

A replay is deterministic, so going back is going forward from an earlier point:

1. **Phase 5, checkpoints.** A single-isolate replay is one thread, so the replaying process can `fork` itself every N turns (by default every 2 seconds of session time) and keep the children stopped; copy on write makes each cost little. Reverse execution restores the newest checkpoint before the target and runs forward to it. This is rr's approach, without needing ptrace, since Vex controls every input.
2. **Debugger.** `vex dap` gains `supportsStepBack`: step back, reverse continue to the previous breakpoint hit, and "run to turn". Breakpoints are lldb's, as today; going back restarts lldb on the checkpoint's process.
3. **DevTools.** vex-ui's DevTools gets a timeline of turns and frames with the session's events (taps, network, timers) and a scrubber; selecting a frame shows the headless tree and the state writes of that turn, as Redux DevTools does for actions.

Until Phase 5, `--to N` replays from the start, which takes seconds.

## Recording into tests

A recording replayed **exactly** fails as soon as the code changes, which is right for debugging and wrong for tests. Tests replay **loosely**: inputs are matched by what they are, not by position, and the outputs aren't compared except where the test asks.

```swift
import "vex:replay"
import "package:ui/testing"

test "checkout from a recorded session" {
    let tester = ViewTester(App())
    replay.drive("recordings/checkout.vxr", tester)     // feeds events, clock and responses
    expect(tester.find(text: "Order placed").exists)
    tester.expectSnapshot()
}
```

- UI events are retargeted by the element they hit: the recording stores, beside the native id, the view's `testId`, accessibility label or text, and its path of view types, so a tap still reaches the Save button when the layout moved.
- HTTP responses are served by method and URL (with the body's hash when several requests share both), as VCR-style cassettes do. A request the recording lacks fails with `request GET /api/promo isn't in checkout.vxr`.
- The clock advances by the recorded gaps between events; timers fire as in the session.
- `vex replay --to-test session.vxr` writes `session_test.vx`, the trimmed `.vxr` beside it and the snapshots at each frame that followed a user event, then `vex test --update-snapshots` fills them. A test that passes today and fails after a change shows which screen changed.

## Isolates

Each isolate records its own stream of inputs, tagged by isolate id. Ids are given in spawn order per parent, so they are the same in every run.

- **Phase 1** substitutes `isolate.run` results from the log; workers don't run. This is exact for the main isolate and costs the size of the encoded results.
- **Phase 4** re-executes every isolate. A channel receive records which message it got as (sending isolate, that isolate's send counter); during replay a receive waits until that message has been sent, and a receiver among several gets exactly the messages it got before. Sends never wait, so senders need nothing. Each isolate replays on its own thread, in parallel: unlike rr, a multi-core session replays on many cores. Results of `isolate.run` are then recomputed rather than stored, which saves the duplicate of payloads the main isolate already recorded.
- `Shared<T>` regions are immutable and need nothing.

## Privacy

A recording holds what the user typed and what the server sent. The rules:

- **Production recording is off unless the app turns it on**, and the app must have the user's consent to do so; `vex build --record` alone records nothing in release builds until `replay.start` is called. The app store's privacy declarations are the app's to make; the vex-ui docs give a template.
- **Redaction profiles**, chosen at `replay.start(redact:)`. `.production` (the default in release builds) records secure text fields as their length only, every text field's content as a hash unless the field is marked `.recordable()`, HTTP bodies as hashes except for hosts and content types the app lists, never `Authorization`, `Cookie` or `Set-Cookie` headers, and `crypto` random bytes as hashes. `.debug` keeps everything.
- Redacted inputs replay as placeholders of the same length (text) or as zeros, and the report marks every divergence that follows one.
- A recording is encrypted at rest with a key the app passes or the platform's keychain, and `vex replay` refuses one whose header says it holds unredacted data from a release build unless opened with that key.

## Production capture

`.crashRing` keeps the control stream since the session began (small: about 1 MB per hour of heavy use, compressed) and the payloads of the last 30 seconds (configurable, 2 MB by default) in a ring. Older payloads become hashes. Every 10 seconds, when the main isolate is between turns and has no frame pending, it writes a **keyframe**: the UI framework's state graph, written as `reload.snapshot` writes it for hot reload.

On a fatal error, the runtime's handler (the one behind `os.onFatalError`, before the app's hooks) writes the ring to the app's crash folder. A crash reporter attaches the file to the report.

- When no payload was evicted, replay from the start is exact.
- Otherwise replay starts from the newest keyframe before the first evicted payload and is labelled **approximate**: state the snapshot doesn't cover (other globals, tasks waiting on the network) is rebuilt only as far as the inputs after it allow. In practice the last 30 seconds before a crash are usually enough to see the cause, and the report says how far back it is exact.
- Writing the ring uses no Vex heap and only `write` calls, so it works after running out of memory, and runs on the small crash stack.

## What belongs where

| vex-lang (this repo) | vex-ui |
|---|---|
| Recording hooks in the runtime and standard library; `--record`; `vex:replay` | Recording the element id, `testId` and label beside each event, for loose replay |
| The `.vxr` format, its reader and compressor thread | Keeping patch buffers whole in debug recordings; decoding them in divergence reports |
| `vex replay`: the replay build, stubs for externs, virtual time, divergence reports | Replay on the headless backend; `replay.drive` with a `ViewTester` |
| `@deterministic`, `@notReplayable`, replay shims for packages | Marking text fields `.recordable()`; secure fields always redacted |
| Isolate delivery order, checkpoints, `vex dap` step back | DevTools timeline and scrubber; state per turn |
| Crash ring and keyframe hook | Which state graph a keyframe holds; the crash reporter package |

## Prior art

- **rr** (Mozilla): records a Linux process's system calls and signals and serialises its threads onto one core; replay is exact down to instructions, with reverse execution from fork checkpoints. *Take:* fork checkpoints for time travel. *Avoid:* serialising threads, which isolates make unnecessary, and recording at the system call level, which can't move between operating systems.
- **Elm's debugger and Redux DevTools:** a pure update function plus a log of messages gives replay and a time slider almost free. *Take:* record at the level where the program's inputs are already events, and show state per step.
- **Replay.io:** records a browser's nondeterministic inputs at its own boundary and replays in the cloud; the lesson is that a runtime, not the operating system, is the right place to cut, and that what users value is inspecting any moment afterwards.
- **FoundationDB's simulation and TigerBeetle's VOPR:** all I/O, time and randomness go through interfaces that a deterministic simulator replaces, so a failing seed reproduces forever. *Take:* make every source of input an explicit hook, and test that the hooks are complete (rule 4 above). A seeded simulator for Vex servers could reuse these hooks later.
- **Microsoft TTD:** instruction-level recording of Windows processes, 10 to 20 times slower while recording. *Avoid:* recording instructions; Vex can record at language boundaries and stay within a frame's budget.

## Plan

| Phase | Task | Size | What it gives |
|---|---|---|---|
| 1 | V-910 Recording hooks, one isolate: clock, turns and `vex_poll_until` cut points, random seeds, environment, `vex:fs` reads, `vex:runtime` results; `--record` compiled out when absent; `vex:replay`; the `.vxr` format v1 with its compressor thread; `vex replay` for programs on the same target with output hashes and divergence reports | L | CLI programs and servers record and replay exactly on the Mac |
| 1 | V-911 The C boundary: `export fn` entries, `extern fn` results and handles, synchronous and `async fn` callbacks, `@deterministic` and `@notReplayable`, the build-time list of calls that can't be replayed; `vex:http` at the HTTP layer; `isolate.run` results substituted | L | A UI app's whole session, since UI events and platform answers cross the C boundary |
| 1 | V-912 Replay builds for another target: platform constants of the recorded target, stubs for recorded externs, FMA and optimization settings from the header, recorded `vex:math` for Android recordings; build id checks | M | An iPhone or Android session replayed on the Mac on the headless backend (with vex-ui's part) |
| 2 | V-913 Loose replay and `vex replay --to-test`: inputs matched by kind and key, HTTP by method and URL, clock by gaps; `replay.drive` | M | Recordings become regression tests that survive code changes |
| 2 | V-914 `vex:net` sockets, TLS plaintext, UDP and DNS, `vex:sqlite` and key-value storage, device modules | M | Apps beyond HTTP replay too |
| 3 | V-915 Production capture: `.crashRing`, payload eviction to hashes, keyframes through the reload snapshot, redaction profiles, encryption at rest, writing the ring from the fatal error handler | L | Crash reports from users carry the last 30 seconds as a replayable session |
| 4 | V-916 Isolates: per-isolate streams, deterministic isolate ids, channel delivery order, re-executed workers replayed in parallel | L | Apps that keep worker isolates replay exactly, without storing worker results |
| 5 | V-917 Time travel: fork checkpoints during replay, `vex dap` step back, reverse continue and run to turn; the turn and checkpoint protocol DevTools reads | L | Stepping backwards through a user's session in the editor |

Each phase's overhead is measured with vex-ui's P1, P2 and P5 on the reference phones with recording on, and the numbers go in its pull request. The UI framework's share (the headless replay host, element identity on events, the DevTools timeline) is filed in vex-ui's backlog alongside Phase 1.

## Risks and open questions

- **Floating point across targets** (Replaying): exact across Apple devices and Macs; across Android and the Mac it needs recorded `vex:math` or a shared correctly rounded `libm`.
- **C libraries with hidden state** (a decoder with its own threads, a GPU driver) are only as replayable as their boundary. The build-time list makes the gaps visible; packages close them with shims.
- **Keyframes in production are approximate**, since tasks waiting mid-flight can't be snapshotted. Exact production replay needs the whole session's payloads, which a ring can't hold for long sessions.
- **Consent and store rules** differ by region and store; the framework supplies defaults, the app owns the decision.
