package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/vex-language/vex-lang/compiler/modules"
)

var (
	toolchainMu sync.Mutex

	// The toolchain notes printed so far, by project folder, so that a
	// command loading a program several times prints each once.
	toolchainNotes = map[string]bool{}
)

// Checks the `vex` constraints of the project in folder [dir] and of its
// packages [pkgs] against this toolchain, before anything is compiled.
// Notes on constraints only a dev build's release meets go to [stderr].
func checkToolchain(dir string, pkgs map[string]*modules.Package, stderr io.Writer) error {
	notes, err := modules.CheckToolchain(dir, pkgs, modules.Version(), modules.ToolchainRoot())
	if stderr == io.Discard {
		return err
	}
	toolchainMu.Lock()
	defer toolchainMu.Unlock()
	for _, n := range notes {
		if key := dir + "\x00" + n; !toolchainNotes[key] {
			toolchainNotes[key] = true
			fmt.Fprintf(stderr, "note: %s\n", n)
		}
	}
	return err
}

// Adds to a [modules.ToolchainError] in [err] the hint that Xcode runs
// the toolchain the Generated.xcconfig in [outDir] pins, which a build
// with the newer toolchain replaces.
func xcodeToolchainHint(err error, outDir string) {
	var te *modules.ToolchainError
	if !errors.As(err, &te) {
		return
	}
	config := filepath.Join(outDir, "Generated.xcconfig")
	root := xcconfigValue(config, "VEX_ROOT")
	if root == "" {
		root = modules.ToolchainRoot()
	}
	hint := fmt.Sprintf("Xcode runs the vex in VEX_ROOT = %s, which %s pins; run vex build --xcode once with the newer toolchain to update it", root, config)
	for i := range te.List {
		te.List[i].Hint = hint
	}
}

// Returns the value of [key] in the Xcode settings file [path], or "".
func xcconfigValue(path, key string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), "=")
		if ok && strings.TrimSpace(k) == key {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
