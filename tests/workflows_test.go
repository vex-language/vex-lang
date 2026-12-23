package tests

import (
	"os"
	"path/filepath"
	"regexp"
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
