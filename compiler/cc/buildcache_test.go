package cc

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestTrimBuildCache(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	files := map[string]time.Duration{
		"sqlite-old.o":     6 * 24 * time.Hour,
		"sqlite-recent.o":  4 * 24 * time.Hour,
		"compress-new.o":   time.Minute,
		"sqlite-1.tmp":     2 * 24 * time.Hour,
		"sqlite-2.tmp":     time.Minute,
		"notes-of-user.md": 30 * 24 * time.Hour,
	}
	for name, age := range files {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		os.Chtimes(p, now.Add(-age), now.Add(-age))
	}
	left := func() []string {
		entries, _ := os.ReadDir(dir)
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		return names
	}

	trimBuildCache(dir, now)
	want := []string{"compress-new.o", "notes-of-user.md", "sqlite-2.tmp", "sqlite-recent.o", trimMarker}
	if got := left(); !slices.Equal(got, want) {
		t.Errorf("after trimming: %v, want %v", got, want)
	}

	// A day later the marker is recent, so nothing more goes until the
	// next day.
	trimBuildCache(dir, now.Add(12*time.Hour))
	if got := left(); !slices.Equal(got, want) {
		t.Errorf("trimmed again within a day: %v", got)
	}
	trimBuildCache(dir, now.Add(25*time.Hour))
	if got := left(); slices.Contains(got, "sqlite-recent.o") || !slices.Contains(got, "compress-new.o") {
		t.Errorf("trimmed a day later: %v", got)
	}
}

func TestMarkUsed(t *testing.T) {
	p := filepath.Join(t.TempDir(), "lib.o")
	os.WriteFile(p, []byte("x"), 0o644)
	now := time.Now()
	old := now.Add(-3 * 24 * time.Hour)
	os.Chtimes(p, old, old)
	info, _ := os.Stat(p)
	markUsed(p, info, now)
	if info, _ := os.Stat(p); now.Sub(info.ModTime()) > time.Minute {
		t.Errorf("an object used now keeps the time %v", info.ModTime())
	}
	recent := now.Add(-10 * time.Minute)
	os.Chtimes(p, recent, recent)
	info, _ = os.Stat(p)
	markUsed(p, info, now)
	if info, _ := os.Stat(p); !info.ModTime().Equal(recent) {
		t.Errorf("an object used recently was written again: %v", info.ModTime())
	}
}

func TestCleanBuildCache(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "build")
	t.Setenv("VEX_BUILD_CACHE", dir)
	if got, err := BuildCacheDir(); err != nil || got != dir {
		t.Fatalf("BuildCacheDir() = %q, %v", got, err)
	}
	if got, err := CleanBuildCache(); err != nil || got != dir {
		t.Errorf("cleaning a cache that isn't there: %q, %v", got, err)
	}
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "sqlite-abc.o"), []byte("x"), 0o644)
	if _, err := CleanBuildCache(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("the cache is still there: %v", err)
	}
}

// A build trims the cache only while no other build uses it, so an
// object another build is about to link stays.
func TestHoldBuildCache(t *testing.T) {
	dir := t.TempDir()
	saved := buildCache
	buildCache = func() string { return dir }
	defer func() { buildCache = saved }()
	old := filepath.Join(dir, "pkg-ui-core-old.o")
	put := func() {
		os.WriteFile(old, []byte("x"), 0o644)
		then := time.Now().Add(-6 * 24 * time.Hour)
		os.Chtimes(old, then, then)
		os.Remove(filepath.Join(dir, trimMarker))
	}
	put()
	release := holdBuildCache()
	put()
	other := holdBuildCache()
	if _, err := os.Stat(old); err != nil {
		t.Errorf("trimmed while another build used the cache: %v", err)
	}
	other()
	release()
	holdBuildCache()()
	if _, err := os.Stat(old); err == nil {
		t.Error("an unused cache wasn't trimmed")
	}
}

// Of two builds publishing the same entry, the first one's stays.
func TestPublishKeepsFirst(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pkg-a-b-key.o")
	for _, text := range []string{"first", "second"} {
		tmp := filepath.Join(dir, text+".tmp")
		os.WriteFile(tmp, []byte(text), 0o644)
		if err := publish(tmp, path); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(tmp); err == nil {
			t.Errorf("%s left its temporary file", text)
		}
	}
	if got, _ := os.ReadFile(path); string(got) != "first" {
		t.Errorf("entry %q", got)
	}
}
