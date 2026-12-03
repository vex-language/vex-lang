package cc

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func TestMicrocontrollerTargets(t *testing.T) {
	pico, err := ParseTarget("rp2040")
	if err != nil || pico != (Target{OS: "none", Arch: "armv6m", Board: "rp2040"}) {
		t.Fatalf("ParseTarget(rp2040) = %v, %v", pico, err)
	}
	if !pico.Freestanding() || Host().Freestanding() {
		t.Error("Freestanding() is wrong")
	}
	if got := pico.triple(); got != "thumbv6m-none-eabi" {
		t.Errorf("triple() = %q", got)
	}
	if got := pico.SysrootVar(); got != "VEX_SYSROOT_ARMV6M" {
		t.Errorf("SysrootVar() = %q", got)
	}
	if got := pico.Executable("blink"); got != "blink.elf" {
		t.Errorf("Executable(blink) = %q", got)
	}
	if got := pico.Executable("blink.elf"); got != "blink.elf" {
		t.Errorf("Executable(blink.elf) = %q", got)
	}
	for _, target := range Targets {
		if target.Freestanding() {
			if _, ok := boards[target.Board]; !ok {
				t.Errorf("%s has no board", target)
			}
		}
	}
}

func TestParseSize(t *testing.T) {
	for in, want := range map[string]int{"64k": 64 << 10, "128K": 128 << 10, "1m": 1 << 20, "40000": 40000, "10001": 10008} {
		if got, err := ParseSize(in); err != nil || got != want {
			t.Errorf("ParseSize(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"", "k", "-4k", "64kb", "4k", "1000m"} {
		if _, err := ParseSize(in); err == nil {
			t.Errorf("ParseSize(%q) succeeded", in)
		}
	}
}

func TestMicrocontrollerFailures(t *testing.T) {
	pico, _ := ParseTarget("rp2040")
	b := boards["rp2040"]
	for output, want := range map[string]string{
		"ld.lld: error: undefined symbol: pthread_create\n>>> referenced by main.c":         "rp2040 has no operating system, so the program can't use isolates, which need threads",
		"ld.lld: error: undefined symbol: fopen\nld.lld: error: undefined symbol: getline":  "can't use files or reading standard input; await rp2040.Uart(number: 0).readLine()",
		"ld.lld: error: undefined symbol: vx_board_temperature":                             "rp2040.temperature() for the temperature sensor",
		"ld.lld: error: undefined symbol: sigaction\n>>> referenced by main.c":              "rp2040 has no operating system, so the program can't use signals",
		"ld.lld: error: undefined symbol: sensor_read":                                      "a C function named by an extern isn't defined",
		"ld.lld: error: section '.bss' will not fit in region 'RAM': overflowed by 4 bytes": "choose a smaller heap with --heap",
		"ld.lld: error: section '.text' will not fit in region 'FLASH': overflowed by 4":    "doesn't fit in the flash of the RP2040",
	} {
		if got := mcuFailure(pico, b, DefaultHeap, output); !strings.Contains(got, want) {
			t.Errorf("for %q: got %q, want %q", output, got, want)
		}
	}
	qemu, _ := ParseTarget("mps2-an385")
	if got := mcuFailure(qemu, boards["mps2-an385"], DefaultHeap, "ld.lld: error: undefined symbol: vx_board_temperature"); !strings.Contains(got, "has no temperature sensor that vex can read") {
		t.Errorf("mps2 temperature: got %q", got)
	}
	if got := mcuFailure(pico, b, DefaultHeap, "main.c:3: error: expected ';'"); got != "" {
		t.Errorf("a C error: got %q", got)
	}
	if _, err := Find(); err == nil {
		if err := CompileWith("", filepath.Join(t.TempDir(), "app.elf"), Options{Target: pico, Opt: "0"}); err == nil || !strings.Contains(err.Error(), "needs --opt 1 or more") {
			t.Errorf("--opt 0: %v", err)
		}
	}
}

// The boot ROM runs boot2 only when its last 4 bytes hold the CRC-32 of
// the first 252.
func TestBoot2Checksum(t *testing.T) {
	text, err := os.ReadFile("mcu/boot2.c")
	if err != nil {
		t.Fatal(err)
	}
	var data []byte
	for _, m := range regexp.MustCompile(`0x([0-9a-f]{2}),`).FindAllSubmatch(text, -1) {
		b, _ := strconv.ParseUint(string(m[1]), 16, 8)
		data = append(data, byte(b))
	}
	if len(data) != 256 {
		t.Fatalf("boot2 has %d bytes, want 256", len(data))
	}
	crc := uint32(0xffffffff)
	for _, b := range data[:252] {
		crc ^= uint32(b) << 24
		for range 8 {
			if crc&0x80000000 != 0 {
				crc = crc<<1 ^ 0x04c11db7
			} else {
				crc <<= 1
			}
		}
	}
	got := uint32(data[252]) | uint32(data[253])<<8 | uint32(data[254])<<16 | uint32(data[255])<<24
	if got != crc {
		t.Errorf("CRC is %#08x, want %#08x", got, crc)
	}
}

// Programs that import vex:mmio or vex:rp2040 build only for a
// microcontroller, and vex:rp2040 only for the RP2040.
func TestMicrocontrollerModules(t *testing.T) {
	if _, err := Find(); err != nil {
		t.Skip(err)
	}
	out := t.TempDir() + "/app"
	err := CompileWith("int main(void) { return 0; }", out, Options{MCUModules: []string{"mmio", "rp2040"}})
	if err == nil || !strings.Contains(err.Error(), "vex:mmio and vex:rp2040 can only be used on a microcontroller") {
		t.Errorf("a hosted build: %v", err)
	}
	board, _ := ParseTarget("mps2-an385")
	err = CompileWith("int main(void) { return 0; }", out, Options{Target: board, MCUModules: []string{"mmio", "rp2040"}})
	if err == nil || !strings.Contains(err.Error(), "vex:rp2040 drives the RP2040's own registers") {
		t.Errorf("an MPS2 build: %v", err)
	}
}
