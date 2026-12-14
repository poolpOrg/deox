package cgen

import (
	"os/exec"
	"regexp"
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

struct Keyed {
    @secret k: [4]u64
}

fn fielded(a: []u64) -> u64 {
    if a.len() < 4 { panic("short") }
    let mut h = Keyed{ k: [1, 2, 3, 4] }
    for i in 0..4 { h.k[i] = h.k[i] + a[i] }
    return h.k[0] + h.k[3]
}

fn optional(a: []u8) -> u8 {
    if a.len() < 4 { panic("short") }
    let o: Option[[4]Secret[u8]] = Some([1, 2, 3, 4])
    return match o {
        Some(k) => declassify(k[0] ^ a[0])
        None    => 0
    }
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
    let w: [4]u64 = [1, 1, 1, 1]
    println(f"{sum8(f[..])} {keyed(u[..])} {noted(n[..])} {fielded(w[..])} {optional(u[..])}")
}
`

// TestLLVMPlainLocals holds the LLVM backend to #1612: an aggregate the
// panic handler never reads, trivial and holding no secret, has an
// alloca of its own outside the frame, so that a panic's message slot,
// which makes the frame escape, does not keep it from registers (and
// bench/dot's accumulators from being vectorized). A secret array, a
// struct with an @secret field and an Option of secrets stay in the
// frame (types.StoresSecret), where the wipes and the scrub expect them, and so does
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
	// own: the alloca the function's array has when it is out of the
	// frame, which must or must not be there; framed: a slot that must
	// be one of the frame's (a getelementptr of %frame), by its name.
	for _, c := range []struct {
		fn, own string
		ownWant bool
		framed  string
	}{
		{"sum8", "alloca [32 x i8]", true, ""},   // [8]f32
		{"keyed", "alloca [4 x i8]", false, ""},  // [4]Secret[u8]
		{"noted", "alloca [32 x i8]", false, ""}, // [4]int, named by an onexit
		{"fielded", "", false, "%lit."},          // a struct with an @secret field
		{"optional", "", false, "%var."},         // an Option of secrets
	} {
		body := bodyText(ll, "@ll_dxe_main_f_"+c.fn)
		if body == "" {
			t.Fatalf("no %s in the IR", c.fn)
		}
		if !strings.Contains(body, "%frame = alloca") {
			t.Errorf("%s has no frame: the test no longer shows what it means to", c.fn)
		}
		if c.own != "" {
			if got := strings.Contains(strings.ReplaceAll(body, "%frame = alloca", ""), c.own); got != c.ownWant {
				t.Errorf("%s: an alloca of its own for its array is %v, want %v:\n%s", c.fn, got, c.ownWant, body)
			}
		}
		if c.framed != "" && !regexp.MustCompile(regexp.QuoteMeta(c.framed)+`\d+ = getelementptr inbounds i8, ptr %frame`).MatchString(body) {
			t.Errorf("%s: no %s slot in the frame:\n%s", c.fn, c.framed, body)
		}
	}
	got, err := exec.Command(compileLLVM(t, bc, ll)).CombinedOutput()
	if err != nil || string(got) != "36 255 13 7 0\n" {
		t.Errorf("run: %v\n%s\nwant 36 255 13 7 0", err, got)
	}
}
