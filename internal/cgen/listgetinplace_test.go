package cgen

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// TestListGetInPlace: a let of l.get(i) or a fallback that never comes
// back binds the List's element where it lies, in both backends, where
// the checker kept the let a borrow of a local's List (#1776), and is
// a copy where it did not: through a handle, or with a fallback that
// gives a value. The Option List.get builds, its payload and the
// variable were three copies of the element, each wiped for a secret
// (#1623): none is left. TestPrograms and TestLLVMBackend run
// testdata/listgetinplace.dx, whose output is what copies would print.
func TestListGetInPlace(t *testing.T) {
	src, err := os.ReadFile("testdata/listgetinplace.dx")
	if err != nil {
		t.Fatal(err)
	}
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "listgetinplace.dx", src)
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatal(err)
	}
	_, ll, err := GenerateLLVM(info)
	if err != nil {
		t.Fatal(err)
	}
	body := func(code, prefix, name string) string {
		for _, n := range []string{name + "_sb", name} {
			re := regexp.MustCompile(`(?m)^.*\W` + regexp.QuoteMeta(prefix+n) + `\(.*\{$`)
			if loc := re.FindStringIndex(code); loc != nil {
				end := strings.Index(code[loc[0]:], "\n}\n")
				return code[loc[0] : loc[0]+end]
			}
		}
		t.Fatalf("no function %s", name)
		return ""
	}
	for _, tc := range []struct {
		fn      string
		inPlace bool
	}{
		{"walk", true},
		{"jumps", true},
		{"returns", true},
		{"changed", true},
		{"via_handle", false}, // through a handle (SPEC §2.3)
		{"defaulted", false},  // a fallback that gives a value
	} {
		cb := body(c, "dxe_main_f_", tc.fn)
		ptr := regexp.MustCompile(`\bdxt_Cipher \*x_\d+ = &\(`).MatchString(cb)
		if ptr != tc.inPlace {
			t.Errorf("C: x in %s bound to the element's address %v, want %v:\n%s", tc.fn, ptr, tc.inPlace, cb)
		}
		if tc.inPlace && strings.Contains(cb, "dxf_List_get__Cipher(") {
			t.Errorf("C: %s still calls List.get, which copies the element:\n%s", tc.fn, cb)
		}
		lb := body(ll, "@ll_dxe_main_f_", tc.fn)
		if tc.inPlace && regexp.MustCompile(`%x\.\d+ = alloca`).MatchString(lb) {
			t.Errorf("LLVM: x in %s has memory of its own, want the element's:\n%s", tc.fn, lb)
		}
		if tc.inPlace && tc.fn != "changed" && strings.Contains(lb, "llvm.memcpy") {
			// changed copies what it stores in the List, after the let.
			t.Errorf("LLVM: %s copies, want none:\n%s", tc.fn, lb)
		}
	}
}
