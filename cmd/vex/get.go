package main

import (
	"flag"
	"fmt"
	"io"

	"github.com/vex-language/vex-lang/compiler/packages"
)

const getHelp = `Adds each repository to package.toml, under the name the package gives
itself, and records the exact version and content hash of every
dependency, including indirect ones, in package.lock. Without a version
the newest tag is used; 1.2 means the newest 1.2.x. With no repositories
it downloads what package.toml lists and writes package.lock again.

  vex get https://github.com/ann/charts
  vex get https://github.com/ann/charts@0.3.1
  vex get --path camera https://github.com/vex-lang/packages

A dependency can also be a folder on disk, written by hand in
package.toml with a path relative to it and no git or version:

  ui = { path = "../.." }

Builds read such a folder on every build, so edits show up at once.
vex get records it in package.lock with its path, not a hash. A package
used from git can't have path dependencies.

In a project an installed extension claims, such as an app, vex get then
runs the extension's prepare step when the extension asks for it, so the
files it generates from the packages stay current. A failing prepare
fails vex get.

Flags:
  --path folder     the folder of the package, for repositories that hold
                    several packages (tagged camera/v0.2.0)

Each version is downloaded once into a shared, read-only cache. When
VEX_SUMDB names a checksum log, a public record of the hash every version
had when it was first fetched, a version new to package.lock is checked
against it, so a moved tag or a changed download stops it. Builds check
every package against package.lock and need no network once the cache
holds them.

Environment:
  VEX_CACHE         where downloaded packages are kept (default: vex/pkg in
                    the system's cache folder); vex clean --packages empties it
  VEX_SUMDB         the checksum log: its verifier key, then optionally a
                    space and its URL (default: none yet); off turns the
                    check off
  VEX_PRIVATE       comma-separated patterns of private repositories, such
                    as github.com/acme or *.corp.example, never sent to the
                    checksum log
  VEX_NOSUMCHECK    patterns of repositories that skip the checksum log
`

func runGet(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("get", flag.ContinueOnError)
	fs.SetOutput(stderr)
	path := fs.String("path", "", "the folder of the package inside the repository")
	fs.Usage = func() { fmt.Fprintln(stderr, "Usage: vex get [--path folder] [repository[@version]]...") }
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	if *path != "" && fs.NArg() == 0 {
		fs.Usage()
		return exitUsage
	}
	if err := packages.Get(".", fs.Args(), *path, stdout); err != nil {
		return report(nil, err, stderr)
	}
	return afterGet(stdout, stderr)
}
