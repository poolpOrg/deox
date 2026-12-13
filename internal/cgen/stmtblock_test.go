package cgen

import (
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/types"
)

// TestEscapesRawPointers: escapes leaves raw pointers out because the
// checker refuses & of a temporary, even in unsafe, so no pointer a let
// keeps can point into a statement's block (stmtblock.go). If the
// checker comes to accept one of these, *T must join escapes, or a let
// of a pointer would read a slot its block gave to the next statement.
// checker testdata/err/tempborrows.dx holds the same refusals.
func TestEscapesRawPointers(t *testing.T) {
	ptrEscapes := escapes(&types.Ptr{Elem: types.Typ[types.U8]}, map[types.Type]bool{})
	for _, c := range []struct{ name, body string }{
		{"an element of a call's array", "let p: *u8 = &arr()[0]"},
		{"a call's struct", "let p: *P = &mk()"},
		{"a field of a call's struct", "let p: *int = &mk().n"},
	} {
		src := "struct P {\n    n: int\n}\n\nfn mk() -> P => P{ n: 1 }\n\nfn arr() -> [4]u8 => [4]u8{1, 2, 3, 4}\n\nfn main() {\n    unsafe {\n        " + c.body + "\n    }\n}\n"
		_, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "raw.dx", []byte(src))
		refused := false
		for _, e := range errs {
			if strings.Contains(e.Msg, "& needs a mutable variable, field, or element") {
				refused = true
			}
		}
		if !refused && !ptrEscapes {
			t.Errorf("the checker accepts & of %s (%v), and escapes leaves raw pointers out: a let of a pointer may then point into a statement's ended block; make *types.Ptr escape (stmtblock.go)", c.name, errs)
		}
	}
}
