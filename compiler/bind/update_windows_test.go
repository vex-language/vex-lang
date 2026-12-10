package bind

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/vex-language/vex-lang/compiler/modules"
)

// Opens the file at [path] the way a scanner or another process's reader
// may, sharing reading but not deletion, so it can't be replaced, holds it
// for [d] and closes it. It reports on [opened] once the file is open.
func holdFile(t *testing.T, path string, d time.Duration, opened chan<- struct{}) {
	t.Helper()
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		t.Error(err)
		close(opened)
		return
	}
	h, err := syscall.CreateFile(name, syscall.GENERIC_READ, syscall.FILE_SHARE_READ, nil, syscall.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Errorf("holding %s: %v", path, err)
		close(opened)
		return
	}
	close(opened)
	time.Sleep(d)
	syscall.CloseHandle(h)
}

// A build writing the bound file that another build already wrote with the
// same bytes, while a third process holds it open for longer than renames
// are retried, succeeds: the file already says what it would write.
func TestWriteFileOverHeldSameBytes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bound.vx")
	data := []byte("// vex-bind: generated\n")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	opened := make(chan struct{})
	done := make(chan struct{})
	go func() { holdFile(t, path, 3*time.Second, opened); close(done) }()
	<-opened
	if err := writeFile(path, data); err != nil {
		t.Errorf("writing the same bytes over a held file: %v", err)
	}
	<-done
	if entries, _ := os.ReadDir(filepath.Dir(path)); len(entries) != 1 {
		t.Errorf("left %d files, want 1", len(entries))
	}
}

// Different bytes over a file another process holds open for longer than
// renames are retried can't be written; the error says why, and the old
// file and no temporary file are left.
func TestWriteFileOverHeldDifferentBytes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bound.vx")
	if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	opened := make(chan struct{})
	done := make(chan struct{})
	go func() { holdFile(t, path, 3*time.Second, opened); close(done) }()
	<-opened
	err := writeFile(path, []byte("new"))
	<-done
	if err == nil || !strings.Contains(err.Error(), "another program has it open") {
		t.Errorf("got %v, want an error saying another program has it open", err)
	}
	if b, _ := os.ReadFile(path); string(b) != "old" {
		t.Errorf("file holds %q, want the old bytes", b)
	}
	if entries, _ := os.ReadDir(filepath.Dir(path)); len(entries) != 1 {
		t.Errorf("left %d files, want 1", len(entries))
	}
}

// Builds regenerating a deleted bound file at once, while a reader holds
// the file open as soon as it appears, all succeed.
func TestUpdateRaceWithHeldFile(t *testing.T) {
	needClang(t)
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "native"), 0o755)
	if err := os.WriteFile(filepath.Join(dir, "native", "lib.h"), []byte("int lib_one(void);\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	proj := &modules.Project{CBinds: []modules.CBind{{Header: "native/lib.h", Prefixes: []string{"lib_"}, Out: "bound.vx"}}}
	path := filepath.Join(dir, "bound.vx")
	for round := range 3 {
		os.Remove(path)
		held := make(chan struct{})
		go func() {
			defer close(held)
			for start := time.Now(); time.Since(start) < 10*time.Second; time.Sleep(time.Millisecond) {
				if _, err := os.Stat(path); err == nil {
					opened := make(chan struct{})
					holdFile(t, path, 3*time.Second, opened)
					return
				}
			}
		}()
		var wg sync.WaitGroup
		errs := make([]error, 8)
		for i := range errs {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, errs[i] = Update(dir, proj, nil)
			}()
		}
		wg.Wait()
		<-held
		for i, err := range errs {
			if err != nil {
				t.Errorf("round %d, build %d: %v", round, i, err)
			}
		}
	}
}
