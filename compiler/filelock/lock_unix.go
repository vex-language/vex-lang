//go:build darwin || linux || freebsd || netbsd || openbsd || dragonfly

package filelock

import (
	"os"
	"syscall"
)

func lock(f *os.File, m mode) (bool, error) {
	how := syscall.LOCK_EX
	switch m {
	case shared:
		how = syscall.LOCK_SH
	case try, tryText:
		how = syscall.LOCK_EX | syscall.LOCK_NB
	}
	for {
		err := syscall.Flock(int(f.Fd()), how)
		switch err {
		case nil:
			return true, nil
		case syscall.EWOULDBLOCK:
			return false, nil
		case syscall.EINTR:
			continue
		}
		return false, err
	}
}
