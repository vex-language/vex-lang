package modules

import (
	"fmt"

	"github.com/vex-language/vex-lang/compiler/cc"
)

// The operating systems a program can be built for, as named by the
// cases of `os.Target` and by [c.<target>] sections of the project file.
var Targets = []string{"macos", "linux", "windows", "ios", "android"}

// The system a program is built for.
type Target = cc.Target

// Returns the system the compiler runs on, which programs are built for
// unless [Options.Target] names another.
func Host() Target { return cc.Host() }

// Returns the source of the enums and constants of `vex:os` that name
// [t] and whether the build is a [debug] one. A microcontroller target
// adds the cases `none` and `armv6m`, an iOS target the case `ios` and an
// Android target the case `android`, which other builds don't have, so
// their `match` statements need no case for them.
func targetSource(t Target, debug bool) string {
	systems, archs := "macos, linux, windows", "arm64, x64, armv7"
	switch {
	case t.Freestanding():
		systems += ", none"
		archs += ", armv6m"
	case t.OS == "ios", t.OS == "android":
		systems += ", " + t.OS
	}
	return fmt.Sprintf(`/// An operating system a program can be built for. `+"`os.target`"+` is the one
/// the program is built for.
pub enum Target {
    %s
}

/// A processor architecture a program can be built for. `+"`os.arch`"+` is the
/// one the program is built for; `+"`armv7`"+` is 32-bit ARM.
pub enum Arch {
    %s
}

/// The operating system the program is built for. Branches that test it
/// for another system are checked but not compiled.
pub const target = Target.%s

/// The processor architecture the program is built for.
pub const arch = Arch.%s

/// Whether the program is a debug build: true in `+"`vex run`, `vex test`"+` and
/// `+"`vex build --debug`"+`, false in other builds and in `+"`vex test --release`"+`. Branches that test it are
/// checked, but only the branch taken is compiled.
pub const isDebug = %t

/// Whether the program is built for the iOS Simulator rather than a
/// device; false for every other target.
pub const isSimulator = %t
`, systems, archs, t.OS, t.Arch, debug, t.Simulator)
}
