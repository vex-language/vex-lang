package main

import (
	"syscall"
	"unsafe"
)

const (
	ioctlGet = syscall.TIOCGETA
	ioctlSet = syscall.TIOCSETA

	// CCTS_OFLOW | CRTS_IFLOW, hardware flow control.
	crtscts = 0x30000

	// IOSSIOSPEED of <IOKit/serial/ioss.h>, which sets any speed.
	iossiospeed = 0x80085402
)

// Sets the speed of [t] to [baud]. macOS speeds are plain numbers; those
// without a termios constant are set afterwards with [setCustomSpeed],
// which it reports by returning true.
func setSpeed(t *syscall.Termios, baud int) (bool, error) {
	custom := !standardBaud(baud)
	speed := uint64(baud)
	if custom {
		speed = 9600
	}
	t.Ispeed, t.Ospeed = speed, speed
	return custom, nil
}

// Sets the port [fd] to [baud] baud, which termios has no constant for.
func setCustomSpeed(fd, baud int) error {
	speed := uint64(baud)
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), iossiospeed, uintptr(unsafe.Pointer(&speed))); e != 0 {
		return e
	}
	return nil
}

// Reports whether macOS's termios has a constant for [baud].
func standardBaud(baud int) bool {
	switch baud {
	case 50, 75, 110, 134, 150, 200, 300, 600, 1200, 1800, 2400, 4800, 9600, 19200, 38400, 57600, 115200, 230400:
		return true
	}
	return false
}
