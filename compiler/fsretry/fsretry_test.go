package fsretry

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A missing file fails at once rather than after the retries.
func TestMissingFileFailsAtOnce(t *testing.T) {
	dir := t.TempDir()
	start := time.Now()
	if _, err := ReadFile(filepath.Join(dir, "none")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("got %v, want a missing file", err)
	}
	if _, err := fs.ReadFile(FS(os.DirFS(dir)), "none"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("got %v, want a missing file", err)
	}
	if err := Rename(filepath.Join(dir, "none"), filepath.Join(dir, "other")); err == nil {
		t.Fatal("renamed a missing file")
	}
	if d := time.Since(start); d > patience/2 {
		t.Fatalf("took %v", d)
	}
}

// A file replaced by a rename reads with its new text.
func TestRenameReplaces(t *testing.T) {
	dir := t.TempDir()
	to := filepath.Join(dir, "to")
	from := filepath.Join(dir, "from")
	os.WriteFile(to, []byte("old"), 0o644)
	os.WriteFile(from, []byte("new"), 0o644)
	if err := Rename(from, to); err != nil {
		t.Fatal(err)
	}
	if b, err := fs.ReadFile(FS(os.DirFS(dir)), "to"); err != nil || string(b) != "new" {
		t.Fatalf("got %q, %v", b, err)
	}
}
