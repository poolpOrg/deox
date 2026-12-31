package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/target"
)

// wipeHost is the board host's object with its dx_host_panic, its
// dx_host_stack_wipeable and its call of dx_start renamed and
// testdata/freestanding/wipescan.c's in their place: a host that
// counts the words the program planted in each stack, before the
// panic and after it, and whose hook answers wipeMain.
func (r *boardRig) wipeHost(wipeMain bool) string {
	r.t.Helper()
	extra, err := os.ReadFile("testdata/freestanding/wipescan.c")
	if err != nil {
		r.t.Fatal(err)
	}
	n := 0
	if wipeMain {
		n = 1
	}
	text := "#define dx_host_panic board_host_panic\n#define dx_host_stack_wipeable board_stack_wipeable\n#define dx_start board_program\n" + r.chip.Host() + "\n" + string(extra)
	stem := fmt.Sprintf("host-wipescan-%d", n)
	src, obj := filepath.Join(r.dir, stem+".c"), filepath.Join(r.dir, stem+".o")
	if err := os.WriteFile(src, []byte(text), 0o644); err != nil {
		r.t.Fatal(err)
	}
	args := append(append([]string{"--target=" + r.tg.Triple(), "-std=gnu11", "-O2", "-ffunction-sections", "-fdata-sections", fmt.Sprintf("-DWIPE_MAIN=%d", n)}, target.FreestandingFlags(r.tg)...), "-c", src, "-o", obj)
	if out, err := exec.Command("clang", args...).CombinedOutput(); err != nil {
		// A host that does not build is this test's failure, not a
		// clang's want: the board's own host built (r.host).
		r.host(false)
		r.t.Fatalf("the scanning host for %s: %v\n%s", r.tg, err, out)
	}
	return obj
}

// TestSwitchPanicWipe: an interrupt-time panic zeroes the stacks
// before it tells the host (#2447). The panic does not unwind, so the
// frames' secret locals are not dropped; each context's stack the
// switch registered, the interrupt stack below its pointer, and the
// program's own stack when the host's dx_host_stack_wipeable says its
// dx_host_panic never returns into it, are zeroed instead.
//
// switchwipe: two contexts and main each plant a marker in their
// frames; the host (testdata/freestanding/wipescan.c) counts them in
// each stack, some everywhere; the interrupt stack's canary is
// overwritten, and the host, told of the panic, counts none. With the
// hook answering false, main's markers stay and the contexts' go.
//
// switchreuse: a context plants the marker and returns;
// switch.release zeroes its stack and takes it out of the table; main
// fills it with its own data; the panic leaves the data whole.
//
// On the Cortex-M33 and riscv32's virt, both backends.
func TestSwitchPanicWipe(t *testing.T) {
	const panicked = "panic: switch: an interrupt overran the interrupt stack (switch.interrupt_stack gives it more)\n"
	// Main's counts before the panic are the program's frames and the
	// scan's own, which runs on main's stack and may hold either word:
	// some markers, and any data.
	wipe := regexp.MustCompile(`^before: context 1 ([0-9]+)/0 context 2 ([0-9]+)/0 main ([0-9]+)/[0-9]+\n` + regexp.QuoteMeta(panicked) + `after: context 1 0/0 context 2 0/0 main ([0-9]+/[0-9]+)\n$`)
	reuse := regexp.MustCompile(`^before: context 1 ([0-9]+)/0 main [0-9]+/[0-9]+\nreleased: context 1 0/0 main [0-9]+/[0-9]+\n` + regexp.QuoteMeta(panicked) + `after: context 1 0/4096 main 0/0\n$`)
	boardRigs(t, []string{"cortexm33", "virt"}, func(r *boardRig) {
		for _, wipeMain := range []bool{true, false} {
			name := fmt.Sprintf("switchwipe-%t", wipeMain)
			out, code := r.boot(r.buildWith("testdata/freestanding/switchwipe", name, "", r.wipeHost(wipeMain)), "-icount", "shift=0")
			m := wipe.FindStringSubmatch(out)
			if m == nil || code != 0 {
				r.t.Errorf("switchwipe on %s, the hook answering %t: exit %d\n%s\nwant exit 0, markers in every stack before the panic, none in the contexts' after it", r.chip.Machine, wipeMain, code, out)
				continue
			}
			for i, s := range []string{"context 1", "context 2", "main"} {
				if n, _ := strconv.Atoi(m[1+i]); n == 0 {
					r.t.Errorf("switchwipe on %s: no marker in %s's stack before the panic: the host's scan sees nothing\n%s", r.chip.Machine, s, out)
				}
			}
			switch {
			case wipeMain && m[4] != "0/0":
				r.t.Errorf("switchwipe on %s: main's stack holds %s markers/data words after the panic, the hook answering true, want 0/0\n%s", r.chip.Machine, m[4], out)
			case !wipeMain && strings.HasPrefix(m[4], "0/"):
				r.t.Errorf("switchwipe on %s: main's markers gone after the panic, the hook answering false\n%s", r.chip.Machine, out)
			}
		}
		out, code := r.boot(r.buildWith("testdata/freestanding/switchreuse", "switchreuse", "", r.wipeHost(true)), "-icount", "shift=0")
		if m := reuse.FindStringSubmatch(out); m == nil || code != 0 || m[1] == "0" {
			r.t.Errorf("switchreuse on %s: exit %d\n%s\nwant exit 0, the returned context's markers before release, none after it, and the program's 4096 words of data whole after the panic", r.chip.Machine, code, out)
		}
	})
}
