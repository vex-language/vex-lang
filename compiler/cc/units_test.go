package cc

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"testing"
	"time"
)

// A runtime with the linkage macros of the real one: one function and
// one variable, defined once and shared by every unit.
const testRuntime = `#include <stdio.h>
#if !defined(VX_SPLIT)
#define VX_FN static
#define VX_DATA static
#define VX_INIT(...) = __VA_ARGS__
#define VX_PFN static
#elif defined(VX_RT_DEFINE)
#define VX_FN extern
#define VX_DATA
#define VX_INIT(...) = __VA_ARGS__
#define VX_PFN
#else
#define VX_FN inline
#define VX_DATA extern
#define VX_INIT(...)
#define VX_PFN
#endif
VX_DATA int vx_calls VX_INIT(0);
VX_FN int vx_count(int n) { vx_calls++; return n; }
`

// Returns the units of a program whose functions a and b print [a] and
// [b], with main calling both.
func testUnits(a, b string) *Units {
	header := "VX_PFN void fn_a(void);\nVX_PFN void fn_b(void);\n"
	return &Units{
		Runtime: testRuntime,
		Header:  header,
		Units: []Unit{
			{Name: "main", Text: "int main(void) { fn_a(); fn_b(); printf(\"%d calls\\n\", vx_calls); return 0; }\n"},
			{Name: "moda", Text: fmt.Sprintf("VX_PFN void fn_a(void) { printf(\"%%d\\n\", vx_count(%s)); }\n", a)},
			{Name: "modb", Text: fmt.Sprintf("VX_PFN void fn_b(void) { printf(\"%%d\\n\", vx_count(%s)); }\n", b)},
		},
	}
}

// Points the build cache at a fresh folder for the test.
func unitCache(t *testing.T) string {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("debug builds compile units on their own on macOS and iOS")
	}
	if _, err := Command(); err != nil {
		t.Skip(err)
	}
	t.Setenv("VEX_INCREMENTAL", "")
	cache := t.TempDir()
	saved := buildCache
	buildCache = func() string { return cache }
	t.Cleanup(func() { buildCache = saved })
	return cache
}

// Builds [units] with [opts] into a program, runs it and returns what it
// printed and how many units were compiled and reused.
func buildUnits(t *testing.T, units *Units, opts Options) (string, UnitStats) {
	t.Helper()
	var stats UnitStats
	opts.Debug, opts.Split, opts.Stats = true, units, &stats
	exe := filepath.Join(t.TempDir(), "prog")
	if err := CompileWith("int main(void) { return 1; }\n", exe, opts); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(exe).Output()
	if err != nil {
		t.Fatalf("running the program: %v", err)
	}
	return string(out), stats
}

func TestUnitsReuseObjects(t *testing.T) {
	unitCache(t)
	out, stats := buildUnits(t, testUnits("1", "2"), Options{})
	if out != "1\n2\n2 calls\n" || stats != (UnitStats{Compiled: 4}) {
		t.Fatalf("first build: %q, %+v", out, stats)
	}
	out, stats = buildUnits(t, testUnits("1", "3"), Options{})
	if out != "1\n3\n2 calls\n" || stats != (UnitStats{Compiled: 1, Reused: 3}) {
		t.Errorf("after editing one unit: %q, %+v", out, stats)
	}
	out, stats = buildUnits(t, testUnits("1", "3"), Options{})
	if out != "1\n3\n2 calls\n" || stats != (UnitStats{Reused: 4}) {
		t.Errorf("unchanged: %q, %+v", out, stats)
	}
}

func TestUnitKeysFollowFlags(t *testing.T) {
	unitCache(t)
	units := testUnits("1", "2")
	buildUnits(t, units, Options{})
	if _, stats := buildUnits(t, units, Options{Flags: []string{"-DEXTRA=1"}}); stats != (UnitStats{Compiled: 4}) {
		t.Errorf("with another flag: %+v", stats)
	}
	if _, stats := buildUnits(t, units, Options{Opt: "1"}); stats != (UnitStats{Compiled: 4}) {
		t.Errorf("at -O1: %+v", stats)
	}
	t.Setenv("VEX_CFLAGS", "-DOTHER=2")
	if _, stats := buildUnits(t, units, Options{}); stats != (UnitStats{Compiled: 4}) {
		t.Errorf("with $VEX_CFLAGS: %+v", stats)
	}
	external := testUnits("1", "2")
	external.Units[2].External = true
	if _, stats := buildUnits(t, external, Options{}); stats != (UnitStats{Compiled: 1, Reused: 3}) {
		t.Errorf("with a unit that includes outside headers: %+v", stats)
	}
}

// Builds running at once share the cache: each gets a whole object or
// compiles its own.
func TestUnitsConcurrentBuilds(t *testing.T) {
	cache := unitCache(t)
	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			b := fmt.Sprint(i % 2)
			exe := filepath.Join(t.TempDir(), "prog")
			opts := Options{Debug: true, Split: testUnits("7", b)}
			if err := CompileWith("int main(void) { return 1; }\n", exe, opts); err != nil {
				errs[i] = err
				return
			}
			out, err := exec.Command(exe).Output()
			if want := "7\n" + b + "\n2 calls\n"; err != nil || string(out) != want {
				errs[i] = fmt.Errorf("build %d printed %q, %v; want %q", i, out, err, want)
			}
		}()
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Error(err)
		}
	}
	tmps, _ := filepath.Glob(filepath.Join(cache, unitsDir, "*.tmp"))
	if len(tmps) > 0 {
		t.Errorf("temporary files left: %q", tmps)
	}
}

func TestIncrementalBuilds(t *testing.T) {
	t.Setenv("VEX_INCREMENTAL", "")
	split := &Units{}
	mac := Target{OS: "macos", Arch: "arm64"}
	linux := Target{OS: "linux", Arch: "x64"}
	sim := Target{OS: "ios", Arch: "arm64", Simulator: true}
	for _, tt := range []struct {
		opts   Options
		target Target
		want   bool
	}{
		{Options{Debug: true, Split: split}, mac, true},
		{Options{Debug: true, Split: split}, sim, true},
		{Options{Opt: "1", Split: split}, mac, true},
		{Options{Debug: true, Opt: "2", Split: split}, mac, false},
		{Options{Split: split}, mac, false},
		{Options{Debug: true}, mac, false},
		{Options{Debug: true, Split: split}, linux, false},
	} {
		if got := tt.opts.incremental(tt.target); got != tt.want {
			t.Errorf("debug %v, opt %q, split %v, %s: %v, want %v", tt.opts.Debug, tt.opts.Opt, tt.opts.Split != nil, tt.target, got, tt.want)
		}
	}
	t.Setenv("VEX_INCREMENTAL", "0")
	if (Options{Debug: true, Split: split}).incremental(mac) {
		t.Error("VEX_INCREMENTAL=0 kept units")
	}
	t.Setenv("VEX_INCREMENTAL", "all")
	if !(Options{Split: split}).incremental(mac) {
		t.Error("VEX_INCREMENTAL=all left an optimized build one unit")
	}
}

func TestTrimUnits(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	files := []struct {
		name string
		size int
		age  time.Duration
	}{
		{"mod1-old.o", 400, 3 * time.Hour},
		{"mod1-old.c", 100, 3 * time.Hour},
		{"mod2-mid.o", 400, 2 * time.Hour},
		{"mod2-mid.c", 100, 3 * time.Hour},
		{"runtime-new.pch", 400, time.Hour},
		{"runtime-new.h", 100, 5 * time.Hour},
		{"main-busy.o", 400, time.Minute},
		{"main-busy.c", 100, time.Minute},
		{"stale-1.tmp", 10, 2 * 24 * time.Hour},
		{"fresh-1.tmp", 10, time.Minute},
	}
	for _, f := range files {
		p := filepath.Join(dir, f.name)
		if err := os.WriteFile(p, make([]byte, f.size), 0o644); err != nil {
			t.Fatal(err)
		}
		os.Chtimes(p, now.Add(-f.age), now.Add(-f.age))
	}
	left := func() []string {
		entries, _ := os.ReadDir(dir)
		var names []string
		for _, e := range entries {
			if e.Name() != "trim.lock" {
				names = append(names, e.Name())
			}
		}
		return names
	}
	trimUnits(dir, now, 3000, 2000)
	want := []string{"fresh-1.tmp", "main-busy.c", "main-busy.o", "mod1-old.c", "mod1-old.o", "mod2-mid.c", "mod2-mid.o", "runtime-new.h", "runtime-new.pch"}
	if got := left(); !slices.Equal(got, want) {
		t.Errorf("under the limit: %v, want %v", got, want)
	}
	// Past the limit, groups go oldest first until the cache is small
	// enough, leaving the one in use.
	trimUnits(dir, now, 1500, 1000)
	want = []string{"fresh-1.tmp", "main-busy.c", "main-busy.o", "runtime-new.h", "runtime-new.pch"}
	if got := left(); !slices.Equal(got, want) {
		t.Errorf("over the limit: %v, want %v", got, want)
	}
	trimUnits(dir, now, 10, 10)
	want = []string{"fresh-1.tmp", "main-busy.c", "main-busy.o"}
	if got := left(); !slices.Equal(got, want) {
		t.Errorf("far over the limit: %v, want %v", got, want)
	}
}

// The runtime can include a C file of the build, which lives in the
// build's temporary folder: a later build that edits one unit still
// compiles, and changing the file changes the keys of the units.
func TestUnitsWithFiles(t *testing.T) {
	unitCache(t)
	withHeader := func(b, value string) (*Units, Options) {
		units := testUnits("1", b)
		units.Runtime = "#include \"extra.h\"\n" + units.Runtime
		return units, Options{Files: []File{{Name: "extra.h", Text: []byte("#define EXTRA_VALUE " + value + "\n")}}}
	}
	units, opts := withHeader("EXTRA_VALUE", "5")
	if out, _ := buildUnits(t, units, opts); out != "1\n5\n2 calls\n" {
		t.Fatalf("first build: %q", out)
	}
	units, opts = withHeader("EXTRA_VALUE + 1", "5")
	if out, stats := buildUnits(t, units, opts); out != "1\n6\n2 calls\n" || stats != (UnitStats{Compiled: 1, Reused: 3}) {
		t.Errorf("after editing one unit: %q, %+v", out, stats)
	}
	units, opts = withHeader("EXTRA_VALUE", "7")
	if out, stats := buildUnits(t, units, opts); out != "1\n7\n2 calls\n" || stats.Reused != 0 {
		t.Errorf("after editing the header: %q, %+v", out, stats)
	}
}
