//go:build !windows

package dap

import "syscall"

// Stops the running program [pid] as a pause does: lldb stops it at the
// signal and never passes the signal on.
func interrupt(pid int) error {
	return syscall.Kill(pid, syscall.SIGINT)
}
