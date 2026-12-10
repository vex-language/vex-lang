//go:build !windows

package tests

import (
	"os"
	"syscall"
	"time"
)

// Asks the process [p] for its stacks with SIGQUIT, and kills it if it
// hasn't ended [dumpWait] later.
func stopWithDump(p *os.Process) {
	if p.Signal(syscall.SIGQUIT) != nil {
		p.Kill()
		return
	}
	time.AfterFunc(dumpWait, func() { p.Kill() })
}
