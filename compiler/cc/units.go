package cc

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/vex-language/vex-lang/compiler/panics"
)

// A program's generated C split into translation units that compile on
// their own. Each is compiled with VX_SPLIT defined, after [Prelude],
// [Runtime] and [Header]; the runtime is compiled once more on its own,
// with VX_RT_DEFINE also defined, to hold its definitions.
type Units struct {
	// The macros the runtime reads, such as VX_TRACES.
	Prelude string

	// The runtime, the same for every program with the same prelude.
	Runtime string

	// The program's declarations, which every unit includes.
	Header string

	// The program's units. The first is compiled with VX_PROG_DEFINE
	// defined, so it holds the definitions of the functions and data
	// that [Header] defines.
	Units []Unit

	// Returns [text] with a `#line` directive pointing back at [file],
	// the file it is compiled from, after each run of lines from Vex
	// source; nil when the C has no such directives.
	Lines func(text, file string) string
}

// A translation unit of a program.
type Unit struct {
	// Tells the unit apart from the program's others in messages.
	Name string
	Text string

	// Set when the unit includes C headers from outside the program,
	// whose changes don't show in [Text], so it is compiled every time.
	External bool
}

// How many of a build's translation units were compiled and how many
// were reused from the build cache.
type UnitStats struct {
	Compiled, Reused int
}

// The most the unit cache keeps, in bytes. Past it, a build removes the
// objects used longest ago until it holds [unitCacheKeep].
const (
	unitCacheLimit = 256 << 20
	unitCacheKeep  = unitCacheLimit / 4 * 3
)

// How recently an object must have been used for trimming to leave it,
// so a build running alongside never loses an object it is about to link.
const unitInUse = 10 * time.Minute

// The folder of the build cache that keeps the objects of translation
// units and precompiled runtimes.
const unitsDir = "units"

// Reports whether a build with [opts] for [target] compiles the program's
// translation units on their own: a debug build, at -O0 or -O1, for macOS
// or iOS. Optimized builds stay one unit, so the C compiler can inline
// across the program's modules. `$VEX_INCREMENTAL` set to 0 keeps every
// build one unit, and set to all splits optimized builds too.
func (o Options) incremental(target Target) bool {
	mode := os.Getenv("VEX_INCREMENTAL")
	if o.Split == nil || mode == "0" || !target.Apple() {
		return false
	}
	if mode == "all" {
		return true
	}
	level := "3"
	if o.Debug {
		level = "0"
	}
	if o.Opt != "" {
		level = o.Opt
	}
	return level == "0" || level == "1"
}

// Compiles the runtime and the translation units of [opts] with
// [command] and the compile flags [args], and returns the objects to
// link. Objects come from the unit cache when it has them; the others
// are compiled in parallel and kept there, written through temporary
// files so builds running at once never see half of one. [dir] holds
// the build's temporary files and [include] is the folder of the
// standard library's C files, or "".
func compileUnits(command []string, origin Origin, target Target, args []string, opts Options, dir, include string) ([]string, error) {
	u := opts.Split
	cache := buildCache()
	if cache != "" {
		cache = filepath.Join(cache, unitsDir)
		if err := os.MkdirAll(cache, 0o755); err != nil {
			cache = ""
		}
	}
	if include != "" {
		args = append(slices.Clip(args), "-I", include)
	}
	// What every key starts with: the compiler, the target, the flags
	// without temporary folders, and the files the C may include.
	base := sha256.New()
	fmt.Fprintf(base, "vex-unit-1\x00%q\x00%s\x00%d\x00%s\x00%q\x00", command, compilerStamp(command[0]), origin, target, withoutFolder(args, include))
	for _, f := range opts.Files {
		fmt.Fprintf(base, "%s\x00%d\x00", f.Name, len(f.Text))
		base.Write(f.Text)
	}
	runtimeText := u.Prelude + u.Runtime
	sum := func(parts ...string) string {
		h := cloneHash(base)
		for _, p := range parts {
			fmt.Fprintf(h, "%d\x00%s", len(p), p)
		}
		return hex.EncodeToString(h.Sum(nil))[:24]
	}

	type job struct {
		name, text, key string
		cached          bool
		obj             string
		reused          bool
	}
	// A precompiled header names the headers it read, which mustn't be
	// the build's temporary files.
	var pch string
	if cache != "" && include == "" && isClang(command) {
		var err error
		if pch, err = precompileRuntime(command, args, runtimeText, cache, sum("pch", runtimeText)); err != nil {
			pch = ""
		}
	}
	jobs := []*job{{name: "runtime", text: "#define VX_SPLIT 1\n#define VX_RT_DEFINE 1\n" + runtimeText, cached: true}}
	jobs[0].key = sum("runtime", jobs[0].text)
	for i, unit := range u.Units {
		var b strings.Builder
		if pch == "" {
			b.WriteString("#define VX_SPLIT 1\n")
		}
		if i == 0 {
			b.WriteString("#define VX_PROG_DEFINE 1\n")
		}
		if pch == "" {
			b.WriteString(runtimeText)
		}
		b.WriteString(u.Header)
		b.WriteString(unit.Text)
		j := &job{name: unit.Name, text: b.String(), cached: !unit.External}
		j.key = sum("unit", pch, runtimeText, j.text)
		jobs = append(jobs, j)
	}
	errs := make([]error, len(jobs))
	caught := make([]*panics.Worker, len(jobs))
	limit := make(chan struct{}, runtime.NumCPU())
	var wg sync.WaitGroup
	for i, j := range jobs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer panics.Catch(&caught[i])
			limit <- struct{}{}
			defer func() { <-limit }()
			unitArgs := args
			if pch != "" && i > 0 {
				unitArgs = append(slices.Clip(args), "-include-pch", pch)
			}
			where := cache
			if where == "" || !j.cached {
				where = dir
			}
			j.obj, j.reused, errs[i] = compileUnit(command, unitArgs, j.name, j.text, j.key, u.Lines, where)
		}()
	}
	wg.Wait()
	panics.Rethrow(caught)
	var stats UnitStats
	objs := make([]string, len(jobs))
	for i, j := range jobs {
		if errs[i] != nil {
			return nil, errs[i]
		}
		objs[i] = j.obj
		if j.reused {
			stats.Reused++
		} else {
			stats.Compiled++
		}
	}
	if opts.Stats != nil {
		*opts.Stats = stats
	}
	return objs, nil
}

// Returns the object of the unit [name] with C [text] and cache key
// [key] in the folder [dir], compiling it with [command] and [args] when
// [dir] has none, and whether it was there. [lines], when set, points
// the C's lines from no Vex source back at the C file, which stays next
// to the object for a debugger to show.
func compileUnit(command, args []string, name, text, key string, lines func(string, string) string, dir string) (string, bool, error) {
	stem := filepath.Join(dir, unsafeName.ReplaceAllString(name, "_")+"-"+key)
	obj := stem + ".o"
	if info, err := os.Stat(obj); err == nil && info.Size() > 0 {
		now := time.Now()
		os.Chtimes(obj, now, now)
		return obj, true, nil
	}
	defer lockEntry(obj)()
	// Another build may have made it while this one waited.
	if info, err := os.Stat(obj); err == nil && info.Size() > 0 {
		return obj, true, nil
	}
	cfile := stem + ".c"
	if lines != nil {
		text = lines(text, cfile)
	}
	if err := writeAtomic(cfile, []byte(text)); err != nil {
		return "", false, err
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(stem)+"-*.tmp")
	if err != nil {
		return "", false, err
	}
	tmp.Close()
	defer os.Remove(tmp.Name())
	cargs := slices.Concat(command[1:], args, []string{"-c", "-o", tmp.Name(), cfile})
	cmd := traced(command[0], cargs...)
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return "", false, fmt.Errorf("the C compiler (%s) failed on generated code; this is a bug in vex\n%s", command[0], strings.TrimSpace(output.String()))
		}
		return "", false, fmt.Errorf("running the C compiler (%s): %w", command[0], err)
	}
	if err := publish(tmp.Name(), obj); err != nil {
		return "", false, err
	}
	return obj, false, nil
}

// Returns the precompiled header of [text], the prelude and runtime the
// program's units start with, built by [command] with [args] into
// [cache] under [key] when missing.
func precompileRuntime(command, args []string, text, cache, key string) (string, error) {
	stem := filepath.Join(cache, "runtime-"+key)
	pch := stem + ".pch"
	if info, err := os.Stat(pch); err == nil && info.Size() > 0 {
		now := time.Now()
		os.Chtimes(pch, now, now)
		return pch, nil
	}
	defer lockEntry(pch)()
	if info, err := os.Stat(pch); err == nil && info.Size() > 0 {
		return pch, nil
	}
	// The header stays beside the precompiled one, which names it, and
	// is never touched again: clang checks it is unchanged.
	header := stem + ".h"
	if _, err := os.Stat(header); err != nil {
		if err := writeAtomic(header, []byte("#define VX_SPLIT 1\n"+text)); err != nil {
			return "", err
		}
	}
	tmp, err := os.CreateTemp(cache, "runtime-"+key+"-*.tmp")
	if err != nil {
		return "", err
	}
	tmp.Close()
	defer os.Remove(tmp.Name())
	cargs := slices.Concat(command[1:], args, []string{"-Xclang", "-fno-pch-timestamp", "-x", "c-header", "-o", tmp.Name(), header})
	if out, err := traced(command[0], cargs...).CombinedOutput(); err != nil {
		return "", fmt.Errorf("precompiling the runtime: %v\n%s", err, out)
	}
	if err := publish(tmp.Name(), pch); err != nil {
		return "", err
	}
	return pch, nil
}

// Writes [data] to [path] through a temporary file beside it, so readers
// see the whole file or none, unless a file is there already: a cache
// entry never changes once written.
func writeAtomic(path string, data []byte) error {
	return writeThrough(path, data, publish)
}

// Writes [data] to [path] through a temporary file beside it, replacing
// the file there, for a record that names cache entries rather than one.
func replaceAtomic(path string, data []byte) error {
	return writeThrough(path, data, os.Rename)
}

// Writes [data] to a temporary file beside [path] and moves it there
// with [place].
func writeThrough(path string, data []byte, place func(tmp, path string) error) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+"-*.tmp")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(data)
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Chmod(tmp.Name(), 0o644)
	}
	if werr == nil {
		werr = place(tmp.Name(), path)
	}
	if werr != nil {
		os.Remove(tmp.Name())
	}
	return werr
}

// Returns [args] without the folder [dir] and the -I before it.
func withoutFolder(args []string, dir string) []string {
	if dir == "" {
		return args
	}
	var out []string
	for i := 0; i < len(args); i++ {
		if args[i] == "-I" && i+1 < len(args) && args[i+1] == dir {
			i++
			continue
		}
		out = append(out, args[i])
	}
	return out
}

// Returns a copy of the hash [h] in its current state.
func cloneHash(h hash.Hash) hash.Hash {
	state, err := h.(interface{ MarshalBinary() ([]byte, error) }).MarshalBinary()
	if err != nil {
		panic(err)
	}
	c := sha256.New()
	if err := c.(interface{ UnmarshalBinary([]byte) error }).UnmarshalBinary(state); err != nil {
		panic(err)
	}
	return c
}

// Whether each C compiler, by its stamp, is clang, which can precompile
// the runtime.
var clangs sync.Map

// Reports whether the C compiler [command] is clang.
func isClang(command []string) bool {
	stamp := compilerStamp(command[0])
	if v, ok := clangs.Load(stamp); ok {
		return v.(bool)
	}
	out, err := traced(command[0], slices.Concat(command[1:], []string{"--version"})...).Output()
	is := err == nil && strings.Contains(string(out), "clang")
	clangs.Store(stamp, is)
	return is
}

// Removes the objects used longest ago from the unit cache [dir] while it
// holds more than [limit] bytes, until it holds [keep], leaving those used
// in the last [unitInUse] before [now]. An object goes with the C file
// beside it, and a precompiled runtime with its header. Temporary files a
// failed build left are removed after a day, and entry locks at once.
// The caller holds the exclusive lock on the build cache's [useLock], so
// no build is running.
func trimUnits(dir string, now time.Time, limit, keep int64) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type group struct {
		files []string
		size  int64
		used  time.Time
	}
	groups := map[string]*group{}
	var total int64
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || e.IsDir() {
			continue
		}
		name := e.Name()
		ext := filepath.Ext(name)
		if ext == entryLockExt {
			os.Remove(filepath.Join(dir, name))
			continue
		}
		if ext == ".tmp" {
			if now.Sub(info.ModTime()) > trimInterval {
				os.Remove(filepath.Join(dir, name))
			}
			continue
		}
		if ext != ".o" && ext != ".c" && ext != ".pch" && ext != ".h" {
			continue
		}
		stem := strings.TrimSuffix(name, ext)
		g := groups[stem]
		if g == nil {
			g = &group{}
			groups[stem] = g
		}
		g.files = append(g.files, name)
		g.size += info.Size()
		total += info.Size()
		if info.ModTime().After(g.used) {
			g.used = info.ModTime()
		}
	}
	if total <= limit {
		return
	}
	var order []*group
	for _, g := range groups {
		order = append(order, g)
	}
	sort.Slice(order, func(i, j int) bool { return order[i].used.Before(order[j].used) })
	for _, g := range order {
		if total <= keep {
			break
		}
		if now.Sub(g.used) < unitInUse {
			continue
		}
		for _, f := range g.files {
			if err := os.Remove(filepath.Join(dir, f)); err != nil && !errors.Is(err, fs.ErrNotExist) {
				continue
			}
		}
		total -= g.size
	}
}
