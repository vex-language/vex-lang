package packages

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/vex-language/vex-lang/compiler/filelock"
	"github.com/vex-language/vex-lang/compiler/panics"
)

// The folder inside the cache that keeps the checksum logs' verified tree
// heads, which clearing the cache leaves alone.
const sumdbDir = ".sumdb"

// Returns the folder that holds downloaded packages: `$VEX_CACHE`, or
// `vex/pkg` in the system's cache folder.
func cacheDir() (string, error) {
	if dir := os.Getenv("VEX_CACHE"); dir != "" {
		return filepath.Abs(dir)
	}
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("can't find the package cache: %v; set VEX_CACHE", err)
	}
	return filepath.Join(dir, "vex", "pkg"), nil
}

// What the cache recorded when it downloaded one version.
type cacheInfo struct {
	commit string
	hash   string
}

// Reads the record kept next to a cached folder in `<folder>.info`. It is
// written last, so a folder without one is unfinished.
func readInfo(p string) (cacheInfo, bool) {
	data, err := os.ReadFile(p)
	if err != nil {
		return cacheInfo{}, false
	}
	var info cacheInfo
	for _, line := range strings.Split(string(data), "\n") {
		key, val, _ := strings.Cut(strings.TrimSpace(line), " ")
		switch key {
		case "commit":
			info.commit = val
		case "hash":
			info.hash = val
		}
	}
	return info, info.hash != ""
}

// Returns the cached folder of version [v] of [s], downloading it first
// when missing, with what was recorded when it was downloaded. Builds
// running at once share the cache: one downloads each version while the
// others wait for it, and a version only appears once complete.
func cached(cache string, s source, v version, root string, log io.Writer) (string, cacheInfo, error) {
	dir := filepath.Join(cache, filepath.FromSlash(s.id(root)+"@"+v.String()))
	complete := func() (cacheInfo, bool) {
		info, ok := readInfo(dir + ".info")
		if _, err := os.Stat(dir); err != nil {
			return info, false
		}
		return info, ok
	}
	if info, ok := complete(); ok {
		return dir, info, nil
	}
	unlock, err := filelock.Lock(dir + ".lock")
	if err != nil {
		return "", cacheInfo{}, err
	}
	defer unlock()
	if info, ok := complete(); ok {
		return dir, info, nil
	}
	// Left by a download that was stopped part way, or a folder removed
	// by hand.
	os.Remove(dir + ".info")
	if err := removeTree(dir); err != nil {
		return "", cacheInfo{}, err
	}
	fmt.Fprintf(log, "Downloading %s %s\n", s, v)
	commit, err := download(s, v, root, dir, cache)
	if err != nil {
		return "", cacheInfo{}, err
	}
	hash, err := hashDir(dir)
	if err != nil {
		return "", cacheInfo{}, err
	}
	info := cacheInfo{commit: commit, hash: hash}
	if err := writeFile(dir+".info", "commit "+commit+"\nhash "+hash+"\n"); err != nil {
		return "", cacheInfo{}, err
	}
	return dir, info, nil
}

// A file of a package as git stores it.
type gitFile struct {
	path string
	mode string
	oid  string
}

// Downloads version [v] of [s] into folder [dest], which must not exist,
// and returns the commit it came from. The files are read from git's
// objects rather than a checkout, so line ending settings can't change
// them, and they end up read-only. [tmp] is a folder on the same disk for
// the work.
func download(s source, v version, root, dest, tmp string) (string, error) {
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		return "", err
	}
	work, err := os.MkdirTemp(tmp, ".download-")
	if err != nil {
		return "", err
	}
	defer removeTree(work)
	repo := filepath.Join(work, "repo.git")
	if _, err := git("clone", "--quiet", "--bare", "--depth", "1", "--branch", s.tag(v), "--", s.url(root), repo); err != nil {
		return "", fmt.Errorf("can't download %s %s:\n%s", s, v, err)
	}
	commit, err := git("-C", repo, "rev-parse", "HEAD^{commit}")
	if err != nil {
		return "", err
	}
	files, err := listFiles(repo, s.path)
	if err != nil {
		return "", fmt.Errorf("can't download %s %s:\n%v", s, v, err)
	}
	hasManifest := false
	for _, f := range files {
		hasManifest = hasManifest || f.path == "package.toml"
	}
	if !hasManifest {
		where := "the root of the repository"
		if s.path != "" {
			where = "folder '" + s.path + "'"
		}
		return "", fmt.Errorf("%s %s has no package.toml in %s", s, v, where)
	}
	pkg := filepath.Join(work, "pkg")
	if err := extractFiles(repo, pkg, files); err != nil {
		return "", fmt.Errorf("can't download %s %s: %v", s, v, err)
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return "", err
	}
	if err := os.Rename(pkg, dest); err != nil {
		return "", err
	}
	// The top folder is made read-only last, since some systems need
	// write access to a folder to move it.
	if runtime.GOOS != "windows" {
		os.Chmod(dest, 0o555)
	}
	return strings.TrimSpace(commit), nil
}

// Returns the files of the commit in bare repository [repo] inside
// folder [dir], with paths relative to it. Symbolic links and submodules
// are left out. Paths that can't be files on every system are an error,
// such as two that differ only in case.
func listFiles(repo, dir string) ([]gitFile, error) {
	args := []string{"-C", repo, "ls-tree", "-r", "-z", "--full-tree", "HEAD"}
	prefix := ""
	if dir != "" {
		prefix = dir + "/"
		args = append(args, "--", prefix)
	}
	out, err := git(args...)
	if err != nil {
		return nil, err
	}
	var files []gitFile
	seen := map[string]string{}
	for _, entry := range strings.Split(out, "\x00") {
		meta, p, ok := strings.Cut(entry, "\t")
		fields := strings.Fields(meta)
		if !ok || len(fields) != 3 || !strings.HasPrefix(p, prefix) {
			continue
		}
		if fields[1] != "blob" || fields[0] == "120000" {
			continue
		}
		rel := p[len(prefix):]
		if !validFilePath(rel) {
			return nil, fmt.Errorf("the file '%s' can't be stored on every system", p)
		}
		lower := strings.ToLower(rel)
		if other, ok := seen[lower]; ok {
			return nil, fmt.Errorf("the files '%s' and '%s' differ only in case, which some systems can't store", other, p)
		}
		seen[lower] = p
		files = append(files, gitFile{path: rel, mode: fields[0], oid: fields[2]})
	}
	return files, nil
}

// Reports whether [p] is a relative path whose every part can name a
// file on macOS, Linux and Windows.
func validFilePath(p string) bool {
	if p == "" || !fs.ValidPath(p) {
		return false
	}
	for _, part := range strings.Split(p, "/") {
		if strings.EqualFold(part, ".git") || strings.ContainsAny(part, `<>:"\|?*`) || strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") {
			return false
		}
		for _, r := range part {
			if r < ' ' {
				return false
			}
		}
		base, _, _ := strings.Cut(strings.ToUpper(part), ".")
		switch base {
		case "CON", "PRN", "AUX", "NUL", "COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
			"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
			return false
		}
	}
	return true
}

// Writes [files] from repository [repo] into folder [to], read-only, with
// one `git cat-file` for all of them.
func extractFiles(repo, to string, files []gitFile) error {
	cmd := exec.Command("git", "-C", repo, "cat-file", "--batch")
	cmd.Env = gitEnv()
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	var crashed *panics.Worker
	wrote := make(chan struct{})
	panics.Go(func(w *panics.Worker) {
		crashed = w
		// git ends at the end of its input, so reading its output does too.
		stdin.Close()
		close(wrote)
	}, func() {
		panics.Plant("cache-batch")
		w := bufio.NewWriter(stdin)
		for _, f := range files {
			fmt.Fprintln(w, f.oid)
		}
		w.Flush()
		stdin.Close()
		close(wrote)
	})
	r := bufio.NewReader(stdout)
	dirs := map[string]bool{}
	writeErr := func() error {
		for _, f := range files {
			header, err := r.ReadString('\n')
			if err != nil {
				return err
			}
			fields := strings.Fields(header)
			if len(fields) != 3 || fields[0] != f.oid || fields[1] != "blob" {
				return fmt.Errorf("git can't read %s: %s", f.path, strings.TrimSpace(header))
			}
			size, err := strconv.ParseInt(fields[2], 10, 64)
			if err != nil {
				return err
			}
			target := filepath.Join(to, filepath.FromSlash(f.path))
			for d := path.Dir(f.path); d != "."; d = path.Dir(d) {
				dirs[d] = true
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
			if err != nil {
				return err
			}
			_, err = io.CopyN(out, r, size)
			if err2 := out.Close(); err == nil {
				err = err2
			}
			if err != nil {
				return err
			}
			if _, err := r.Discard(1); err != nil {
				return err
			}
			mode := os.FileMode(0o444)
			if f.mode == "100755" {
				mode = 0o555
			}
			if err := os.Chmod(target, mode); err != nil {
				return err
			}
		}
		return nil
	}()
	io.Copy(io.Discard, r)
	if err := cmd.Wait(); writeErr == nil && err != nil {
		writeErr = errors.New("git cat-file failed: " + err.Error())
	}
	<-wrote
	panics.Rethrow([]*panics.Worker{crashed})
	if writeErr != nil {
		return writeErr
	}
	if err := os.MkdirAll(to, 0o755); err != nil {
		return err
	}
	if runtime.GOOS != "windows" {
		// Windows ignores the read-only flag on folders but won't
		// remove a folder that has it.
		for d := range dirs {
			if err := os.Chmod(filepath.Join(to, filepath.FromSlash(d)), 0o555); err != nil {
				return err
			}
		}
	}
	return nil
}

// Removes folder [dir] and everything in it, including the read-only
// files and folders of the cache.
func removeTree(dir string) error {
	if _, err := os.Lstat(dir); os.IsNotExist(err) {
		return nil
	}
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			os.Chmod(p, 0o755)
		} else if err == nil && runtime.GOOS == "windows" && d.Type().IsRegular() {
			os.Chmod(p, 0o644)
		}
		return nil
	})
	return os.RemoveAll(dir)
}

// Removes every downloaded package from the cache and returns its
// folder. The checksum logs' verified tree heads are kept, so a log
// still can't rewrite the history this machine has seen.
func CleanCache() (string, error) {
	dir, err := cacheDir()
	if err != nil {
		return "", err
	}
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return dir, nil
	}
	if err != nil {
		return "", err
	}
	for _, e := range entries {
		if e.Name() == sumdbDir {
			continue
		}
		if err := removeTree(filepath.Join(dir, e.Name())); err != nil {
			return "", err
		}
	}
	return dir, nil
}
