package framesplit

import (
	"strings"
	"testing"
)

// TestDeepest holds Graph.Deepest's rule (#2447): the deepest chain's
// frames, a cycle among the runtime's own functions (dx_) counted once,
// and a cycle through one of the program's (dxe_, a recursion under
// @bound whose depth the object does not say) an error.
func TestDeepest(t *testing.T) {
	g := &Graph{
		Frames: map[string]int64{"root": 8, "dx_a": 16, "dx_b": 32, "dx_c": 64, "dxe_r": 100, "leaf": 4},
		Calls: map[string]map[string]bool{
			"root":  {"dx_a": true, "leaf": true},
			"dx_a":  {"dx_b": true},
			"dx_b":  {"dx_a": true, "dx_c": true},
			"dx_c":  {},
			"leaf":  {},
			"rec":   {"dxe_r": true},
			"dxe_r": {"dxe_r": true},
		},
	}
	d, p, err := g.Deepest("root")
	if err != nil || d != 8+16+32+64 || strings.Join(p, " > ") != "root:8 > dx_a:16 > dx_b:32 > dx_c:64" {
		t.Errorf("root: %d %v %v, want 120 through dx_a, dx_b and dx_c, the runtime's cycle once", d, p, err)
	}
	if _, _, err := g.Deepest("rec"); err == nil || !strings.Contains(err.Error(), "a recursion on the chain, dxe_r > dxe_r") {
		t.Errorf("rec: %v, want the program's recursion refused", err)
	}
}
