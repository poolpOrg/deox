package cgen

import (
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/framesplit"
)

// TestNopanicMarksRead: in cgen's own text, release and -g, C and IR,
// the split reads a mark for each @nopanic body the program has, and
// each unit's first line says how many (#2451, asm's review). The marks
// were counted only at their exact line, so a mark written one tab or
// one space off (gen.go's prologue "\t\t", llvm.go's ";  ") was read as
// none, every body went unchecked, and every test passed: here the
// count comes from the program, and with such a drift the split reads
// none of them and framesplit's check of the unit's line refuses it.
// The program has five bodies: a, b and r, and pick's two instances.
// The LLVM backend writes a, b and r as IR and pick's instances in C.
func TestNopanicMarksRead(t *testing.T) {
	src := []byte(`@nopanic
fn a(x: int) -> int => int.wrapping_add(x, 1)

@nopanic
fn b(x: int) -> int => a(x)

@nopanic @bound(3)
fn r(x: int) -> int {
    if x <= 0 { return 0 }
    return r(int.wrapping_sub(x, 1))
}

@nopanic
pub fn pick[T: copyable + nopanic](x: T, y: T, first: bool) -> T {
    if first { return x }
    return y
}

fn main() {
    println(f"{b(1)} {r(2)} {pick(1, 2, true)} {pick(3 as u8, 4 as u8, false)}")
}
`)
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "marks.dx", src)
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	read := func(what, text string, want int) {
		t.Helper()
		if n := framesplit.CountMarks(text); n != want {
			t.Errorf("%s: the split reads %d marks, want %d", what, n, want)
		}
		if err := framesplit.MeasuredNeeds(nil, text); err != nil {
			t.Errorf("%s: %v", what, err)
		}
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatal(err)
	}
	read("C", c, 5)
	units, err := GenerateDebug(info)
	if err != nil {
		t.Fatal(err)
	}
	total := 0
	for _, u := range units {
		total += framesplit.CountMarks(u.C)
		read("C -g, unit "+u.File, u.C, framesplit.CountMarks(u.C))
	}
	if total != 5 {
		t.Errorf("C -g: the split reads %d marks over the units, want 5", total)
	}
	bc, ll, err := GenerateLLVM(info)
	if err != nil {
		t.Fatal(err)
	}
	read("LLVM's C", bc, 2)
	read("IR", ll, 3)
	bc, ll, _, err = GenerateLLVMDebug(info)
	if err != nil {
		t.Fatal(err)
	}
	read("LLVM's C -g", bc, 2)
	read("IR -g", ll, 3)
	// A unit whose first line says it has bodies, but whose marks the
	// split cannot read, as one written a tab off, is refused, not read
	// as a unit without any.
	for _, drift := range []struct{ what, text, from, to string }{
		{"C", c, "\n\t/* " + framesplit.NeedMark, "\n\t\t/* " + framesplit.NeedMark},
		{"IR", ll, "\n\t; /* " + framesplit.NeedMark, "\n\t;  /* " + framesplit.NeedMark},
	} {
		off := strings.ReplaceAll(drift.text, drift.from, drift.to)
		if framesplit.CountMarks(off) != 0 {
			t.Fatalf("%s: the drift left marks", drift.what)
		}
		if err := framesplit.MeasuredNeeds(nil, off); err == nil {
			t.Errorf("%s, every mark one character off: read as no body, want the unit refused", drift.what)
		}
	}
}
