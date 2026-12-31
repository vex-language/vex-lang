package main

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/vex-language/vex-lang/compiler/panics"
)

// More about `vex monitor`, for `vex help monitor`.
const monitorHelp = `Opens a serial port and shows what arrives, sending what you type. It is the
console of a board flashed with vex flash: an RP2040 prints to UART0 (GP0 sends,
GP1 receives) at 115200 baud, which reaches the computer through a
USB-to-serial adapter or a Raspberry Pi Debug Probe wired to those pins and
to ground. Ctrl-C or Ctrl-] quits.

Flags:
  --port path       the serial port, such as /dev/cu.usbserial-0001,
                    /dev/ttyUSB0 or COM3 (default: the only USB serial port
                    plugged in)
  --baud n          the speed (default 115200)

The port can also be given as the only argument. Keys go out as they are
typed, and Enter sends a newline. A program reads them with vex:rp2040's
rp2040.Uart(number: 0), whose readLine shows what is typed.
`

// The speed of the console of the boards vex builds for.
const defaultBaud = 115200

// An open serial port. Read waits at most a short time, returning no bytes
// and no error when nothing arrived.
type serialPort interface {
	io.ReadWriter
	Close() error
}

// Where the monitor reads keys from; tests replace it.
var monitorInput io.Reader = os.Stdin

func runMonitor(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("monitor", flag.ContinueOnError)
	fs.SetOutput(stderr)
	port := fs.String("port", "", "the serial port, such as /dev/ttyUSB0 or COM3")
	baud := fs.Int("baud", defaultBaud, "the speed of the port")
	fs.Usage = func() { fmt.Fprintln(stderr, "Usage: vex monitor [--port path] [--baud n]") }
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
	if len(positional) > 1 || len(positional) == 1 && *port != "" {
		fs.Usage()
		return exitUsage
	}
	if len(positional) == 1 {
		*port = positional[0]
	}
	p, name, code := openMonitor(*port, *baud, stderr)
	if code != exitOK {
		return code
	}
	return monitorTerminal(p, name, *baud, stdout, stderr)
}

// Opens the serial port [port] at [baud] baud, or the only USB serial
// port when [port] is empty, reporting problems to [stderr]. Returns the
// port, its name and the exit code to use when it fails.
func openMonitor(port string, baud int, stderr io.Writer) (serialPort, string, int) {
	if baud <= 0 {
		fmt.Fprintf(stderr, "vex: %d isn't a speed; use one such as 115200\n", baud)
		return nil, "", exitUsage
	}
	name, err := choosePort(port, systemSerialPorts())
	if err != nil {
		fmt.Fprintf(stderr, "vex: %v\n", err)
		return nil, "", exitError
	}
	p, err := openSerial(name, baud)
	if err != nil {
		fmt.Fprintf(stderr, "vex: %v\n", err)
		return nil, "", exitError
	}
	return p, name, exitOK
}

// Returns the port to open: [port] when it is set, else the only one of
// [ports].
func choosePort(port string, ports []string) (string, error) {
	switch {
	case port != "":
		return port, nil
	case len(ports) == 1:
		return ports[0], nil
	case len(ports) == 0:
		return "", fmt.Errorf("no USB serial port was found; plug in the USB-to-serial adapter wired to the board's console (GP0 and GP1 on a Pico), or name the port with --port")
	}
	return "", fmt.Errorf("several serial ports were found (%s); choose one with --port", strings.Join(ports, ", "))
}

// Shows the port [p], named [name], on this terminal until a key or a
// signal ends it, and returns the exit code.
func monitorTerminal(p serialPort, name string, baud int, stdout, stderr io.Writer) int {
	defer p.Close()
	stop := catchStop()
	defer stop.release()
	if monitorInput == os.Stdin && interactive(stdout) {
		if restore, err := makeRaw(int(os.Stdin.Fd())); err == nil {
			defer restore()
		}
	}
	fmt.Fprintf(stderr, "Connected to %s at %d baud; Ctrl-C or Ctrl-] quits\n", name, baud)
	if err := monitorPort(p, monitorInput, stdout, stop); err != nil {
		fmt.Fprintf(stderr, "\nvex: %v\n", err)
		return exitError
	}
	fmt.Fprintln(stderr)
	return exitOK
}

// The keys that end the monitor: Ctrl-C and Ctrl-].
const quitKeys = "\x03\x1d"

// Copies what arrives on [p] to [out] and what is read from [in] to [p],
// until [in] gives Ctrl-C or Ctrl-], a signal arrives on [stop], or the
// port fails, which it returns. The end of [in] only stops the sending.
func monitorPort(p serialPort, in io.Reader, out io.Writer, stop <-chan os.Signal) error {
	quit := make(chan error, 2)
	done := make(chan struct{})
	reading := make(chan struct{})
	crash := make(chan *panics.Worker, 2)
	report := func(w *panics.Worker) { crash <- w }
	panics.Go(report, func() {
		defer close(reading)
		panics.Plant("monitor-read")
		buf := make([]byte, 4096)
		for {
			select {
			case <-done:
				return
			default:
			}
			n, err := p.Read(buf)
			if n > 0 {
				out.Write(buf[:n])
			}
			if err != nil {
				quit <- fmt.Errorf("the serial port closed: %v", err)
				return
			}
		}
	})
	panics.Go(report, func() {
		panics.Plant("monitor-write")
		buf := make([]byte, 256)
		for {
			n, err := in.Read(buf)
			data := buf[:n]
			end := bytes.IndexAny(data, quitKeys)
			if end >= 0 {
				data = data[:end]
			}
			if len(data) > 0 {
				if _, err := p.Write(data); err != nil {
					quit <- fmt.Errorf("writing to the serial port failed: %v", err)
					return
				}
			}
			if end >= 0 {
				quit <- nil
				return
			}
			if err != nil {
				return
			}
		}
	})
	var err error
	var crashed *panics.Worker
	select {
	case err = <-quit:
	case <-stop:
	case crashed = <-crash:
	}
	close(done)
	<-reading
	if crashed == nil {
		select {
		case crashed = <-crash:
		default:
		}
	}
	panics.Rethrow([]*panics.Worker{crashed})
	return err
}

// The serial ports of USB adapters and boards, by system: FTDI, CP210x,
// CH340 and CDC devices such as the Raspberry Pi Debug Probe. On macOS
// these are the call-out devices, which don't wait for a carrier.
var serialPatterns = map[string][]string{
	"darwin": {"/dev/cu.usbserial*", "/dev/cu.usbmodem*", "/dev/cu.SLAB_USBtoUART*", "/dev/cu.wchusbserial*"},
	"linux":  {"/dev/ttyUSB*", "/dev/ttyACM*"},
}

// Returns the USB serial ports under the folder [root] (the file system's
// root when empty) on the system [goos], sorted.
func findSerialPorts(root, goos string) []string {
	var ports []string
	for _, pattern := range serialPatterns[goos] {
		matches, _ := filepath.Glob(filepath.Join(root, pattern))
		ports = append(ports, matches...)
	}
	slices.Sort(ports)
	return slices.Compact(ports)
}

var comName = regexp.MustCompile(`^COM(\d+)$`)

// Returns the COM ports among the Windows device [names], in number order.
func comPorts(names []string) []string {
	var ports []string
	for _, n := range names {
		if comName.MatchString(n) {
			ports = append(ports, n)
		}
	}
	slices.SortFunc(ports, func(a, b string) int {
		x, _ := strconv.Atoi(a[3:])
		y, _ := strconv.Atoi(b[3:])
		return x - y
	})
	return ports
}

// Returns the strings of [buf], a list of NUL-terminated UTF-16 strings.
func splitMultiString(buf []uint16) []string {
	var out []string
	start := 0
	for i, c := range buf {
		if c == 0 {
			if i > start {
				out = append(out, string(utf16.Decode(buf[start:i])))
			}
			start = i + 1
		}
	}
	return out
}
