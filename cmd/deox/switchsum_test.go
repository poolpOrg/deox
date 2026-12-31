package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/cgen"
	"github.com/poolpOrg/deox/internal/framesplit"
)

// TestSwitchIrqSum is the proof of std/runtime/switch's interrupt stack
// (#2447), computed from a built program's object: the frames clang
// reports for each function (-fstack-size-section) along the calls its
// relocations name, each chain's deepest path. Two sums, on the
// Cortex-M33 and riscv32, both backends:
//   - what runs on the interrupt stack, the deepest of pick's unchecked
//     face (its entry, the face, the body), dx_context_switch's chain
//     and the overrun's panic, within the 1 KiB the package keeps for
//     itself of its 2 KiB (interrupt_stack_bytes);
//   - what may run in a context's margin, the larger of the leaf budget
//     and the runtime's deepest C chain, with what the entry saves on
//     the context's own stack, within the margin.
//
// A call to a function the object does not define, the host's hooks,
// counts nothing: the host's frames are the host's to budget.
func TestSwitchIrqSum(t *testing.T) {
	// Versioned or beside clang, as llvmTool finds them.
	tools := map[string]string{}
	for _, tool := range []string{"llvm-readobj", "llvm-objdump"} {
		if tools[tool] = llvmTool(tool); tools[tool] == "" {
			t.Skipf("no %s", tool)
		}
	}
	// What stays on a context's stack for an interrupt, constants of the
	// cores and of the entries' own code: on the Cortex-M33 the core's
	// frame with the FPU registers (104, architectural) and PendSV's
	// stores (s16-s31, 64; r4-r11 and lr and a word of padding, 40); on
	// riscv32 the entry's 128.
	type save struct {
		total int
		what  string
	}
	saves := map[string]save{
		"arm":     {104 + 64 + 40, "the core's FPU frame 104 + PendSV's stores 64 + 40"},
		"riscv32": {128, "the trap entry's stores 128"},
	}
	boardRigs(t, []string{"cortexm33", "virt"}, func(r *boardRig) {
		// Every mode a none build is made in: the release build, -g's (at
		// -O0) and -fast's (the leader's review: #2457 measured release
		// alone).
		for _, mode := range []string{"release", "-g", "-fast"} {
			irqSumRow(r, mode, tools, saves[r.tg.Arch].total, saves[r.tg.Arch].what)
		}
	})
}

// irqSumRow is one mode's row of TestSwitchIrqSum.
func irqSumRow(r *boardRig, mode string, tools map[string]string, saveTotal int, saveWhat string) {
	{
		obj := filepath.Join(r.dir, "switchdeep-sum.o")
		src, _ := filepath.Abs("testdata/freestanding/switchdeep")
		args := []string{"build", "-backend=" + r.backend, "-target", r.tg.String(), "-o", obj, src}
		if mode != "release" {
			args = append([]string{"build", mode}, args[1:]...)
		}
		cmd := exec.Command(driver(r.t), args...)
		cmd.Dir = r.dir
		cmd.Env = append(os.Environ(), "DEOX_CACHE="+r.cache, "DEOX_CFLAGS=-ffunction-sections -fdata-sections -fstack-size-section")
		if out, err := cmd.CombinedOutput(); err != nil {
			r.t.Fatalf("deox build: %v\n%s", err, out)
		}
		g := readFrames(r.t, obj, tools["llvm-readobj"], tools["llvm-objdump"])
		irq, irqPath := 0, ""
		for _, f := range []string{"runtime_switch_pick_unchecked", "dx_context_switch_irq", "dx_panic_interrupt"} {
			if _, ok := g.calls[f]; !ok {
				r.t.Fatalf("%s: the object has no %s", r.chip.Machine, f)
			}
			if d, p := g.depth(f); d > irq {
				irq, irqPath = d, p
			}
		}
		// The package's 2 KiB (switch.interrupt_stack_bytes, a constant),
		// less the 1 KiB kept for a host's handlers and nesting.
		own := 2048 - 1024
		r.t.Logf("%s, %s, %s: the interrupt stack: its deepest chain, measured from this build's frames, %d bytes, of the package's own share %d (2,048 less the host's 1,024, constants): room %d; the chain: %s", r.chip.Machine, r.backend, mode, irq, own, own-irq, irqPath)
		if irq > own {
			r.t.Errorf("%s, %s: the interrupt's chain, measured, grew to %d bytes, %d over the package's own share of its interrupt stack, %d: %s", r.chip.Machine, mode, irq, irq-own, own, irqPath)
		}
		deepC, cPath := 0, ""
		for f := range g.calls {
			if strings.HasPrefix(f, "dx_") {
				if d, p := g.depth(f); d > deepC {
					deepC, cPath = d, p
				}
			}
		}
		margin := int(framesplit.FreeMargin(nil))
		leaf := cgen.FreeLeafBudget
		used := max(leaf, deepC) + saveTotal
		r.t.Logf("%s, %s, %s: a context's margin: max(the leaf budget %d, cgen's constant; the runtime's deepest C chain %d, measured: %s) + the saves %d, constants (%s) = %d, of the margin %d (deox_free.h's DX_STACK_MARGIN, a constant): room %d", r.chip.Machine, r.backend, mode, leaf, deepC, cPath, saveTotal, saveWhat, used, margin, margin-used)
		if used > margin {
			grew := "the leaf budget or the saves, constants, grew, or the margin shrank"
			if deepC > leaf {
				grew = "the runtime's deepest C chain, measured, grew past the leaf budget"
			}
			r.t.Errorf("%s, %s: what may run in a context's margin, %d bytes, is %d over it, %d: %s", r.chip.Machine, mode, used, used-margin, margin, grew)
		}
	}
}

// frameGraph is an object's functions: each one's frame, and what it
// calls.
type frameGraph struct {
	size  map[string]int
	calls map[string]map[string]bool
	memo  map[string]int
	path  map[string]string
}

// readFrames reads obj's frames (llvm-readobj --stack-sizes) and its
// calls (the call relocations llvm-objdump -dr shows).
func readFrames(t *testing.T, obj, readobj, objdump string) *frameGraph {
	t.Helper()
	g := &frameGraph{size: map[string]int{}, calls: map[string]map[string]bool{}, memo: map[string]int{}, path: map[string]string{}}
	ss, err := exec.Command(readobj, "--stack-sizes", obj).CombinedOutput()
	if err != nil {
		t.Fatalf("llvm-readobj: %v\n%s", err, ss)
	}
	re := regexp.MustCompile(`Functions: \[([^\]]*)\]\s*\n\s*Size: (0x[0-9A-Fa-f]+|[0-9]+)`)
	for _, m := range re.FindAllStringSubmatch(string(ss), -1) {
		n, _ := strconv.ParseInt(m[2], 0, 64)
		for _, f := range strings.Split(m[1], ",") {
			g.size[strings.TrimSpace(f)] = int(n)
		}
	}
	if len(g.size) == 0 {
		t.Fatalf("%s has no stack sizes: was it compiled with -fstack-size-section?\n%s", obj, ss)
	}
	dis, err := exec.Command(objdump, "-dr", "--no-show-raw-insn", obj).CombinedOutput()
	if err != nil {
		t.Fatalf("llvm-objdump: %v\n%s", err, dis)
	}
	fn := regexp.MustCompile(`^[0-9a-f]+ <([^>]+)>:`)
	call := regexp.MustCompile(`R_(ARM_THM_CALL|ARM_THM_JUMP24|ARM_CALL|ARM_JUMP24|RISCV_CALL_PLT|RISCV_CALL|RISCV_JAL|AARCH64_CALL26|AARCH64_JUMP26|X86_64_PLT32)\s+(\S+)`)
	cur := ""
	for _, line := range strings.Split(string(dis), "\n") {
		if m := fn.FindStringSubmatch(line); m != nil {
			if !strings.HasPrefix(m[1], ".L") && !strings.HasPrefix(m[1], "$") {
				cur = m[1]
				if g.calls[cur] == nil {
					g.calls[cur] = map[string]bool{}
				}
			}
			continue
		}
		if m := call.FindStringSubmatch(line); m != nil && cur != "" {
			// The addend after the name: +N, or x86-64's -0x4.
			to, _, _ := strings.Cut(m[2], "+")
			to, _, _ = strings.Cut(to, "-")
			if to != cur && !strings.HasPrefix(to, ".") {
				g.calls[cur][to] = true
			}
		}
	}
	return g
}

// depth is the deepest chain of frames from f, and its path; a cycle
// counts its frames once.
func (g *frameGraph) depth(f string) (int, string) {
	return g.walk(f, map[string]bool{})
}

func (g *frameGraph) walk(f string, on map[string]bool) (int, string) {
	if d, ok := g.memo[f]; ok {
		return d, g.path[f]
	}
	if on[f] {
		return 0, f + " (again)"
	}
	on[f] = true
	best, bp := 0, ""
	for c := range g.calls[f] {
		if d, p := g.walk(c, on); d > best {
			best, bp = d, p
		}
	}
	delete(on, f)
	d, p := g.size[f]+best, f+":"+strconv.Itoa(g.size[f])
	if bp != "" {
		p += " > " + bp
	}
	g.memo[f], g.path[f] = d, p
	return d, p
}
