# Microcontrollers

V-810 asks whether the Vex runtime can run with no operating system, no threads and a heap fixed at build time, blinking an LED and reading a sensor on an RP2040 or an ESP32-C3, and what that costs in flash and RAM. This note records what the spike built, how it was checked, what it measured, and what it decides for V-811 (registers and interrupts) and V-812 (`vex flash` and a serial monitor); [What V-811 built](#what-v-811-built) and [What V-814 built](#what-v-814-built) follow the work after it. It was written on 2026-12-01. No board was at hand, so everything ran in emulators; [Microcontrollers](../SYNTAX.md#microcontrollers-experimental) in the syntax reference is the user's guide.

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
- `board_rp2040.c`: clocks from the 12 MHz crystal (125 MHz system, 48 MHz ADC), UART0 on GP0/GP1 at 115200 baud as the console, the 1 MHz timer for time and its alarm to wake the core from `wfi`, SIO pins, and the temperature sensor on ADC input 4. Since V-814 the pins, the ADC and PWM are driven from Vex by `vex:rp2040`, and the board keeps only what interrupts and startup need. `board_mps2.c`: SysTick, semihosting for output and the exit code, and the board's two LEDs as pins.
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
| `input()` | No standard input; it would block every task | Build error naming standard input, pointing to `rp2040.Uart(number: 0).readLine()` on the RP2040 |
| `os.run`, `os.output` | No other programs | Build error |
| `os.setEnv` | No environment | Build error; `os.env` returns nil and `os.args()` is empty |
| `datetime.now()`, local times | No time zones | Build error naming local time zones; `datetime.utc` works |
| `vex:net`, `vex:http`, `vex:mqtt`, `vex:sqlite`, `vex:storage`, `vex:crypto`, `vex:gpio`, `vex:i2c`, `vex:spi`, `vex:serial` | Built on the operating system or a C library | Build error naming the module |
| Sanitizers, `[c] frameworks` | Need a hosted toolchain | Build error |
| Math (`math.sin`, `math.sqrt`, ...) | Short implementations, not a full libm | Results may differ in the last digit |
| Deep recursion | Stacks are 8 KB (`main`) and 4 KB (tasks) | `stack overflow` message, then halt |

## Next steps

### V-811: registers and interrupts (done)

Built on 2026-12-01; [What V-811 built](#what-v-811-built) below has the details. Left from the original scope, for later tasks:

- The ADC, UART input and PWM of the RP2040 in `vex:rp2040`, so `examples/mcu/blink.vx` can drop its `vx_board_*` externs; pins and alarms are done. Done in V-814.
- A seed for `vex:random` from the ring oscillator. Done in V-814.
- Smaller images, where they matter: leave the GC verifier (`VEX_GC_VERIFY`) and `printf`'s float path out when unused, and offer `--heap` with a smaller main stack.

### V-812: `vex flash` and a serial monitor (done)

The plan was: `vex build --target rp2040` should also write a UF2 file, so a Pico held in BOOTSEL mode takes the program by copying it to its USB drive, and `vex monitor` should open the UART console through a USB-to-serial adapter; a USB console and probe flashing come later. What was built, on 2026-12-01:

- **UF2 files.** `vex build --target rp2040 -o app.uf2` writes a UF2 file instead of the ELF file, chosen by the output's extension, as TinyGo does; without `.uf2` the build writes `app.elf` as before. `compiler/cc/uf2.go` takes each loadable segment of the ELF file at its load address (so `.data`, which runs from RAM, goes where the startup code copies it from), cuts flash into 256-byte pages aligned to 256 bytes with gaps inside a page filled with zeros, and writes one 512-byte block per page with the RP2040's family ID (`0xe48bff56`), as the Pico SDK's elf2uf2 does. A segment outside flash (`0x10000000` up to 16 MB) is an error rather than a block the boot ROM would ignore. `mps2-an385` has no UF2 boot loader, so `-o app.uf2` is an error there.
- **`vex flash [file or folder]`** builds the program as a UF2 file (or takes a `.uf2` file, whose blocks must be for the RP2040, or an `.elf` file), finds the boot loader's drive, copies the file, and waits for the drive to go, which means the board took every block and restarted. A drive is any folder whose `INFO_UF2.TXT` says `Board-ID: RPI-RP2`, among `/Volumes/*` on macOS, `/media/*`, `/media/*/*`, `/run/media/*/*` and `/mnt/*` on Linux, and the drive letters `C:` to `Z:` on Windows, so a renamed or second mount still counts; `--drive` names one mounted elsewhere. No drive, several drives, or a board that keeps its drive for 15 seconds after the copy each end with a message saying what to do (hold BOOTSEL while plugging the board in). The RP2350's drive says `Board-ID: RP2350` and isn't taken, since its family ID and boot image differ.
- **`vex monitor [--port path] [--baud 115200]`** is a serial console in Go, not in Vex: `vex:serial` is a Vex module that a program imports, and the toolchain needs the port before any program runs. It opens the port raw (8N1, no flow control) through termios on macOS and Linux (`IOSSIOSPEED` for speeds macOS has no constant for) and `SetCommState` on Windows, with reads that return after a tenth of a second so it can stop. It finds USB adapters by name: `/dev/cu.usbserial*`, `cu.usbmodem*` (CDC devices such as the Debug Probe), `cu.SLAB_USBtoUART*` and `cu.wchusbserial*` on macOS, `/dev/ttyUSB*` and `/dev/ttyACM*` on Linux, and the COM ports `QueryDosDevice` lists on Windows; one is used, several ask for `--port`. The terminal goes into a raw mode that passes keys on as typed, with Enter as a newline (`\n`, what a Vex program reading lines expects) and output newlines still shown as line breaks; Ctrl-C and Ctrl-] quit. `vex flash --monitor` opens the port before copying, so what the program prints as it starts isn't lost.
- **Checked:** a Go test writes a UF2 file from an ELF file with code and initialized data and compares it with the SHA-256 of what Microsoft's `uf2conv.py` writes for the same flat image; with the toolchain, `TestMicrocontrollerUF2` builds `examples/mcu/blink.vx`, checks that block 0 is boot2 with the CRC the boot ROM checks, and compares the blocks with `llvm-objcopy -O binary` output (byte for byte the same as `uf2conv.py`'s file, checked once by hand). Drive detection runs on fake mount folders, `vex flash` on a fake drive that goes away once the file arrives, and `vex monitor` on a pseudo-terminal pair, playing the board on one side, on macOS and Linux.
- **Not checked:** a real Pico. That the boot ROM takes the file, that each system mounts and unmounts the drive as expected, real USB-to-serial adapters, and the Windows serial port and console code (compiled and vetted in CI, but it has never opened a COM port) need a board and an adapter.
- Later: a USB CDC console on the RP2040 itself, so the Pico's own cable carries it (it needs a USB device stack), flashing through a debug probe (SWD, as `probe-rs` or OpenOCD do), and a reset into BOOTSEL from a running program.

### Other boards

The board layer is about 250 lines of C per board (clocks, console, timer, pins), and the rest is shared. Another Cortex-M0+ or M4 board needs only that file and a linker script. The ESP32-C3 would need the RV32 context switch and register scan in `vexrt.h`, its ROM bootloader's image header, and compiler-rt for `riscv32`.

## What V-811 built

V-811 lets Vex code drive the hardware: `vex:mmio` reads and writes memory-mapped registers and waits for interrupts, and `vex:rp2040`, written in Vex on it, has the RP2040's pins with edge interrupts, its timer alarms and its atomic register aliases. [Microcontrollers](../SYNTAX.md#microcontrollers-experimental) in the syntax reference has the API.

### Registers

`mmio.Register(address:)` is an extension type over the address, so it costs nothing at run time, with `read`, `write`, `setBits`, `clearBits`, `toggleBits`, `hasBits`, `readField`, `writeField` and `offset`. `read` and `write` call `vx_mmio_read32` and `vx_mmio_write32`, `static inline` functions of the runtime that compile to one `ldr` or `str` through a `volatile` pointer; an extern to a function of the runtime is a direct call, so they inline. Each method first checks that the address is a 32-bit multiple of 4, since the Cortex-M0+ faults on others, and stops with a message naming it; a register access with its check is about 16 bytes of code.

The API follows TinyGo's `volatile.Register32` (`Get`, `Set`, `SetBits`, `ClearBits`, `HasBits`, `ReplaceBits`) and Embedded Swift's MMIO (`read`, `write`, a register at an address), with Vex's names. Neither generated register structs (svd2rust, Swift MMIO's macros) nor typed fields were made: they need a code generator from SVD files, which can come later on top of `Register`. The RP2040's aliases are `atomicSetBits`, `atomicClearBits` and `atomicToggleBits`, added to `Register` by an extension in `vex:rp2040`, as the Pico SDK's `hw_set_bits`, `hw_clear_bits` and `hw_xor_bits`; on another chip `setBits` reads and writes, which an interrupt can't disturb, since interrupts never run Vex code.

### Interrupts

`compiler/cc/mcu/interrupts.c`, linked into every microcontroller program, holds `vx_irq`, the handler of every peripheral interrupt in the boards' vector tables except the RP2040's TIMER_IRQ_0, which stays the event loop's. It reads the interrupt's number from IPSR, asks the board to acknowledge it (`vx_board_irq_ack`), sets the interrupt's bit in a mask, counts it, and returns. It never runs Vex code or allocates: the collector isn't reentrant, and an allocation in a handler could find the heap halfway through a change.

An interrupt the board doesn't acknowledge is masked in the NVIC by the handler and unmasked by the next `wait`, as Embassy's interrupt executors do in Rust: a level-triggered peripheral would otherwise interrupt again at once, and Vex code clears its cause, such as a timer's flag, before it waits again. The RP2040's board acknowledges its alarms (TIMER_IRQ_1 to 3), clearing their flags, and its pins (IO_IRQ_BANK0), copying each pin's edges into a table and clearing them, so pins and alarms stay enabled and no edge is lost while no task waits.

`await interrupt.wait()` waits through the event loop's descriptor wait (`vx_fd_wait`), which already parks a task until `poll` reports its descriptor ready. A microcontroller has no descriptors, so `interrupts.c` defines `poll` over interrupts instead: each descriptor is a token holding the interrupt's number and the count of its firings when the task began to wait, ready once the count has moved. With interrupts off, `poll` looks at the counts and, finding none moved, sleeps the core with `wfi` until the next timer or interrupt, so a firing between the look and the sleep still wakes it. The event loop needed no change. Counting rather than a single bit wakes every task that waits for the interrupt, whichever of them then takes the bit that makes the next `wait` return at once.

`interrupts.c`'s `poll` replaces the undefined one that told a program it couldn't wait for files and sockets; the device modules that would call it with real descriptors are rejected before linking.

### Hosted builds and other boards

`vex:mmio` and `vex:rp2040` type-check everywhere, so `vex check` and the editor work on a laptop, but a build for another target stops with `vex:mmio can only be used on a microcontroller, with no operating system; build with --target rp2040, or --target mps2-an385 for QEMU`, and `vex:rp2040` builds only for the RP2040. A hosted program's code is unchanged.

### How it was checked

- **QEMU**: `tests/mcu/interrupts.vx` drives the MPS2 board's CMSDK timer through its registers, waits for its interrupt six times while another task sleeps, checks that the handler masked it, that a firing before the wait returns at once, that two waiting tasks both wake, and that `clear` forgets a firing; two more tests check the messages for a misaligned register and an interrupt the board doesn't have.
- **Renode**: `tests/mcu/rp2040/pins.vx` drives outputs, reads them back through `GPIO_OUT`, uses the timer's aliases, sleeps on alarms for 0, 1 and 1500 µs and on two at once, then waits for edges of three input pins that the run drives at set times (`tools/renode-rp2040.sh` takes `time:pin=level` steps): falling edges as a stream, both edges, and a debounced press that ignores a 5 ms glitch. `examples/mcu/button.vx` counts debounced presses of a bouncing button. CI runs both, after the blink example.
- Not checked: a real Pico, and the ADC's interrupt, which the Renode models don't connect (V-814 connects it for its test run).

### Cost

Built for `rp2040` with `-Os`:

- Every program, using the modules or not, gains 160 bytes of flash (the vector table's 25 more entries, `vx_irq` and the board's acknowledgement) and 148 bytes of RAM (the counts and the pins' edges); `println("hi")` goes from 19,136 to 19,296 bytes of flash.
- A register read or write with its check adds about 16 bytes. Waiting for an interrupt brings in the async machinery, as `await time.sleep` does: a program that writes a register and awaits one interrupt is 24.7 KB of flash.
- `examples/mcu/button.vx`, with pins, an alarm, a debounced edge stream and printing, is 32.8 KB of flash; `tests/mcu/rp2040/pins.vx` is 39 KB.

## What V-814 built

V-814, on 2026-12-01, finished the RP2040's peripherals in `vex:rp2040`: the ADC with the temperature sensor, PWM, input from the UART0 console, and a seed for `vex:random`. Everything but the UART's receive buffer and the seed is Vex on `vex:mmio`; [Microcontrollers](../SYNTAX.md#microcontrollers-experimental) in the syntax reference has the API and the decisions log has the naming.

### ADC

`rp2040.analogPin(26)` turns pin 26 to 29 into an ADC input (no function, digital input and pulls off) and gives an `AnalogPin(channel:)`; channel 4 is the temperature sensor, whose `TS_EN` bit the reads set. `read()` selects the channel, waits for `READY`, starts one conversion and waits for `READY` again: 96 cycles of the 48 MHz ADC clock, 2 µs, so it doesn't await, as the Pico SDK's `adc_read` doesn't. `voltage()` scales by 3.3 V and `rp2040.temperature()` applies the datasheet's 0.706 V at 27 °C and -1.721 mV/°C, which the board's C did before.

The awaitable form is `samples(perSecond:)`, a `Stream<int>`: it drains the FIFO, enables it with a threshold of 1 and its interrupt (ADC_IRQ_FIFO, 22), sets `DIV` so a conversion starts every 48 MHz / rate cycles, and starts free-running conversions (`START_MANY`). The stream yields what the FIFO holds, then awaits the interrupt. The board doesn't acknowledge it, so the handler masks it until the next wait, when the FIFO has been drained and its level interrupt has dropped. `DIV` limits the rate to 733 to 500,000 a second; slower rates are a `read()` after `time.sleep`, which the panic message says. A later `read()` stops free-running conversions and the FIFO, so a stream left with `break` doesn't keep the ADC.

### PWM

`rp2040.pwmPin(n, frequency:, duty:)` gives a `PwmPin(number:)`, on slice `n / 2 % 8` as channel A or B, selects function 4 and starts the slice. `setFrequency` takes the smallest divider (1 to 255 + 15/16, in sixteenths) that lets the wrap fit in 65,535 counts, so the duty has the finest steps, and keeps both channels' duties by rescaling their compare values; `setDuty` writes the channel's half of `CC` as fraction × (`TOP` + 1), so 1.0 holds the pin high. The frequency runs from 125 MHz / (255.94 × 65,535), about 7.46 Hz, to 62.5 MHz. The board takes PWM out of reset at start. `PwmPin` uses plain reads and writes rather than the atomic aliases: interrupts never run Vex code, so a read-modify-write can't be torn on one core.

### UART input

`rp2040.Uart(number: 0)` is the console. Its first read sets the receive FIFO's interrupt level to 4 bytes and enables the receive and receive-timeout interrupts (UART0_IRQ, 20); the timeout covers lines shorter than 4 bytes, after 32 bit times of silence. The board acknowledges the interrupt by moving every byte from the 32-byte FIFO into a 256-byte ring buffer, so the interrupt stays enabled and input that comes while no task reads isn't lost or left to overrun the FIFO. `vx_board_uart_read` takes the next byte from the buffer, or from the FIFO when the buffer is empty, with interrupts off. `readByte` awaits the interrupt when neither has one, and `read`, `readLine` and `lines` build on it. `readLine` ends a line at `\n`, `\r` or `\r\n`, echoes by default because `vex monitor` sends keys raw without showing them, and erases the last character on backspace (0x08 or 0x7f). UART1 isn't offered: it needs its pins and baud rate set, and nothing has needed it yet.

### Random seed

`vx_random_seed` in the runtime calls `vx_board_random_seed` in freestanding builds. On the RP2040 that reads the ring oscillator's `RANDOMBIT` 128 times a few cycles apart into a rotating 64-bit value started from the timer. The bit isn't uniform, but the oscillator runs apart from the crystal-driven system clock, and `vex:random` passes the seed through SplitMix64 before use. The MPS2 board seeds from the host's clock through semihosting.

### How it was checked

- **Renode** runs `tests/mcu/rp2040/peripherals.vx`. The script sets ADC channel 0 to 1.65 V and later 0.5 V and types four lines into UART0 (`tools/renode-rp2040.sh` gained `time:adcN=volts` and `time:uart=text` steps). The test reads 2048 and 1.65 V, then 620 after the change, reads a temperature in range, takes 5 samples at 10,000 a second in 0.4 to 2 ms, sets PWM frequencies and duties on two pins of one slice and reads them back, rolls a die, and reads a line with echo, two lines from a stream and raw bytes. `examples/mcu/console.vx` answers typed commands. CI runs both after the earlier RP2040 steps.
- The models have gaps, which the script fills or the tests avoid. The ADC's `IRQ` is never created or connected, and raising it would throw, so the script compiles a copy of the model with the line created and connects it to interrupt 22. The model also never lowers that line, so in Renode each wait for samples returns at once and the stream polls through the event loop; on a chip the line drops when the FIFO is drained. PWM has no model, so the script maps plain memory over its registers and the test checks what `vex:rp2040` writes, not a waveform. The UART model has no receive timeout, so in Renode a burst shorter than 4 bytes doesn't wake a reader; the test's lines are longer.
- **QEMU**: `tests/mcu/random.vx` uses `vex:random`'s shared generator and a seeded one on the MPS2 board, which also checks that the freestanding seed links.
- Not checked: a real Pico, so neither real ADC readings, PWM output on a scope, the UART's receive timeout, nor the quality of the ring oscillator's bits.

### Cost

Built for `rp2040` with `-Os`, against main before V-814:

- Every program gains 72 bytes of flash (the UART branch of the interrupt acknowledgement) and 264 bytes of RAM (the receive buffer); `println("hi")` goes from 20,060 to 20,132 bytes of flash.
- `examples/mcu/blink.vx` without its externs shrinks from 31,588 to 31,444 bytes. Reading the temperature in Vex costs 72 bytes more than the board's C did (26,884 against 26,812 for a program that prints it).
- On top of `println("hi")`: one `analogPin(26).read()` printed is 21,964 bytes; a PWM pin with a duty is 27,508, mostly soft floating point; awaiting `readLine` is 31,488 and a sample stream 29,892, which both bring in the async machinery; `vex:random` with one roll is 25,788.
- `examples/mcu/fade.vx` (PWM, ADC, temperature, sleeps) is 32,468 bytes, `examples/mcu/console.vx` 42,224, and `tests/mcu/rp2040/peripherals.vx` 48,872.

## Risks

- Nothing ran on a real Pico. The boot2, the clock setup and the UART divisors follow the datasheet and pass in Renode, but a board can still differ, and V-811's pins, alarms and interrupts have also met only Renode's models; the first program on a board should try them.
- The collector doesn't move objects, so a heap can run out with little live data when long-lived objects are spread over many pages. 1 KB pages make this rare at 16 KB and above; a program that keeps many small objects for a long time should get a larger `--heap`.
- Timings come from emulators. Code runs from flash through a 16 KB cache on the RP2040, so a collection may take longer on a board than the 0.5 ms measured here.
- The stack check costs a call at the start of every function, about 9% of flash and some speed. The RP2040's MPU could guard the stack instead, but a fault while pushing the exception frame locks up a Cortex-M0+ rather than running a handler, so it would halt without a message.
