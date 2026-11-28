package cgen

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// TestLLVMFrameReuse checks that the frame the LLVM backend gives a
// function grows with what stays live, not with every statement: a
// string literal passed by address, the builder of an f-string and the
// temporaries of an `or return` fallback give their slots back once
// their statement is over. Each used to keep its slot for the whole
// function, and the evaluator of a counted-box Lisp, full of all three,
// overflowed its stack where the C build did not.
func TestLLVMFrameReuse(t *testing.T) {
	small, large := pickFrame(t, 4), pickFrame(t, 16)
	// What each round leaves live is its handle and the handle's flag.
	if per := (large - small) / 12; per > 16 {
		t.Errorf("pick's frame grows by %d bytes a round (%d for 4 rounds, %d for 16): slots are not reused", per, small, large)
	}
}

// pickFrame returns the frame size of a function of n rounds, each
// comparing a literal, taking a handle with an `or return` whose
// fallback formats an f-string, and reading the handle.
func pickFrame(t *testing.T, n int) int {
	t.Helper()
	var b strings.Builder
	b.WriteString(`struct Box {
    n: int
}

fn get(xs: List[ref Box], i: size) -> Option[ref Box] {
    return match xs.get(i) {
        Some(x) => Some(x.copy())
        None    => None
    }
}

fn fail(msg: own string) -> int { return msg.len() as int }

@noinline fn pick(name: string, xs: List[ref Box]) -> int {
`)
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "    if name == \"word%d\" { return %d }\n", i, i)
		fmt.Fprintf(&b, "    let b%d = get(xs, %d) or return fail(f\"no box %d for {name}\")\n", i, i, i)
		fmt.Fprintf(&b, "    if b%d.n < 0 { return -1 }\n", i)
	}
	fmt.Fprintf(&b, `    return %d
}

fn main() {
    let mut xs = List[ref Box]()
    for i in 0..3 { xs.push(ref Box{ n: i }) }
    print(f"{pick("word3", xs)} {pick("other", xs)}")
}
`, n)
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "frame.dx", []byte(b.String()))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	_, ll, err := GenerateLLVM(info)
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?s)define [^\n]*main_f_pick\(.*?\n\t%frame = alloca \[(\d+) x i8\]`).FindStringSubmatch(ll)
	if m == nil {
		t.Fatalf("no frame for pick in the IR")
	}
	size, _ := strconv.Atoi(m[1])
	return size
}
