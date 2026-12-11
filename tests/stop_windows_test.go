package tests

import "os"

// Kills the process [p]: Windows has no signal that asks for its stacks.
func stopWithDump(p *os.Process) { p.Kill() }
