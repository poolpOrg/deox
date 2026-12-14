package cgen

import (
	"fmt"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/target"
)

// scrubMarkSource has a function that holds a secret, whose body marks
// how far down the stack a secret has been (scrub.go, scrubMark).
const scrubMarkSource = `struct Keys {
    @secret k: [4]u64
}

struct Cipher {
    keys: Keys
    name: string
}

fn mk(name: string) -> Cipher => Cipher{ keys: Keys{ k: [4]u64{} }, name: name }

fn main() {
    let c = mk("a")
    println(c.name)
}
`

// TestScrubMarkWidth holds the LLVM backend's scrub mark, dx_scrub_low,
// to the runtime's width, a uintptr_t, on every kind of target: 64 bits
// on a 64-bit one, 32 on riscv32, arm and wasm32. Written as 64 bits on
// a 32-bit target its upper half went over the word after it, dx_pads on
// the freestanding runtime, and a panic's chain of cleanups was lost
// (#1629; cmd/deox's TestRV32VirtBlink runs the program on a board).
func TestScrubMarkWidth(t *testing.T) {
	for _, c := range []struct {
		target string
		bits   int
	}{
		{"linux/amd64", 64},
		{"none/riscv64", 64},
		{"none-esp32c3/riscv32", 32},
		{"none-cortexm33/arm", 32},
		{"wasi/wasm32", 32},
	} {
		t.Run(strings.ReplaceAll(c.target, "/", "_"), func(t *testing.T) {
			tg, err := target.Parse(c.target)
			if err != nil {
				t.Fatal(err)
			}
			info, errs := checker.Check(checker.Config{StdRoot: "../../std", Target: tg}, "mark.dx", []byte(scrubMarkSource))
			if len(errs) > 0 {
				t.Fatalf("check: %v", errs[0])
			}
			_, ll, err := GenerateLLVM(info)
			if err != nil {
				t.Fatal(err)
			}
			want := fmt.Sprintf("global i%d", c.bits)
			decl := ""
			for _, line := range strings.Split(ll, "\n") {
				if strings.HasPrefix(line, "@dx_scrub_low = ") {
					decl = line
				}
			}
			if decl == "" {
				t.Fatalf("no dx_scrub_low in the IR: the function no longer scrubs, and the test shows nothing")
			}
			if !strings.HasSuffix(decl, want) {
				t.Errorf("%s, want %s", decl, want)
			}
			if c.bits == 32 && strings.Contains(ll, "i64 %") && strings.Contains(ll, "ptr @dx_scrub_low") {
				for _, line := range strings.Split(ll, "\n") {
					if strings.Contains(line, "@dx_scrub_low") && strings.Contains(line, "i64") {
						t.Errorf("a 64-bit access of the 32-bit mark: %s", strings.TrimSpace(line))
					}
				}
			}
		})
	}
}
