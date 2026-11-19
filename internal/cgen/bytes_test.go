package cgen

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"

	"github.com/poolpOrg/aljunalang/internal/checker"
)

const bytesWant = "bcdefghfghfghfghabc..xyzABABCD0123456 defg 37\n" +
	"abcdhello!! 2387311788948809828 25958 7523094301143099495\n" +
	"7 8 513 513 true 6 1 7\n" +
	"0\n"

// TestBytePrimitives: the bulk operations on strbuf, the word loads and
// stores of std/binary, std/bytes and std/slices under both backends.
// copy_within is held against a byte-at-a-time model over every start
// and length of short builders and over long random ones (the last
// line counts the differences), and each operation given a range that
// does not fit must panic rather than touch memory.
func TestBytePrimitives(t *testing.T) {
	needCC(t)
	src, err := os.ReadFile("testdata/bytes.aj")
	if err != nil {
		t.Fatal(err)
	}
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "bytes.aj", src)
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	// A word is read by the runtime's loader, not a byte at a time.
	for _, want := range []string{"aj_load_u32_le(", "aj_store_u32_be(", "aj_sb_copy_within("} {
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
