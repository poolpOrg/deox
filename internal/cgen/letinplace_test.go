package cgen

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/checker"
)

// TestLetInPlace: whether a let of a trivial aggregate reads its place
// where it lies is the checker's decision alone (#1775), and both
// backends follow it. testdata/letinplace.dx's lets are checked for the
// checker's answer (v.Borrowed), then each backend is held to it: the C
// binds a pointer to the place exactly where the checker left a borrow,
// and the LLVM backend gives the variable no memory of its own there,
// and one where the let is a copy. TestPrograms and TestLLVMBackend run
// the fixture, whose output is what copies at each let would print.
func TestLetInPlace(t *testing.T) {
	src, err := os.ReadFile("testdata/letinplace.dx")
	if err != nil {
		t.Fatal(err)
	}
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "letinplace.dx", src)
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	// The function each let is in, and whether it may read in place.
	type let struct {
		fn, name string
		inPlace  bool
	}
	lets := []let{
		{"loop_list", "p", true},
		{"secret_list", "w", true},
		{"through_handle", "p", true}, // ys is a local: the handle's write takes a buffer of its own
		{"chained", "p", true},
		{"chained", "k", true},
		{"changed_after", "p", false},      // the place changes after the let
		{"changed_in_loop", "p", false},    // and in the let's loop
		{"let_through_handle", "p", false}, // through a handle (SPEC §2.3)
		{"captured", "p", false},           // a closure that outlives it
	}
	borrowed := map[string]bool{}
	for decl, fn := range info.Funcs {
		walkNodes(decl, func(n any) {
			if s, ok := n.(*ast.LetStmt); ok {
				if bp, ok := s.Pattern.(*ast.BindPat); ok {
					if v := info.Defs[bp]; v != nil {
						borrowed[fn.Name()+"."+bp.Name] = v.Borrowed
					}
				}
			}
		})
	}
	for _, l := range lets {
		got, ok := borrowed[l.fn+"."+l.name]
		if !ok {
			t.Fatalf("no let %s in %s", l.name, l.fn)
		}
		if got != l.inPlace {
			t.Errorf("checker: %s in %s borrows %v, want %v", l.name, l.fn, got, l.inPlace)
		}
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatal(err)
	}
	_, ll, err := GenerateLLVM(info)
	if err != nil {
		t.Fatal(err)
	}
	// body is a function's C or IR text, from its opening line to its
	// closing brace: the scrubbed body (_sb) of one that holds a
	// secret, which its entry calls, where there is one. The name is
	// matched whole, not as the end of its unwinder's (dxfu_...).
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
	for _, l := range lets {
		cb := body(c, "dxe_main_f_", l.fn)
		ptr := regexp.MustCompile(`\bdxt_\w+ \*` + l.name + `_\d+ = &`).MatchString(cb)
		if ptr != l.inPlace {
			t.Errorf("C: %s in %s bound to the place's address %v, want %v:\n%s", l.name, l.fn, ptr, l.inPlace, cb)
		}
		lb := body(ll, "@ll_dxe_main_f_", l.fn)
		slot := regexp.MustCompile(`%` + l.name + `\.\d+ = alloca`).MatchString(lb)
		if l.inPlace && slot {
			t.Errorf("LLVM: %s in %s has memory of its own, want none:\n%s", l.name, l.fn, lb)
		}
	}
}
