package cgen

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/target"
)

// TestFreeLeafBudget: a freestanding target's leaf budget is 256 bytes
// under the hosted one, for what an interrupt's entry saves on the
// stack it interrupts (#2447). std/crypto/aes's load, whose bound is
// 8,064 bytes, goes unchecked on linux/amd64 and wasi/wasm32, and is
// checked on the Cortex-M33 and riscv32.
func TestFreeLeafBudget(t *testing.T) {
	const fn = "dxe_crypto_aes_f_load"
	for _, c := range []struct {
		tg        string
		unchecked bool
	}{
		{"linux/amd64", true},
		// wasm takes no interrupt on a context's stack: the hosted
		// budget (main's review).
		{"wasi/wasm32", true},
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
			t.Errorf("%s: %s unchecked %v (need %d), want %v: the budget is %d there", c.tg, fn, got, need, c.unchecked, map[bool]int{true: leafBudget, false: FreeLeafBudget}[c.unchecked])
		}
		if c.unchecked && (need <= FreeLeafBudget || need > leafBudget) {
			t.Errorf("%s: %s's need is %d, want between %d and %d for this row to hold the difference", c.tg, fn, need, FreeLeafBudget, leafBudget)
		}
	}
}

// TestFreeNoPanicNoinline: a @nopanic function's body that a checked
// caller calls is kept out of that caller (noinline) when its need is
// over the target's leaf budget, so that its frame is not taken in the
// caller's prologue before the check of its bound. On a none target the
// threshold is FreeLeafBudget: a need between it and the hosted budget
// is noinline there, and inlined on linux/amd64 (#2447, main's review).
func TestFreeNoPanicNoinline(t *testing.T) {
	src := func(n int) []byte {
		// big, which main calls, and probe, the same body exported, whose
		// bound StackBounds lists: an export stays in the C unit, and is
		// called from IR through a bridge.
		body := fmt.Sprintf("(x: u64) -> u64 {\n    let mut a = [%d]u8{}\n    a[0] = u8.truncate(x)\n    return a[0] as u64\n}\n", n)
		return []byte("@nopanic\nfn big" + body + "\n@export(\"probe\")\n@nopanic\nfn probe" + body + "\nfn main() {\n    println(f\"{big(3)} {probe(4)}\")\n}\n")
	}
	host, _ := target.Parse("linux/amd64")
	// The array's length whose bound falls between the two budgets.
	n, need := 0, 0
	for k := 16; k < 512 && n == 0; k++ {
		info, errs := checker.Check(checker.Config{StdRoot: "../../std", Target: host}, "m.dx", src(k))
		if len(errs) > 0 {
			t.Fatal(errs[0])
		}
		for _, b := range StackBounds(info) {
			if b.Symbol == "probe" && b.Bytes > FreeLeafBudget && b.Bytes <= leafBudget {
				n, need = k, b.Bytes
			}
		}
	}
	if n == 0 {
		t.Fatal("no array length gives big a bound between the two budgets")
	}
	call := regexp.MustCompile(`call [^\n]*@ll_dxe_main_f_big\([^\n]*\) noinline`)
	for _, c := range []struct {
		tg       string
		noinline bool
	}{
		{"linux/amd64", false},
		{"wasi/wasm32", false},
		{"none-cortexm33/arm", true},
		{"none-esp32c3/riscv32", true},
	} {
		tg, _ := target.Parse(c.tg)
		info, errs := checker.Check(checker.Config{StdRoot: "../../std", Target: tg}, "m.dx", src(n))
		if len(errs) > 0 {
			t.Fatalf("%s: %v", c.tg, errs[0])
		}
		_, ll, err := GenerateLLVM(info)
		if err != nil {
			t.Fatal(err)
		}
		if got := call.MatchString(ll); got != c.noinline {
			t.Errorf("%s: big's bound %d bytes: its call from main noinline %v, want %v", c.tg, need, got, c.noinline)
		}
	}
}
