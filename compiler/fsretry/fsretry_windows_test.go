package fsretry

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// Opens [path] the way another process holding it unshared would.
func openUnshared(t *testing.T, path string) syscall.Handle {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	h, err := syscall.CreateFile(p, syscall.GENERIC_READ, 0, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// Renaming onto and reading a file another process holds for a moment
// wait for it to let go.
func TestWaitsForHeldFile(t *testing.T) {
	dir := t.TempDir()
	to := filepath.Join(dir, "to")
	from := filepath.Join(dir, "from")
	os.WriteFile(to, []byte("old"), 0o644)
	os.WriteFile(from, []byte("new"), 0o644)
	h := openUnshared(t, to)
	if _, err := os.ReadFile(to); !shared(err) {
		syscall.CloseHandle(h)
		t.Fatalf("reading a held file: %v", err)
	}
	go func() {
		time.Sleep(200 * time.Millisecond)
		syscall.CloseHandle(h)
	}()
	if b, err := ReadFile(to); err != nil || string(b) != "old" {
		t.Fatalf("got %q, %v", b, err)
	}
	h = openUnshared(t, to)
	go func() {
		time.Sleep(200 * time.Millisecond)
		syscall.CloseHandle(h)
	}()
	if err := Rename(from, to); err != nil {
		t.Fatal(err)
	}
	if b, err := ReadFile(to); err != nil || string(b) != "new" {
		t.Fatalf("got %q, %v", b, err)
	}
}
