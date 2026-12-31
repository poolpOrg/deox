package framesplit

import (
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
