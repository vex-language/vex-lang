package main

import (
	"errors"
	"fmt"
	"strings"
	"syscall"
	"unsafe"
)

var (
	kernel32           = syscall.NewLazyDLL("kernel32.dll")
	procGetCommState   = kernel32.NewProc("GetCommState")
	procSetCommState   = kernel32.NewProc("SetCommState")
	procSetCommTimeout = kernel32.NewProc("SetCommTimeouts")
	procQueryDosDevice = kernel32.NewProc("QueryDosDeviceW")
	procSetConsoleMode = kernel32.NewProc("SetConsoleMode")
)

// The DCB structure that describes a port's settings.
type dcb struct {
	DCBlength  uint32
	BaudRate   uint32
	Flags      uint32
	wReserved  uint16
	XonLim     uint16
	XoffLim    uint16
	ByteSize   byte
	Parity     byte
	StopBits   byte
	XonChar    byte
	XoffChar   byte
	ErrorChar  byte
	EofChar    byte
	EvtChar    byte
	wReserved1 uint16
}

// The COMMTIMEOUTS structure.
type commTimeouts struct {
	ReadIntervalTimeout         uint32
	ReadTotalTimeoutMultiplier  uint32
	ReadTotalTimeoutConstant    uint32
	WriteTotalTimeoutMultiplier uint32
	WriteTotalTimeoutConstant   uint32
}

// A COM port.
type windowsPort struct {
	h syscall.Handle
}

// Opens the serial port [path], such as COM3, at [baud] baud, 8 data bits,
// no parity and one stop bit, with no flow control.
func openSerial(path string, baud int) (serialPort, error) {
	name := path
	if !strings.HasPrefix(name, `\\`) {
		name = `\\.\` + name
	}
	p, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}
	h, err := syscall.CreateFile(p, syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0, nil, syscall.OPEN_EXISTING, 0, 0)
	if err != nil {
		if errors.Is(err, syscall.ERROR_ACCESS_DENIED) {
			return nil, fmt.Errorf("can't open %s: another program has it open", path)
		}
		return nil, fmt.Errorf("can't open %s: %v", path, err)
	}
	var d dcb
	d.DCBlength = uint32(unsafe.Sizeof(d))
	if r, _, err := procGetCommState.Call(uintptr(h), uintptr(unsafe.Pointer(&d))); r == 0 {
		syscall.CloseHandle(h)
		return nil, fmt.Errorf("%s isn't a serial port: %v", path, err)
	}
	d.BaudRate = uint32(baud)
	// fBinary, with DTR and RTS on, which some adapters need to pass data.
	d.Flags = 1 | 1<<4 | 1<<12
	d.ByteSize, d.Parity, d.StopBits = 8, 0, 0
	if r, _, err := procSetCommState.Call(uintptr(h), uintptr(unsafe.Pointer(&d))); r == 0 {
		syscall.CloseHandle(h)
		return nil, fmt.Errorf("can't set %s to %d baud: %v", path, baud, err)
	}
	// Reads return what has arrived, waiting at most a tenth of a second.
	t := commTimeouts{ReadIntervalTimeout: 0xFFFFFFFF, ReadTotalTimeoutMultiplier: 0xFFFFFFFF, ReadTotalTimeoutConstant: 100}
	if r, _, err := procSetCommTimeout.Call(uintptr(h), uintptr(unsafe.Pointer(&t))); r == 0 {
		syscall.CloseHandle(h)
		return nil, fmt.Errorf("can't set up %s: %v", path, err)
	}
	return &windowsPort{h}, nil
}

func (p *windowsPort) Read(b []byte) (int, error) {
	var n uint32
	if err := syscall.ReadFile(p.h, b, &n, nil); err != nil {
		return 0, err
	}
	return int(n), nil
}

func (p *windowsPort) Write(b []byte) (int, error) {
	written := 0
	for written < len(b) {
		var n uint32
		if err := syscall.WriteFile(p.h, b[written:], &n, nil); err != nil {
			return written, err
		}
		written += int(n)
	}
	return written, nil
}

func (p *windowsPort) Close() error { return syscall.CloseHandle(p.h) }

// Puts the console [fd] in a mode that passes each key on as it is typed,
// without echoing it or turning Ctrl-C into a signal, and returns the
// function that restores it.
func makeRaw(fd int) (func(), error) {
	h := syscall.Handle(fd)
	var old uint32
	if err := syscall.GetConsoleMode(h, &old); err != nil {
		return nil, err
	}
	// Without line input, echo and processed input; with virtual terminal
	// input, so arrow keys arrive as escape sequences.
	mode := old&^(0x1|0x2|0x4) | 0x200
	if r, _, _ := procSetConsoleMode.Call(uintptr(h), uintptr(mode)); r == 0 {
		mode &^= 0x200
		if r, _, err := procSetConsoleMode.Call(uintptr(h), uintptr(mode)); r == 0 {
			return nil, err
		}
	}
	return func() { procSetConsoleMode.Call(uintptr(h), uintptr(old)) }, nil
}

// Returns the COM ports present now, in number order.
func systemSerialPorts() []string {
	buf := make([]uint16, 1<<16)
	for {
		r, _, err := procQueryDosDevice.Call(0, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		if r != 0 {
			buf = buf[:r]
			break
		}
		if !errors.Is(err, syscall.ERROR_INSUFFICIENT_BUFFER) || len(buf) >= 1<<22 {
			return nil
		}
		buf = make([]uint16, 2*len(buf))
	}
	return comPorts(splitMultiString(buf))
}
