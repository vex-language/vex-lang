package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Runs `vex repl` with [input] typed in and returns its output.
func typeRepl(t *testing.T, input string) (stdout, stderr string) {
	t.Helper()
	needCC(t)
	old := replStdin
	replStdin = strings.NewReader(input)
	defer func() { replStdin = old }()
	var out, errOut bytes.Buffer
	if code := run([]string{"repl"}, &out, &errOut); code != exitOK {
		t.Fatalf("code %d, stderr %q", code, errOut.String())
	}
	return out.String(), errOut.String()
}

// Returns the lines of REPL output [out] after the banner, with the
// prompts removed.
func replLines(out string) []string {
	_, out, _ = strings.Cut(out, "\n")
	var lines []string
	for _, line := range strings.Split(out, "\n") {
		for strings.HasPrefix(line, "> ") || strings.HasPrefix(line, ". ") {
			line = line[2:]
		}
		if line = strings.TrimSpace(line); line != "" && line != ">" {
			lines = append(lines, line)
		}
	}
	return lines
}

func TestReplSession(t *testing.T) {
	out, errOut := typeRepl(t, `1 + 2
"hi"
var count = 0
fn inc() {
    count += 1
}
inc()
inc()
count
println("once")
let xs = [1, 2,
    3]
xs.map { it * 10 }
let total = xs[0] +
    xs[2]
total
struct Point { x: int, y: int }
Point(x: 1, y: 2)
import "vex:math"
math.sqrt(16.0)
let (a, b) = (5, 6)
a * b
if count > 1 {
    println("big")
}
:reset
:quit
1
`)
	if errOut != "" {
		t.Errorf("stderr: %q", errOut)
	}
	want := []string{"3", "hi", "2", "once", "[10, 20, 30]", "4", "Point(x: 1, y: 2)", "4.0", "30", "big", "Cleared the session."}
	if got := replLines(out); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	if !strings.HasPrefix(out, "Vex ") {
		t.Errorf("no banner: %q", out)
	}
}

func TestReplErrors(t *testing.T) {
	out, errOut := typeRepl(t, `let n: int = "no"
n
let k = 1
let k = 2
fn twice(x: int) -> int => x * 2
twice(4)
fn twice(x: string) -> string => x + x
[1, 2][5]
println("still here")
k
:nope
`)
	want := []string{"8", "still here", "1"}
	if got := replLines(out); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	for _, msg := range []string{
		"error: 'n': expected int, found string\n --> repl:1:14\n",
		"1 | let n: int = \"no\"\n",
		"error: unknown name 'n'\n --> repl:1:1\n",
		"error: 'k' is already declared",
		"error: argument 'x': expected string, found int\n --> earlier input:1:7\n",
		"error: index 5 is out of range for a list of length 2\n --> repl:1\n",
		"unknown command :nope",
	} {
		if !strings.Contains(errOut, msg) {
			t.Errorf("stderr missing %q:\n%s", msg, errOut)
		}
	}
	if strings.Contains(errOut, "isn't used") {
		t.Errorf("an expression with an error also said its value isn't used:\n%s", errOut)
	}
}

func TestReplHidesReplayedOutput(t *testing.T) {
	out, _ := typeRepl(t, `println("first")
print("no line break")
println("second")
`)
	want := "first\n> no line break> second\n"
	if !strings.Contains(out, want) {
		t.Errorf("output %q doesn't contain %q", out, want)
	}
	if strings.Count(out, "first") != 1 {
		t.Errorf("replayed output shown again: %q", out)
	}
}

func TestReplType(t *testing.T) {
	out, errOut := typeRepl(t, `let xs = [1, 2]
:type xs
:type 1.5 * 2
:type xs.map { "{it}" }
:type println("x")
:type nothing
:type
`)
	want := []string{"[int]", "float", "[string]", "void"}
	if got := replLines(out); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	if !strings.Contains(errOut, "unknown name 'nothing'") || !strings.Contains(errOut, "Usage: :type <expression>") {
		t.Errorf("stderr: %q", errOut)
	}
}

func TestReplHelp(t *testing.T) {
	out, _ := typeRepl(t, ":help\n")
	if !strings.Contains(out, ":type <expr>") || !strings.Contains(out, ":reset") {
		t.Errorf("help: %q", out)
	}
	code, out, _ := runCLI("help", "repl")
	if code != exitOK || !strings.Contains(out, "Usage: vex repl") || !strings.Contains(out, ":quit") {
		t.Errorf("vex help repl: code %d, output %q", code, out)
	}
}

func TestNeedsMore(t *testing.T) {
	for _, tt := range []struct {
		src  string
		more bool
	}{
		{"1 + 2", false},
		{"fn f() {", true},
		{"fn f() {\n}", false},
		{"[1, 2,", true},
		{"let a = 1 +", true},
		{"let s = \"{\"", false},
		{"let s = \"\"\"", true},
		{"let s = \"\"\"\n  a\n  \"\"\"", false},
		{"/* open", true},
		{"/* a /* b */ c */ 1", false},
		{"x // {", false},
		{"let r = r\"\\d{\"", false},
		{"}", false},
		{"let p = r\"C:\\\"", false},
		{"let p = r\"\"\"\n  C:\\\"\"\"", false},
	} {
		if got := needsMore(tt.src); got != tt.more {
			t.Errorf("needsMore(%q) = %v, want %v", tt.src, got, tt.more)
		}
	}
}

// Changes the current folder to [dir] until the test ends.
func chdir(t *testing.T, dir string) {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chdir(wd) })
}

func TestReplImportsFolderModules(t *testing.T) {
	util := "pub fn double(n: int) -> int => n * 2\n"
	project := t.TempDir()
	writeProject(t, project, map[string]string{
		"package.toml": "[package]\nname = \"app\"\n",
		"main.vx":      "fn main() {}\n",
		"util/util.vx": util,
		"src/note.txt": "",
	})
	plain := t.TempDir()
	writeProject(t, plain, map[string]string{"util/util.vx": util})
	for _, tt := range []struct{ name, dir string }{
		{"project", project},
		{"project subfolder", filepath.Join(project, "src")},
		{"plain folder", plain},
	} {
		t.Run(tt.name, func(t *testing.T) {
			chdir(t, tt.dir)
			out, errOut := typeRepl(t, "import \"util\"\nutil.double(21)\n")
			if errOut != "" {
				t.Errorf("stderr: %q", errOut)
			}
			if got := replLines(out); strings.Join(got, "|") != "42" {
				t.Errorf("got %q", got)
			}
		})
	}
}

func TestReplImportsPackages(t *testing.T) {
	needCC(t)
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not found")
	}
	config := filepath.Join(t.TempDir(), "gitconfig")
	os.WriteFile(config, nil, 0o644)
	t.Setenv("GIT_CONFIG_GLOBAL", config)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("VEX_CACHE", filepath.Join(t.TempDir(), "cache"))
	url := gitRepo(t, "v0.1.0", map[string]string{
		"package.toml": "[package]\nname = \"shout\"\n",
		"shout.vx":     "pub fn shout(s: string) -> string => s + \"!\"\n",
	})
	app := t.TempDir()
	writeProject(t, app, map[string]string{
		"package.toml": "[package]\nname = \"app\"\n",
		"main.vx":      "fn main() {}\n",
	})
	chdir(t, app)
	if code, _, errOut := runCLI("get", url); code != exitOK {
		t.Fatalf("get: code %d, stderr %q", code, errOut)
	}
	out, errOut := typeRepl(t, "import \"package:shout\"\nshout.shout(\"hi\")\n")
	if errOut != "" {
		t.Errorf("stderr: %q", errOut)
	}
	if got := replLines(out); strings.Join(got, "|") != "hi!" {
		t.Errorf("got %q", got)
	}
}
