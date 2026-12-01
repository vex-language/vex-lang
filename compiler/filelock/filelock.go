// Package filelock holds locks on files that every process on the machine
// sees, so builds running side by side can share a folder.
package filelock

import (
	"os"
	"path/filepath"
)

// Waits until this process holds the lock on the file at [path], creating
// the file and its folder when missing, and returns the function that
// releases it. The lock is also released when the process ends.
func Lock(path string) (unlock func(), err error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return nil, err
	}
	if err := lock(f); err != nil {
		f.Close()
		return nil, err
	}
	return func() { f.Close() }, nil
}
