package main

import (
	"fmt"
	"syscall"
)

const (
	ioctlGet = syscall.TCGETS
	ioctlSet = syscall.TCSETS
	crtscts  = 0x80000000

	// The speed bits of c_cflag, with CBAUDEX.
	cbaud = 0x100f
)

// The termios constants of the speeds Linux supports.
var linuxSpeeds = map[int]uint32{
	1200: syscall.B1200, 2400: syscall.B2400, 4800: syscall.B4800, 9600: syscall.B9600,
	19200: syscall.B19200, 38400: syscall.B38400, 57600: syscall.B57600, 115200: syscall.B115200,
	230400: syscall.B230400, 460800: syscall.B460800, 500000: syscall.B500000, 576000: syscall.B576000,
	921600: syscall.B921600, 1000000: syscall.B1000000, 1500000: syscall.B1500000, 2000000: syscall.B2000000,
	3000000: syscall.B3000000, 4000000: syscall.B4000000,
}

// Sets the speed of [t] to [baud], one of the speeds termios has a
// constant for.
func setSpeed(t *syscall.Termios, baud int) (bool, error) {
	speed, ok := linuxSpeeds[baud]
	if !ok {
		return false, fmt.Errorf("%d baud isn't a speed Linux supports; use one such as 9600 or 115200", baud)
	}
	t.Cflag = t.Cflag&^cbaud | speed
	t.Ispeed, t.Ospeed = speed, speed
	return false, nil
}

func setCustomSpeed(fd, baud int) error { return nil }
