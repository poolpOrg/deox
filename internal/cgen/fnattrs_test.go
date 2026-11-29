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

// TestModuleFlags checks that flags join the unit's own list, or start
// one, in nodes numbered after the unit's.
func TestModuleFlags(t *testing.T) {
	f := []string{`i32 8, !"cf-protection-branch", i32 1`}
	if got, want := ModuleFlags("define void @f() {\n}\n", f), "define void @f() {\n}\n!llvm.module.flags = !{!0}\n!0 = !{i32 8, !\"cf-protection-branch\", i32 1}\n"; got != want {
		t.Errorf("without a list:\n%s\nwant\n%s", got, want)
	}
	in := "!llvm.module.flags = !{!3, !4}\n!3 = !{i32 2, !\"Dwarf Version\", i32 4}\n!4 = !{i32 2, !\"Debug Info Version\", i32 3}\n"
	want := "!llvm.module.flags = !{!3, !4, !5}\n!3 = !{i32 2, !\"Dwarf Version\", i32 4}\n!4 = !{i32 2, !\"Debug Info Version\", i32 3}\n!5 = !{i32 8, !\"cf-protection-branch\", i32 1}\n"
	if got := ModuleFlags(in, f); got != want {
		t.Errorf("with a list:\n%s\nwant\n%s", got, want)
	}
}
