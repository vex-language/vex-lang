package codegen

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// The functions that may use the heap verifier's copy arrays. They keep
// the arrays and their capacities in step (#472); any other code that
// grew or filled them could leave a copy writing past their end.
var verifyArrayUsers = map[string]bool{
	"vx_verify_reserve": true, "vx_verify_copy_page": true, "vx_verify_copy_large": true,
	"vx_verify_copy": true, "vx_verify_adopt": true, "vx_verify_free": true,
	"vx_verify_writes": true, "vx_moved_take": true,
}

var verifyArray = regexp.MustCompile(`\bvx_verify_(pages|pages_len|bufs|bufs_len|lbufs|lbufs_len|lcaps|larges|larges_len|larges_cap|large_copies)\b`)
var cFunction = regexp.MustCompile(`^VX_FN [^(]*\b(\w+)\(`)

// Returns the uses of the verifier's arrays in [src] outside the functions
// allowed to use them, as "function: line".
func verifyArrayMisuse(src string) []string {
	var bad []string
	fn := ""
	for i, line := range strings.Split(src, "\n") {
		if m := cFunction.FindStringSubmatch(line); m != nil && strings.HasSuffix(strings.TrimSpace(line), "{") {
			fn = m[1]
		} else if line == "}" {
			fn = ""
			continue
		}
		if !verifyArray.MatchString(line) || fn == "" && strings.HasPrefix(line, "VX_DATA ") {
			continue
		}
		if !verifyArrayUsers[fn] {
			bad = append(bad, fn+": "+strings.TrimSpace(line)+" (line "+strconv.Itoa(i+1)+")")
		}
	}
	return bad
}

func TestVerifyArraysKeptInStep(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("runtime", "vexrt.h"))
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	if bad := verifyArrayMisuse(src); len(bad) > 0 {
		t.Errorf("the verifier's arrays are used outside their functions:\n%s", strings.Join(bad, "\n"))
	}
	planted := src + "\nVX_FN void vx_other(void) {\n    vx_verify_pages = NULL;\n}\n"
	if bad := verifyArrayMisuse(planted); len(bad) != 1 {
		t.Errorf("a planted use wasn't found: %v", bad)
	}
}
