package gpugen

import (
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/types"
)

// TestGenerateRefusesSecretParameter holds Generate to failing, with an
// internal error, on a function whose parameter holds a secret (#1636):
// the checker refuses it a kernel, so no checked kernel has one, and
// the test hands Generate a plain function's instead.
func TestGenerateRefusesSecretParameter(t *testing.T) {
	src := "fn lanes(i: int, k: Secret[u32], out: mut []u32) { }\n\nfn main() { }\n"
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "secret.dx", []byte(src))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs)
	}
	var fn *types.Func
	for _, ds := range info.Decls {
		for _, d := range ds {
			if d.Func != nil && d.Func.Name() == "lanes" {
				fn = d.Func
			}
		}
	}
	if fn == nil {
		t.Fatal("no function lanes")
	}
	_, err := Generate(info, fn)
	if err == nil || !strings.Contains(err.Error(), "internal: the kernel lanes's parameter k") || !strings.Contains(err.Error(), "holds a secret") {
		t.Fatalf("Generate = %v, want the internal error", err)
	}
}
