package bind

import (
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// A file that already holds the bytes is left alone, other bytes replace
// it, and no temporary file is left behind.
func TestUpdateLockedSkipsSameBytes(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "bound.vx")
	never := func() bool { return false }
	gen := func(s string) func() ([]byte, error) { return func() ([]byte, error) { return []byte(s), nil } }
	if wrote, err := updateLocked(path, gen("one"), never); err != nil || !wrote {
		t.Fatalf("first write: %v, %v", wrote, err)
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	if wrote, err := updateLocked(path, gen("one"), never); err != nil || wrote {
		t.Fatalf("same bytes: %v, %v", wrote, err)
	}
	if info, err := os.Stat(path); err != nil || !info.ModTime().Equal(old) {
		t.Errorf("the same bytes were written again: %v, %v", info.ModTime(), err)
	}
	if wrote, err := updateLocked(path, gen("two"), never); err != nil || !wrote {
		t.Fatalf("new bytes: %v, %v", wrote, err)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "two" {
		t.Errorf("got %q, %v", b, err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("left %d files, want 1", len(entries))
	}
}

// Builds updating one file at once take turns: one generates and writes
// it, the others find it up to date.
func TestUpdateLockedTakesTurns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bound.vx")
	var generated, wrote atomic.Int32
	var wg sync.WaitGroup
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w, err := updateLocked(path, func() ([]byte, error) {
				generated.Add(1)
				time.Sleep(20 * time.Millisecond)
				return []byte("text"), nil
			}, func() bool {
				_, err := os.Stat(path)
				return err == nil
			})
			if err != nil {
				t.Error(err)
			}
			if w {
				wrote.Add(1)
			}
		}()
	}
	wg.Wait()
	if generated.Load() != 1 || wrote.Load() != 1 {
		t.Errorf("generated %d times and wrote %d, want 1 and 1", generated.Load(), wrote.Load())
	}
}
