//go:build !windows

package fsretry

import "syscall"

type errnoError = syscall.Errno

// Other systems let files be replaced while open.
func isSharingViolation(syscall.Errno) bool { return false }

func isAccessDenied(syscall.Errno) bool { return false }
