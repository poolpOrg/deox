package framesplit

import (
	"fmt"
	"os/exec"
	"strings"
	"testing"
)

// TestCheckedReach reads units as the split leaves them: a @nopanic
// body that calls a split function's wrapper, or one that was itself
// split, reaches a check that can panic (#2396), in C and in IR; one
// that calls another body and a leaf does not, nor an IR unwind
// handler that calls checked code.
func TestCheckedReach(t *testing.T) {
	for _, tc := range []struct {
		name, text, want string
	}{
		{"C bodies", `static dx_int dxe_m_f_leaf(dx_int p_k) {
	return p_k;
}
static __attribute__((noinline)) dx_int dxe_m_f_b_np(dx_int p_k) {
	return dxe_m_f_leaf(p_k);
}
static dx_int dxe_m_f_a_np(dx_int p_k) {
	return dxe_m_f_b_np(p_k) + dxe_m_f_leaf(1);
}
static dx_int dxe_m_f_a(dx_int p_k) {
	DX_STACK_NEED(100);
	return dxe_m_f_a_np(p_k);
}
`, ""},
		{"C body split", `static dx_int dxe_m_f_q_np__dxbody(dx_int p_k) {
	return p_k;
}
static __attribute__((noinline)) dx_int dxe_m_f_q_np(dx_int p_k) {
	DX_FRAME_NEED(40000);
	return dxe_m_f_q_np__dxbody(p_k);
}
`, "dxe_m_f_q_np goes without a stack check"},
		{"C body calls a wrapper", `static dx_int dxe_m_f_big__dxbody(dx_int p_k) {
	return p_k;
}
static dx_int dxe_m_f_big(dx_int p_k) { DX_FRAME_NEED(40000); return dxe_m_f_big__dxbody(p_k); }
static dx_int dxe_m_f_a_np(dx_int p_k) {
	return dxe_m_f_mid(p_k);
}
static dx_int dxe_m_f_mid(dx_int p_k) {
	return dxe_m_f_big(p_k);
}
`, "(dxe_m_f_a_np -> dxe_m_f_mid -> dxe_m_f_big)"},
		{"C checked callee", `static dx_int dxe_m_f_c(dx_int p_k) {
	DX_STACK_CHECK();
	return p_k;
}
static dx_int dxe_m_f_a_np(dx_int p_k) {
	return dxe_m_f_c(p_k);
}
`, "reaches dxe_m_f_c"},
		{"IR leaf and body", `define internal i64 @ll_leaf(i64 %p) {
entry:
	ret i64 %p
}
define internal i64 @ll_a(i64 %p) {
entry:
	%r = call i64 @ll_leaf(i64 %p)
	ret i64 %r
}
`, ""},
		{"IR body split", `define internal i64 @ll_q__dxbody(i64 %p) {
entry:
	ret i64 %p
}
define internal i64 @ll_q(i64 %p) {
entry:
	br i1 %fs.c, label %fs.over, label %fs.call
fs.over:
	call void @dx_stack_overflow()
	unreachable
fs.call:
	%fs.r = call i64 @ll_q__dxbody(i64 %p)
	ret i64 %fs.r
}
`, "ll_q goes without"},
		{"IR leaf calls checked", `define internal i64 @ll_c(i64 %p) {
entry:
	br i1 %c, label %stack.over, label %start
stack.over:
	call void @dx_stack_overflow()
	unreachable
start:
	ret i64 %p
}
define internal i64 @ll_a(i64 %p) {
entry:
	%r = call i64 @ll_c(i64 %p)
	ret i64 %r
}
`, "(ll_a -> ll_c)"},
		// A frame's unwind handler runs its cleanups, which call
		// checked code, as std/archive/tar's test of os.remove_all
		// does: not a function inside a bound.
		{"IR unwind handler", `define internal i64 @ll_c(i64 %p) {
entry:
	br i1 %c, label %stack.over, label %start
stack.over:
	call void @dx_stack_overflow()
	unreachable
start:
	ret i64 %p
}
define internal void @llu_ll_a(ptr %frame) {
entry:
	br label %start
start:
	%r = call i64 @ll_c(i64 0)
	ret void
}
`, ""},
		// A @cpu body, its header naming DX_CPU_TARGET before itself:
		// read under that name, it was no root and its reach unread
		// (#2451, syntax's review).
		{"C cpu body calls checked", `static dx_int dxe_m_f_c(dx_int p_k) {
	DX_STACK_CHECK();
	return p_k;
}

static DX_INLINE DX_CPU_TARGET("avx2") dx_int dxe_m_f_k_avx2_np(dx_int p_k) {
	/* ` + NeedMark + ` need=64 depth=1 */
	return dxe_m_f_c(p_k);
}
`, "dxe_m_f_k_avx2_np goes without a stack check, inside a bound its caller checked, but reaches dxe_m_f_c"},
		{"C marked body unread", `static DX_NEW_MACRO("z") dx_int dxe_m_f_h_np(dx_int p_k) {
	/* ` + NeedMark + ` need=64 depth=1 */
	return p_k;
}
`, "a header the split cannot read"},
	} {
		err := CheckedReach(tc.text)
		switch {
		case tc.want == "" && err != nil:
			t.Errorf("%s: %v", tc.name, err)
		case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
			t.Errorf("%s: %v, want an error with %q", tc.name, err, tc.want)
		}
	}
}

// TestMeasuredNeeds: each body cgen marks (NeedMark) is held to the
// need its entry checks, its tree measured as compiled (#2418): its
// depth of its own frames and the deepest callee's tree, through an
// out-of-line NAME_ni too; a body inlined whole into its entry counts
// the entry's frame; a function's clones count together; an IR body as
// a C one. Within the need passes, over it is an internal error naming
// the body.
func TestMeasuredNeeds(t *testing.T) {
	mark := func(need, depth int) string {
		return fmt.Sprintf("\t/* %s need=%d depth=%d */\n", NeedMark, need, depth)
	}
	c := "static int b_np(int x) {\n" + mark(400, 1) + "\treturn x;\n}\n\n" +
		"static int a_np(int x) {\n" + mark(1000, 1) + "\treturn b_np(x);\n}\n\n" +
		"static int r_np(int x) {\n" + mark(1000, 10) + "\treturn x ? r_np(x - 1) : 0;\n}\n\n" +
		"static int c_np(int x) {\n" + mark(800, 1) + "\treturn x;\n}\n\n" +
		"static int c(int x) {\n\tDX_STACK_NEED(800);\n\treturn c_np(x);\n}\n\n" +
		"static int e_np(int x) {\n" + mark(500, 1) + "\treturn x;\n}\n\n" +
		"static __attribute__((noinline, unused)) int e_ni(int x) {\n\treturn e_np(x);\n}\n\n" +
		"static int d_np(int x) {\n" + mark(500, 1) + "\treturn e_ni(x);\n}\n\n" +
		"static int f_np(int x) {\n" + mark(100, 1) + "\treturn x;\n}\n\n" +
		"static int g_np(int x) {\n" + mark(100, 1) + "\treturn x;\n}\n\n" +
		// A @cpu body: its header names DX_CPU_TARGET before itself.
		"static DX_INLINE DX_CPU_TARGET(\"avx2\" DX_T_SHA512) int v_avx2_np(int x) {\n" + mark(100, 1) + "\treturn x;\n}\n"
	ir := "define internal i64 @ll_g(i64 %x) {\nentry:\n\t; " + strings.TrimSpace(mark(50, 1)) + "\n\tret i64 %x\n}\n"
	frames := []Frame{
		{Func: "a_np", Bytes: 200}, {Func: "b_np", Bytes: 300},
		{Func: "r_np", Bytes: 120},
		{Func: "c", Bytes: 900},
		{Func: "d_np", Bytes: 50}, {Func: "e_ni", Bytes: 16}, {Func: "e_np", Bytes: 400},
		// A piece split out runs under the frame: added. A copy stands
		// for the function: the largest.
		{Func: "f_np", Bytes: 60}, {Func: "f_np.part.0", Bytes: 60},
		{Func: "g_np", Bytes: 60}, {Func: "g_np.constprop.0", Bytes: 90},
		{Func: "v_avx2_np", Bytes: 160},
		{Func: "ll_g", Bytes: 100},
	}
	err := MeasuredNeeds(frames, c, ir)
	if err == nil {
		t.Fatal("no error, want r_np, c_np, f_np and ll_g over their needs")
	}
	for _, want := range []string{
		"c_np's tree takes 900 bytes of stack as compiled, over the 800",
		"f_np's tree takes 120 bytes", "ll_g's tree takes 100 bytes",
		"r_np's tree takes 1200 bytes",
		"v_avx2_np's tree takes 160 bytes",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%v: want %q", err, want)
		}
	}
	for _, within := range []string{"a_np's", "b_np's", "d_np's", "e_np's", "g_np's"} {
		if strings.Contains(err.Error(), within) {
			t.Errorf("%v: %s tree is within its need", err, within)
		}
	}
	// A mark the check cannot read fails it, not passes: in no
	// definition, or in one read under a macro's name.
	for _, unit := range []string{
		"static int lost_np(int x) {\n" + mark(100, 1) + "\treturn x;\n}\n\nstatic int x = 1;\n" + mark(100, 1) + "\n",
		"static DX_NEW_MACRO(\"z\") int h_np(int x) {\n" + mark(100, 1) + "\treturn x;\n}\n",
	} {
		if err := MeasuredNeeds(nil, unit); err == nil || !strings.Contains(err.Error(), "a header the split cannot read") {
			t.Errorf("%q: %v, want the unreadable header refused", unit, err)
		}
	}
	if err := MeasuredNeeds(frames[:2], "static int b_np(int x) {\n"+mark(400, 1)+"\treturn x;\n}\n\n"+"static int a_np(int x) {\n"+mark(1000, 1)+"\treturn b_np(x);\n}\n"); err != nil {
		t.Errorf("a tree within its need: %v", err)
	}
	// The mark's text in the program's data is no mark: a string holds no
	// raw newline, so it is never the line cgen writes (rename's review:
	// println("dx-np need=1 depth=1") stopped every build). In C and IR.
	data := "static struct { char data[21]; } dxl_0 = { \"" + NeedMark + " need=1 depth=1\" };\n" +
		"@.str = private constant [21 x i8] c\"" + NeedMark + " need=1 depth=1\\00\"\n" +
		"static int a_np(int x) {\n" + mark(1000, 1) + "\treturn x;\n}\n"
	if err := MeasuredNeeds(frames[:2], data); err != nil {
		t.Errorf("the mark's text in a string: %v, want it read as data", err)
	}
	// IR built with -g carries the line's location after the mark, read
	// as part of it: ll_q's need of 100 holds its 5,000-byte frame to it.
	dbg := "define internal void @ll_q() {\nstart:\n\t; /* " + NeedMark + " need=100 depth=1 */, !dbg !412\n\tret void\n}\n"
	if err := MeasuredNeeds([]Frame{{Func: "ll_q", Bytes: 5000}}, dbg); err == nil || !strings.Contains(err.Error(), "ll_q's tree takes 5000 bytes") {
		t.Errorf("a -g IR mark: %v, want ll_q held to its need", err)
	}
	// A mark the check cannot read whole is refused, not taken as none
	// (asm's review).
	for _, m := range []string{"need=100x depth=1", "need=-100 depth=1", "need=100 depth=one", "need=99999999999999999999 depth=1", "need=100", "need=100 depth=1 */, !dbg !x"} {
		unit := "static int w_np(int x) {\n\t/* " + NeedMark + " " + m + " */\n\treturn x;\n}\n"
		if err := MeasuredNeeds(nil, unit); err == nil || !strings.Contains(err.Error(), "is not need=N depth=D") {
			t.Errorf("%s: %v, want the mark refused", m, err)
		}
	}
	// A face (#2485), named as a value and called through the pointer it
	// is passed in, runs on top of the call it is passed to: hof_np's tree
	// is takes_np's and big_np's through the face, 40 + 5,000 and more,
	// over its need of 1,000. Read by its calls alone, takes_np is all
	// that is under hof_np, and the tree within it (rename's review).
	faces := []Frame{{Func: "hof_np", Bytes: 32}, {Func: "takes_np", Bytes: 40}, {Func: "dxfn_np_big", Bytes: 16}, {Func: "big_np", Bytes: 5000}}
	face := "static int big_np(int x) {\n" + mark(6000, 1) + "\treturn x;\n}\n\n" +
		"static int dxfn_np_big(void *env, int a0) { (void)env; return big_np(a0); }\n\n" +
		"static int takes_np(fnv f) {\n" + mark(200, 1) + "\treturn f.fn(f.env, 1);\n}\n\n" +
		"static int hof_np(void) {\n" + mark(1000, 1) + "\treturn takes_np((fnv){ NULL, dxfn_np_big, NULL });\n}\n"
	if err := MeasuredNeeds(faces, face); err == nil || !strings.Contains(err.Error(), "hof_np's tree takes 5088 bytes") {
		t.Errorf("a face's frames: %v, want hof_np's tree to hold takes_np's and the face's", err)
	}
	if err := CheckedReach(face); err != nil {
		t.Errorf("a face to an unchecked body: %v", err)
	}
	// A closure passed as a face is marked as a body is (cgen,
	// #2485): its code is a root of CheckedReach, so a call from it into
	// a checked function is the reach it refuses, in C and in IR
	// (rename's question on #2451). An ordinary closure, unmarked, is a
	// checked value, and nothing follows it.
	cclo := "static int noisy(int x) {\n\tDX_STACK_CHECK();\n\treturn x;\n}\n\n" +
		"static int dxc_fn1(void *p, int x) {\n" + mark(200, 1) + "\treturn noisy(x);\n}\n"
	if err := CheckedReach(cclo); err == nil || !strings.Contains(err.Error(), "dxc_fn1 goes without a stack check") || !strings.Contains(err.Error(), "reaches noisy") {
		t.Errorf("a face closure calling a checked function: %v, want the reach refused", err)
	}
	irclo := "define void @ll_noisy() {\nentry:\n\tbr label %stack.over\nstack.over:\n\tret void\n}\n\n" +
		"define void @dxc_fnll2(ptr %env) {\nentry:\n\t; /* " + NeedMark + " need=200 depth=1 */\n\tcall void @ll_noisy()\n\tret void\n}\n"
	if err := CheckedReach(irclo); err == nil || !strings.Contains(err.Error(), "dxc_fnll2 goes without a stack check") {
		t.Errorf("an IR face closure calling a checked function: %v, want the reach refused", err)
	}
	plain := strings.Replace(cclo, mark(200, 1), "\tDX_STACK_CHECK();\n", 1)
	if err := CheckedReach(plain); err != nil {
		t.Errorf("an ordinary closure, which checks: %v", err)
	}
	// A function passed as the ordinary value, its checked thunk dxfr_
	// (wrap(triple) in #2485), is counted on top as cgen's bound counts
	// it (syntax's question): hof2_np's tree is 32 + 40 + the thunk's 16
	// + triple's entry 8 + triple_np's 4,000, over its need of 1,000.
	thunks := []Frame{{Func: "hof2_np", Bytes: 32}, {Func: "takes_np", Bytes: 40}, {Func: "dxfr_triple", Bytes: 16}, {Func: "triple", Bytes: 8}, {Func: "triple_np", Bytes: 4000}}
	thunk := "static int triple_np(int x) {\n" + mark(5000, 1) + "\treturn x;\n}\n\n" +
		"static int triple(int x) {\n\tDX_STACK_NEED(5000);\n\treturn triple_np(x);\n}\n\n" +
		"static int dxfr_triple(void *env, int a0) { (void)env; return triple(a0); }\n\n" +
		"static int takes_np(fnv f) {\n" + mark(200, 1) + "\treturn f.fn(f.env, 1);\n}\n\n" +
		"static int hof2_np(void) {\n" + mark(1000, 1) + "\treturn takes_np((fnv){ NULL, dxfr_triple, NULL });\n}\n"
	if err := MeasuredNeeds(thunks, thunk); err == nil || !strings.Contains(err.Error(), "hof2_np's tree takes 4096 bytes") {
		t.Errorf("a checked thunk's frames: %v, want hof2_np's tree to hold takes_np's and the thunk's", err)
	}
}

// TestMeasureRefusesNeedUnderFrames: Measure, after a compile, holds a
// marked @nopanic body to the need its entry checks (MeasuredNeeds), so
// that a source estimate under what the compiler made is a build's
// internal error, the one thing that would find it on a target nothing
// runs on (#2418). quiet's mark says 1000 bytes; gcc gives its 4096-byte
// local a frame over them at -O0 and -O2. With the need above the frame
// the unit compiles.
func TestMeasureRefusesNeedUnderFrames(t *testing.T) {
	if _, err := exec.LookPath("gcc"); err != nil {
		t.Skip("no gcc")
	}
	unit := func(need int) string {
		return fmt.Sprintf("static void quiet_np(int k) {\n\t/* %s need=%d depth=1 */\n\tchar a[4096];\n\ta[k & 4095] = 1;\n\tuse(a);\n}\n\n"+
			"void quiet(int k) {\n\tquiet_np(k);\n}\n", NeedMark, need)
	}
	for _, opt := range []string{"-O0", "-O2"} {
		_, _, err := measureUnit(t, unit(1000), opt, HostedMargin)
		if err == nil || !strings.Contains(err.Error(), "quiet_np's tree takes") || !strings.Contains(err.Error(), "over the 1000 its entry checks") {
			t.Errorf("%s: %v, want quiet_np's tree over its 1000 bytes", opt, err)
		}
		if _, _, err := measureUnit(t, unit(8192), opt, HostedMargin); err != nil {
			t.Errorf("%s, a need over the frame: %v", opt, err)
		}
	}
}

// TestMeasureSanitizedAllowance: under AddressSanitizer, whose redzones
// grow a frame past any source estimate (std/crypto/mldsa's ct_groups,
// 19,552 bytes against its 13,600, #2451's ready run), Measure holds a
// tree to its need and half the margin below the check, and no further:
// a task's stack has no guard page. quiet's 4096-byte local is over its
// 1000 bytes and within the allowance; a 40,000-byte one is past both.
// A later -fno-sanitize=address takes the allowance out again.
func TestMeasureSanitizedAllowance(t *testing.T) {
	if _, err := exec.LookPath("gcc"); err != nil {
		t.Skip("no gcc")
	}
	unit := func(size int) string {
		return fmt.Sprintf("static void quiet_np(int k) {\n\t/* %s need=1000 depth=1 */\n\tchar a[%d];\n\ta[k & %d] = 1;\n\tuse(a);\n}\n\n"+
			"void quiet(int k) {\n\tquiet_np(k);\n}\n", NeedMark, size, size-1)
	}
	for _, opt := range []string{"-O0", "-O2"} {
		asan := opt + " -fsanitize=address"
		if _, _, err := measureUnit(t, unit(4096), asan, HostedMargin); err != nil {
			t.Errorf("%s, a tree within the allowance: %v", asan, err)
		}
		_, _, err := measureUnit(t, unit(40000), asan, HostedMargin)
		if err == nil || !strings.Contains(err.Error(), "over the 1000 its entry checks from the source and the 32768 of the margin allowed under AddressSanitizer") {
			t.Errorf("%s, a tree past the allowance: %v, want it refused", asan, err)
		}
		off := asan + " -fno-sanitize=address"
		if _, _, err := measureUnit(t, unit(4096), off, HostedMargin); err == nil || !strings.Contains(err.Error(), "over the 1000 its entry checks") || strings.Contains(err.Error(), "allowed under AddressSanitizer") {
			t.Errorf("%s: %v, want the tree held to its need", off, err)
		}
	}
}

// TestCalledNames holds the hand scanner to the regexps it replaced
// (#2451, the leader's review): the same names, in the same order, for
// C and for IR, over edge cases and over random texts of the bytes
// that matter: word bytes, the digits a name may not start with,
// spaces of each kind \s takes and one it does not (\v), parentheses,
// @, $, . and the end of the text.
func TestCalledNames(t *testing.T) {
	via := func(text string, ir bool) []string {
		var got []string
		calledNames(text, ir, func(n string) { got = append(got, n) })
		return got
	}
	want := func(text string, ir bool) []string {
		re := cCallRe
		if ir {
			re = irCallRe
		}
		var out []string
		for _, m := range re.FindAllStringSubmatch(text, -1) {
			out = append(out, m[1])
		}
		return out
	}
	cases := []string{
		"", "f(", "f (", "f\t\n\r\f(", "f\v(", "1f(", "a1(", "_x(", "x1y(2)",
		"a(b(c(", "a((b(", "if (x) f(y);", "dx_f_np(p_k); return g (1);",
		"x.f(", "x->f(", "f", "f ", "((", "a b(", "9a(b(", "ab9(",
		"call i64 @ll_f(i64 %p)", "@.str(", "@$x(", "@x.y$z(", "@9x(", "@ (", "@x (", "@@x(", "x@y(",
	}
	rng := uint64(2451)
	alphabet := "ab_Z09 \t\n\f\r\v()@$.;"
	for n := 0; n < 4000; n++ {
		var b strings.Builder
		for k := 0; k < 1+n%23; k++ {
			rng = rng*6364136223846793005 + 1442695040888963407
			b.WriteByte(alphabet[(rng>>33)%uint64(len(alphabet))])
		}
		cases = append(cases, b.String())
	}
	for _, c := range cases {
		// defName's first match, and where cCallRe's starts.
		name, at := firstCalled(c)
		if m := cCallRe.FindStringSubmatchIndex(c); m == nil {
			if name != "" {
				t.Errorf("%q: firstCalled %q, regexp none", c, name)
			}
		} else if name != c[m[2]:m[3]] || at != m[0] {
			t.Errorf("%q: firstCalled %q at %d, regexp %q at %d", c, name, at, c[m[2]:m[3]], m[0])
		}
		for _, ir := range []bool{false, true} {
			if got, w := via(c, ir), want(c, ir); strings.Join(got, "\x00") != strings.Join(w, "\x00") || len(got) != len(w) {
				t.Errorf("%q (ir %v): scanner %q, regexp %q", c, ir, got, w)
			}
		}
	}
}
