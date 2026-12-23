# Write turns and slow holders

Status: proposal for review, 2026-12-23. Flake ledger row 62. It changes what `busyTimeoutMs` means for this program's own writers, so it is reviewed before any code.

## 1. The problem

`vex:sqlite` makes connections of one program that write the same file take turns (compiler/modules/std/sqlite/glue.c). Today a waiter gives up with `busy` once **one holder has held the turn for `busyTimeoutMs` of wall-clock time**, or once its whole wait passes the cap (`maxWaitMs`, default the larger of 4 busy timeouts and 30 s).

A holder that is merely slow, because the system gave its thread little CPU, then makes every waiter fail. That is normal on phones: iOS and Android lower an app's priority whenever it leaves the foreground, and Vex is mobile-first.

**Evidence** (macOS arm64; programs and logs in plan/evidence-row62/):

- CI: `sqlite_turns` "a long line" failed on macos-latest arm64 (#466, run 51276132110, job 158392333748). l12 reported that one holder kept the write turn for 9623 ms, past the 3000 ms busy timeout, with 0 waiters ahead. l13 reported 3128 ms. 12 rows were written instead of 14. It also failed on macos-15-intel (row 62). Each holder writes one row and busy-waits 300 ms.
- Repro: that test alone (`line.vx`, 14 isolates). It **passes** under full CPU load at normal priority (16 burners on 8 cores, longest hold 334 ms). It also passes with disk I/O throttled under an fsync-heavy load (longest hold 906 ms). It **fails** with only the CPU clamped (`taskpolicy -c background`) under the same CPU load: holds of 3.8 to 53 s, and failures in 2 of 3 rounds, then 3 of 3 rounds.
- Inside the holds, single `sqlite3_step` calls took 3 to 11 s: COMMIT 11.3 s, BEGIN IMMEDIATE 6.7 s. A counting busy handler saw **0 calls** in a failing run. So the time is SQLite's own work on a starved thread: no lock wait, and no I/O stall.

So the busy timeout, meant to catch a holder that is stuck, fires for a holder that is alive and making progress slowly.

## 2. Proposed rule

**The busy timeout bounds how long the holder makes no progress, not how long it holds the turn.**

- A waiter keeps waiting as long as the holder is making progress. Each time it wakes (at most once per busy timeout, as today), it checks whether the holder made progress since the last check. If so, the holder's stall clock restarts.
- **Progress** means the holder's thread used CPU time (any increase since the last check), or it is inside `sqlite3_step`. SQLite bounds its own waits inside a step by the busy timeout, against other processes.
- A waiter fails with `busy` when the holder has made **no progress for a whole busy timeout**: its thread used no CPU and was outside SQLite for that long.
- **The cap stays wall-clock.** `maxWaitMs`, and its default (the larger of 4 busy timeouts and 30 s), still bound the whole wait, so a waiter never waits forever behind a holder that keeps running and never commits. With the default cap, the CI failure (a 9.6 s hold) and most starved holds pass. A hold starved past 30 s, like the 53 s one in the repro, still fails, with the cap message, which names `maxWaitMs`. See open question 1.

Reading a thread's CPU time, from the thread the holder recorded when it took the turn:

| Platform | Call |
|---|---|
| macOS, iOS | `pthread_mach_thread_np` then `thread_info(THREAD_BASIC_INFO)`, user + system time |
| Linux, Android | `pthread_getcpuclockid` then `clock_gettime` |
| Windows | `OpenThread(THREAD_QUERY_LIMITED_INFORMATION)` once when the turn is taken, then `GetThreadTimes` |

If the call fails (the thread has exited), that counts as no progress. The holder's thread records nothing new: the waiter reads it, under the queue's mutex, only when it wakes.

## 3. What a stuck holder gives

A holder is stuck when its thread uses no CPU outside SQLite for a whole busy timeout:

- a task that opened a transaction and then awaits (the existing "abandoned" case, a sleeping task);
- a thread blocked on a channel, a lock or a network read while it holds the turn;
- two isolates that wait on each other;
- a holder whose thread has ended.

Each waiter fails after one busy timeout of no progress, as it fails after one busy timeout today, with a message that says so:

```
another connection of this program has an open write transaction on /path/app.db; its holder made no progress for 3000 ms (the busy timeout), with 2 waiters ahead
```

A holder that keeps running but never commits (an endless loop in a transaction) is bounded by the cap, with the existing cap message.

## 4. Documentation

SYNTAX.md, line 2724, `busyTimeoutMs`. Today: "bounds each holder's write turn among this program's own writers". Proposed: "bounds how long a holder of the write turn among this program's own writers may make no progress (use no CPU outside SQLite) before its waiters fail; a holder that is slow, as when the system lowers the app's priority, is waited for up to `maxWaitMs`".

SYNTAX.md, line 2743, `busy(message:)`: "one writer of this program held the write turn without progress past the busy timeout, the whole wait passed the cap, or another process held the lock past the timeout".

`SqliteError.busy` and its cases are unchanged; only when it is raised changes.

## 5. Test plan

- **The failing test (the repro).** `TestTurnsStarvedHolder` (tests/, macOS) builds `line.vx` and runs it 3 times under `taskpolicy -c background`, with 2 CPU burners per core in the test process. All 14 writers must succeed in every round. On Linux the same test runs the program under `SCHED_IDLE` (`chrt --idle 0`) where that is allowed, and skips otherwise. Windows skips, since it has no comparable clamp. **Negative control:** on main this test fails (it failed in 2 of 3 and 3 of 3 rounds locally). The PR also includes a run with the CPU-progress check removed, which fails.
- **Stuck holders still fail.** The existing `sqlite_turns` cases (abandoned, by hand, late probe) keep their outputs. A new run case: a holder that opens a transaction and blocks on `receiveSync()` of a channel no one sends on fails its waiter after one busy timeout, with the new message. Negative control: with the stall check replaced by "always progressing", the waiter stays until the cap and the case fails.
- **The cap still holds.** A holder in a busy loop inside a transaction for longer than `maxWaitMs`: the waiter fails at the cap with the cap message.
- **CPU-time reading.** A unit test in tests/ checks that the progress check reports a spinning thread as progressing and a blocked one as not, on macOS, Linux and Windows CI.
- **CI.** The full suite on all platforms, plus `sqlite_turns` and `sqlite_concurrent` 20 times on macos-15-intel and macos-latest. If they pass, #467's `SQLITE_ALONE` stopgap is removed in the same PR, and its arm64 failure (#466) gets a rerun.

## 6. Open questions for the head

1. **The default cap.** With the cap at the larger of 4 busy timeouts and 30 s, a hold starved past 30 s still fails. The alternative is no default cap while the holder is progressing (only `maxWaitMs` caps, when set), so an app pushed to the background never gets `busy` from its own writers. It would then wait as long as the holder keeps running. I recommend keeping the 30 s floor: it is a bound users can raise, and a 30 s stall on a foreground app is a bug worth a visible error.
2. **Other processes.** This covers this program's own writers only. Another process holding SQLite's lock is still SQLite's busy timeout, unchanged.

## 7. Rejected

- **A longer default busy timeout.** It only moves the threshold. A starved holder can exceed any wall-clock bound, and a stuck one would be detected later.
- **Raising the holder's priority while it holds the turn** (priority inheritance). The OS's background clamp is meant to win, and iOS and Android don't let an app lift it.
- **Counting the holder's `sqlite3_step` calls as the only progress.** A holder in its own code between statements, as in the test, would look stuck.
