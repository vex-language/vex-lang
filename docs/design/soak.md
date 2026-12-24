# Soak before 1.0

Status: proposal for review, 2026-12-23. Plan task P7.6, issue #439. The soak week is 2027-01-12 to 2027-01-19; the harness is due 2027-01-10.

Before 1.0 every supported platform runs the same commit for a week under continuous fuzzing, GC stress, the sanitizers and repeated full test suites. This note defines what counts as a pass first, then the harness that measures it. The workflow is built only after this note is approved.

## 1. Pass

The soak passes when all of these hold at one commit, the **soak commit**: the last commit that changed product code (compiler, runtime, standard library or tools). Commits after it that change only tests are allowed (section 3).

1. **168 hours.** Every lane's clock has run for 168 consecutive hours (7 days) since it last started.
2. **No new red.** No lane produced a new red in that time (section 2). Any new red stops the clock at once; whether it restarts or resumes is decided by its class (section 3).
3. **Every lane did its share.** Each lane in section 4 ran its workload for at least 5 hours in each of the 7 UTC days, counted from job durations, never estimated. A lane that misses a day because no runner was acquired gets that day added to the end of the week for that lane only; the soak isn't passed until it is made up. 6 of 7 days is a fail, not a pass.
4. **Every red is classified.** Every red in the week has a `soak` issue with a class agreed by the audit, and none is left unclassified.
5. **Memory plateaus.** Each long-running program (section 4) has its resident memory (RSS; on Windows its private bytes, `PrivateUsage`, the memory committed to it, rather than the working set) and its GC heap (`runtime.stats()`: the bytes the heap holds from the system and the bytes live after the last collection) sampled every 5 minutes, twice: under load, and between rounds right after a collection (the quiet sample). Each counter is compared between two windows of the same length: within every 5-hour CI job, hour 5 against hour 2; in the week lane, the final 12 hours against hours 12 to 24. Two checks, each per program and per counter, and the record names the counter that breached:
   - **Plateau:** the 25th percentile of the quiet samples in the late window is at most 5% above the early window's, beyond the counter's floor: 1 MiB for resident memory, 64 KiB for the GC heap counters. Only resident memory may fall back to the median of the samples under load when a program has no quiet samples; a GC heap counter without them can't be checked, and the harness refuses it, so every soak program prints a quiet sample after each round. A breach is a leak: a P1 red.
   - **Footprint growth:** the 95th percentile of the samples under load in the late window is at most 1.25 times the early window's, beyond the counter's floor. A breach is a P1 red of its own class.
   The suite's memory tests (`TestMemoryGoesBack` and the others) pass.
6. **No hangs.** A timeout is a hang, a red, never "slow runner", unless its signature matches a known limit in `tools/soak/known.txt` (such as row 61's GC stress timeouts on Intel): that one is recorded on its issue and is not a red.

Why percentiles, not peaks: a round's own garbage makes the samples under load spike, and a peak only says which spike a sample happened to land on (the rehearsal's controls showed a 7% "growth" of net_load's peak resident memory, run 51305312004, with a flat floor). A leak raises the floor, which the quiet samples' 25th percentile follows; the 95th percentile watches the highs, with room for their noise. Why 5%: the long-running programs keep bounded state by construction (a fixed number of connections and messages in flight, a table trimmed to a fixed number of rows), so after warm-up their live heap is constant, and what can still grow is fragmentation in the collector's pages and the C allocator, or a leak. Hour 2 of a job, and hours 12 to 24 of the week lane, are past warm-up and past many collections ([gc.md](gc.md)). Why these floors: resident memory moves by whole runs of pages between windows with nothing leaking (net_load's floor drifted 460 KB over 25 minutes in run 51305312004), so 1 MiB keeps that drift from counting; the GC heap counters of these programs are small (a live heap of about 130 KB) and steady between rounds once collected, so they get 64 KiB, which still sees a live heap that triples. The rehearsal checks both floors against its measured noise. What each check can see: in a 5-hour job the windows' centers are 3 hours apart, so on net_load's 18.7 MB floor 5% is a leak of about 310 KB an hour; slower leaks are left to the week lane by design, where 5% over the days between its windows sees a few KB an hour. On Windows resident memory is the private bytes, about 85 MB for net_load against about 18.7 MB of resident memory on Linux, so there the resident-memory limit is about 4.5 times higher in absolute terms, and the GC heap counters are what catch a slow leak (the rehearsal's controls, run 51314678978: a leak at twice the Linux limit breached heap_bytes and live_bytes on Windows, not the private bytes). The bound is checked against a baseline: the rehearsal (section 6) measures, for every program and counter, how much the quiet 25th percentile changes from one window to the next with nothing leaking; if that change is more than a third of the bound (1.7%), the bound can't tell a leak from noise, and the head sets it from that baseline before 2027-01-12, recorded here. LeakSanitizer is off by the head's decision (2026-12-23): a collected heap is not freed at exit, so its exit-time reports are noise.

The result is written once, at the end, as a comment on #439 with the soak commit, the clock's start and end, the hours per lane per day, every red with its issue and class, and what wasn't run.

## 2. What a red is

A red is any failing job step in a soak run: a test failure, a sanitizer report, a fuzz crasher, a GC verify failure, a timeout, or a harness error. It is **new** unless its signature (section 5) matches an approved known limit (section 6).

A red is never rerun to green. A second run of the same signature is recorded as a recurrence on the same issue.

## 3. Classes

| Class | Meaning | Clock |
|---|---|---|
| P0 | Wrong output from a valid program (miscompile or runtime bug), a memory-safety error (any ASan, UBSan or TSan report from runtime or generated code), a GC verify failure, a crash or hang of a valid program, data loss or corruption (files, `vex:storage`, `vex:sqlite`), a security issue, or a compiler crash on a valid program. | Restarts at the commit that fixes it, after the fix merges. |
| P1 | A compiler crash or hang on invalid input (fuzz), a wrong or missing diagnostic, a leak, a reproducible failure of a documented feature on one platform, or a timing-dependent failure caused by the product (as rows 55 and 58 were before they were understood). | Restarts at the fix commit. |
| Test bug | The product behaves as documented and the test is wrong, with the proof in the issue (a repro or the documented contract). | Restarts, at the commit that fixes the test, only the lanes that run the changed test. |
| Infra | Only a cancellation by GitHub, including a runner never acquired, with no test step started. | Resumes; the lost hours are made up under rule 3. |

Until the audit agrees on a class, a red counts as P1. A cancellation by a person, a cancellation after a test step began, and a setup step that failed before the tests are not infra by default: each is judged from its log, since a job cancelled mid-run may already have failed for real (run 51077048629 on 2026-12-22 had failed sqlite tests before its cancel). A product fix restarts every lane, so the week ends with a full 168 hours on the product code that ships. Fixes during the soak merge only for reds found by it, each with its regression test.

**No shortening.** If a clean 168 hours isn't reached by 2027-01-19, the soak continues until it is, the 1.0 date moves by the same amount, and the head of development tells the owner the same day.

## 4. Lanes

A lane is one platform running one workload. Each scheduled run gives every lane one job of up to 5 hours (the hosted limit is 6), in which the workload repeats until its time is up, each round with a fresh seed where the workload has one.

| Platform | Runner | Full suite | GC stress + verify | ASan + UBSan | TSan | Fuzz | Generated programs |
|---|---|---|---|---|---|---|---|
| Linux x64 | ubuntu-24.04 | yes | yes | yes | yes | yes | yes |
| Linux arm64 | ubuntu-24.04-arm | yes | yes | yes | no | no | no |
| Linux armv7 | ubuntu-24.04, qemu-arm | examples and `tests/run`, ARM and Thumb | no | no | no | no | no |
| Windows x64 | windows-latest | yes | yes | no | no | no | no |
| macOS arm64 | macos-latest | yes | yes | no | no | no | no |
| macOS x64 | macos-15-intel | yes | yes | no | no | no | no |
| Android arm64 | phone RZCY21QK7MA on the build Mac | phone suite | no | no | no | no | no |
| Long-running | the build Mac | the three long-running programs, all week | no | no | no | no | no |

- **Full suite:** `go test -count=1 ./...` with the same setup as the platform's job in `ci.yml`, repeated. Soak lanes never set `SQLITE_ALONE` (flake ledger row 62): SQLite runs under full load there.
- **GC stress + verify:** the suite with `VEX_GC_STRESS=1` and `VEX_GC_VERIFY=1`, as `stress-nightly.yml` runs it.
  No memory check runs with `VEX_GC_VERIFY` on, neither a memory plateau (rule 5) nor `TestMemoryGoesBack`: the verifier keeps its copy buffers at the heap's peak for the thread's life (#472), so resident memory under it never falls back.
- **Sanitizers:** the flags of `stress-nightly.yml`. TSan runs the concurrency examples, as `ci.yml` does. Both stay on Linux, where they are supported for the runtime today.
- **Fuzz:** the six targets of `fuzz-nightly.yml` in two jobs of three, each target for a third of the job. Each target's corpus folder (the target's own folder under `$(go env GOCACHE)/fuzz`, not the whole fuzz cache, since three targets share a job) is saved under its own key, `soak-corpus-<Target>-<run id>`, and restored by the prefix `soak-corpus-<Target>-`, as `fuzz-nightly.yml` keys its caches per target. One target's corpus never overwrites another's, and each grows all week.
- **Generated programs:** `TestGeneratedPrograms` and the mutants of `differential-nightly.yml`, with a new seed range each round, so the week covers well over the nightly's 10,000 programs.
- **armv7:** the job of `ci.yml`, repeated; GC stress there already runs inside `TestExamples`.
- **Long-running programs:** three Vex programs in `tools/soak/`: a TCP and HTTP server under a steady load from a client, isolates passing messages over channels, and `vex:sqlite` and `vex:storage` writing and reading in a loop. Each prints its `runtime.stats()` heap counters every 5 minutes, once under load and once between rounds after a collection, and the harness samples its RSS (`ps -o rss`; on Windows, private bytes, `PrivateUsage`, not the working set) at the same time, for rule 5; each must still answer at the end. They run in two places:
  - in every CI full-suite job, beside the suite, for the job's 5 hours (the within-job check of rule 5);
  - for the whole week, without restarts, in the **long-running lane**. A hosted job ends after 6 hours, so the 24-hour check needs a machine that stays up: the lane runs on the build Mac (macOS arm64; owner decision, 2026-12-23), where the three programs are light: under one core, a few hundred MB of memory, a bounded database file and small logs. The lane runs under `caffeinate -i` for its whole life, so the Mac doesn't sleep, and it is stopped at once if the owner asks; a stop for the owner is not a red, and the lane's clock restarts when it starts again.
- **Android:** the phone suite needs the owner's OK for each slot and runs on the build Mac, not in CI. It runs at least on days 1, 4 and 7; a missing slot fails rule 3 for that lane like any other.

This is 17 CI jobs per scheduled run (fuzz in two). A run every 6 hours from 00:00 UTC gives each CI lane 20 hours a day at most. macOS runners are capacity-limited (ledger rows 45, 51, 54); the macOS lanes use the same "not acquired" detection as `ci.yml`'s fallback gate, so a missed macOS job is marked "not acquired" by the harness and confirmed as infra by the audit.

## 5. Signatures and the ledger

Each failing job writes its failures to a JSON file before it ends: lane, round, seed, test name, the first line of the error, and the log. The signature is a hash of the lane's workload, the test name and that first line with addresses, numbers, temporary paths and durations replaced by placeholders, so the same failure on another day or another platform matches.

A last job in each run collects the files and, for each signature:

- **new:** opens an issue labelled `soak` titled with the test and the normalized line, linked to #439, holding the platform, commit, seed, run and job links and the log excerpt;
- **seen before:** adds a comment to that issue with the new run, platform and seed, and reopens it if it was closed;
- **known limit:** adds the comment but marks it as matching the approved limit.

The harness never closes an issue and never classifies a red; people do both. The issues are the machine-readable ledger; hardening copies each one to the flake ledger with its row number the same day, and the audit checks the two agree once a day.

A failing round also uploads its log, any fuzz crasher (also committed to `tests/testdata/fuzz/<Target>/` with its fix), and, for a timeout, the thread stacks the test harness prints when a program hangs (#415).

## 6. Before the clock starts

- **Known limits.** Every open ledger row that could recur in a lane is either fixed before 2027-01-12 or approved by the head of development as a known limit, with its signature pinned in `tools/soak/known.txt`. Today that means at least rows 61 (Intel GC stress `isolates_deep` and `isolates_move` time out) and 62 (SQLite turn holders on Intel under load). Nothing else is ever treated as known.
- **Freeze.** Main takes only soak fixes during the week.
- **Negative controls, run on a throwaway branch before Jan 10:** a planted crash in one lane must open exactly one issue with the right signature; the same crash in a second round and on a second platform must comment on that issue, not open another; a planted known-limit failure must be marked as known; a planted hang must be recorded as a timeout red with a stack sample, and a planted timeout matching `known.txt` must be recorded but not red; three memory controls for rule 5: a leak of 64 KB a round must breach, a slow leak at twice a job's threshold (about 620 KB an hour on an 18.7 MB floor in a 5-hour job, scaled to the job's length) must breach, and a program that only spikes (8 MB held for one round every 30 seconds) must not; and a job that gets no runner must be marked "not acquired".
- **Rehearsal:** one 24-hour run of every CI lane and the long-running lane, from 2027-01-05, to find harness faults before the week and to measure the baseline for rule 5's bound. The harness (`tools/soak/`, `soak.yml`) is frozen once the rehearsal starts: a change to it during the week restarts every lane.

## 7. Workflow

`.github/workflows/soak.yml`, scheduled every 6 hours and dispatchable by hand with inputs: hours per job (default 5), lanes to run (default all), and the commit (default main). Scripts live in `tools/soak/`: the round loop, the signature, and the ledger job. The schedule is enabled for the week and the rehearsal only, and disabled otherwise, so it doesn't compete with pull request CI.

Everything runs in CI except the phone lane and the long-running lane. Nothing heavy runs on the build Mac.

## 8. Not covered

- Android x64, Android armv7 and iOS devices: no device in the soak (iOS builds are covered by the suite's build tests on macOS; there is no iPhone).
- Microcontrollers: `ci.yml`'s qemu and Renode job covers RP2040 per pull request, not in the soak.
- LeakSanitizer is off by the head's decision (`detect_leaks=0`, as in `stress-nightly.yml`, 2026-12-23); leaks are measured by the memory plateau (rule 5).
- Sanitizers on macOS and Windows, and TSan on arm64.
