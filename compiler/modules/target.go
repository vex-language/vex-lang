package modules

import (
	"fmt"

	"github.com/vex-language/vex-lang/compiler/cc"
)

// The operating systems a program can be built for, as named by the
// cases of `os.Target` and by [c.<target>] sections of the project file.
var Targets = []string{"macos", "linux", "windows"}

// The system a program is built for.
type Target = cc.Target

// Returns the system the compiler runs on, which programs are built for
// unless [Options.Target] names another.
func Host() Target { return cc.Host() }

// Returns the source of the constants of `vex:os` that name [t].
func targetSource(t Target) string {
	return fmt.Sprintf(`/// The operating system the program is built for. Branches that test it
/// for another system are checked but not compiled.
pub const target = Target.%s

/// The processor architecture the program is built for.
pub const arch = Arch.%s
`, t.OS, t.Arch)
}
