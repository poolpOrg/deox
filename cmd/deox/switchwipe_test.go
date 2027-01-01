package main

import (
	"debug/elf"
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
func (r *boardRig) wipeHost(wipeMain bool, mode int, defines ...string) string {
	r.t.Helper()
	extra, err := os.ReadFile("testdata/freestanding/wipescan.c")
	if err != nil {
		r.t.Fatal(err)
	}
	n := 0
	if wipeMain {
		n = 1
	}
	host := r.chip.Host()
	irq0 := ""
	var keep []string
	for _, d := range defines {
		if f, ok := strings.CutPrefix(d, "irq0="); ok {
			irq0 = f
			keep = append(keep, d)
		} else if d == "nofpu" {
			// A host that never turns the FPU on: the board's CPACR line
			// taken out (asm's review of #2502).
			const line = "*(volatile uint32_t *)0xE000ED88u |= 0xFu << 20;"
			if strings.Count(host, line) != 1 {
				r.t.Fatalf("the board's host has not one CPACR line %q to take out", line)
			}
			host = strings.Replace(host, line, "", 1)
			keep = append(keep, "-DWIPE_NOFPU=1")
		} else {
			keep = append(keep, d)
		}
	}
	defines = keep
	if irq0 != "" {
		// The board's vector table with IRQ0 in it, and the handler's
		// file after the host (buildWithIRQ0's edits).
		for _, edit := range [][2]string{
			{"void *const board_vectors[16] = {", "void *const board_vectors[17] = {"},
			{"\tPendSV_Handler, SysTick_Handler,\n};", "\tPendSV_Handler, SysTick_Handler,\n\tIRQ0_Handler,\n};"},
		} {
			if strings.Count(host, edit[0]) != 1 {
				r.t.Fatalf("the board's host has not one %q to extend its vector table at", edit[0])
			}
			host = strings.Replace(host, edit[0], edit[1], 1)
		}
		h, err := os.ReadFile(irq0)
		if err != nil {
			r.t.Fatal(err)
		}
		extra = append(append(extra, '\n'), h...)
		host = "void IRQ0_Handler(void);\n" + host
		var rest []string
		for _, d := range defines {
			if !strings.HasPrefix(d, "irq0=") {
				rest = append(rest, d)
			}
		}
		defines = append(rest, "-DWIPE_IRQ0=1")
	}
	text := "#define dx_host_panic board_host_panic\n#define dx_host_stack_wipeable board_stack_wipeable\n#define dx_start board_program\n" + host + "\n" + string(extra)
	stem := fmt.Sprintf("host-wipescan-%d-%d%s", n, mode, strings.ReplaceAll(strings.Join(defines, ""), "=", ""))
	src, obj := filepath.Join(r.dir, stem+".c"), filepath.Join(r.dir, stem+".o")
	if err := os.WriteFile(src, []byte(text), 0o644); err != nil {
		r.t.Fatal(err)
	}
	args := append(append(append([]string{"--target=" + r.tg.Triple(), "-std=gnu11", "-O2", "-ffunction-sections", "-fdata-sections", fmt.Sprintf("-DWIPE_MAIN=%d", n), fmt.Sprintf("-DWIPE_MODE=%d", mode)}, defines...), target.FreestandingFlags(r.tg)...), "-c", src, "-o", obj)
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
		// switchwipe with a host that leaves the FPU off, on the M33:
		// the panic's FP block, which would fault there, is not run, and
		// the panic is told and the stacks zeroed as with it on (asm's
		// review of #2502).
		if r.name == "cortexm33" {
			out, code := r.boot(r.buildWith("testdata/freestanding/switchwipe", "switchwipe-nofpu", "", r.wipeHost(true, 0, "nofpu")), "-icount", "shift=0")
			if m := wipe.FindStringSubmatch(out); m == nil || code != 0 || m[4] != "0/0" {
				r.t.Errorf("switchwipe with the FPU off on %s: exit %d\n%s\nwant exit 0, the panic told, and no marker in any stack after it", r.chip.Machine, code, out)
			} else {
				r.t.Logf("switchwipe-nofpu on %s: the panic told with the FPU off, no marker after it", r.chip.Machine)
			}
		}
		// switchfpwipe, on the M33: the context's s0 to s15 hold the
		// marker when IRQ0 is taken from it, its host handler panics with
		// no FP instruction run (fpirq.c), and the host's dx_host_panic
		// runs one after the wipe. The lazy FP frame reserved on the
		// context's stack is not filled into the zeroed stack (the
		// leader's review of #2502). The switch's own entry saves s16 to
		// s31 first, an FP instruction, which fills it before any panic.
		if r.name == "cortexm33" {
			out, code := r.boot(r.buildWith("testdata/freestanding/switchfpwipe", "switchfpwipe", "", r.wipeHost(true, 0, "-DWIPE_FP=1", "irq0=testdata/freestanding/fpirq.c")), "-icount", "shift=0")
			// The body's own check finds the 2 KiB interrupt stack under
			// the margin: a stack-overflow panic, an interrupt-time one.
			want := regexp.MustCompile(`^panic: stack overflow\nafter: context 1 0/0 main [0-9]+/[0-9]+\n$`)
			if !want.MatchString(out) || code != 0 {
				r.t.Errorf("switchfpwipe on %s: exit %d\n%s\nwant exit 0, the panic, and no marker in the context's stack after it, the host's FP instruction run after the wipe", r.chip.Machine, code, out)
			} else {
				r.t.Logf("switchfpwipe on %s: no marker in the context's stack after the host's FP instruction", r.chip.Machine)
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
// the other way, or merged them into one, fails this. The object's
// sections are read with debug/elf and their stores decoded here
// (storesOf), so that no disassembler need be installed: CI's driver
// tools have none. On the Cortex-M33 and riscv32's virt, both backends.
func TestWipeSlotStoreOrder(t *testing.T) {
	boardRigs(t, []string{"cortexm33", "virt"}, func(r *boardRig) {
		r.buildWith("testdata/freestanding/switchwipe", "slotorder", "", r.wipeHost(true, 0))
		obj := filepath.Join(r.dir, "slotorder.o")
		f, err := elf.Open(obj)
		if err != nil {
			r.t.Fatal(err)
		}
		defer f.Close()
		code := func(fn string) []byte {
			r.t.Helper()
			sec := f.Section(".text." + fn)
			if sec == nil {
				r.t.Fatalf("%s: no section .text.%s", obj, fn)
			}
			b, err := sec.Data()
			if err != nil {
				r.t.Fatal(err)
			}
			return b
		}
		arm := r.name != "virt"
		// Low's and top's registers: r1 and r2, a1 (x11) and a2 (x12).
		low, top := 1, 2
		if !arm {
			low, top = 11, 12
		}
		fill := storesOf(code("dx_wipe_slot_fill"), arm)
		if len(fill) != 2 || fill[0].src != low || fill[1].src != top || fill[0].paired || fill[1].paired {
			r.t.Errorf("dx_wipe_slot_fill on %s: the table's stores %+v, want two, low's (register %d) then top's (register %d)", r.chip.Machine, fill, low, top)
		}
		for _, st := range storesOf(code("dx_stack_unregister"), arm) {
			if st.paired {
				r.t.Errorf("dx_stack_unregister on %s: a store of two words at once at offset %#x, want top's 0 alone", r.chip.Machine, st.at)
			}
		}
	})
}

// A store storesOf found: its offset in the function, its source
// register's number (the first of a pair or a list), and whether it
// writes more than one word.
type storeInsn struct {
	at, src int
	paired  bool
}

// storesOf decodes the stores in code, Thumb-2 when arm, else RV32
// with the compressed extension, leaving out those whose base is the
// stack pointer: the encodings the runtime's C compiles a store to at
// -O2 on the two boards (STR, STRB, STRH, by immediate or register, 16
// or 32 bits; STRD and STM, which write two words or more; sw, sh, sb
// and c.sw).
func storesOf(code []byte, arm bool) []storeInsn {
	var out []storeInsn
	for i := 0; i+2 <= len(code); {
		h := int(code[i]) | int(code[i+1])<<8
		if arm {
			if h>>11 < 0b11101 {
				// 16 bits: STR/STRH/STRB (immediate), STR/STRH/STRB
				// (register); STR (SP) is the stack's.
				switch {
				case h>>11 == 0b01100, h>>11 == 0b01110, h>>11 == 0b10000:
					out = append(out, storeInsn{at: i, src: h & 7})
				case h>>9 == 0b0101000, h>>9 == 0b0101001, h>>9 == 0b0101010:
					out = append(out, storeInsn{at: i, src: h & 7})
				case h>>11 == 0b11000:
					// STM (T1), rN!: a register list, paired
					// (asm's review of #2502).
					out = append(out, storeInsn{at: i, src: -1, paired: true})
				}
				i += 2
				continue
			}
			if i+4 > len(code) {
				break
			}
			h2 := int(code[i+2]) | int(code[i+3])<<8
			rn := h & 15
			switch {
			case h&0xFF00 == 0xF800 && h&0x0010 == 0 && h&0x00E0 != 0x00E0:
				// STR, STRH, STRB: F8C0, F840, F8A0, F820, F880, F800.
				if rn != 13 {
					out = append(out, storeInsn{at: i, src: h2 >> 12})
				}
			case h&0xFE50 == 0xE840:
				// STRD (immediate).
				if rn != 13 {
					out = append(out, storeInsn{at: i, src: h2 >> 12, paired: true})
				}
			case h&0xFFD0 == 0xE880, h&0xFFD0 == 0xE900:
				// STM, STMDB: PUSH is STMDB of SP.
				if rn != 13 {
					out = append(out, storeInsn{at: i, src: -1, paired: true})
				}
			}
			i += 4
			continue
		}
		if h&3 != 3 {
			// 16 bits: c.sw, funct3 110 in quadrant 0; c.swsp is the
			// stack's.
			if h&3 == 0 && h>>13 == 0b110 {
				out = append(out, storeInsn{at: i, src: 8 + (h>>2)&7})
			}
			i += 2
			continue
		}
		if i+4 > len(code) {
			break
		}
		w := h | (int(code[i+2])|int(code[i+3])<<8)<<16
		if w&0x7F == 0b0100011 && (w>>12)&7 <= 2 && (w>>15)&31 != 2 {
			out = append(out, storeInsn{at: i, src: (w >> 20) & 31})
		}
		i += 4
	}
	return out
}
