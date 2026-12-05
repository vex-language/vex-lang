package tests

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"testing"
	"time"

	"github.com/vex-language/vex-lang/compiler/cc"
)

// Decoding JSON straight into a type and through a `Json` value must give
// the same results. fuzzprogs/jsondiff.vx decodes the text of a file into
// several Codable types by both routes and exits with status 1 when they
// disagree; this target builds it once and runs it on each input.
//
// Run with: go test ./tests -run '^$' -fuzz FuzzJSONDecode -fuzztime 10m
func FuzzJSONDecode(f *testing.F) {
	if _, err := cc.Command(); err != nil {
		f.Skip(err)
	}
	src, opts, err := compileFor("fuzzprogs/jsondiff.vx", cc.Host())
	if err != nil {
		f.Fatal(err)
	}
	exe := filepath.Join(f.TempDir(), "jsondiff")
	if cc.Host().OS == "windows" {
		exe += ".exe"
	}
	if err := cc.CompileWith(src, exe, opts); err != nil {
		f.Fatal(err)
	}
	for _, s := range []string{
		`{"id": 1, "name": "a"}`,
		`{"name": "b", "tags": ["x"], "id": 2, "kind": "l"}`,
		`{"id": 3, "skip": {"deep": [1, {"x": null}, "s"]}, "name": "c"}`,
		`{"i\u0064": 4, "n\u0061me": "\u00e9\n"}`,
		`{"id": 5, "id": 6, "name": "d"}`,
		`{"id": 8, "name": "f", "at": {"y": 2, "x": 1.5}, "shape": {"rect": {"h": 3, "w": 4}}}`,
		`{"id": 9, "name": "g", "extra": [true, {"k": -0.5e3}]}`,
		`{"id": 9223372036854775807, "name": "max"}`,
		`{"id": 9223372036854775808, "name": "over"}`,
		`{"id": 1.0, "name": "float"}`,
		`{"id": 1, "name": "a", "shape": {"dot": 1, "rect": 2}}`,
		`{"x": 1, "y": 2}`,
		`{"circle": {"radius": 2.5}}`,
		`"s"`, `"l"`, `null`, `true`, `-0`, `1e400`, `1e-400`, `[1, 2, 3]`,
		`[0, -0, 0.1, 1e22, 1e23, 5e-324, 1.7976931348623157e308]`,
		`{"a": 1.5, "b": -2}`,
		`{"name": "t", "children": [{"name": "u", "attrs": {"k": 1}}], "attrs": {}}`,
		`[{"id": 1, "name": "a"}, {"id": 2, "name": "b"}]`,
	} {
		f.Add([]byte(s))
	}
	// Strings quoted in the JSON tests become seeds too.
	quoted := regexp.MustCompile(`"(?:[^"\\\n]|\\.)*"`)
	for _, path := range []string{"run/json_direct.vx", "run/json.vx"} {
		text, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		for _, q := range quoted.FindAll(text, -1) {
			if s, err := strconv.Unquote(string(q)); err == nil && len(s) > 1 {
				f.Add([]byte(s))
			}
		}
	}
	dir := f.TempDir()
	f.Fuzz(func(t *testing.T, data []byte) {
		in := filepath.Join(dir, "in"+strconv.Itoa(os.Getpid())+".json")
		if err := os.WriteFile(in, data, 0o644); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(exe, in)
		cmd.WaitDelay = time.Second
		timer := time.AfterFunc(20*time.Second, func() { cmd.Process.Kill() })
		out, err := cmd.CombinedOutput()
		if !timer.Stop() {
			t.Fatalf("decoder hung on %q", data)
		}
		if err != nil {
			t.Fatalf("%v on %q:\n%s", err, data, out)
		}
	})
}
