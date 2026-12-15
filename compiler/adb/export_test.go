package adb

import "time"

// Sets how long a sweep may take until the test ends.
func SetSweepTimeout(t interface{ Cleanup(func()) }, d time.Duration) {
	old := sweepTimeout
	sweepTimeout = d
	t.Cleanup(func() { sweepTimeout = old })
}

// Runs [Session.sweep] for [scope].
func (s *Session) Sweep(scope string) error { return s.sweep(scope) }
