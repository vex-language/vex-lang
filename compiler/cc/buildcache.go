package cc

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/vex-language/vex-lang/compiler/filelock"
)

// How long an object stays in the build cache without being used.
const unusedLimit = 5 * 24 * time.Hour

// How often the build cache is trimmed, at most.
const trimInterval = 24 * time.Hour

// How stale an object's time may get before a build that uses it brings
// it up to date, so most builds don't write to the cache.
const usedResolution = time.Hour

// The file whose time records the last trim.
const trimMarker = "trim.txt"

// The file every build holds a shared lock on while it uses the build
// cache. Trimming takes the exclusive lock, so it only removes objects
// while no build is running, and is skipped while one is.
const useLock = "use.lock"

// The extension of the files that lock one entry while a build creates
// it, so builds running at once compile each object once.
const entryLockExt = ".lock"

// Returns the folder of the build cache, which keeps the compiled C
// libraries of the standard library, the objects of packages' C code and
// the declarations bound for read-only packages: `$VEX_BUILD_CACHE`, or
// `vex/build` in the system's cache folder.
func BuildCacheDir() (string, error) {
	if dir := os.Getenv("VEX_BUILD_CACHE"); dir != "" {
		return filepath.Abs(dir)
	}
	base, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "vex", "build"), nil
}

// Removes the build cache with everything in it, and returns its folder.
// It waits for the builds using the cache to finish, and builds after it
// compile what they need again.
func CleanBuildCache() (string, error) {
	dir, err := BuildCacheDir()
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		return dir, nil
	}
	lock := filepath.Join(dir, useLock)
	unlock, err := filelock.Lock(lock)
	if err != nil {
		return "", err
	}
	defer unlock()
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	for _, e := range entries {
		if e.Name() == useLock {
			continue
		}
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
	}
	// Removed while held, so a build waiting for it takes the lock on the
	// file made in its place. Windows keeps an open file, and the folder
	// with it.
	if os.Remove(lock) == nil {
		os.Remove(dir)
	}
	return dir, nil
}

// Marks the build cache as in use until the returned function is called,
// so no other process trims it meanwhile. When no build is using it, it
// is trimmed first. Builds hold the lock together and never wait for
// each other.
func holdBuildCache() (release func()) {
	dir := buildCache()
	if dir == "" {
		return func() {}
	}
	lock := filepath.Join(dir, useLock)
	if unlock, ok, err := filelock.TryLock(lock); err == nil && ok {
		now := time.Now()
		trimBuildCache(dir, now)
		trimUnits(filepath.Join(dir, unitsDir), now, unitCacheLimit, unitCacheKeep)
		unlock()
	}
	release, err := filelock.LockShared(lock)
	if err != nil {
		return func() {}
	}
	return release
}

// Waits until this process may create the cache entry at [path], so a
// build that needs an entry another is creating waits for it rather than
// compiling it too, and returns the function that lets the others go on.
func lockEntry(path string) func() {
	lock := strings.TrimSuffix(path, filepath.Ext(path)) + entryLockExt
	unlock, err := filelock.Lock(lock)
	if err != nil {
		// Publishing stays safe without the lock.
		return func() {}
	}
	return func() {
		// Removed while held, so a build waiting for it takes the lock
		// on the file made in its place, and finds the entry there.
		// Windows keeps an open file, which trimming removes later.
		os.Remove(lock)
		unlock()
	}
}

// Puts the finished file [tmp] at [path] in the cache, unless another
// build put an entry there first, and removes [tmp]. An entry is never
// replaced once there, so a build linking it never sees it change.
func publish(tmp, path string) error {
	err := os.Link(tmp, path)
	if err == nil || errors.Is(err, fs.ErrExist) {
		os.Remove(tmp)
		return nil
	}
	// File systems without hard links.
	if err := os.Rename(tmp, path); err != nil {
		if _, serr := os.Stat(path); serr == nil {
			os.Remove(tmp)
			return nil
		}
		return err
	}
	return nil
}

// Records that the object [path], whose details are [info], was used at
// [now], so trimming keeps it.
func markUsed(path string, info fs.FileInfo, now time.Time) {
	if now.Sub(info.ModTime()) > usedResolution {
		os.Chtimes(path, now, now)
	}
}

// Removes the objects in the build cache [dir] that no build has used
// for [unusedLimit], such as those of an older compiler, a library
// version since replaced or a target no longer built for, and temporary
// files and entry locks builds left. It does nothing when the last trim
// was less than [trimInterval] before [now]. The caller holds the
// exclusive lock on [useLock], so no build is running.
func trimBuildCache(dir string, now time.Time) {
	marker := filepath.Join(dir, trimMarker)
	if info, err := os.Stat(marker); err == nil && now.Sub(info.ModTime()) < trimInterval {
		return
	}
	if err := os.WriteFile(marker, nil, 0o644); err != nil {
		return
	}
	os.Chtimes(marker, now, now)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || e.IsDir() {
			continue
		}
		age := now.Sub(info.ModTime())
		switch {
		case (strings.HasSuffix(e.Name(), ".o") || strings.HasSuffix(e.Name(), ".vx") || strings.HasSuffix(e.Name(), depsExt)) && age > unusedLimit:
			os.Remove(filepath.Join(dir, e.Name()))
		case strings.HasSuffix(e.Name(), ".tmp") && age > trimInterval:
			os.Remove(filepath.Join(dir, e.Name()))
		case strings.HasSuffix(e.Name(), entryLockExt) && e.Name() != useLock:
			os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}
