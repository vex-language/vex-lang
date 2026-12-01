package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/vex-language/vex-lang/compiler/cc"
)

// What an RP2040's boot loader drive says about itself.
const picoInfo = "UF2 Bootloader v3.0\r\nModel: Raspberry Pi RP2\r\nBoard-ID: RPI-RP2\r\n"

// Makes the folder [dir] look like a boot loader drive whose INFO_UF2.TXT
// holds [info].
func fakeDrive(t *testing.T, dir, info string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "INFO_UF2.TXT"), []byte(info), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestBootDriveDetection(t *testing.T) {
	root := t.TempDir()
	fakeDrive(t, filepath.Join(root, "Volumes", "RPI-RP2"), picoInfo)
	fakeDrive(t, filepath.Join(root, "Volumes", "OTHER"), "UF2 Bootloader v1.0\nModel: Raspberry Pi RP2350\nBoard-ID: RP2350\n")
	os.MkdirAll(filepath.Join(root, "Volumes", "Macintosh HD"), 0o755)
	fakeDrive(t, filepath.Join(root, "media", "pat", "RPI-RP2"), picoInfo)
	fakeDrive(t, filepath.Join(root, "run", "media", "sam", "RPI-RP2"), picoInfo)
	fakeDrive(t, filepath.Join(root, "media", "RPI-RP2"), picoInfo)

	pico := bootDrives["rp2040"]
	got := findBootDrives(bootDriveCandidates(root, "darwin"), pico)
	if len(got) != 1 || got[0] != filepath.Join(root, "Volumes", "RPI-RP2") {
		t.Errorf("macOS: got %q", got)
	}
	got = findBootDrives(bootDriveCandidates(root, "linux"), pico)
	want := []string{filepath.Join(root, "media", "RPI-RP2"), filepath.Join(root, "media", "pat", "RPI-RP2"), filepath.Join(root, "run", "media", "sam", "RPI-RP2")}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("Linux: got %q, want %q", got, want)
	}
	if drives := bootDriveCandidates("", "windows"); len(drives) != 24 || drives[0] != `C:\` || drives[23] != `Z:\` {
		t.Errorf("Windows: got %q", drives)
	}
}

// Writes a UF2 file for the RP2040 into the folder [dir] and returns its
// path.
func writeTestUF2(t *testing.T, dir string, family uint32) string {
	t.Helper()
	page := make([]byte, 256)
	for i := range page {
		page[i] = byte(i)
	}
	path := filepath.Join(dir, "app.uf2")
	if err := os.WriteFile(path, cc.EncodeUF2(map[uint32][]byte{0x10000000: page, 0x10000100: page}, family), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// Acts as the board in BOOTSEL mode at [drive]: once a file of [size]
// bytes is there, the drive goes away.
func fakePico(t *testing.T, drive string, size int64) <-chan string {
	t.Helper()
	done := make(chan string, 1)
	go func() {
		for range 500 {
			entries, _ := os.ReadDir(drive)
			for _, e := range entries {
				if info, err := e.Info(); err == nil && strings.HasSuffix(e.Name(), ".uf2") && info.Size() == size {
					// The drive's info file first: Windows can't remove the
					// copied file while vex still has it open.
					os.Remove(filepath.Join(drive, "INFO_UF2.TXT"))
					os.RemoveAll(drive)
					done <- e.Name()
					return
				}
			}
			time.Sleep(10 * time.Millisecond)
		}
		done <- ""
	}()
	return done
}

func TestFlash(t *testing.T) {
	restartTimeout, restartPoll = 5*time.Second, 10*time.Millisecond
	defer func() { restartTimeout, restartPoll = 15*time.Second, 100*time.Millisecond }()
	dir := t.TempDir()
	uf2 := writeTestUF2(t, dir, 0xE48BFF56)
	root := t.TempDir()
	driveRoot = root
	defer func() { driveRoot = "" }()

	// No drive.
	code, _, stderr := runCLI("flash", uf2)
	if code != exitError || !strings.Contains(stderr, "no rp2040 in BOOTSEL mode was found") || !strings.Contains(stderr, "Hold the board's BOOTSEL button while plugging it in") {
		t.Errorf("no drive: code %d, %s", code, stderr)
	}

	// The drive found by itself, on systems whose drives vex looks for in
	// folders.
	var drive string
	switch runtime.GOOS {
	case "darwin":
		drive = filepath.Join(root, "Volumes", "RPI-RP2")
	case "linux":
		drive = filepath.Join(root, "media", "pat", "RPI-RP2")
	}
	if drive != "" {
		fakeDrive(t, drive, picoInfo)
		board := fakePico(t, drive, 1024)
		code, _, stderr = runCLI("flash", uf2)
		if code != exitOK || !strings.Contains(stderr, "Flashed app.uf2 to the rp2040 at "+drive) {
			t.Errorf("found drive: code %d, %s", code, stderr)
		}
		if name := <-board; name != "app.uf2" {
			t.Errorf("the board got %q", name)
		}
	}

	// A drive named with --drive.
	named := filepath.Join(t.TempDir(), "PICO")
	fakeDrive(t, named, picoInfo)
	board := fakePico(t, named, 1024)
	code, _, stderr = runCLI("flash", "--drive", named, uf2)
	if code != exitOK || !strings.Contains(stderr, "Flashed app.uf2") {
		t.Errorf("--drive: code %d, %s", code, stderr)
	}
	<-board

	// A board that takes the file but doesn't restart.
	restartTimeout = 100 * time.Millisecond
	stuck := filepath.Join(t.TempDir(), "STUCK")
	fakeDrive(t, stuck, picoInfo)
	code, _, stderr = runCLI("flash", "--drive", stuck, uf2)
	if code != exitError || !strings.Contains(stderr, "didn't restart") {
		t.Errorf("stuck: code %d, %s", code, stderr)
	}
	if _, err := os.Stat(filepath.Join(stuck, "app.uf2")); err != nil {
		t.Errorf("stuck: the file wasn't copied: %v", err)
	}

	for _, c := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"flash", "--drive", dir, uf2}, exitError, "isn't the drive of rp2040 in BOOTSEL mode"},
		{[]string{"flash", "--drive", named, writeTestUF2(t, t.TempDir(), 0xE48BFF59)}, exitError, "for another chip (family 0xe48bff59)"},
		{[]string{"flash", "--drive", named, filepath.Join(dir, "missing.uf2")}, exitError, "missing.uf2"},
		{[]string{"flash", "--target", "mps2-an385", uf2}, exitUsage, "mps2-an385 has no UF2 boot loader"},
		{[]string{"flash", "--target", "linux-x64", uf2}, exitUsage, "linux-x64 has no UF2 boot loader"},
		{[]string{"flash", "a.vx", "b.vx"}, exitUsage, "Usage: vex flash"},
	} {
		code, _, stderr := runCLI(c.args...)
		if code != c.code || !strings.Contains(stderr, c.want) {
			t.Errorf("%q: code %d, %s", c.args, code, stderr)
		}
	}
}

func TestUF2Name(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "blink.vx")
	os.WriteFile(file, nil, 0o644)
	project := filepath.Join(dir, "weather")
	os.Mkdir(project, 0o755)
	if got := uf2Name(file); got != "blink.uf2" {
		t.Errorf("file: %s", got)
	}
	if got := uf2Name(project); got != "weather.uf2" {
		t.Errorf("folder: %s", got)
	}
}

// Builds a program as a UF2 file with -o, when microcontroller builds can
// be made here.
func TestBuildUF2(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "app.vx")
	os.WriteFile(src, []byte("fn main() {\n    println(\"hi\")\n}\n"), 0o644)
	code, _, stderr := runCLI("build", "--target", "mps2-an385", "-o", filepath.Join(dir, "app.uf2"), src)
	if code != exitUsage || !strings.Contains(stderr, "mps2-an385 has no UF2 boot loader; write an ELF file instead") {
		t.Errorf("mps2-an385: code %d, %s", code, stderr)
	}
	if _, err := cc.Command(); err != nil {
		t.Skip(err)
	}
	out := filepath.Join(dir, "app.uf2")
	code, stdout, stderr := runCLI("build", "--target", "rp2040", "-o", out, src)
	if code != exitOK {
		if strings.Contains(stderr, "compiler-rt's builtins") || strings.Contains(stderr, "needs clang") || strings.Contains(stderr, "lld") {
			t.Skip(stderr)
		}
		t.Fatalf("code %d, %s", code, stderr)
	}
	if !strings.Contains(stdout, "Built "+out+" for rp2040: ") {
		t.Errorf("output: %s", stdout)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	pico, _ := cc.ParseTarget("rp2040")
	if err := checkUF2(data, pico); err != nil {
		t.Error(err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 2 {
		t.Errorf("the build left %d files, want app.vx and app.uf2", len(entries))
	}

	// vex flash builds the program itself.
	drive := filepath.Join(t.TempDir(), "RPI-RP2")
	fakeDrive(t, drive, picoInfo)
	board := fakePico(t, drive, int64(len(data)))
	code, stdout, stderr = runCLI("flash", "--drive", drive, src)
	if code != exitOK || !strings.Contains(stdout, "for rp2040: ") || !strings.Contains(stderr, "Flashed app.uf2 to the rp2040") {
		t.Errorf("flash: code %d, %s%s", code, stdout, stderr)
	}
	if name := <-board; name != "app.uf2" {
		t.Errorf("the board got %q", name)
	}
}

func TestFlashHelp(t *testing.T) {
	code, stdout, _ := runCLI("help", "flash")
	for _, w := range []string{"BOOTSEL", "RPI-RP2", "--monitor", "--drive"} {
		if code != exitOK || !strings.Contains(stdout, w) {
			t.Errorf("help flash lacks %q:\n%s", w, stdout)
		}
	}
}
