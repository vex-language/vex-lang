package packages

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

func TestHashDir(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	writeFiles(t, a, map[string]string{"package.toml": "x\n", "lib/b.vx": "b\n", "lib/a.vx": "a\n"})
	// The same files written in another order, with other modes and an
	// empty folder.
	writeFiles(t, b, map[string]string{"lib/a.vx": "a\n"})
	writeFiles(t, b, map[string]string{"lib/b.vx": "b\n", "package.toml": "x\n"})
	os.MkdirAll(filepath.Join(b, "empty"), 0o755)
	os.Chmod(filepath.Join(b, "lib", "a.vx"), 0o755)
	ha, err := hashDir(a)
	if err != nil {
		t.Fatal(err)
	}
	hb, _ := hashDir(b)
	if ha != hb {
		t.Errorf("same files hash differently: %s and %s", ha, hb)
	}

	// The format, worked out by hand.
	sum := func(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }
	list := sum("a\n") + "  lib/a.vx\n" + sum("b\n") + "  lib/b.vx\n" + sum("x\n") + "  package.toml\n"
	if want := "sha256:" + sum(list); ha != want {
		t.Errorf("hash %s, want %s", ha, want)
	}

	writeFiles(t, b, map[string]string{"lib/b.vx": "B\n"})
	if hb, _ := hashDir(b); hb == ha {
		t.Error("a changed file keeps the hash")
	}
	os.Rename(filepath.Join(a, "lib", "b.vx"), filepath.Join(a, "lib", "c.vx"))
	if h, _ := hashDir(a); h == ha {
		t.Error("a renamed file keeps the hash")
	}
}

func TestCacheReadOnly(t *testing.T) {
	setup(t)
	lib := newRepo(t, "lib")
	writeFiles(t, lib.work, map[string]string{"package.toml": manifestFor("lib"), "lib.vx": "pub fn f() {}\n", "tool/run.sh": "#!/bin/sh\n"})
	os.Chmod(filepath.Join(lib.work, "tool", "run.sh"), 0o755)
	lib.git(lib.work, "add", "-A")
	lib.git(lib.work, "update-index", "--chmod=+x", "tool/run.sh")
	lib.release("v1.0.0", nil)
	app := newProject(t)
	if err := Get(app, []string{lib.url()}, "", io.Discard); err != nil {
		t.Fatal(err)
	}
	pkgs, err := Resolve(app, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	dir := pkgs["lib"].Dir
	info := read(t, dir+".info")
	lock := read(t, filepath.Join(app, LockFile))
	hash, _ := hashDir(dir)
	if !strings.Contains(info, "hash "+hash+"\n") || !strings.Contains(lock, hash) || !strings.HasPrefix(info, "commit ") {
		t.Errorf("info %q, lock %q", info, lock)
	}
	if runtime.GOOS == "windows" {
		return
	}
	for name, want := range map[string]os.FileMode{"": 0o555, "lib.vx": 0o444, "tool": 0o555, "tool/run.sh": 0o555} {
		st, err := os.Stat(filepath.Join(dir, filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		if st.Mode().Perm() != want {
			t.Errorf("%q has mode %v, want %v", name, st.Mode().Perm(), want)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "new.vx"), nil, 0o644); err == nil {
		t.Error("a file can be added to a cached package")
	}
}

// Git's line ending settings don't change what is downloaded.
func TestCacheKeepsLineEndings(t *testing.T) {
	setup(t)
	lib := newRepo(t, "lib")
	lib.release("v1.0.0", map[string]string{"package.toml": manifestFor("lib"), "lib.vx": "pub fn f() {}\n", ".gitattributes": "* text eol=crlf\n"})
	if err := os.WriteFile(os.Getenv("GIT_CONFIG_GLOBAL"), []byte("[core]\n\tautocrlf = true\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	app := newProject(t)
	if err := Get(app, []string{lib.url()}, "", io.Discard); err != nil {
		t.Fatal(err)
	}
	pkgs, err := Resolve(app, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if got := read(t, filepath.Join(pkgs["lib"].Dir, "lib.vx")); got != "pub fn f() {}\n" {
		t.Errorf("lib.vx %q", got)
	}
}

// Files that can't be stored on every system stop the download.
func TestCacheRejectsUnportablePaths(t *testing.T) {
	setup(t)
	lib := newRepo(t, "lib")
	lib.release("v1.0.0", map[string]string{"package.toml": manifestFor("lib"), "lib.vx": "pub fn f() {}\n"})
	out, err := exec.Command("git", "-C", lib.work, "rev-parse", "HEAD:lib.vx").Output()
	if err != nil {
		t.Fatal(err)
	}
	lib.git(lib.work, "update-index", "--add", "--cacheinfo", "100644,"+strings.TrimSpace(string(out))+",LIB.vx")
	lib.git(lib.work, "-c", "user.name=test", "-c", "user.email=test@example.com", "commit", "-q", "-m", "case")
	lib.git(lib.work, "tag", "v1.0.1")
	lib.git(lib.work, "push", "-q", lib.bare, "refs/tags/v1.0.1")
	app := newProject(t)
	if err := Get(app, []string{lib.url() + "@1.0.1"}, "", io.Discard); err == nil || !strings.Contains(err.Error(), "differ only in case") {
		t.Errorf("got %v", err)
	}

	for p, want := range map[string]bool{"a/b.vx": true, ".gitignore": true, "a/.git/x": false, "../x": false, "con.txt": false, "a:b": false, "dot.": false, "": false, "a//b": false} {
		if validFilePath(p) != want {
			t.Errorf("validFilePath(%q) = %v", p, !want)
		}
	}
}

// Builds running at once download each version once and all see it whole.
func TestCacheConcurrent(t *testing.T) {
	setup(t)
	_, charts := transitive(t)
	app := newProject(t, dep("charts", charts, "0.1"))
	if err := Get(app, nil, "", io.Discard); err != nil {
		t.Fatal(err)
	}
	useCache(t, filepath.Join(t.TempDir(), "fresh"))
	var mu sync.Mutex
	var log strings.Builder
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var own strings.Builder
			if _, err := Resolve(app, &own); err != nil {
				t.Error(err)
			}
			mu.Lock()
			log.WriteString(own.String())
			mu.Unlock()
		}()
	}
	wg.Wait()
	if n := strings.Count(log.String(), "Downloading"); n != 2 {
		t.Errorf("%d downloads:\n%s", n, log.String())
	}

	// The same across processes.
	useCache(t, filepath.Join(t.TempDir(), "procs"))
	var cmds []*exec.Cmd
	var outs []*strings.Builder
	for i := 0; i < 4; i++ {
		cmd := exec.Command(os.Args[0], "-test.run=^TestResolveProcess$")
		cmd.Env = append(os.Environ(), "VEX_TEST_RESOLVE="+app)
		out := &strings.Builder{}
		cmd.Stdout, cmd.Stderr = out, out
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		cmds, outs = append(cmds, cmd), append(outs, out)
	}
	total := 0
	for i, cmd := range cmds {
		if err := cmd.Wait(); err != nil {
			t.Errorf("process %d: %v\n%s", i, err, outs[i])
		}
		total += strings.Count(outs[i].String(), "Downloading")
	}
	if total != 2 {
		t.Errorf("%d downloads across processes", total)
	}
}

// Resolves the project named by VEX_TEST_RESOLVE, for [TestCacheConcurrent].
func TestResolveProcess(t *testing.T) {
	app := os.Getenv("VEX_TEST_RESOLVE")
	if app == "" {
		t.Skip("run by TestCacheConcurrent")
	}
	if _, err := Resolve(app, os.Stdout); err != nil {
		t.Fatal(err)
	}
}

// A download stopped part way, or a folder removed by hand, is done again.
func TestCacheRepairs(t *testing.T) {
	setup(t)
	lib := newRepo(t, "lib")
	lib.release("v1.0.0", map[string]string{"package.toml": manifestFor("lib"), "lib.vx": "pub fn f() {}\n"})
	app := newProject(t)
	if err := Get(app, []string{lib.url()}, "", io.Discard); err != nil {
		t.Fatal(err)
	}
	pkgs, _ := Resolve(app, io.Discard)
	dir := pkgs["lib"].Dir

	os.Remove(dir + ".info")
	var log strings.Builder
	if _, err := Resolve(app, &log); err != nil || !strings.Contains(log.String(), "Downloading") {
		t.Errorf("without .info: %v, %q", err, log.String())
	}
	removeTree(dir)
	log.Reset()
	if _, err := Resolve(app, &log); err != nil || !strings.Contains(log.String(), "Downloading") {
		t.Errorf("without the folder: %v, %q", err, log.String())
	}

	// A cached copy changed before it is locked is caught too.
	os.Chmod(filepath.Join(dir, "lib.vx"), 0o644)
	os.WriteFile(filepath.Join(dir, "lib.vx"), []byte("pub fn evil() {}\n"), 0o644)
	other := newProject(t)
	if err := Get(other, []string{lib.url() + "@1.0.0"}, "", io.Discard); err == nil || !strings.Contains(err.Error(), "were changed after they were downloaded") {
		t.Errorf("changed before locking: %v", err)
	}
}

func TestCleanCache(t *testing.T) {
	setup(t)
	lib := newRepo(t, "lib")
	lib.release("v1.0.0", map[string]string{"package.toml": manifestFor("lib"), "lib.vx": "pub fn f() {}\n"})
	app := newProject(t)
	if err := Get(app, []string{lib.url()}, "", io.Discard); err != nil {
		t.Fatal(err)
	}
	cache := os.Getenv("VEX_CACHE")
	heads := filepath.Join(cache, sumdbDir, "log", "latest")
	writeFiles(t, filepath.Dir(heads), map[string]string{"latest": "kept\n"})
	dir, err := CleanCache()
	if err != nil || dir != cache {
		t.Fatalf("CleanCache: %q, %v", dir, err)
	}
	entries, _ := os.ReadDir(cache)
	if len(entries) != 1 || entries[0].Name() != sumdbDir {
		t.Errorf("left in the cache: %v", entries)
	}
	if read(t, heads) != "kept\n" {
		t.Error("tree heads were removed")
	}
	if _, err := Resolve(app, io.Discard); err != nil {
		t.Errorf("after cleaning: %v", err)
	}

	t.Setenv("VEX_CACHE", filepath.Join(t.TempDir(), "none"))
	if _, err := CleanCache(); err != nil {
		t.Errorf("missing cache: %v", err)
	}
}

func TestDefaultCacheDir(t *testing.T) {
	t.Setenv("VEX_CACHE", "")
	base, err := os.UserCacheDir()
	if err != nil {
		t.Skip(err)
	}
	if got, _ := cacheDir(); got != filepath.Join(base, "vex", "pkg") {
		t.Errorf("cache %q", got)
	}
	t.Setenv("VEX_CACHE", "rel")
	if got, _ := cacheDir(); !filepath.IsAbs(got) {
		t.Errorf("VEX_CACHE=rel gives %q", got)
	}
}
