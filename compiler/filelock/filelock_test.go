package filelock

import (
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestLockExcludes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "x.lock")
	var inside, most atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			unlock, err := Lock(path)
			if err != nil {
				t.Error(err)
				return
			}
			if n := inside.Add(1); n > 1 {
				most.Store(n)
			}
			time.Sleep(5 * time.Millisecond)
			inside.Add(-1)
			unlock()
		}()
	}
	wg.Wait()
	if most.Load() != 0 {
		t.Errorf("%d holders at once", most.Load())
	}
}

func TestSharedAndTry(t *testing.T) {
	path := filepath.Join(t.TempDir(), "use.lock")
	a, err := LockShared(path)
	if err != nil {
		t.Fatal(err)
	}
	b, err := LockShared(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, err := TryLock(path); ok || err != nil {
		t.Fatalf("took the exclusive lock beside shared ones: %v, %v", ok, err)
	}
	a()
	if _, ok, _ := TryLock(path); ok {
		t.Fatal("took the exclusive lock beside a shared one")
	}
	b()
	unlock, ok, err := TryLock(path)
	if !ok || err != nil {
		t.Fatalf("no exclusive lock once the shared ones went: %v, %v", ok, err)
	}
	done := make(chan struct{})
	go func() {
		release, err := LockShared(path)
		if err != nil {
			t.Error(err)
		} else {
			release()
		}
		close(done)
	}()
	select {
	case <-done:
		t.Fatal("took a shared lock beside the exclusive one")
	case <-time.After(50 * time.Millisecond):
	}
	unlock()
	<-done
}

// A lock waited for on a file that is removed meanwhile is taken on the
// file in its place.
func TestLockRemovedFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.lock")
	unlock, err := Lock(path)
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan func())
	go func() {
		release, err := Lock(path)
		if err != nil {
			t.Error(err)
		}
		got <- release
	}()
	time.Sleep(50 * time.Millisecond)
	os.Remove(path)
	unlock()
	release := <-got
	defer release()
	if _, err := os.Stat(path); err != nil {
		t.Errorf("the lock is on a removed file: %v", err)
	}
	if _, ok, _ := TryLock(path); ok {
		t.Error("the file in place isn't locked")
	}
}
