package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/cgen"
	"github.com/poolpOrg/deox/internal/framesplit"
)

// TestSwitchIrqSum is the proof of std/runtime/switch's interrupt stack
// (#2447), in every mode a none build is made in, on the Cortex-M33 and
// riscv32, both backends. Two sums:
//   - what runs on the interrupt stack, the deepest of pick's unchecked
//     face (its entry, the face, the body), dx_context_switch_irq's
//     chain and the interrupt's panic, dx_panic_interrupt's: the build
//     measures it and refuses it past the 1 KiB the package keeps for
//     itself of its 2 KiB (checkIrqStack), and this reads the figure
//     it prints, and the room;
//   - what may run in a context's margin, the larger of the leaf budget
//     and the runtime's deepest C chain, with what the entry saves on
//     the context's own stack, within the margin, from this test's
//     own reading of the object: the frames clang reports for each
//     function (-fstack-size-section) along the calls its relocations
//     name, each chain's deepest path.
//
// A call to a function the object does not define, the host's hooks,
// counts nothing: the host's frames are the host's to budget.
func TestSwitchIrqSum(t *testing.T) {
	// Versioned or beside clang, as llvmTool finds them.
	tools := map[string]string{}
	for _, tool := range []string{"llvm-readobj"} {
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
		out, err := cmd.CombinedOutput()
		if err != nil {
			r.t.Fatalf("deox build %s: %v\n%s", mode, err, out)
		}
		// What runs on the interrupt stack: the build measures it from
		// its own objects and says so (checkIrqStack), refusing what
		// goes past the package's share.
		m := regexp.MustCompile(`deox: runtime/switch's interrupt runs at most ([0-9]+) bytes deep on its interrupt stack, of the ([0-9]+) it keeps for itself, room (-?[0-9]+): (.*)\n`).FindSubmatch(out)
		if m == nil {
			r.t.Fatalf("%s, %s: the build does not say how deep the interrupt runs:\n%s", r.chip.Machine, mode, out)
		}
		irq, _ := strconv.Atoi(string(m[1]))
		own, _ := strconv.Atoi(string(m[2]))
		room, _ := strconv.Atoi(string(m[3]))
		if own != switchIrqOwn || room != own-irq {
			r.t.Errorf("%s, %s: the build keeps %d with room %d for a chain of %d, want switchIrqOwn, %d, less the chain", r.chip.Machine, mode, own, room, irq, switchIrqOwn)
		}
		r.t.Logf("%s, %s, %s: the interrupt stack: its deepest chain, measured by the build from its frames, %d bytes, of the package's own share %d (2,048 less the host's 1,024, constants): room %d; the chain: %s", r.chip.Machine, r.backend, mode, irq, own, room, m[4])
		// The same chains with the frames clang put in the object
		// (-fstack-size-section), not the build's reports: the build
		// says no less.
		g := readFrames(r.t, obj, tools["llvm-readobj"])
		seen, seenPath := 0, ""
		for _, f := range []string{"runtime_switch_pick_unchecked", "dx_context_switch_irq", "dx_panic_interrupt"} {
			if _, ok := g.Calls[f]; !ok {
				r.t.Fatalf("%s: the object has no %s", r.chip.Machine, f)
			}
			d, p, err := g.Deepest(f)
			if err != nil {
				r.t.Fatal(err)
			}
			if int(d) > seen {
				seen, seenPath = int(d), strings.Join(p, " > ")
			}
		}
		if seen > irq {
			r.t.Errorf("%s, %s: the object's frames give a chain of %d, deeper than the build's %d: %s", r.chip.Machine, mode, seen, irq, seenPath)
		}
		// pick is @nopanic: nothing it reaches, in any mode, is a way into
		// a panic, which would unwind on the interrupt stack. The
		// checker's proof covers what can run; this holds the object to
		// it, a call that cannot run included, since the build's measure
		// counts it (#2447: at -O0 a checked shift's panic, proved
		// unreachable, was a call into dx_panic_cstr and the unwind).
		if bad := panicReach(g, "runtime_switch_pick_unchecked"); bad != "" {
			r.t.Errorf("%s, %s, %s: pick's unchecked entry reaches a panic in the object: %s", r.chip.Machine, r.backend, mode, bad)
		}
		// The runtime's own C chains. Its direct calls of the program's
		// code are dx_start's of the globals' initialiser and of main,
		// both checked (main always, cgen's leaf.go; dxg_init's prologue
		// checks the stack, its frame not a leaf's) and so run above the
		// margin, not in it: such a call ends the chain. Any other direct
		// call of a dxe_, dxx_ or dxg_ function from the runtime could
		// be of an unchecked leaf or a
		// @nopanic body, whose frames would add to the chain's in the
		// margin, and fails here (main's review). The runtime's other
		// ways into the program are through pointers, a type's drop,
		// trace and fields: a drop is never a leaf, and a function value
		// is always checked on entry (leaf.go).
		rt := &framesplit.Graph{Frames: g.Frames, Calls: map[string]map[string]bool{}}
		for f, cs := range g.Calls {
			rt.Calls[f] = map[string]bool{}
			for c := range cs {
				program := strings.HasPrefix(c, "dxe_") || strings.HasPrefix(c, "dxx_") || strings.HasPrefix(c, "dxg_")
				switch {
				case !program:
					rt.Calls[f][c] = true
				case strings.HasPrefix(f, "dx_") && !(f == "dx_start" && (c == "dxe_main_f_main" || c == "dxg_init")):
					r.t.Errorf("%s, %s: the runtime's %s calls the program's %s directly, which the margin's sum does not count: add its frames, or say why it checks", r.chip.Machine, mode, f, c)
				}
			}
		}
		deepC, cPath := 0, ""
		for f := range rt.Calls {
			if strings.HasPrefix(f, "dx_") {
				d, p, err := rt.Deepest(f)
				if err != nil {
					r.t.Fatal(err)
				}
				if int(d) > deepC {
					deepC, cPath = int(d), strings.Join(p, " > ")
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

// readFrames reads obj's frames (llvm-readobj --stack-sizes) and its
// calls, from its relocations as the build reads them
// (framesplit.ObjectCalls): a reading of the frames of its own beside
// the build's, which has them from the compiler's -fstack-usage reports.
// Not llvm-objdump's call relocations: at -O0 on riscv32 its
// disassembly of a function can stop after a few instructions, and the
// calls after them were missed (#2447, a -g chain of 960 read as 240).
func readFrames(t *testing.T, obj, readobj string) *framesplit.Graph {
	t.Helper()
	g, err := framesplit.ObjectCalls(obj)
	if err != nil {
		t.Fatal(err)
	}
	ss, err := exec.Command(readobj, "--stack-sizes", obj).CombinedOutput()
	if err != nil {
		t.Fatalf("llvm-readobj: %v\n%s", err, ss)
	}
	re := regexp.MustCompile(`Functions: \[([^\]]*)\]\s*\n\s*Size: (0x[0-9A-Fa-f]+|[0-9]+)`)
	for _, m := range re.FindAllStringSubmatch(string(ss), -1) {
		n, _ := strconv.ParseInt(m[2], 0, 64)
		for _, f := range strings.Split(m[1], ",") {
			g.Frames[strings.TrimSpace(f)] = n
		}
	}
	if len(g.Frames) == 0 {
		t.Fatalf("%s has no stack sizes: was it compiled with -fstack-size-section?\n%s", obj, ss)
	}
	return g
}

// panicReach is the first path from root, in g, to a function a panic
// starts or unwinds through, or "" when there is none.
func panicReach(g *framesplit.Graph, root string) string {
	panics := func(f string) bool {
		return strings.HasPrefix(f, "dx_panic") || f == "dx_unwind" || f == "dx_stack_overflow" || f == "dx_host_panic"
	}
	seen := map[string]bool{}
	var walk func(f string, path []string) string
	walk = func(f string, path []string) string {
		path = append(path, f)
		if panics(f) {
			return strings.Join(path, " > ")
		}
		if seen[f] {
			return ""
		}
		seen[f] = true
		callees := make([]string, 0, len(g.Calls[f]))
		for c := range g.Calls[f] {
			callees = append(callees, c)
		}
		sort.Strings(callees)
		for _, c := range callees {
			if p := walk(c, path); p != "" {
				return p
			}
		}
		return ""
	}
	return walk(root, nil)
}

// TestSwitchIrqRefused: a build whose interrupt runs deeper than the
// package keeps of its interrupt stack is refused (#2447): a copy of
// std whose pick holds a 1,200-byte array, its frame past the 1,024,
// does not build, and the error says how deep, by how much and through
// what.
func TestSwitchIrqRefused(t *testing.T) {
	boardRigs(t, []string{"cortexm33", "virt"}, func(r *boardRig) {
		std := filepath.Join(r.dir, "std-fat-pick")
		copyTree(r.t, filepath.Join("..", "..", "std"), std)
		file := filepath.Join(std, "runtime", "switch", "switch_none.dx")
		text, err := os.ReadFile(file)
		if err != nil {
			r.t.Fatal(err)
		}
		const at = "        let c = atomic.load(&cur, atomic.Order.Relaxed) & 7\n"
		if !strings.Contains(string(text), at) {
			r.t.Fatalf("pick's first line is not where the test puts the array: %s", file)
		}
		// Its address kept in a binding of the package, as pick keeps
		// sps', so that the array is in pick's frame whatever the
		// optimiser sees.
		fat := at + "        let mut spare = [300]u32{}\n        atomic.store(&spare[0], c, atomic.Order.Relaxed)\n        atomic.store(&spare_at, u32.truncate(ffi.address(&spare[0])), atomic.Order.Relaxed)\n"
		edited := strings.Replace(string(text), at, fat, 1) + "\nlet mut spare_at: u32 = 0\n"
		if err := os.WriteFile(file, []byte(edited), 0o644); err != nil {
			r.t.Fatal(err)
		}
		src, _ := filepath.Abs("testdata/freestanding/switchdeep")
		cmd := exec.Command(driver(r.t), "build", "-backend="+r.backend, "-target", r.tg.String(), "-o", filepath.Join(r.dir, "fat.o"), src)
		cmd.Dir = r.dir
		cmd.Env = append(os.Environ(), "DEOX_CACHE="+r.t.TempDir(), "DEOX_STD="+std)
		out, err := cmd.CombinedOutput()
		want := regexp.MustCompile(`deox build -target \S+: runtime/switch's interrupt runs ([0-9]+) bytes deep on its stack, over the 1024 the package keeps of its 2 KiB for itself, by ([0-9]+), through runtime_switch_pick_unchecked:[0-9]+ > .*\(each function's frame in bytes, from the compiler's -fstack-usage\): .*a larger switch.interrupt_stack does not change the share, which is the package's own \(docs/freestanding.md, "The interrupt's stack"\)\n`)
		m := want.FindSubmatch(out)
		if err == nil || m == nil {
			r.t.Fatalf("%s: the build with a fat pick: %v\n%s\nwant it refused, naming pick's chain", r.chip.Machine, err, out)
		}
		deep, _ := strconv.Atoi(string(m[1]))
		by, _ := strconv.Atoi(string(m[2]))
		if deep < 1200 || by != deep-1024 {
			r.t.Errorf("%s: refused at %d, by %d: want at least the array's 1,200, and by the chain less 1,024", r.chip.Machine, deep, by)
		}
		r.t.Logf("%s, %s: %s", r.chip.Machine, r.backend, strings.TrimSpace(string(out)))
	})
}

// TestSwitchIrqHeldWalkUnset: a call through a function pointer held in
// a variable gives the build's measure of the interrupt stack no edge,
// its relocation naming the variable (framesplit's readObject). The one
// on its chains is dx_panic_interrupt's of dx_held_walk, which only the
// tasks' runtime, a hosted one, sets: the none runtime reads it and
// never stores to it, so it is NULL there and calls nothing. The day a
// none store comes, this fails and asks for the edge (asm's review of
// #2478).
func TestSwitchIrqHeldWalkUnset(t *testing.T) {
	_, rt := cgen.FreestandingRuntime()
	if !strings.Contains(rt, "dx_held_walk(") {
		t.Fatalf("the none runtime calls no dx_held_walk: the row reads the wrong source")
	}
	if m := regexp.MustCompile(`dx_held_walk\s*=[^=][^\n]*`).FindString(rt); m != "" {
		t.Errorf("the none runtime stores to dx_held_walk (%q): the interrupt's panic calls through it, and the build's measure of the interrupt stack does not see the function it holds: give it an edge, or keep the store out of none", m)
	}
}

// TestProvenOpsNoPanicReach: an operation the checker proved cannot
// trap leaves no panic in a @nopanic function's object, in every mode,
// -g's -O0 included, on both backends (#2473): a shift by a masked
// count, by a constant, a division by a constant or a tested divisor,
// an unsigned remainder, a compound >>=, a nonnegative conversion. The
// helpers' checks had kept a call of the panic at -O0, which the
// interrupt stack's measure follows (TestSwitchIrqSum's panic row).
func TestProvenOpsNoPanicReach(t *testing.T) {
	src, _ := filepath.Abs("testdata/freestanding/provenops.dx")
	fns := []string{"shr_var", "shl_var", "shr_const", "div_const", "rem_const", "sdiv_const", "div_tested", "shr_assign", "conv_nonneg"}
	boardRigs(t, []string{"cortexm33", "virt"}, func(r *boardRig) {
		for _, mode := range []string{"release", "-g"} {
			obj := filepath.Join(r.dir, "provenops-"+strings.TrimPrefix(mode, "-")+".o")
			args := []string{"build", "-backend=" + r.backend, "-target", r.tg.String(), "-o", obj, src}
			if mode != "release" {
				args = append([]string{"build", mode}, args[1:]...)
			}
			cmd := exec.Command(driver(r.t), args...)
			cmd.Dir = r.dir
			cmd.Env = append(os.Environ(), "DEOX_CACHE="+r.cache)
			if out, err := cmd.CombinedOutput(); err != nil {
				r.t.Fatalf("deox build %s: %v\n%s", mode, err, out)
			}
			g, err := framesplit.ObjectCalls(obj)
			if err != nil {
				r.t.Fatal(err)
			}
			found := 0
			for _, f := range fns {
				body := "dxe_main_f_" + f + "_np"
				if r.backend == "llvm" {
					body = "ll_dxe_main_f_" + f
				}
				if _, ok := g.Calls[body]; !ok {
					// Inlined into its caller by an optimized C build.
					continue
				}
				found++
				if p := panicReach(g, body); p != "" {
					r.t.Errorf("%s, %s, %s: %s, proven, reaches a panic: %s", r.chip.Machine, r.backend, mode, f, p)
				}
			}
			if mode == "-g" && found != len(fns) {
				r.t.Errorf("%s, %s, -g: %d of the %d bodies in the object", r.chip.Machine, r.backend, found, len(fns))
			}
		}
	})
}
