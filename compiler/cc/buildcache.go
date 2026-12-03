package cc

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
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

var trimOnce sync.Once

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
// Builds compile what they need again.
func CleanBuildCache() (string, error) {
	dir, err := BuildCacheDir()
	if err != nil {
		return "", err
	}
	if err := os.RemoveAll(dir); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	return dir, nil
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
// files a failed build left. It does nothing when the last trim was less
// than [trimInterval] before [now].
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
		case (strings.HasSuffix(e.Name(), ".o") || strings.HasSuffix(e.Name(), ".vx")) && age > unusedLimit:
			os.Remove(filepath.Join(dir, e.Name()))
		case strings.HasSuffix(e.Name(), ".tmp") && age > trimInterval:
			os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}
