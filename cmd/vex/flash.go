package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/vex-language/vex-lang/compiler/cc"
)

// More about `vex flash`, for `vex help flash`.
const flashHelp = `Builds the program as a UF2 file and copies it to a board in BOOTSEL mode,
which then restarts and runs it. To put a Raspberry Pi Pico in BOOTSEL mode,
hold its BOOTSEL button while plugging it in: it shows up as a USB drive
named RPI-RP2, which vex finds by itself (in /Volumes on macOS, /media or
/run/media on Linux, and any drive letter on Windows). No driver or probe is
needed. The drive goes away when the board restarts, which macOS may report
as a disk that wasn't ejected properly.

The program can be a .vx file or a project folder, or a .uf2 or .elf file
built before.

Flags:
  --target board    the board (default: rp2040, the only one with a UF2 boot
                    loader so far)
  --heap size       the heap, as for vex build (default 64k)
  --sysroot dir     compiler-rt's builtins for the board (see vex help build)
  --drive dir       the board's drive, when it is mounted somewhere else
  --monitor         show the board's console after flashing (see vex help
                    monitor); the port opens before the copy, so nothing the
                    program prints at start is lost
  --port path       the serial port of --monitor (default: the only USB
                    serial port plugged in)
  --baud n          the speed of --monitor (default 115200)
`

// A board's boot loader drive.
type bootDrive struct {
	// The drive's name.
	label string

	// What its INFO_UF2.TXT file says after `Board-ID: `.
	boardID string
}

var bootDrives = map[string]bootDrive{
	"rp2040": {label: "RPI-RP2", boardID: "RPI-RP2"},
}

// The folder that drive searches start from; tests replace it.
var driveRoot = ""

// How long the board takes to restart after a copy at most, and how often
// vex looks; tests replace them.
var (
	restartTimeout = 15 * time.Second
	restartPoll    = 100 * time.Millisecond
)

func runFlash(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("flash", flag.ContinueOnError)
	fs.SetOutput(stderr)
	targetName := fs.String("target", "rp2040", "the board to build for")
	heap := fs.String("heap", "", "the heap of the program, such as 64k")
	sysroot := fs.String("sysroot", "", "the folder with compiler-rt's builtins for the board")
	drive := fs.String("drive", "", "the board's drive in BOOTSEL mode")
	monitor := fs.Bool("monitor", false, "show the board's console after flashing")
	port := fs.String("port", "", "the serial port of --monitor")
	baud := fs.Int("baud", defaultBaud, "the speed of --monitor")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "Usage: vex flash [file or folder] [--target board] [--heap size] [--sysroot dir] [--drive dir] [--monitor] [--port path] [--baud n]")
	}
	var positional []string
	for len(args) > 0 {
		if err := fs.Parse(args); err != nil {
			return exitUsage
		}
		if fs.NArg() == 0 {
			break
		}
		positional = append(positional, fs.Arg(0))
		args = fs.Args()[1:]
	}
	if len(positional) > 1 {
		fs.Usage()
		return exitUsage
	}
	program := target(positional)
	t, err := cc.ParseTarget(*targetName)
	if err != nil {
		fmt.Fprintf(stderr, "vex: %v\n", err)
		return exitUsage
	}
	boot, ok := bootDrives[t.Board]
	if !ok || !t.HasUF2() {
		fmt.Fprintf(stderr, "vex: %s has no UF2 boot loader to flash; use --target rp2040\n", t)
		return exitUsage
	}

	stop := catchStop()
	defer stop.release()
	name, data, code := flashImage(program, t, *heap, *sysroot, stdout, stderr)
	if code != exitOK {
		return code
	}
	if code, ok := stop.stopped(); ok {
		return code
	}

	dir := *drive
	if dir != "" {
		if !isBootDrive(dir, boot) {
			fmt.Fprintf(stderr, "vex: %s isn't the drive of %s in BOOTSEL mode: it has no INFO_UF2.TXT naming %s\n", dir, t, boot.boardID)
			return exitError
		}
	} else {
		found := findBootDrives(bootDriveCandidates(driveRoot, runtime.GOOS), boot)
		switch len(found) {
		case 0:
			fmt.Fprintf(stderr, "vex: no %s in BOOTSEL mode was found. Hold the board's BOOTSEL button while plugging it in, so it shows up as a drive named %s, then run vex flash again", t, boot.label)
			if runtime.GOOS == "linux" {
				fmt.Fprint(stderr, ". If the drive isn't mounted by itself, mount it (udisksctl mount -b /dev/sdX1) or name its folder with --drive")
			}
			fmt.Fprintln(stderr)
			return exitError
		case 1:
			dir = found[0]
		default:
			fmt.Fprintf(stderr, "vex: several boards in BOOTSEL mode were found (%s); choose one with --drive\n", strings.Join(found, ", "))
			return exitError
		}
	}

	var p serialPort
	var portName string
	if *monitor {
		var code int
		if p, portName, code = openMonitor(*port, *baud, stderr); code != exitOK {
			return code
		}
	}
	if err := copyToDrive(dir, name, data); err != nil {
		fmt.Fprintf(stderr, "vex: copying %s to %s failed: %v\n", name, dir, err)
		if p != nil {
			p.Close()
		}
		return exitError
	}
	if !waitGone(filepath.Join(dir, "INFO_UF2.TXT"), stop) {
		if p != nil {
			p.Close()
		}
		if code, ok := stop.stopped(); ok {
			return code
		}
		fmt.Fprintf(stderr, "vex: the board took %s but didn't restart; unplug it, hold BOOTSEL, plug it in and try again\n", name)
		return exitError
	}
	fmt.Fprintf(stderr, "Flashed %s to the %s at %s\n", name, t, dir)
	if p == nil {
		return exitOK
	}
	stop.release()
	return monitorTerminal(p, portName, *baud, stdout, stderr)
}

// Returns the name and contents of the UF2 file for [program] on [t]: a
// UF2 file as it is, an ELF file converted, or anything else built with
// `vex build`. Returns the exit code to use when it fails.
func flashImage(program string, t cc.Target, heap, sysroot string, stdout, stderr io.Writer) (string, []byte, int) {
	base := filepath.Base(program)
	switch strings.ToLower(filepath.Ext(program)) {
	case ".uf2":
		data, err := os.ReadFile(program)
		if err == nil {
			err = checkUF2(data, t)
		}
		if err != nil {
			fmt.Fprintf(stderr, "vex: %s: %v\n", program, err)
			return "", nil, exitError
		}
		return base, data, exitOK
	case ".elf":
		data, err := cc.ELFToUF2(program, t)
		if err != nil {
			fmt.Fprintf(stderr, "vex: %v\n", err)
			return "", nil, exitError
		}
		return strings.TrimSuffix(base, filepath.Ext(base)) + ".uf2", data, exitOK
	}
	tmp, err := os.MkdirTemp("", "vex-flash-")
	if err != nil {
		fmt.Fprintf(stderr, "vex: %v\n", err)
		return "", nil, exitError
	}
	defer os.RemoveAll(tmp)
	name := uf2Name(program)
	out := filepath.Join(tmp, name)
	build := []string{program, "--target", t.String(), "-o", out}
	if heap != "" {
		build = append(build, "--heap", heap)
	}
	if sysroot != "" {
		build = append(build, "--sysroot", sysroot)
	}
	// Without the temporary folder in what the build prints.
	var built strings.Builder
	code := runBuild(build, &built, stderr)
	io.WriteString(stdout, strings.ReplaceAll(built.String(), tmp+string(filepath.Separator), ""))
	if code != exitOK {
		return "", nil, code
	}
	data, err := os.ReadFile(out)
	if err != nil {
		fmt.Fprintf(stderr, "vex: %v\n", err)
		return "", nil, exitError
	}
	return name, data, exitOK
}

// Returns the name of the UF2 file of the program at [path]: a source
// file's name, or the folder's, with .uf2.
func uf2Name(path string) string {
	if info, err := os.Stat(path); err == nil && !info.IsDir() {
		return strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)) + ".uf2"
	}
	if abs, err := filepath.Abs(path); err == nil && filepath.Base(abs) != string(filepath.Separator) {
		return filepath.Base(abs) + ".uf2"
	}
	return "app.uf2"
}

// Returns why the UF2 file [data] can't be flashed to [t], or nil.
func checkUF2(data []byte, t cc.Target) error {
	blocks, err := cc.ParseUF2(data)
	if err != nil {
		return err
	}
	for _, b := range blocks {
		if b.Family != 0 && b.Family != t.UF2Family() {
			return fmt.Errorf("the file is for another chip (family %#08x), not %s", b.Family, t)
		}
	}
	return nil
}

// Returns the folders that may be a board's boot loader drive on the
// system [goos], under [root] when it isn't empty.
func bootDriveCandidates(root, goos string) []string {
	var patterns []string
	switch goos {
	case "darwin":
		patterns = []string{"/Volumes/*"}
	case "linux":
		patterns = []string{"/media/*", "/media/*/*", "/run/media/*/*", "/mnt/*"}
	case "windows":
		var drives []string
		for c := 'C'; c <= 'Z'; c++ {
			drives = append(drives, filepath.Join(root, string(c)+`:\`))
		}
		return drives
	}
	var dirs []string
	for _, p := range patterns {
		matches, _ := filepath.Glob(filepath.Join(root, p))
		dirs = append(dirs, matches...)
	}
	return dirs
}

// Returns the folders among [dirs] that are the drive [boot] describes,
// sorted.
func findBootDrives(dirs []string, boot bootDrive) []string {
	var found []string
	for _, d := range dirs {
		if isBootDrive(d, boot) {
			found = append(found, d)
		}
	}
	slices.Sort(found)
	return slices.Compact(found)
}

// Reports whether the folder [dir] is the drive [boot] describes: its
// INFO_UF2.TXT names the board.
func isBootDrive(dir string, boot bootDrive) bool {
	info, err := os.ReadFile(filepath.Join(dir, "INFO_UF2.TXT"))
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(info), "\n") {
		if id, ok := strings.CutPrefix(strings.TrimSpace(line), "Board-ID:"); ok && strings.TrimSpace(id) == boot.boardID {
			return true
		}
	}
	return false
}

// Writes [data] to the file [name] on the drive [dir]. The board restarts
// once it has every block, which can take the drive away before the file
// is closed, so a failure to close a file whose bytes all went out is
// ignored when the drive has gone.
func copyToDrive(dir, name string, data []byte) error {
	path := filepath.Join(dir, name)
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	err = errors.Join(f.Sync(), f.Close())
	if err != nil {
		if _, statErr := os.Stat(filepath.Join(dir, "INFO_UF2.TXT")); statErr != nil {
			return nil
		}
	}
	return err
}

// Waits for the file [path] on the boot loader drive to go, which it does
// when the board restarts. Returns false after [restartTimeout] or a
// signal from [stop].
func waitGone(path string, stop stopSignals) bool {
	deadline := time.Now().Add(restartTimeout)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err != nil {
			return true
		}
		select {
		case sig := <-stop:
			stop <- sig
			return false
		case <-time.After(restartPoll):
		}
	}
	return false
}
