// Package filelock holds locks on files that every process on the machine
// sees, so builds running side by side can share a folder.
package filelock

import (
	"os"
	"path/filepath"
)

// How a lock is taken.
type mode int

const (
	// Held by one process at a time; waits for the others.
	exclusive mode = iota

	// Held by any number of processes at once, while none holds the
	// exclusive lock; waits for that one.
	shared

	// Exclusive, but gives up at once when another process holds the lock.
	try

	// Like try, for a file whose holder writes text into it that others
	// read: on Windows the lock covers a byte past any text, since other
	// handles can't read a locked byte.
	tryText
)

// Waits until this process holds the lock on the file at [path], creating
// the file and its folder when missing, and returns the function that
// releases it. The lock is also released when the process ends.
func Lock(path string) (unlock func(), err error) {
	_, unlock, _, err = take(path, exclusive)
	return unlock, err
}

// Waits until no process holds the exclusive lock on the file at [path],
// then holds a lock on it shared with others, and returns the function
// that releases it.
func LockShared(path string) (unlock func(), err error) {
	_, unlock, _, err = take(path, shared)
	return unlock, err
}

// Takes the exclusive lock on the file at [path] when no other process
// holds a lock on it, and reports whether it did, without waiting.
func TryLock(path string) (unlock func(), ok bool, err error) {
	_, unlock, ok, err = take(path, try)
	return unlock, ok, err
}

// Takes the exclusive lock on the file at [path] like [TryLock], and also
// returns the locked file, through which the holder may write what it
// tells others about itself. Windows lets only that handle write the
// locked part, so the lock covers a byte far past the text.
func TryLockFile(path string) (f *os.File, unlock func(), ok bool, err error) {
	return take(path, tryText)
}

// Takes the lock on [path] in mode [m]. A lock on a file that was removed
// or replaced while waiting for it is taken again on the file now there,
// so a lock never guards a file nobody else can find.
func take(path string, m mode) (*os.File, func(), bool, error) {
	for {
		// The folder too may have been removed while waiting.
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return nil, nil, false, err
		}
		f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o644)
		if err != nil {
			return nil, nil, false, err
		}
		ok, err := lock(f, m)
		if err != nil || !ok {
			f.Close()
			return nil, nil, false, err
		}
		held, herr := f.Stat()
		now, nerr := os.Stat(path)
		if herr == nil && nerr == nil && os.SameFile(held, now) {
			return f, func() { f.Close() }, true, nil
		}
		f.Close()
	}
}
