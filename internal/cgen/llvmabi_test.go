package cgen

import (
	"regexp"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

const boolProgram = `
@noinline fn odd(n: u64) -> bool {
    return n & 1 == 1
}

fn main() {
    println(f"{odd(3)}")
}
`

// TestLLVMBoolReturnIsZeroext checks that a function of the IR unit that
// returns a bool says zeroext: the C unit calls it, and the C ABI hands
// a bool back as a byte that is 0 or 1. Without the attribute LLVM may
// leave the byte's other bits as they are, which clang 23 does, and a
// C caller then reads a false as true.
func TestLLVMBoolReturnIsZeroext(t *testing.T) {
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "/src/prog.dx", []byte(boolProgram))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	_, ll, err := GenerateLLVM(info)
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`(?m)^define (internal )?zeroext i1 @ll_\S*odd\(`).MatchString(ll) {
		t.Errorf("odd is not defined as returning zeroext i1:\n%s", regexp.MustCompile(`(?m)^define .*odd.*$`).FindString(ll))
	}
	if m := regexp.MustCompile(`(?m)^define (internal )?i1 @.*$`).FindString(ll); m != "" {
		t.Errorf("a function returns a bare i1: %s", m)
	}
}
