package cgen

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// TestHalfFFI links testdata/halfffi's main.dx with halves.c, which
// takes and returns _Float16 and __bf16 by value (docs/f16.md, step
// 4): directly, past the argument registers, through a callback of the
// program's that C calls, and into the program's @export functions.
// Under both backends.
func TestHalfFFI(t *testing.T) {
	needCC(t)
	src, err := os.ReadFile("testdata/halfffi/main.dx")
	if err != nil {
		t.Fatal(err)
	}
	impl, err := os.ReadFile("testdata/halfffi/halves.c")
	if err != nil {
		t.Fatal(err)
	}
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "main.dx", src)
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs)
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	cImpl := "\n" + string(impl)
	bins := map[string]string{"c": compileC(t, c+cImpl)}
	if _, err := exec.LookPath(clangPath()); err == nil {
		bc, ll, err := GenerateLLVM(info)
		if err != nil {
			t.Fatalf("the LLVM backend refuses the program: %v", err)
		}
		bins["llvm"] = compileLLVM(t, bc+cImpl, ll)
	}
	// 0.1 is 0x2e66, and three times it is halfway between 0x34cc and
	// 0x34cd: to even.
	const want = "scale 0.299805 34cc\nmix 2.625 4028\nmany 2140.5\napply 1.75\nexports 22.5\n"
	for backend, bin := range bins {
		t.Run(backend, func(t *testing.T) {
			out, err := exec.Command(bin).CombinedOutput()
			if err != nil || string(out) != want {
				t.Errorf("got %q, %v; want %q", out, err, want)
			}
		})
	}
}

// TestHalfLibraryHeader checks that a library's header declares an
// @export function's 16-bit floats as C's _Float16 and __bf16.
func TestHalfLibraryHeader(t *testing.T) {
	src := []byte(`@export("lib_half")
fn half(x: f16, y: bf16) -> f16 {
    return x + y as f16
}

fn main() {}
`)
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "lib.dx", src)
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs)
	}
	h, err := LibraryHeader(info, "c-archive", "LIBHALF_H", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(h, "_Float16 lib_half(_Float16 x, __bf16 y);") {
		t.Errorf("the header does not declare lib_half with C's 16-bit floats:\n%s", h)
	}
}
