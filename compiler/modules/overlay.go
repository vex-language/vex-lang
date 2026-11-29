package modules

import (
	"io/fs"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// A file system that shows some files with other text, and adds files
// that aren't on disk yet.
type overlay struct {
	fs.FS

	// The text of each replaced file, by its path within [FS].
	files map[string]string
}

// Returns [base], a file system rooted at [volume], with the files of
// [files], keyed by absolute path, replaced.
func newOverlay(base fs.FS, volume string, files map[string]string) *overlay {
	o := &overlay{FS: base, files: map[string]string{}}
	for p, text := range files {
		rel, ok := strings.CutPrefix(filepath.Clean(p), volume)
		if ok {
			o.files[filepath.ToSlash(rel)] = text
		}
	}
	return o
}

func (o *overlay) ReadFile(name string) ([]byte, error) {
	if text, ok := o.files[name]; ok {
		return []byte(text), nil
	}
	return fs.ReadFile(o.FS, name)
}

func (o *overlay) Stat(name string) (fs.FileInfo, error) {
	if text, ok := o.files[name]; ok {
		return overlayInfo{name: path.Base(name), size: int64(len(text))}, nil
	}
	return fs.Stat(o.FS, name)
}

func (o *overlay) ReadDir(name string) ([]fs.DirEntry, error) {
	entries, err := fs.ReadDir(o.FS, name)
	seen := map[string]bool{}
	for _, e := range entries {
		seen[e.Name()] = true
	}
	added := false
	for p, text := range o.files {
		if path.Dir(p) == name && !seen[path.Base(p)] {
			entries = append(entries, fs.FileInfoToDirEntry(overlayInfo{name: path.Base(p), size: int64(len(text))}))
			added = true
		}
	}
	if err != nil && !added {
		return nil, err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	return entries, nil
}

// The [fs.FileInfo] of a file that only the overlay has.
type overlayInfo struct {
	name string
	size int64
}

func (i overlayInfo) Name() string       { return i.name }
func (i overlayInfo) Size() int64        { return i.size }
func (i overlayInfo) Mode() fs.FileMode  { return 0o644 }
func (i overlayInfo) ModTime() time.Time { return time.Time{} }
func (i overlayInfo) IsDir() bool        { return false }
func (i overlayInfo) Sys() any           { return nil }
