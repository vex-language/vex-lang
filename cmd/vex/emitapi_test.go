package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The API description written by vex build --emit-api, to a file or
// standard output, and by vex doc --json, matches the golden file of
// tests/doc/hostkit, and building nothing else.
func TestEmitAPI(t *testing.T) {
	pkg := filepath.Join("..", "..", "tests", "doc", "hostkit")
	want, err := os.ReadFile(filepath.Join("..", "..", "tests", "doc", "hostkit.api.json"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	out := filepath.Join(dir, "api", "hostkit.json")
	for run := 0; run < 2; run++ {
		if code, stdout, stderr := runCLI("build", "--emit-api", out, pkg); code != exitOK || stdout != "" {
			t.Fatalf("build --emit-api: code %d, stdout %q, stderr %q", code, stdout, stderr)
		}
		got, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != string(want) {
			t.Fatalf("run %d: the written API differs from tests/doc/hostkit.api.json", run+1)
		}
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("--emit-api alone built more than the API: %v", entries)
	}
	if code, stdout, stderr := runCLI("build", "--emit-api", "-", pkg); code != exitOK || stdout != string(want) {
		t.Errorf("--emit-api -: code %d, stderr %q", code, stderr)
	}
	if code, stdout, stderr := runCLI("doc", "--json", pkg); code != exitOK || stdout != string(want) {
		t.Errorf("doc --json: code %d, stderr %q", code, stderr)
	}
	if code, _, stderr := runCLI("doc", "--json", pkg, "Ping"); code != exitUsage || !strings.Contains(stderr, "--json prints the whole API") {
		t.Errorf("doc --json with a name: code %d, stderr %q", code, stderr)
	}
	if code, _, stderr := runCLI("build", "--emit-api", "-", "--print-app-info", "--json", pkg); code != exitUsage || !strings.Contains(stderr, "--emit-api can't be given with --print-app-info") {
		t.Errorf("with --print-app-info: code %d, stderr %q", code, stderr)
	}

	// A program with errors gets them reported and no API.
	writeProject(t, dir, map[string]string{"bad/main.vx": "pub fn f() -> int => \"no\"\n"})
	if code, _, stderr := runCLI("doc", "--json", filepath.Join(dir, "bad", "main.vx")); code != exitError || !strings.Contains(stderr, "error:") {
		t.Errorf("errors: code %d, stderr %q", code, stderr)
	}
}

// With -o, --emit-api writes the API and builds the program too.
func TestEmitAPIWithBuild(t *testing.T) {
	dir := t.TempDir()
	writeProject(t, dir, map[string]string{"app/main.vx": "/// Greets.\npub fn greet() -> string => \"hi\"\n\nfn main() { println(greet()) }\n"})
	api := filepath.Join(dir, "api.json")
	bin := filepath.Join(dir, "greeter")
	if code, _, stderr := runCLI("build", "--emit-api", api, "-o", bin, filepath.Join(dir, "app", "main.vx")); code != exitOK {
		t.Fatalf("code %d, stderr %q", code, stderr)
	}
	got, err := os.ReadFile(api)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), `"signature": "fn greet() -> string"`) || !strings.Contains(string(got), `"file": "main.vx"`) {
		t.Errorf("api:\n%s", got)
	}
	matches, _ := filepath.Glob(bin + "*")
	if len(matches) == 0 {
		t.Error("no program was built")
	}
}
