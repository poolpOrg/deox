package main

import (
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// TestSwitchDeepContext: std/runtime/switch's interrupt does not take
// its room from the context it interrupts (#2447). A context goes down
// in checked frames until less than 4 KiB is left above the runtime's
// margin and stays there for 50 interrupts, each a switch to main and
// back (testdata/freestanding/switchdeep). Before #2447 the entries
// called pick through its checked entry, which wanted its bound,
// 6,384 bytes, free above the margin: the first tick there was a
// stack-overflow panic in the handler. On the Cortex-M33 and riscv32's
// virt, both backends.
func TestSwitchDeepContext(t *testing.T) {
	want := regexp.MustCompile(`^deep: 50 interrupts with ([0-9]+) bytes above the margin, ([0-9]+) levels down\nthe interrupt stack: ([0-9]+) of 2048 bytes used\n$`)
	boardRigs(t, []string{"cortexm33", "virt"}, func(r *boardRig) {
		out, code := r.boot(r.build("testdata/freestanding/switchdeep", "switchdeep", "", false), "-icount", "shift=0")
		if m := want.FindStringSubmatch(out); m == nil || code != 0 {
			r.t.Errorf("switchdeep on %s: exit %d\n%s\nwant exit 0 and 50 interrupts taken deep in the context", r.chip.Machine, code, out)
		} else {
			r.t.Logf("%s: %s bytes above the margin, %s levels; the interrupt stack used %s bytes", r.chip.Machine, m[1], m[2], m[3])
			// The package's own share of its stack, which leaves 1 KiB
			// for a host's handlers (switch_none.dx).
			if used, _ := strconv.Atoi(m[3]); used == 0 || used > 1024 {
				r.t.Errorf("switchdeep on %s: the interrupt stack used %d bytes, want some, and at most 1024", r.chip.Machine, used)
			}
		}
	})
}

// TestSwitchCanary: an interrupt that ran past the interrupt stack's
// end is a panic that names it (#2447). The program gives the switch a
// stack of its own and overwrites its lowest word, the canary, as a
// host's handler that overran it would; the next switch panics
// (testdata/freestanding/switchcanary); and interrupt_stack after run is
// refused (switchrestack). On the Cortex-M33 and riscv32's virt, both
// backends.
func TestSwitchCanary(t *testing.T) {
	const before = "before: true, the interrupt stack used true\n"
	const panicked = "panic: switch: an interrupt overran the interrupt stack (switch.interrupt_stack gives it more)\n"
	boardRigs(t, []string{"cortexm33", "virt"}, func(r *boardRig) {
		out, code := r.boot(r.build("testdata/freestanding/switchcanary", "switchcanary", "", false), "-icount", "shift=0")
		if code == 0 || !strings.HasPrefix(out, before) || !strings.Contains(out, panicked) {
			r.t.Errorf("switchcanary on %s: exit %d\n%s\nwant %q, then the panic %q", r.chip.Machine, code, out, before, panicked)
		}
		// Given after run, the stack would be one the interrupt does not
		// run on (asm's review): refused (testdata/freestanding/switchrestack).
		const refused = "stopped\npanic: switch.interrupt_stack: called after run: the interrupt stack is given once, before the first run\n"
		out, code = r.boot(r.build("testdata/freestanding/switchrestack", "switchrestack", "", false), "-icount", "shift=0")
		if code == 0 || !strings.HasPrefix(out, refused) {
			r.t.Errorf("switchrestack on %s: exit %d\n%s\nwant %q", r.chip.Machine, code, out, refused)
		}
	})
}

// TestSwitchPanicInInterrupt: a panic in the switch's handler does not
// unwind the context it interrupted (#2447): its cleanups and drops are
// the context's, and its stack is not the interrupt's. Main holds a
// cleanup that would print and a chain 2,000 links deep; the canary
// overwritten (switchpanic_overrun) and a spoilt runtime.Context
// switched to (switchpanic_refused) are each told at once, with no
// cleanup output. On the Cortex-M33 and riscv32's virt, both backends.
func TestSwitchPanicInInterrupt(t *testing.T) {
	const before = "before: the chain made true, cleanup 1\n"
	boardRigs(t, []string{"cortexm33", "virt"}, func(r *boardRig) {
		for _, c := range []struct{ prog, panic string }{
			{"switchpanic_overrun", "panic: switch: an interrupt overran the interrupt stack (switch.interrupt_stack gives it more)\n"},
			{"switchpanic_refused", "panic: a runtime.Context made for another runtime: 0 words, want 5\n"},
		} {
			out, code := r.boot(r.build("testdata/freestanding/"+c.prog, c.prog, "", false), "-icount", "shift=0")
			if code == 0 || out != before+c.panic {
				r.t.Errorf("%s on %s: exit %d\n%s\nwant exit non-zero and exactly\n%s%s(the panic told at once: no cleanup run, no chain dropped)", c.prog, r.chip.Machine, code, out, before, c.panic)
			}
		}
	})
}
