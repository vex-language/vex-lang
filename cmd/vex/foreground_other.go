//go:build !darwin && !linux

package main

// Reports whether a Ctrl-C from the terminal reached the program as well
// as vex, which only systems with process groups tell. On Windows a
// console's Ctrl-C reaches every process attached to it, and vex can't
// pass an interrupt on anyway.
func interruptShared() bool { return false }
