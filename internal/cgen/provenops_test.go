package cgen

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/token"
)

// provenOpsSrc has, under @nopanic, each operation the checker proves
// cannot trap (Info.SafeOps), and in ordinary functions the same
// operations unproven, which keep their checks.
const provenOpsSrc = `
@nopanic fn shr_var(x: u32, i: u32) -> u32 => x >> (i & 31)
@nopanic fn shl_var(x: u64, i: u64) -> u64 => x << (i & 63)
@nopanic fn shr_const(x: u32) -> u32 => x >> 3
@nopanic fn div_const(x: u32) -> u32 => x / 10
@nopanic fn rem_const(x: u64) -> u64 => x % 7
@nopanic fn sdiv_const(x: i32) -> i32 => x / 10
@nopanic fn div_tested(x: u32, d: u32) -> u32 {
    if d == 0 {
        return 0
    }
    return x / d
}
@nopanic fn shr_assign(x: u32, i: u32) -> u32 {
    let mut y = x
    y >>= i & 31
    return y
}
@nopanic fn conv_nonneg(xs: []u8) -> u64 => xs.len() as u64

fn shr_open(x: u32, n: u32) -> u32 => x >> n
fn div_open(x: u32, d: u32) -> u32 => x / d
fn srem_const(x: i32) -> i32 => x % 10

fn main() {
    let s = [3]u8{}
    println(f"{shr_var(9, 2)} {shl_var(9, 2)} {shr_const(9)} {div_const(9)} {rem_const(9)} {sdiv_const(9)} {div_tested(9, 2)} {shr_assign(9, 1)} {conv_nonneg(s[..])} {shr_open(9, 1)} {div_open(9, 2)} {srem_const(9)}")
}
`

// TestProvenOpsUnchecked: an operation the checker proved cannot trap
// is written without its check, by both backends (#2473): no helper, no
// test of the count or the divisor, no panic in the function's body. An
// unoptimized build kept the helper's panic as a call, which a static
// reader of the object (the switch's measure of its interrupt stack)
// followed into the unwinder. The same operations unproven keep their
// checks, and a signed % keeps its helper, the proof allowing -1 there.
func TestProvenOpsUnchecked(t *testing.T) {
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "provenops.dx", []byte(provenOpsSrc))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	proven := []string{"shr_var", "shl_var", "shr_const", "div_const", "rem_const", "sdiv_const", "div_tested", "shr_assign", "conv_nonneg"}
	checked := map[string]string{"shr_open": "dx_shr_u32(", "div_open": "dx_div_u32(", "srem_const": "dx_rem_i32("}
	c, err := Generate(info)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range proven {
		def, ok := cFuncDef(c, "dxe_main_f_"+f+"_np")
		if !ok {
			t.Fatalf("C: no body dxe_main_f_%s_np", f)
		}
		for _, bad := range []string{"dx_shl_", "dx_shr_", "dx_div_", "dx_rem_", "value out of range", "dx_panic"} {
			if strings.Contains(def, bad) {
				t.Errorf("C: %s, proven, has %s:\n%s", f, bad, def)
			}
		}
	}
	for f, want := range checked {
		def, ok := cFuncDef(c, "dxe_main_f_"+f)
		if !ok || !strings.Contains(def, want) {
			t.Errorf("C: %s, not proven, wants %s:\n%s", f, want, def)
		}
	}
	_, ll, err := GenerateLLVM(info)
	if err != nil {
		t.Fatal(err)
	}
	defs := map[string]string{}
	for _, d := range llFuncDefs(ll) {
		if i := strings.Index(d, "@ll_dxe_main_f_"); i >= 0 {
			name := d[i+len("@ll_dxe_main_f_"):]
			name = name[:strings.IndexAny(name, "(")]
			defs[name] = d
		}
	}
	for _, f := range proven {
		def, ok := defs[f]
		if !ok {
			t.Fatalf("IR: no body ll_dxe_main_f_%s", f)
		}
		for _, bad := range []string{"shift count out of range", "division by zero", "out of range", "dx_panic"} {
			if strings.Contains(def, bad) {
				t.Errorf("IR: %s, proven, has %q:\n%s", f, bad, def)
			}
		}
	}
	for f, want := range map[string]string{"shr_open": "@dx_panic", "div_open": "@dx_panic", "srem_const": "srem"} {
		if def := defs[f]; !strings.Contains(def, want) {
			t.Errorf("IR: %s, not proven, wants %s:\n%s", f, want, def)
		}
	}
}

// TestProvenGuard: under $DEOX_PROVEN_GUARD=1 an operation the checker
// proved is still checked, failing with its own panic, and each one
// that runs is counted to $DEOX_PROVEN_LOG at exit (#2473). A hole in
// the proofs then shows as "proven-safe op failed its check": the
// test makes one, an unproven shift marked proven by hand, which a
// count of 40 fails, under both backends; and the proven program runs
// as it does without the guard, its count written.
func TestProvenGuard(t *testing.T) {
	t.Setenv("DEOX_PROVEN_GUARD", "1")
	run := func(t *testing.T, name, src string, hole bool) (string, string, error) {
		info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, name, []byte(src))
		if len(errs) > 0 {
			t.Fatalf("check: %v", errs[0])
		}
		if hole {
			// shr_open's x >> n, which nothing proves, marked as if the
			// checker had.
			marked := 0
			for e := range info.Types {
				if b, ok := e.(*ast.BinaryExpr); ok && b.Op == token.SHR {
					if id, ok := b.Y.(*ast.Ident); ok && id.Name == "n" {
						info.SafeOps[b] = true
						marked++
					}
				}
			}
			if marked != 1 {
				t.Fatalf("marked %d shifts by n, want shr_open's one", marked)
			}
		}
		var outs []string
		var last error
		log := filepath.Join(t.TempDir(), "proven.log")
		c, err := Generate(info)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(c, "dx_proven_failed") {
			t.Fatalf("C: the guard mode's prologue is missing")
		}
		bins := []string{compileC(t, c)}
		if _, err := exec.LookPath(clangPath()); err == nil {
			bc, ll, err := GenerateLLVM(info)
			if err != nil {
				t.Fatal(err)
			}
			bins = append(bins, compileLLVM(t, bc, ll))
		}
		for _, bin := range bins {
			cmd := exec.Command(bin)
			cmd.Env = append(os.Environ(), "DEOX_PROVEN_LOG="+log)
			out, err := cmd.CombinedOutput()
			outs = append(outs, string(out))
			last = err
		}
		logged, _ := os.ReadFile(log)
		return strings.Join(outs, "\x00"), string(logged), last
	}
	t.Run("proven", func(t *testing.T) {
		out, logged, err := run(t, "provenops.dx", provenOpsSrc, false)
		for _, o := range strings.Split(out, "\x00") {
			if err != nil || o != "2 36 1 0 2 0 4 4 3 4 4 9\n" {
				t.Errorf("the proven program under the guard: %q, %v", o, err)
			}
		}
		for _, line := range strings.Fields(logged) {
			if n, err := strconv.Atoi(line); err != nil || n < 9 {
				t.Errorf("the guard's count: %q, want each build's at least the 9 proven operations", logged)
			}
		}
		if logged == "" {
			t.Errorf("the guard wrote no count")
		}
	})
	t.Run("hole", func(t *testing.T) {
		src := strings.Replace(provenOpsSrc, "{shr_open(9, 1)}", "{shr_open(9, 40)}", 1)
		out, _, err := run(t, "hole.dx", src, true)
		for _, o := range strings.Split(out, "\x00") {
			if !strings.Contains(o, provenGuardMsg) {
				t.Errorf("a shift marked proven, by 40: %q (%v), want the guard's panic", o, err)
			}
		}
	})
}
