package cc

import (
	"bytes"
	"debug/elf"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// The C library, startup code and linker scripts of microcontroller
// builds, written next to the generated C.
//
//go:embed mcu
var mcuFS embed.FS

// The heap of a microcontroller build when `--heap` doesn't name one.
const DefaultHeap = 64 << 10

// A microcontroller board: the files that start it and the memory it has.
type board struct {
	// The linker script and the C files of the board.
	script string
	files  []string

	// What the board is, for messages.
	about string

	// The bytes of RAM, for messages.
	ram int
}

var boards = map[string]board{
	"rp2040":     {"rp2040.ld", []string{"board_rp2040.c", "boot2.c"}, "the RP2040", 264 << 10},
	"mps2-an385": {"mps2.ld", []string{"board_mps2.c"}, "the MPS2 AN385 under QEMU", 264 << 10},
}

// Reports whether [t] is a microcontroller with no operating system.
func (t Target) Freestanding() bool { return t.OS == "none" }

// Returns the bytes [s] names, such as 65536, 64k or 1m, rounded up to a
// multiple of 8, or an error.
func ParseSize(s string) (int, error) {
	text := strings.ToLower(strings.TrimSpace(s))
	scale := 1
	switch {
	case strings.HasSuffix(text, "k"):
		scale, text = 1<<10, strings.TrimSuffix(text, "k")
	case strings.HasSuffix(text, "m"):
		scale, text = 1<<20, strings.TrimSuffix(text, "m")
	}
	n, err := strconv.Atoi(text)
	if err != nil || n <= 0 || n > (64<<20)/scale {
		return 0, fmt.Errorf("invalid size %q; use bytes or a number with k or m, such as 64k", s)
	}
	n *= scale
	if n < 8<<10 {
		return 0, fmt.Errorf("a heap of %s is too small; use 8k or more", s)
	}
	return (n + 7) &^ 7, nil
}

// Returns the bytes of flash and of RAM that the microcontroller program
// [path] takes: its code and constants, and its variables, heap and stack.
func ImageSize(path string) (flash, ram int, err error) {
	f, err := elf.Open(path)
	if err != nil {
		return 0, 0, err
	}
	defer f.Close()
	for _, s := range f.Sections {
		if s.Flags&elf.SHF_ALLOC == 0 {
			continue
		}
		if s.Type != elf.SHT_NOBITS {
			flash += int(s.Size)
		}
		if s.Flags&elf.SHF_WRITE != 0 {
			ram += int(s.Size)
		}
	}
	return flash, ram, nil
}

// Compiles [src] into the ELF program [out] for the microcontroller
// target of [opts], with the C library and startup code of its board.
func compileMCU(command []string, src, out string, opts Options) error {
	target := opts.target()
	b := boards[target.Board]
	if len(opts.Sanitize) > 0 {
		return fmt.Errorf("sanitizers can't be built into programs for %s", target)
	}
	if opts.Opt == "0" {
		return fmt.Errorf("a program for %s needs --opt 1 or more, since unoptimized code still calls the operating system's functions in branches that can't run", target)
	}
	if len(opts.Frameworks) > 0 {
		return fmt.Errorf("frameworks in package.toml (%s) can only be linked on macOS", strings.Join(opts.Frameworks, ", "))
	}
	if slices.Contains(opts.MCUModules, "rp2040") && target.Board != "rp2040" {
		return fmt.Errorf("vex:rp2040 drives the RP2040's own registers, so it can't be used on %s", b.about)
	}
	if names := mcuUnsupported(opts); len(names) > 0 {
		return fmt.Errorf("%s has no operating system, so %s can't be used there", target, strings.Join(names, ", "))
	}
	version, _ := exec.Command(command[0], append(command[1:len(command):len(command)], "--version")...).Output()
	if !bytes.Contains(version, []byte("clang")) {
		return fmt.Errorf("building for %s needs clang, which can target ARMv6-M; set CC to it", target)
	}
	builtins := mcuBuiltins(command, opts.Sysroot)
	if builtins == "" {
		return fmt.Errorf("building for %s needs compiler-rt's builtins for ARMv6-M, which give the Cortex-M0+ division and floating point; make them with tools/mcu-sysroot.sh <dir> from the repository, then name the folder with --sysroot or $%s", target, target.SysrootVar())
	}
	dir, err := os.MkdirTemp("", "vex-build-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	files, _ := fs.ReadDir(mcuFS, "mcu")
	for _, f := range files {
		text, _ := mcuFS.ReadFile("mcu/" + f.Name())
		if err := os.WriteFile(filepath.Join(dir, f.Name()), text, 0o644); err != nil {
			return err
		}
	}
	cfile := filepath.Join(dir, "main.c")
	if opts.KeepC != "" {
		cfile = opts.KeepC
	}
	if err := os.WriteFile(cfile, []byte(src), 0o644); err != nil {
		return err
	}
	heap := opts.Heap
	if heap == 0 {
		heap = DefaultHeap
	}
	args := append(command[1:len(command):len(command)], "-std=gnu11", "-fwrapv", "-w",
		"--target="+target.triple(), "-mcpu=cortex-m0plus", "-mfloat-abi=soft",
		"-ffreestanding", "-ffunction-sections", "-fdata-sections", "-finstrument-functions-after-inlining",
		"-DVX_FREESTANDING=1", "-DVX_HEAP_SIZE="+strconv.Itoa(heap),
		"-include", filepath.Join(dir, "vexmcu.h"), "-I", dir)
	level := "-Os"
	if opts.Debug {
		// At -O0 the calls in branches that can't run would still need
		// the operating system's functions.
		level = "-Og"
		args = append(args, "-g", "-gno-column-info")
	}
	if opts.Opt != "" {
		level = "-O" + opts.Opt
	}
	args = append(args, level)
	args = append(args, opts.defines()...)
	args = append(args, strings.Fields(os.Getenv("VEX_CFLAGS"))...)
	// Package sources are compiled into the temporary folder, since the
	// flags name files there.
	pkgObjs, archives, err := packageObjects(command, FromPath, target, args[len(command)-1:], opts.Packages, dir)
	if err != nil {
		return err
	}
	args = append(args, opts.Flags...)
	args = append(args, "-nostdlib", "-fuse-ld=lld", "-Wl,--gc-sections", "-Wl,-L,"+dir, "-Wl,-T,"+b.script,
		"-o", out, cfile, filepath.Join(dir, "libc.c"), filepath.Join(dir, "interrupts.c"))
	for _, f := range b.files {
		args = append(args, filepath.Join(dir, f))
	}
	args = append(args, pkgObjs...)
	args = append(args, opts.Sources...)
	args = append(args, archives...)
	for _, l := range opts.Libs {
		args = append(args, "-l"+l)
	}
	args = append(args, opts.LinkArgs...)
	args = append(args, builtins)
	cmd := exec.Command(command[0], args...)
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			return fmt.Errorf("running the C compiler (%s): %w", command[0], err)
		}
		text := strings.TrimSpace(output.String())
		if msg := mcuFailure(target, b, heap, text); msg != "" {
			return errors.New(msg)
		}
		if strings.Contains(text, "invalid linker name") || strings.Contains(text, "unable to execute command") && strings.Contains(text, "lld") {
			return fmt.Errorf("building for %s needs the lld linker; install it, such as with brew install lld or apt install lld\n%s", target, text)
		}
		return fmt.Errorf("the C compiler (%s) failed building for %s\n%s", command[0], target, text)
	}
	return nil
}

// Returns the `vex:` names of the standard library modules [names],
// joined for a message.
func mcuModuleNames(names []string) string {
	var out []string
	for _, n := range names {
		out = append(out, "vex:"+n)
	}
	return strings.Join(out, " and ")
}

// Returns the standard library modules among the C files of [opts], which
// need an operating system.
func mcuUnsupported(opts Options) []string {
	var names []string
	add := func(name string) {
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	for _, f := range opts.Files {
		switch name := strings.TrimSuffix(f.Name, filepath.Ext(f.Name)); name {
		case "gpio", "i2c", "serial", "spi", "net", "process", "storage":
			add("vex:" + name)
		default:
			add("vex:crypto")
		}
	}
	for _, l := range opts.Libraries {
		add("vex:" + l.Name)
	}
	return names
}

// The features a microcontroller lacks, by the C functions that need them.
var mcuMissing = []struct {
	syms []string
	what string
}{
	{[]string{"pthread_create"}, "isolates, which need threads"},
	{[]string{"fopen", "opendir", "readdir", "stat", "mkdir", "remove", "getcwd", "read", "close", "fread", "fclose"}, "files"},
	{[]string{"getline", "getc"}, "reading standard input"},
	{[]string{"popen", "pclose", "system", "fork", "waitpid", "kill"}, "running other programs"},
	{[]string{"setenv"}, "setting environment variables"},
	{[]string{"localtime_r", "tzset"}, "local time zones"},
	{[]string{"setjmp", "longjmp"}, "setjmp"},
	{[]string{"sigaction"}, "signals"},
}

var undefinedSymbol = regexp.MustCompile(`undefined symbol: (\S+)`)

// Returns what to tell about a microcontroller build for [target] on
// [b] with [heap] bytes of heap whose linker printed [output], or "" when
// it failed for reasons any build can have.
func mcuFailure(target Target, b board, heap int, output string) string {
	if strings.Contains(output, "'RAM'") && strings.Contains(output, "overflowed") {
		return fmt.Sprintf("the program doesn't fit in the %d KB of RAM of %s: its variables, its %d KB heap and its 8 KB stack are too large; choose a smaller heap with --heap\n%s", b.ram>>10, b.about, heap>>10, output)
	}
	if strings.Contains(output, "'FLASH'") && strings.Contains(output, "overflowed") {
		return fmt.Sprintf("the program doesn't fit in the flash of %s\n%s", b.about, output)
	}
	var needs []string
	for _, m := range undefinedSymbol.FindAllStringSubmatch(output, -1) {
		sym := strings.TrimPrefix(m[1], "_")
		var what string
		switch {
		case target.Board == "rp2040" && strings.HasPrefix(sym, "vx_board_"):
			return fmt.Sprintf("%s has no %s; vex:rp2040 drives its pins, ADC, PWM and UART, such as rp2040.temperature() for the temperature sensor", b.about, sym)
		case sym == "vx_board_temperature":
			return fmt.Sprintf("%s has no temperature sensor that vex can read (vx_board_temperature)", b.about)
		case strings.HasPrefix(sym, "vx_board_"):
			return fmt.Sprintf("%s has no %s", b.about, sym)
		}
		for _, f := range mcuMissing {
			if slices.Contains(f.syms, sym) {
				what = f.what
			}
		}
		if what != "" && !slices.Contains(needs, what) {
			needs = append(needs, what)
		}
	}
	if len(needs) > 0 {
		msg := fmt.Sprintf("%s has no operating system, so the program can't use %s", target, strings.Join(needs, " or "))
		if target.Board == "rp2040" && slices.Contains(needs, "reading standard input") {
			msg += "; await rp2040.Uart(number: 0).readLine() from vex:rp2040 reads a line from the console"
		}
		return msg
	}
	if undefinedSymbol.MatchString(output) {
		return fmt.Sprintf("linking failed: a C function named by an extern isn't defined; add its source or library to the [c] section of package.toml\n%s", output)
	}
	return ""
}

// Returns the path of compiler-rt's builtins for ARMv6-M: the compiler's
// own, else one in [sysroot], the folder named by $VEX_SYSROOT_ARMV6M or
// the SDK's toolchain/sysroots/armv6m. Returns "" when there is none.
func mcuBuiltins(command []string, sysroot string) string {
	t := Target{OS: "none", Arch: "armv6m"}
	args := append(command[1:len(command):len(command)], "--target="+t.triple(), "-mfloat-abi=soft", "--rtlib=compiler-rt", "-print-libgcc-file-name")
	if out, err := exec.Command(command[0], args...).Output(); err == nil {
		if path := strings.TrimSpace(string(out)); filepath.IsAbs(path) {
			if info, err := os.Stat(path); err == nil && !info.IsDir() {
				return path
			}
		}
	}
	dirs := []string{sysroot, os.Getenv(t.SysrootVar())}
	if exe, err := executable(); err == nil {
		dirs = append(dirs, filepath.Join(SDKRoot(exe), "toolchain", "sysroots", "armv6m"))
	}
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		for _, name := range []string{"lib/libclang_rt.builtins-armv6m.a", "lib/libclang_rt.builtins.a", "libclang_rt.builtins-armv6m.a"} {
			path := filepath.Join(dir, filepath.FromSlash(name))
			if info, err := os.Stat(path); err == nil && !info.IsDir() {
				if abs, err := filepath.Abs(path); err == nil {
					return abs
				}
				return path
			}
		}
	}
	return ""
}
