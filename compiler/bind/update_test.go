package bind

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A file that already holds the bytes is left alone, so builds writing
// it at once don't replace it under each other; other bytes replace it,
// and no temporary file is left behind.
func TestWriteFileSkipsSameBytes(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "bound.vx")
	if err := writeFile(path, []byte("one")); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	if err := writeFile(path, []byte("one")); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(path); err != nil || !info.ModTime().Equal(old) {
		t.Errorf("the same bytes were written again: %v, %v", info.ModTime(), err)
	}
	if err := writeFile(path, []byte("two")); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "two" {
		t.Errorf("got %q, %v", b, err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Errorf("left %d files, want 1", len(entries))
	}
}
