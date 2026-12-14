package cgen

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
)

// TestShiftLiteralNeverTraps: codeFree calls a shift by an integer
// literal below the width trap-free (litBelow), which pin relies on to
// leave it unordered beside another operand that may trap. That holds
// because constShift writes such a shift without the helper's check
// (#1332). For every kind litBelow knows, at the counts 0, 1 and the
// width less one, the generated C must have no dx_shl_ or dx_shr_ of
// that kind: were a literal-count shift ever to go back through a helper
// that can trap, this fails before pin's order could be wrong.
func TestShiftLiteralNeverTraps(t *testing.T) {
	var kinds []string
	for k := range shiftKinds {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)
	var src strings.Builder
	var calls []string
	for _, k := range kinds {
		bits := shiftKinds[k].bits
		for _, n := range []int64{0, 1, bits - 1} {
			lit := &ast.BasicLit{Kind: token.INT, Lit: fmt.Sprint(n)}
			if !litBelow(lit, bits) {
				t.Fatalf("litBelow(%d, %d) is false", n, bits)
			}
		}
		fmt.Fprintf(&src, "fn f_%s(x: %s) -> %s => (x << 0) ^ (x << 1) ^ (x >> 1) ^ (x << %d) ^ (x >> %d)\n\n", k, k, k, bits-1, bits-1)
		calls = append(calls, fmt.Sprintf("    println(f\"{f_%s(5)}\")", k))
	}
	src.WriteString("fn main() {\n" + strings.Join(calls, "\n") + "\n}\n")
	c := generateFile(t, "shifts.dx", "", []byte(src.String()))
	for _, k := range kinds {
		body := regexp.MustCompile(`(?s)dxe_main_f_f_` + k + `\([^;{]*\)\s*\{.*?\n}\n`).FindString(c)
		if body == "" {
			t.Fatalf("no f_%s in the C", k)
		}
		if strings.Contains(body, "dx_shl_") || strings.Contains(body, "dx_shr_") {
			t.Errorf("f_%s shifts by a literal count through a helper that can trap, while codeFree calls it trap-free:\n%s", k, body)
		}
	}
}
