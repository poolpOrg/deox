package main

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/poolpOrg/aljunalang/internal/testrun"
)

const tablesPath = "../../std/unicode/tables.aj"

// committedVersion reads the Unicode version out of the committed
// tables. A Go toolchain with a newer Unicode than the tables were
// made from is not a failure of this repository: the tests that
// compare with Go's tables skip, and say how to catch up.
func committedVersion(t *testing.T) string {
	t.Helper()
	src, err := os.ReadFile(tablesPath)
	if err != nil {
		t.Fatalf("reading the committed tables: %v", err)
	}
	const mark = "pub let version: string = \""
	_, rest, ok := strings.Cut(string(src), mark)
	if !ok {
		t.Fatalf("%s does not state its Unicode version", tablesPath)
	}
	v, _, _ := strings.Cut(rest, "\"")
	return v
}

func skipOnOtherVersion(t *testing.T) {
	t.Helper()
	if v := committedVersion(t); v != unicode.Version {
		t.Skipf("the tables are Unicode %s and this Go toolchain has %s: run `go run ./internal/unicodegen` to regenerate them", v, unicode.Version)
	}
}

// TestCommittedTablesAreCurrent checks that std/unicode/tables.aj is
// what the generator writes, so an edit by hand or a change to the
// generator without a regeneration is caught.
func TestCommittedTablesAreCurrent(t *testing.T) {
	skipOnOtherVersion(t)
	want, err := generate()
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(tablesPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s differs from the generator's output: run `go run ./internal/unicodegen`", tablesPath)
	}
}

func mix(h uint64, v uint32) uint64 {
	return (h ^ uint64(v)) * 0x100000001b3
}

func classBits(r rune) uint32 {
	var bits uint32
	for i, in := range []bool{
		unicode.IsLetter(r), unicode.IsUpper(r), unicode.IsLower(r), unicode.IsDigit(r), unicode.IsNumber(r),
		unicode.IsSpace(r), unicode.IsPunct(r), unicode.IsSymbol(r), unicode.IsControl(r),
	} {
		if in {
			bits |= 1 << i
		}
	}
	return bits
}

// TestEveryCodePointAgainstGo runs an aljunalang program over the
// unicode package of the standard library that prints, for each block
// of 256 code points, checksums of upper, lower, title, simple_fold
// and the nine classes, and compares them with the same checksums
// computed here from Go's unicode package. This covers the tables and
// the lookups together, for every code point but the surrogates.
func TestEveryCodePointAgainstGo(t *testing.T) {
	if _, err := exec.LookPath("cc"); err != nil {
		t.Skip("no C compiler")
	}
	skipOnOtherVersion(t)
	var out strings.Builder
	res, err := testrun.Run(testrun.Options{StdRoot: "../../std", Timeout: 2 * time.Minute, Verbose: true}, "testdata/crosscheck", &out)
	if err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if res.Failed != 0 || res.Passed != 1 {
		t.Fatalf("%d passed, %d failed:\n%s", res.Passed, res.Failed, out.String())
	}

	names := []string{"upper", "lower", "title", "simple_fold", "the classes"}
	blocks := 0
	sc := bufio.NewScanner(strings.NewReader(out.String()))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) != 2+len(names) || f[0] != "sum" {
			continue
		}
		var block rune
		if _, err := fmt.Sscanf(f[1], "%x", &block); err != nil {
			t.Fatalf("line %q: %v", sc.Text(), err)
		}
		const basis = 0xcbf29ce484222325
		sums := [5]uint64{basis, basis, basis, basis, basis}
		for r := block; r < block+256; r++ {
			if r >= 0xD800 && r <= 0xDFFF {
				continue
			}
			sums[0] = mix(sums[0], uint32(unicode.ToUpper(r)))
			sums[1] = mix(sums[1], uint32(unicode.ToLower(r)))
			sums[2] = mix(sums[2], uint32(unicode.ToTitle(r)))
			sums[3] = mix(sums[3], uint32(unicode.SimpleFold(r)))
			sums[4] = mix(sums[4], classBits(r))
		}
		for i, name := range names {
			if want := fmt.Sprintf("%016x", sums[i]); f[2+i] != want {
				t.Errorf("U+%04X..U+%04X: %s disagrees with Go (checksum %s, want %s)", block, block+255, name, f[2+i], want)
			}
		}
		blocks++
	}
	if want := int(unicode.MaxRune+1) / 256; blocks != want {
		t.Errorf("the program reported %d blocks, want %d:\n%.2000s", blocks, want, out.String())
	}
}
