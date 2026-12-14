package cgen

import (
	"os/exec"
	"regexp"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/target"
)

const blockedSrc = `@noinline
fn dot8(a: []f32, b: []f32) -> f32 {
    if a.len() != b.len() { return 0.0 }
    let mut acc = [8]f32{}
    for i in 0..a.len() / 8 {
        for j in 0..8 { acc[j] += a[i * 8 + j] * b[i * 8 + j] }
    }
    let mut s: f32 = 0.0
    for j in 0..8 { s += acc[j] }
    return s
}

@noinline
fn past(a: []f32, n: int) -> f32 {
    let mut s: f32 = 0.0
    for i in 0..a.len() / 8 + n {
        for j in 0..8 { s += a[i * 8 + j] }
    }
    return s
}

fn main() {
    let mut a: List[f32] = []
    let mut b: List[f32] = []
    for i in 0..67 { a.push(i as f32); b.push(2.0) }
    println(f"{dot8(a[..], b[..])}")
    println(f"{past(a[..], 1)}")
}
`

// TestBlockedLoopUnchecked holds the shape both backends emit for a
// blocked loop over two slices of one length, bench/dot's with eight
// accumulators (#1592): the bounds pass proves a[i * 8 + j] and
// b[i * 8 + j] (Info.InBounds, productIndex) and the product and sum
// that make the index (Info.IndexArith), so dot8 calls neither the
// bounds check nor a checked multiply or add, which is what lets the
// backends' vectorizers take the loop. past, whose range the checker
// cannot bound, keeps its checks, and still stops where it reads past
// the end, with the message an index past the end always has.
func TestBlockedLoopUnchecked(t *testing.T) {
	needCC(t)
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "blocked.dx", []byte(blockedSrc))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	body := func(t *testing.T, code string, start *regexp.Regexp) string {
		t.Helper()
		loc := start.FindStringIndex(code)
		if loc == nil {
			t.Fatalf("no %s in the generated code", start)
		}
		end := strings.Index(code[loc[0]:], "\n}\n")
		if end < 0 {
			t.Fatalf("%s has no end", start)
		}
		return code[loc[0] : loc[0]+end]
	}
	for _, backend := range []string{"c", "llvm"} {
		t.Run(backend, func(t *testing.T) {
			var bin, dot8, past string
			// What dot8 must not have, and past must: the call the
			// bounds check makes, in C dx_bounds and in IR a panic with
			// the message an index past the end has.
			var unchecked, bounds []string
			if backend == "c" {
				c, err := Generate(info)
				if err != nil {
					t.Fatal(err)
				}
				dot8 = body(t, c, regexp.MustCompile(`(?m)^[^;\n]* dxe_main_f_dot8\w*\([^;\n]*\{$`))
				past = body(t, c, regexp.MustCompile(`(?m)^[^;\n]* dxe_main_f_past\w*\([^;\n]*\{$`))
				unchecked = []string{"dx_bounds", "dx_mul_int", "dx_add_int"}
				bounds = []string{"dx_bounds"}
				bin = compileCWith(t, target.HostCCEnv(target.OnPath), nil, c)
			} else {
				if _, err := exec.LookPath(clangPath()); err != nil {
					t.Skip("no clang")
				}
				c, ll, err := GenerateLLVM(info)
				if err != nil {
					t.Fatal(err)
				}
				dot8 = body(t, ll, regexp.MustCompile(`(?m)^define [^\n]*dxe_main_f_dot8\w*\(`))
				past = body(t, ll, regexp.MustCompile(`(?m)^define [^\n]*dxe_main_f_past\w*\(`))
				for _, m := range regexp.MustCompile(`(?m)^(@\.s\d+) = [^\n]*index out of range`).FindAllStringSubmatch(ll, -1) {
					bounds = append(bounds, m[1]+")")
				}
				if len(bounds) == 0 {
					t.Fatal("no message for an index out of range in the IR")
				}
				unchecked = append([]string{"with.overflow"}, bounds...)
				bin = compileLLVM(t, c, ll)
			}
			for _, s := range unchecked {
				if strings.Contains(dot8, s) {
					t.Errorf("dot8 still has %s:\n%s", s, dot8)
				}
			}
			kept := false
			for _, s := range bounds {
				kept = kept || strings.Contains(past, s)
			}
			if !kept {
				t.Errorf("past has no bounds check left:\n%s", past)
			}
			out, err := exec.Command(bin).CombinedOutput()
			if err == nil {
				t.Fatalf("past ran to the end:\n%s", out)
			}
			if !strings.HasPrefix(string(out), "4032\n") || !strings.Contains(string(out), "panic: index out of range") {
				t.Errorf("got:\n%s\nwant 4032, then a panic \"index out of range\"", out)
			}
		})
	}
}
