package cgen

import "testing"

// TestFunctionAttrs checks that the attributes go where LLVM reads
// them: before the body, and before a debug build's metadata.
func TestFunctionAttrs(t *testing.T) {
	ll := "define i64 @f(i64 %n) {\ndefine i64 @g(i64 %n) \"frame-pointer\"=\"all\" !dbg !2 {\ndeclare void @h()"
	want := "define i64 @f(i64 %n) ssp {\ndefine i64 @g(i64 %n) \"frame-pointer\"=\"all\" ssp !dbg !2 {\ndeclare void @h()"
	if got := FunctionAttrs(ll, []string{"ssp"}); got != want {
		t.Errorf("FunctionAttrs:\n%s\nwant\n%s", got, want)
	}
}
