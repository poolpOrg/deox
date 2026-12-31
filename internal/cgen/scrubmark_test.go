package cgen

import (
	"fmt"
	"os"
	"path/filepath"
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

@nopanic fn low(x: u8) -> u8 => x & 1

fn main() {
    let c = mk("a")
    println(f"{c.name} {low(3)}")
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
var runtimeExtern = regexp.MustCompile(`extern\s+(__thread\s+)?(?:const\s+)?([A-Za-z_]\w*)\s*(\*?)\s*(dx_\w+)\s*;`)

// irDeclared is a runtime global's declaration in the backend's Go
// source, "@dx_NAME = external ...".
var irDeclared = regexp.MustCompile(`"@(dx_\w+) = external`)

// irExtern is the IR's declaration of an external global.
var irExtern = regexp.MustCompile(`(?m)^@(dx_\w+) = external (?:hidden )?(thread_local )?(?:global|constant) (\S+)$`)

// TestRuntimeGlobalWidths holds every runtime global the LLVM backend
// declares, on every target it builds for, to the width of its C
// declaration in the runtime's headers (#1629): a uintptr_t an address
// wide, a uint64_t 64 bits, a pointer a ptr. The scrub's mark, an i64 to
// a 32-bit uintptr_t, was such a mismatch, which wrote over its
// neighbour on every 32-bit target; nothing compared the two sides. A
// runtime global the headers do not declare fails too.
func TestRuntimeGlobalWidths(t *testing.T) {
	// What a target's C sees: deox.h for a hosted runtime, deox_free.h
	// for the freestanding one that wasm and none build with; each with
	// its C type and whether it is __thread, which a name can be in one
	// and not the other (dx_scrub_low).
	type cdecl struct {
		ctype string
		tls   bool
	}
	read := func(headers ...string) map[string]cdecl {
		decls := map[string]cdecl{}
		for _, h := range headers {
			src, err := os.ReadFile(h)
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range runtimeExtern.FindAllStringSubmatch(string(src), -1) {
				d := cdecl{ctype: m[2], tls: m[1] != ""}
				if m[3] == "*" {
					d.ctype = "ptr"
				}
				decls[m[4]] = d
			}
		}
		return decls
	}
	hosted := read("runtime/deox_core.h", "runtime/deox.h")
	free := read("runtime/deox_core.h", "runtime/deox_free.h")
	// The runtime globals the backend can declare, from its own source:
	// each must be seen on some target, so that none goes unchecked.
	required := map[string]bool{}
	gens, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range gens {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range irDeclared.FindAllStringSubmatch(string(src), -1) {
			required[m[1]] = true
		}
	}
	if len(required) < 4 {
		t.Fatalf("only %d runtime globals found in the backend's source: the scan no longer reads it", len(required))
	}
	// The proven-ops guard's counter (#2473) is not a runtime global: the
	// C unit's prologue declares it (provenGuardPrologue), and only under
	// $DEOX_PROVEN_GUARD=1, so the sweep, built without the guard, never
	// sees it. It is held to the prologue's C type at the end, with the
	// guard on.
	guard := map[string]cdecl{"dx_proven_ran": {ctype: "uint64_t"}}
	for name := range guard {
		delete(required, name)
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
		decls := hosted
		if tg.FreeRuntime() {
			decls = free
		}
		for _, m := range irExtern.FindAllStringSubmatch(ll, -1) {
			name, tls, ir := m[1], m[2] != "", m[3]
			if strings.HasPrefix(ir, "[") {
				continue // an array whose length the IR does not know: the coverage counters
			}
			seen[name] = true
			d, ok := decls[name]
			if !ok {
				t.Errorf("%s: @%s is declared %s in the IR and nowhere in the runtime's headers", tgt, name, ir)
				continue
			}
			if want := width(d.ctype, tg.PointerBits()); ir != want {
				t.Errorf("%s: @%s is %s in the IR, and %s (%s) in the runtime", tgt, name, ir, d.ctype, want)
			}
			if tls != d.tls {
				t.Errorf("%s: @%s is thread_local %v in the IR, and __thread %v in the runtime", tgt, name, tls, d.tls)
			}
		}
	}
	// Every runtime global the backend can declare is declared on some
	// target: an empty sweep would pass every target unseen.
	for name := range required {
		if !seen[name] {
			t.Errorf("no target's IR declares @%s: the test no longer sees what it checks", name)
		}
	}
	// The guard's globals, with the guard on, on a 32-bit target, a
	// 64-bit one and a freestanding one: the IR's width is the
	// prologue's C type, which the C unit declares.
	t.Setenv("DEOX_PROVEN_GUARD", "1")
	const guarded = "fn shr(x: u32, n: u32) -> u32 => x >> (n & 31)\n\nfn main() {\n    println(f\"{shr(8, 1)}\")\n}\n"
	for _, tgt := range []string{"linux/386", "linux/amd64", "none-cortexm33/arm"} {
		tg, err := target.Parse(tgt)
		if err != nil {
			t.Fatal(err)
		}
		info, errs := checker.Check(checker.Config{StdRoot: "../../std", Target: tg}, "guard.dx", []byte(guarded))
		if len(errs) > 0 {
			t.Fatalf("%s: check: %v", tgt, errs[0])
		}
		c, ll, err := GenerateLLVM(info)
		if err != nil {
			t.Fatalf("%s: %v", tgt, err)
		}
		irs := map[string]string{}
		for _, m := range irExtern.FindAllStringSubmatch(ll, -1) {
			irs[m[1]] = m[3]
		}
		for name, d := range guard {
			if !strings.Contains(c, " "+d.ctype+" "+name+";") {
				t.Errorf("%s: the guard's C unit does not declare %s %s", tgt, d.ctype, name)
			}
			ir, ok := irs[name]
			if !ok {
				t.Errorf("%s: under the guard the IR does not declare @%s", tgt, name)
				continue
			}
			if want := width(d.ctype, tg.PointerBits()); ir != want {
				t.Errorf("%s: @%s is %s in the IR, and %s (%s) in the guard's prologue", tgt, name, ir, d.ctype, want)
			}
		}
	}
}

// TestRuntimeGlobalsHidden holds every runtime global the IR declares
// to hidden visibility, in a program and in a library build (#1655):
// the runtime is linked into the same image, so LLVM reads them
// directly and not through the GOT, which cost an instruction in every
// prologue of a PIE; and a c-shared library, loaded beside another with
// a runtime of its own (TestCShared), reaches its own.
func TestRuntimeGlobalsHidden(t *testing.T) {
	const lib = `struct Keys {
    @secret k: [4]u64
}

fn mk() -> Keys => Keys{ k: [4]u64{} }

fn twice(n: int) -> int {
    if n == 0 { return 0 }
    return 2 + twice(n - 1)
}

@export("lib_twice")
fn api(n: int) -> int {
    let k = mk()
    return twice(n) + (k.k[0] as int)
}
`
	for _, c := range []struct {
		name, target, src string
		library           bool
	}{
		{"program", "linux/amd64", scrubMarkSource, false},
		{"library", "linux/amd64", lib, true},
		{"program_wasi", "wasi/wasm32", scrubMarkSource, false},
		{"program_riscv32", "none-esp32c3/riscv32", scrubMarkSource, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			tg, err := target.Parse(c.target)
			if err != nil {
				t.Fatal(err)
			}
			info, errs := checker.Check(checker.Config{StdRoot: "../../std", Target: tg}, "hidden.dx", []byte(c.src))
			if len(errs) > 0 {
				t.Fatalf("check: %v", errs[0])
			}
			info.Library = c.library
			_, ll, err := GenerateLLVM(info)
			if err != nil {
				t.Fatal(err)
			}
			n := 0
			for _, line := range strings.Split(ll, "\n") {
				if !strings.HasPrefix(line, "@dx_") || !strings.Contains(line, " = external ") {
					continue
				}
				n++
				if !strings.Contains(line, " = external hidden ") {
					t.Errorf("%s: not hidden", line)
				}
			}
			if n == 0 {
				t.Fatalf("no runtime global declared: the stack check is gone, and the test shows nothing")
			}
		})
	}
}
