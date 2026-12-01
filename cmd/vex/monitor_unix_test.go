//go:build darwin || linux

package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// A buffer that goroutines can write to and read from.
type sharedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *sharedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *sharedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// Waits until [read] returns text containing [want].
func waitFor(t *testing.T, what, want string, read func() string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(read(), want) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("%s never got %q; it has %q", what, want, read())
}

// Reads the controlling side of a pseudo-terminal into a buffer until it
// is closed. Reads fail while the other side isn't open, so they go on
// after a failure.
func readPty(master *os.File) *sharedBuffer {
	var got sharedBuffer
	go func() {
		buf := make([]byte, 256)
		for {
			n, err := master.Read(buf)
			got.Write(buf[:n])
			if errors.Is(err, os.ErrClosed) {
				return
			}
			if err != nil {
				time.Sleep(5 * time.Millisecond)
			}
		}
	}()
	return &got
}

// Runs `vex monitor` on one side of a pseudo-terminal, standing in for a
// USB-to-serial adapter, while the test plays the board on the other.
func TestMonitorPty(t *testing.T) {
	master, peer, err := openPty()
	if err != nil {
		t.Skip(err)
	}
	defer master.Close()
	board := readPty(master)
	keys, typing := io.Pipe()
	monitorInput = keys
	defer func() { monitorInput = os.Stdin }()

	var stdout, stderr sharedBuffer
	done := make(chan int, 1)
	go func() { done <- run([]string{"monitor", "--port", peer}, &stdout, &stderr) }()
	waitFor(t, "standard error", "Connected to "+peer+" at 115200 baud; Ctrl-C or Ctrl-] quits", stderr.String)

	master.Write([]byte("temperature 25.7 C\r\n"))
	waitFor(t, "the terminal", "temperature 25.7 C\r\n", stdout.String)
	typing.Write([]byte("led on\n"))
	waitFor(t, "the board", "led on\n", board.String)
	typing.Write([]byte("off\x1dignored"))
	select {
	case code := <-done:
		if code != exitOK {
			t.Errorf("code %d, %s", code, stderr.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Ctrl-] didn't end the monitor")
	}
	waitFor(t, "the board", "led on\noff", board.String)
	time.Sleep(50 * time.Millisecond)
	if strings.Contains(board.String(), "ignored") {
		t.Errorf("keys after Ctrl-] went out: %q", board.String())
	}
}

func TestMonitorPortEnds(t *testing.T) {
	master, peer, err := openPty()
	if err != nil {
		t.Skip(err)
	}
	defer master.Close()
	board := readPty(master)

	// Ctrl-C, which a raw terminal passes on as a byte.
	p, err := openSerial(peer, 9600)
	if err != nil {
		t.Fatal(err)
	}
	var out sharedBuffer
	if err := monitorPort(p, strings.NewReader("ab\x03cd"), &out, nil); err != nil {
		t.Error(err)
	}
	p.Close()
	waitFor(t, "the board", "ab", board.String)

	// A signal, after the keys have run out.
	p, err = openSerial(peer, 115200)
	if err != nil {
		t.Fatal(err)
	}
	stop := make(chan os.Signal, 1)
	result := make(chan error, 1)
	go func() { result <- monitorPort(p, strings.NewReader("xyz"), &out, stop) }()
	waitFor(t, "the board", "abxyz", board.String)
	master.Write([]byte("still here\n"))
	waitFor(t, "the terminal", "still here\n", out.String)
	stop <- os.Interrupt
	select {
	case err := <-result:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the signal didn't end the monitor")
	}
	p.Close()
}

// The port is raw, and the terminal raw mode leaves output processing
// and Enter as they were.
func TestSerialModes(t *testing.T) {
	master, peer, err := openPty()
	if err != nil {
		t.Skip(err)
	}
	defer master.Close()
	p, err := openSerial(peer, 115200)
	if err != nil {
		t.Fatal(err)
	}
	fd := p.(*unixPort).fd
	var tio syscall.Termios
	if err := termios(fd, ioctlGet, &tio); err != nil {
		t.Fatal(err)
	}
	if tio.Lflag&(syscall.ICANON|syscall.ECHO|syscall.ISIG) != 0 || tio.Oflag&syscall.OPOST != 0 || tio.Iflag&syscall.ICRNL != 0 || tio.Cflag&syscall.CSIZE != syscall.CS8 {
		t.Errorf("the port isn't raw: %+v", tio)
	}
	tio.Lflag |= syscall.ICANON | syscall.ECHO | syscall.ISIG
	tio.Oflag |= syscall.OPOST
	termios(fd, ioctlSet, &tio)
	restore, err := makeRaw(fd)
	if err != nil {
		t.Fatal(err)
	}
	var raw syscall.Termios
	termios(fd, ioctlGet, &raw)
	if raw.Lflag&(syscall.ICANON|syscall.ECHO|syscall.ISIG) != 0 || raw.Oflag&syscall.OPOST == 0 || raw.Iflag&syscall.ICRNL == 0 {
		t.Errorf("raw mode: %+v", raw)
	}
	restore()
	var back syscall.Termios
	termios(fd, ioctlGet, &back)
	if back.Lflag&syscall.ICANON == 0 {
		t.Error("the mode wasn't restored")
	}
	p.Close()
}
