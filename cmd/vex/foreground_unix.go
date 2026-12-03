//go:build darwin || linux

package main

import (
	"os"
	"syscall"
	"unsafe"
)

// Reports whether a Ctrl-C from the terminal reached the program as well
// as vex: vex runs in the terminal's foreground process group, which the
// program shares, so the terminal sent the interrupt to both. Passing it
// on would deliver it twice to a program that catches it.
func interruptShared() bool {
	tty, err := os.Open("/dev/tty")
	if err != nil {
		return false
	}
	defer tty.Close()
	var pgrp int32
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, tty.Fd(), uintptr(syscall.TIOCGPGRP), uintptr(unsafe.Pointer(&pgrp))); errno != 0 {
		return false
	}
	return int(pgrp) == syscall.Getpgrp()
}
