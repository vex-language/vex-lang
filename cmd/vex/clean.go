package main

import (
	"flag"
	"fmt"
	"io"

	"github.com/vex-language/vex-lang/compiler/cc"
	"github.com/vex-language/vex-lang/compiler/packages"
)

const cleanHelp = `Flags:
  --build           remove the whole build cache
  --packages        remove all downloaded packages (also --cache)

Without flags, nothing shared is removed: the caches below belong to
every project and every running build, so they go only when asked for.
In an app project the ui extension first removes the app's own outputs.

The build cache keeps the C libraries of the standard library, such as
SQLite and zlib, and the C code of packages, compiled once for each
compiler and target, and the declarations bound for packages from git
whose own are missing or out of date. Builds
compile what they need again, and remove objects no build has used for
five days on their own, so it rarely needs clearing. Builds running at
once share it safely; clearing it waits for the running ones to finish.

Packages in the package cache are read-only and shared by every project,
so they are removed with this command rather than by hand. Projects
download what they need again on their next build. The tree heads
checked against the checksum log are kept.

Environment:
  VEX_BUILD_CACHE   the build cache (default: vex/build in the system's
                    cache folder)
  VEX_CACHE         the package cache (default: vex/pkg in the system's
                    cache folder)
`

func runClean(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("clean", flag.ContinueOnError)
	fs.SetOutput(stderr)
	build := fs.Bool("build", false, "remove the build cache")
	pkgs := fs.Bool("packages", false, "remove the downloaded packages")
	cache := fs.Bool("cache", false, "remove the downloaded packages")
	fs.Usage = func() { fmt.Fprintln(stderr, "Usage: vex clean [--build] [--packages]") }
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	if fs.NArg() > 0 {
		fs.Usage()
		return exitUsage
	}
	*pkgs = *pkgs || *cache
	if !*build && !*pkgs {
		fmt.Fprintln(stdout, "Nothing to remove; --build empties the shared build cache and --packages the shared package cache")
		return exitOK
	}
	if *build {
		dir, err := cc.CleanBuildCache()
		if err != nil {
			return report(nil, err, stderr)
		}
		fmt.Fprintf(stdout, "Removed the build cache in %s\n", dir)
	}
	if *pkgs {
		dir, err := packages.CleanCache()
		if err != nil {
			return report(nil, err, stderr)
		}
		fmt.Fprintf(stdout, "Removed the packages in %s\n", dir)
	}
	return exitOK
}
