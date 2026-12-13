package cgen

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// A mismatched Hermitian product must fail before reading either slice.
func TestComplexVectorLength(t *testing.T) {
	for _, backend := range []string{"c", "llvm"} {
		t.Run(backend, func(t *testing.T) {
			t.Parallel()
			src := []byte(`import "math/complex"
fn main() {
 let a = [complex.of(1.0, 0.0)]
 println(complex.dotc(a[..], a[0..0]))
}`)
			var bin string
			if backend == "c" {
				bin = compile(t, "vector.dx", src)
			} else {
				info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "vector.dx", src)
				if len(errs) != 0 {
					t.Fatal(errs)
				}
				c, ll, err := GenerateLLVM(info)
				if err != nil {
					t.Fatal(err)
				}
				bin = compileLLVM(t, c, ll, Links(info)...)
			}
			out, err := exec.Command(bin).CombinedOutput()
			if err == nil || !strings.Contains(string(out), "panic: complex: dotc: different vector lengths") {
				t.Fatalf("want length panic, got %v: %s", err, out)
			}
		})
	}
}
