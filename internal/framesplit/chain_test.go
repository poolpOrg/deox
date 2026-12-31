package framesplit

import (
	"debug/elf"
	"os"
	"os/exec"
	"path/filepath"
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

// TestObjectGraphThumbTailCall: on the Cortex-M33 a function that is a
// tail call alone, b.w at its first byte, has its call's relocation at
// offset 0 while its symbol's value is 1, the Thumb bit. ObjectGraph
// reads the call (#2478's dispatch: CI's clang made pick's face so, and
// the interrupt stack's chain stopped at the face). A function on a
// chain with no frame in a report is an error, not a frame of 0.
func TestObjectGraphThumbTailCall(t *testing.T) {
	if _, err := exec.LookPath("clang"); err != nil {
		t.Skipf("no %s", "clang")
	}
	dir := t.TempDir()
	src, obj := filepath.Join(dir, "tail.c"), filepath.Join(dir, "tail.o")
	if err := os.WriteFile(src, []byte("int callee(int);\nint face(int x) { return callee(x); }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("clang", "--target=thumbv8m.main-none-eabi", "-mcpu=cortex-m33", "-O2", "-fomit-frame-pointer", "-ffunction-sections", "-fstack-usage", "-c", "-o", obj, src)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("no clang backend for thumbv8m: %v\n%s", err, out)
	}
	// The case is the one only when the call is at the function's first
	// byte.
	f, err := elf.Open(obj)
	if err != nil {
		t.Fatal(err)
	}
	atZero := false
	for _, sec := range f.Sections {
		if sec.Type == elf.SHT_REL && sec.Name == ".rel.text.face" {
			data, _ := sec.Data()
			for _, r := range relocations(f, false, data) {
				atZero = atZero || r.off == 0
			}
		}
	}
	f.Close()
	if !atZero {
		t.Skip("this clang does not make face a tail call at its first byte")
	}
	g, err := ObjectGraph(obj)
	if err != nil {
		t.Fatal(err)
	}
	if !g.Calls["face"]["callee"] {
		t.Errorf("face's calls: %v, want callee, its tail call at offset 0", g.Calls["face"])
	}
	delete(g.Frames, "face")
	if _, _, err := g.Deepest("face"); err == nil || !strings.Contains(err.Error(), "face, on the chain face, has no frame") {
		t.Errorf("face without its frame: %v, want an error", err)
	}
}
