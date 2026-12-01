package main

import (
	"bytes"
	"os"
	"syscall"
	"unsafe"
)

// Opens a new pseudo-terminal, returning its controlling side and the
// path of the other side.
func openPty() (*os.File, string, error) {
	f, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, "", err
	}
	var name [128]byte
	for _, req := range []uintptr{syscall.TIOCPTYGRANT, syscall.TIOCPTYUNLK, syscall.TIOCPTYGNAME} {
		var arg uintptr
		if req == syscall.TIOCPTYGNAME {
			arg = uintptr(unsafe.Pointer(&name[0]))
		}
		if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), req, arg); e != 0 {
			f.Close()
			return nil, "", e
		}
	}
	return f, string(name[:bytes.IndexByte(name[:], 0)]), nil
}
