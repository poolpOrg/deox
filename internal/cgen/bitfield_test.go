package cgen

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// TestBitFieldHeader imports testdata/bitfields' flags.h, whose structs
// have bit-fields, as a package (docs/layout.md, step 3): C sets the
// bit-fields and deoxlang reads them through the @bits units bind
// writes, deoxlang sets them and C reads them, and a struct of them is
// passed by value both ways. Under both backends, linked with the C
// that implements the header.
func TestBitFieldHeader(t *testing.T) {
	needCC(t)
	if _, err := exec.LookPath("clang"); err != nil {
		t.Skip("no clang, which reads C headers")
	}
	dir := t.TempDir()
	for _, name := range []string{"flags.h", "main.dx"} {
		if err := copyFile(filepath.Join("testdata/bitfields", name), filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	impl, err := os.ReadFile("testdata/bitfields/flags.c")
	if err != nil {
		t.Fatal(err)
	}
	cImpl := strings.Replace("\n"+string(impl), `"flags.h"`, `"`+filepath.Join(dir, "flags.h")+`"`, 1)
	info, errs := checker.CheckDir(checker.Config{StdRoot: "../../std"}, dir)
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs)
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	bins := map[string]string{"c": compileC(t, c+cImpl)}
	if _, err := exec.LookPath(clangPath()); err == nil {
		bc, ll, err := GenerateLLVM(info)
		if err != nil {
			t.Fatalf("the LLVM backend refuses the program: %v", err)
		}
		bins["llvm"] = compileLLVM(t, bc+cImpl, ll)
	}
	const want = "80 5 500000 200 -5 true 78187493530\n1100511628045\n0 6 82\n"
	for backend, bin := range bins {
		t.Run(backend, func(t *testing.T) {
			out, err := exec.Command(bin).CombinedOutput()
			if err != nil || string(out) != want {
				t.Errorf("got %q, %v; want %q", out, err, want)
			}
		})
	}
}
