# Benchmarks

Small, classic programs written twice, in Vex (`main.vx`) and in Go (`main.go`), doing the same work and printing the same result. They show roughly where Vex stands against a mature compiled language with a garbage collector, and catch performance regressions in the compiler and runtime.

## Running

```sh
bench/run.sh                 # every benchmark, 5 runs each
bench/run.sh fib nbody       # only these
bench/run.sh -n 10 sort      # 10 runs
```

The script builds the compiler into `bin/vex` with `build.sh`, builds each Vex program with `vex build` (optimized with `-O3`, the default; `--debug` is the unoptimized mode) and each Go program with `go build`, and runs both once to check that they print exactly the same output. It stops with a diff if they don't. It then times each program and prints a Markdown table:

| Column | Meaning |
|---|---|
| Vex ms, Go ms | Median wall time of the runs |
| Vex/Go | Vex time divided by Go time: below 1 means Vex was faster |
| Vex KB, Go KB | Size of the executable |
| Vex MB RSS, Go MB RSS | Peak resident memory of one run, from `/usr/bin/time` |

It needs Go and a C compiler. With [hyperfine](https://github.com/sharkdp/hyperfine) installed it does the timing, after one warm-up run; otherwise a shell loop does, using `perl` or `python3` for the clock. Peak memory uses `/usr/bin/time -l` on macOS and `/usr/bin/time -v` (GNU time) on Linux, and shows `-` when that isn't available.

`--json FILE` also writes the results as JSON, for publishing: the date, the machine (CPU, cores, memory, system), the method, the versions of `vex`, Go and the C compiler, and for each benchmark its id, title and description from [benchmarks.tsv](benchmarks.tsv), the line it prints, and for Vex and Go the median, minimum and standard deviation in ms, the executable's size and the peak memory in bytes (`null` when unknown):

```sh
bench/run.sh --json results.json
```

Each program takes its problem size as an optional first argument, so one can also be run by hand:

```sh
go run ./cmd/vex run bench/nbody/main.vx -- 1000
go run ./bench/nbody 1000
```

`go test ./bench` builds every Vex program and runs it at a tiny size, checking the result it prints, so the suite keeps compiling as the language changes. It takes a few seconds.

## Performance guard

`bench/guard.sh --base <checkout>` builds the compiler of a base checkout and of this one, builds every benchmark with each at a reduced size and compares the instructions each program executes, counted with `perf stat -e instructions:u` when the machine allows it and otherwise with valgrind's cachegrind (`-n` runs per side, median compared). It prints a Markdown table, appends it to `$GITHUB_STEP_SUMMARY` when set, and exits 1 when a benchmark executes 5% or more instructions than on the base. Instruction counts are used because wall time on a shared runner is too noisy: base against base differed by at most 0.023% across 12 samples per benchmark, so the 5% limit sits more than 200 times above the noise and at half the 10% it has to catch. The `Performance guard` workflow runs it on pull requests that touch `compiler/codegen`, `compiler/modules/std`, `compiler/cc` or `bench`.

## What each one measures

| Benchmark | Work | Exercises |
|---|---|---|
| `fib` | Recursive Fibonacci of 40 | Function calls, int arithmetic with overflow checks |
| `nbody` | 10 million steps of the Jovian planets | Float math on struct fields |
| `spectral-norm` | Spectral norm of a 3000 × 3000 matrix | Float math, list indexing |
| `binary-trees` | Builds and walks binary trees up to depth 17 | Allocation and garbage collection |
| `fannkuch` | Fannkuch-redux of 10 | Swapping list elements in place |
| `mandelbrot` | Mandelbrot set on a 3000 × 3000 grid | Tight float loops |
| `strings` | Builds, joins, splits, replaces and searches strings | Interpolation, string methods, `+` |
| `loops` | Loops over a list, map, set, ranges and a custom Iterable, and `any`, `all`, `reduce` and `find` with capturing closures | Iteration and list helpers, which should allocate nothing |
| `maps` | 2 million inserts, 4 million lookups and 1 million removals, then word counts | Hash maps with int and string keys |
| `sort` | Sorts 3 million ints and 750,000 strings | `sort()`, `sorted()` |
| `json` | Encodes 1000 records to JSON and decodes them, 200 times | `vex:json` against `encoding/json` |
| `tasks` | A binary tree of 2 million async tasks, each awaiting the one it started | Task creation and `await` against goroutines and channels |
| `generators` | Filters, maps and sums 10 million values from an endless generator | Generators and lazy `Iterable` helpers against `iter.Seq` |

## Caveats

- These are small programs, each stressing one thing. They say little about a real app, whose time often goes to I/O, the UI and libraries.
- Timings move with the machine's load, temperature and power settings. Compare numbers taken on the same machine, close together, and rerun with more runs when a difference is small.
- Each version is written the plain, idiomatic way in its language, not tuned: no unsafe code, no hand-written SIMD, and no parallelism except where noted.
- Vex checks int overflow and list bounds; Go checks bounds but wraps on overflow. Hashes use the wrapping operators `&+` and `&*` in Vex, to compute the same numbers as Go.
- Vex's async tasks run on one thread, so `tasks` limits Go to one thread too (`GOMAXPROCS(1)`). It measures the cost of starting and awaiting tasks, not parallelism.
- `sort` uses Vex's stable sort and Go's `slices.Sort`, which isn't stable; with ints and strings the results are the same.
- Go's executables carry Go's runtime and aren't stripped. Vex's carry their small C runtime and use the system's C library.
- Results that print floats are rounded to 9 places. Compilers may fuse a multiply and an add into one instruction, which changes the last bits; at these sizes it doesn't change the printed digits on the machines tested.

## One measurement

On an Apple M3 (8 cores, 16 GB), macOS 26.4, Apple clang 21, Go 1.23.2, on 2026-11-28, with `bench/run.sh` and hyperfine. Other work was running on the machine at the time, so treat the numbers as rough.

| Benchmark | Vex ms | Go ms | Vex/Go | Vex KB | Go KB | Vex MB RSS | Go MB RSS |
|---|---:|---:|---:|---:|---:|---:|---:|
| binary-trees | 139.1 | 746.8 | 0.19 | 69 | 2207 | 22.2 | 21.9 |
| fannkuch | 221.1 | 192.0 | 1.15 | 70 | 2207 | 1.5 | 3.5 |
| fib | 378.5 | 575.0 | 0.66 | 69 | 2206 | 1.5 | 3.6 |
| generators | 721.3 | 132.3 | 5.45 | 72 | 2223 | 1.5 | 3.5 |
| json | 341.6 | 225.8 | 1.51 | 88 | 2722 | 22.2 | 9.7 |
| mandelbrot | 354.0 | 424.5 | 0.83 | 69 | 2206 | 1.5 | 3.5 |
| maps | 414.1 | 479.0 | 0.86 | 69 | 2207 | 195.1 | 156.7 |
| nbody | 439.6 | 501.4 | 0.88 | 69 | 2208 | 1.5 | 3.7 |
| sort | 681.6 | 449.9 | 1.52 | 69 | 2242 | 145.3 | 61.6 |
| spectral-norm | 492.9 | 493.7 | 1.00 | 69 | 2206 | 1.8 | 3.6 |
| strings | 548.0 | 508.5 | 1.08 | 69 | 2223 | 12.7 | 9.7 |
| tasks | 181.6 | 622.9 | 0.29 | 70 | 2207 | 7.4 | 127.6 |

## Micro benchmarks

`micro/` holds Vex programs that time parts of the runtime from inside, have no Go version and print their own medians. `run.sh` doesn't run them; build them in release mode and run them by hand:

```sh
bin/vex build bench/micro/isolates.vx -o /tmp/isolates && /tmp/isolates   # [items] [runs]
bin/vex build bench/micro/json.vx -o /tmp/json && /tmp/json                 # [records] [runs]
bin/vex build bench/micro/isolate_move.vx -o /tmp/move && /tmp/move         # [items] [runs]
bin/vex build bench/micro/gc_pause.vx -o /tmp/pause && /tmp/pause            # [trees] [frames]
VEX_ISOLATE_COPY=1 /tmp/move                                                 # the same, copying
```

`isolate_move.vx` times what the main isolate pays to take in `isolate.run` results that move, against copying them when run with `VEX_ISOLATE_COPY=1`: lists of 10,000 inline and heap structs, 10,000 posts decoded from JSON, and a 1 MB string and `Bytes`. For each it prints the round trip, the time main is busy with a result that is already waiting, and the objects main allocates for it; the results are in [docs/design/shared-values.md](../docs/design/shared-values.md).

`isolates.vx` times `isolate.run` and channel round trips, copying lists of 10,000 structs, a keyed list diff and decoding about 1 MB of JSON on the main isolate against in a worker, and sending a 1 MB string and `Bytes`. Its results are in [docs/design/shared-values.md](../docs/design/shared-values.md).

`json.vx` times `vex:json` on about 1 MB of JSON, 10,000 small records with ints, floats, bools, strings, optionals and a nested list and struct: decoding into Codable structs, compact and indented, reading into a `Json` value, encoding the structs, compact and indented, and writing the `Json` value back. For each it prints the median and fastest times, the speed of the fastest, and the objects and bytes one run allocates, in all and per MB of JSON. Its arguments are the number of records and of runs.

Decoding reads the text straight into the target type, and encoding writes into one growing buffer, so neither builds a `Json` value on the way. On the Apple M3 above, with other work running, the fastest of 21 runs over 1.27 MB before and after that change:

| | Before MB/s | After MB/s | Before allocations per MB | After allocations per MB |
|---|---:|---:|---:|---:|
| decode [Record] | 60 | 475 | 257,096 (12.2 MB) | 52,764 (2.1 MB) |
| decode [Record], indented | 95 | 609 | 158,019 (7.5 MB) | 32,430 (1.3 MB) |
| parse Json | 99 | 184 | 229,528 (10.5 MB) | 229,527 (10.5 MB) |
| encode [Record] | 45 | 525 | 259,069 (35.2 MB) | 1 object (1.0 MB) |
| encode [Record], indented | 35 | 529 | 159,233 (57.1 MB) | 1 object (1.0 MB) |
| write Json | 61 | 297 | 125,600 (26.2 MB) | 1 object (1.0 MB) |

The objects decoding allocates are now the result itself: each record, its strings, its list of tags and its point.

`gc_pause.vx` measures the collector's pauses, for [docs/design/gc.md](../docs/design/gc.md): a live heap of binary trees of about 3 MB each (7 trees for 20 MB, 20 for 60 MB, the default 60 for 180 MB) and frames that allocate short-lived trees and store young subtrees into old ones, then frames that write into one large list of pointers, collections while many tasks are paused, and a major collection at the bottom of a 50,000-frame recursion. For each case it prints the count, median, 99th percentile and longest minor and major pauses, and the most bytes one collection has scanned.

`go test ./bench` builds each one and checks the last line it prints at a tiny size, from the `micro` table in `bench_test.go`.

## Adding a benchmark

Make a folder with `main.vx` and `main.go` that print the same lines, ending with a `name(size) = result` line, and take the size as an optional first argument. Add a line to `benchmarks.tsv` with its id, title and description, separated by tabs, and add the folder to the `small` table in `bench_test.go` with a tiny size and the line the Go version prints at that size.
