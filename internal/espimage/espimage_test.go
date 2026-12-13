package espimage

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"debug/elf"
	"encoding/hex"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// fixtures are the ELFs of testdata and what esptool 5.7.0 wrote for
// each (testdata/gen.sh).
func fixtures(t *testing.T) map[string]struct {
	sum string
	n   int
} {
	t.Helper()
	f, err := os.Open("testdata/esptool.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	out := map[string]struct {
		sum string
		n   int
	}{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fs := strings.Fields(line)
		n, err := strconv.Atoi(fs[2])
		if err != nil || len(fs) != 3 {
			t.Fatalf("esptool.txt: %q", line)
		}
		out[fs[0]] = struct {
			sum string
			n   int
		}{fs[1], n}
	}
	if len(out) == 0 {
		t.Fatal("esptool.txt holds no answer")
	}
	return out
}

// TestEsptool holds Write to esptool's elf2image, byte for byte: for
// deox's firmware under each backend, and for synth.elf, whose layout
// takes the paths a firmware does not.
func TestEsptool(t *testing.T) {
	for name, want := range fixtures(t) {
		t.Run(name, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("testdata", name))
			if err != nil {
				t.Fatal(err)
			}
			img, err := Write(ESP32C3, data)
			if err != nil {
				t.Fatal(err)
			}
			sum := sha256.Sum256(img)
			if got := hex.EncodeToString(sum[:]); got != want.sum || len(img) != want.n {
				t.Errorf("the image is %d bytes with SHA-256 %s; esptool's is %d bytes with %s", len(img), got, want.n, want.sum)
			}
		})
	}
}

// TestRoundTrip reads each image back, checks its checksum, hash and
// header, and holds its segments to the ELF: every byte a segment loads
// is the ELF's at that address (or the zeros that pad a section to 4
// bytes), every byte of every loaded section is in a segment, and the
// app descriptor holds the ELF's SHA-256.
func TestRoundTrip(t *testing.T) {
	for name := range fixtures(t) {
		t.Run(name, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("testdata", name))
			if err != nil {
				t.Fatal(err)
			}
			img, err := Write(ESP32C3, data)
			if err != nil {
				t.Fatal(err)
			}
			im, err := Parse(img)
			if err != nil {
				t.Fatal(err)
			}
			f, err := elf.NewFile(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			if im.ChipID != 5 || im.Entry != uint32(f.Entry) || !im.Digest || im.MaxRevFull != 0xFFFF || im.FlashMode != 0 || im.FlashSizeFreq != 0 {
				t.Errorf("header: %+v", *im)
			}
			// The ELF's memory: what each section loads, then its zeros.
			mem := map[uint32]byte{}
			var desc uint32
			for _, s := range f.Sections {
				if s.Addr == 0 || s.Type == elf.SHT_NOBITS || s.Flags&elf.SHF_ALLOC == 0 {
					continue
				}
				b, err := s.Data()
				if err != nil {
					t.Fatal(err)
				}
				for i, x := range b {
					mem[uint32(s.Addr)+uint32(i)] = x
				}
				if s.Name == appDescSection {
					desc = uint32(s.Addr)
				}
			}
			elfSHA := sha256.Sum256(data)
			seen := map[uint32]bool{}
			for _, s := range im.Segments {
				if s.Addr == 0 {
					continue // padding
				}
				for i, x := range s.Data {
					a := s.Addr + uint32(i)
					want, ok := mem[a]
					if desc != 0 && a >= desc+0x90 && a < desc+0xB0 {
						want, ok = elfSHA[a-desc-0x90], true
					}
					if ok && x != want || !ok && x != 0 {
						t.Fatalf("the segment at %#08x has %#02x at %#08x; the ELF has %#02x (%v)", s.Addr, x, a, want, ok)
					}
					seen[a] = true
				}
			}
			for a := range mem {
				if !seen[a] {
					t.Fatalf("the ELF's byte at %#08x is in no segment", a)
				}
			}
			if strings.HasPrefix(name, "c3-") && desc == 0 {
				t.Error("a firmware with no app descriptor")
			}
		})
	}
}

// TestParseRefuses checks that Parse sees a changed byte: in a
// segment, through the checksum, and in the SHA-256.
func TestParseRefuses(t *testing.T) {
	data, err := os.ReadFile("testdata/c3-c.elf")
	if err != nil {
		t.Fatal(err)
	}
	img, err := Write(ESP32C3, data)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		at   int
		want string
	}{
		{"a segment's byte", headerLen + segHeaderLen + 4, "checksum"},
		{"the hash", len(img) - 1, "SHA-256"},
		{"the magic", 0, "header"},
	} {
		bad := bytes.Clone(img)
		bad[c.at] ^= 0x40
		if _, err := Parse(bad); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s changed: %v", c.name, err)
		}
	}
	if _, err := Parse(img[:len(img)-40]); err == nil {
		t.Error("a truncated image parsed")
	}
}
