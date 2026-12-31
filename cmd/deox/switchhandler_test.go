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
	"github.com/poolpOrg/deox/internal/target"
)

// TestSwitchLeafInterrupt: an interrupt that lands while a leaf is deep
// in its budget on a context's stack costs that stack the entry's saves
// and no more: its handler runs on the interrupt stack (#2447's second
// box). The context goes down in checked frames until less than 512
// bytes are left above the margin and calls probe, which paints the
// stack from 2 KiB to 256 bytes under its own locals and calls a leaf,
// 512 bytes of locals inside the margin, that spins while the timer's
// interrupts come under -icount (testdata/freestanding/switchleaf).
// main calls the same probe first, where no interrupt comes: what is
// written under probe's locals beyond that is the interrupts', and it
// must be some and at most the saves docs/freestanding.md names for
// each target, 208 bytes on the Cortex-M33 and 128 on riscv32's virt,
// both backends.
//
// The worst point the rule allows is a leaf at its whole bound, 7,936
// bytes (cgen.FreeLeafBudget), under a checked frame that left exactly
// the margin, 8,192: the 256 bytes between are what the budget keeps
// for an interrupt's saves, and the measured saves must fit them. No
// real leaf stands there to be interrupted: the bound is taken from the
// source, generously (each local twice, each word as 8 bytes, an
// aggregate the code makes four times more), and this leaf, some 7 KiB
// by it, writes some 560 bytes under the probe's locals. So the row
// measures the saves where a leaf deep in its bound does stand, inside
// the margin, and holds the bound's arithmetic with them: what an
// interrupt writes under the leaf is the same wherever the leaf is.
func TestSwitchLeafInterrupt(t *testing.T) {
	want := regexp.MustCompile(`^leaf: ([0-9]+) bytes under the probe's locals with no interrupt, ([0-9]+) with ([0-9]+), the probe's locals ([0-9]+) bytes above the stack's low end\nthe interrupt stack: ([0-9]+) of 2048 bytes used\n$`)
	saves := map[string]int{"mps2-an505": 208, "virt": 128}
	boardRigs(t, []string{"cortexm33", "virt"}, func(r *boardRig) {
		out, code := r.boot(r.build("testdata/freestanding/switchleaf", "switchleaf", "", false), "-icount", "shift=0")
		m := want.FindStringSubmatch(out)
		if m == nil || code != 0 {
			r.t.Fatalf("switchleaf on %s: exit %d\n%s\nwant exit 0 and the leaf's figures", r.chip.Machine, code, out)
		}
		alone, _ := strconv.Atoi(m[1])
		with, _ := strconv.Atoi(m[2])
		ticks, _ := strconv.Atoi(m[3])
		above, _ := strconv.Atoi(m[4])
		used, _ := strconv.Atoi(m[5])
		cost := with - alone
		r.t.Logf("%s: the interrupts wrote %d bytes under the leaf's locals beyond its own %d, over %d interrupts, its locals %d bytes above the stack's low end; the interrupt stack used %d bytes", r.chip.Machine, cost, alone, ticks, above, used)
		if ticks < 50 {
			r.t.Errorf("switchleaf on %s: %d interrupts while the leaf spun, want 50 at least", r.chip.Machine, ticks)
		}
		// At the worst point: a leaf at its whole bound, and the saves,
		// within the margin. The entry's saves as docs/freestanding.md
		// names them, which the measured cost is at most (a word the
		// entry stores that holds the paint, or one it reserves and does
		// not write, is not counted), and the measured cost too (rename's
		// review).
		margin := int(framesplit.FreeMargin(nil))
		if bound := saves[r.chip.Machine]; cgen.FreeLeafBudget+bound > margin {
			r.t.Errorf("switchleaf on %s: the leaf budget %d and the entry's saves %d are %d, over the margin %d", r.chip.Machine, cgen.FreeLeafBudget, bound, cgen.FreeLeafBudget+bound, margin)
		}
		if cgen.FreeLeafBudget+cost > margin {
			r.t.Errorf("switchleaf on %s: the leaf budget %d and the interrupts' %d bytes are %d, over the margin %d: a leaf at its whole bound, interrupted, would write under the margin", r.chip.Machine, cgen.FreeLeafBudget, cost, cgen.FreeLeafBudget+cost, margin)
		} else {
			r.t.Logf("%s: at the worst point the rule allows, the leaf budget %d and the %d bytes the interrupts wrote are %d of the margin %d", r.chip.Machine, cgen.FreeLeafBudget, cost, cgen.FreeLeafBudget+cost, margin)
		}
		if bound := saves[r.chip.Machine]; cost <= 0 || cost > bound {
			r.t.Errorf("switchleaf on %s: the interrupts wrote %d bytes under the leaf's locals beyond its own, want some and at most the entry's saves, %d: more is a handler on the interrupted stack", r.chip.Machine, cost, bound)
		}
		// On the M33 the leaf keeps a float, so the core saves the FPU's
		// registers with the rest, in its extended frame of 104 bytes,
		// and the entry its own: without the float the row measured 52
		// bytes (rename's review).
		if r.chip.Machine == "mps2-an505" && cost <= 128 {
			r.t.Errorf("switchleaf on %s: the interrupts wrote %d bytes, want more than 128: the FPU's registers were not saved, and the row does not take the entry's deepest frame", r.chip.Machine, cost)
		}
		if used == 0 {
			r.t.Errorf("switchleaf on %s: the interrupt stack used 0 bytes: the handler did not run there", r.chip.Machine)
		}
	})
}

// TestSwitchHostHandlerOverrun: a host's own interrupt handler that
// runs past the interrupt stack's end is a panic that names it, at the
// next switch (#2447's ninth box). The board's host is built with a
// vector table one entry longer, IRQ0, whose handler, in C
// (testdata/freestanding/hostirq.c), fills a local of 2,560 bytes on
// the 2 KiB stack it runs on: out of the program's objects, where the
// build's sum of the interrupt's chain cannot see it. The program
// (testdata/freestanding/switchhostirq) gives the switch its stack in
// a larger buffer, so that the overrun writes the buffer, runs the
// switch and pends IRQ0; the next switch's interrupt finds the canary
// gone. TestSwitchCanary's program overwrites the canary from thread
// mode, standing for such a handler; this one is the handler. On the
// Cortex-M33, both backends: on riscv32 the switch's entry is mtvec's,
// and a host has no handler of its own while it runs.
func TestSwitchHostHandlerOverrun(t *testing.T) {
	const before = "before: the interrupt stack used true\n"
	const panicked = "panic: switch: an interrupt overran the interrupt stack (switch.interrupt_stack gives it more)\n"
	boardRigs(t, []string{"cortexm33"}, func(r *boardRig) {
		out, code := r.boot(r.buildWithIRQ0(r.t, "testdata/freestanding/switchhostirq", "switchhostirq", "testdata/freestanding/hostirq.c"), "-icount", "shift=0")
		if code == 0 || out != before+panicked {
			r.t.Errorf("switchhostirq on %s: exit %d\n%s\nwant exit non-zero and exactly\n%s%s", r.chip.Machine, code, out, before, panicked)
		}
	})
}

// buildWithIRQ0 is build with the board's host given one more vector,
// IRQ0, whose handler is the C of handler: the Cortex-M boards' table
// names only the core's exceptions (internal/board's cortexm_host.c).
func (r *boardRig) buildWithIRQ0(t *testing.T, src, name, handler string) string {
	t.Helper()
	extra, err := os.ReadFile(handler)
	if err != nil {
		t.Fatal(err)
	}
	text := r.chip.Host()
	for _, edit := range [][2]string{
		{"void *const board_vectors[16] = {", "void *const board_vectors[17] = {"},
		{"\tPendSV_Handler, SysTick_Handler,\n};", "\tPendSV_Handler, SysTick_Handler,\n\tIRQ0_Handler,\n};"},
	} {
		if strings.Count(text, edit[0]) != 1 {
			t.Fatalf("the board's host has not one %q to extend its vector table at", edit[0])
		}
		text = strings.Replace(text, edit[0], edit[1], 1)
	}
	text = "void IRQ0_Handler(void);\n" + text + "\n" + string(extra)
	hsrc, hobj := filepath.Join(r.dir, name+"-host.c"), filepath.Join(r.dir, name+"-host.o")
	if err := os.WriteFile(hsrc, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	args := append(append([]string{"--target=" + r.tg.Triple(), "-std=gnu11", "-O2", "-ffunction-sections", "-fdata-sections"}, target.FreestandingFlags(r.tg)...), "-c", hsrc, "-o", hobj)
	if out, err := exec.Command("clang", args...).CombinedOutput(); err != nil {
		t.Skipf("this clang does not build for %s: %v\n%s", r.tg, err, out)
	}
	abs, _ := filepath.Abs(src)
	obj, bin := filepath.Join(r.dir, name+".o"), filepath.Join(r.dir, name+".elf")
	cmd := exec.Command(driver(t), "build", "-backend="+r.backend, "-target", r.tg.String(), "-o", obj, abs)
	cmd.Dir = r.dir
	cmd.Env = append(os.Environ(), "DEOX_CACHE="+r.cache, "DEOX_CFLAGS=-ffunction-sections -fdata-sections")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("deox build %s for %s: %v\n%s", name, r.tg, err, out)
	}
	link := []string{"-static", "--gc-sections", "-T", r.script, "-o", bin, hobj, obj}
	if r.libgcc != "" {
		link = append(link, r.libgcc)
	}
	if out, err := exec.Command("ld.lld", link...).CombinedOutput(); err != nil {
		if r.libgcc == "" && strings.Contains(string(out), "undefined symbol: __") {
			t.Skipf("no bare-metal gcc for the libgcc %s's link needs:\n%s", name, out)
		}
		t.Fatalf("linking %s for %s: %v\n%s", name, r.tg, err, out)
	}
	return bin
}
