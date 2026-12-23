package dap

import (
	"fmt"
	"syscall"
)

var debugBreakProcess = syscall.NewLazyDLL("kernel32.dll").NewProc("DebugBreakProcess")

// Stops the running program [pid] as a pause does: Windows starts a thread
// in it that breaks into the debugger, which lldb reports as a breakpoint
// exception that the adapter's commands turn into a pause.
func interrupt(pid int) error {
	const access = syscall.PROCESS_QUERY_INFORMATION | 0x0002 | 0x0008 | 0x0010 | 0x0020 // create thread, VM operation, read, write
	h, err := syscall.OpenProcess(access, false, uint32(pid))
	if err != nil {
		return fmt.Errorf("can't pause the program: %v", err)
	}
	defer syscall.CloseHandle(h)
	if ok, _, err := debugBreakProcess.Call(uintptr(h)); ok == 0 {
		return fmt.Errorf("can't pause the program: %v", err)
	}
	return nil
}
