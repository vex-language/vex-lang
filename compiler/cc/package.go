package cc

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

// The C code of a package the program depends on, from the [c] section of
// its project file. Each of its C and Objective-C sources is compiled on
// its own, with the package's flags only, into an object kept in the
// build cache, so later builds and other projects using the same package
// reuse it.
type Package struct {
	// The name the package gives itself, for messages and object names.
	Name string

	// The package folder, whose headers are part of each object's key.
	Dir string

	// The `.c` and `.m` files to compile, and the built `.o` and `.a`
	// files to link, by absolute path.
	Sources []string

	// The flags its sources are compiled with, folders made absolute.
	Flags []string

	// The `.c` and `.m` files that stay in the host app across reloads,
	// by absolute path; see [Options.HostSources].
	Host []string
}

// Returns [pkgs] with their host sources as their only sources.
func hostPackages(pkgs []Package) []Package {
	var out []Package
	for _, p := range pkgs {
		if len(p.Host) > 0 {
			out = append(out, Package{Name: p.Name, Dir: p.Dir, Sources: p.Host, Flags: p.Flags})
		}
	}
	return out
}

// The extensions of the files a package's sources may include, whose
// contents are part of the key of each of its objects.
var headerExts = []string{".h", ".inc"}

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9_]`)

// Returns the objects and archives to link for the packages [pkgs]:
// their built `.o` files and the objects their sources compile to, then
// their `.a` files. Sources are compiled by [command] for [target] with
// the flags [base] followed by the package's, into [cache], where an
// object is reused while its source, the package's headers, the flags
// and the compiler stay the same. [base] must not name temporary files.
func packageObjects(command []string, origin Origin, target Target, base []string, pkgs []Package, cache string) (objs, archives []string, err error) {
	type job struct {
		pkg  *Package
		src  string
		hdrs string
		obj  string
	}
	var jobs []*job
	for i := range pkgs {
		pkg := &pkgs[i]
		hdrs := ""
		for _, src := range pkg.Sources {
			switch filepath.Ext(src) {
			case ".o":
				objs = append(objs, src)
			case ".a":
				archives = append(archives, src)
			default:
				if hdrs == "" {
					hdrs = headerHash(pkg.Dir)
				}
				j := &job{pkg: pkg, src: src, hdrs: hdrs}
				jobs = append(jobs, j)
				// Filled in once compiled.
				objs = append(objs, "")
			}
		}
	}
	errs := make([]error, len(jobs))
	limit := make(chan struct{}, runtime.NumCPU())
	var wg sync.WaitGroup
	for i, j := range jobs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			limit <- struct{}{}
			defer func() { <-limit }()
			j.obj, errs[i] = packageObject(command, origin, target, base, j.pkg, j.src, j.hdrs, cache)
		}()
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return nil, nil, err
		}
	}
	for i, j := 0, 0; i < len(objs); i++ {
		if objs[i] == "" {
			objs[i] = jobs[j].obj
			j++
		}
	}
	return objs, archives, nil
}

// Returns the path of the object of the source [src] of [pkg] in [cache],
// compiling it when the cache has none. [hdrs] is the hash of the
// package's headers.
func packageObject(command []string, origin Origin, target Target, base []string, pkg *Package, src, hdrs, cache string) (string, error) {
	text, err := os.ReadFile(src)
	if err != nil {
		return "", fmt.Errorf("C source %s of package '%s': %w", src, pkg.Name, err)
	}
	args := append([]string{"-c"}, base...)
	args = append(args, pkg.Flags...)
	if filepath.Ext(src) == ".m" {
		// Objective-C, with automatic reference counting.
		args = append(args, "-x", "objective-c", "-fobjc-arc")
	}
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%s\x00%q\x00%s\x00%d\x00%s\x00%q\x00%s\x00", pkg.Name, src, command, compilerStamp(command[0]), origin, target, args, hdrs)
	h.Write(text)
	key := hex.EncodeToString(h.Sum(nil))[:20]

	stem := strings.TrimSuffix(filepath.Base(src), filepath.Ext(src))
	name := "pkg-" + unsafeName.ReplaceAllString(pkg.Name, "_") + "-" + unsafeName.ReplaceAllString(stem, "_")
	obj := filepath.Join(cache, name+"-"+key+".o")
	if info, err := os.Stat(obj); err == nil && info.Size() > 0 {
		markUsed(obj, info, time.Now())
		return obj, nil
	}
	mu, _ := libraryLocks.LoadOrStore(obj, &sync.Mutex{})
	mu.(*sync.Mutex).Lock()
	defer mu.(*sync.Mutex).Unlock()
	defer lockEntry(obj)()
	// Another build may have made it while this one waited.
	if info, err := os.Stat(obj); err == nil && info.Size() > 0 {
		return obj, nil
	}
	// The object is written next to its place in the cache and moved
	// there once complete, so another process never reads half of one.
	tmp, err := os.CreateTemp(cache, name+"-*.tmp")
	if err != nil {
		return "", err
	}
	tmp.Close()
	defer os.Remove(tmp.Name())
	cargs := append(command[1:len(command):len(command)], args...)
	cargs = append(cargs, "-o", tmp.Name(), src)
	if out, err := exec.Command(command[0], cargs...).CombinedOutput(); err != nil {
		return "", fmt.Errorf("the C compiler (%s) failed on %s of package '%s'; check its C code and the [c] section of its package.toml\n%s", command[0], src, pkg.Name, strings.TrimSpace(string(out)))
	}
	if err := publish(tmp.Name(), obj); err != nil {
		return "", err
	}
	return obj, nil
}

// Returns a hash of the paths and contents of the headers in the folder
// [dir] and below, leaving out hidden folders such as .git.
func headerHash(dir string) string {
	var paths []string
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p != dir && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		for _, ext := range headerExts {
			if filepath.Ext(p) == ext {
				paths = append(paths, p)
			}
		}
		return nil
	})
	sort.Strings(paths)
	h := sha256.New()
	for _, p := range paths {
		text, _ := os.ReadFile(p)
		rel, _ := filepath.Rel(dir, p)
		fmt.Fprintf(h, "%s\x00%d\x00", filepath.ToSlash(rel), len(text))
		h.Write(text)
	}
	return hex.EncodeToString(h.Sum(nil))
}
