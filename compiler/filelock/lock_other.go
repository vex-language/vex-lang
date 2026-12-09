//go:build !(darwin || linux || freebsd || netbsd || openbsd || dragonfly || windows)

package filelock

import "os"

// Systems without file locks rely on the atomic renames of their callers.
func lock(*os.File, mode) (bool, error) { return true, nil }
