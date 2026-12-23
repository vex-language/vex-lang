package cc

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/vex-language/vex-lang/compiler/panics"
)

// The C code of a package the program depends on, from the [c] section of
// its project file. Each of its C and Objective-C sources is compiled on
// its own, with the package's flags only, into an object kept in the
// build cache, so later builds and other projects using the same package
// reuse it.
type Package struct {
	// The name the package gives itself, for messages and object names.
	Name string

	// The package folder.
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

// The extension of the record beside a package's objects that lists the
// files their source included, as the C compiler reported them.
const depsExt = ".deps"

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9_]`)

// Returns the objects and archives to link for the packages [pkgs]:
// their built `.o` files and the objects their sources compile to, then
// their `.a` files. Sources are compiled by [command] for [target] with
// the flags [base] followed by the package's, into [cache], where an
// object is reused while its source, the files it included, the flags
// and the compiler stay the same. [base] must not name temporary files.
func packageObjects(command []string, origin Origin, target Target, base []string, pkgs []Package, cache string) (objs, archives []string, err error) {
	type job struct {
		pkg *Package
		src string
		obj string
	}
	var jobs []*job
	for i := range pkgs {
		pkg := &pkgs[i]
		for _, src := range pkg.Sources {
			switch filepath.Ext(src) {
			case ".o":
				objs = append(objs, src)
			case ".a":
				archives = append(archives, src)
			default:
				j := &job{pkg: pkg, src: src}
				jobs = append(jobs, j)
				// Filled in once compiled.
				objs = append(objs, "")
			}
		}
	}
	errs := make([]error, len(jobs))
	limit := make(chan struct{}, runtime.NumCPU())
	sums := &fileSums{}
	caught := make([]*panics.Worker, len(jobs))
	var wg sync.WaitGroup
	for i, j := range jobs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer panics.Catch(&caught[i])
			limit <- struct{}{}
			defer func() { <-limit }()
			j.obj, errs[i] = packageObject(command, origin, target, base, j.pkg, j.src, cache, sums)
		}()
	}
	wg.Wait()
	panics.Rethrow(caught)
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
// compiling it when the cache has none for the files it includes now.
// [sums] holds the hashes of the files this build's sources included.
func packageObject(command []string, origin Origin, target Target, base []string, pkg *Package, src, cache string, sums *fileSums) (string, error) {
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
	fmt.Fprintf(h, "%s\x00%s\x00%q\x00%s\x00%d\x00%s\x00%q\x00", pkg.Name, src, command, compilerStamp(command[0]), origin, target, args)
	h.Write(text)
	key := hex.EncodeToString(h.Sum(nil))[:20]

	stem := strings.TrimSuffix(filepath.Base(src), filepath.Ext(src))
	name := "pkg-" + unsafeName.ReplaceAllString(pkg.Name, "_") + "-" + unsafeName.ReplaceAllString(stem, "_")
	// The objects of this source, flags and compiler, one for each
	// version of the files it included, which the record at
	// [stem].deps lists.
	stem = filepath.Join(cache, name+"-"+key)
	if obj, ok := cachedPackageObject(stem, sums); ok {
		return obj, nil
	}
	mu, _ := libraryLocks.LoadOrStore(stem, &sync.Mutex{})
	mu.(*sync.Mutex).Lock()
	defer mu.(*sync.Mutex).Unlock()
	defer lockEntry(stem + ".o")()
	// Another build may have made it while this one waited.
	if obj, ok := cachedPackageObject(stem, sums); ok {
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
	depFile, err := os.CreateTemp(cache, name+"-*.tmp")
	if err != nil {
		return "", err
	}
	depFile.Close()
	defer os.Remove(depFile.Name())
	cargs := append(command[1:len(command):len(command)], args...)
	cargs = append(cargs, "-MMD", "-MT", "vex", "-MF", depFile.Name(), "-o", tmp.Name(), src)
	if out, err := traced(command[0], cargs...).CombinedOutput(); err != nil {
		return "", fmt.Errorf("the C compiler (%s) failed on %s of package '%s'; check its C code and the [c] section of its package.toml\n%s", command[0], src, pkg.Name, strings.TrimSpace(string(out)))
	}
	rule, err := os.ReadFile(depFile.Name())
	if err != nil {
		return "", fmt.Errorf("the C compiler (%s) didn't list the files %s of package '%s' includes: %w", command[0], src, pkg.Name, err)
	}
	deps := parseDeps(string(rule))
	obj, ok := depsObject(stem, deps, sums)
	if !ok {
		return "", fmt.Errorf("a file %s of package '%s' includes was removed while it compiled", src, pkg.Name)
	}
	if err := publish(tmp.Name(), obj); err != nil {
		return "", err
	}
	// The record may stay as it was, such as on Windows while another
	// build reads it; the object is then compiled again next time.
	replaceAtomic(stem+depsExt, []byte(strings.Join(deps, "\n")+"\n"))
	return obj, nil
}

// Returns the object at [stem] in the cache for the files its record
// lists as they are now, and whether the cache has it.
func cachedPackageObject(stem string, sums *fileSums) (string, bool) {
	record := stem + depsExt
	text, err := os.ReadFile(record)
	if err != nil {
		return "", false
	}
	obj, ok := depsObject(stem, strings.Fields(string(text)), sums)
	if !ok {
		return "", false
	}
	info, err := os.Stat(obj)
	if err != nil || info.Size() == 0 {
		return "", false
	}
	now := time.Now()
	markUsed(obj, info, now)
	if info, err := os.Stat(record); err == nil {
		markUsed(record, info, now)
	}
	return obj, true
}

// Returns the path of the object at [stem] compiled with the files
// [deps] as they are now, or false when one of them can't be read.
func depsObject(stem string, deps []string, sums *fileSums) (string, bool) {
	h := sha256.New()
	for _, d := range deps {
		sum := sums.sum(d)
		if sum == "" {
			return "", false
		}
		fmt.Fprintf(h, "%s\x00%s\x00", d, sum)
	}
	return stem + "-" + hex.EncodeToString(h.Sum(nil))[:16] + ".o", true
}

// The hashes of the files the package sources of one build include, each
// read once however many sources include it.
type fileSums struct {
	m sync.Map
}

// Returns the hash of the contents of the file at [path], or "" when it
// can't be read.
func (s *fileSums) sum(path string) string {
	if v, ok := s.m.Load(path); ok {
		return v.(string)
	}
	sum := ""
	if text, err := os.ReadFile(path); err == nil {
		h := sha256.Sum256(text)
		sum = hex.EncodeToString(h[:])
	}
	s.m.Store(path, sum)
	return sum
}

// Returns the files the make rule [rule] depends on, as the C compiler's
// -MMD wrote it for the target "vex", made absolute. Spaces and # in
// names are escaped with a backslash and $ is doubled; other backslashes,
// as in Windows paths, are part of the name.
func parseDeps(rule string) []string {
	rule = strings.ReplaceAll(rule, "\r", "")
	rule, _ = strings.CutPrefix(strings.TrimSpace(rule), "vex:")
	var deps []string
	seen := map[string]bool{}
	var name strings.Builder
	end := func() {
		if name.Len() == 0 {
			return
		}
		p := name.String()
		name.Reset()
		if abs, err := filepath.Abs(p); err == nil {
			p = abs
		}
		if !seen[p] {
			seen[p] = true
			deps = append(deps, p)
		}
	}
	for i := 0; i < len(rule); i++ {
		c := rule[i]
		switch {
		case c == '\\' && i+1 < len(rule) && rule[i+1] == '\n':
			// A line continued.
			end()
			i++
		case c == '\\' && i+1 < len(rule) && (rule[i+1] == ' ' || rule[i+1] == '#'):
			name.WriteByte(rule[i+1])
			i++
		case c == '$' && i+1 < len(rule) && rule[i+1] == '$':
			name.WriteByte('$')
			i++
		case c == ' ' || c == '\t' || c == '\n':
			end()
		default:
			name.WriteByte(c)
		}
	}
	end()
	return deps
}
