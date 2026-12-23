package tests

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vex-language/vex-lang/compiler/cc"
)

// Returns the QEMU that runs microcontroller programs: $VEX_QEMU, else
// qemu-system-arm on the path, or "" when there is none.
func qemuARM() string {
	if q := os.Getenv("VEX_QEMU"); q != "" {
		return q
	}
	path, _ := exec.LookPath("qemu-system-arm")
	return path
}

// Skips the test when microcontroller builds can't be made here, or fails
// it when $VEX_MCU_REQUIRED is set.
func skipMCU(t *testing.T, err error) {
	t.Helper()
	if os.Getenv("VEX_MCU_REQUIRED") != "" {
		t.Fatal(err)
	}
	t.Skip(err)
}

// Builds each tests/mcu/NAME.vx for the board QEMU emulates and runs it
// there, comparing what it prints with NAME.out, and with NAME.err for
// standard error, in which case it must exit with 1.
func TestMicrocontroller(t *testing.T) {
	if _, err := cc.Command(); err != nil {
		skipMCU(t, err)
	}
	qemu := qemuARM()
	if qemu == "" {
		skipMCU(t, errors.New("qemu-system-arm isn't installed"))
	}
	board, _ := cc.ParseTarget("mps2-an385")
	paths, _ := filepath.Glob("mcu/*.vx")
	if len(paths) == 0 {
		t.Fatal("no programs found")
	}
	for _, path := range paths {
		name := strings.TrimSuffix(filepath.Base(path), ".vx")
		base := strings.TrimSuffix(path, ".vx")
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			src, opts, err := compileFor(path, board)
			if err != nil {
				t.Fatalf("compile errors:\n%v", err)
			}
			exe := filepath.Join(t.TempDir(), name+".elf")
			if err := cc.CompileWith(src, exe, opts); err != nil {
				if strings.Contains(err.Error(), "compiler-rt's builtins") || strings.Contains(err.Error(), "needs clang") || strings.Contains(err.Error(), "lld") {
					skipMCU(t, err)
				}
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			// -icount runs the processor at a fixed speed in virtual time,
			// so sleeps and timers don't depend on the host.
			cmd := exec.CommandContext(ctx, qemu, "-M", "mps2-an385", "-nographic", "-monitor", "none", "-serial", "none",
				"-semihosting-config", "enable=on,target=native", "-icount", "shift=3,sleep=off", "-kernel", exe)
			var stdout, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			err = cmd.Run()
			wantErr, hasErr := os.ReadFile(base + ".err")
			var exit *exec.ExitError
			switch {
			case hasErr == nil && (!errors.As(err, &exit) || exit.ExitCode() != 1):
				t.Errorf("exit: got %v, want 1", err)
			case hasErr != nil && err != nil:
				t.Errorf("%v\n%s", err, stderr.String())
			}
			want, _ := os.ReadFile(base + ".out")
			if !bytes.Equal(stdout.Bytes(), want) {
				reportDiff(t, fmt.Sprintf("output differs from %s.out", name), stdout.Bytes(), want, nil)
			}
			if hasErr == nil && !bytes.Equal(stderr.Bytes(), wantErr) {
				reportDiff(t, fmt.Sprintf("standard error differs from %s.err", name), stderr.Bytes(), wantErr, nil)
			}
		})
	}
}

// Builds the examples in examples/mcu for the RP2040, which no emulator
// here runs.
func TestMicrocontrollerExamples(t *testing.T) {
	if _, err := cc.Command(); err != nil {
		skipMCU(t, err)
	}
	board, _ := cc.ParseTarget("rp2040")
	paths, _ := filepath.Glob("../examples/mcu/*.vx")
	for _, path := range paths {
		src, opts, err := compileFor(path, board)
		if err != nil {
			t.Fatalf("%s: compile errors:\n%v", path, err)
		}
		exe := filepath.Join(t.TempDir(), "app.elf")
		if err := cc.CompileWith(src, exe, opts); err != nil {
			if strings.Contains(err.Error(), "compiler-rt's builtins") || strings.Contains(err.Error(), "needs clang") || strings.Contains(err.Error(), "lld") {
				skipMCU(t, err)
			}
			t.Fatalf("%s: %v", path, err)
		}
		if flash, ram, err := cc.ImageSize(exe); err != nil || flash > 64<<10 || ram > 128<<10 {
			t.Errorf("%s: %d bytes of flash, %d of RAM, %v", path, flash, ram, err)
		}
	}
}
