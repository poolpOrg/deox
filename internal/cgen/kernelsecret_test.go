package cgen

import (
	"os"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/types"
)

// TestKernelSecretArgumentRefused holds the program TestKernelEnvWiped
// ran, a group kernel given a @c struct of @secret words on gpu.cpu(),
// to the checker's refusal (#1636): a secret is never a kernel's
// argument, so the environment wipe that test held is gone.
func TestKernelSecretArgumentRefused(t *testing.T) {
	src, err := os.ReadFile("testdata/kernel_secret_arg.dx")
	if err != nil {
		t.Fatal(err)
	}
	_, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "kernel_secret_arg.dx", src)
	found := false
	for _, e := range errs {
		if strings.Contains(e.Error(), "k is a K, which holds a secret, and a secret is never a kernel's argument") {
			found = true
		}
	}
	if !found {
		t.Fatalf("the checker does not refuse the kernel's secret argument: %v", errs)
	}
}

// TestKernelNoSecretAsserts holds the generator's own assertion
// (kernelNoSecret) to failing on a parameter that holds a secret, which
// no checked kernel has: the signature is a plain function's.
func TestKernelNoSecretAsserts(t *testing.T) {
	src := "@c struct K {\n    @secret\n    a: u64\n}\n\nfn plain(i: int, n: u32, out: mut []u32) { }\n\nfn secret(i: int, k: K, out: mut []u32) { }\n\nfn lanes(i: int, ks: []Secret[u32]) { }\n\nfn main() { }\n"
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "assert.dx", []byte(src))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs)
	}
	sigs := map[string]*types.Signature{}
	for _, ds := range info.Decls {
		for _, d := range ds {
			if d.Func != nil {
				sigs[d.Func.Name()] = d.Func.Sig
			}
		}
	}
	if err := kernelNoSecret("plain", sigs["plain"]); err != nil {
		t.Errorf("plain: %v", err)
	}
	for _, name := range []string{"secret", "lanes"} {
		if err := kernelNoSecret(name, sigs[name]); err == nil || !strings.Contains(err.Error(), "holds a secret") {
			t.Errorf("%s: kernelNoSecret = %v, want an error", name, err)
		}
	}
}
