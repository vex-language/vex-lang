// Package fsretry reads, renames and opens files shared with other
// processes, waiting out the moments Windows refuses them while another
// process holds or replaces them.
package fsretry

import (
	"errors"
	"io/fs"
	"os"
	"time"
)

// How long a call keeps trying before it returns the error.
const patience = 2 * time.Second

// Calls [f] until it succeeds, fails with an error [transient] rejects,
// or [patience] runs out, and returns its last error.
func retry(f func() error, transient func(error) bool) error {
	start := time.Now()
	wait := time.Millisecond
	for {
		err := f()
		if err == nil || !transient(err) || time.Since(start) > patience {
			return err
		}
		time.Sleep(wait)
		wait = min(2*wait, 100*time.Millisecond)
	}
}

// Moves the file at [from] to [to], replacing the file there, when no
// other process has that file open for long.
func Rename(from, to string) error {
	return retry(func() error { return os.Rename(from, to) }, busy)
}

// Returns the content of the file at [name] like [os.ReadFile], waiting
// while another process replaces it.
func ReadFile(name string) ([]byte, error) {
	var data []byte
	err := retry(func() error {
		var err error
		data, err = os.ReadFile(name)
		return err
	}, shared)
	return data, err
}

// Returns [fsys] with its files opened and read like [ReadFile].
func FS(fsys fs.FS) fs.FS { return retryFS{fsys} }

// A file system whose files are opened again while another process
// replaces them.
type retryFS struct{ fsys fs.FS }

func (r retryFS) Open(name string) (fs.File, error) {
	var f fs.File
	err := retry(func() error {
		var err error
		f, err = r.fsys.Open(name)
		return err
	}, shared)
	return f, err
}

func (r retryFS) ReadFile(name string) ([]byte, error) {
	var data []byte
	err := retry(func() error {
		var err error
		data, err = fs.ReadFile(r.fsys, name)
		return err
	}, shared)
	return data, err
}

func (r retryFS) ReadDir(name string) ([]fs.DirEntry, error) { return fs.ReadDir(r.fsys, name) }

func (r retryFS) Stat(name string) (fs.FileInfo, error) { return fs.Stat(r.fsys, name) }

// Reports whether [err] says another process has the file open without
// sharing it, or is replacing it.
func shared(err error) bool {
	var errno errnoError
	return errors.As(err, &errno) && isSharingViolation(errno)
}

// Reports whether [err] says the file can't be replaced or removed now
// because another process has it open.
func busy(err error) bool {
	var errno errnoError
	return errors.As(err, &errno) && (isSharingViolation(errno) || isAccessDenied(errno))
}
