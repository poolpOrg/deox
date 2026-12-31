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
// the interrupt stack's chain stopped at the face). Such a function
// with no line in the compiler's report, as clang 18 writes none for
// it, has a frame of 0, read from its bytes; another function with no
// line is an error on a chain, not a frame of 0.
func TestObjectGraphThumbTailCall(t *testing.T) {
	if _, err := exec.LookPath("clang"); err != nil {
		t.Skipf("no %s", "clang")
	}
	dir := t.TempDir()
	src, obj := filepath.Join(dir, "tail.c"), filepath.Join(dir, "tail.o")
	code := "int callee(int);\n" +
		"int face(int x) { return callee(x); }\n" +
		"int busy(int x) { volatile int a[16]; a[x & 15] = x; return callee(a[3]) + 1; }\n"
	if err := os.WriteFile(src, []byte(code), 0o644); err != nil {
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
	// The report without face's line and busy's, as clang 18 leaves
	// face's out.
	su, err := os.ReadFile(SU(obj))
	if err != nil {
		t.Fatal(err)
	}
	var kept []string
	for _, line := range strings.SplitAfter(string(su), "\n") {
		if !strings.Contains(line, ":face\t") && !strings.Contains(line, ":busy\t") {
			kept = append(kept, line)
		}
	}
	if err := os.WriteFile(SU(obj), []byte(strings.Join(kept, "")), 0o644); err != nil {
		t.Fatal(err)
	}
	g, err = ObjectGraph(obj)
	if err != nil {
		t.Fatal(err)
	}
	if d, _, err := g.Deepest("face"); err != nil || d != 0 {
		t.Errorf("face, one b.w, with no report line: %d, %v; want a frame of 0 from its bytes", d, err)
	}
	if _, _, err := g.Deepest("busy"); err == nil || !strings.Contains(err.Error(), "busy, on the chain busy, has no frame") {
		t.Errorf("busy, a frame of its own, with no report line: %v, want an error", err)
	}
}

// TestObjectGraphBranchOnlyFrame: on each architecture the build
// measures, a function whose body is one tail branch, with its report
// line taken out, has a frame of 0 read from its bytes (branchFrame):
// riscv32's tail, AArch64's b and x86-64's jmp, as Thumb's b.w in
// TestObjectGraphThumbTailCall.
func TestObjectGraphBranchOnlyFrame(t *testing.T) {
	if _, err := exec.LookPath("clang"); err != nil {
		t.Skipf("no %s", "clang")
	}
	for _, c := range []struct {
		name  string
		flags []string
	}{
		{"riscv32", []string{"--target=riscv32-unknown-elf", "-march=rv32imac", "-mabi=ilp32"}},
		{"arm64", []string{"--target=aarch64-none-elf"}},
		{"amd64", []string{"--target=x86_64-unknown-none-elf", "-mno-red-zone"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			src, obj := filepath.Join(dir, "tail.c"), filepath.Join(dir, "tail.o")
			if err := os.WriteFile(src, []byte("int callee(int);\nint face(int x) { return callee(x); }\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			args := append(append([]string{}, c.flags...), "-O2", "-fomit-frame-pointer", "-ffunction-sections", "-fstack-usage", "-c", "-o", obj, src)
			if out, err := exec.Command("clang", args...).CombinedOutput(); err != nil {
				t.Skipf("no clang backend for %s: %v\n%s", c.name, err, out)
			}
			g, err := ObjectGraph(obj)
			if err != nil {
				t.Fatal(err)
			}
			if n, ok := g.Frames["face"]; !ok || n != 0 || !g.branchOnly["face"] {
				t.Skipf("this clang does not make face one branch: its frame %d (%v), one branch %v", n, ok, g.branchOnly["face"])
			}
			su, err := os.ReadFile(SU(obj))
			if err != nil {
				t.Fatal(err)
			}
			var kept []string
			for _, line := range strings.SplitAfter(string(su), "\n") {
				if !strings.Contains(line, ":face\t") {
					kept = append(kept, line)
				}
			}
			if err := os.WriteFile(SU(obj), []byte(strings.Join(kept, "")), 0o644); err != nil {
				t.Fatal(err)
			}
			g, err = ObjectGraph(obj)
			if err != nil {
				t.Fatal(err)
			}
			if d, _, err := g.Deepest("face"); err != nil || d != 0 || !g.Calls["face"]["callee"] {
				t.Errorf("face, one branch, with no report line: %d, %v, calls %v; want a frame of 0 and its call", d, err, g.Calls["face"])
			}
		})
	}
}

// TestObjectGraphStackSizes: where the report leaves functions out, as
// clang 18's leaves out each with no frame (#2478's dispatches: pick's
// face, __aeabi_memclr), ObjectGraph takes their frames from the
// object's .stack_sizes section (-fstack-size-section): with the report
// gone, every frame is the one it gave, on Thumb's REL and riscv32's
// and amd64's RELA.
func TestObjectGraphStackSizes(t *testing.T) {
	if _, err := exec.LookPath("clang"); err != nil {
		t.Skipf("no %s", "clang")
	}
	code := "void *memset(void *, int, unsigned long);\n" +
		"void *clear(void *d, unsigned long n) { return memset(d, 0, n); }\n" +
		"int callee(int);\n" +
		"int face(int x) { return callee(x); }\n" +
		"int busy(int x) { volatile int a[16]; a[x & 15] = x; return callee(a[3]) + 1; }\n"
	for _, c := range []struct {
		name  string
		flags []string
	}{
		{"arm", []string{"--target=thumbv8m.main-none-eabi", "-mcpu=cortex-m33"}},
		{"riscv32", []string{"--target=riscv32-unknown-elf", "-march=rv32imac", "-mabi=ilp32"}},
		{"amd64", []string{"--target=x86_64-unknown-none-elf", "-mno-red-zone"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			src, obj := filepath.Join(dir, "t.c"), filepath.Join(dir, "t.o")
			if err := os.WriteFile(src, []byte(code), 0o644); err != nil {
				t.Fatal(err)
			}
			args := append(append([]string{}, c.flags...), "-O2", "-ffunction-sections", "-fstack-usage", "-fstack-size-section", "-c", "-o", obj, src)
			if out, err := exec.Command("clang", args...).CombinedOutput(); err != nil {
				t.Skipf("no clang backend for %s: %v\n%s", c.name, err, out)
			}
			full, err := ObjectGraph(obj)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(SU(obj)); err != nil {
				t.Fatal(err)
			}
			g, err := ObjectGraph(obj)
			if err != nil {
				t.Fatal(err)
			}
			for _, f := range []string{"clear", "face", "busy"} {
				want, ok := full.Frames[f]
				if !ok {
					t.Fatalf("%s has no report line to compare with", f)
				}
				got, ok := g.Frames[f]
				if !ok || got != want {
					t.Errorf("%s with no report: frame %d (%v), want %d from .stack_sizes, as the report said", f, got, ok, want)
				}
			}
			if _, _, err := g.Deepest("busy"); err != nil {
				t.Errorf("busy with its frame from .stack_sizes: %v", err)
			}
		})
	}
}
