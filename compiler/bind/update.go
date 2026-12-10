package bind

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/vex-language/vex-lang/compiler/filelock"
	"github.com/vex-language/vex-lang/compiler/fsretry"
	"github.com/vex-language/vex-lang/compiler/modules"
)

// The version of the generated code, part of every stamp, so files
// written by an older vex are written again.
const generation = "3"

// Returns the stamp of a generated file: a hash of the options and of the
// [inputs] inside [dir] the declarations come from.
func stamp(opts Options, dir string, inputs []string) string {
	h := sha256.New()
	h.Write([]byte(generation + "\x00" + opts.Header + "\x00" + strings.Join(opts.Prefixes, "\x01") + "\x00" + strings.Join(opts.Flags, "\x01") + "\x00"))
	for _, name := range sortedKeys(opts.Release) {
		h.Write([]byte(name + "=" + opts.Release[name] + "\x01"))
	}
	h.Write([]byte("\x00" + strings.Join(opts.Async, "\x01") + "\x00"))
	for _, in := range inputs {
		src, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(in)))
		if err != nil {
			// A missing file makes the stamp differ.
			src = []byte("\x00missing")
		}
		h.Write([]byte(in + "\x00"))
		h.Write(bytes.ReplaceAll(src, []byte("\r\n"), []byte("\n")))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// Reports whether the file at [out] was generated with [opts] from files
// that haven't changed since.
func UpToDate(out string, opts Options) bool {
	f, err := os.Open(out)
	if err != nil {
		return false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for i := 0; i < 3 && sc.Scan(); i++ {
		rest, ok := strings.CutPrefix(sc.Text(), "// vex-bind: ")
		if !ok {
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) == 0 {
			return false
		}
		dir, err := filepath.Abs(opts.Dir)
		if err != nil {
			return false
		}
		return stamp(opts, dir, fields[1:]) == fields[0]
	}
	return false
}

// Writes the file of each `bind` entry of project [proj] in [dir] again
// when its header changed, with the C compiler [flags]. Returns the files
// it wrote, relative to [dir].
func Update(dir string, proj *modules.Project, flags []string) ([]string, error) {
	var wrote []string
	for _, e := range proj.CBinds {
		opts := Options{Header: e.Header, Prefixes: e.Prefixes, Flags: flags, Dir: dir, Release: e.Release, Async: e.Async}
		out := filepath.Join(dir, filepath.FromSlash(e.Out))
		if UpToDate(out, opts) {
			continue
		}
		changed, err := updateLocked(out, func() ([]byte, error) {
			res, err := Generate(opts)
			if err != nil {
				return nil, err
			}
			return res.Source, nil
		}, func() bool { return UpToDate(out, opts) })
		if err != nil {
			return wrote, err
		}
		if changed {
			wrote = append(wrote, e.Out)
		}
	}
	return wrote, nil
}

// Brings the generated file at [out] up to date while holding a lock on
// it that every vex process sees, so builds running at once take turns:
// the first generates and writes it, the others find it [upToDate]. Only
// the holder reads, compares and replaces the file. Reports whether it
// wrote the file.
func updateLocked(out string, generate func() ([]byte, error), upToDate func() bool) (bool, error) {
	unlock, err := filelock.Lock(lockPath(out))
	if err != nil {
		return false, err
	}
	defer unlock()
	if upToDate() {
		return false, nil
	}
	data, err := generate()
	if err != nil {
		return false, err
	}
	if sameContent(out, data) {
		return false, nil
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return false, err
	}
	return true, writeFile(out, data)
}

// Returns the lock file of the generated file at [path]: in the system's
// temporary folder, named by a hash of the absolute path, so no lock file
// is left in the project.
func lockPath(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	sum := sha256.Sum256([]byte(filepath.Clean(path)))
	return filepath.Join(os.TempDir(), "vex-bind-"+hex.EncodeToString(sum[:])[:16]+".lock")
}

// How stale a kept file's time may get before a build that uses it brings
// it up to date, so trimming the build cache keeps it.
const usedResolution = time.Hour

// Returns the files of the `bind` entries of the read-only package [proj]
// in [dir] whose file there is missing or out of date, by the path on
// disk each stands for. They are generated with the C compiler [flags]
// into the folder [cache] and kept there, so later builds reuse them
// while the headers stay the same.
func UpdateCached(dir string, proj *modules.Project, flags []string, cache string) (map[string]string, error) {
	out := map[string]string{}
	for _, e := range proj.CBinds {
		opts := Options{Header: e.Header, Prefixes: e.Prefixes, Flags: flags, Dir: dir, Release: e.Release, Async: e.Async}
		file := filepath.Join(dir, filepath.FromSlash(e.Out))
		if UpToDate(file, opts) {
			continue
		}
		sum := sha256.Sum256([]byte(file))
		kept := filepath.Join(cache, "bind-"+hex.EncodeToString(sum[:])[:16]+"-"+filepath.Base(file))
		var text []byte
		if info, err := os.Stat(kept); err == nil && UpToDate(kept, opts) {
			if now := time.Now(); now.Sub(info.ModTime()) > usedResolution {
				os.Chtimes(kept, now, now)
			}
			// Trimming the cache may remove it meanwhile.
			text, _ = os.ReadFile(kept)
		}
		if text == nil {
			var generated []byte
			_, err := updateLocked(kept, func() ([]byte, error) {
				res, err := Generate(opts)
				if err != nil {
					return nil, err
				}
				generated = res.Source
				return res.Source, nil
			}, func() bool { return UpToDate(kept, opts) })
			if err != nil {
				return out, err
			}
			text = generated
			if text == nil {
				// Another build wrote it meanwhile, unless trimming the
				// cache has removed it since.
				if text, err = fsretry.ReadFile(kept); err != nil {
					res, err := Generate(opts)
					if err != nil {
						return out, err
					}
					text = res.Source
				}
			}
		}
		out[file] = string(text)
	}
	return out, nil
}

// Writes [data] to [path] through a temporary file beside it, so a build
// running alongside reads the old file or the new one, never half of it.
// A rename Windows keeps refusing while a reader holds the file still
// counts when the file already holds [data].
func writeFile(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+"-*.tmp")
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
		werr = fsretry.Rename(tmp.Name(), path)
	}
	if werr != nil {
		os.Remove(tmp.Name())
		if sameContent(path, data) {
			return nil
		}
		if errors.Is(werr, fs.ErrPermission) {
			werr = fmt.Errorf("can't replace %s while another program has it open: %w", path, werr)
		}
	}
	return werr
}

// Reports whether the file at [path] holds exactly [data].
func sameContent(path string, data []byte) bool {
	old, err := fsretry.ReadFile(path)
	return err == nil && bytes.Equal(old, data)
}
