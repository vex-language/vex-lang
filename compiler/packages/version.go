package packages

import "github.com/vex-language/vex-lang/compiler/modules"

// A semantic version such as 1.4.2, or a prefix of one such as 0.3.
type version = modules.SemVer

// Parses a version such as `0.3.1`, `0.3` or `v1`.
func parseVersion(s string) (version, bool) { return modules.ParseSemVer(s) }
