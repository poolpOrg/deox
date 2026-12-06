package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/cgen"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/target"
	"github.com/poolpOrg/deox/internal/wasmbuild"
)

// layout32Src states wasm32's C layout of three @c structs with
// pointers, a c_size_t and a C function pointer among their fields:
// four bytes each, where size and the 64-bit numbers stay eight.
const layout32Src = `import "ffi"

@c @size(16) struct Node {
    @offset(0) next: *Node
    @offset(4) val: ffi.c_int
    @offset(8) wide: i64
}

@c @size(24) struct Buf {
    @offset(0) data: *ffi.c_void
    @offset(4) len: ffi.c_size_t
    @offset(8) cap: u64
    @offset(16) done: extern "c" fn(*ffi.c_void) -> ffi.c_int
    @offset(20) flags: u8
}

@c @size(8) struct Pair {
    @offset(0) a: *Node
    @offset(4) b: *Buf
}

fn done(p: *ffi.c_void) -> ffi.c_int {
    discard p
    return 0 as ffi.c_int
}

fn main() {
    unsafe {
        let n = Node{ next: nil, val: 1 as ffi.c_int, wide: 2 }
        let b = Buf{ data: nil, len: 3 as ffi.c_size_t, cap: 4, done: done, flags: 5 }
        let p = Pair{ a: nil, b: nil }
        println(f"{n.val} {b.len} {p.a == nil}")
    }
}
`

// layout32Asserts hold the C compiler to the same figures.
var layout32Asserts = []string{
	"sizeof(dxt_Node) == 16", "offsetof(dxt_Node, m_val) == 4", "offsetof(dxt_Node, m_wide) == 8",
	"sizeof(dxt_Buf) == 24", "offsetof(dxt_Buf, m_len) == 4", "offsetof(dxt_Buf, m_cap) == 8", "offsetof(dxt_Buf, m_done) == 16", "offsetof(dxt_Buf, m_flags) == 20",
	"sizeof(dxt_Pair) == 8", "offsetof(dxt_Pair, m_b) == 4",
}

// TestLayout32 checks the layout of a 32-bit target (docs/targets.md,
// step 6): the checker holds @size and @offset to wasm32's figures,
// which a 64-bit target's check refuses with its own, and clang, given
// the C the backend writes for wasm32, agrees with each of them.
func TestLayout32(t *testing.T) {
	std, _ := filepath.Abs("../../std")
	wasm := target.Target{OS: "wasi", Arch: "wasm32"}
	info, errs := checker.Check(checker.Config{StdRoot: std, Target: wasm}, "layout32.dx", []byte(layout32Src))
	if len(errs) > 0 {
		t.Fatalf("check for %s: %v", wasm, errs[0])
	}
	if _, errs := checker.Check(checker.Config{StdRoot: std, Target: target.Target{OS: "linux", Arch: "amd64"}}, "layout32.dx", []byte(layout32Src)); len(errs) == 0 || !strings.Contains(errs[0].Msg, "Node is 24 bytes as C lays it out") {
		t.Errorf("a 64-bit target took wasm32's layout: %v", errs)
	}
	wasmReady(t)
	c, err := cgen.Generate(info)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range layout32Asserts {
		c += "_Static_assert(" + a + ", \"" + a + "\");\n"
	}
	out := filepath.Join(t.TempDir(), "layout32.wasm")
	if err := wasmbuild.Build(wasmbuild.Options{C: c, Out: out, Clang: os.Getenv("DEOX_CLANG")}); err != nil {
		t.Errorf("clang does not lay the structs out as the checker does: %v", err)
	}
}

// layout386Src states i386's layout of a @c struct: a u64 after a u32
// at byte 4, where every other target puts it at 8, since the i386
// System V ABI aligns the 8-byte numbers to 4 in a struct (step 9).
const layout386Src = `import "ffi"

@c @size(20) struct Stamp {
    @offset(0) tag: u32
    @offset(4) when: u64
    @offset(12) scale: f64
}

fn main() {
    let s = Stamp{ tag: 1, when: 2, scale: 0.5 }
    println(f"{s.tag} {s.when} {s.scale}")
}
`

// TestLayout386 checks that the checker takes i386's figures for
// linux/386, and amd64's for linux/amd64; and that clang, for i686,
// lays the same C struct out so.
func TestLayout386(t *testing.T) {
	std, _ := filepath.Abs("../../std")
	if _, errs := checker.Check(checker.Config{StdRoot: std, Target: target.Target{OS: "linux", Arch: "386"}}, "stamp.dx", []byte(layout386Src)); len(errs) > 0 {
		t.Errorf("linux/386: %v", errs[0])
	}
	if _, errs := checker.Check(checker.Config{StdRoot: std, Target: target.Target{OS: "linux", Arch: "amd64"}}, "stamp.dx", []byte(layout386Src)); len(errs) == 0 || !strings.Contains(errs[0].Msg, "Stamp is 24 bytes as C lays it out") {
		t.Errorf("linux/amd64 took i386's layout: %v", errs)
	}
	if _, err := exec.LookPath("clang"); err != nil {
		t.Skip("no clang")
	}
	src := "#include <stddef.h>\n#include <stdint.h>\nstruct Stamp { uint32_t tag; uint64_t when; double scale; };\n" +
		"_Static_assert(sizeof(struct Stamp) == 20 && offsetof(struct Stamp, when) == 4 && offsetof(struct Stamp, scale) == 12, \"i386\");\n"
	cmd := exec.Command("clang", "--target=i686-linux-gnu", "-ffreestanding", "-fsyntax-only", "-x", "c", "-")
	cmd.Stdin = strings.NewReader(src)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("clang for i686 lays the struct out otherwise: %v\n%s", err, out)
	}
}
