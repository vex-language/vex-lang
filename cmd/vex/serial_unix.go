//go:build darwin || linux

package main

import (
	"errors"
	"fmt"
	"runtime"
	"syscall"
	"unsafe"
)

// A serial port opened through termios.
type unixPort struct {
	fd int
}

// Opens the serial port at [path] at [baud] baud, 8 data bits, no parity
// and one stop bit, with no flow control.
func openSerial(path string, baud int) (serialPort, error) {
	// Without O_NONBLOCK, opening a port can wait for a carrier signal that
	// USB adapters never raise.
	fd, err := syscall.Open(path, syscall.O_RDWR|syscall.O_NOCTTY|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, portError(path, err)
	}
	var t syscall.Termios
	if err := termios(fd, ioctlGet, &t); err != nil {
		syscall.Close(fd)
		if errors.Is(err, syscall.ENOTTY) {
			return nil, fmt.Errorf("%s isn't a serial port", path)
		}
		return nil, portError(path, err)
	}
	t.Iflag &^= syscall.IGNBRK | syscall.BRKINT | syscall.PARMRK | syscall.ISTRIP | syscall.INLCR | syscall.IGNCR | syscall.ICRNL | syscall.IXON | syscall.IXOFF | syscall.IXANY
	t.Oflag &^= syscall.OPOST
	t.Lflag &^= syscall.ECHO | syscall.ECHONL | syscall.ICANON | syscall.ISIG | syscall.IEXTEN
	t.Cflag &^= syscall.CSIZE | syscall.PARENB | syscall.CSTOPB | crtscts
	t.Cflag |= syscall.CS8 | syscall.CREAD | syscall.CLOCAL
	// Reads wait at most a tenth of a second, so the monitor can stop.
	t.Cc[syscall.VMIN] = 0
	t.Cc[syscall.VTIME] = 1
	custom, err := setSpeed(&t, baud)
	if err == nil {
		err = termios(fd, ioctlSet, &t)
	}
	if err == nil && custom {
		err = setCustomSpeed(fd, baud)
	}
	if err == nil {
		err = setBlocking(fd)
	}
	if err != nil {
		syscall.Close(fd)
		return nil, fmt.Errorf("can't set up %s: %v", path, err)
	}
	// Keep other programs from opening the port while the monitor has it.
	syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), syscall.TIOCEXCL, 0)
	return &unixPort{fd}, nil
}

// Returns the error for a port that couldn't be opened, with a hint for
// the usual causes.
func portError(path string, err error) error {
	switch {
	case errors.Is(err, syscall.EACCES) && runtime.GOOS == "linux":
		return fmt.Errorf("can't open %s: %v (add yourself to the dialout group: sudo usermod -aG dialout $USER, then log in again)", path, err)
	case errors.Is(err, syscall.EBUSY):
		return fmt.Errorf("can't open %s: another program has it open", path)
	}
	return fmt.Errorf("can't open %s: %v", path, err)
}

// Reads the termios settings of [fd] into [t], or sets them from it.
func termios(fd int, req uintptr, t *syscall.Termios) error {
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), req, uintptr(unsafe.Pointer(t))); e != 0 {
		return e
	}
	return nil
}

// Clears O_NONBLOCK on [fd], so reads wait as VTIME says.
func setBlocking(fd int) error {
	flags, _, e := syscall.Syscall(syscall.SYS_FCNTL, uintptr(fd), syscall.F_GETFL, 0)
	if e != 0 {
		return e
	}
	if _, _, e := syscall.Syscall(syscall.SYS_FCNTL, uintptr(fd), syscall.F_SETFL, flags&^syscall.O_NONBLOCK); e != 0 {
		return e
	}
	return nil
}

// Reads what has arrived, waiting at most a tenth of a second; it returns
// 0 bytes and no error when nothing came.
func (p *unixPort) Read(b []byte) (int, error) {
	n, err := syscall.Read(p.fd, b)
	if errors.Is(err, syscall.EINTR) || errors.Is(err, syscall.EAGAIN) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return n, nil
}

func (p *unixPort) Write(b []byte) (int, error) {
	written := 0
	for written < len(b) {
		n, err := syscall.Write(p.fd, b[written:])
		if errors.Is(err, syscall.EINTR) || errors.Is(err, syscall.EAGAIN) {
			continue
		}
		if err != nil {
			return written, err
		}
		written += n
	}
	return written, nil
}

// Closes the port. Linux keeps a terminal exclusive until its last
// descriptor closes, which for a pseudo-terminal can be long after, so the
// exclusive mode is cleared first.
func (p *unixPort) Close() error {
	syscall.Syscall(syscall.SYS_IOCTL, uintptr(p.fd), syscall.TIOCNXCL, 0)
	return syscall.Close(p.fd)
}

// Puts the terminal [fd] in a mode that passes each key on as it is typed,
// without echoing it or turning Ctrl-C into a signal, and returns the
// function that restores it. Output keeps turning newlines into a carriage
// return and a newline, and Enter still reads as a newline.
func makeRaw(fd int) (func(), error) {
	var old syscall.Termios
	if err := termios(fd, ioctlGet, &old); err != nil {
		return nil, err
	}
	t := old
	t.Iflag &^= syscall.IXON | syscall.IXOFF | syscall.INLCR | syscall.IGNCR
	t.Iflag |= syscall.ICRNL
	t.Lflag &^= syscall.ECHO | syscall.ECHONL | syscall.ICANON | syscall.ISIG | syscall.IEXTEN
	t.Cc[syscall.VMIN] = 1
	t.Cc[syscall.VTIME] = 0
	if err := termios(fd, ioctlSet, &t); err != nil {
		return nil, err
	}
	return func() { termios(fd, ioctlSet, &old) }, nil
}

// Returns the serial ports of USB adapters and boards plugged in now.
func systemSerialPorts() []string { return findSerialPorts("", runtime.GOOS) }
