package modules

import (
	"fmt"
	"strconv"
	"strings"
)

// A semantic version such as 1.4.2, or a prefix of one such as 0.3.
type SemVer struct {
	Major, Minor, Patch int

	// How many of the three numbers were written, 1 to 3.
	Parts int
}

// Parses a version such as `0.3.1`, `0.3` or `v1`. An app's build
// number, as in `1.2.0+7`, is build metadata and doesn't count.
func ParseSemVer(s string) (SemVer, bool) {
	s = strings.TrimPrefix(s, "v")
	if base, build, ok := strings.Cut(s, "+"); ok {
		if build == "" {
			return SemVer{}, false
		}
		s = base
	}
	fields := strings.Split(s, ".")
	if len(fields) > 3 {
		return SemVer{}, false
	}
	var nums [3]int
	for i, f := range fields {
		n, err := strconv.Atoi(f)
		if err != nil || n < 0 || f == "" || f[0] == '+' || len(f) > 1 && f[0] == '0' {
			return SemVer{}, false
		}
		nums[i] = n
	}
	return SemVer{nums[0], nums[1], nums[2], len(fields)}, true
}

// Returns the version with all three numbers, such as `0.3.0`.
func (v SemVer) String() string {
	return fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch)
}

// Reports whether [v] comes before [w].
func (v SemVer) Less(w SemVer) bool {
	if v.Major != w.Major {
		return v.Major < w.Major
	}
	if v.Minor != w.Minor {
		return v.Minor < w.Minor
	}
	return v.Patch < w.Patch
}

// Reports whether [v] meets the requirement [min]: the same major version,
// and not older.
func (v SemVer) Satisfies(min SemVer) bool {
	return v.Major == min.Major && !v.Less(min)
}

// Reports whether [v] starts with the numbers written in [prefix], so that
// `0.3.2` matches `0.3`.
func (v SemVer) Matches(prefix SemVer) bool {
	return v.Major == prefix.Major &&
		(prefix.Parts < 2 || v.Minor == prefix.Minor) &&
		(prefix.Parts < 3 || v.Patch == prefix.Patch)
}
