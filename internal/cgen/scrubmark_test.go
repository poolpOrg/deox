package cgen

import (
	"fmt"
	"os"
	"regexp"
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

// runtimeExtern is a runtime global's declaration in its headers:
// extern [__thread] [const] TYPE[ *] NAME;
var runtimeExtern = regexp.MustCompile(`extern\s+(?:__thread\s+)?(?:const\s+)?([A-Za-z_]\w*)\s*(\*?)\s*(dx_\w+)\s*;`)

// irExtern is the IR's declaration of an external global.
var irExtern = regexp.MustCompile(`(?m)^@(dx_\w+) = external (?:thread_local )?(?:global|constant) (\S+)$`)

// TestRuntimeGlobalWidths holds every runtime global the LLVM backend
// declares, on every target it builds for, to the width of its C
// declaration in the runtime's headers (#1629): a uintptr_t an address
// wide, a uint64_t 64 bits, a pointer a ptr. The scrub's mark, an i64 to
// a 32-bit uintptr_t, was such a mismatch, which wrote over its
// neighbour on every 32-bit target; nothing compared the two sides. A
// runtime global the headers do not declare fails too.
func TestRuntimeGlobalWidths(t *testing.T) {
	decls := map[string]string{}
	for _, h := range []string{"runtime/deox_core.h", "runtime/deox.h", "runtime/deox_free.h"} {
		src, err := os.ReadFile(h)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range runtimeExtern.FindAllStringSubmatch(string(src), -1) {
			if m[2] == "*" {
				decls[m[3]] = "ptr"
			} else {
				decls[m[3]] = m[1]
			}
		}
	}
	width := func(ctype string, ptrBits int) string {
		switch ctype {
		case "ptr":
			return "ptr"
		case "uintptr_t", "intptr_t", "size_t":
			return fmt.Sprintf("i%d", ptrBits)
		case "uint64_t", "int64_t":
			return "i64"
		case "uint32_t", "int32_t":
			return "i32"
		case "uint8_t", "int8_t", "bool", "char":
			return "i8"
		}
		return "?" + ctype
	}
	seen := map[string]bool{}
	for _, tgt := range []string{
		"linux/amd64", "linux/arm64", "linux/386", "linux/arm", "linux/riscv64", "darwin/arm64", "freebsd/amd64",
		"none/amd64", "none/arm64", "none/riscv64", "none-esp32c3/riscv32", "none-cortexm33/arm", "none-cortexm0p/arm",
		"wasi/wasm32",
	} {
		tg, err := target.Parse(tgt)
		if err != nil {
			t.Fatal(err)
		}
		info, errs := checker.Check(checker.Config{StdRoot: "../../std", Target: tg}, "mark.dx", []byte(scrubMarkSource))
		if len(errs) > 0 {
			t.Fatalf("%s: check: %v", tgt, errs[0])
		}
		_, ll, err := GenerateLLVM(info)
		if err != nil {
			t.Fatalf("%s: %v", tgt, err)
		}
		for _, m := range irExtern.FindAllStringSubmatch(ll, -1) {
			name, ir := m[1], m[2]
			if strings.HasPrefix(ir, "[") {
				continue // an array whose length the IR does not know: the coverage counters
			}
			seen[name] = true
			ctype, ok := decls[name]
			if !ok {
				t.Errorf("%s: @%s is declared %s in the IR and nowhere in the runtime's headers", tgt, name, ir)
				continue
			}
			if want := width(ctype, tg.PointerBits()); ir != want {
				t.Errorf("%s: @%s is %s in the IR, and %s (%s) in the runtime", tgt, name, ir, ctype, want)
			}
		}
	}
	// The program reaches the stack check and the scrub on some target
	// at least: an empty sweep would pass every target unseen.
	for _, name := range []string{"dx_scrub_low", "dx_stack_mask", "dx_stack_limit"} {
		if !seen[name] {
			t.Errorf("no target's IR declares @%s: the test no longer sees what it checks", name)
		}
	}
}
