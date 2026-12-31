package cgen

import (
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// TestNopanicFace: a function value in a @nopanic tree (#2418,
// nopanic.go). top, @nopanic, passes double and a closure to callees of
// the set: each is passed as a face, which calls the unchecked body,
// and top's bound counts double's on top of the callee's. main, which
// checks, passes the checked thunk. wrap calls its parameter in a
// closure, so what top passes it stays the checked thunk, and so does
// that closure; hof passes double to a value. Those are counted all the
// same, so that their entries' checks cannot fail. sink passes itself
// to apply under @bound(4): apply's chain is on each level. Before,
// every one was the checked thunk: double's entry checked its own
// 97,088 bytes inside top's tree, where the check can panic, and top's
// bound did not count them.
func TestNopanicFace(t *testing.T) {
	needCC(t)
	t.Parallel()
	file := "testdata/nopanicface.dx"
	src, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, file, src)
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	body := func(text, head string) string {
		lines := strings.Split(text, "\n")
		for i, l := range lines {
			if !strings.Contains(l, head) || !strings.HasSuffix(l, "{") {
				continue
			}
			for j := i + 1; j < len(lines); j++ {
				if lines[j] == "}" {
					return strings.Join(lines[i:j+1], "\n")
				}
			}
		}
		t.Fatalf("no definition with %q", head)
		return ""
	}
	need := func(text, name string) int {
		m := regexp.MustCompile(`_` + name + `\([^)]*\) \{\n\tDX_STACK_NEED\((\d+)\)`).FindStringSubmatch(text)
		if m == nil {
			t.Fatalf("no entry of %s with DX_STACK_NEED", name)
		}
		n, _ := strconv.Atoi(m[1])
		return n
	}
	want := "11031\n2002\n"
	run := func(backend, bin string) {
		if out, err := exec.Command(bin).CombinedOutput(); err != nil || string(out) != want {
			t.Errorf("%s backend: got %q, %v; want %q", backend, out, err, want)
		}
	}

	c, err := Generate(info)
	if err != nil {
		t.Fatal(err)
	}
	top := body(c, "_top_np(")
	if strings.Count(top, "dxfn_np_double_") != 3 || strings.Contains(top, "dxfr_double_") {
		t.Errorf("C: top does not pass double's face to apply, twice and applyb's instance:\n%s", top)
	}
	if !strings.Contains(top, "dxfr_triple") || strings.Contains(top, "dxfn_np_triple") {
		t.Errorf("C: top passes triple to wrap, which calls it in a closure, as a face:\n%s", top)
	}
	if !regexp.MustCompile(`dxfn_np_double_\(void \*env, dx_int a0\) \{ \(void\)env; return dxe_main_f_double__np\(a0\); \}`).MatchString(c) {
		t.Errorf("C: no face of double that calls its body")
	}
	if m := body(c, "_main("); !strings.Contains(m, "dxfr_double_") || strings.Contains(m, "dxfn_np_") {
		t.Errorf("C: main, which checks, does not pass the checked thunk:\n%s", m)
	}
	// The closure top writes: no check, and big's body called directly.
	// wrap's, which calls a value, keeps its check.
	var faced, checked int
	for _, m := range regexp.MustCompile(`(?m)^static dx_int dxc_fn\d+\(void \*p, dx_int p_[xy]\) \{\n(?s:.*?)\n\}`).FindAllString(c, -1) {
		switch {
		case strings.Contains(m, "_big_np(") && !strings.Contains(m, "DX_STACK_CHECK"):
			faced++
		case strings.Contains(m, "p_y") && strings.Contains(m, "DX_STACK_CHECK"):
			checked++
		default:
			t.Errorf("C: a closure that is neither top's face nor wrap's checked one:\n%s", m)
		}
	}
	if faced != 1 || checked != 1 {
		t.Errorf("C: %d face closures and %d checked ones, want 1 and 1", faced, checked)
	}
	// The bound counts double inside the callee's chain: twice's and
	// double's, and the face's own frames.
	if got, low := need(c, "top"), need(c, "twice")+need(c, "double_"); got < low {
		t.Errorf("C: top's bound %d is under twice's and double's, %d", got, low)
	}
	if got, low := need(c, "hof"), need(c, "double_"); got < low {
		t.Errorf("C: hof's bound %d does not count double, which it passes to a value, %d", got, low)
	}
	if got, low := need(c, "sink"), 4*need(c, "apply"); got < low {
		t.Errorf("C: sink's bound %d does not count apply's chain on each of its 4 levels, %d", got, low)
	}
	c = asBuilt(t, c, false)
	run("C", compileC(t, c, Links(info)...))

	if _, err := exec.LookPath(clangPath()); err != nil {
		t.Log("no clang: the LLVM backend is not run")
		return
	}
	bc, ll, err := GenerateLLVM(info)
	if err != nil {
		t.Fatalf("the LLVM backend: %v", err)
	}
	// applyb's instance is C, which IR calls through a bridge into its
	// checked entry: it is passed the checked thunk.
	if b := body(ll, "_top("); strings.Count(b, "@dxfn_np_double_") != 2 || strings.Count(b, "@dxfr_double_") != 1 || !strings.Contains(b, "@dxfr_triple") {
		t.Errorf("IR: top does not pass double's face to apply and twice, the checked thunk to applyb's instance, and triple's to wrap:\n%s", b)
	}
	if !strings.Contains(bc, "dxe_main_f_double__np(") {
		t.Errorf("IR: no C body without the check for double's face to call")
	}
	faced = 0
	for _, m := range regexp.MustCompile(`(?m)^define [^\n]*@dxc_fnll\d+\([^\n]*\{\n(?s:.*?)\n\}`).FindAllString(ll, -1) {
		if strings.Contains(m, "_big(") {
			faced++
			if strings.Contains(m, "dx_stack_mask") || strings.Contains(m, "fs.over") {
				t.Errorf("IR: top's face closure checks the stack:\n%s", m)
			}
		}
	}
	if faced != 1 {
		t.Errorf("IR: %d closures call big, want top's one", faced)
	}
	ll = asBuilt(t, ll, true)
	run("LLVM", compileLLVM(t, bc, ll))
}
