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
// panic and after it, and whose hook answers wipeMain; mode is the
// shape wipeodd.dx plants (wipescan.c's WIPE_MODE).
func (r *boardRig) wipeHost(wipeMain bool, mode int) string {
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
	stem := fmt.Sprintf("host-wipescan-%d-%d", n, mode)
	src, obj := filepath.Join(r.dir, stem+".c"), filepath.Join(r.dir, stem+".o")
	if err := os.WriteFile(src, []byte(text), 0o644); err != nil {
		r.t.Fatal(err)
	}
	args := append(append([]string{"--target=" + r.tg.Triple(), "-std=gnu11", "-O2", "-ffunction-sections", "-fdata-sections", fmt.Sprintf("-DWIPE_MAIN=%d", n), fmt.Sprintf("-DWIPE_MODE=%d", mode)}, target.FreestandingFlags(r.tg)...), "-c", src, "-o", obj)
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
			out, code := r.boot(r.buildWith("testdata/freestanding/switchwipe", name, "", r.wipeHost(wipeMain, 0)), "-icount", "shift=0")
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
		out, code := r.boot(r.buildWith("testdata/freestanding/switchreuse", "switchreuse", "", r.wipeHost(true, 0)), "-icount", "shift=0")
		if m := reuse.FindStringSubmatch(out); m == nil || code != 0 || m[1] == "0" {
			r.t.Errorf("switchreuse on %s: exit %d\n%s\nwant exit 0, the returned context's markers before release, none after it, and the program's 4096 words of data whole after the panic", r.chip.Machine, code, out)
		}
		// wipeodd: a slot out of order is not zeroed, and said; a
		// message past 256 bytes is told cut (the leader's review).
		const odd = " [1 stack not zeroed: its bounds out of order]"
		for mode, panic := range map[int]string{
			1: "an odd slot in the table" + odd, // a low of 0
			2: "an odd slot in the table" + odd, // a low equal to its top
			3: "an odd slot in the table" + odd, // a low above its top
			4: strings.Repeat("x", 256) + " [cut at 256 bytes]",
		} {
			name := fmt.Sprintf("wipeodd-%d", mode)
			out, code := r.boot(r.buildWith("testdata/freestanding/wipeodd", name, "", r.wipeHost(true, mode)), "-icount", "shift=0")
			want := regexp.MustCompile(`^before: context 1 64/0 main [0-9]+/[0-9]+\n` + regexp.QuoteMeta("panic: "+panic+"\n") + `after: context 1 64/0 main [0-9]+/[0-9]+\n$`)
			if !want.MatchString(out) || code != 0 {
				r.t.Errorf("wipeodd, shape %d, on %s: exit %d\n%s\nwant exit 0, the panic %q, and the buffer's 64 markers whole after it", mode, r.chip.Machine, code, out, panic)
			}
		}
	})
}

// TestWipeSlotStoreOrder reads, in the objects a release build makes,
// the order in which the runtime's table of the stacks an
// interrupt-time panic zeroes is changed (deox_free.c, the leader's
// review of #2502). An interrupt may land between any two stores, and
// a slot's top is its publish word: dx_wipe_slot_fill, the one function
// that fills a slot, must store low, from its second argument's
// register, before top, from its third's, and nothing else of the
// table's; dx_stack_unregister empties a slot by top alone, so no store
// of its writes two words at once. A compiler that put the two stores
// the other way, or merged them into one, fails this. On the Cortex-M33
// and riscv32's virt, both backends.
func TestWipeSlotStoreOrder(t *testing.T) {
	if _, err := exec.LookPath("llvm-objdump"); err != nil {
		t.Skipf("no %s", "llvm-objdump")
	}
	// A store and its source register: str r1, [...]; sw a1, 0x88(a0).
	store := regexp.MustCompile(`\t(str[a-z.]*|strd[a-z.]*|stm[a-z.]*|sw|sd|sh|sb)\t([a-z0-9]+),`)
	paired := regexp.MustCompile(`^(strd|stm|sd)`)
	stores := func(r *boardRig, obj, fn string) [][]string {
		r.t.Helper()
		out, err := exec.Command("llvm-objdump", "-d", "--no-show-raw-insn", "-j", ".text."+fn, obj).CombinedOutput()
		if err != nil {
			r.t.Fatalf("llvm-objdump %s: %v\n%s", obj, err, out)
		}
		var got [][]string
		for _, line := range strings.Split(string(out), "\n") {
			if strings.Contains(line, "sp)") || strings.Contains(line, "[sp") {
				continue
			}
			if m := store.FindStringSubmatch(line); m != nil {
				got = append(got, []string{m[1], m[2], strings.TrimSpace(line)})
			}
		}
		if !strings.Contains(string(out), "<"+fn+">:") {
			r.t.Fatalf("%s: no function %s in the object\n%s", obj, fn, out)
		}
		return got
	}
	boardRigs(t, []string{"cortexm33", "virt"}, func(r *boardRig) {
		r.buildWith("testdata/freestanding/switchwipe", "slotorder", "", r.wipeHost(true, 0))
		obj := filepath.Join(r.dir, "slotorder.o")
		low, top := "r1", "r2"
		if r.name == "virt" {
			low, top = "a1", "a2"
		}
		fill := stores(r, obj, "dx_wipe_slot_fill")
		if len(fill) != 2 || fill[0][1] != low || fill[1][1] != top || paired.MatchString(fill[0][0]) || paired.MatchString(fill[1][0]) {
			r.t.Errorf("dx_wipe_slot_fill on %s: the table's stores %q, want two, low's (%s) then top's (%s)", r.chip.Machine, fill, low, top)
		}
		for _, s := range stores(r, obj, "dx_stack_unregister") {
			if paired.MatchString(s[0]) {
				r.t.Errorf("dx_stack_unregister on %s: %q stores two words at once, want top's 0 alone", r.chip.Machine, s[2])
			}
		}
	})
}
