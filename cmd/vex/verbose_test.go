package main

import (
	"regexp"
	"strings"
	"testing"
)

// vex run -v prints, on standard error, the C compiler it chose and why,
// each command the build runs, the build time and the program it starts,
// while the program's own output stays as it is.
func TestRunVerbose(t *testing.T) {
	needCC(t)
	useCache(t)
	path := writeFile(t, "fn main() {\n    println(\"hi\")\n}\n")
	code, out, errOut := runCLI("run", "-v", path)
	if code != exitOK || out != "hi\n" {
		t.Fatalf("code %d, output %q, stderr %q", code, out, errOut)
	}
	for _, re := range []string{
		`(?m)^vex: C compiler \S.* \((on PATH|from \$CC|bundled with the SDK)\)$`,
		`(?m)^vex: \S*(clang|gcc|cc)\S* .* -o \S+`,
		`(?m)^vex: built \S+ in \d+ ms$`,
		`(?m)^vex: running \S+$`,
	} {
		if !regexp.MustCompile(re).MatchString(errOut) {
			t.Errorf("stderr lacks %s:\n%s", re, errOut)
		}
	}
	// Without -v, nothing of it.
	if _, _, errOut := runCLI("run", path); strings.Contains(errOut, "vex: ") {
		t.Errorf("without -v: %q", errOut)
	}
}
