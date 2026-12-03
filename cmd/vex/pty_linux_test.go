package main

import (
	"os"
	"strconv"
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
	var unlock int32
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), syscall.TIOCSPTLCK, uintptr(unsafe.Pointer(&unlock))); e != 0 {
		f.Close()
		return nil, "", e
	}
	var n uint32
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), syscall.TIOCGPTN, uintptr(unsafe.Pointer(&n))); e != 0 {
		f.Close()
		return nil, "", e
	}
	return f, "/dev/pts/" + strconv.Itoa(int(n)), nil
}
