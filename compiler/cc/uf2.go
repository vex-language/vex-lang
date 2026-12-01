package cc

import (
	"debug/elf"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"slices"
)

// The bytes of program each UF2 block carries, as the RP2040's boot ROM
// requires.
const uf2Payload = 256

// The words that mark a UF2 block, and its flag saying the block names a
// family of chips.
const (
	uf2Magic0     = 0x0A324655
	uf2Magic1     = 0x9E5D5157
	uf2MagicEnd   = 0x0AB16F30
	uf2FamilyFlag = 0x00002000
)

// How a board's boot loader takes UF2 files.
type uf2Board struct {
	// The family ID the boot loader accepts.
	family uint32

	// Where flash starts and how many bytes it has.
	flash, size uint32
}

var uf2Boards = map[string]uf2Board{
	"rp2040": {family: 0xE48BFF56, flash: 0x10000000, size: 16 << 20},
}

// Reports whether programs for [t] can be written as UF2 files.
func (t Target) HasUF2() bool {
	_, ok := uf2Boards[t.Board]
	return ok
}

// Returns the UF2 family ID of [t], or 0 when it has none.
func (t Target) UF2Family() uint32 { return uf2Boards[t.Board].family }

// Writes the ELF program [elfPath] built for [t] to [out] as a UF2 file,
// the format of the boot loader's USB drive.
func WriteUF2(elfPath, out string, t Target) error {
	data, err := ELFToUF2(elfPath, t)
	if err != nil {
		return err
	}
	return os.WriteFile(out, data, 0o644)
}

// Returns the ELF program [path] built for [t] as a UF2 file: each
// loadable segment at its load address, in 256-byte pages of flash, with
// the gaps inside a page filled with zeros.
func ELFToUF2(path string, t Target) ([]byte, error) {
	b, ok := uf2Boards[t.Board]
	if !ok {
		return nil, fmt.Errorf("%s has no UF2 boot loader; write an ELF file instead", t)
	}
	f, err := elf.Open(path)
	if err != nil {
		return nil, fmt.Errorf("%s isn't an ELF program: %v", path, err)
	}
	defer f.Close()
	if f.Class != elf.ELFCLASS32 || f.Machine != elf.EM_ARM {
		return nil, fmt.Errorf("%s isn't a program for %s", path, t)
	}
	pages := map[uint32][]byte{}
	for _, p := range f.Progs {
		if p.Type != elf.PT_LOAD || p.Filesz == 0 {
			continue
		}
		start, end := p.Paddr, p.Paddr+p.Filesz
		if start < uint64(b.flash) || end > uint64(b.flash)+uint64(b.size) {
			return nil, fmt.Errorf("%s has a segment at %#x to %#x, outside the flash of %s", path, start, end, t)
		}
		data := make([]byte, p.Filesz)
		if _, err := p.ReadAt(data, 0); err != nil {
			return nil, fmt.Errorf("reading %s: %v", path, err)
		}
		for i, c := range data {
			addr := uint32(start) + uint32(i)
			base := addr &^ (uf2Payload - 1)
			page := pages[base]
			if page == nil {
				page = make([]byte, uf2Payload)
				pages[base] = page
			}
			page[addr-base] = c
		}
	}
	if len(pages) == 0 {
		return nil, fmt.Errorf("%s has nothing to load into flash", path)
	}
	return EncodeUF2(pages, b.family), nil
}

// Returns the UF2 file that writes [pages], 256-byte pages keyed by their
// flash address, for the chip family [family].
func EncodeUF2(pages map[uint32][]byte, family uint32) []byte {
	addrs := make([]uint32, 0, len(pages))
	for a := range pages {
		addrs = append(addrs, a)
	}
	slices.Sort(addrs)
	out := make([]byte, 512*len(addrs))
	for i, a := range addrs {
		block := out[512*i : 512*(i+1)]
		le := binary.LittleEndian
		le.PutUint32(block[0:], uf2Magic0)
		le.PutUint32(block[4:], uf2Magic1)
		le.PutUint32(block[8:], uf2FamilyFlag)
		le.PutUint32(block[12:], a)
		le.PutUint32(block[16:], uf2Payload)
		le.PutUint32(block[20:], uint32(i))
		le.PutUint32(block[24:], uint32(len(addrs)))
		le.PutUint32(block[28:], family)
		copy(block[32:32+uf2Payload], pages[a])
		le.PutUint32(block[508:], uf2MagicEnd)
	}
	return out
}

// A block of a UF2 file.
type UF2Block struct {
	// The flash address the block's data goes to.
	Addr uint32

	// The chip family the block is for, or 0 when it names none.
	Family uint32

	Data []byte
}

// Returns the blocks of the UF2 file [data], or an error when it isn't
// one: every block must have its marks, and their numbers must run from 0
// to the count each of them gives.
func ParseUF2(data []byte) ([]UF2Block, error) {
	if len(data) == 0 || len(data)%512 != 0 {
		return nil, errors.New("not a UF2 file: its size isn't a multiple of 512 bytes")
	}
	le := binary.LittleEndian
	n := len(data) / 512
	blocks := make([]UF2Block, n)
	for i := range n {
		b := data[512*i : 512*(i+1)]
		if le.Uint32(b[0:]) != uf2Magic0 || le.Uint32(b[4:]) != uf2Magic1 || le.Uint32(b[508:]) != uf2MagicEnd {
			return nil, fmt.Errorf("not a UF2 file: block %d has no UF2 marks", i)
		}
		size := le.Uint32(b[16:])
		if size > 476 {
			return nil, fmt.Errorf("not a UF2 file: block %d holds %d bytes", i, size)
		}
		if no, count := le.Uint32(b[20:]), le.Uint32(b[24:]); no != uint32(i) || count != uint32(n) {
			return nil, fmt.Errorf("not a UF2 file: block %d is numbered %d of %d", i, no, count)
		}
		blk := UF2Block{Addr: le.Uint32(b[12:]), Data: b[32 : 32+size]}
		if le.Uint32(b[8:])&uf2FamilyFlag != 0 {
			blk.Family = le.Uint32(b[28:])
		}
		blocks[i] = blk
	}
	return blocks, nil
}
