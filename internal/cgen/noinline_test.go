package cgen

import (
	"os"
	"regexp"
	"testing"

	"github.com/poolpOrg/aljunalang/internal/checker"
)

// TestNoinline checks that @noinline reaches both compilers: the C
// backend declares the function with the attribute and the LLVM
// backend defines it with it, for a plain function, a method and an
// instance of a generic function, and for nothing else.
func TestNoinline(t *testing.T) {
	const file = "../checker/testdata/ok/noinline.aj"
	src, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, file, src)
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatal(err)
	}
	for _, re := range []string{
		`(?m)^(static )?__attribute__\(\(noinline\)\) [^\n;]*aje_main_f_slow_path\([^\n;]*\) \{$`,
		`(?m)^(static )?__attribute__\(\(noinline\)\) [^\n;]*aje_main_Counter_m_bump\([^\n;]*\) \{$`,
		`(?m)^(static )?__attribute__\(\(noinline\)\) [^\n;]*pick[^\n;(]*\([^\n;]*\) \{$`,
	} {
		if !regexp.MustCompile(re).MatchString(c) {
			t.Errorf("the generated C has no definition matching %s", re)
		}
	}
	if regexp.MustCompile(`(?m)^[^\n;]*noinline[^\n;]*aje_main_f_fast_path\(`).MatchString(c) {
		t.Errorf("fast_path is @inline and was emitted noinline")
	}
	_, ll, err := GenerateLLVM(info)
	if err != nil {
		t.Fatal(err)
	}
	for _, re := range []string{
		`(?m)^define [^\n]*@ll_aje_main_f_slow_path\([^\n]*\)[^\n{]* noinline[^\n{]*\{$`,
		`(?m)^define [^\n]*@ll_aje_main_Counter_m_bump\([^\n]*\)[^\n{]* noinline[^\n{]*\{$`,
	} {
		if !regexp.MustCompile(re).MatchString(ll) {
			t.Errorf("the IR has no definition matching %s", re)
		}
	}
	if !regexp.MustCompile(`(?m)^define [^\n]*@ll_aje_main_f_fast_path\([^\n]*\)[^\n{]* alwaysinline`).MatchString(ll) {
		t.Errorf("fast_path is @inline and its IR definition is not alwaysinline")
	}
}
