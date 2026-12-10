package main

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/vex-language/vex-lang/compiler/adb"
	"github.com/vex-language/vex-lang/compiler/cc"
	"github.com/vex-language/vex-lang/compiler/modules"
)

// How much of a project folder `vex test` copies to a device.
const deviceDataLimit = 128 << 20

// A device that runs the tests of `vex test --target android-*`.
type testDevice struct {
	adb     string
	serial  string
	session *adb.Session
}

// Finds the device to run on: the one [serial] names, or ANDROID_SERIAL
// does, else the only one connected. It reports why it can't.
func chooseDevice(serial string, stderr io.Writer) (*testDevice, int) {
	path, err := adb.Find()
	if err != nil {
		fmt.Fprintf(stderr, "vex: %v\n", err)
		return nil, exitError
	}
	if serial == "" {
		serial = os.Getenv("ANDROID_SERIAL")
	}
	devs, err := adb.Devices(path)
	if err == nil {
		var dev adb.Device
		if dev, err = adb.Choose(devs, serial, "--serial"); err == nil {
			return &testDevice{adb: path, serial: dev.Serial}, exitOK
		}
	}
	fmt.Fprintf(stderr, "vex: %v\n", err)
	return nil, exitError
}

// Runs the test program [exe], built for [sys], on [dev] with [args],
// from the project folder [project] when it is one, whose files are
// copied beside it so tests find their data where they look for it. It
// returns the exit status of the tests, which are those of vex test on
// this computer.
func (dev *testDevice) run(sys cc.Target, exe, project string, args []string, stop stopSignals, stdout, stderr io.Writer) int {
	// Other runs may drive the same device; they take turns.
	unlock, err := adb.LockDevice(dev.serial, "vex test", "vex test "+filepath.Base(project), 0)
	if err != nil {
		fmt.Fprintf(stderr, "vex: %v\n", err)
		return exitError
	}
	defer unlock()
	s, err := adb.Open(dev.adb, dev.serial, sys)
	if err != nil {
		fmt.Fprintf(stderr, "vex: %v\n", err)
		return exitError
	}
	defer func() {
		if err := s.Close(); err != nil {
			fmt.Fprintf(stderr, "vex: removing %s from the device failed: %v\n", s.Dir, err)
		}
	}()
	if code, ok := stop.stopped(); ok {
		return code
	}
	dir := ""
	if info, err := os.Stat(filepath.Join(project, modules.ProjectFile)); err == nil && !info.IsDir() {
		stage, err := os.MkdirTemp("", "vex-device-")
		if err != nil {
			fmt.Fprintf(stderr, "vex: %v\n", err)
			return exitError
		}
		defer os.RemoveAll(stage)
		if err := stageProject(project, stage); err != nil {
			fmt.Fprintf(stderr, "vex: %v\n", err)
			return exitError
		}
		if err := s.PushDir(stage, "project"); err != nil {
			fmt.Fprintf(stderr, "vex: %v\n", err)
			return exitError
		}
		dir = "project"
	}
	if err := s.Push(exe, "bin/test"); err != nil {
		fmt.Fprintf(stderr, "vex: %v\n", err)
		return exitError
	}
	if code, ok := stop.stopped(); ok {
		return code
	}
	fmt.Fprintf(stderr, "Running the tests on %s (%s)\n", dev.serial, sys)
	var env []string
	for _, kv := range os.Environ() {
		if k, _, _ := strings.Cut(kv, "="); strings.HasPrefix(k, "VEX_") {
			env = append(env, kv)
		}
	}
	res, err := s.Run(adb.Cmd{Exe: "bin/test", Dir: dir, Args: args, Env: env, Stdin: os.Stdin, Stdout: stdout, Stderr: stderr, Stop: stop})
	if err != nil {
		fmt.Fprintf(stderr, "vex: %v\n", err)
		return exitError
	}
	if msg := adb.Crash(res.Code); msg != "" {
		fmt.Fprintf(stderr, "vex: %s\n", msg)
	}
	return res.Code
}

// Copies the files of the project folder [src] into [dst], leaving out
// hidden files and folders and anything that isn't a plain file or
// folder, and failing when they add up to more than [deviceDataLimit].
func stageProject(src, dst string) error {
	var total int64
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		if rel == "." {
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		target := filepath.Join(dst, rel)
		switch {
		case d.IsDir():
			return os.MkdirAll(target, 0o755)
		case !d.Type().IsRegular():
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if total += int64(len(data)); total > deviceDataLimit {
			return fmt.Errorf("the project's files are more than %d MiB, too much to copy to the device for every run", deviceDataLimit>>20)
		}
		return os.WriteFile(target, data, 0o644)
	})
}
