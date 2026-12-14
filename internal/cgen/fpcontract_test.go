package cgen

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/target"
)

// TestNoFPContract checks that the LLVM backend lets nothing fuse a
// multiply and an add (SPEC §4.3): no fadd, fsub or fmul in the IR
// carries `contract`, which would let LLVM form a fused multiply-add
// whatever -ffp-contract says, and where clang can build for arm64,
// whose every core has one, the code it makes of a * b - c * d has none.
func TestNoFPContract(t *testing.T) {
	src := `import "math"
import "os"

@noinline fn two(a: float, b: float, c: float, d: float) -> float { return a * b - c * d }
@noinline fn add(a: float, b: float, c: float) -> float { return a * b + c }
@noinline fn small(a: f32, b: f32, c: f32) -> f32 { return c - a * b }

fn main() {
    let n = os.args().len() as float
    let m = os.args().len() as f32
    println(f"{two(n, 2.0, 3.0, n)} {add(n, n, 3.0)} {small(m, 2.0, m)} {math.fma(n, 2.0, 3.0)}")
}
`
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "fp.dx", []byte(src))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	_, ll, err := GenerateLLVM(info)
	if err != nil {
		t.Fatal(err)
	}
	ops := regexp.MustCompile(`(?m)= (fadd|fsub|fmul)\b([^\n]*)`).FindAllStringSubmatch(ll, -1)
	if len(ops) < 6 {
		t.Fatalf("the IR has %d float operations, want at least 6:\n%s", len(ops), ll)
	}
	for _, m := range ops {
		if strings.Contains(m[2], "contract") || strings.Contains(m[2], "fast") {
			t.Errorf("%s%s: a float operation may be fused", m[1], m[2])
		}
	}

	clang, err := exec.LookPath("clang")
	if err != nil {
		t.Skip("no clang to build the IR for arm64")
	}
	dir := t.TempDir()
	in := filepath.Join(dir, "fp.ll")
	if err := os.WriteFile(in, []byte(ll), 0o644); err != nil {
		t.Fatal(err)
	}
	args := append([]string{"--target=aarch64-linux-gnu", "-O2", "-S", "-Wno-override-module", "-o", "-", in}, target.MathFlags()...)
	out, err := exec.Command(clang, args...).CombinedOutput()
	if err != nil {
		t.Skipf("clang cannot build for arm64: %v\n%s", err, out)

	}
	if fused := regexp.MustCompile(`(?m)^\s+f(n?m(add|sub)|madd|msub)\s`).FindAllString(string(out), -1); len(fused) > 0 {
		t.Errorf("the arm64 code fuses: %q", fused)
	}
}
