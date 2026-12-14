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

// scrubChainLen is how many secrets scrubSource keeps live at once:
// more than either architecture has registers, so that the compiler
// spills them to the frame.
const scrubChainLen = 48

// scrubSource is a program whose chain computes scrubChainLen secrets,
// each from the one before, and folds them in the other order, so that
// all of them are live together; derive declassifies the result. seed
// and probe are generic, so that both backends emit them in C, where
// the test puts its own bodies in: seed a value the C compiler cannot
// fold, probe a scan of the stack below the caller's frame.
func scrubSource() string {
	var b strings.Builder
	b.WriteString("fn seed[T: numeric](x: T) -> T {\n    return x\n}\n\n")
	b.WriteString("fn probe[T: numeric](x: T) -> T {\n    return x\n}\n\n")
	b.WriteString("fn step(k: Secret[u64]) -> Secret[u64] {\n    return u64.wrapping_add(u64.wrapping_mul(k, 0x9e3779b97f4a7c15), 1)\n}\n\n")
	b.WriteString("fn chain(s: u64) -> Secret[u64] {\n    let k0: Secret[u64] = s ^ 0x5ca1ab1e0ddba11\n")
	for i := 1; i < scrubChainLen; i++ {
		fmt.Fprintf(&b, "    let k%d = step(k%d)\n", i, i-1)
	}
	fmt.Fprintf(&b, "    let mut r = k%d\n", scrubChainLen-1)
	for i := scrubChainLen - 2; i >= 0; i-- {
		fmt.Fprintf(&b, "    r = u64.wrapping_mul(r, 0xff51afd7ed558ccd) ^ k%d\n", i)
	}
	b.WriteString("    return r\n}\n\n")
	b.WriteString("fn derive(s: u64) -> u64 {\n    return declassify(chain(s))\n}\n\n")
	b.WriteString("fn main() {\n    let s = seed(0x0123456789abcdef as u64)\n    let r = derive(s)\n    let left = probe(s)\n    println(f\"{r} {left}\")\n}\n")
	return b.String()
}

// scrubWant is what the program prints when nothing of the chain is
// left on the stack: derive's result, and zero secrets found.
func scrubWant() string {
	const s = 0x0123456789abcdef
	k := make([]uint64, scrubChainLen)
	k[0] = s ^ 0x5ca1ab1e0ddba11
	for i := 1; i < scrubChainLen; i++ {
		k[i] = k[i-1]*0x9e3779b97f4a7c15 + 1
	}
	r := k[scrubChainLen-1]
	for i := scrubChainLen - 2; i >= 0; i-- {
		r = r*0xff51afd7ed558ccd ^ k[i]
	}
	return fmt.Sprintf("%d 0\n", r)
}

// scrubScanC is the test's C: seed's body returns its argument through
// a volatile, and probe's counts the words of the 16 KiB below its
// stack pointer that are one of the chain's secrets, computed again
// from the seed. The scan keeps nothing in its frame: it first copies
// those 16 KiB into a static array, through a volatile pointer and with
// no call, then computes the secrets into another static array and
// compares. A scan that held the secrets in a local array (#1747) laid
// its own frame over the chain's dead one before it read anything:
// under clang 23 the chain spills 32 to 296 bytes under the scan's
// stack pointer, where that array went, and the control found none.
const scrubScanC = `
static uint64_t scrub_snap[2048];
static uint64_t scrub_k[%d];
__attribute__((noinline)) static uint64_t scrub_scan(uint64_t s) {
	uintptr_t sp = DX_SP();
	volatile const uint64_t *w = (volatile const uint64_t *)(sp - sizeof scrub_snap);
	for (int i = 0; i < 2048; i++) scrub_snap[i] = w[i];
	scrub_k[0] = s ^ 0x5ca1ab1e0ddba11ULL;
	for (int i = 1; i < %d; i++) scrub_k[i] = scrub_k[i - 1] * 0x9e3779b97f4a7c15ULL + 1;
	uint64_t found = 0;
	for (int i = 0; i < 2048; i++) {
		for (int j = 0; j < %d; j++) found += scrub_snap[i] == scrub_k[j];
	}
	return found;
}
`

// scrubProbe puts the test's bodies into seed's and probe's C
// functions, and, for the control, takes the scrub out of every entry.
func scrubProbe(t *testing.T, c string, control bool) string {
	t.Helper()
	for _, f := range []struct{ name, body string }{
		{"seed", "volatile uint64_t v = p_x; return v;"},
		{"probe", "return scrub_scan(p_x);"},
	} {
		re := regexp.MustCompile(`(?m)^(static [^\n;]*\bdxf_` + f.name + `__[^\n;]*\(dx_u64 p_x\)) \{\n(?:[^\n]*\n)*?\}\n`)
		if !re.MatchString(c) {
			t.Fatalf("no C function for %s", f.name)
		}
		c = re.ReplaceAllString(c, "$1 { "+f.body+" }\n")
	}
	at := strings.Index(c, "\nstatic ")
	c = c[:at] + "\n" + fmt.Sprintf(scrubScanC, scrubChainLen, scrubChainLen, scrubChainLen) + c[at:]
	if control {
		c = strings.ReplaceAll(c, "DX_SCRUB_LEAVE();", "(void)scrub_outer_;")
	}
	return c
}

// bodyText is the C function that holds the code of the function name:
// its body behind the scrubbing entry, name_sb, when it holds secrets
// (scrub.go), else the function under its name. In IR the code is
// under the name.
func bodyText(unit, name string) string {
	if text := funcText(unit, name+"_sb"); text != "" {
		return text
	}
	return funcText(unit, name)
}

// TestStackScrub holds both backends to the scrub of docs/secrets.md
// (step 11). A function that holds secrets is a body behind an entry;
// one that holds secrets calls another's body directly; and once the
// entry returns, the stack below its caller holds none of the secrets
// the body spilled. The stack is read by a scan the test puts in C,
// and the same build without the scrub, the control, must find them
// there, so that the scan is shown to see what it looks for.
//
// Linux only: on the macOS runner (arm64, Apple's clang) the control
// found none of the secrets either, under both backends, so the scan
// does not see the stack there and the test would show nothing of the
// scrub. Until a scan that does, the scrub is checked on Linux alone
// (docs/secrets.md, step 11).
func TestStackScrub(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the scan sees the stack on Linux only: on macOS the control finds no secret either")
	}
	if underASan() {
		t.Skip("under AddressSanitizer: the frames are on its fake stack, which the scan does not read, so a pass would be no test (docs/threat-model.md)")
	}
	needCC(t)
	t.Parallel()
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "scrub.dx", []byte(scrubSource()))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	want := scrubWant()
	run := func(t *testing.T, bin string, control bool) {
		t.Helper()
		got, err := exec.Command(bin).CombinedOutput()
		if err != nil {
			t.Fatalf("run: %v\n%s", err, got)
		}
		r, left, ok := strings.Cut(strings.TrimSpace(string(got)), " ")
		wr, _, _ := strings.Cut(want, " ")
		if !ok || r != wr {
			t.Fatalf("got %q, want the result %s", got, wr)
		}
		switch {
		case control && left == "0":
			t.Errorf("without the scrub, the scan finds none of the chain's secrets: it does not see the stack")
		case !control && left != "0":
			t.Errorf("after the scrub, %s of the chain's secrets are left on the stack", left)
		}
	}
	t.Run("c", func(t *testing.T) {
		t.Parallel()
		c, err := Generate(info)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range []string{
			"dxe_main_f_chain_sb(", "dxe_main_f_derive_sb(", "dxe_main_f_step_sb(",
			"DX_SCRUB_CALL(dxe_main_f_derive_sb)(",
		} {
			if !strings.Contains(c, s) {
				t.Errorf("the C has no %s", s)
			}
		}
		if body := funcText(c, "dxe_main_f_derive_sb"); !strings.Contains(body, "DX_SCRUB_MARK();") || !strings.Contains(body, "dxe_main_f_chain_sb(") {
			t.Errorf("derive's body does not mark the stack and call chain's body:\n%s", body)
		}
		if body := funcText(c, "dxe_main_f_main"); !strings.Contains(body, "dxe_main_f_derive(") || strings.Contains(body, "_sb(") {
			t.Errorf("main does not go through derive's entry:\n%s", body)
		}
		for _, control := range []bool{false, true} {
			run(t, compileC(t, scrubProbe(t, c, control), Links(info)...), control)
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
		if body := funcText(ll, "@ll_dxe_main_f_derive"); !strings.Contains(body, "@dx_scrub_low") {
			t.Errorf("derive's IR does not mark the stack:\n%s", body)
		}
		if !strings.Contains(ll, "@llvm.stacksave.p0()") || !strings.Contains(c, "DX_SCRUB_CALL(ll_dxe_main_f_derive)(") {
			t.Errorf("the IR marks no stack, or derive's C entry does not scrub")
		}
		for _, control := range []bool{false, true} {
			run(t, compileLLVM(t, scrubProbe(t, c, control), ll), control)
		}
	})
}
