package cgen

import (
	"os/exec"
	"regexp"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// onexitLeafSource has onexits in functions that cannot panic, which
// go without a frame, a pad and a stack check (leaf.go), next to one
// whose index the checker does not prove, which keeps all three.
const onexitLeafSource = `import "crypto/subtle"

// Cannot panic: the onexit runs at the exit, inline.
@noinline fn quiet(x: u8) -> int {
    let mut a = [64]u8{}
    onexit subtle.wipe(&a)
    a[0] = x
    return a[0] as int
}

// An exit before an onexit does not run it; two run last first.
@noinline fn early(x: int, n: mut u64) -> int {
    if x > 5 { return 1 }
    onexit { n = (n << 4) | 1 }
    if x > 2 { return 2 }
    onexit { n = (n << 4) | 2 }
    return 3
}

// The index may be out of range: a panic unwinds through the pad,
// which runs the onexit.
@noinline fn loud(a: [4]u8, i: int, n: mut u64) -> u8 {
    onexit { n = n | 1 }
    return a[i]
}

fn main() {
    println(f"quiet {quiet(7)}")
    for x in [7, 3, 0] {
        let mut n: u64 = 0
        let r = early(x, &n)
        println(f"early {x}: {r} {n}")
    }
    let a: [4]u8 = [1, 2, 3, 4]
    let mut n: u64 = 0
    println(f"loud {loud(a, 2, &n)} {n}")
    n = 0
    onexit println(f"unwound {n}")
    println(f"loud {loud(a, 9, &n)}")
}
`

// frameArmed is an onexit's flag in the frame the IR's handler reads.
var frameArmed = regexp.MustCompile(`%armed\.[0-9]+ = getelementptr inbounds i8, ptr %frame`)

// TestOnexitLeaf checks, in both backends, that an onexit in a function
// the checker infers cannot panic costs no frame, pad or stack check,
// that one in a function that can keeps them, and that both run where
// they should: at each exit past them, in reverse order, and during
// the unwind of a panic.
func TestOnexitLeaf(t *testing.T) {
	needCC(t)
	t.Parallel()
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "onexitleaf.dx", []byte(onexitLeafSource))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	const want = "quiet 7\nearly 7: 1 0\nearly 3: 2 1\nearly 0: 3 33\nloud 3 1\n"
	run := func(t *testing.T, bin string) {
		got, err := exec.Command(bin).CombinedOutput()
		if err == nil {
			t.Fatalf("the out of range index did not panic:\n%s", got)
		}
		if !strings.HasPrefix(string(got), want) || !strings.Contains(string(got), "unwound 1\n") {
			t.Errorf("got:\n%s\nwant it to start with:\n%sand to say \"unwound 1\"", got, want)
		}
	}
	t.Run("c", func(t *testing.T) {
		t.Parallel()
		c, err := Generate(info)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"quiet", "early"} {
			body := funcText(c, " dxe_main_f_"+name)
			if body == "" {
				t.Fatalf("no %s in the C", name)
			}
			for _, not := range []string{"DX_PAD_PUSH", "DX_STACK_CHECK", "f_ = {}"} {
				if strings.Contains(body, not) {
					t.Errorf("%s cannot panic and has %s:\n%s", name, not, body)
				}
			}
		}
		if body := funcText(c, " dxe_main_f_loud"); !strings.Contains(body, "DX_PAD_PUSH") || !strings.Contains(body, "DX_STACK_CHECK") {
			t.Errorf("loud can panic and has no pad or no check:\n%s", body)
		}
		run(t, compileC(t, c, Links(info)...))
	})
	t.Run("llvm", func(t *testing.T) {
		t.Parallel()
		if _, err := exec.LookPath(clangPath()); err != nil {
			t.Skip("no clang")
		}
		bc, ll, err := GenerateLLVM(info)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"quiet", "early"} {
			body := funcText(ll, "@ll_dxe_main_f_"+name)
			if body == "" {
				t.Fatalf("no %s in the IR", name)
			}
			for _, not := range []string{"dx_pad_push", "%pad.slot", "dx_stack_overflow", "store ptr @llu_"} {
				if strings.Contains(body, not) {
					t.Errorf("%s cannot panic and has %s:\n%s", name, not, body)
				}
			}
			if frameArmed.MatchString(body) {
				t.Errorf("%s keeps its onexit flag in the frame:\n%s", name, body)
			}
		}
		// A pad, pushed by a call or inline (llvm3.go, padSlotAsm).
		if body := funcText(ll, "@ll_dxe_main_f_loud"); !strings.Contains(body, "dx_pad_push") && !strings.Contains(body, "%pad.slot") {
			t.Errorf("loud can panic and has no pad:\n%s", body)
		}
		run(t, compileLLVM(t, bc, ll, Links(info)...))
	})
}
