package main

// The tables Go's unicode package does not hold are made here from the
// files of the Unicode Character Database itself: normalisation,
// grapheme cluster breaks, display width, case folding, general
// categories and scripts.
//
// The files are the ones of Unicode 17.0.0, the version of the tables
// taken from Go, kept gzipped in ucd/ exactly as published. unicode.org
// was out of reach of the machine that fetched them, so they come from
// the Unicode Consortium's own mirror on GitHub,
//
//	https://raw.githubusercontent.com/unicode-org/unicodetools/main/unicodetools/data/ucd/17.0.0/
//
// (UnicodeData.txt, DerivedCoreProperties.txt, DerivedNormalizationProps.txt,
// CompositionExclusions.txt, EastAsianWidth.txt, CaseFolding.txt,
// Scripts.txt, NormalizationTest.txt, auxiliary/GraphemeBreakProperty.txt,
// auxiliary/GraphemeBreakTest.txt, emoji/emoji-data.txt). ucdSums pins
// each one by the SHA-256 of its uncompressed bytes.

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
)

// ucdVersion is the Unicode version of the files in ucd/. generate
// refuses to mix it with tables of another version from Go.
const ucdVersion = "17.0.0"

//go:embed ucd/*.txt.gz
var ucdFiles embed.FS

var ucdSums = map[string]string{
	"CaseFolding.txt":               "ff8d8fefbf123574205085d6714c36149eb946d717a0c585c27f0f4ef58c4183",
	"CompositionExclusions.txt":     "2f239196ef3b5b61db5cc476e9bd80f534d15aa1b74e1be1dea5d042a344c85f",
	"DerivedCoreProperties.txt":     "24c7fed1195c482faaefd5c1e7eb821c5ee1fb6de07ecdbaa64b56a99da22c08",
	"DerivedNormalizationProps.txt": "71fd6a206a2c0cdd41feb6b7f656aa31091db45e9cedc926985d718397f9e488",
	"EastAsianWidth.txt":            "ea7ce50f3444a050333448dffef1cadd9325af55cbb764b4a2280faf52170a33",
	"GraphemeBreakProperty.txt":     "d6b51d1d2ae5c33b451b7ed994b48f1f4dc62b2272a5831e7fd418514a6bae89",
	"GraphemeBreakTest.txt":         "e2d134d2c52919bace503ebb6a551c1855fe1a1faec18478c78fff254a1793ec",
	"NormalizationTest.txt":         "5019ffd530751a741900c849c0e010332f142a3612234639bd200b82138a87db",
	"Scripts.txt":                   "9f5e50d3abaee7d6ce09480f325c706f485ae3240912527e651954d2d6b035bf",
	"UnicodeData.txt":               "2e1efc1dcb59c575eedf5ccae60f95229f706ee6d031835247d843c11d96470c",
	"emoji-data.txt":                "2cb2bb9455cda83e8481541ecf5b6dfda66a3bb89efa3fa7c5297eccf607b72b",
}

// maxUCDFile bounds what one file may inflate to; the largest is under
// three megabytes.
const maxUCDFile = 16 << 20

const maxRune = 0x10FFFF

// ucdFile returns the uncompressed bytes of one pinned file.
func ucdFile(name string) ([]byte, error) {
	want, ok := ucdSums[name]
	if !ok {
		return nil, fmt.Errorf("%s is not a pinned file of the character database", name)
	}
	f, err := ucdFiles.Open("ucd/" + name + ".gz")
	if err != nil {
		return nil, fmt.Errorf("opening %s: %w", name, err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", name, err)
	}
	data, err := io.ReadAll(io.LimitReader(zr, maxUCDFile+1))
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", name, err)
	}
	if len(data) > maxUCDFile {
		return nil, fmt.Errorf("%s inflates past %d bytes", name, maxUCDFile)
	}
	sum := sha256.Sum256(data)
	if got := hex.EncodeToString(sum[:]); got != want {
		return nil, fmt.Errorf("%s has SHA-256 %s, want %s", name, got, want)
	}
	return data, nil
}

// A record is one data line of a file of the database: the code point
// range before the first semicolon and the trimmed fields after it.
type record struct {
	lo, hi rune
	fields []string
}

func parseHex(s string) (rune, error) {
	v, err := strconv.ParseUint(strings.TrimSpace(s), 16, 32)
	if err != nil || v > maxRune {
		return 0, fmt.Errorf("%q is not a code point", s)
	}
	return rune(v), nil
}

// records reads a file in the common format: `lo[..hi] ; field ; ... #
// comment`.
func records(name string) ([]record, error) {
	data, err := ucdFile(name)
	if err != nil {
		return nil, err
	}
	var out []record
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 1<<16), 1<<20)
	for n := 1; sc.Scan(); n++ {
		line, _, _ := strings.Cut(sc.Text(), "#")
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.Split(line, ";")
		for i := range parts {
			parts[i] = strings.TrimSpace(parts[i])
		}
		los, his, isRange := strings.Cut(parts[0], "..")
		lo, err := parseHex(los)
		if err != nil {
			return nil, fmt.Errorf("%s:%d: %w", name, n, err)
		}
		hi := lo
		if isRange {
			if hi, err = parseHex(his); err != nil {
				return nil, fmt.Errorf("%s:%d: %w", name, n, err)
			}
		}
		if hi < lo {
			return nil, fmt.Errorf("%s:%d: the range runs backwards", name, n)
		}
		out = append(out, record{lo, hi, parts[1:]})
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return out, nil
}

// The database read into arrays indexed by code point.
type ucd struct {
	category [maxRune + 1]uint8 // index into categoryNames
	ccc      [maxRune + 1]uint8
	// decomp is the mapping of UnicodeData.txt, one step, and compat
	// whether it carries a <tag>.
	decomp map[rune][]rune
	compat map[rune]bool
}

// categoryNames lists the general categories in the order of the
// Category enum of std/unicode; Cn, the unassigned, comes first so
// that a code point outside every range is one.
var categoryNames = []string{
	"Cn", "Lu", "Ll", "Lt", "Lm", "Lo", "Mn", "Mc", "Me", "Nd", "Nl", "No",
	"Pc", "Pd", "Ps", "Pe", "Pi", "Pf", "Po", "Sm", "Sc", "Sk", "So",
	"Zs", "Zl", "Zp", "Cc", "Cf", "Cs", "Co",
}

func categoryIndex(name string) (uint8, error) {
	for i, n := range categoryNames {
		if n == name {
			return uint8(i), nil
		}
	}
	return 0, fmt.Errorf("unknown general category %q", name)
}

func loadUCD() (*ucd, error) {
	data, err := ucdFile("UnicodeData.txt")
	if err != nil {
		return nil, err
	}
	u := &ucd{decomp: map[rune][]rune{}, compat: map[rune]bool{}}
	var first rune = -1
	sc := bufio.NewScanner(bytes.NewReader(data))
	for n := 1; sc.Scan(); n++ {
		f := strings.Split(sc.Text(), ";")
		if len(f) != 15 {
			return nil, fmt.Errorf("UnicodeData.txt:%d: %d fields, want 15", n, len(f))
		}
		c, err := parseHex(f[0])
		if err != nil {
			return nil, fmt.Errorf("UnicodeData.txt:%d: %w", n, err)
		}
		cat, err := categoryIndex(f[2])
		if err != nil {
			return nil, fmt.Errorf("UnicodeData.txt:%d: %w", n, err)
		}
		ccc, err := strconv.ParseUint(f[3], 10, 8)
		if err != nil {
			return nil, fmt.Errorf("UnicodeData.txt:%d: combining class %q", n, f[3])
		}
		lo := c
		switch {
		case strings.HasSuffix(f[1], ", First>"):
			first = c
			continue
		case strings.HasSuffix(f[1], ", Last>"):
			if first < 0 {
				return nil, fmt.Errorf("UnicodeData.txt:%d: a range ends that did not start", n)
			}
			lo, first = first, -1
		}
		for r := lo; r <= c; r++ {
			u.category[r] = cat
			u.ccc[r] = uint8(ccc)
		}
		if f[5] == "" {
			continue
		}
		words := strings.Fields(f[5])
		if strings.HasPrefix(words[0], "<") {
			u.compat[c] = true
			words = words[1:]
		}
		var to []rune
		for _, w := range words {
			r, err := parseHex(w)
			if err != nil {
				return nil, fmt.Errorf("UnicodeData.txt:%d: %w", n, err)
			}
			to = append(to, r)
		}
		u.decomp[c] = to
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("UnicodeData.txt: %w", err)
	}
	return u, nil
}

// full is the full decomposition of c: canonical mappings only, or
// compatibility ones as well. Hangul syllables are left alone: the
// library takes them apart by arithmetic.
func (u *ucd) full(c rune, compat bool) []rune {
	to, ok := u.decomp[c]
	if !ok || (u.compat[c] && !compat) {
		return []rune{c}
	}
	var out []rune
	for _, r := range to {
		out = append(out, u.full(r, compat)...)
	}
	return out
}

// propRanges writes vals, one number per code point, as the runs of
// code points that share a number other than zero.
func propRanges(vals []uint16) []string {
	var out []string
	for lo := 0; lo <= maxRune; {
		hi := lo
		for hi < maxRune && vals[hi+1] == vals[lo] {
			hi++
		}
		if vals[lo] != 0 {
			out = append(out, fmt.Sprintf("0x%06x_%06x_%04x", lo, hi, vals[lo]))
		}
		lo = hi + 1
	}
	return out
}

// propStarts writes vals as the code points at which the number
// changes, each with the number that holds from there to the next: a
// partition of the code space in entries of 32 bits.
func propStarts(vals []uint16) ([]string, error) {
	var out []string
	for c := 0; c <= maxRune; c++ {
		if c > 0 && vals[c] == vals[c-1] {
			continue
		}
		if vals[c] >= 1<<11 {
			return nil, fmt.Errorf("the number %d at U+%04X does not fit in 11 bits", vals[c], c)
		}
		out = append(out, fmt.Sprintf("0x%08x", uint32(c)<<11|uint32(vals[c])))
	}
	return out, nil
}

// setProp marks the code points of every record of a file whose field i is
// one of the names, with the name's number.
func setProp(vals []uint16, recs []record, field int, names map[string]uint16, shift uint, mask uint16) error {
	for _, r := range recs {
		if len(r.fields) <= field {
			continue
		}
		v, ok := names[r.fields[field]]
		if !ok {
			continue
		}
		for c := r.lo; c <= r.hi; c++ {
			vals[c] = vals[c]&^(mask<<shift) | v<<shift
		}
	}
	return nil
}

// Hangul syllables are composed and decomposed by arithmetic (UAX #15
// and chapter 3.12 of the standard).
const (
	hangulBase = 0xAC00
	hangulLast = 0xD7A3
)

func isHangulSyllable(c rune) bool { return c >= hangulBase && c <= hangulLast }

// writeRows writes a table with several entries to the line.
func writeRows(b *bytes.Buffer, name, doc, typ string, perRow int, entries []string) {
	fmt.Fprintf(b, "\n// %s\nlet %s: [%d]%s = [\n", doc, name, len(entries), typ)
	for i, e := range entries {
		if i%perRow == 0 {
			b.WriteString("    ")
		} else {
			b.WriteString(" ")
		}
		b.WriteString(e)
		b.WriteString(",")
		if i%perRow == perRow-1 || i == len(entries)-1 {
			b.WriteString("\n")
		}
	}
	b.WriteString("]\n")
}

// The numbers of the grapheme cluster break property; graphemes.dx
// names the same ones. LV and LVT are not in the table: a Hangul
// syllable is one or the other by arithmetic.
var graphemeProps = map[string]uint16{
	"CR": 1, "LF": 2, "Control": 3, "Extend": 4, "ZWJ": 5, "Regional_Indicator": 6,
	"Prepend": 7, "SpacingMark": 8, "L": 9, "V": 10, "T": 11,
}

// generateUCD appends the tables made from the character database.
func generateUCD(b *bytes.Buffer) error {
	u, err := loadUCD()
	if err != nil {
		return err
	}
	b.WriteString(`
// ---------------------------------------------------------------------
// The tables below are made from the files of the Unicode Character
// Database of the same version, pinned in internal/unicodegen/ucd.
//
//     prop    0xLLLLLL_HHHHHH_VVVV     lo, hi (inclusive), a number
//     decomp  0xRRRRRR_OOOOOO_NN       R decomposes to N code points at O in decomp_pool,
//                                      or to the one code point O when N is 1
//     start   (C << 11) | V            the number is V from C up to the next entry's C
//     pair    (A << 42) | (B << 21) | C    A followed by B composes to C
//     ffold   0xRRRR_AAAA_BBBB_CCCC    the full case folding of R is A B C (C may be 0)
`)
	if err := writeNorm(b, u); err != nil {
		return err
	}
	if err := writeBreaks(b, u); err != nil {
		return err
	}
	if err := writeFolds(b); err != nil {
		return err
	}
	return writeCategories(b, u)
}

func writeNorm(b *bytes.Buffer, u *ucd) error {
	derived, err := records("DerivedNormalizationProps.txt")
	if err != nil {
		return err
	}
	// Bits of a norm_props entry: the combining class in the low byte,
	// then NFC_QC and NFKC_QC (1 is No, 2 is Maybe), then whether NFD
	// and NFKD change the code point.
	vals := make([]uint16, maxRune+1)
	for c := 0; c <= maxRune; c++ {
		vals[c] = uint16(u.ccc[c])
	}
	excluded := map[rune]bool{}
	for _, r := range derived {
		if len(r.fields) == 0 {
			continue
		}
		var bits uint16
		switch r.fields[0] {
		case "Full_Composition_Exclusion":
			for c := r.lo; c <= r.hi; c++ {
				excluded[c] = true
			}
			continue
		case "NFD_QC":
			bits = 1 << 12
		case "NFKD_QC":
			bits = 1 << 13
		case "NFC_QC", "NFKC_QC":
			if len(r.fields) < 2 {
				return fmt.Errorf("DerivedNormalizationProps.txt: %s without a value at U+%04X", r.fields[0], r.lo)
			}
			bits = 1
			if r.fields[1] == "M" {
				bits = 2
			}
			if r.fields[0] == "NFC_QC" {
				bits <<= 8
			} else {
				bits <<= 10
			}
		default:
			continue
		}
		for c := r.lo; c <= r.hi; c++ {
			vals[c] |= bits
		}
	}

	// The exclusions are derived a second time, from their definition,
	// so that the two files and the reading of them agree.
	listed, err := records("CompositionExclusions.txt")
	if err != nil {
		return err
	}
	derivedEx := map[rune]bool{}
	for _, r := range listed {
		for c := r.lo; c <= r.hi; c++ {
			derivedEx[c] = true
		}
	}
	for c, to := range u.decomp {
		if u.compat[c] {
			continue
		}
		if len(to) == 1 || u.ccc[c] != 0 || u.ccc[to[0]] != 0 {
			derivedEx[c] = true
		}
	}
	if len(derivedEx) != len(excluded) {
		return fmt.Errorf("%d composition exclusions derived, DerivedNormalizationProps.txt lists %d", len(derivedEx), len(excluded))
	}
	for c := range derivedEx {
		if !excluded[c] {
			return fmt.Errorf("U+%04X is excluded from composition by definition and not in DerivedNormalizationProps.txt", c)
		}
	}

	// Decompositions, full, in one pool; a sequence already in the pool
	// is shared.
	var pool []rune
	place := func(seq []rune) int {
	search:
		for i := 0; i+len(seq) <= len(pool); i++ {
			for j, r := range seq {
				if pool[i+j] != r {
					continue search
				}
			}
			return i
		}
		pool = append(pool, seq...)
		return len(pool) - len(seq)
	}
	var canon, compat, pairs []string
	type pair struct {
		key uint64
		c   rune
	}
	var ps []pair
	keys := make([]rune, 0, len(u.decomp))
	for c := range u.decomp {
		keys = append(keys, c)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	entry := func(c rune, seq []rune) (string, error) {
		if len(seq) > 0xFF {
			return "", fmt.Errorf("U+%04X decomposes to %d code points", c, len(seq))
		}
		if len(seq) == 1 {
			// A singleton needs no room in the pool.
			return fmt.Sprintf("0x%06x_%06x_%02x", c, seq[0], 1), nil
		}
		return fmt.Sprintf("0x%06x_%06x_%02x", c, place(seq), len(seq)), nil
	}
	for _, c := range keys {
		if isHangulSyllable(c) {
			return fmt.Errorf("U+%04X is a Hangul syllable with a listed decomposition", c)
		}
		nfd := u.full(c, false)
		nfkd := u.full(c, true)
		if !u.compat[c] {
			e, err := entry(c, nfd)
			if err != nil {
				return err
			}
			canon = append(canon, e)
			if vals[c]&(1<<12) == 0 {
				return fmt.Errorf("U+%04X has a canonical decomposition and NFD_QC is not No", c)
			}
			to := u.decomp[c]
			if len(to) == 2 && !excluded[c] {
				ps = append(ps, pair{uint64(to[0])<<21 | uint64(to[1]), c})
			}
		}
		if !slicesEqual(nfd, nfkd) {
			e, err := entry(c, nfkd)
			if err != nil {
				return err
			}
			compat = append(compat, e)
		}
		if vals[c]&(1<<13) == 0 {
			return fmt.Errorf("U+%04X has a decomposition and NFKD_QC is not No", c)
		}
	}
	sort.Slice(ps, func(i, j int) bool { return ps[i].key < ps[j].key })
	for _, p := range ps {
		pairs = append(pairs, fmt.Sprintf("0x%016x", p.key<<21|uint64(p.c)))
	}
	var poolText []string
	for _, r := range pool {
		poolText = append(poolText, fmt.Sprintf("0x%05x", r))
	}

	writeRows(b, "norm_props", "Normalisation properties: the canonical combining class in the low\n// byte; NFC_QC in bits 8 and 9 and NFKC_QC in bits 10 and 11, where 1 is\n// No and 2 is Maybe; bit 12 when NFD changes the code point and bit 13\n// when NFKD does. A code point in no range is a starter that every\n// form leaves alone.", "u64", 4, propRanges(vals))
	writeRows(b, "decomp_canon", "Full canonical decompositions. Hangul syllables are not here: they\n// are taken apart by arithmetic.", "u64", 4, canon)
	writeRows(b, "decomp_compat", "Full compatibility decompositions, where they differ from the\n// canonical one.", "u64", 4, compat)
	writeRows(b, "decomp_pool", "What the decompositions map to.", "u32", 10, poolText)
	writeRows(b, "compose_pairs", "The primary composites: every canonical decomposition into two code\n// points that is not excluded from composition, sorted by the pair.", "u64", 4, pairs)
	return nil
}

func slicesEqual(a, b []rune) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// widthCode is how a break_props entry says a code point's width in a
// terminal: 0 is one column, so that the code points in no range have
// the width of most.
const (
	widthOne  = 0
	widthZero = 1
	widthTwo  = 2
)

func writeBreaks(b *bytes.Buffer, u *ucd) error {
	vals := make([]uint16, maxRune+1)
	gb, err := records("GraphemeBreakProperty.txt")
	if err != nil {
		return err
	}
	for _, r := range gb {
		if len(r.fields) == 0 {
			continue
		}
		name := r.fields[0]
		if name == "LV" || name == "LVT" {
			for c := r.lo; c <= r.hi; c++ {
				if !isHangulSyllable(c) || (name == "LV") != ((c-hangulBase)%28 == 0) {
					return fmt.Errorf("U+%04X is %s, against the arithmetic of Hangul syllables", c, name)
				}
			}
			continue
		}
		v, ok := graphemeProps[name]
		if !ok {
			return fmt.Errorf("GraphemeBreakProperty.txt: unknown value %q", name)
		}
		for c := r.lo; c <= r.hi; c++ {
			vals[c] |= v
		}
	}
	emoji, err := records("emoji-data.txt")
	if err != nil {
		return err
	}
	if err := setProp(vals, emoji, 0, map[string]uint16{"Extended_Pictographic": 1}, 4, 1); err != nil {
		return err
	}

	// Width: nothing for what does not advance the cursor (marks that
	// combine, format and control characters, the vowels and finals of
	// conjoining Hangul), two columns for East Asian Wide and Fullwidth,
	// one for the rest, Ambiguous included.
	eaw, err := records("EastAsianWidth.txt")
	if err != nil {
		return err
	}
	if err := setProp(vals, eaw, 0, map[string]uint16{"W": widthTwo, "F": widthTwo}, 5, 3); err != nil {
		return err
	}
	for c := 0; c <= maxRune; c++ {
		zero := false
		switch categoryNames[u.category[c]] {
		case "Mn", "Me", "Cc", "Zl", "Zp":
			zero = true
		case "Cf":
			zero = c != 0x00AD // a soft hyphen is shown when it is shown at all
		}
		if c >= 0x1160 && c <= 0x11FF {
			zero = true
		}
		if zero {
			vals[c] = vals[c]&^(3<<5) | widthZero<<5
		}
	}
	// Indic_Conjunct_Break, for rule GB9c: a conjunct of consonants
	// joined by a virama is one cluster.
	core, err := records("DerivedCoreProperties.txt")
	if err != nil {
		return err
	}
	var incb []record
	for _, r := range core {
		if len(r.fields) == 2 && r.fields[0] == "InCB" {
			incb = append(incb, r)
		}
	}
	if err := setProp(vals, incb, 1, map[string]uint16{"Consonant": 1, "Extend": 2, "Linker": 3}, 7, 3); err != nil {
		return err
	}
	writeRows(b, "break_props", "Segmentation and width: the Grapheme_Cluster_Break value in bits 0\n// to 3 (graphemes.dx names them; LV and LVT are computed), bit 4 for\n// Extended_Pictographic, the width in a terminal in bits 5 and 6:\n// 1 is no column, 2 is two, and 0, like a code point in no range, one;\n// and Indic_Conjunct_Break in bits 7 and 8: 1 Consonant, 2 Extend,\n// 3 Linker.", "u64", 4, propRanges(vals))
	return nil
}

func writeFolds(b *bytes.Buffer) error {
	recs, err := records("CaseFolding.txt")
	if err != nil {
		return err
	}
	simple := map[rune]rune{}
	var full []string
	for _, r := range recs {
		if len(r.fields) < 2 || r.lo != r.hi {
			return fmt.Errorf("CaseFolding.txt: U+%04X: unexpected line", r.lo)
		}
		var to []rune
		for _, w := range strings.Fields(r.fields[1]) {
			c, err := parseHex(w)
			if err != nil {
				return fmt.Errorf("CaseFolding.txt: U+%04X: %w", r.lo, err)
			}
			to = append(to, c)
		}
		switch r.fields[0] {
		case "C", "S":
			if len(to) != 1 {
				return fmt.Errorf("CaseFolding.txt: U+%04X: a simple folding of %d code points", r.lo, len(to))
			}
			simple[r.lo] = to[0]
		case "F":
			if len(to) < 2 || len(to) > 3 || r.lo > 0xFFFF {
				return fmt.Errorf("CaseFolding.txt: U+%04X: a full folding that does not fit the entry", r.lo)
			}
			e := fmt.Sprintf("0x%04x", r.lo)
			for i := 0; i < 3; i++ {
				var c rune
				if i < len(to) {
					c = to[i]
				}
				if c > 0xFFFF {
					return fmt.Errorf("CaseFolding.txt: U+%04X: a full folding outside the BMP", r.lo)
				}
				e += fmt.Sprintf("_%04x", c)
			}
			full = append(full, e)
		case "T":
			// The Turkic mappings need a locale; the library has none.
		default:
			return fmt.Errorf("CaseFolding.txt: U+%04X: unknown status %q", r.lo, r.fields[0])
		}
	}
	runs, err := caseEntries(func(r rune) (rune, bool) {
		to, ok := simple[r]
		return to, ok
	})
	if err != nil {
		return fmt.Errorf("case folding: %w", err)
	}
	writeTable(b, "fold_runs", "Simple case folding (statuses C and S of CaseFolding.txt), as runs\n// in the format of the case mappings.", runs)
	writeRows(b, "full_folds", "Full case folding (status F): the code points that fold to two or\n// three.", "u64", 4, full)
	return nil
}

func writeCategories(b *bytes.Buffer, u *ucd) error {
	vals := make([]uint16, maxRune+1)
	for c := 0; c <= maxRune; c++ {
		vals[c] = uint16(u.category[c])
	}
	cats, err := propStarts(vals)
	if err != nil {
		return err
	}
	writeRows(b, "category_starts", "General categories, numbered in the order of the Category enum; 0\n// is unassigned (Cn).", "u32", 8, cats)

	recs, err := records("Scripts.txt")
	if err != nil {
		return err
	}
	seen := map[string]uint16{}
	var names []string
	for _, r := range recs {
		if len(r.fields) == 0 {
			continue
		}
		if _, ok := seen[r.fields[0]]; !ok {
			names = append(names, r.fields[0])
		}
		seen[r.fields[0]] = 0
	}
	sort.Strings(names)
	for i, n := range names {
		seen[n] = uint16(i + 1)
	}
	for i := range vals {
		vals[i] = 0
	}
	if err := setProp(vals, recs, 0, seen, 0, 0xFFFF); err != nil {
		return err
	}
	starts, err := propStarts(vals)
	if err != nil {
		return err
	}
	writeRows(b, "script_starts", "Scripts (Scripts.txt): the number is an index into script_names; 0\n// is the script Unknown.", "u32", 8, starts)
	fmt.Fprintf(b, "\n// The names of the scripts, in the order of their numbers.\nlet script_names: [%d]string = [\n    \"Unknown\",\n", len(names)+1)
	for _, n := range names {
		fmt.Fprintf(b, "    %q,\n", n)
	}
	b.WriteString("]\n")
	return nil
}
