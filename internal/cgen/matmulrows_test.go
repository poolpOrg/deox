package cgen

import (
	"regexp"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/target"
)

// TestMatmulRowsUnchecked holds std/tensor's scalar product, the one a
// tensor of a named f32 takes (bench/matmul), to an inner loop that
// deox itself proves in bounds (#1657, #1671): add_scaled's C, under
// the C backend and in the LLVM backend's C unit, where the instance
// lives, has no bounds check. It reads the emitted C, not a compiler's
// code, so it holds whatever compiler builds it.
func TestMatmulRowsUnchecked(t *testing.T) {
	const src = `import "tensor"

type Plain = f32

fn plain(from: f32) -> List[Plain] {
    let mut out = List[Plain].with_capacity(4)
    for i in 0..4 { out.push((from + i as f32) as Plain) }
    return out
}

fn main() {
    let a = tensor.from(plain(1.0)[..], [2, 2])
    let b = tensor.from(plain(5.0)[..], [2, 2])
    println(f"{a.matmul(b).sum()}")
}
`
	info, errs := checker.Check(checker.Config{StdRoot: "../../std", Target: target.Host()}, "rows.dx", []byte(src))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatal(err)
	}
	lc, _, err := GenerateLLVM(info)
	if err != nil {
		t.Fatal(err)
	}
	head := regexp.MustCompile(`(?m)^static void dxf_tensor_add_scaled__Plain\([^;]*\{$`)
	for _, u := range []struct{ name, c string }{{"c", c}, {"llvm", lc}} {
		at := head.FindStringIndex(u.c)
		if at == nil {
			t.Fatalf("%s: no add_scaled over Plain in the C: the product no longer goes through it, and the test shows nothing", u.name)
		}
		body := u.c[at[0]:]
		body = body[:strings.Index(body, "\n}\n")]
		loop := body[strings.Index(body, "for ("):]
		if strings.Contains(loop, "dx_bounds") || strings.Contains(loop, "dx_mul_int") || strings.Contains(loop, "dx_add_int") {
			t.Errorf("%s: add_scaled's loop keeps a check:\n%s", u.name, loop)
		}
	}
}
