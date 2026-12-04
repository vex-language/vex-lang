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
// [t] and whether the build is a [debug] one. Both enums list every
// system and architecture on every target and are `@nonExhaustive`, so
// a `match` on them has a `_` arm and keeps building when one is added.
func targetSource(t Target, debug bool) string {
	return fmt.Sprintf(`/// An operating system a program can be built for. `+"`os.target`"+` is the one
/// the program is built for; `+"`none`"+` is a microcontroller without one.
@nonExhaustive
pub enum Target {
    macos
    linux
    windows
    ios
    android
    none
}

/// A processor architecture a program can be built for. `+"`os.arch`"+` is the
/// one the program is built for; `+"`armv7`"+` is 32-bit ARM and `+"`armv6m`"+` the
/// Cortex-M0+ of microcontrollers.
@nonExhaustive
pub enum Arch {
    arm64
    x64
    armv7
    armv6m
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
`, t.OS, t.Arch, debug, t.Simulator)
}
