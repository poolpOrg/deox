// Package espimage writes and reads the app image that an ESP32's
// second-stage bootloader loads from flash (docs/microcontrollers.md,
// step 4): what esptool's elf2image writes from a firmware ELF, byte
// for byte, with its defaults.
//
// The format and every figure here are esptool 5.7.0's (bin_image.py:
// ImageSegment, BaseFirmwareImage, ESP32FirmwareImage and ELFFile;
// cmds.py: elf2image; loader.py: ESPLoader; targets/esp32c3.py:
// ESP32C3ROM). An image is
//
//   - an 8-byte header: the magic 0xE9, the number of segments, the
//     flash mode, the flash size and frequency, and the entry address;
//   - a 16-byte extended header: the WP pin (0xEE, unused), three bytes
//     of SPI drive strengths, the chip's id, the minimum chip revision
//     in its legacy and full forms, the maximum, four bytes of padding,
//     and whether a SHA-256 follows the image;
//   - the segments, each its load address, its length and its data, a
//     multiple of 4 bytes. A segment the cache maps from flash must
//     have its data at a file offset equal to its address modulo the
//     64 KB MMU page; what lies between is filled with pieces of the
//     RAM segments, or with zeros under address 0;
//   - zeros up to the last byte of a 16-byte block, which holds the XOR
//     of every segment's data, seeded with 0xEF;
//   - the SHA-256 of all of it.
package espimage

import (
	"bytes"
	"crypto/sha256"
	"debug/elf"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"strings"
)

const (
	magic         = 0xE9
	checksumSeed  = 0xEF
	headerLen     = 8 + 16
	segHeaderLen  = 8
	mmuPage       = 64 << 10
	wpPinDisabled = 0xEE
	// The app descriptor's section, and where in the image the ELF's
	// SHA-256 goes when it is in flash: its app_elf_sha256 field, 0x90
	// into the descriptor at the image's offset 0x20.
	appDescSection = ".flash.appdesc"
	elfSHAOffset   = 0xB0
)

// Chip is what the image needs of a chip, from esptool's target.
type Chip struct {
	Name string
	ID   uint16 // IMAGE_CHIP_ID
	// The cache's windows onto flash, end excluded.
	IROM, DROM [2]uint32
	// esptool's MEMORY_MAP: two sections merge into one segment only
	// where they start in the same areas.
	Memory []Area
}

// Area is a named range of a chip's addresses, end excluded.
type Area struct {
	Lo, Hi uint32
	Name   string
}

// ESP32C3 is the ESP32-C3 as esptool 5.7.0's ESP32C3ROM has it.
var ESP32C3 = Chip{
	Name: "esp32c3",
	ID:   5,
	IROM: [2]uint32{0x4200_0000, 0x4280_0000},
	DROM: [2]uint32{0x3C00_0000, 0x3C80_0000},
	Memory: []Area{
		{0x0000_0000, 0x0001_0000, "PADDING"},
		{0x3C00_0000, 0x3C80_0000, "DROM"},
		{0x3FC8_0000, 0x3FCE_0000, "DRAM"},
		{0x3FC8_8000, 0x3FD0_0000, "BYTE_ACCESSIBLE"},
		{0x3FF0_0000, 0x3FF2_0000, "DROM_MASK"},
		{0x4000_0000, 0x4006_0000, "IROM_MASK"},
		{0x4200_0000, 0x4280_0000, "IROM"},
		{0x4037_C000, 0x403E_0000, "IRAM"},
		{0x5000_0000, 0x5000_2000, "RTC_IRAM"},
		{0x5000_0000, 0x5000_2000, "RTC_DRAM"},
		{0x600F_E000, 0x6010_0000, "MEM_INTERNAL2"},
	},
}

var chips = map[string]Chip{"esp32c3": ESP32C3}

// Lookup returns the chip of that name, as internal/board names it.
func Lookup(name string) (Chip, bool) {
	c, ok := chips[name]
	return c, ok
}

func (c Chip) isFlash(addr uint32) bool {
	return c.IROM[0] <= addr && addr < c.IROM[1] || c.DROM[0] <= addr && addr < c.DROM[1]
}

func (c Chip) areas(addr uint32) []string {
	var names []string
	for _, a := range c.Memory {
		if a.Lo <= addr && addr < a.Hi {
			names = append(names, a.Name)
		}
	}
	return names
}

// Segment is a segment of an image: where it loads, and its data.
type Segment struct {
	Addr uint32
	Data []byte
	name string
}

// Image is an image as Parse reads it.
type Image struct {
	FlashMode, FlashSizeFreq byte
	Entry                    uint32
	ChipID                   uint16
	MinRev                   byte
	MinRevFull, MaxRevFull   uint16
	Segments                 []Segment
	Checksum                 byte
	Digest                   bool // a SHA-256 follows, and matched
}

// Write is esptool's elf2image for the chip with its defaults: flash
// mode qio, a 1 MB flash at the default frequency, any revision of the
// chip, and the image's SHA-256 appended. The ELF's SHA-256 goes into
// the app descriptor when the ELF has one in flash.
func Write(c Chip, elfData []byte) ([]byte, error) {
	f, err := elf.NewFile(bytes.NewReader(elfData))
	if err != nil {
		return nil, err
	}
	if f.Class != elf.ELFCLASS32 || f.Data != elf.ELFDATA2LSB {
		return nil, errors.New("espimage: not a 32-bit little-endian ELF")
	}
	// Every section with an address, a size and contents, in the ELF's
	// order, its data padded with zeros to 4 bytes.
	var segs []Segment
	patch := false
	for _, s := range f.Sections {
		if s.Addr == 0 || s.Size == 0 {
			continue
		}
		switch s.Type {
		case elf.SHT_PROGBITS, elf.SHT_INIT_ARRAY, elf.SHT_FINI_ARRAY, elf.SHT_PREINIT_ARRAY:
		default:
			continue
		}
		data, err := s.Data()
		if err != nil {
			return nil, err
		}
		data = append([]byte(nil), data...)
		if n := len(data) % 4; n != 0 {
			data = append(data, make([]byte, 4-n)...)
		}
		segs = append(segs, Segment{Addr: uint32(s.Addr), Data: data, name: s.Name})
		if strings.Contains(s.Name, appDescSection) && c.isFlash(uint32(s.Addr)) {
			patch = true
		}
	}
	segs = c.merge(segs)
	if len(segs) > 16 {
		return nil, fmt.Errorf("espimage: %d segments, and an image holds 16 at most", len(segs))
	}
	var elfSHA []byte
	if patch {
		h := sha256.Sum256(elfData)
		elfSHA = h[:]
	}
	return c.save(segs, uint32(f.Entry), elfSHA)
}

// merge joins each section to the one before it where that one ends
// where it starts and both start in the same areas, as
// merge_adjacent_segments does: from the last back to the first.
func (c Chip) merge(segs []Segment) []Segment {
	if len(segs) == 0 {
		return segs
	}
	var out []Segment
	for i := len(segs) - 1; i > 0; i-- {
		prev, next := &segs[i-1], segs[i]
		if slices.Equal(c.areas(prev.Addr), c.areas(next.Addr)) && next.Addr == prev.Addr+uint32(len(prev.Data)) {
			prev.Data = append(prev.Data, next.Data...)
		} else {
			out = append([]Segment{next}, out...)
		}
	}
	return append([]Segment{segs[0]}, out...)
}

func (c Chip) save(segs []Segment, entry uint32, elfSHA []byte) ([]byte, error) {
	var b bytes.Buffer
	b.Write([]byte{magic, byte(len(segs)), 0 /* qio */, 0 /* 1 MB, the default frequency */})
	binary.Write(&b, binary.LittleEndian, entry)
	ext := make([]byte, 16)
	ext[0] = wpPinDisabled
	binary.LittleEndian.PutUint16(ext[4:], c.ID)
	ext[6] = 0                                     // min_rev
	binary.LittleEndian.PutUint16(ext[7:], 0)      // min_rev_full
	binary.LittleEndian.PutUint16(ext[9:], 0xFFFF) // max_rev_full
	ext[15] = 1                                    // a SHA-256 follows
	b.Write(ext)

	var flash, ram []Segment
	for _, s := range segs {
		s.Data = append([]byte(nil), s.Data...)
		if c.isFlash(s.Addr) {
			flash = append(flash, s)
		} else {
			ram = append(ram, s)
		}
	}
	byAddr := func(a, b Segment) int { return int(int64(a.Addr) - int64(b.Addr)) }
	slices.SortStableFunc(flash, byAddr)
	slices.SortStableFunc(ram, byAddr)
	// The app descriptor's segment first among those in flash.
	for i, s := range flash {
		if s.name == appDescSection {
			flash = append(append([]Segment{s}, flash[:i]...), flash[i+1:]...)
			break
		}
	}
	for i := 1; i < len(flash); i++ {
		if flash[i].Addr/mmuPage == flash[i-1].Addr/mmuPage {
			return nil, fmt.Errorf("espimage: the segment at %#08x is in the same 64 KB page of flash as the one at %#08x", flash[i].Addr, flash[i-1].Addr)
		}
	}

	sum := byte(checksumSeed)
	total := 0
	write := func(s Segment) error {
		data := s.Data
		if elfSHA != nil {
			pos := b.Len()
			if elfSHAOffset >= pos && elfSHAOffset < pos+len(data) {
				off := elfSHAOffset - pos
				if off < segHeaderLen || off+len(elfSHA) > len(data) {
					return errors.New("espimage: the ELF's SHA-256 would straddle a segment's edge")
				}
				off -= segHeaderLen
				if !bytes.Equal(data[off:off+len(elfSHA)], make([]byte, len(elfSHA))) {
					return errors.New("espimage: the app descriptor's app_elf_sha256 is not zero")
				}
				data = slices.Concat(data[:off], elfSHA, data[off+len(elfSHA):])
			}
		}
		if len(data)%4 != 0 || len(data) >= 16<<20 {
			return fmt.Errorf("espimage: a segment of %d bytes at %#08x", len(data), s.Addr)
		}
		binary.Write(&b, binary.LittleEndian, [2]uint32{s.Addr, uint32(len(data))})
		b.Write(data)
		for _, x := range data {
			sum ^= x
		}
		total++
		return nil
	}
	// Each flash segment where its data's offset matches its address in
	// the page, after what of the RAM segments fills the gap.
	for len(flash) > 0 {
		s := flash[0]
		if pad := padNeeded(b.Len(), s.Addr); pad > 0 {
			var p Segment
			if len(ram) > 0 && pad > segHeaderLen {
				n := min(pad, len(ram[0].Data))
				p = Segment{Addr: ram[0].Addr, Data: ram[0].Data[:n]}
				ram[0].Data, ram[0].Addr = ram[0].Data[n:], ram[0].Addr+uint32(n)
				if len(ram[0].Data) == 0 {
					ram = ram[1:]
				}
			} else {
				p = Segment{Data: make([]byte, pad)}
			}
			if err := write(p); err != nil {
				return nil, err
			}
			continue
		}
		if err := write(s); err != nil {
			return nil, err
		}
		flash = flash[1:]
	}
	for _, s := range ram {
		if err := write(s); err != nil {
			return nil, err
		}
	}
	for b.Len()%16 != 15 {
		b.WriteByte(0)
	}
	b.WriteByte(sum)
	img := b.Bytes()
	img[1] = byte(total)
	h := sha256.Sum256(img)
	return append(img, h[:]...), nil
}

// padNeeded is how much data a padding segment written at pos must hold
// for the next segment's data to land at addr modulo the page, as
// get_alignment_data_needed has it.
func padNeeded(pos int, addr uint32) int {
	alignPast := int(addr%mmuPage) - segHeaderLen
	pad := mmuPage - pos%mmuPage + alignPast
	if pad == 0 || pad == mmuPage {
		return 0
	}
	pad -= segHeaderLen
	if pad < 0 {
		pad += mmuPage
	}
	return pad
}

// Parse reads an image back and checks its checksum and, when the
// header announces one, its SHA-256.
func Parse(img []byte) (*Image, error) {
	if len(img) < headerLen || img[0] != magic {
		return nil, errors.New("espimage: no image header")
	}
	im := &Image{
		FlashMode:     img[2],
		FlashSizeFreq: img[3],
		Entry:         binary.LittleEndian.Uint32(img[4:]),
		ChipID:        binary.LittleEndian.Uint16(img[12:]),
		MinRev:        img[14],
		MinRevFull:    binary.LittleEndian.Uint16(img[15:]),
		MaxRevFull:    binary.LittleEndian.Uint16(img[17:]),
	}
	digest := img[23]
	if digest > 1 {
		return nil, fmt.Errorf("espimage: append_digest is %#x", digest)
	}
	pos, sum := headerLen, byte(checksumSeed)
	for i := 0; i < int(img[1]); i++ {
		if pos+segHeaderLen > len(img) {
			return nil, fmt.Errorf("espimage: segment %d's header is past the end", i)
		}
		addr, n := binary.LittleEndian.Uint32(img[pos:]), int(binary.LittleEndian.Uint32(img[pos+4:]))
		pos += segHeaderLen
		if n > len(img)-pos {
			return nil, fmt.Errorf("espimage: segment %d at %#08x runs past the end", i, addr)
		}
		data := img[pos : pos+n]
		for _, x := range data {
			sum ^= x
		}
		im.Segments = append(im.Segments, Segment{Addr: addr, Data: data})
		pos += n
	}
	pos += 15 - pos%16
	if pos >= len(img) {
		return nil, errors.New("espimage: no checksum")
	}
	im.Checksum = img[pos]
	if im.Checksum != sum {
		return nil, fmt.Errorf("espimage: the checksum is %#02x, and the segments give %#02x", im.Checksum, sum)
	}
	pos++
	if digest == 1 {
		if len(img) < pos+32 {
			return nil, errors.New("espimage: no SHA-256")
		}
		if h := sha256.Sum256(img[:pos]); !bytes.Equal(h[:], img[pos:pos+32]) {
			return nil, errors.New("espimage: the SHA-256 does not match")
		}
		im.Digest = true
	}
	return im, nil
}
