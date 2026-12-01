package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"
)

func TestChoosePort(t *testing.T) {
	if p, err := choosePort("/dev/ttyUSB3", []string{"/dev/ttyUSB0", "/dev/ttyUSB1"}); err != nil || p != "/dev/ttyUSB3" {
		t.Errorf("named: %s, %v", p, err)
	}
	if p, err := choosePort("", []string{"/dev/ttyUSB0"}); err != nil || p != "/dev/ttyUSB0" {
		t.Errorf("only one: %s, %v", p, err)
	}
	if _, err := choosePort("", nil); err == nil || !strings.Contains(err.Error(), "no USB serial port was found") || !strings.Contains(err.Error(), "--port") {
		t.Errorf("none: %v", err)
	}
	if _, err := choosePort("", []string{"COM3", "COM4"}); err == nil || !strings.Contains(err.Error(), "several serial ports were found (COM3, COM4); choose one with --port") {
		t.Errorf("several: %v", err)
	}
}

func TestFindSerialPorts(t *testing.T) {
	root := t.TempDir()
	dev := filepath.Join(root, "dev")
	os.Mkdir(dev, 0o755)
	for _, name := range []string{
		"cu.usbserial-0001", "tty.usbserial-0001", "cu.usbmodem14201", "cu.Bluetooth-Incoming-Port", "cu.SLAB_USBtoUART",
		"ttyUSB0", "ttyACM1", "ttyS0", "tty1",
	} {
		os.WriteFile(filepath.Join(dev, name), nil, 0o644)
	}
	got := findSerialPorts(root, "darwin")
	want := []string{filepath.Join(dev, "cu.SLAB_USBtoUART"), filepath.Join(dev, "cu.usbmodem14201"), filepath.Join(dev, "cu.usbserial-0001")}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("macOS: got %q, want %q", got, want)
	}
	got = findSerialPorts(root, "linux")
	want = []string{filepath.Join(dev, "ttyACM1"), filepath.Join(dev, "ttyUSB0")}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("Linux: got %q, want %q", got, want)
	}
}

func TestComPorts(t *testing.T) {
	var buf []uint16
	for _, name := range []string{"COM10", "C:", "COM3", "GLOBALROOT", "COM1", "COMX", "PhysicalDrive0"} {
		buf = append(append(buf, utf16.Encode([]rune(name))...), 0)
	}
	buf = append(buf, 0)
	got := comPorts(splitMultiString(buf))
	if strings.Join(got, " ") != "COM1 COM3 COM10" {
		t.Errorf("got %q", got)
	}
}

func TestMonitorUsage(t *testing.T) {
	for _, c := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"monitor", "a", "b"}, exitUsage, "Usage: vex monitor"},
		{[]string{"monitor", "--port", "a", "b"}, exitUsage, "Usage: vex monitor"},
		{[]string{"monitor", "--baud", "0", "x"}, exitUsage, "0 isn't a speed"},
		{[]string{"monitor", filepath.Join(t.TempDir(), "missing")}, exitError, "can't open"},
	} {
		code, _, stderr := runCLI(c.args...)
		if code != c.code || !strings.Contains(stderr, c.want) {
			t.Errorf("%q: code %d, %s", c.args, code, stderr)
		}
	}
}

func TestMonitorHelp(t *testing.T) {
	code, stdout, _ := runCLI("help", "monitor")
	for _, w := range []string{"115200", "Ctrl-]", "--port", "GP0"} {
		if code != exitOK || !strings.Contains(stdout, w) {
			t.Errorf("help monitor lacks %q:\n%s", w, stdout)
		}
	}
}
