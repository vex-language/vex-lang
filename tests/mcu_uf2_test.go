package tests

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vex-language/vex-lang/compiler/cc"
)

// Builds examples/mcu/blink.vx for the RP2040 and checks its UF2 file:
// one 256-byte block per page from the start of flash, boot2 first with
// the CRC the boot ROM checks, and the same bytes as the ELF's flat image
// when llvm-objcopy can make one.
func TestMicrocontrollerUF2(t *testing.T) {
	if _, err := cc.Command(); err != nil {
		skipMCU(t, err)
	}
	pico, _ := cc.ParseTarget("rp2040")
	src, opts, err := compileFor("../examples/mcu/blink.vx", pico)
	if err != nil {
		t.Fatalf("compile errors:\n%v", err)
	}
	dir := t.TempDir()
	exe := filepath.Join(dir, "blink.elf")
	if err := cc.CompileWith(src, exe, opts); err != nil {
		if strings.Contains(err.Error(), "compiler-rt's builtins") || strings.Contains(err.Error(), "needs clang") || strings.Contains(err.Error(), "lld") {
			skipMCU(t, err)
		}
		t.Fatal(err)
	}
	data, err := cc.ELFToUF2(exe, pico)
	if err != nil {
		t.Fatal(err)
	}
	blocks, err := cc.ParseUF2(data)
	if err != nil {
		t.Fatal(err)
	}
	var flat []byte
	for i, b := range blocks {
		if b.Addr != 0x10000000+uint32(256*i) || b.Family != 0xE48BFF56 || len(b.Data) != 256 {
			t.Fatalf("block %d: address %#x, family %#x, %d bytes", i, b.Addr, b.Family, len(b.Data))
		}
		flat = append(flat, b.Data...)
	}
	boot2 := blocks[0].Data
	crc := uint32(0xffffffff)
	for _, c := range boot2[:252] {
		crc ^= uint32(c) << 24
		for range 8 {
			if crc&0x80000000 != 0 {
				crc = crc<<1 ^ 0x04c11db7
			} else {
				crc <<= 1
			}
		}
	}
	if got := uint32(boot2[252]) | uint32(boot2[253])<<8 | uint32(boot2[254])<<16 | uint32(boot2[255])<<24; got != crc {
		t.Errorf("boot2's CRC is %#08x, want %#08x", got, crc)
	}

	objcopy := ""
	for _, name := range []string{"llvm-objcopy", "/opt/homebrew/opt/llvm/bin/llvm-objcopy", "/usr/local/opt/llvm/bin/llvm-objcopy"} {
		if path, err := exec.LookPath(name); err == nil {
			objcopy = path
			break
		}
	}
	if objcopy == "" {
		t.Log("llvm-objcopy isn't installed; not comparing with the flat image")
		return
	}
	bin := filepath.Join(dir, "blink.bin")
	if out, err := exec.Command(objcopy, "-O", "binary", exe, bin).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	want, err := os.ReadFile(bin)
	if err != nil {
		t.Fatal(err)
	}
	if len(flat) < len(want) || !bytes.Equal(flat[:len(want)], want) || len(flat)-len(want) >= 256 || len(bytes.TrimRight(flat[len(want):], "\x00")) != 0 {
		t.Errorf("the UF2 file's %d bytes differ from the flat image's %d", len(flat), len(want))
	}
}
