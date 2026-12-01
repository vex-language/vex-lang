package cc

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// A C library the standard library keeps as source, such as SQLite's
// amalgamation, which takes too long to compile with every build. It is
// compiled once for each compiler and target into an object kept in the
// build cache, and that object is linked into each program.
//
// The object is always optimized and built without sanitizers or debug
// information, whatever the program's mode, so a debug build stays fast
// and sanitizers check the program's own code.
type Library struct {
	// Names the library in the cache, such as "sqlite".
	Name string

	// Identifies the library's sources, such as a hash of them: an object
	// is reused only by builds with the same version, flags, compiler and
	// target.
	Version string

	// The flags it is compiled with, after the target's.
	Flags []string

	// Returns the files to write before compiling: the first is compiled,
	// and the others are files it includes. It is only called when the
	// cache has no object for the build.
	Sources func() ([]File, error)
}

// Locks for the objects being compiled, so builds running at once in one
// process compile each object once.
var libraryLocks sync.Map

// Returns the path of the object for [lib] built by the compiler
// [command] for [target], compiling it when the cache has none. Without a
// cache folder it is compiled into [buildDir] every time.
func libraryObject(command []string, origin Origin, target Target, cross crossArgs, lib Library, buildDir string) (string, error) {
	args := []string{"-c", "-O2", "-w"}
	args = append(args, compileOnly(cross.front)...)
	args = append(args, lib.Flags...)
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%s\x00%q\x00%s\x00%d\x00%s\x00%q", lib.Name, lib.Version, command, compilerStamp(command[0]), origin, target, args)
	key := hex.EncodeToString(h.Sum(nil))[:20]

	dir := buildCache()
	if dir == "" {
		dir = buildDir
	}
	obj := filepath.Join(dir, lib.Name+"-"+key+".o")
	mu, _ := libraryLocks.LoadOrStore(obj, &sync.Mutex{})
	mu.(*sync.Mutex).Lock()
	defer mu.(*sync.Mutex).Unlock()
	if info, err := os.Stat(obj); err == nil && info.Size() > 0 {
		markUsed(obj, info, time.Now())
		return obj, nil
	}

	files, err := lib.Sources()
	if err != nil {
		return "", err
	}
	src, err := os.MkdirTemp(buildDir, lib.Name+"-")
	if err != nil {
		return "", err
	}
	for _, f := range files {
		if err := os.WriteFile(filepath.Join(src, f.Name), f.Text, 0o644); err != nil {
			return "", err
		}
	}
	// The object is written next to its place in the cache and renamed
	// there, so another process never reads half of one.
	tmp, err := os.CreateTemp(dir, lib.Name+"-*.tmp")
	if err != nil {
		return "", err
	}
	tmp.Close()
	defer os.Remove(tmp.Name())
	cargs := append(command[1:len(command):len(command)], args...)
	cargs = append(cargs, "-o", tmp.Name(), filepath.Join(src, files[0].Name))
	if out, err := exec.Command(command[0], cargs...).CombinedOutput(); err != nil {
		return "", fmt.Errorf("the C compiler (%s) failed on the %s library of the standard library\n%s", command[0], lib.Name, strings.TrimSpace(string(out)))
	}
	if err := os.Rename(tmp.Name(), obj); err != nil {
		// Another process may have put its copy there first, and Windows
		// doesn't replace a file in use.
		if _, serr := os.Stat(obj); serr == nil {
			return obj, nil
		}
		return "", err
	}
	return obj, nil
}

// Returns the folder that keeps compiled libraries, creating it and
// trimming it once a day, or "" when there is none to use; replaced in
// tests.
var buildCache = func() string {
	dir, err := BuildCacheDir()
	if err != nil {
		return ""
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return ""
	}
	trimOnce.Do(func() { trimBuildCache(dir, time.Now()) })
	return dir
}

// Returns the arguments of [front] that matter when compiling without
// linking: the target and sysroot, not the linker's options and inputs.
func compileOnly(front []string) []string {
	var out []string
	for _, a := range front {
		if a == "-static" || a == "-nostdlib" || strings.HasPrefix(a, "-fuse-ld=") || strings.HasSuffix(a, ".o") {
			continue
		}
		out = append(out, a)
	}
	return out
}

// Returns the path, size and time of the compiler [name], so an object
// built by a compiler that has since changed isn't reused.
func compilerStamp(name string) string {
	path, err := exec.LookPath(name)
	if err != nil {
		return name
	}
	info, err := os.Stat(path)
	if err != nil {
		return path
	}
	return fmt.Sprintf("%s %d %d", path, info.Size(), info.ModTime().UnixNano())
}
