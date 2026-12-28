package cgen

import (
	"fmt"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// scrubWideSource has a secret holder whose own frame is three times the
// scrub's slack: holder keeps a 3 KiB array, and calls stain, which
// holds no secret and leaves 32 words of a pattern in its frame, under
// holder's. The scrub's mark must be holder's stack pointer, the bottom
// of its frame, for the wipe to reach stain's words: a mark at the
// frame's top (__builtin_frame_address, the old fallback where the
// compiler has no __builtin_stack_address) is 3 KiB above them, past
// the slack (#1464). seed, stain and probe are generic, so that both
// backends emit them in C, where the test puts its own bodies in.
const scrubWideSource = `pub fn seed[T: numeric](x: T) -> T {
    return x
}

pub fn stain[T: numeric](x: T) -> T {
    return x
}

pub fn probe[T: numeric](x: T) -> T {
    return x
}

fn holder(s: u64) -> Secret[u64] {
    let k: Secret[u64] = s ^ 0x5ca1ab1e0ddba11
    let mut pad: [384]u64 = [384]u64{}
    pad[(s & 255) as int] = s
    let t = stain(s)
    return k ^ pad[(t & 255) as int]
}

fn derive(s: u64) -> u64 {
    return declassify(holder(s))
}

fn main() {
    let s = seed(0x0123456789abcdef as u64)
    let r = derive(s)
    let left = probe(s)
    println(f"{r} {left}")
}
`

// scrubWideC is the test's C: stain writes the pattern into an array of
// its own frame, out of line so that the frame is under holder's, and
// probe counts the pattern's words in the 16 KiB under its stack
// pointer, copied first into a static array with no call, so that its
// own frame lies over none of them (TestStackScrub, #1747).
const scrubWideC = `
#define SCRUB_WIDE_PATTERN(s) (0xC0FFEE0000000000ULL | ((s) & 0xffff))
__attribute__((noinline)) static uint64_t scrub_wide_stain(uint64_t s) {
	volatile uint64_t m[32];
	for (int i = 0; i < 32; i++) m[i] = SCRUB_WIDE_PATTERN(s);
	uint64_t x = 0;
	for (int i = 0; i < 32; i++) x ^= m[i];
	return x;
}
static uint64_t scrub_wide_snap[2048];
__attribute__((noinline)) static uint64_t scrub_wide_scan(uint64_t s) {
	volatile const uint64_t *w = (volatile const uint64_t *)(DX_SP() - sizeof scrub_wide_snap);
	for (int i = 0; i < 2048; i++) scrub_wide_snap[i] = w[i];
	uint64_t found = 0;
	for (int i = 0; i < 2048; i++) found += scrub_wide_snap[i] == SCRUB_WIDE_PATTERN(s);
	return found;
}
`

// scrubWideProbe puts the test's bodies into seed's, stain's and probe's
// C functions; forced takes DX_SP()'s path for a compiler without
// __builtin_stack_address, and control takes the scrub out.
func scrubWideProbe(t *testing.T, c string, forced, control bool) string {
	t.Helper()
	for _, f := range []struct{ name, body string }{
		{"seed", "volatile uint64_t v = p_x; return v;"},
		{"stain", "return scrub_wide_stain(p_x);"},
		{"probe", "return scrub_wide_scan(p_x);"},
	} {
		re := regexp.MustCompile(`(?m)^(static [^\n;]*\bdxf_` + f.name + `__[^\n;]*\(dx_u64 p_x\)) \{\n(?:[^\n]*\n)*?\}\n`)
		if !re.MatchString(c) {
			t.Fatalf("no C function for %s", f.name)
		}
		c = re.ReplaceAllString(c, "$1 { "+f.body+" }\n")
	}
	at := strings.Index(c, "\nstatic ")
	c = c[:at] + "\n" + scrubWideC + c[at:]
	if control {
		c = strings.ReplaceAll(c, "DX_SCRUB_LEAVE();", "(void)scrub_outer_;")
	}
	if forced {
		c = "#define DX_NO_STACK_ADDRESS 1\n" + c
	}
	return c
}

// TestStackScrubWideFrame holds the scrub's mark to the stack pointer
// of a secret holder whose frame is wider than the slack (#1464): the
// pattern its callee leaves under it is gone after the scrub, with
// __builtin_stack_address where the compiler has it and with DX_SP()'s
// register read where it does not (forced here by DX_NO_STACK_ADDRESS,
// as a compiler without the builtin takes it), under both backends. The
// control, without the scrub, finds the pattern. Linux and macOS, as
// TestStackScrub.
func TestStackScrubWideFrame(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("the scan needs Linux or macOS (TestStackScrub)")
	}
	if underASan() {
		t.Skip("under AddressSanitizer: the stack below is not read (TestStackScrub)")
	}
	needCC(t)
	t.Parallel()
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "scrubwide.dx", []byte(scrubWideSource))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	const s = 0x0123456789abcdef
	wantR := fmt.Sprint(uint64(s ^ 0x5ca1ab1e0ddba11))
	run := func(t *testing.T, bin string, control bool) {
		t.Helper()
		got, err := exec.Command(bin).CombinedOutput()
		if err != nil {
			t.Fatalf("run: %v\n%s", err, got)
		}
		r, left, ok := strings.Cut(strings.TrimSpace(string(got)), " ")
		if !ok || r != wantR {
			t.Fatalf("got %q, want the result %s", got, wantR)
		}
		switch {
		case control && left == "0":
			t.Errorf("without the scrub, the scan finds none of the pattern: it does not see the stack")
		case !control && left != "0":
			t.Errorf("after the scrub, %s of the 32 words under the wide frame are left", left)
		}
	}
	type mode struct {
		name            string
		forced, control bool
	}
	modes := []mode{{"builtin", false, false}, {"register", true, false}, {"control", false, true}}
	t.Run("c", func(t *testing.T) {
		t.Parallel()
		c, err := Generate(info)
		if err != nil {
			t.Fatal(err)
		}
		if body := funcText(c, "dxe_main_f_holder_sb"); !strings.Contains(body, "DX_SCRUB_MARK();") {
			t.Fatalf("holder's body does not mark the stack:\n%s", body)
		}
		for _, m := range modes {
			t.Run(m.name, func(t *testing.T) {
				run(t, compileC(t, scrubWideProbe(t, c, m.forced, m.control), Links(info)...), m.control)
			})
		}
	})
	t.Run("llvm", func(t *testing.T) {
		t.Parallel()
		if _, err := exec.LookPath(clangPath()); err != nil {
			t.Skip("no clang")
		}
		c, ll, err := GenerateLLVM(info)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range modes {
			t.Run(m.name, func(t *testing.T) {
				run(t, compileLLVM(t, scrubWideProbe(t, c, m.forced, m.control), ll), m.control)
			})
		}
	})
}
