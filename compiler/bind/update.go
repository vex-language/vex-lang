package bind

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"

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
		if old, err := os.ReadFile(out); err == nil && bytes.Equal(old, res.Source) {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			return wrote, err
		}
		if err := os.WriteFile(out, res.Source, 0o644); err != nil {
			return wrote, err
		}
		wrote = append(wrote, e.Out)
	}
	return wrote, nil
}
