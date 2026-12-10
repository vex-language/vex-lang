package bind

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"time"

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
		res, err := Generate(opts)
		if err != nil {
			return wrote, err
		}
		if old, err := fsretry.ReadFile(out); err == nil && bytes.Equal(old, res.Source) {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			return wrote, err
		}
		if err := writeFile(out, res.Source); err != nil {
			return wrote, err
		}
		wrote = append(wrote, e.Out)
	}
	return wrote, nil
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
			res, err := Generate(opts)
			if err != nil {
				return out, err
			}
			if err := os.MkdirAll(cache, 0o755); err != nil {
				return out, err
			}
			if err := writeFile(kept, res.Source); err != nil {
				return out, err
			}
			text = res.Source
		}
		out[file] = string(text)
	}
	return out, nil
}

// Writes [data] to [path] through a temporary file beside it, so a build
// running alongside reads the old file or the new one, never half of it.
// Builds writing the same file at once write the same bytes, so a file
// that already holds them is left alone, and a rename Windows keeps
// refusing while others read the file counts when one of them got there
// first.
func writeFile(path string, data []byte) error {
	if sameContent(path, data) {
		return nil
	}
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
	}
	return werr
}

// Reports whether the file at [path] holds exactly [data].
func sameContent(path string, data []byte) bool {
	old, err := fsretry.ReadFile(path)
	return err == nil && bytes.Equal(old, data)
}
