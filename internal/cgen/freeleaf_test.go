package cgen

import (
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/target"
)

// TestFreeLeafBudget: a freestanding target's leaf budget is 256 bytes
// under the hosted one, for what an interrupt's entry saves on the
// stack it interrupts (#2447). std/crypto/aes's load, whose bound is
// 8,064 bytes, goes unchecked on linux/amd64 and is checked on the
// Cortex-M33 and riscv32.
func TestFreeLeafBudget(t *testing.T) {
	const fn = "dxe_crypto_aes_f_load"
	for _, c := range []struct {
		tg        string
		unchecked bool
	}{
		{"linux/amd64", true},
		{"none-cortexm33/arm", false},
		{"none-esp32c3/riscv32", false},
	} {
		tg, err := target.Parse(c.tg)
		if err != nil {
			t.Fatal(err)
		}
		src := []byte("import \"crypto/aes\"\n\nfn main() {\n    let c = aes.new(\"0123456789abcdef\") or panic(\"key\")\n    let b = c.encrypt_block(\"0123456789abcdef\") or panic(\"block\")\n    println(f\"{b.len()}\")\n}\n")
		info, errs := checker.Check(checker.Config{StdRoot: "../../std", Target: tg}, "m.dx", src)
		if len(errs) > 0 {
			t.Fatalf("%s: %v", c.tg, errs[0])
		}
		need := -1
		leafSink = func(name string, n int) {
			if name == fn {
				need = n
			}
		}
		_, err = Generate(info)
		leafSink = nil
		if err != nil {
			t.Fatal(err)
		}
		if got := need >= 0; got != c.unchecked {
			t.Errorf("%s: %s unchecked %v (need %d), want %v: the budget is %d there", c.tg, fn, got, need, c.unchecked, map[bool]int{true: leafBudget, false: freeLeafBudget}[c.unchecked])
		}
		if c.unchecked && (need <= freeLeafBudget || need > leafBudget) {
			t.Errorf("%s: %s's need is %d, want between %d and %d for this row to hold the difference", c.tg, fn, need, freeLeafBudget, leafBudget)
		}
	}
}
