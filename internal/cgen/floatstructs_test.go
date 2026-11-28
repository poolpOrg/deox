package cgen

import (
	"os"
	"os/exec"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// TestFloatStructs links testdata/floatstructs' main.dx with shapes.c,
// which takes and returns structs of two and four floats by value, as
// SDL3's SDL_FPoint and SDL_FColor are: directly, past the argument
// registers, and through callbacks of the program's that C calls
// (docs/games.md, step 3). Under both backends. TestPrograms runs
// floatstructs.dx, the same structs against libm's float complex, and
// cmd/deox's TestCrossBuildRuns runs that under the other
// architecture's qemu.
func TestFloatStructs(t *testing.T) {
	needCC(t)
	src, err := os.ReadFile("testdata/floatstructs/main.dx")
	if err != nil {
		t.Fatal(err)
	}
	impl, err := os.ReadFile("testdata/floatstructs/shapes.c")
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
	const want = "mid 2 -1\nblend 0.25 0.75 0.5 0.75\nsum 170\npaint 0.5 0.25 0.75 0.5\nwalk 6 -2\n"
	for backend, bin := range bins {
		t.Run(backend, func(t *testing.T) {
			out, err := exec.Command(bin).CombinedOutput()
			if err != nil || string(out) != want {
				t.Errorf("got %q, %v; want %q", out, err, want)
			}
		})
	}
}
