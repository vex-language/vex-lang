package modules

import (
	"runtime/debug"
	"strings"
)

// The toolchain's version, set for releases at build time with
// `-ldflags "-X github.com/vex-language/vex-lang/compiler/modules.release=..."`.
var release = "0.1.0-dev"

// Returns the version of the toolchain, as `vex version` prints it and
// `runtime.version` gives it to programs: the release version, or for an
// unreleased build `<version>-dev+<short commit>` when Go recorded the
// commit, with `-dirty` when the checkout had changes.
func Version() string {
	var settings []debug.BuildSetting
	if info, ok := debug.ReadBuildInfo(); ok {
		settings = info.Settings
	}
	return versionFrom(release, settings)
}

// Returns the version for [release] built with Go's build [settings].
func versionFrom(release string, settings []debug.BuildSetting) string {
	if !strings.HasSuffix(release, "-dev") {
		return release
	}
	var rev string
	var dirty bool
	for _, s := range settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.modified":
			dirty = s.Value == "true"
		}
	}
	if rev == "" {
		return release
	}
	if len(rev) > 7 {
		rev = rev[:7]
	}
	if dirty {
		rev += "-dirty"
	}
	return release + "+" + rev
}

// Returns the source of the constants of `vex:runtime` that describe the
// toolchain.
func versionSource() string {
	quoted := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "{", `\{`, "}", `\}`).Replace(Version())
	return "/// The version of the toolchain that built the program, as `vex version`\n" +
		"/// prints it: a release such as `1.2.0`, or `<version>-dev+<commit>` for a\n" +
		"/// build from unreleased sources.\n" +
		"pub const version = \"" + quoted + "\"\n"
}
