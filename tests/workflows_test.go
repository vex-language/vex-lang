package tests

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var topLevelGrant = regexp.MustCompile(`^  ([a-z-]+):\s*([a-z]+)\s*(#.*)?$`)

// Checks that every workflow sets a top-level permissions block that grants
// no write scope, so a job without its own block never gets more than read
// access whatever the repository's default token setting is. Jobs that need
// more grant it in their own block.
func TestWorkflowPermissions(t *testing.T) {
	var files []string
	for _, pattern := range []string{"*.yml", "*.yaml"} {
		matches, err := filepath.Glob(filepath.Join("..", ".github", "workflows", pattern))
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, matches...)
	}
	if len(files) == 0 {
		t.Fatal("no workflows found")
	}
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if msg := checkTopLevelPermissions(string(data)); msg != "" {
			t.Errorf("%s: %s", filepath.Base(f), msg)
		}
	}
}

// Returns why the workflow's top-level permissions are missing or too wide,
// or "" when they are read-only.
func checkTopLevelPermissions(src string) string {
	lines := strings.Split(src, "\n")
	for i, line := range lines {
		line = strings.TrimRight(line, "\r")
		if !strings.HasPrefix(line, "permissions:") {
			continue
		}
		value := strings.TrimSpace(strings.TrimPrefix(line, "permissions:"))
		if j := strings.Index(value, "#"); j >= 0 {
			value = strings.TrimSpace(value[:j])
		}
		switch value {
		case "read-all", "{}":
			return ""
		case "":
		default:
			return "top-level permissions is " + value + "; use read-all or a list of read grants"
		}
		grants := 0
		for _, next := range lines[i+1:] {
			next = strings.TrimRight(next, "\r")
			if strings.TrimSpace(next) == "" || strings.HasPrefix(strings.TrimSpace(next), "#") {
				continue
			}
			m := topLevelGrant.FindStringSubmatch(next)
			if m == nil {
				break
			}
			if m[2] != "read" && m[2] != "none" {
				return "top-level permissions grants " + m[1] + ": " + m[2] + "; grant it in the job that needs it"
			}
			grants++
		}
		if grants == 0 {
			return "top-level permissions block is empty"
		}
		return ""
	}
	return "no top-level permissions block"
}

// Checks the permissions check itself on blocks it must accept and reject.
func TestCheckTopLevelPermissions(t *testing.T) {
	cases := []struct {
		src string
		ok  bool
	}{
		{"on: push\npermissions:\n  contents: read\njobs:\n", true},
		{"permissions:\n  contents: read\n  actions: none\n", true},
		{"permissions: read-all\n", true},
		{"permissions: {}\n", true},
		{"on: push\njobs:\n  a:\n    permissions:\n      contents: read\n", false},
		{"permissions:\n  contents: write\n", false},
		{"permissions:\n  contents: read\n  packages: write\n", false},
		{"permissions: write-all\n", false},
		{"permissions:\njobs:\n", false},
	}
	for _, c := range cases {
		if got := checkTopLevelPermissions(c.src) == ""; got != c.ok {
			t.Errorf("checkTopLevelPermissions(%q) ok = %v, want %v", c.src, got, c.ok)
		}
	}
}

var usesLine = regexp.MustCompile(`^\s*(?:-\s*)?uses:\s*(\S+)`)
var pinnedAction = regexp.MustCompile(`^[^@\s]+@[0-9a-f]{40}$`)

// Checks that every action a workflow uses is pinned to a commit, with
// its tag in a comment, so a moved tag can't change what CI runs (P9.19d).
// Local actions (./path) and docker:// images are left alone.
func TestWorkflowActionsPinned(t *testing.T) {
	var files []string
	for _, pattern := range []string{"*.yml", "*.yaml"} {
		matches, err := filepath.Glob(filepath.Join("..", ".github", "workflows", pattern))
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, matches...)
	}
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, msg := range unpinnedActions(string(data)) {
			t.Errorf("%s: %s", filepath.Base(f), msg)
		}
	}
}

// Returns a line for each `uses:` of [src] that names an action by
// anything but a 40-character commit with a tag comment.
func unpinnedActions(src string) []string {
	var bad []string
	for i, line := range strings.Split(src, "\n") {
		m := usesLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		ref := strings.Trim(m[1], `"'`)
		if strings.HasPrefix(ref, "./") || strings.HasPrefix(ref, "docker://") {
			continue
		}
		if !pinnedAction.MatchString(ref) {
			bad = append(bad, "line "+strconv.Itoa(i+1)+": "+ref+" isn't pinned to a commit")
			continue
		}
		if !strings.Contains(line, "# v") {
			bad = append(bad, "line "+strconv.Itoa(i+1)+": "+ref+" has no `# v...` tag comment")
		}
	}
	return bad
}

// Checks the pin check itself on lines it must accept and reject.
func TestUnpinnedActions(t *testing.T) {
	sha := strings.Repeat("a", 40)
	cases := []struct {
		line string
		ok   bool
	}{
		{"      - uses: actions/checkout@" + sha + " # v4.2.2", true},
		{"        uses: actions/cache/save@" + sha + " # v4.2.0", true},
		{"      - uses: ./.github/actions/local", true},
		{"      - uses: docker://alpine:3.20", true},
		{"      - uses: actions/checkout@v4", false},
		{"      - uses: actions/checkout@main", false},
		{"      - uses: actions/checkout@" + sha, false},
		{"      - uses: actions/checkout@" + sha[:39] + " # v4", false},
		{"      - uses: actions/checkout@" + strings.Repeat("A", 40) + " # v4", false},
	}
	for _, c := range cases {
		if got := len(unpinnedActions(c.line)) == 0; got != c.ok {
			t.Errorf("unpinnedActions(%q) ok = %v, want %v", c.line, got, c.ok)
		}
	}
}
