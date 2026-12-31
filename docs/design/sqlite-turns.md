# Write turns and slow holders

Status: proposal for review, 2026-12-23, revised after audit (the first version measured the holder thread's CPU time). Flake ledger row 62. It changes what `busyTimeoutMs` means for this program's own writers, so it is reviewed before any code.

## 1. The problem

`vex:sqlite` makes connections of one program that write the same file take turns (compiler/modules/std/sqlite/glue.c). Today a waiter gives up with `busy` once **one holder has held the turn for `busyTimeoutMs` of wall-clock time**, or once its whole wait passes the cap (`maxWaitMs`, default the larger of 4 busy timeouts and 30 s).

A holder that is merely slow, because the system gave its thread little CPU, then makes every waiter fail. That is normal on phones: iOS and Android lower an app's priority whenever it leaves the foreground, and Vex is mobile-first.

**Evidence** (macOS arm64; programs and logs in plan/evidence-row62/):

- CI: `sqlite_turns` "a long line" failed on macos-latest arm64 (#466, run 51276132110, job 158392333748). l12 reported that one holder kept the write turn for 9623 ms, past the 3000 ms busy timeout, with 0 waiters ahead. l13 reported 3128 ms. 12 rows were written instead of 14. It also failed on macos-15-intel (row 62). Each holder writes one row and busy-waits 300 ms.
- Repro: that test alone (`line.vx`, 14 isolates). It **passes** under full CPU load at normal priority (16 burners on 8 cores, longest hold 334 ms). It also passes with disk I/O throttled under an fsync-heavy load (longest hold 906 ms). It **fails** with only the CPU clamped (`taskpolicy -c background`) under the same CPU load: holds of 3.8 to 53 s, and failures in 2 of 3 rounds, then 3 of 3 rounds.
- Inside the holds, single `sqlite3_step` calls took 3 to 11 s: COMMIT 11.3 s, BEGIN IMMEDIATE 6.7 s. A counting busy handler saw **0 calls** in a failing run. So the time is SQLite's own work on a starved thread: no lock wait, and no I/O stall.

So the busy timeout, meant to catch a holder that is stuck, fires for a holder that is alive and making progress slowly.

## 2. Proposed rule

**The busy timeout bounds how long the holder makes no progress, not how long it holds the turn.** (Head, 2026-12-23: direction approved; progress is the holder connection's own activity, audit's option (a).)

### What counts as progress

The holder makes progress in a window when any of these holds:

1. **Its connection stepped.** `c->steps`, which `vxsql_step` already increments, advanced since the waiter's last check.
2. **SQLite is working for it.** An atomic flag on the connection is set just before `sqlite3_step` and cleared just after. vex:sqlite registers no user callbacks (no `sqlite3_create_function`, hooks or progress handler), so no Vex code runs while the flag is set. If callbacks are ever added, the flag must be cleared around them. A holder stuck inside a step is bounded by the cap.
3. **It was granted the turn but hasn't woken yet.** `vxsql_queue_give` hands the turn over and sets `taken_at` before the new holder's thread runs. Until that thread returns from its wait and marks the grant taken (a new `woke` flag on the queue), it is in vex:sqlite's own code, not stuck. This holds only while the grantee's thread exists: if the thread has exited (the check in "Thread identity"), "exited" wins and the grant counts as no progress. The same goes for a holder waiting in vex:sqlite for the queue's lock to hand the turn on, which it marks with an atomic `in_glue` flag (a release store and an acquire load). Every give goes through `vxsql_holder_give`, which sets it, and a test checks that no other code calls `vxsql_queue_give`. A waiter that the system stopped while it held that lock would otherwise make the holder look stuck. **Measured:** in a starved run, the holders that waiters gave up on had used 2 ms of CPU in their thread's whole life, and 3 of 5 were in Mach state `WAITING` outside SQLite, that is, granted and not yet awake (plan/evidence-row62/turns-cpums.log). So the wake-up of a starved thread is a large part of the "hold".
4. **Its task is running, or ready to run, on a thread the system hasn't scheduled.** The holder's thread is runnable (macOS and iOS: `thread_info` `run_state == TH_STATE_RUNNING`; Linux and Android: state `R` in `/proc/self/task/<tid>/stat`), **and** the task running on that isolate is the task that took the turn. The runtime publishes each isolate's current task id in an atomic that the task switch writes, and the turn records the id when it's taken.
   - The published ids are turn ids: 64-bit numbers from one counter for the whole process, assigned once to each task (and to the main task at each `vex_start`) and never reset, not even by `vex_stop`. They are never pointers or recycled slots, so a new task can't take an old holder's id. This also holds on an embedding host's thread, which stops and starts Vex (`TestTurnIdsAcrossRestart`). The task ids in task dumps stay as they are.
   - The published id is 0 whenever no task runs: between tasks, during a collection, while the event loop polls. The switch writes it with a release store, and the check reads it with an acquire load.
   - A generator's body runs for the task that asks it for values, so a generator's resume and yield publish nothing and the asking task stays shown. A holder that computes inside a generator is still running (the "computing in a generator" case of `sqlite_turns_stuck`). Switches publish only once some thread has made a slot, so a program without write turns pays one plain load per switch.
   - The check reads the current task and the thread's run state in the same check, one after the other. They can disagree for at most the instant between the two reads. A wrong answer lasts at most one window, and the "two consecutive checks" rule below absorbs it. Without the task check, a holder task that opened a transaction and then awaits would look alive whenever a sibling task on the same isolate keeps the thread busy (audit's objection).
   - **Windows:** there's no documented call for another thread's scheduler state. Windows falls back to rules 1 to 3.
   - **Android:** a failed `/proc/self/task/<tid>/stat` read (a restricted or missing `/proc`) gives "unknown", and that check falls back to rules 1 to 3, as on Windows. It is never taken as "no progress" by itself. A holder starved while in its own code between statements is then treated as stuck after one busy timeout, as today. A test shows this fallback.

Thread CPU time is **not** used: one isolate thread runs all its tasks, so CPU used by any of them would hide an abandoned holder. It also doesn't separate starved from stuck: the starved holders above had used 2 ms.

### When a waiter gives up

- The waiter checks every half busy timeout. Each check covers rules 1 to 4 for the window since its last check, and progress restarts the count.
- It fails with `busy` only after **two consecutive valid checks** without progress (skipped late checks, below, don't break the run). The two checks span at least one busy timeout of no progress, measured in nanoseconds with each wait rounded up, so a waiter never gives up even a fraction of a millisecond early (the `clock` check of `TestSqliteGlue`; the whole-millisecond clock this replaced gave up up to 1 ms early on Linux). **Detection takes one to two busy timeouts** after the holder stops, when neither thread is suspended or starved.
- **No orphan grant.** On the give-up path the waiter re-reads `w.granted` under `q->mu` before it leaves the line, as `vxsql_queue_take` does today. A waiter that times out at the very moment it is granted the turn takes it rather than leaving a grant no one holds.
- **Suspension.** iOS and Android freeze the whole process, and a debugger or SIGSTOP stops it too. On resume, the waiter may wake before the holder runs. The stall window is measured on a clock that stops during system sleep (`mach_absolute_time` / `CLOCK_UPTIME_RAW` on Apple, `CLOCK_MONOTONIC` on Linux and Android, `QueryUnbiasedInterruptTime` on Windows). A check whose gap since the waiter's previous check passes its intended wait by more than a margin of **half a busy timeout** is late: the waiter itself didn't run. A late check is skipped. It doesn't count as a no-progress check, and it **doesn't erase** an earlier valid one. The next window starts at the late check. This also covers a SIGSTOP, which these clocks keep counting through. **Under suspension, or when the waiter itself is starved, detection can take up to the cap**, because late checks don't count.
- **The cap stays wall-clock** (head: kept). `maxWaitMs`, and its default (the larger of 4 busy timeouts and 30 s), bound the whole wait. **A holder that keeps making progress can make waiters wait up to the cap**, so a long transaction shows up as latency in other writers, not as errors, until the cap. A hold starved past 30 s still fails, with the cap message naming `maxWaitMs`.

### Thread identity

- A `Database` belongs to the isolate that opened it and can't be sent to another (sqlite.vx). The checker's sendability rules enforce this, and a test checks that sending one is a compile error. Tasks are scheduled only on their own isolate's thread, and `vx_moved_take` moves results between isolates, not live connections.
- As a safeguard, `vxsql_step` re-records the holder's thread (and task id) on each step while it holds the turn. On the holder's own thread, which is the only one that changes them while it holds the turn, that's an atomic store without the queue's lock, so the holder never waits behind a stopped waiter. A connection on another thread takes the lock. A connection that somehow stepped on another thread is then checked on the thread it really runs on.
- **An exited thread:** on macOS, `thread_info` on the port of an exited thread fails, and on Linux the `/proc` entry is gone. Either counts as no progress. A test ends a holder's thread without closing its connection, through a C-level helper in the test, and checks that the waiter fails within two busy timeouts.

## 3. What a stuck holder gives

A holder is stuck when rules 1 to 4 all fail for two consecutive checks:

- a task that opened a transaction and then awaits (the existing "abandoned" case), **even while a sibling task on the same isolate spins**;
- a thread blocked on a channel, a lock or a network read while it holds the turn;
- two isolates that wait on each other;
- a holder whose thread has ended.

Each waiter fails after one to two busy timeouts, with a message that says so:

```
another connection of this program has an open write transaction on /path/app.db; its holder kept the write turn for 4120 ms and made no progress for the last 3000 ms (the busy timeout), with 2 waiters ahead
```

The message keeps "kept the write turn for N ms", which sqlite_turns' probes parse.

A holder that keeps making progress but never commits (an endless loop of statements in a transaction) is bounded by the cap, with the existing cap message.

## 4. Documentation

SYNTAX.md, line 2724, `busyTimeoutMs`. Today: "bounds each holder's write turn among this program's own writers". Proposed: "bounds how long a holder of the write turn among this program's own writers may make no progress (no statement run, SQLite not working for it, and its task not running or waiting for the CPU) before its waiters fail, which they notice within one to two timeouts. A holder that is slow, as when the system lowers the app's priority, is waited for up to `maxWaitMs`, so a long transaction shows up as latency for other writers rather than as errors".

SYNTAX.md, line 2743, `busy(message:)`: "one writer of this program held the write turn without progress past the busy timeout, the whole wait passed the cap, or another process held the lock past the timeout".

`SqliteError.busy` and its cases are unchanged; only when it is raised changes.

## 5. Test plan

Each check is a run test unless it says otherwise, and each has a negative control: a build of the fix with one rule disabled, where the test must fail.

- **Starved holder (the repro, the failing test).** `TestTurnsStarvedHolder` (tests/sqlite_turns_test.go) builds tests/testdata/turns/turns.vx and runs 3 rounds of 6 writers, each holding the turn 300 ms under a 3000 ms busy timeout. It runs with 2 CPU burners per core in the test process: under `taskpolicy -c background` on macOS, and under `SCHED_IDLE` (`chrt --idle 0`) on Linux. Every writer must succeed. Their `maxWaitMs` is 10 minutes, so the test isolates progress detection from the cap. Measured: under a machine load near 60, a 14-writer line passes the default 30 s cap, a failure that comes from the load, not from this design. On Linux CI the test is **required**: `VEX_TURNS_STARVE_REQUIRED=1` makes a missing `chrt` or a refused `SCHED_IDLE` a failure, never a silent skip, as `VEX_DAP_REQUIRED` does. Negative controls: main fails it, and so does the fix with rule 3 or rule 4 off.
- **Abandoned holder with a busy sibling (required by the head; the old design's negative control).** On one isolate, task A opens a transaction and awaits a long sleep, while task B spins. A waiter on another isolate must fail within two busy timeouts with the new message. Negative control: rule 4 without the task check, which keeps it waiting until the cap.
- **Other stuck holders.** The existing `sqlite_turns` cases (abandoned, by hand, late probe, immediate) keep their outputs. A holder blocked on `receiveSync()` of a channel no one sends on fails its waiter within two busy timeouts.
- **Suspension.** `TestTurnsPaused`: a holder steps inside a transaction while a waiter waits, and the test sends the whole process SIGSTOP for 3 busy timeouts, then SIGCONT, on macOS and Linux. The waiter must succeed. This is a behaviour test, and it has no end-to-end negative control. A pause of both threads spans at most one check boundary, and the check after SIGCONT still sees the steps from before the stop, so the two-valid-checks rule alone keeps it from failing (measured: it also passes with late checks counted). The late-check rule itself is tested where it can be isolated: `TestSqliteGlue/schedule` drives `vxsql_check_kind` and `vxsql_check_record` with synthetic times. Negative control: when a late check erases the run, the test fails. Second case: an **abandoned** holder (a task that awaits), with the process stopped in the middle of a window. After SIGCONT the waiter must still fail, within two busy timeouts, so the gap rule never turns a stuck holder into a live one.
- **Exited thread.** The C-level helper described in section 2, on macOS and Linux, in two cases: the holder's thread ends while it holds the turn, and it ends after being granted the turn but before it woke. In both, the waiter fails within two busy timeouts. Negative control: rule 3 without the exited check, which waits until the cap.
- **The cap.** A holder that runs a statement in a loop inside a transaction for longer than `maxWaitMs`: the waiter fails at the cap with the cap message.
- **Windows fallback.** A starved holder between statements fails its waiter after one to two busy timeouts (rules 1 to 3 only), and one that is stepping succeeds.
- **Sending a `Database` to another isolate** is a compile error (error test).
- **Guard on callbacks.** A Go test reads glue.c and fails if `sqlite3_create_function`, `sqlite3_update_hook`, `sqlite3_commit_hook`, `sqlite3_rollback_hook` or `sqlite3_progress_handler` appear without the in-step flag cleared around the call. It checks for a marker comment that the flag-clearing helper carries. Negative control: adding a bare `sqlite3_progress_handler` call makes it fail.
- **CI.** The full suite on every platform on the fix commit. Also `sqlite_turns` and `sqlite_concurrent` 20 times on macos-15-intel and on macos-latest, in a **new run on the fix commit**: no rerun of 51276132110 or of any earlier run. If they pass, #467's `SQLITE_ALONE` stopgap is removed in the same PR.

## 6. Open questions

Settled by the head on 2026-12-23: the default cap stays; progress is the connection's own activity; suspension is handled as in section 2. Still open: whether reading `/proc/self/task/<tid>/stat` at most once per busy timeout per waiter is acceptable on Android. It is one small read, and I expect it is.

## 7. Rejected

- **A longer default busy timeout.** It only moves the threshold. A starved holder can exceed any wall-clock bound, and a stuck one would be detected later.
- **Raising the holder's priority while it holds the turn** (priority inheritance). The OS's background clamp is meant to win, and iOS and Android don't let an app lift it.
- **Counting the holder's `sqlite3_step` calls as the only progress.** A holder in its own code between statements, as in the test, would look stuck. Rule 4 covers it, where the platform allows.
- **The holder thread's CPU time** (this note's first version). Sibling tasks on the same isolate would hide an abandoned holder (audit), and starved holders used almost no CPU (2 ms) anyway.
