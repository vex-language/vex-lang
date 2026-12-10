package filelock

import (
	"os"
	"syscall"
	"unsafe"
)

var lockFileEx = syscall.NewLazyDLL("kernel32.dll").NewProc("LockFileEx")

// The flags of LockFileEx.
const (
	failImmediately = 1
	exclusiveLock   = 2
)

// The error LockFileEx returns when it fails immediately.
const errLockViolation syscall.Errno = 33

func lock(f *os.File, m mode) (bool, error) {
	var flags uintptr
	switch m {
	case exclusive:
		flags = exclusiveLock
	case try:
		flags = exclusiveLock | failImmediately
	case tryText:
		flags = exclusiveLock | failImmediately
	}
	var ol syscall.Overlapped
	if m == tryText {
		// A byte at 2^40, past any text, which stays readable.
		ol.OffsetHigh = 1 << 8
	}
	r, _, err := lockFileEx.Call(f.Fd(), flags, 0, 1, 0, uintptr(unsafe.Pointer(&ol)))
	if r == 0 {
		if err == errLockViolation {
			return false, nil
		}
		return false, err
	}
	return true, nil
}
