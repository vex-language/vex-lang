package fsretry

import "syscall"

type errnoError = syscall.Errno

// Windows error codes that syscall doesn't name.
const (
	errorSharingViolation syscall.Errno = 32
	errorLockViolation    syscall.Errno = 33
)

// Reports whether [e] says another process holds the file unshared.
func isSharingViolation(e syscall.Errno) bool {
	return e == errorSharingViolation || e == errorLockViolation
}

// Replacing a file another process has open fails with access denied.
func isAccessDenied(e syscall.Errno) bool { return e == syscall.ERROR_ACCESS_DENIED }
