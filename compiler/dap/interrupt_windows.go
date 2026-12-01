package dap

import "errors"

// Stops the running program [pid] as a pause does. Windows has no signal
// for it.
func interrupt(pid int) error {
	return errors.New("pausing a running program isn't supported on Windows")
}
