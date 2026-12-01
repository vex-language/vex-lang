package main

import (
	"flag"
	"fmt"
	"io"

	"github.com/vex-language/vex-lang/compiler/packages"
)

const cleanHelp = `Flags:
  --cache           remove every package vex get and builds downloaded

Packages in the cache are read-only and shared by every project, so they
are removed with this command rather than by hand. Projects download
what they need again on their next build. The tree heads checked against
the checksum log are kept.

Environment:
  VEX_CACHE         the package cache (default: vex/pkg in the system's
                    cache folder)
`

func runClean(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("clean", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cache := fs.Bool("cache", false, "remove the downloaded packages")
	fs.Usage = func() { fmt.Fprintln(stderr, "Usage: vex clean --cache") }
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	if !*cache || fs.NArg() > 0 {
		fs.Usage()
		return exitUsage
	}
	dir, err := packages.CleanCache()
	if err != nil {
		return report(nil, err, stderr)
	}
	fmt.Fprintf(stdout, "Removed the packages in %s\n", dir)
	return exitOK
}
