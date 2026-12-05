package cgen

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/target"
)

// TestCpuInlinedStaysInC holds the LLVM backend's placement of what a
// `@cpu` function inlines (inlinedByCpu): ML-KEM's ntt_groups, @inline and
// reached from ntt_avx2 through ntt_lanes, is defined in the C unit,
// where it inlines into the kernel compiled for AVX2, and not in the IR,
// where the kernel would call it compiled without.
func TestCpuInlinedStaysInC(t *testing.T) {
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	tg, err := target.Parse("linux/amd64")
	if err != nil {
		t.Fatal(err)
	}
	info, errs := checker.CheckDir(checker.Config{StdRoot: std, Target: tg, Test: true}, filepath.Join(std, "crypto/mlkem"))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	c, ll, err := GenerateLLVMTests(info)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"ntt_groups", "inverse_ntt_groups", "mul_acc_groups"} {
		// The package under test is main; its @nopanic body is NAME_np
		// in C (nopanic.go), and would be @ll_NAME in IR.
		if strings.Contains(ll, "define void @ll_dxe_main_f_"+name+"(") {
			t.Errorf("%s is defined in the IR", name)
		}
		if !strings.Contains(c, "dxe_main_f_"+name+"_np(") {
			t.Errorf("%s has no body in the C unit", name)
		}
	}
}
