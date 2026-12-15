package cgen

import (
	"fmt"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// secretScanControl leaves words of the key's pattern in the frame of a
// plain function, which holds no secret and so is not scrubbed: in the
// deep end of a 512-byte array, a few hundred bytes under main's frame,
// below the frames of scan's own call and inside what the C library's
// calls in sm_scan overwrite before it reads the stack (2,424 bytes,
// #1747). main then asks scan how many it finds in the dead stack.
const secretScanControl = `
@noinline fn stain(b: u64) -> u64 {
    let mut a = [64]u64{}
    for i in 0..8 { a[i] = b | ((i + 1) as u64) }
    // note keeps the address and left reads the words there through a
    // volatile pointer, so that the stores stay: at -O2 the C compiler
    // dropped them for note alone, and for a plain callee that summed
    // them, which it passed the values in registers instead.
    discard note(&a)
    return left(b)
}

// Holds eight words of the key's pattern live while it calls scan, in
// the frame right above the scan's own, and reads them again after:
// scan counts them as live, though the live range now starts at scan's
// caller, not at sm_scan's frame.
@noinline fn near(b: u64) -> u64 {
    // 64 words, as left reads 60 from where note points.
    let mut a = [64]u64{}
    for i in 0..8 { a[i] = b | ((i + 1) as u64) }
    discard note(&a)
    let s = scan(b)
    discard left(b)
    return s / 1000000
}

fn main() {
    let b = seed(0xC0FFEE5E5EC00000 as u64)
    discard stain(b)
    let s = scan(b)
    let n = near(b ^ (0x1000 as u64))
    println(f"dead {s / 1000 % 1000} live {s / 1000000} there {s % 1000} near {n}")
}
`

// TestSecretScanSeesShallowDeadStack is the control sm_scan had none
// of (#1747): what a returned frame left a few hundred bytes under the
// caller is counted as dead stack. The scan copies the 16 KiB under its
// stack pointer before any call; before that, its open, read and sscanf
// overwrote the first 2,424 bytes, and this read 0 in three of the four
// builds under gcc 16 and under clang 23 (all but C at -O0, whose
// frames lie deeper). And the other side of the live range, which
// starts at scan's caller: what that caller holds live across the call,
// right above the scan's own frames, is counted as live. Both backends
// at -O0 and -O2, Linux and macOS, as TestStackScrub.
func TestSecretScanSeesShallowDeadStack(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("the scan needs Linux or macOS (TestStackScrub)")
	}
	if underASan() {
		t.Skip("under AddressSanitizer: the stack is not read (TestStackScrub)")
	}
	needCC(t)
	t.Parallel()
	decls := secretMoveSource[:strings.Index(secretMoveSource, "@noinline fn stage(")]
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "secretscan.dx", []byte(decls+secretScanControl))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	line := regexp.MustCompile(`^dead (\d+) live (\d+) there (\d+) near (\d+)$`)
	check := func(t *testing.T, bin string) {
		out, err := exec.Command(bin).CombinedOutput()
		if err != nil {
			t.Fatalf("run: %v\n%s", err, out)
		}
		m := line.FindStringSubmatch(strings.TrimSpace(string(out)))
		if m == nil {
			t.Fatalf("unexpected output:\n%s", out)
		}
		// The live range starts at scan's caller: the words its caller
		// holds live across the call, right above that, are counted.
		if n, _ := strconv.Atoi(m[4]); n < 8 {
			t.Errorf("of the 8 words a caller holds live across scan, right above the scan's own frames, %d are counted as live (%s)", n, m[0])
		}
		// A ninth word, where one is seen, is a register's spill of one.
		if n, _ := strconv.Atoi(m[1]); n == 0 {
			t.Errorf("the scan finds none of the 8 words a returned frame left a few hundred bytes down (%s): it does not see the first bytes of the dead stack", m[0])
		} else {
			t.Logf("%s", m[0])
		}
	}
	for _, level := range []string{"-O0", "-O2"} {
		t.Run(fmt.Sprintf("c%s", level), func(t *testing.T) {
			t.Parallel()
			c, err := Generate(info)
			if err != nil {
				t.Fatal(err)
			}
			check(t, compileCAt(t, secretScanFlags(level), secretMoveProbe(t, c)))
		})
		t.Run(fmt.Sprintf("llvm%s", level), func(t *testing.T) {
			t.Parallel()
			if _, err := exec.LookPath(clangPath()); err != nil {
				t.Skip("no clang")
			}
			c, ll, err := GenerateLLVM(info)
			if err != nil {
				t.Fatal(err)
			}
			check(t, compileLLVMAt(t, level, secretScanFlags(), secretMoveProbe(t, c), ll))
		})
	}
}
