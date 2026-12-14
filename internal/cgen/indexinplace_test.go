package cgen

import (
	"os"
	"regexp"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// TestIndexInPlace: an element of an array read through a handle or a
// Frozen's get() indexes the array where it lies, with no copy of it
// (#1632). Only an index that calls, through a shared, keeps the copy:
// indexinplace.dx has two, peek's and bump's. AES-GCM's kernels, which
// copied a 256- to 512-byte array of key powers or round keys at each
// of 258 indexes, now copy none.
func TestIndexInPlace(t *testing.T) {
	gen := func(file string, src []byte) string {
		t.Helper()
		info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, file, src)
		if len(errs) != 0 {
			t.Fatal(errs)
		}
		c, err := Generate(info)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	src, err := os.ReadFile("testdata/indexinplace.dx")
	if err != nil {
		t.Fatal(err)
	}
	c := gen("indexinplace.dx", src)
	copies := regexp.MustCompile(`(?m)^\s*dxt_arr8_int b\d+ = .*;$`).FindAllString(c, -1)
	if len(copies) != 2 {
		t.Errorf("%d copies of the array, want 2 (the two indexes that call):\n%q", len(copies), copies)
	}

	kernels := `import "crypto/aesgcm"

fn main() {
    let c = aesgcm.new("0123456789abcdef0123456789abcdef") or panic("key")
    let sealed = c.seal("0123456789ab", "plaintext of a block or more", "") or panic("seal")
    println(sealed.len())
}
`
	c = gen("kernels.dx", []byte(kernels))
	copies = regexp.MustCompile(`(?m)^\s*dxt_\w+ b\d+ = \(p_\w+\)\.p->val\.\w+;$`).FindAllString(c, -1)
	if len(copies) != 0 {
		t.Errorf("%d copies of a Frozen's array to index it, want none; the first: %s", len(copies), copies[0])
	}
}
