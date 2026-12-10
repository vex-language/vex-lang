package fsretry

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A rename over a file another process has open for a moment waits for
// it to let go, as a build replacing a bound file another build reads.
func TestRenameWaitsForOpenFile(t *testing.T) {
	dir := t.TempDir()
	to := filepath.Join(dir, "to")
	from := filepath.Join(dir, "from")
	os.WriteFile(to, []byte("old"), 0o644)
	os.WriteFile(from, []byte("new"), 0o644)
	f, err := os.Open(to)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(from, to); !busy(err) {
		f.Close()
		t.Fatalf("renaming over an open file: %v", err)
	}
	go func() {
		time.Sleep(200 * time.Millisecond)
		f.Close()
	}()
	if err := Rename(from, to); err != nil {
		t.Fatal(err)
	}
	if b, err := ReadFile(to); err != nil || string(b) != "new" {
		t.Fatalf("got %q, %v", b, err)
	}
}
