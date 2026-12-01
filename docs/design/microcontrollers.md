# Microcontrollers

V-810 asks whether the Vex runtime can run with no operating system, no threads and a heap fixed at build time, blinking an LED and reading a sensor on an RP2040 or an ESP32-C3, and what that costs in flash and RAM. This note records what the spike built, how it was checked, what it measured, and what it decides for V-811 (registers and interrupts) and V-812 (`vex flash` and a serial monitor). It was written on 2026-12-01. No board was at hand, so everything ran in emulators; [Microcontrollers](../SYNTAX.md#microcontrollers-experimental) in the syntax reference is the user's guide.

## Decision

**Go for both, with the scope below.** The whole runtime, not a subset, runs on a Cortex-M0+ in about 20 to 45 KB of flash and a 16 to 64 KB heap, which leaves most of the RP2040's 2 MB of flash and 264 KB of RAM to the program. Async tasks, `await time.sleep`, generators, closures, maps, errors and the generational collector all work unchanged, with collections of about half a millisecond. What doesn't fit is what needs an operating system, and the build names it.

The RP2040 was chosen over the ESP32-C3: its Cortex-M0+ is the weaker of the two (no hardware division, no floating point, Thumb-1 only), so what fits there fits on most boards; QEMU and Renode both emulate it or a close relative; and its boot process needs nothing but a 256-byte boot2. The ESP32-C3 (RISC-V) would need a context switch and a register scan for RV32, and its ROM bootloader's image format; see [Other boards](#other-boards).

## What was built

### The build

`vex build --target rp2040 [--heap 64k] app.vx` writes `app.elf`. `--target mps2-an385` builds the same runtime for the Cortex-M3 board QEMU emulates, which tests use; it runs Thumb code the M0+ can run, and its linker script gives the program the RP2040's 264 KB of RAM. Both are `Target{OS: "none", Arch: "armv6m", Board: ...}` in `compiler/cc`, so `os.target == .none` and `os.arch == .armv6m`. These two enum cases exist only in microcontroller builds, so `match os.target` in existing programs needs no new case.

`compiler/cc/mcu.go` compiles the generated C with clang for `thumbv6m-none-eabi` (`-mcpu=cortex-m0plus -mfloat-abi=soft -Os`), `-DVX_FREESTANDING`, `-DVX_HEAP_SIZE`, and `-include vexmcu.h`, links with lld, `--gc-sections` and the board's linker script, and adds compiler-rt's builtins for ARMv6-M (division, 64-bit and floating-point arithmetic). Few clang installations ship those builtins, so `tools/mcu-sysroot.sh <dir>` builds them from LLVM 19.1.7's sources in a few seconds; `--sysroot` or `VEX_SYSROOT_ARMV6M` names the folder, and an SDK can bundle it in `toolchain/sysroots/armv6m`.

### The C library and the boards

`compiler/cc/mcu/`, embedded in `vex`:

- `vexmcu.h` declares the C library the runtime uses. What a microcontroller can provide is defined in `libc.c`: memory and strings, `printf` with exact float formatting (shortest round-trip digits, as on other systems), `strtod`, `qsort`, time from the board's clock, and approximate math. What it can't (files, `popen`, threads, `poll`, signals, `setjmp`) is declared but defined nowhere. Unused runtime functions disappear at link time, so a program that never opens a file links, and one that does fails with an undefined symbol that `vex` turns into `rp2040 has no operating system, so the program can't use files`.
- The heap is one static array of `--heap` bytes. C allocations grow up from its bottom and the collector's 1 KB pages are taken aligned from its top, sharing a free list sorted by address that merges neighbours. When an allocation doesn't fit, the C library calls back into the runtime for a full collection, and empty pages go back to the arena after each collection.
- `board_rp2040.c`: clocks from the 12 MHz crystal (125 MHz system, 48 MHz ADC), UART0 on GP0/GP1 at 115200 baud as the console, the 1 MHz timer for time and its alarm to wake the core from `wfi`, SIO pins, and the temperature sensor on ADC input 4. `board_mps2.c`: SysTick, semihosting for output and the exit code, and the board's two LEDs as pins.
- `boot2.S`, assembled into `boot2.c`: the 256 bytes the RP2040's boot ROM loads from flash and checks with a CRC-32 before running. It sets the flash interface to plain 03h reads, which every QSPI flash chip supports, and jumps to the program's vector table. It was written for Vex from the RP2040 datasheet rather than copied from the Pico SDK, so it is under Vex's own license; it is slower than the SDK's chip-specific boot2 that uses quad reads, and a later task can add those. A test recomputes its CRC.
- Linker scripts: `rp2040.ld` (flash at `0x10000000`) and `mps2.ld`, sharing `vexmcu.ld`.

### The runtime

Everything is in `vexrt.h` behind `#ifdef VX_FREESTANDING`; hosted builds compile the same code as before.

- No threads: mutexes and condition variables are no-ops, and the event loop's wait sleeps the core until the next timer or interrupt. Tasks, timers and channels between tasks keep working; isolates don't (they need `pthread_create`).
- The context switch and the collector's register scan gained an ARMv6-M version: Thumb-1 can't push `r8` to `r11` directly, so they pass through low registers.
- The collector keeps its design, with smaller constants: 1 KB pages, objects above 512 bytes allocated on their own, 32 mixed layouts, the first collection after a quarter of the heap, and smaller tables.
- Task stacks are 4 KB from the heap. Nothing guards the memory below a stack, so clang adds a call at the start of each function (`-finstrument-functions-after-inlining`) that compares the stack pointer with the running stack's limit, and a canary at the bottom of each stack is checked at each switch and collection. Running out prints the usual `stack overflow` message.
- A runtime error prints its message and source line to the console and halts; under QEMU the exit code comes back through semihosting.

`compiler/codegen/extern.go` had a bug that this work found: an extern with no parameters that returns a float was compiled as a call to `__builtin_<name>`, since an unknown name's arity (0) matched. It now checks the name is a known math function.

## How it was checked

- **QEMU** (`qemu-system-arm -M mps2-an385 -semihosting -icount shift=3`): `tests/mcu/*.vx` print and blink through tasks, churn the collector, format floats, overflow the stack and fail an index check, and `TestMicrocontroller` compares their output, standard error and exit codes. `-icount` runs the processor at a fixed 125 million instructions a second of virtual time, so sleeps and timings don't depend on the host.
- **Renode** (1.17.1) with the RP2040 models from github.com/matgla/Renode_RP2040 (MIT, pinned to a commit, cloned at test time and not vendored): `tools/renode-rp2040.sh` runs `examples/mcu/blink.vx` built for `rp2040`, through the real boot ROM image, our boot2, clocks, UART, timer alarms, SIO and ADC. It prints six LED toggles read back from the SIO output register and `temperature 25.7 C` for the model's 25.5 degrees. The models' PIO is left out, since it needs a native library built only for x86-64; Vex doesn't use PIO. The models' ADC needs a running clock source, which is how the spike found that clk_adc must come from PLL_USB as the Pico SDK does it, not from the crystal.
- **CI**: the `microcontroller` job installs clang, lld, LLVM and QEMU from Ubuntu, builds and caches the builtins, runs `TestMicrocontroller` (and builds `examples/mcu` for the RP2040, checking they stay under 64 KB of flash), then downloads Renode and runs the blink example on the emulated RP2040.
- Not checked: real hardware. Timing on a real Pico will be slower than the figures below where code runs from flash through the XIP cache, and the boot2 and clock setup have only met emulated flash and PLLs.

## Measurements

Built for `rp2040` with `-Os` and the default 64 KB heap; flash is code and constants (the `.text` section, including 256 bytes of boot2), RAM is variables, heap and the 8 KB main stack.

| Program | Flash | RAM |
|---|---|---|
| `println("hi")` | 19.1 KB | 74.9 KB |
| `tests/mcu/hello.vx`: a list of 1000 ints, `reduce`, a float | 28.3 KB | 74.9 KB |
| Blink only: a pin and `await time.sleep` in a loop | 23.7 KB | 74.9 KB |
| `examples/mcu/blink.vx`: blink, read back, read the temperature, print floats | 30.6 KB | 74.9 KB |
| `tests/mcu/runtime.vx`: linked lists, maps, generators, enums, float printing, two tasks | 45.0 KB | 74.9 KB |

- RAM is the heap plus about 9 KB: 8 KB of main stack, 0.75 KB of initialized data and 0.5 KB of runtime state. `--heap 16k` brings every program above to about 26 KB of RAM.
- The largest pieces of the smallest program are the collector (`vx_collect_now`, 3.5 KB), `printf` with float formatting (2.2 KB, pulled in by any printing), and compiler-rt's soft double arithmetic. Every program pays for the event loop and the collector whether it allocates or not.
- The stack check at the start of each function adds about 9% to flash (41 to 45 KB for `runtime.vx`).
- Heap use: printing 2000 interpolated strings peaks at 7 KB and runs in an 8 KB heap. A loop that builds 20-node linked lists and keeps a sliding window of 8 of them runs with a 16 KB heap, peaking at 15 KB; at 64 KB it peaks at 41 KB, since collections wait for a quarter of the heap to fill.
- Collection pauses, measured as the slowest iteration of that loop (an iteration without a collection takes about 30 µs): 0.49 ms with a 16 KB heap, 0.48 ms at 24 KB, 0.52 ms at 32 KB and 0.53 ms at 64 KB, in QEMU at 125 MIPS; Renode, which models the RP2040's clocks, gives 0.50 ms at 64 KB. Pauses barely change with the heap size, since most collections are minor and only look at young objects.
- With 2 KB pages, the first size tried, the same loop ran out of memory in a 32 KB heap: the collector doesn't move objects, and each kept list pinned a page of its own. 1 KB pages fixed it. Fragmentation, not the size of live data, is what limits small heaps.

## What doesn't work there

| Feature | Why | Message or behaviour |
|---|---|---|
| Isolates, `isolate.run`, `isolate.spawn` | No threads | Build error naming isolates |
| `vex:fs`, `os.cwd` | No files | Build error naming files |
| `input()` | No standard input; UART input belongs to V-811 | Build error naming standard input |
| `os.run`, `os.output` | No other programs | Build error |
| `os.setEnv` | No environment | Build error; `os.env` returns nil and `os.args()` is empty |
| `vex:random` | Seeds from `/dev/urandom` | Build error naming files; a seed from the ROSC or the ADC's noise would fix it |
| `datetime.now()`, local times | No time zones | Build error naming local time zones; `datetime.utc` works |
| `vex:net`, `vex:http`, `vex:mqtt`, `vex:sqlite`, `vex:storage`, `vex:crypto`, `vex:gpio`, `vex:i2c`, `vex:spi`, `vex:serial` | Built on the operating system or a C library | Build error naming the module |
| Sanitizers, `[c] frameworks` | Need a hosted toolchain | Build error |
| Math (`math.sin`, `math.sqrt`, ...) | Short implementations, not a full libm | Results may differ in the last digit |
| Deep recursion | Stacks are 8 KB (`main`) and 4 KB (tasks) | `stack overflow` message, then halt |

## Next steps

### V-811: registers and interrupts (go)

The runtime fits with room to spare, so the next step is letting Vex code, not C in `board_*.c`, drive the hardware. Scope:

- A way to read and write memory-mapped registers from Vex, such as a `vex:mmio` module with `read32(address)` and `write32(address, value)`, and set/clear aliases, compiled to volatile accesses, with the syntax approved first.
- Interrupt handlers written in Vex: a handler that runs outside the event loop can't allocate, since the collector isn't reentrant, so the likely shape is a handler that only sets a flag or pushes into a fixed ring buffer, waking the loop, which runs an ordinary async callback. This keeps `await` as the way to wait for a pin or a timer.
- Pins, the ADC, UART input and PWM for the RP2040 as a Vex module on top of those, replacing the `vx_board_*` externs, so `examples/mcu/blink.vx` uses an API like `vex:gpio`'s.
- A seed for `vex:random` from the ring oscillator.
- Smaller images, where they matter: leave the GC verifier (`VEX_GC_VERIFY`) and `printf`'s float path out when unused, and offer `--heap` with a smaller main stack.
- Keep Renode in CI, adding the models' GPIO and UART input to the checks.

### V-812: `vex flash` and a serial monitor (go, smaller)

- `vex build --target rp2040` should also write a UF2 file (a simple block format), so a Pico held in BOOTSEL mode takes the program by copying it to its USB drive; `vex flash` finds that drive (`RPI-RP2`) and copies the UF2. That needs no probe and no driver.
- `vex monitor [port]` opens a serial port at 115200 baud and prints what arrives, built on `vex:serial`. Until the program has a USB stack, the console is UART0, so the monitor talks to a USB-to-serial adapter or the Raspberry Pi Debug Probe on GP0/GP1. A USB CDC console on the RP2040 itself would let the Pico's own USB cable carry it, but it needs a USB device stack, which is a task of its own.
- Flashing through a debug probe (SWD, as `probe-rs` or OpenOCD do) is left for later.

### Other boards

The board layer is about 250 lines of C per board (clocks, console, timer, pins), and the rest is shared. Another Cortex-M0+ or M4 board needs only that file and a linker script. The ESP32-C3 would need the RV32 context switch and register scan in `vexrt.h`, its ROM bootloader's image header, and compiler-rt for `riscv32`.

## Risks

- Nothing ran on a real Pico. The boot2, the clock setup and the UART divisors follow the datasheet and pass in Renode, but a board can still differ; the first V-811 step should try them on one.
- The collector doesn't move objects, so a heap can run out with little live data when long-lived objects are spread over many pages. 1 KB pages make this rare at 16 KB and above; a program that keeps many small objects for a long time should get a larger `--heap`.
- Timings come from emulators. Code runs from flash through a 16 KB cache on the RP2040, so a collection may take longer on a board than the 0.5 ms measured here.
- The stack check costs a call at the start of every function, about 9% of flash and some speed. The RP2040's MPU could guard the stack instead, but a fault while pushing the exception frame locks up a Cortex-M0+ rather than running a handler, so it would halt without a message.
