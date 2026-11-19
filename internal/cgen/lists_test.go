package cgen

import (
	"os"
	"os/exec"
	"testing"

	"github.com/poolpOrg/aljunalang/internal/checker"
)

const listsWant = "10 81 100000 0 3 n10 last 0.25 4 36\n"

// TestListsMadeToSize: list_with_capacity and list_filled under both
// backends, for elements that are plain bytes (where a fill with zero
// asks the system for zeroed memory) and for ones that own memory.
func TestListsMadeToSize(t *testing.T) {
	needCC(t)
	src, err := os.ReadFile("testdata/lists.aj")
	if err != nil {
		t.Fatal(err)
	}
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "lists.aj", src)
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	if out, err := exec.Command(compileC(t, c)).CombinedOutput(); err != nil || string(out) != listsWant {
		t.Errorf("C backend: got %q, %v, want %q", out, err, listsWant)
	}
	if _, err := exec.LookPath(clangPath()); err != nil {
		t.Log("no clang: the LLVM backend is not run")
		return
	}
	bc, ll, err := GenerateLLVM(info)
	if err != nil {
		t.Fatalf("the LLVM backend: %v", err)
	}
	if out, err := exec.Command(compileLLVM(t, bc, ll)).CombinedOutput(); err != nil || string(out) != listsWant {
		t.Errorf("LLVM backend: got %q, %v, want %q", out, err, listsWant)
	}
}
