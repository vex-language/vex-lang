package cc

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A segment of a test ELF file.
type testSegment struct {
	typ          uint32
	vaddr, paddr uint32
	data         []byte
	memsz        uint32
}

// Writes a 32-bit little-endian ARM ELF file with [segs] as its program
// headers and no sections, and returns its path.
func writeTestELF(t *testing.T, segs []testSegment) string {
	t.Helper()
	le := binary.LittleEndian
	head := make([]byte, 52+32*len(segs))
	copy(head, "\x7fELF\x01\x01\x01")
	le.PutUint16(head[16:], 2)  // ET_EXEC
	le.PutUint16(head[18:], 40) // EM_ARM
	le.PutUint32(head[20:], 1)
	le.PutUint32(head[24:], 0x10000101)
	le.PutUint32(head[28:], 52)
	le.PutUint16(head[40:], 52)
	le.PutUint16(head[42:], 32)
	le.PutUint16(head[44:], uint16(len(segs)))
	le.PutUint16(head[46:], 40)
	body := []byte{}
	for i, s := range segs {
		ph := head[52+32*i:]
		le.PutUint32(ph[0:], s.typ)
		le.PutUint32(ph[4:], uint32(len(head)+len(body)))
		le.PutUint32(ph[8:], s.vaddr)
		le.PutUint32(ph[12:], s.paddr)
		le.PutUint32(ph[16:], uint32(len(s.data)))
		le.PutUint32(ph[20:], max(s.memsz, uint32(len(s.data))))
		le.PutUint32(ph[24:], 5)
		le.PutUint32(ph[28:], 4)
		body = append(body, s.data...)
	}
	path := filepath.Join(t.TempDir(), "app.elf")
	if err := os.WriteFile(path, append(head, body...), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// Returns [n] bytes of a pattern starting at [seed].
func pattern(n int, seed byte) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = seed + byte(i*7)
	}
	return b
}

// Code at the start of flash followed by initialized data that runs from
// RAM but loads from flash, as the RP2040's linker script lays them out,
// gives the same UF2 file that Microsoft's uf2conv.py
// (`uf2conv.py -c -b 0x10000000 -f 0xe48bff56`) writes for the flat image.
func TestELFToUF2(t *testing.T) {
	pico, _ := ParseTarget("rp2040")
	path := writeTestELF(t, []testSegment{
		{typ: 1, vaddr: 0x10000000, paddr: 0x10000000, data: pattern(700, 3)},
		{typ: 1, vaddr: 0x20000000, paddr: 0x100002bc, data: pattern(100, 11)},
		{typ: 1, vaddr: 0x20000064, paddr: 0x20000064, memsz: 4096},
		{typ: 6, vaddr: 0x10000000, paddr: 0x10000000},
	})
	data, err := ELFToUF2(path, pico)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != 4*512 {
		t.Fatalf("got %d bytes, want 4 blocks", len(data))
	}
	sum := sha256.Sum256(data)
	const want = "b6750eeeb9b77385d28ab3f56640a2f27f0a8c7cf7d4aabe0377d568c0548a08"
	if got := hex.EncodeToString(sum[:]); got != want {
		t.Errorf("SHA-256 is %s, want %s", got, want)
	}
	blocks, err := ParseUF2(data)
	if err != nil {
		t.Fatal(err)
	}
	flat := append(pattern(700, 3), pattern(100, 11)...)
	for i, b := range blocks {
		if b.Addr != 0x10000000+uint32(256*i) || b.Family != 0xE48BFF56 || len(b.Data) != 256 {
			t.Errorf("block %d: address %#x, family %#x, %d bytes", i, b.Addr, b.Family, len(b.Data))
		}
		want := make([]byte, 256)
		copy(want, flat[min(256*i, len(flat)):])
		if string(b.Data) != string(want) {
			t.Errorf("block %d holds other bytes", i)
		}
	}
}

// Pages are 256-byte aligned, so a segment that starts inside a page
// shares it with the one before, and pages with nothing in them are left
// out.
func TestELFToUF2Gaps(t *testing.T) {
	pico, _ := ParseTarget("rp2040")
	path := writeTestELF(t, []testSegment{
		{typ: 1, vaddr: 0x10000000, paddr: 0x10000000, data: pattern(16, 1)},
		{typ: 1, vaddr: 0x10000080, paddr: 0x10000080, data: pattern(16, 2)},
		{typ: 1, vaddr: 0x10001010, paddr: 0x10001010, data: pattern(300, 3)},
	})
	data, err := ELFToUF2(path, pico)
	if err != nil {
		t.Fatal(err)
	}
	blocks, err := ParseUF2(data)
	if err != nil {
		t.Fatal(err)
	}
	var addrs []uint32
	for _, b := range blocks {
		addrs = append(addrs, b.Addr)
	}
	if len(addrs) != 3 || addrs[0] != 0x10000000 || addrs[1] != 0x10001000 || addrs[2] != 0x10001100 {
		t.Fatalf("pages at %#x", addrs)
	}
	if blocks[0].Data[0x80] != 2 || blocks[0].Data[0x20] != 0 || blocks[1].Data[0x10] != 3 || blocks[1].Data[0x0f] != 0 {
		t.Errorf("page contents wrong: % x", blocks[0].Data[:0x90])
	}
}

func TestELFToUF2Failures(t *testing.T) {
	pico, _ := ParseTarget("rp2040")
	qemu, _ := ParseTarget("mps2-an385")
	ram := writeTestELF(t, []testSegment{{typ: 1, vaddr: 0x20000000, paddr: 0x20000000, data: pattern(16, 1)}})
	empty := writeTestELF(t, []testSegment{{typ: 1, vaddr: 0x20000000, paddr: 0x20000000, memsz: 64}})
	text := filepath.Join(t.TempDir(), "app.txt")
	os.WriteFile(text, []byte("not a program"), 0o644)
	for _, c := range []struct {
		path string
		t    Target
		want string
	}{
		{ram, pico, "outside the flash of rp2040"},
		{empty, pico, "nothing to load"},
		{ram, qemu, "mps2-an385 has no UF2 boot loader"},
		{text, pico, "isn't an ELF program"},
	} {
		_, err := ELFToUF2(c.path, c.t)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s for %s: got %v, want %q", c.path, c.t, err, c.want)
		}
	}
	if !pico.HasUF2() || qemu.HasUF2() || pico.UF2Family() != 0xE48BFF56 {
		t.Error("HasUF2 or UF2Family is wrong")
	}
}

func TestParseUF2Failures(t *testing.T) {
	good := EncodeUF2(map[uint32][]byte{0x10000000: pattern(256, 1), 0x10000100: pattern(256, 2)}, 0xE48BFF56)
	if _, err := ParseUF2(good); err != nil {
		t.Fatal(err)
	}
	short := good[:700]
	badMark := append([]byte(nil), good...)
	badMark[511] ^= 1
	swapped := append(append([]byte(nil), good[512:]...), good[:512]...)
	for name, data := range map[string][]byte{"short": short, "mark": badMark, "order": swapped, "empty": nil} {
		if _, err := ParseUF2(data); err == nil || !strings.Contains(err.Error(), "not a UF2 file") {
			t.Errorf("%s: got %v", name, err)
		}
	}
}
