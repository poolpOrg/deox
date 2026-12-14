package cgen

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// llvmPlainSource has a plain [8]f32 beside a panic, whose message slot
// makes the frame escape; a secret array beside the same panic; and a
// plain array in a function with an onexit, whose handler reads it.
const llvmPlainSource = `import "crypto/subtle"

fn sum8(a: []f32) -> f32 {
    if a.len() < 8 { panic("short") }
    let mut acc = [8]f32{}
    for i in 0..8 { acc[i] += a[i] }
    let mut s: f32 = 0.0
    for i in 0..8 { s += acc[i] }
    return s
}

fn keyed(a: []u8) -> u8 {
    if a.len() < 4 { panic("short") }
    let mut k: [4]Secret[u8] = [1, 2, 3, 4]
    for i in 0..4 { k[i] = k[i] ^ a[i] }
    let zero: [4]Secret[u8] = [0, 0, 0, 0]
    return declassify(subtle.equal_secrets(k[..], zero[..]))
}

fn noted(a: []int) -> int {
    let mut b = [4]int{}
    onexit { if b[0] < 0 { println("never") } }
    for i in 0..4 { b[i] = a[i] }
    return b[0] + b[3]
}

fn main() {
    let f: [8]f32 = [1.0, 2.0, 3.0, 4.0, 5.0, 6.0, 7.0, 8.0]
    let u: [4]u8 = [1, 2, 3, 4]
    let n: [4]int = [5, 6, 7, 8]
    println(f"{sum8(f[..])} {keyed(u[..])} {noted(n[..])}")
}
`

// TestLLVMPlainLocals holds the LLVM backend to #1612: an aggregate the
// panic handler never reads, trivial and holding no secret, has an
// alloca of its own outside the frame, so that a panic's message slot,
// which makes the frame escape, does not keep it from registers (and
// bench/dot's accumulators from being vectorized). A secret array stays
// in the frame, where the wipes and the scrub expect it, and so does
// everything in a function with an onexit, whose handler reads what it
// names. Each function's IR is read for where its array lives, and the
// program is run.
func TestLLVMPlainLocals(t *testing.T) {
	needCC(t)
	if _, err := exec.LookPath(clangPath()); err != nil {
		t.Skip("no clang")
	}
	t.Parallel()
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "plain.dx", []byte(llvmPlainSource))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	bc, ll, err := GenerateLLVM(info)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		fn, alloca string
		own        bool
	}{
		{"sum8", "alloca [32 x i8]", true},   // [8]f32
		{"keyed", "alloca [4 x i8]", false},  // [4]Secret[u8]
		{"noted", "alloca [32 x i8]", false}, // [4]int, named by an onexit
	} {
		body := bodyText(ll, "@ll_dxe_main_f_"+c.fn)
		if body == "" {
			t.Fatalf("no %s in the IR", c.fn)
		}
		if !strings.Contains(body, "%frame = alloca") {
			t.Errorf("%s has no frame: the test no longer shows what it means to", c.fn)
		}
		if got := strings.Contains(body, c.alloca); got != c.own {
			t.Errorf("%s: an alloca of its own for its array is %v, want %v:\n%s", c.fn, got, c.own, body)
		}
	}
	got, err := exec.Command(compileLLVM(t, bc, ll)).CombinedOutput()
	if err != nil || string(got) != "36 255 13\n" {
		t.Errorf("run: %v\n%s\nwant 36 255 13", err, got)
	}
}
