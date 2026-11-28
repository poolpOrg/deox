package cgen

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

const bytesWant = "bcdefghfghfghfghabc..xyzABABCD0123456 defg 37\n" +
	"abcdhello!! 2387311788948809828 25958 7523094301143099495\n" +
	"7 8 513 513 true 6 1 7\n" +
	"0\n"

// TestBytePrimitives: the bulk operations on strbuf, the word loads and
// stores of std/encoding/binary, std/bytes and std/slices under both backends.
// copy_within is held against a byte-at-a-time model over every start
// and length of short builders and over long random ones (the last
// line counts the differences), and each operation given a range that
// does not fit must panic rather than touch memory.
func TestBytePrimitives(t *testing.T) {
	t.Parallel()
	needCC(t)
	src, err := os.ReadFile("testdata/bytes.dx")
	if err != nil {
		t.Fatal(err)
	}
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "bytes.dx", src)
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	// A word is read by the runtime's loader, not a byte at a time.
	for _, want := range []string{"dx_load_u32_le(", "dx_store_u32_be(", "dx_sb_copy_within("} {
		if !strings.Contains(c, want) {
			t.Errorf("the generated C has no %s", want)
		}
	}
	run := func(backend, bin string) {
		if out, err := exec.Command(bin).CombinedOutput(); err != nil || string(out) != bytesWant {
			t.Errorf("%s backend: got %q, %v, want %q", backend, out, err, bytesWant)
		}
		for i := 1; i <= 11; i++ {
			out, err := exec.Command(bin, strconv.Itoa(i)).CombinedOutput()
			if err == nil || !strings.Contains(string(out), "out of range") || strings.Contains(string(out), "no panic") {
				t.Errorf("%s backend, case %d: got %q, %v, want a panic about a range", backend, i, out, err)
			}
		}
		if out, err := exec.Command(bin, "12").CombinedOutput(); err != nil || string(out) != "no panic\n" {
			t.Errorf("%s backend: the case that does nothing: got %q, %v", backend, out, err)
		}
	}
	run("C", compileC(t, c))
	if _, err := exec.LookPath(clangPath()); err != nil {
		t.Log("no clang: the LLVM backend is not run")
		return
	}
	bc, ll, err := GenerateLLVM(info)
	if err != nil {
		t.Fatalf("the LLVM backend: %v", err)
	}
	run("LLVM", compileLLVM(t, bc, ll))
}

// TestLZDecoders: std/compress/lz4 and std/compress/zstd decode onto one buffer with
// copy_within, push and word loads. Data with literals, runs and
// matches near and far goes through each, in one call and through a
// Reader fed a few bytes at a time, under both backends: the first
// number counts the results that differ from the input. The second
// line is the same for what else moved onto the primitives: DEFLATE
// with a Deflater reset between streams, a zip archive read from its
// file, a tar archive with a hard link extracted by rename, and a sum
// over ChaCha20, AES-CTR, SHAKE256 and BLAKE3 output at lengths on
// both sides of a block, which is the sum the byte-at-a-time code gave.
func TestLZDecoders(t *testing.T) {
	slow(t, "decodes large inputs")
	t.Parallel()
	needCC(t)
	const want = "0 58a99f8c1a8733c3\n0 15dc94d09fa7e7f9\n"
	src, err := os.ReadFile("testdata/lzround.dx")
	if err != nil {
		t.Fatal(err)
	}
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "lzround.dx", src)
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	if out, err := exec.Command(compileC(t, c)).CombinedOutput(); err != nil || string(out) != want {
		t.Errorf("C backend: got %q, %v, want %q", out, err, want)
	}
	if _, err := exec.LookPath(clangPath()); err != nil {
		t.Log("no clang: the LLVM backend is not run")
		return
	}
	bc, ll, err := GenerateLLVM(info)
	if err != nil {
		t.Fatalf("the LLVM backend: %v", err)
	}
	if out, err := exec.Command(compileLLVM(t, bc, ll)).CombinedOutput(); err != nil || string(out) != want {
		t.Errorf("LLVM backend: got %q, %v, want %q", out, err, want)
	}
}
