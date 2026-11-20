package main

import (
	"bufio"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/poolpOrg/aljunalang/internal/testrun"
)

// pythonSums is the other side of the comparison with Python: for
// every block of 256 code points and for every line of a file of
// random strings it prints the checksums the aljunalang program
// prints. Python may know a later Unicode than the tables: the code
// points the tables do not know are told to it as a list of assigned
// ranges, and outside them it answers what a library that does not
// know them answers, the code point itself. What is assigned keeps its
// normal forms and its case folding in every later version (the
// stability policies), so the comparison holds across versions.
const pythonSums = `
import sys, unicodedata
P = 0x100000001b3
M = (1 << 64) - 1
BASIS = 0xcbf29ce484222325
def fnv(h, s):
    for x in s.encode('utf-8'):
        h = ((h ^ x) * P) & M
    return ((h ^ 0xFF) * P) & M
assigned = bytearray(0x110000)
for line in open(sys.argv[1]):
    lo, hi = [int(x, 16) for x in line.split()]
    for c in range(lo, hi + 1):
        assigned[c] = 1
def width(c, ch):
    cat = unicodedata.category(ch)
    if cat in ('Mn', 'Me', 'Cc', 'Zl', 'Zp') or (cat == 'Cf' and c != 0xAD) or 0x1160 <= c <= 0x11FF:
        return 0
    if unicodedata.east_asian_width(ch) in ('W', 'F'):
        return 2
    return 1
forms = ('NFC', 'NFD', 'NFKC', 'NFKD')
print('python', unicodedata.unidata_version)
for block in range(0, 0x110000, 256):
    sums = [BASIS] * 6
    for c in range(block, block + 256):
        if 0xD800 <= c <= 0xDFFF:
            continue
        ch = chr(c)
        if assigned[c]:
            for k, f in enumerate(forms):
                sums[k] = fnv(sums[k], unicodedata.normalize(f, ch))
            sums[4] = fnv(sums[4], ch.casefold())
            sums[5] = fnv(sums[5], str(width(c, ch)))
        else:
            for k in range(5):
                sums[k] = fnv(sums[k], ch)
    print('cp %06x %s' % (block, ' '.join('%016x' % s for s in sums)))
n = 0
for line in open(sys.argv[2]):
    if not line.strip():
        continue
    s = ''.join(chr(int(w, 16)) for w in line.split())
    sums = [fnv(BASIS, unicodedata.normalize(f, s)) for f in forms]
    sums.append(fnv(BASIS, s.casefold()))
    print('rand %d %s' % (n, ' '.join('%016x' % x for x in sums)))
    n += 1
`

func fnv(h uint64, s string) uint64 {
	for i := 0; i < len(s); i++ {
		h = (h ^ uint64(s[i])) * 0x100000001b3
	}
	return (h ^ 0xFF) * 0x100000001b3
}

// goProps returns, for every code point, the general category and the
// script Go's unicode package gives it.
func goProps() (cats, scripts []string) {
	cats = make([]string, unicode.MaxRune+1)
	scripts = make([]string, unicode.MaxRune+1)
	fill := func(dst []string, name string, t *unicode.RangeTable) {
		for _, r := range t.R16 {
			for c := uint32(r.Lo); c <= uint32(r.Hi); c += uint32(r.Stride) {
				dst[c] = name
			}
		}
		for _, r := range t.R32 {
			for c := r.Lo; c <= r.Hi; c += r.Stride {
				dst[c] = name
			}
		}
	}
	for name, t := range unicode.Categories {
		if len(name) == 2 && name != "LC" {
			fill(cats, name, t)
		}
	}
	for name, t := range unicode.Scripts {
		fill(scripts, name, t)
	}
	for c := range cats {
		if cats[c] == "" {
			cats[c] = "Cn"
		}
		if scripts[c] == "" {
			scripts[c] = "Unknown"
		}
	}
	return cats, scripts
}

// randomStrings writes lines of code points in hex, drawn mostly from
// the places where normalisation has work to do.
func randomStrings(cats []string) string {
	rng := rand.New(rand.NewSource(15))
	pools := [][2]rune{
		{0x20, 0x7E}, {0xA0, 0x24F}, {0x300, 0x36F}, {0x300, 0x36F}, {0x370, 0x3FF}, {0x400, 0x4FF},
		{0x590, 0x6FF}, {0x900, 0xDFF}, {0xE00, 0xFFF}, {0x1100, 0x11FF}, {0x1100, 0x11FF}, {0x1AB0, 0x1AFF},
		{0x1DC0, 0x1DFF}, {0x1E00, 0x1FFF}, {0x20D0, 0x20FF}, {0x2100, 0x24FF}, {0x3040, 0x30FF}, {0x3130, 0x33FF},
		{0xAC00, 0xD7A3}, {0xF900, 0xFAFF}, {0xFB00, 0xFB4F}, {0xFE20, 0xFE2F}, {0xFF00, 0xFFEF},
		{0x11000, 0x11FFF}, {0x1D100, 0x1D7FF}, {0x1E000, 0x1E8FF}, {0x2F800, 0x2FA1D}, {0, unicode.MaxRune},
	}
	var b strings.Builder
	for i := 0; i < 4000; i++ {
		n := 1 + rng.Intn(12)
		if i%100 == 0 {
			n = 200 // long runs of marks take the counting sort
		}
		for j := 0; j < n; {
			p := pools[rng.Intn(len(pools))]
			if n == 200 {
				p = pools[2]
			}
			c := p[0] + rune(rng.Intn(int(p[1]-p[0]+1)))
			if cats[c] == "Cn" || cats[c] == "Cs" {
				continue
			}
			fmt.Fprintf(&b, "%04X ", c)
			j++
		}
		b.WriteString("\n")
	}
	return b.String()
}

// TestUCDConformance runs the official conformance files over the
// library (every line of NormalizationTest.txt with its five
// invariants and the code points it does not list, every line of
// GraphemeBreakTest.txt), then compares what the library answers for
// every code point and for random strings with Python's unicodedata
// (the four normal forms, full case folding, width) and with Go's
// unicode package (general category, script).
func TestUCDConformance(t *testing.T) {
	if _, err := exec.LookPath("cc"); err != nil {
		t.Skip("no C compiler")
	}
	skipOnOtherVersion(t)
	dir := t.TempDir()
	for _, name := range []string{"NormalizationTest.txt", "GraphemeBreakTest.txt"} {
		data, err := ucdFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cats, scripts := goProps()
	if err := os.WriteFile(filepath.Join(dir, "random.txt"), []byte(randomStrings(cats)), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ALJUNA_UCD_DIR", dir)

	var out strings.Builder
	res, err := testrun.Run(testrun.Options{StdRoot: "../../std", Timeout: 5 * time.Minute, Verbose: true}, "testdata/conformance", &out)
	if err != nil {
		t.Fatalf("%v\n%.4000s", err, out.String())
	}
	if res.Failed != 0 || res.Passed != 4 {
		t.Fatalf("%d passed, %d failed:\n%.4000s", res.Passed, res.Failed, out.String())
	}
	got := map[string][]string{}
	sc := bufio.NewScanner(strings.NewReader(out.String()))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) > 2 && (f[0] == "cp" || f[0] == "rand" || f[0] == "normalization" || f[0] == "graphemes") {
			got[f[0]+" "+f[1]] = f[2:]
		}
	}
	// The counts say that the files were read to the end.
	if f := got["normalization lines"]; len(f) < 3 || f[0] != "19074" || f[2] != "1095035" {
		t.Errorf("NormalizationTest.txt: ran %v, want 19074 lines and 1095035 other code points", f)
	}
	if f := got["graphemes lines"]; len(f) < 1 || f[0] != "602" {
		t.Errorf("GraphemeBreakTest.txt: ran %v, want 602 lines", f)
	}

	t.Run("go", func(t *testing.T) {
		for block := rune(0); block <= unicode.MaxRune; block += 256 {
			h := uint64(0xcbf29ce484222325)
			for c := block; c < block+256; c++ {
				if c >= 0xD800 && c <= 0xDFFF {
					continue
				}
				h = fnv(h, cats[c]+" "+scripts[c])
			}
			f := got[fmt.Sprintf("cp %06x", block)]
			if len(f) != 7 {
				t.Fatalf("U+%04X: the program printed %v", block, f)
			}
			if want := fmt.Sprintf("%016x", h); f[6] != want {
				t.Errorf("U+%04X..U+%04X: category or script disagrees with Go", block, block+255)
			}
		}
	})

	t.Run("python", func(t *testing.T) {
		py, err := exec.LookPath("python3")
		if err != nil {
			t.Skip("no python3")
		}
		var ranges strings.Builder
		for c := 0; c <= unicode.MaxRune; c++ {
			if cats[c] == "Cn" {
				continue
			}
			hi := c
			for hi < unicode.MaxRune && cats[hi+1] != "Cn" {
				hi++
			}
			fmt.Fprintf(&ranges, "%x %x\n", c, hi)
			c = hi
		}
		assigned := filepath.Join(dir, "assigned.txt")
		if err := os.WriteFile(assigned, []byte(ranges.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		script := filepath.Join(dir, "sums.py")
		if err := os.WriteFile(script, []byte(pythonSums), 0o644); err != nil {
			t.Fatal(err)
		}
		raw, err := exec.Command(py, "-I", script, assigned, filepath.Join(dir, "random.txt")).Output()
		if err != nil {
			t.Fatalf("python3: %v", err)
		}
		names := []string{"NFC", "NFD", "NFKC", "NFKD", "full case folding", "width"}
		lines, version, compare := 0, "", len(names)
		sc := bufio.NewScanner(strings.NewReader(string(raw)))
		for sc.Scan() {
			f := strings.Fields(sc.Text())
			if len(f) == 2 && f[0] == "python" {
				version = f[1]
				if older(version, unicode.Version) {
					t.Skipf("python3 has Unicode %s, older than the tables' %s", version, unicode.Version)
				}
				if version != unicode.Version {
					// Normalisation and case folding of an assigned code
					// point never change (Unicode's stability policy), but
					// widths and categories do: 16.0 made the Yijing,
					// trigram and Tai Xuan Jing symbols wide. A newer
					// Python is compared on what is stable.
					compare = 5
					t.Logf("python3 has Unicode %s, the tables %s: widths are not compared", version, unicode.Version)
				}
				continue
			}
			if len(f) < 3 {
				continue
			}
			mine := got[f[0]+" "+f[1]]
			if len(mine) < len(f)-2 {
				t.Fatalf("%s %s: the program printed %v", f[0], f[1], mine)
			}
			for i, want := range f[2:] {
				if i >= compare {
					break
				}
				if mine[i] != want {
					t.Errorf("%s %s: %s disagrees with Python's unicodedata %s", f[0], f[1], names[i], version)
				}
			}
			lines++
		}
		if want := int(unicode.MaxRune+1)/256 + 4000; lines != want {
			t.Errorf("compared %d lines with Python, want %d", lines, want)
		}
	})
}

// older reports whether Unicode version a precedes b, numerically: as
// strings "9.0.0" would sort after "15.0.0".
func older(a, b string) bool {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(pa) && i < len(pb); i++ {
		x, _ := strconv.Atoi(pa[i])
		y, _ := strconv.Atoi(pb[i])
		if x != y {
			return x < y
		}
	}
	return len(pa) < len(pb)
}
