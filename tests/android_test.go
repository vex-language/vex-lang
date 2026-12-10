package tests

import (
	"bytes"
	"debug/elf"
	"encoding/binary"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/vex-language/vex-lang/compiler/cc"
	"github.com/vex-language/vex-lang/compiler/codegen"
	"github.com/vex-language/vex-lang/compiler/modules"
	"github.com/vex-language/vex-lang/compiler/types"
)

// Skips the test unless the Android NDK is installed.
func needNDK(t *testing.T) {
	t.Helper()
	ndk := cc.FindNDK()
	if ndk == "" || cc.NDKClang(ndk) == "" {
		t.Skip("the Android NDK isn't installed")
	}
}

// Builds every example and test program for android-arm64 as a program,
// which compiles and links the runtime and the standard library's C
// against Android's C library. No device runs them. Without OpenSSL for
// Android, programs that use vex:crypto or vex:net must fail with a
// message naming it, unless $VEX_C_LIBS_REQUIRED asks for every library.
func TestAndroidBuilds(t *testing.T) {
	needNDK(t)
	if testing.Short() {
		t.Skip("builds every program for Android")
	}
	system, _ := cc.ParseTarget("android-arm64")
	openssl := cc.AndroidOpenSSL(system, "") != ""
	if !openssl && os.Getenv("VEX_C_LIBS_REQUIRED") != "" {
		t.Fatalf("no OpenSSL for android-arm64; build it with tools/android-openssl.sh and set $%s", system.SysrootVar())
	}
	paths, _ := filepath.Glob("../examples/*.vx")
	more, _ := filepath.Glob("run/*.vx")
	paths = append(paths, more...)
	unix, _ := filepath.Glob("run_unix/*.vx")
	paths = append(paths, unix...)
	paths = append(paths, projects("../examples/*")...)
	paths = append(paths, projects("run/*")...)
	if len(paths) == 0 {
		t.Fatal("no programs found")
	}
	for _, path := range paths {
		name := strings.TrimSuffix(filepath.Base(path), ".vx")
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			src, opts, err := compileFor(path, system)
			if err != nil {
				t.Fatalf("compile errors:\n%v", err)
			}
			exe := filepath.Join(t.TempDir(), name)
			err = cc.CompileWith(src, exe, opts)
			if !openssl && slices.ContainsFunc(opts.Natives, func(n *cc.Native) bool { return (n.Name == "vex:crypto" || n.Name == "vex:net") && !n.Dropped }) {
				if err == nil || !strings.Contains(err.Error(), "needs OpenSSL for android-arm64") {
					t.Fatalf("without OpenSSL: got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			f, err := elf.Open(exe)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			if f.Machine != elf.EM_AARCH64 || f.Type != elf.ET_DYN {
				t.Errorf("machine %v, type %v; want an AArch64 position-independent executable", f.Machine, f.Type)
			}
		})
	}
}

const androidLibrary = `export fn add(a: int, b: int) -> int {
    return a + b
}

fn main() {
    println("loaded")
}
`

// Builds a shared library for each Android target, as a debug and a
// release build, and checks what Android's loader needs of it: the
// processor, liblog among the libraries it needs, no text relocations,
// 16 KB pages, no static TLS, which dlopen can't give it, and the entry
// points exported. A debug build keeps its symbols; a release build is
// stripped.
func TestAndroidSharedLibraries(t *testing.T) {
	needNDK(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "app.vx")
	if err := os.WriteFile(path, []byte(androidLibrary), 0o644); err != nil {
		t.Fatal(err)
	}
	machines := map[string]elf.Machine{"arm64": elf.EM_AARCH64, "armv7": elf.EM_ARM, "x64": elf.EM_X86_64}
	for _, arch := range []string{"arm64", "armv7", "x64"} {
		for _, c := range []struct {
			mode  string
			debug bool
			api   string
		}{{"debug", true, ""}, {"release", false, ""}, {"api29", false, "29"}} {
			t.Run(arch+"-"+c.mode, func(t *testing.T) {
				t.Parallel()
				system, _ := cc.ParseTarget("android-" + arch)
				prog, err := modules.LoadWith(path, modules.Options{Target: system, Release: !c.debug})
				if err != nil {
					t.Fatal(err)
				}
				info, err := types.CheckProgram(prog)
				if err != nil {
					t.Fatal(err)
				}
				src := codegen.GenerateWith(info, "app.vx", codegen.Options{Traces: c.debug, Library: true})
				opts := prog.CCOptions()
				opts.Output, opts.Debug, opts.MinOS, opts.LogTag = cc.Shared, c.debug, c.api, "app"
				opts.Exports = codegen.LibraryExports(info)
				lib := filepath.Join(t.TempDir(), "libapp.so")
				if err := cc.CompileWith(src, lib, opts); err != nil {
					t.Fatal(err)
				}
				checkAndroidLibrary(t, lib, machines[arch], c.debug)
			})
		}
	}
}

// Checks the Android shared library at [lib] as [TestAndroidSharedLibraries]
// describes.
func checkAndroidLibrary(t *testing.T, lib string, machine elf.Machine, debug bool) {
	t.Helper()
	f, err := elf.Open(lib)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if f.Machine != machine || f.Type != elf.ET_DYN {
		t.Errorf("machine %v, type %v; want a %v shared object", f.Machine, f.Type, machine)
	}
	needed, _ := f.ImportedLibraries()
	if !slices.Contains(needed, "liblog.so") {
		t.Errorf("needs %v, not liblog.so", needed)
	}
	if soname, _ := f.DynString(elf.DT_SONAME); !slices.Equal(soname, []string{"libapp.so"}) {
		t.Errorf("soname %v", soname)
	}
	if textrel, _ := f.DynValue(elf.DT_TEXTREL); len(textrel) > 0 {
		t.Error("has text relocations")
	}
	flags, _ := f.DynValue(elf.DT_FLAGS)
	for _, v := range flags {
		if v&uint64(elf.DF_TEXTREL) != 0 {
			t.Error("DT_FLAGS has DF_TEXTREL")
		}
		if v&uint64(elf.DF_STATIC_TLS) != 0 {
			t.Error("DT_FLAGS has DF_STATIC_TLS: the library uses initial-exec TLS")
		}
	}
	for _, p := range f.Progs {
		if p.Type == elf.PT_LOAD && p.Align < 16384 {
			t.Errorf("a PT_LOAD segment is aligned to %d bytes, not 16 KB", p.Align)
		}
	}
	if n := staticTLSRelocs(t, f); n > 0 {
		t.Errorf("%d dynamic relocations of initial-exec TLS", n)
	}
	syms, _ := f.DynamicSymbols()
	exported := map[string]bool{}
	for _, s := range syms {
		if s.Section != elf.SHN_UNDEF {
			exported[s.Name] = true
		}
	}
	for _, want := range []string{"vex_start", "vex_poll", "add"} {
		if !exported[want] {
			t.Errorf("%s isn't exported", want)
		}
	}
	if !slices.ContainsFunc(syms, func(s elf.Symbol) bool { return s.Name == "__android_log_write" }) {
		t.Error("doesn't call __android_log_write")
	}
	_, symErr := f.Symbols()
	hasDebug := f.Section(".debug_info") != nil
	if debug && (symErr != nil || !hasDebug) {
		t.Errorf("debug build: symbols %v, debug information %v; want both kept", symErr, hasDebug)
	}
	if !debug && (symErr == nil || hasDebug) {
		t.Error("release build isn't stripped")
	}
}

// Returns how many dynamic relocations of [f] resolve an initial-exec
// TLS offset, which needs static TLS.
func staticTLSRelocs(t *testing.T, f *elf.File) int {
	t.Helper()
	var static []uint32
	switch f.Machine {
	case elf.EM_AARCH64:
		static = []uint32{uint32(elf.R_AARCH64_TLS_TPREL64)}
	case elf.EM_X86_64:
		static = []uint32{uint32(elf.R_X86_64_TPOFF64), uint32(elf.R_X86_64_TPOFF32)}
	case elf.EM_ARM:
		static = []uint32{uint32(elf.R_ARM_TLS_TPOFF32)}
	}
	n := 0
	for _, s := range f.Sections {
		if s.Type != elf.SHT_RELA && s.Type != elf.SHT_REL || s.Flags&elf.SHF_ALLOC == 0 {
			continue
		}
		data, err := s.Data()
		if err != nil {
			t.Fatal(err)
		}
		r := bytes.NewReader(data)
		for r.Len() > 0 {
			var typ uint32
			if f.Class == elf.ELFCLASS64 {
				var e elf.Rela64
				if s.Type == elf.SHT_REL {
					var rel elf.Rel64
					binary.Read(r, f.ByteOrder, &rel)
					e.Info = rel.Info
				} else {
					binary.Read(r, f.ByteOrder, &e)
				}
				typ = elf.R_TYPE64(e.Info)
			} else {
				var info uint32
				if s.Type == elf.SHT_REL {
					var rel elf.Rel32
					binary.Read(r, f.ByteOrder, &rel)
					info = rel.Info
				} else {
					var rela elf.Rela32
					binary.Read(r, f.ByteOrder, &rela)
					info = rela.Info
				}
				typ = elf.R_TYPE32(info)
			}
			if slices.Contains(static, typ) {
				n++
			}
		}
	}
	return n
}

// A project's [c.android] section is built into Android builds only, and
// `os.target` is `.android` there.
func TestAndroidProject(t *testing.T) {
	needNDK(t)
	dir := t.TempDir()
	files := map[string]string{
		"package.toml":     "[package]\nname = \"droid\"\n\n[c.android]\nsources = [\"native/android.c\"]\nflags = [\"-DDROID_LEVEL=__ANDROID_API__\"]\nlibs = [\"android\"]\n\n[c.linux]\nsources = [\"native/missing.c\"]\n",
		"native/android.c": "#include <android/api-level.h>\nint droid_level(void) { return DROID_LEVEL; }\n",
		"main.vx": `import "vex:os"

extern fn droid_level() -> int as "droid_level"

export fn level() -> int {
    if os.target == .android {
        return droid_level()
    }
    return 0
}

fn main() {
    let name = match os.target {
        android => "android"
        _ => "other"
    }
    println(name)
}
`,
	}
	for name, text := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	system, _ := cc.ParseTarget("android-arm64")
	prog, err := modules.LoadWith(dir, modules.Options{Target: system})
	if err != nil {
		t.Fatal(err)
	}
	info, err := types.CheckProgram(prog)
	if err != nil {
		t.Fatal(err)
	}
	src := codegen.GenerateWith(info, "main.vx", codegen.Options{Library: true})
	opts := prog.CCOptions()
	opts.Output, opts.MinOS, opts.LogTag = cc.Shared, "30", "droid-log"
	opts.Exports = codegen.LibraryExports(info)
	lib := filepath.Join(dir, "libdroid.so")
	if err := cc.CompileWith(src, lib, opts); err != nil {
		t.Fatal(err)
	}
	f, err := elf.Open(lib)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	needed, _ := f.ImportedLibraries()
	if !slices.Contains(needed, "libandroid.so") {
		t.Errorf("needs %v, not libandroid.so from [c.android]", needed)
	}
	data, _ := os.ReadFile(lib)
	if !bytes.Contains(data, []byte("droid-log\x00")) {
		t.Error("the logcat tag droid-log isn't in the library")
	}
}

// Without the NDK, an Android build fails with a message naming where it
// was looked for.
func TestAndroidWithoutNDK(t *testing.T) {
	for _, key := range []string{"ANDROID_NDK_HOME", "ANDROID_NDK_ROOT", "ANDROID_HOME", "ANDROID_SDK_ROOT"} {
		t.Setenv(key, "")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	if runtime.GOOS == "windows" {
		t.Setenv("USERPROFILE", home)
		t.Setenv("LOCALAPPDATA", home)
	}
	system, _ := cc.ParseTarget("android-arm64")
	err := cc.CompileWith("int main(void) { return 0; }\n", filepath.Join(t.TempDir(), "app"), cc.Options{Target: system})
	if err == nil || !strings.Contains(err.Error(), "building for android-arm64 needs the Android NDK") {
		t.Errorf("got %v", err)
	}
}

// Builds a library whose package has C for Android for each Android
// target: its externs run on the thread's stack by default there, so the
// switch's assembly is built for every processor, and not elsewhere
// unless the project file says so.
func TestAndroidThreadStack(t *testing.T) {
	needNDK(t)
	dir := t.TempDir()
	files := map[string]string{
		"package.toml": "[package]\nname = \"jni\"\n\n[c.android]\nsources = [\"native/jni.c\"]\n",
		"native/jni.c": "#include <stdint.h>\nint64_t jni_call(int64_t (*cb)(void *, int64_t), void *ctx, int64_t n) { return cb(ctx, n) + 1; }\n",
		"main.vx":      "extern fn call(cb: fn(int) -> int, n: int) -> int as \"jni_call\"\n\nexport fn twice(n: int) -> int {\n    return call(fn(x: int) -> int => x * 2, n)\n}\n\nfn main() {}\n",
	}
	for name, text := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"android-arm64", "android-armv7", "android-x64", "linux-x64"} {
		t.Run(name, func(t *testing.T) {
			system, _ := cc.ParseTarget(name)
			prog, err := modules.LoadWith(dir, modules.Options{Target: system, Library: true})
			if err != nil {
				t.Fatal(err)
			}
			info, err := types.CheckProgram(prog)
			if err != nil {
				t.Fatal(err)
			}
			src := codegen.GenerateWith(info, "main.vx", codegen.Options{Library: true})
			if got, want := strings.Contains(src, "vx_on_thread_stack(vx_ts_fn_call_run, &a);"), system.OS == "android"; got != want {
				t.Fatalf("calls through the thread's stack: %v, want %v", got, want)
			}
			if system.OS != "android" {
				return
			}
			opts := prog.CCOptions()
			opts.Output, opts.MinOS = cc.Shared, "30"
			opts.Exports = codegen.LibraryExports(info)
			if err := cc.CompileWith(src, filepath.Join(t.TempDir(), "libjni.so"), opts); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// Checks that only listed modules count as known to be unavailable, so
// [TestExamples] skips those and fails on any other.
func TestKnownUnavailable(t *testing.T) {
	android, _ := cc.ParseTarget("android-arm64")
	linux, _ := cc.ParseTarget("linux-arm64")
	for _, c := range []struct {
		e    cc.UnavailableError
		want bool
	}{
		{cc.UnavailableError{Module: "vex:crypto", Target: android}, false},
		{cc.UnavailableError{Module: "vex:net", Target: android}, false},
		{cc.UnavailableError{Module: "vex:crypto", Target: linux}, false},
	} {
		if got := knownUnavailable(&c.e); got != c.want {
			t.Errorf("%v: got %v, want %v", c.e.Error(), got, c.want)
		}
	}
}
